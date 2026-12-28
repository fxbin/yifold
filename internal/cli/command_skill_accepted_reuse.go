// [INPUT]: exact historical accepted Task, criterion and reviewed skill package identity.
// [OUTPUT]: one read-only accepted reuse receipt; no current package, model or causal claim.
// [POS]: no current config/credential load, no automatic adoption, execution, or mutation.
package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

const acceptedSkillReuseUsage = "Usage: yifold skills review-accepted-reuse <name> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --task-id <id> --task-revision <n> --criterion-id <id> [--json]"

type acceptedSkillReuseCLIArgs struct {
	workspace, state string
	query            app.AcceptedManualSkillReuseQuery
	json             bool
}

func parseAcceptedSkillReuseCLIArgs(args []string) (acceptedSkillReuseCLIArgs, bool) {
	var out acceptedSkillReuseCLIArgs
	keys := map[string]bool{"--workspace": true, "--state-dir": true, "--expect-workspace-hash": true, "--expect-package-digest": true, "--task-id": true, "--task-revision": true, "--criterion-id": true}
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--json" {
			if out.json {
				return acceptedSkillReuseCLIArgs{}, false
			}
			out.json = true
			continue
		}
		if keys[token] {
			if i+1 >= len(args) || values[token] != "" {
				return acceptedSkillReuseCLIArgs{}, false
			}
			value := args[i+1]
			i++
			if value == "" || strings.HasPrefix(value, "-") {
				return acceptedSkillReuseCLIArgs{}, false
			}
			values[token] = value
			continue
		}
		if strings.HasPrefix(token, "-") || out.query.Name != "" || !app.ValidReviewedWorkspaceSkillName(token) {
			return acceptedSkillReuseCLIArgs{}, false
		}
		out.query.Name = token
	}
	if len(values) != len(keys) || !reviewedSkillAbsolutePath(values["--workspace"]) || !reviewedSkillAbsolutePath(values["--state-dir"]) {
		return acceptedSkillReuseCLIArgs{}, false
	}
	out.workspace, out.state = values["--workspace"], values["--state-dir"]
	revision, ok := preparedSkillCLIRevision(values["--task-revision"])
	out.query.WorkspaceHash = values["--expect-workspace-hash"]
	out.query.PackageDigest = values["--expect-package-digest"]
	out.query.TaskID = app.TaskID(values["--task-id"])
	out.query.TaskRevision = revision
	out.query.CriterionID = values["--criterion-id"]
	if !ok || !out.query.Valid() {
		return acceptedSkillReuseCLIArgs{}, false
	}
	return out, true
}

func (command Command) reviewAcceptedSkillReuse(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, acceptedSkillReuseUsage)
		return ExitOK
	}
	p, valid := parseAcceptedSkillReuseCLIArgs(args)
	if !valid {
		fmt.Fprintln(command.Stderr, acceptedSkillReuseUsage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	failure := func(err error) int {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "historical accepted skill reuse not confirmed")
		return ExitFailed
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) {
		return failure(nil)
	}
	// Defaults only establish the original physical workspace scope. The App
	// validates immutable historical workflow/run/criterion evidence, not today's
	// provider, skill configuration, package body or current tool authority.
	receipt, err := command.Service.ReadAcceptedManualSkillReuse(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: config.Defaults()}, p.query)
	q := p.query
	if err != nil || ctx.Err() != nil || !receipt.HistoricalOnly || !receipt.EffectNotMeasured || receipt.Name != q.Name || receipt.PackageDigest != q.PackageDigest ||
		receipt.Source.WorkspaceHash != q.WorkspaceHash || receipt.Source.TaskID != q.TaskID || receipt.Source.TaskRevision != q.TaskRevision || receipt.Source.CriterionID != q.CriterionID {
		return failure(err)
	}
	if p.json {
		return command.writeJSONOutput("skills review-accepted-reuse", receipt)
	}
	fmt.Fprintf(command.Stdout, "Historical reviewed skill reuse: %s (%d bytes) %s\nWorkspace: %s\n", receipt.Name, receipt.PackageBytes, receipt.PackageDigest, receipt.Source.WorkspaceHash)
	fmt.Fprintf(command.Stdout, "Accepted task: %s revision %d criterion %s\nWorkflow: %s sequence %d\n", receipt.Source.TaskID, receipt.Source.TaskRevision, receipt.Source.CriterionID, receipt.WorkflowID, receipt.WorkflowSequence)
	fmt.Fprintf(command.Stdout, "Worker: %s load operation %s success #%d %s appended #%d %s\nProgram: %s evidence %s checks %s\nReview: %s final #%d %s\n", receipt.WorkerRunID, receipt.LoadOperationID, receipt.LoadSucceededSequence, receipt.LoadSucceededEventHash, receipt.LoadAppendedSequence, receipt.LoadAppendedEventHash, receipt.ProgramRunID, receipt.ProgramEvidenceSHA256, strings.Join(receipt.CheckIDs, ", "), receipt.Source.ReviewRunID, receipt.Source.ReviewSequence, receipt.Source.ReviewEventHash)
	fmt.Fprintln(command.Stdout, "Historical recorded load and accepted criterion only; effect not measured. Not current package availability, model delivery, authority or an automatic learning/activation decision.")
	return ExitOK
}
