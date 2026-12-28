package cli

// Author plan uses the original author creation parameters and
// exact reviewed request ceiling; no new execution authorization.
import (
	"context"
	"fmt"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
	"time"
)

const skillAuthorPlanCommon = "<run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --expect-workspace-hash <sha256> --command-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <original-n> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> [--json]"

func (command Command) reviewedSkillAuthorPlan(ctx context.Context, action string, args []string) int {
	mcp := action == "review-mcp-author-plan" || action == "prepare-reviewed-mcp-author-plan" || action == "read-mcp-author-plan"
	mode := action
	digestFlag := "--command-digest"
	if mcp {
		mode = strings.Replace(action, "mcp-", "", 1)
		digestFlag = "--mcp-observation-digest"
	}
	usageText := "Usage: yifold skills " + action + " " + skillAuthorPlanCommon
	extra := ""
	switch mode {
	case "review-author-plan":
	case "prepare-reviewed-author-plan":
		extra = "--expect-plan-review-digest"
	case "read-author-plan":
		extra = "--expect-plan-digest"
		usageText = "Usage: yifold skills " + action + " <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --command-digest <sha256> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> [--json]"
	default:
		return ExitUsage
	}
	if mcp {
		usageText = strings.ReplaceAll(usageText, "--command-digest", digestFlag)
		if mode == "read-author-plan" {
			usageText = strings.Replace(usageText, " --config <absolute>", "", 1)
		}
	}
	if extra != "" {
		usageText += " " + extra + " <sha256>"
	}
	usage := func() int { fmt.Fprintln(command.Stderr, usageText); return ExitUsage }
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usageText)
		return ExitOK
	}
	keys := map[string]bool{}
	for _, k := range []string{"--workspace", "--source-state-dir", "--state-dir", "--config", "--expect-workspace-hash", digestFlag, "--candidate-name", "--check-id", "--max-model-requests", "--expect-review-digest", "--accepted-at", "--reason"} {
		keys[k] = true
	}
	if mode == "read-author-plan" {
		for _, k := range []string{"--expect-workspace-hash", "--candidate-name", "--check-id", "--max-model-requests"} {
			delete(keys, k)
		}
	}
	if mcp && mode == "read-author-plan" {
		delete(keys, "--config")
	}
	if extra != "" {
		keys[extra] = true
	}
	values := map[string]string{}
	var run domain.RunID
	jsonOut := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--json" {
			if jsonOut {
				return usage()
			}
			jsonOut = true
			continue
		}
		if keys[a] {
			if i+1 >= len(args) || values[a] != "" {
				return usage()
			}
			i++
			v := args[i]
			if v == "" || strings.HasPrefix(v, "-") {
				return usage()
			}
			values[a] = v
			continue
		}
		if run != "" || strings.HasPrefix(a, "-") {
			return usage()
		}
		run = domain.RunID(a)
	}
	if len(values) != len(keys) || (mcp && !contract.ValidEvidenceDigest(values[digestFlag])) || !contract.ValidEvidenceDigest(values["--expect-review-digest"]) || (extra != "" && !contract.ValidEvidenceDigest(values[extra])) {
		return usage()
	}
	for _, k := range []string{"--workspace", "--source-state-dir", "--state-dir", "--config"} {
		if mcp && mode == "read-author-plan" && k == "--config" {
			continue
		}
		if !reviewedSkillAbsolutePath(values[k]) {
			return usage()
		}
	}
	accepted, e := time.Parse(time.RFC3339Nano, values["--accepted-at"])
	if e != nil || accepted.Location() != time.UTC || !strings.HasSuffix(values["--accepted-at"], "Z") {
		return usage()
	}
	d := app.SkillAuthorCreateDecision{ReviewDigest: values["--expect-review-digest"], AcceptedAt: accepted, Reason: values["--reason"]}
	n, ok := preparedSkillCLIRevision(values["--max-model-requests"])
	q := app.SkillAuthorDraftQuery{Learning: app.SkillLearningQuery{RunID: run, WorkspaceHash: values["--expect-workspace-hash"]}, CommandDigest: values[digestFlag], CandidateName: values["--candidate-name"], CheckID: values["--check-id"], MaxModelRequests: n}
	mq := app.SkillMCPAuthorDraftQuery{Learning: q.Learning, ObservationDigest: values[digestFlag], CandidateName: q.CandidateName, CheckID: q.CheckID, MaxModelRequests: n}
	if mode != "read-author-plan" && (!ok || (mcp && !mq.Valid()) || (!mcp && !q.Valid())) {
		return usage()
	}
	fail := func() int {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original reviewed author plan unconfirmed; read exact saved plan and task, do not retry preparation automatically")
		return ExitFailed
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	for _, k := range []string{"--workspace", "--source-state-dir", "--state-dir"} {
		if !reviewedSkillDirectory(values[k]) {
			return fail()
		}
	}
	cfg := config.Defaults()
	if !(mcp && mode == "read-author-plan") {
		if !preparedSkillCLIConfigFile(values["--config"]) {
			return fail()
		}
		cfg, e = command.loadConfig(values["--workspace"], values["--config"], config.Overrides{})
		if e != nil {
			return fail()
		}
	}
	scope := app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: cfg}
	if mode == "review-author-plan" {
		var r app.SkillAuthorPlanReview
		if mcp {
			r, e = command.Service.ReviewSkillMCPAuthorPlan(ctx, values["--source-state-dir"], scope, mq, d)
		} else {
			r, e = command.Service.ReviewSkillAuthorPlan(ctx, values["--source-state-dir"], scope, q, d)
		}
		if e != nil || ctx.Err() != nil || !r.ReviewOnly || r.OriginalAuthorReviewDigest != d.ReviewDigest || r.Plan.Definition.MaxModelRequests != n {
			return fail()
		}
		if jsonOut {
			return command.writeJSONOutput("skills "+action, r)
		}
		fmt.Fprintf(command.Stdout, "Author plan review %s\nPlan %s; original request ceiling %d. No task execution authorized.\n", r.ReviewDigest, r.Plan.Digest, n)
		return ExitOK
	}
	var r app.SkillAuthorPlanObservation
	if mode == "prepare-reviewed-author-plan" {
		if mcp {
			r, e = command.Service.PrepareSkillMCPAuthorPlan(ctx, values["--source-state-dir"], scope, mq, d, values[extra])
		} else {
			r, e = command.Service.PrepareSkillAuthorPlan(ctx, values["--source-state-dir"], scope, q, d, values[extra])
		}
		if e == nil && r.Status != "prepared_observed" {
			e = app.ErrTaskConflict
		}
	} else if mcp {
		r, e = command.Service.ReadSkillMCPAuthorPlan(ctx, values["--source-state-dir"], scope, run, values[digestFlag], d, values[extra])
	} else {
		r, e = command.Service.ReadSkillAuthorPlan(ctx, values["--source-state-dir"], scope, run, values[digestFlag], d, values[extra])
	}
	if e != nil || ctx.Err() != nil || r.OriginalAuthorReviewDigest != d.ReviewDigest || r.TaskID == "" || r.Current == nil {
		return fail()
	}
	if jsonOut {
		return command.writeJSONOutput("skills "+action, r)
	}
	fmt.Fprintf(command.Stdout, "Original author plan %s: %s\nNo Run, model, installation or approval authorized.\n", r.PlanDigest, r.Status)
	return ExitOK
}
