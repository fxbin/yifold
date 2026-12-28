package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

const acceptedSkillTransferUsage = "Usage: yifold skills review-accepted-transfer <name> --expect-package-digest <sha256> --source-workspace <absolute-directory> --source-state-dir <absolute-directory> --source-workspace-hash <sha256> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id> --target-workspace <absolute-directory> --target-state-dir <absolute-directory> --target-workspace-hash <sha256> --target-task-id <id> --target-task-revision <n> --target-criterion-id <id> [--json]"

type acceptedSkillTransferCLIArgs struct {
	source, target app.TaskScope
	query          app.AcceptedSkillTransferQuery
	json           bool
}

func parseAcceptedSkillTransferCLIArgs(args []string) (acceptedSkillTransferCLIArgs, bool) {
	var out acceptedSkillTransferCLIArgs
	var zero acceptedSkillTransferCLIArgs
	keys := map[string]bool{"--expect-package-digest": true}
	for _, prefix := range []string{"--source-", "--target-"} {
		for _, field := range []string{"workspace", "state-dir", "workspace-hash", "task-id", "task-revision", "criterion-id"} {
			keys[prefix+field] = true
		}
	}
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--json" {
			if out.json {
				return zero, false
			}
			out.json = true
			continue
		}
		if keys[token] {
			if i+1 >= len(args) || values[token] != "" {
				return zero, false
			}
			value := args[i+1]
			i++
			if value == "" || strings.HasPrefix(value, "-") {
				return zero, false
			}
			values[token] = value
			continue
		}
		if strings.HasPrefix(token, "-") || out.query.Name != "" || !app.ValidReviewedWorkspaceSkillName(token) {
			return zero, false
		}
		out.query.Name = token
	}
	if len(values) != len(keys) {
		return zero, false
	}
	parseSide := func(prefix string) (app.TaskScope, app.AcceptedSkillTransferTask, bool) {
		workspace, state := values[prefix+"workspace"], values[prefix+"state-dir"]
		revision, ok := preparedSkillCLIRevision(values[prefix+"task-revision"])
		coordinate := app.AcceptedSkillTransferTask{WorkspaceHash: values[prefix+"workspace-hash"], TaskID: app.TaskID(values[prefix+"task-id"]), TaskRevision: revision, CriterionID: values[prefix+"criterion-id"]}
		return app.TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}, coordinate, ok && reviewedSkillAbsolutePath(workspace) && reviewedSkillAbsolutePath(state)
	}
	var a, b bool
	out.source, out.query.Source, a = parseSide("--source-")
	out.target, out.query.Target, b = parseSide("--target-")
	out.query.PackageDigest = values["--expect-package-digest"]
	if !a || !b || !out.query.Valid() {
		return zero, false
	}
	return out, true
}

func (command Command) reviewAcceptedSkillTransfer(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, acceptedSkillTransferUsage)
		return ExitOK
	}
	p, ok := parseAcceptedSkillTransferCLIArgs(args)
	if !ok {
		fmt.Fprintln(command.Stderr, acceptedSkillTransferUsage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	failure := func(e error) int {
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "historical accepted skill transfer not confirmed")
		return ExitFailed
	}
	for _, scope := range []app.TaskScope{p.source, p.target} {
		if !reviewedSkillDirectory(scope.Workspace) || !reviewedSkillDirectory(scope.StateDir) {
			return failure(nil)
		}
	}
	r, e := command.Service.ReadAcceptedSkillTransfer(ctx, p.source, p.target, p.query)
	if e != nil || ctx.Err() != nil || !r.MatchesQuery(p.query) {
		return failure(e)
	}
	if p.json {
		return command.writeJSONOutput("skills review-accepted-transfer", r)
	}
	a, b := r.AuthorHistory, r.TargetReuse
	fmt.Fprintf(command.Stdout, "Historical same recorded skill bytes: %s (%d bytes) %s\nSource accepted Task: %s revision %d criterion %s (%s)\nWorker: %s Program: %s Review: %s\nTarget accepted Task: %s revision %d criterion %s (%s)\nWorker: %s Program: %s Review: %s\n",
		a.Name, a.PackageBytes, a.PackageDigest, a.Source.TaskID, a.Source.TaskRevision, a.Source.CriterionID, a.Source.WorkspaceHash, a.WorkerRunID, a.ProgramRunID, a.Source.ReviewRunID,
		b.Source.TaskID, b.Source.TaskRevision, b.Source.CriterionID, b.Source.WorkspaceHash, b.WorkerRunID, b.ProgramRunID, b.Source.ReviewRunID)
	fmt.Fprintln(command.Stdout, "Historical original author bytes and actual selected target load; both original criteria independently passed and Tasks accepted. Adoption lineage and effect not proven; no current package, model delivery or new authority.")
	return ExitOK
}
