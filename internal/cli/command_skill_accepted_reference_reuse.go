package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

var acceptedReferenceSkillReuseUsage = strings.Replace(acceptedSkillReuseUsage, "review-accepted-reuse", "review-accepted-reference-reuse", 1)

func (command Command) reviewAcceptedReferenceSkillReuse(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, acceptedReferenceSkillReuseUsage)
		return ExitOK
	}
	p, valid := parseAcceptedSkillReuseCLIArgs(args)
	if !valid {
		fmt.Fprintln(command.Stderr, acceptedReferenceSkillReuseUsage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	failure := func(e error) int {
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "historical accepted reference skill reuse not confirmed")
		return ExitFailed
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) {
		return failure(nil)
	}
	receipt, e := command.Service.ReadAcceptedManualReferenceSkillReuse(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: config.Defaults()}, p.query)
	q := p.query
	if e != nil || ctx.Err() != nil || !receipt.HistoricalOnly || !receipt.EffectNotMeasured || receipt.Name != q.Name || receipt.PackageDigest != q.PackageDigest || receipt.Source.WorkspaceHash != q.WorkspaceHash || receipt.Source.TaskID != q.TaskID || receipt.Source.TaskRevision != q.TaskRevision || receipt.Source.CriterionID != q.CriterionID {
		return failure(e)
	}
	if p.json {
		return command.writeJSONOutput("skills review-accepted-reference-reuse", receipt)
	}
	fmt.Fprintf(command.Stdout, "Historical reviewed two-document skill reuse: %s (%d bytes) %s\nAccepted task: %s revision %d criterion %s\n", receipt.Name, receipt.PackageBytes, receipt.PackageDigest, receipt.Source.TaskID, receipt.Source.TaskRevision, receipt.Source.CriterionID)
	for _, r := range []app.AcceptedHistoricalSkillFileRead{receipt.Main, receipt.Reference} {
		fmt.Fprintf(command.Stdout, "%s %s operation %s appended #%d %s\n", r.File.Path, r.File.SHA256, r.OperationID, r.AppendedSequence, r.AppendedEventHash)
	}
	fmt.Fprintf(command.Stdout, "Worker: %s Program: %s evidence %s Review: %s\n", receipt.WorkerRunID, receipt.ProgramRunID, receipt.ProgramEvidenceSHA256, receipt.Source.ReviewRunID)
	fmt.Fprintln(command.Stdout, "Historical recorded reads and accepted criterion only; effect not measured. Not current package availability, model delivery, authority or automatic learning/activation.")
	return ExitOK
}
