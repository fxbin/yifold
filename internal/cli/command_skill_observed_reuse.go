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

const observedSkillReuseUsage = "Usage: yifold skills compare-observed-reuse --baseline-run <id> --variant-run <id> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --skill <name> --skill-sha256 <sha256> --skill-source-digest <sha256> [--json]"

func (command Command) compareObservedSkillReuse(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, observedSkillReuseUsage)
		return ExitOK
	}
	usage := func() int { fmt.Fprintln(command.Stderr, observedSkillReuseUsage); return ExitUsage }
	keys := map[string]bool{"--baseline-run": true, "--variant-run": true, "--workspace": true, "--state-dir": true, "--expect-workspace-hash": true, "--skill": true, "--skill-sha256": true, "--skill-source-digest": true}
	values := map[string]string{}
	jsonOut := false
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--json" {
			if jsonOut {
				return usage()
			}
			jsonOut = true
			continue
		}
		if !keys[token] || i+1 >= len(args) || values[token] != "" {
			return usage()
		}
		value := args[i+1]
		i++
		if value == "" || strings.HasPrefix(value, "-") {
			return usage()
		}
		values[token] = value
	}
	if len(values) != len(keys) || !reviewedSkillAbsolutePath(values["--workspace"]) || !reviewedSkillAbsolutePath(values["--state-dir"]) {
		return usage()
	}
	q := app.SkillReuseRunComparisonQuery{WorkspaceHash: values["--expect-workspace-hash"], BaselineRunID: domain.RunID(values["--baseline-run"]), VariantRunID: domain.RunID(values["--variant-run"]), SkillName: values["--skill"], SkillSHA256: values["--skill-sha256"], SkillSourceDigest: values["--skill-source-digest"]}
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
		fmt.Fprintln(command.Stderr, "historical matched skill reuse observations not confirmed")
		return ExitFailed
	}
	if !reviewedSkillDirectory(values["--workspace"]) || !reviewedSkillDirectory(values["--state-dir"]) {
		return failure(nil)
	}
	r, err := command.Service.ReadSkillReuseRunComparison(ctx, app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: config.Defaults()}, q)
	if err != nil || ctx.Err() != nil || r.WorkspaceHash != q.WorkspaceHash || r.Baseline.RunID != q.BaselineRunID || r.Variant.RunID != q.VariantRunID || r.SkillName != q.SkillName || r.SkillSHA256 != q.SkillSHA256 || r.SkillSourceDigest != q.SkillSourceDigest || !r.ReviewOnly || !r.EffectNotMeasured || !r.InputEquivalenceNotProven || !r.IndependentCorrectnessNotEstablished || !r.SameObservedOutput || !r.SamePracticeApprovalBasis {
		return failure(err)
	}
	if jsonOut {
		return command.writeJSONOutput("skills compare-observed-reuse", r)
	}
	fmt.Fprintf(command.Stdout, "Historical observed skill reuse: %s %s\nBaseline %s: %d explicit user approvals, %d recorded model attempts, %d external commands.\nVariant %s: %d explicit user approvals, %d recorded model attempts, %d external commands.\nObserved approval difference (variant minus baseline): %d.\n", r.SkillName, r.SkillSHA256, r.Baseline.RunID, len(r.Baseline.HumanApprovals), r.Baseline.RecordedModelAttempts, r.Baseline.ExternalCommands, r.Variant.RunID, len(r.Variant.HumanApprovals), r.Variant.RecordedModelAttempts, r.Variant.ExternalCommands, r.HumanApprovalDelta)
	fmt.Fprintln(command.Stdout, "Same frozen configuration, matching original practice approval basis and persisted observed output. Initial input equivalence and independent correctness not established; no causal effect or cost measured, no execution or authorization.")
	return ExitOK
}
