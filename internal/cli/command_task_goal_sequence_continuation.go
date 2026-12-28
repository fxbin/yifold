// [INPUT]: exact original ordinary three-row handoff or immutable whole-tail review/grant.
// [OUTPUT]: review, one finite original grant, exact final C Ask or own claim-only cold facts.
// [POS]: no task/operation approval, arbitrary replanning, renewal, or automatic replay.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	goalSequenceReviewActionV2     = "review-goal-sequence-continuation"
	goalSequenceGrantActionV2      = "grant-goal-sequence-continuation"
	goalSequenceWatchActionV2      = "watch-goal-sequence-continuation"
	goalSequenceReadActionV2       = "read-goal-sequence-continuation"
	goalSequencePlanRepairActionV1 = "review-goal-sequence-plan-repair"
)

type goalSequenceCLIArgsV2 struct {
	goalDeferredCLIArgs
	b, c uint64
}

func goalSequenceUsageV2(action string) string {
	if action == goalSequenceReviewActionV2 {
		return "Usage: yifold task " + action + " <original-three-handoff.json> --b-max-model-requests <n> --c-max-model-requests <n> --total-model-requests <A+B+C> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]"
	}
	old := ""
	switch action {
	case goalSequenceGrantActionV2:
		old = goalDeferredGrantAction
	case goalSequenceWatchActionV2, goalSequencePlanRepairActionV1:
		old = goalDeferredWaitAction
	case goalSequenceReadActionV2:
		old = goalDeferredReadAction
	}
	return strings.Replace(goalDeferredUsage(old), old, action, 1)
}
func parseGoalSequenceCLIArgsV2(action string, args []string) (goalSequenceCLIArgsV2, bool) {
	var out goalSequenceCLIArgsV2
	if action != goalSequenceReviewActionV2 {
		old := ""
		switch action {
		case goalSequenceGrantActionV2:
			old = goalDeferredGrantAction
		case goalSequenceWatchActionV2, goalSequencePlanRepairActionV1:
			old = goalDeferredWaitAction
		case goalSequenceReadActionV2:
			old = goalDeferredReadAction
		default:
			return out, false
		}
		p, ok := parseGoalDeferredCLIArgs(old, args)
		out.goalDeferredCLIArgs = p
		return out, ok
	}
	keys := map[string]bool{"--workspace": true, "--state-dir": true, "--config": false, "--b-max-model-requests": true, "--c-max-model-requests": true, "--total-model-requests": true}
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--json" {
			if out.json {
				return goalSequenceCLIArgsV2{}, false
			}
			out.json = true
			continue
		}
		if _, known := keys[arg]; known {
			if i+1 >= len(args) || values[arg] != "" || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return goalSequenceCLIArgsV2{}, false
			}
			i++
			values[arg] = args[i]
			continue
		}
		if strings.HasPrefix(arg, "-") || out.file != "" || !reviewedSkillAbsolutePath(arg) {
			return goalSequenceCLIArgsV2{}, false
		}
		out.file = arg
	}
	for k, required := range keys {
		if required && values[k] == "" {
			return goalSequenceCLIArgsV2{}, false
		}
	}
	out.workspace, out.state, out.configPath = values["--workspace"], values["--state-dir"], values["--config"]
	if out.file == "" || !reviewedSkillAbsolutePath(out.workspace) || !reviewedSkillAbsolutePath(out.state) || (out.configPath != "" && !reviewedSkillAbsolutePath(out.configPath)) {
		return goalSequenceCLIArgsV2{}, false
	}
	b, bok := preparedSkillCLIRevision(values["--b-max-model-requests"])
	c, cok := preparedSkillCLIRevision(values["--c-max-model-requests"])
	total, tok := preparedSkillCLIRevision(values["--total-model-requests"])
	if !bok || !cok || !tok || total <= c || total-c <= b {
		return goalSequenceCLIArgsV2{}, false
	}
	out.b, out.c, out.total = b, c, total
	return out, true
}
func decodeGoalSequenceReviewV2(raw []byte, expected string) (app.GoalSequenceContinuationReviewV2, bool) {
	var r app.GoalSequenceContinuationReviewV2
	if !utf8.Valid(raw) || len(raw) == 0 || len(raw) > goalDeferredReviewMaxBytes || !contract.ValidEvidenceDigest(expected) {
		return r, false
	}
	normalized, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil {
		return r, false
	}
	decoder := json.NewDecoder(bytes.NewReader(normalized))
	decoder.DisallowUnknownFields()
	if e = decoder.Decode(&r); e != nil {
		return app.GoalSequenceContinuationReviewV2{}, false
	}
	canonical, e := canonicaljson.Marshal(r)
	if e != nil || !bytes.Equal(canonical, normalized) || r.Version != 2 || !r.ReviewOnly || r.Digest != expected || !contract.ValidEvidenceDigest(r.ScopeDigest) {
		return app.GoalSequenceContinuationReviewV2{}, false
	}
	unsigned := r
	unsigned.Digest = ""
	d, e := canonicaljson.Fingerprint("yifold.goal-sequence-continuation.review.v2", unsigned)
	if e != nil || d != expected {
		return app.GoalSequenceContinuationReviewV2{}, false
	}
	return r, true
}
func (command Command) goalSequenceFailureV2(action string, e error) int {
	switch action {
	case goalSequencePlanRepairActionV1:
		fmt.Fprintln(command.Stderr, "original goal plan repair not confirmed; no grant renewal or dispatch")
	case goalSequenceGrantActionV2:
		fmt.Fprintln(command.Stderr, "original three-stage grant not confirmed; use read-goal-sequence-continuation with the exact original review and grant or decision; do not retry")
	case goalSequenceWatchActionV2:
		fmt.Fprintln(command.Stderr, "original three-stage watch stopped without confirmed final Ask; use read-goal-sequence-continuation with exact original grant; do not restart or skip a claimed stage")
	default:
		fmt.Fprintln(command.Stderr, "original three-stage review or grant not confirmed")
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		return ExitCancelled
	}
	// Unconfirmed/mismatched pending must not be an approval receipt.
	var waiting *ports.WaitingApprovalError
	if e == nil || errors.As(e, &waiting) {
		return ExitFailed
	}
	return exitFor(e)
}
func validGoalSequenceObservationV2(r app.GoalSequenceContinuationReviewV2, digest string, o app.GoalSequenceContinuationObservationV2) bool {
	if o.ReviewDigest != r.Digest || o.GrantDigest != digest || o.ExpiresAt.IsZero() {
		return false
	}
	claimCount, unknown := 0, false
	for i, row := range o.Stages {
		item := r.Tail[i]
		if row.Ordinal != i+2 || row.TaskID != item.TaskID || row.CriterionID != item.CriterionID {
			return false
		}
		switch row.Status {
		case "not_claimed_at_read":
			if row.StageDigest != "" {
				return false
			}
		case "original_claim_recorded":
			if !contract.ValidEvidenceDigest(row.StageDigest) || i != claimCount {
				return false
			}
			claimCount++
		case "unconfirmed":
			if row.StageDigest != "" {
				return false
			}
			unknown = true
		default:
			return false
		}
	}
	if unknown {
		return o.Status == "unconfirmed"
	}
	if claimCount == 0 {
		return o.Status == "grant_recorded"
	}
	return o.Status == "claims_recorded"
}
func (command Command) reportGoalSequenceWatchV2(ctx context.Context, p goalSequenceCLIArgsV2, r app.GoalSequenceContinuationReviewV2, o app.GoalSequenceContinuationObservationV2, cold, v app.TaskView, e error) int {
	if ctx.Err() != nil {
		return command.goalSequenceFailureV2(goalSequenceWatchActionV2, ctx.Err())
	}
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || waiting == nil || !validGoalSequenceObservationV2(r, p.grantDigest, o) || o.Status != "claims_recorded" ||
		o.Stages[0].Status != "original_claim_recorded" || o.Stages[1].Status != "original_claim_recorded" || !reflect.DeepEqual(cold, v) || v.ID != r.Tail[1].TaskID {
		return command.goalSequenceFailureV2(goalSequenceWatchActionV2, e)
	}
	b, w := v.WorkflowBinding, v.Workflow
	anchor := r.Tail[1].Admission.Anchor
	if b == nil || w == nil || !b.Attached || b.GoalSequenceDigest != r.Original.Checkpoint.SequenceDigest ||
		b.AuthorizedRevision != anchor.TaskRevision || b.DefinitionRevision != anchor.DefinitionRevision || b.ReviewedPlanDigest != anchor.Digest ||
		b.ConfigFingerprint != r.Tail[1].Admission.ConfigFingerprint || w.WorkflowID != b.WorkflowID || w.TaskID != string(v.ID) ||
		w.PendingApproval == nil || waiting.RunID == "" || waiting.OperationID == "" || waiting.Fingerprint == "" ||
		w.PendingApproval.RunID != waiting.RunID || w.PendingApproval.OperationID != waiting.OperationID || w.PendingApproval.Fingerprint != waiting.Fingerprint {
		return command.goalSequenceFailureV2(goalSequenceWatchActionV2, nil)
	}
	return command.reportTaskExecution("task "+goalSequenceWatchActionV2, p.json, v, preparedSkillCLIError{cause: e, message: "original final selected task waiting for exact tool approval"})
}
func (command Command) taskGoalSequenceContinuationV2(ctx context.Context, action string, args []string) int {
	label := "task " + action
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalSequenceUsageV2(action))
		return ExitOK
	}
	p, ok := parseGoalSequenceCLIArgsV2(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, goalSequenceUsageV2(action))
		return ExitUsage
	}
	if ctx.Err() != nil {
		return command.goalSequenceFailureV2(action, ctx.Err())
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.file) || (p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath)) {
		return command.goalSequenceFailureV2(action, nil)
	}
	limit := int64(goalDeferredReviewMaxBytes)
	if action == goalSequenceReviewActionV2 {
		limit = app.GoalHandoffMaxBytes
	}
	raw, e := readBoundedCandidate(p.file, limit)
	if e != nil {
		return command.goalSequenceFailureV2(action, e)
	}
	var r app.GoalSequenceContinuationReviewV2
	if action != goalSequenceReviewActionV2 {
		r, ok = decodeGoalSequenceReviewV2(raw, p.decision.ReviewDigest)
		if !ok {
			fmt.Fprintln(command.Stderr, "an exact original three-stage review and digest are required")
			return ExitUsage
		}
		if p.grantDigest == "" {
			p.grantDigest, e = app.GoalSequenceContinuationGrantDigestV2(r, p.decision)
			if e != nil {
				return command.goalSequenceFailureV2(action, e)
			}
		}
	}
	cfg, e := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if e != nil {
		return command.goalSequenceFailureV2(action, e)
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	switch action {
	case goalSequenceReviewActionV2:
		r, e = command.Service.ReviewGoalSequenceContinuationV2(ctx, scope, raw, p.b, p.c, p.total)
		if ctx.Err() != nil {
			return command.goalSequenceFailureV2(action, ctx.Err())
		}
		if e != nil || r.Version != 2 || !r.ReviewOnly || !contract.ValidEvidenceDigest(r.Digest) || r.Tail[0].Admission.MaxModelRequests != p.b || r.Tail[1].Admission.MaxModelRequests != p.c || r.TotalMaxModelRequests != p.total {
			return command.goalSequenceFailureV2(action, e)
		}
		return command.writeJSONOutput(label, r)
	case goalSequenceGrantActionV2:
		g, e := command.Service.GrantGoalSequenceContinuationV2(ctx, scope, r, p.decision)
		if ctx.Err() != nil {
			return command.goalSequenceFailureV2(action, ctx.Err())
		}
		if e != nil || g.Version != 2 || g.ReviewDigest != r.Digest || g.GrantDigest != p.grantDigest || !g.AcceptedAt.Equal(p.decision.AcceptedAt) || !g.ExpiresAt.Equal(p.decision.ExpiresAt) {
			return command.goalSequenceFailureV2(action, e)
		}
		return command.writeJSONOutput(label, g)
	case goalSequencePlanRepairActionV1:
		review, e := command.Service.ReviewGoalSequencePlanRepairV1(ctx, scope, r, p.grantDigest)
		if ctx.Err() != nil {
			return command.goalSequenceFailureV2(action, ctx.Err())
		}
		if e != nil || !validGoalSequencePlanRepairCLI(r, p.grantDigest, review) {
			return command.goalSequenceFailureV2(action, e)
		}
		return command.writeJSONOutput(label, review)
	case goalSequenceReadActionV2:
		o, e := command.Service.ReadGoalSequenceContinuationV2(ctx, scope, r, p.grantDigest)
		if ctx.Err() != nil {
			return command.goalSequenceFailureV2(action, ctx.Err())
		}
		if e != nil || !validGoalSequenceObservationV2(r, p.grantDigest, o) {
			return command.goalSequenceFailureV2(action, e)
		}
		return command.writeJSONOutput(label, o)
	default:
		v, e := command.Service.WatchGoalSequenceContinuationV2(ctx, scope, r, p.grantDigest, app.GoalSequenceContinuationWatchOptionsV2{
			ReloadConfigPath: &p.configPath, OnWaiting: func(id app.TaskID) { fmt.Fprintln(command.Stderr, "waiting for exact original Task acceptance:", id) },
		})
		if ctx.Err() != nil {
			return command.goalSequenceFailureV2(action, ctx.Err())
		}
		var waiting *ports.WaitingApprovalError
		if v.ID == "" || !errors.As(e, &waiting) {
			return command.goalSequenceFailureV2(action, e)
		}
		o, readErr := command.Service.ReadGoalSequenceContinuationV2(ctx, scope, r, p.grantDigest)
		if readErr != nil {
			return command.goalSequenceFailureV2(action, readErr)
		}
		cold, readErr := command.Service.GetTask(ctx, scope, r.Tail[1].TaskID)
		if readErr != nil {
			return command.goalSequenceFailureV2(action, readErr)
		}
		return command.reportGoalSequenceWatchV2(ctx, p, r, o, cold, v, e)
	}
}

// 仅报告原授权范围内的新建议。原授权、原前缀及候选身份不随建议升级。
func validGoalSequencePlanRepairCLI(r app.GoalSequenceContinuationReviewV2, grant string, v app.GoalSequencePlanRepairReviewV1) bool {
	original := r.Original
	h := v.Handoff
	if v.Version != 1 || !v.ReviewOnly || v.OriginalReviewDigest != r.Digest || v.OriginalGrantDigest != grant ||
		v.OriginalExpiresAt.IsZero() || v.OriginalSequenceDigest != original.Checkpoint.SequenceDigest ||
		v.OriginalTotalMaxModelRequests != r.TotalMaxModelRequests || v.ProposedTotalMaxModelRequests > r.TotalMaxModelRequests ||
		len(original.Sequence.Candidates) != 3 || len(h.Sequence.Candidates) != 3 || len(v.Changes) < 1 || len(v.Changes) > 2 ||
		h.Version != original.Version || h.Checkpoint.SequenceVersion != original.Checkpoint.SequenceVersion || h.Checkpoint.Total != 3 || h.Checkpoint.AcceptedPrefix != 1 || !h.Checkpoint.ReviewOnly || h.Checkpoint.Status != "review_required" ||
		h.Checkpoint.GoalTaskID != original.Checkpoint.GoalTaskID || h.Checkpoint.GoalRevision != original.Checkpoint.GoalRevision ||
		h.Checkpoint.TaskID != r.Tail[0].TaskID || h.Checkpoint.CriterionID != r.Tail[0].CriterionID || h.Checkpoint.SequenceDigest == v.OriginalSequenceDigest || !contract.ValidEvidenceDigest(h.Checkpoint.SequenceDigest) ||
		h.Sequence.Candidates[0] != original.Sequence.Candidates[0] || !contract.ValidEvidenceDigest(v.Digest) {
		return false
	}
	unsigned := v
	unsigned.Digest = ""
	body, e := canonicaljson.Fingerprint("yifold.goal-sequence-plan-repair.review.v1", unsigned)
	if e != nil || body != v.Digest {
		return false
	}
	changes := 0
	total := r.FirstMaxModelRequests
	for i, item := range r.Tail {
		before, after := original.Sequence.Candidates[i+1], h.Sequence.Candidates[i+1]
		if before.TaskID != after.TaskID || before.CriterionID != after.CriterionID || before.Plan.TaskRevision != after.Plan.TaskRevision {
			return false
		}
		cap := item.Admission.MaxModelRequests
		if before != after {
			if changes >= len(v.Changes) {
				return false
			}
			c := v.Changes[changes]
			changes++
			if c.Ordinal != i+2 || c.TaskID != before.TaskID || c.CriterionID != before.CriterionID || c.OriginalPlan != before.Plan || c.CurrentPlan != after.Plan ||
				c.CurrentPlan.DefinitionRevision <= before.Plan.DefinitionRevision || c.CurrentPlan.Digest == before.Plan.Digest || !contract.ValidEvidenceDigest(c.CurrentPlan.Digest) || c.OriginalMaxModelRequests != cap ||
				c.CurrentMaxModelRequests == 0 || c.CurrentMaxModelRequests > cap {
				return false
			}
			cap = c.CurrentMaxModelRequests
		}
		if total > v.OriginalTotalMaxModelRequests || cap > v.OriginalTotalMaxModelRequests-total {
			return false
		}
		total += cap
	}
	return changes == len(v.Changes) && total == v.ProposedTotalMaxModelRequests
}
