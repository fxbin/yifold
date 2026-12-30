package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

var failedReferenceSkillReuseUsage = strings.Replace(acceptedSkillReuseUsage, "review-accepted-reuse", "review-failed-reference-reuse", 1)

// reviewFailedReferenceSkillReuse 仅展示 App 已冷核的双文档历史证据，不读取当前配置。
func (command Command) reviewFailedReferenceSkillReuse(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, failedReferenceSkillReuseUsage)
		return ExitOK
	}
	p, valid := parseAcceptedSkillReuseCLIArgs(args)
	if !valid {
		fmt.Fprintln(command.Stderr, failedReferenceSkillReuseUsage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	failure := func(e error) int {
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "historical failed reference skill reuse not confirmed")
		return ExitFailed
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) {
		return failure(nil)
	}
	q := app.FailedManualSkillReuseQuery(p.query)
	r, e := command.Service.ReadFailedManualReferenceSkillReuse(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: config.Defaults()}, q)
	if e != nil || ctx.Err() != nil || !r.HistoricalOnly || !r.ReviewOnly || !r.TaskNotAccepted || !r.IndependentReviewNotStarted || !r.EffectNotMeasured || !r.CurrentCompatibilityNotVerified || !r.CausalUnfitnessNotEstablished ||
		r.WorkspaceHash != q.WorkspaceHash || r.TaskID != q.TaskID || r.TaskRevision != q.TaskRevision || r.CriterionID != q.CriterionID || r.Name != q.Name || r.PackageDigest != q.PackageDigest {
		return failure(e)
	}
	if p.json {
		return command.writeJSONOutput("skills review-failed-reference-reuse", r)
	}
	fmt.Fprintf(command.Stdout, "Historical selected two-document package: %s (%d bytes) %s\nWorkspace: %s\nUnaccepted Task: %s revision %d criterion %s\nWorkflow: %s sequence %d\n", r.Name, r.PackageBytes, r.PackageDigest, r.WorkspaceHash, r.TaskID, r.TaskRevision, r.CriterionID, r.WorkflowID, r.WorkflowSequence)
	for _, w := range []app.AcceptedHistoricalSkillFileRead{r.Main, r.Reference} {
		fmt.Fprintf(command.Stdout, "%s %s (%d bytes) operation %s appended #%d %s\n", w.File.Path, w.File.SHA256, w.File.Bytes, w.OperationID, w.AppendedSequence, w.AppendedEventHash)
	}
	fmt.Fprintf(command.Stdout, "Worker: %s\nProgram: %s failed check %s, exit %d, result %s\n", r.WorkerRunID, r.ProgramRunID, r.FailedCheckID, r.ExitCode, r.FailedResultSHA256)
	fmt.Fprintln(command.Stdout, "Historical recorded two-document reads and failed fixed check only; no independent Review or Task acceptance. Current compatibility and causal unfitness not established, effect not measured. No automatic recommendation, change or permission.")
	return ExitOK
}
