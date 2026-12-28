package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

var failedSkillReuseUsage = strings.Replace(acceptedSkillReuseUsage, "review-accepted-reuse", "review-failed-reuse", 1)

func (command Command) reviewFailedSkillReuse(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, failedSkillReuseUsage)
		return ExitOK
	}
	p, valid := parseAcceptedSkillReuseCLIArgs(args)
	if !valid {
		fmt.Fprintln(command.Stderr, failedSkillReuseUsage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	failure := func(e error) int {
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "historical failed skill reuse not confirmed")
		return ExitFailed
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) {
		return failure(nil)
	}
	q := app.FailedManualSkillReuseQuery(p.query)
	r, e := command.Service.ReadFailedManualSkillReuse(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: config.Defaults()}, q)
	if e != nil || ctx.Err() != nil || !r.HistoricalOnly || !r.ReviewOnly || !r.TaskNotAccepted || !r.IndependentReviewNotStarted || !r.EffectNotMeasured || !r.CurrentCompatibilityNotVerified || !r.CausalUnfitnessNotEstablished ||
		r.WorkspaceHash != q.WorkspaceHash || r.TaskID != q.TaskID || r.TaskRevision != q.TaskRevision || r.CriterionID != q.CriterionID || r.Name != q.Name || r.PackageDigest != q.PackageDigest {
		return failure(e)
	}
	if p.json {
		return command.writeJSONOutput("skills review-failed-reuse", r)
	}
	fmt.Fprintf(command.Stdout, "Historical selected package: %s (%d bytes) %s\nWorkspace: %s\nUnaccepted Task: %s revision %d criterion %s\nWorkflow: %s sequence %d\n", r.Name, r.PackageBytes, r.PackageDigest, r.WorkspaceHash, r.TaskID, r.TaskRevision, r.CriterionID, r.WorkflowID, r.WorkflowSequence)
	fmt.Fprintf(command.Stdout, "Worker: %s selected load %s appended #%d %s\nProgram: %s failed check %s, exit %d, result %s\n", r.WorkerRunID, r.LoadOperationID, r.LoadAppendedSequence, r.LoadAppendedEventHash, r.ProgramRunID, r.FailedCheckID, r.ExitCode, r.FailedResultSHA256)
	fmt.Fprintln(command.Stdout, "Historical recorded load and failed fixed check only; no independent Review or Task acceptance. Current compatibility and causal unfitness not established, effect not measured. No automatic recommendation, change or permission.")
	return ExitOK
}
