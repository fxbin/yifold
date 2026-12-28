package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

const learningOpportunityUsage = "Usage: yifold skills review-learning-opportunities <run-id> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> [--task-id <id> --task-revision <n> --criterion-id <id>] [--include-mcp] [--include-documented-practice] [--json]"

func (command Command) reviewLearningOpportunities(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, learningOpportunityUsage)
		return ExitOK
	}
	var q app.SkillLearningQuery
	keys := map[string]bool{"--workspace": true, "--state-dir": true, "--expect-workspace-hash": true, "--task-id": true, "--task-revision": true, "--criterion-id": true}
	values := map[string]string{}
	jsonOut, includeMCP, includeDocumentedPractice := false, false, false
	usage := func() int { fmt.Fprintln(command.Stderr, learningOpportunityUsage); return ExitUsage }
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--include-mcp" {
			if includeMCP {
				return usage()
			}
			includeMCP = true
			continue
		}
		if token == "--include-documented-practice" {
			if includeDocumentedPractice {
				return usage()
			}
			includeDocumentedPractice = true
			continue
		}
		if token == "--json" {
			if jsonOut {
				return usage()
			}
			jsonOut = true
			continue
		}
		if keys[token] {
			if i+1 >= len(args) || values[token] != "" {
				return usage()
			}
			i++
			value := args[i]
			if value == "" || strings.HasPrefix(value, "-") {
				return usage()
			}
			values[token] = value
			continue
		}
		if strings.HasPrefix(token, "-") || q.RunID != "" {
			return usage()
		}
		q.RunID = domain.RunID(token)
	}
	if !reviewedSkillAbsolutePath(values["--workspace"]) || !reviewedSkillAbsolutePath(values["--state-dir"]) {
		return usage()
	}
	q.WorkspaceHash = values["--expect-workspace-hash"]
	if len(values) == 6 {
		revision, ok := preparedSkillCLIRevision(values["--task-revision"])
		if !ok {
			return usage()
		}
		q.TaskID = app.TaskID(values["--task-id"])
		q.TaskRevision = revision
		q.CriterionID = values["--criterion-id"]
	} else if len(values) != 3 {
		return usage()
	}
	if !q.Valid() {
		return usage()
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	failure := func(err error) int {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original learning observations not confirmed")
		return ExitFailed
	}
	if !reviewedSkillDirectory(values["--workspace"]) || !reviewedSkillDirectory(values["--state-dir"]) {
		return failure(nil)
	}
	read := command.Service.ReadSkillLearningOpportunities
	if includeMCP {
		read = command.Service.ReadSkillLearningOpportunitiesIncludingMCP
	}
	scope := app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: config.Defaults()}
	var r app.SkillLearningReview
	var err error
	if includeDocumentedPractice {
		r, err = command.Service.ReadSkillLearningOpportunitiesIncludingDocumentedPractice(ctx, scope, q, includeMCP)
	} else {
		r, err = read(ctx, scope, q)
	}
	if err != nil || ctx.Err() != nil || r.RunID != q.RunID || r.WorkspaceHash != q.WorkspaceHash || !r.ReviewOnly || !r.EffectNotMeasured || r.CandidateCreated {
		return failure(err)
	}
	if includeMCP != (r.MCPLearning != nil) || r.MCPLearning != nil && (!r.MCPLearning.CurrentCapabilityNotVerified || r.MCPLearning.ReuseAuthority) {
		return failure(nil)
	}
	if includeDocumentedPractice != (r.DocumentedPractice != nil) {
		return failure(nil)
	}
	if jsonOut {
		return command.writeJSONOutput("skills review-learning-opportunities", r)
	}
	label := "observed procedures"
	if r.MCPLearning != nil {
		label = "observed CLI procedures"
	}
	fmt.Fprintf(command.Stdout, "Original run: %s; %s: %d; status: %s; coverage: %s\n", r.RunID, label, len(r.Observations), r.Status, r.Coverage)
	for _, o := range r.Observations {
		fmt.Fprintf(command.Stdout, "Command digest %s: failure #%d, help #%d, practice #%d\n", o.CommandDigest, o.Failure.TerminalSequence, o.Help.TerminalSequence, o.Practice.TerminalSequence)
	}
	if r.MCPLearning != nil {
		fmt.Fprintf(command.Stdout, "Observed MCP procedures: %d; status: %s; coverage: %s\n", len(r.MCPLearning.Observations), r.MCPLearning.Status, r.MCPLearning.Coverage)
		for _, o := range r.MCPLearning.Observations {
			fmt.Fprintf(command.Stdout, "Historical observation %s: server %s alias %s; catalog %s; definition %s; discovery #%d, business #%d\n", o.ObservationDigest, o.Server, o.Alias, o.CatalogDigest, o.ToolDigest, o.Discovery.TerminalSequence, o.Business.TerminalSequence)
		}
		fmt.Fprintln(command.Stdout, "Current capability not checked; no reuse authority.")
	}
	if r.DocumentedPractice != nil {
		fmt.Fprintf(command.Stdout, "Observed first documented practices: %d; status: %s; coverage: %s\n", len(r.DocumentedPractice.Observations), r.DocumentedPractice.Status, r.DocumentedPractice.Coverage)
		for _, o := range r.DocumentedPractice.Observations {
			if o.GroupHelp != nil {
				fmt.Fprintf(command.Stdout, "Command digest %s: root help #%d, group help #%d, practice #%d (no failed invocation required)\n", o.CommandDigest, o.Help.TerminalSequence, o.GroupHelp.TerminalSequence, o.Practice.TerminalSequence)
			} else {
				fmt.Fprintf(command.Stdout, "Command digest %s: help #%d, practice #%d (no failed invocation required)\n", o.CommandDigest, o.Help.TerminalSequence, o.Practice.TerminalSequence)
			}
		}
	}
	fmt.Fprintln(command.Stdout, "Observed history only. No skill drafted, installed or enabled; independent effect not measured.")
	return ExitOK
}
