package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const completedGoalFollowupUsageV1 = "Usage: yifold task review-completed-goal-followup <parent-task-id> --result-revision 2 --expect-review-digest <sha256> --expect-decision-digest <sha256> --criterion <id> [--criterion <id> ...] --purpose <text> --max-model-requests <1..64> --total-model-requests <count*per-item> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] --json"

type completedGoalFollowupCLIArgsV1 struct {
	query                    app.CompletedGoalFollowupQueryV1
	workspace, state, config string
}

func parseCompletedGoalFollowupCLIArgsV1(args []string) (completedGoalFollowupCLIArgsV1, bool) {
	var out, zero completedGoalFollowupCLIArgsV1
	keys := map[string]bool{"--result-revision": true, "--expect-review-digest": true, "--expect-decision-digest": true, "--purpose": true, "--max-model-requests": true, "--total-model-requests": true, "--workspace": true, "--state-dir": true, "--config": false}
	vals := map[string]string{}
	seen := map[string]bool{}
	var position string
	jsonOutput := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--json" {
			if jsonOutput {
				return zero, false
			}
			jsonOutput = true
			continue
		}
		if arg == "--criterion" {
			if i+1 >= len(args) || len(out.query.CriterionIDs) >= app.GoalAggregateMaxChildrenV1 {
				return zero, false
			}
			i++
			id := args[i]
			if !contract.ValidAcceptanceIdentifier(id) || seen[id] {
				return zero, false
			}
			seen[id] = true
			out.query.CriterionIDs = append(out.query.CriterionIDs, id)
			continue
		}
		if _, known := keys[arg]; known {
			if i+1 >= len(args) || vals[arg] != "" || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return zero, false
			}
			i++
			vals[arg] = args[i]
			continue
		}
		if position != "" || strings.HasPrefix(arg, "-") {
			return zero, false
		}
		position = arg
	}
	for k, need := range keys {
		if need && vals[k] == "" {
			return zero, false
		}
	}
	if !jsonOutput || !preparedSkillCLITaskID.MatchString(position) || vals["--result-revision"] != "2" || len(out.query.CriterionIDs) == 0 {
		return zero, false
	}
	out.workspace, out.state, out.config = vals["--workspace"], vals["--state-dir"], vals["--config"]
	if !reviewedSkillAbsolutePath(out.workspace) || !reviewedSkillAbsolutePath(out.state) || (out.config != "" && !reviewedSkillAbsolutePath(out.config)) {
		return zero, false
	}
	q := &out.query
	q.SourceParentTaskID = app.TaskID(position)
	q.ResultRevision = 2
	q.ReviewDigest, q.DecisionDigest = vals["--expect-review-digest"], vals["--expect-decision-digest"]
	q.Purpose = vals["--purpose"]
	if !contract.ValidEvidenceDigest(q.ReviewDigest) || !contract.ValidEvidenceDigest(q.DecisionDigest) || !utf8.ValidString(q.Purpose) || len(q.Purpose) > 512 || strings.TrimSpace(q.Purpose) != q.Purpose || strings.ContainsFunc(q.Purpose, unicode.IsControl) || string(contract.Redact([]byte(q.Purpose))) != q.Purpose {
		return zero, false
	}
	cap, e := strconv.ParseUint(vals["--max-model-requests"], 10, 64)
	total, te := strconv.ParseUint(vals["--total-model-requests"], 10, 64)
	if e != nil || te != nil || cap < 1 || cap > 64 || total != cap*uint64(len(q.CriterionIDs)) || strconv.FormatUint(cap, 10) != vals["--max-model-requests"] || strconv.FormatUint(total, 10) != vals["--total-model-requests"] {
		return zero, false
	}
	q.ProposedMaxModelRequests, q.ProposedTotalModelRequests = cap, total
	return out, true
}

func (command Command) taskReviewCompletedGoalFollowupDraftV1(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, completedGoalFollowupUsageV1)
		return ExitOK
	}
	p, ok := parseCompletedGoalFollowupCLIArgsV1(args)
	if !ok {
		fmt.Fprintln(command.Stderr, completedGoalFollowupUsageV1)
		return ExitUsage
	}
	fail := func(err error) int {
		fmt.Fprintln(command.Stderr, "completed Goal follow-up draft not confirmed; no task or authority created")
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ExitCancelled
		}
		return ExitFailed
	}
	if ctx.Err() != nil || !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || (p.config != "" && !preparedSkillCLIConfigFile(p.config)) {
		return fail(ctx.Err())
	}
	cfg, err := command.loadConfig(p.workspace, p.config, config.Overrides{})
	if err != nil {
		return fail(err)
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	r, err := command.Service.ReviewCompletedGoalFollowupDraftV1(ctx, scope, p.query)
	if err != nil || ctx.Err() != nil || r.Version != 1 || !r.ReviewOnly || r.SourceParentTaskID != p.query.SourceParentTaskID || r.SourceResultRevision != p.query.ResultRevision ||
		r.SourceReviewDigest != p.query.ReviewDigest || r.SourceDecisionDigest != p.query.DecisionDigest || r.Purpose != p.query.Purpose ||
		r.ProposedMaxModelRequests != p.query.ProposedMaxModelRequests || r.ProposedTotalModelRequests != p.query.ProposedTotalModelRequests ||
		r.CurrentConfigFingerprint != cfg.Fingerprint() || !contract.ValidEvidenceDigest(r.Digest) || (r.Status != "drafted" && r.Status != "checks_missing") || len(r.Items) != len(p.query.CriterionIDs) {
		return fail(err)
	}
	return command.writeJSONOutput("task review-completed-goal-followup", r)
}
