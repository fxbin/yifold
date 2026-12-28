// [INPUT]: 原 A 交接、精确 B 双修订及两项逻辑额度，或原预授权审阅和明确决定。
// [OUTPUT]: 可另存的原审阅、一次本地授权、实际原 B 回执、原授权冷读。
// [POS]: 无自动首启、工具审批、再授权或补派；现有 App 原 V1 仍是实际唯一执行链。
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	goalDeferredReviewAction   = "review-deferred-goal-continuation"
	goalDeferredGrantAction    = "grant-deferred-goal-continuation"
	goalDeferredAdvanceAction  = "advance-deferred-goal-continuation"
	goalDeferredReadAction     = "read-deferred-goal-continuation"
	goalDeferredWaitAction     = "wait-deferred-goal-continuation"
	goalDeferredReviewMaxBytes = goalContinuationReviewMaxBytes
)

type goalDeferredCLIArgs struct {
	file, workspace, state, configPath string
	next                               app.GoalSequenceItem
	budget, total                      uint64
	decision                           app.GoalDeferredContinuationDecisionV1
	grantDigest                        string
	json                               bool
}

func goalDeferredUsage(action string) string {
	common := " --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]"
	decision := " --accepted-at <UTC-RFC3339Nano> --expires-at <UTC-RFC3339Nano> --reason <explicit-reason>"
	base := "Usage: yifold task " + action
	switch action {
	case goalDeferredReviewAction:
		return base + " <original-a-handoff.json> --next-task <task-id> --task-revision <n> --definition-revision <n> --max-model-requests <B> --total-model-requests <A+B>" + common
	case goalDeferredGrantAction:
		return base + " <review.json> --expect-review-digest <sha256>" + decision + common
	case goalDeferredAdvanceAction, goalDeferredWaitAction:
		return base + " <review.json> --expect-review-digest <sha256> --expect-grant-digest <sha256>" + common
	default:
		return base + " <review.json> --expect-review-digest <sha256> (--expect-grant-digest <sha256> |" + decision + ")" + common
	}
}

// 各动作只接对应明确旗标；冷读的原决定是找回既有摘要，不是另一个授权入口。
func parseGoalDeferredCLIArgs(action string, args []string) (goalDeferredCLIArgs, bool) {
	var out goalDeferredCLIArgs
	keys := map[string]bool{"--workspace": true, "--state-dir": true, "--config": false}
	switch action {
	case goalDeferredReviewAction:
		for _, key := range []string{"--next-task", "--task-revision", "--definition-revision", "--max-model-requests", "--total-model-requests"} {
			keys[key] = true
		}
	case goalDeferredGrantAction:
		for _, key := range []string{"--expect-review-digest", "--accepted-at", "--expires-at", "--reason"} {
			keys[key] = true
		}
	case goalDeferredAdvanceAction, goalDeferredWaitAction:
		keys["--expect-review-digest"], keys["--expect-grant-digest"] = true, true
	case goalDeferredReadAction:
		keys["--expect-review-digest"] = true
		for _, key := range []string{"--expect-grant-digest", "--accepted-at", "--expires-at", "--reason"} {
			keys[key] = false
		}
	default:
		return out, false
	}
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--json" {
			if out.json {
				return goalDeferredCLIArgs{}, false
			}
			out.json = true
			continue
		}
		if _, known := keys[arg]; known {
			if i+1 >= len(args) || values[arg] != "" || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return goalDeferredCLIArgs{}, false
			}
			i++
			values[arg] = args[i]
			continue
		}
		if strings.HasPrefix(arg, "-") || out.file != "" || !reviewedSkillAbsolutePath(arg) {
			return goalDeferredCLIArgs{}, false
		}
		out.file = arg
	}
	for key, required := range keys {
		if required && values[key] == "" {
			return goalDeferredCLIArgs{}, false
		}
	}
	out.workspace, out.state, out.configPath = values["--workspace"], values["--state-dir"], values["--config"]
	if out.file == "" || !reviewedSkillAbsolutePath(out.workspace) || !reviewedSkillAbsolutePath(out.state) || out.configPath != "" && !reviewedSkillAbsolutePath(out.configPath) {
		return goalDeferredCLIArgs{}, false
	}
	if action == goalDeferredReviewAction {
		r, okR := preparedSkillCLIRevision(values["--task-revision"])
		d, okD := preparedSkillCLIRevision(values["--definition-revision"])
		b, okB := preparedSkillCLIRevision(values["--max-model-requests"])
		total, okT := preparedSkillCLIRevision(values["--total-model-requests"])
		if !okR || !okD || !okB || !okT || total <= b || !preparedSkillCLITaskID.MatchString(values["--next-task"]) {
			return goalDeferredCLIArgs{}, false
		}
		out.next = app.GoalSequenceItem{TaskID: app.TaskID(values["--next-task"]), TaskRevision: r, DefinitionRevision: d}
		out.budget, out.total = b, total
		return out, true
	}
	out.decision.ReviewDigest = values["--expect-review-digest"]
	if !contract.ValidEvidenceDigest(out.decision.ReviewDigest) {
		return goalDeferredCLIArgs{}, false
	}
	out.grantDigest = values["--expect-grant-digest"]
	anyDecision := values["--accepted-at"] != "" || values["--expires-at"] != "" || values["--reason"] != ""
	if out.grantDigest != "" {
		if anyDecision || !contract.ValidEvidenceDigest(out.grantDigest) {
			return goalDeferredCLIArgs{}, false
		}
		return out, true
	}
	if action == goalDeferredAdvanceAction || action == goalDeferredWaitAction || !anyDecision {
		return goalDeferredCLIArgs{}, false
	}
	at, e := time.Parse(time.RFC3339Nano, values["--accepted-at"])
	until, ue := time.Parse(time.RFC3339Nano, values["--expires-at"])
	reason := values["--reason"]
	if e != nil || ue != nil || at.IsZero() || at.UTC().Format(time.RFC3339Nano) != values["--accepted-at"] ||
		until.UTC().Format(time.RFC3339Nano) != values["--expires-at"] || !until.Equal(at.Add(15*time.Minute)) ||
		!utf8.ValidString(reason) || strings.TrimSpace(reason) == "" || len(reason) > 512 || strings.ContainsFunc(reason, unicode.IsControl) || string(contract.Redact([]byte(reason))) != reason {
		return goalDeferredCLIArgs{}, false
	}
	out.decision.AcceptedAt, out.decision.ExpiresAt, out.decision.Reason = at.UTC(), until.UTC(), reason
	return out, true
}

// 只接受实际审阅 DTO 的规范等价 JSON；大小写别名、重复/遗漏/额外字段和篡改拒绝。
func decodeGoalDeferredReview(raw []byte, expected string) (app.GoalDeferredContinuationReviewV1, bool) {
	var r app.GoalDeferredContinuationReviewV1
	if !utf8.Valid(raw) || len(raw) == 0 || len(raw) > goalDeferredReviewMaxBytes || !contract.ValidEvidenceDigest(expected) {
		return r, false
	}
	normalized, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return r, false
	}
	decoder := json.NewDecoder(bytes.NewReader(normalized))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&r); err != nil {
		return app.GoalDeferredContinuationReviewV1{}, false
	}
	canonical, err := canonicaljson.Marshal(r)
	if err != nil || !bytes.Equal(canonical, normalized) || r.Version != 1 || !r.ReviewOnly || r.Digest != expected || !contract.ValidEvidenceDigest(r.ScopeDigest) {
		return app.GoalDeferredContinuationReviewV1{}, false
	}
	unsigned := r
	unsigned.Digest = ""
	digest, err := canonicaljson.Fingerprint("yifold.goal-deferred-continuation.review.v1", unsigned)
	if err != nil || digest != expected {
		return app.GoalDeferredContinuationReviewV1{}, false
	}
	return r, true
}
func (command Command) goalDeferredFailure(action string, err error) int {
	switch action {
	case goalDeferredGrantAction:
		fmt.Fprintln(command.Stderr, "deferred goal grant not confirmed; use read-deferred-goal-continuation with the exact original review and decision or grant digest; do not retry")
	case goalDeferredAdvanceAction, goalDeferredWaitAction:
		fmt.Fprintln(command.Stderr, "deferred goal advance not confirmed; use read-deferred-goal-continuation with the exact original grant; do not automatically retry or fall back to another start")
	default:
		fmt.Fprintln(command.Stderr, "deferred goal review or original grant not confirmed")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ExitCancelled
	}
	if err == nil {
		return ExitFailed
	}
	return exitFor(err)
}

func (command Command) taskGoalDeferredContinuation(ctx context.Context, action string, args []string) int {
	label := "task " + action
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalDeferredUsage(action))
		return ExitOK
	}
	p, valid := parseGoalDeferredCLIArgs(action, args)
	if !valid {
		fmt.Fprintln(command.Stderr, goalDeferredUsage(action))
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.file) || (p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath)) {
		return command.goalDeferredFailure(action, nil)
	}
	limit := int64(goalDeferredReviewMaxBytes)
	if action == goalDeferredReviewAction {
		limit = app.GoalHandoffMaxBytes
	}
	raw, err := readBoundedCandidate(p.file, limit)
	if err != nil {
		return command.goalDeferredFailure(action, err)
	}
	var r app.GoalDeferredContinuationReviewV1
	if action != goalDeferredReviewAction {
		r, valid = decodeGoalDeferredReview(raw, p.decision.ReviewDigest)
		if !valid {
			fmt.Fprintln(command.Stderr, "an exact original deferred goal review and digest are required")
			return ExitUsage
		}
		if p.grantDigest == "" {
			p.grantDigest, err = app.GoalDeferredContinuationGrantDigestV1(r, p.decision)
			if err != nil {
				return command.goalDeferredFailure(action, err)
			}
		}
	}
	cfg, err := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if err != nil {
		return command.goalDeferredFailure(action, err)
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	switch action {
	case goalDeferredReviewAction:
		r, err = command.Service.ReviewDeferredGoalContinuationV1(ctx, scope, raw, p.next, p.budget, p.total)
		if ctx.Err() != nil {
			return command.goalDeferredFailure(action, ctx.Err())
		}
		if err != nil || r.Version != 1 || !r.ReviewOnly || !contract.ValidEvidenceDigest(r.Digest) || r.Next.TaskID != p.next.TaskID ||
			r.Next.TaskRevision != p.next.TaskRevision || r.Next.DefinitionRevision != p.next.DefinitionRevision || r.Admission.MaxModelRequests != p.budget || r.TotalMaxModelRequests != p.total {
			return command.goalDeferredFailure(action, err)
		}
		return command.writeJSONOutput(label, r)
	case goalDeferredGrantAction:
		grant, err := command.Service.GrantDeferredGoalContinuationV1(ctx, scope, r, p.decision)
		if ctx.Err() != nil {
			return command.goalDeferredFailure(action, ctx.Err())
		}
		if err != nil || grant.Version != 1 || grant.ReviewDigest != r.Digest || grant.GrantDigest != p.grantDigest || !grant.AcceptedAt.Equal(p.decision.AcceptedAt) || !grant.ExpiresAt.Equal(p.decision.ExpiresAt) {
			return command.goalDeferredFailure(action, err)
		}
		return command.writeJSONOutput(label, grant)
	case goalDeferredReadAction:
		observed, err := command.Service.ReadDeferredGoalContinuationV1(ctx, scope, r, p.grantDigest)
		if ctx.Err() != nil {
			return command.goalDeferredFailure(action, ctx.Err())
		}
		if err != nil || !validGoalDeferredObservation(r, p.grantDigest, observed) {
			return command.goalDeferredFailure(action, err)
		}
		return command.writeJSONOutput(label, observed)
	default:
		var view app.TaskView
		if action == goalDeferredWaitAction {
			view, err = command.Service.WaitDeferredGoalContinuationV1(ctx, scope, r, p.grantDigest, app.GoalDeferredContinuationWaitOptionsV1{
				ReloadConfigPath: &p.configPath,
				OnWaiting: func() {
					fmt.Fprintln(command.Stderr, "waiting for exact source Task acceptance within the original grant window")
				},
			})
		} else {
			view, err = command.Service.AdvanceDeferredGoalContinuationV1(ctx, scope, r, p.grantDigest, nil)
		}
		if ctx.Err() != nil {
			return command.goalDeferredFailure(action, ctx.Err())
		}
		var pending *ports.WaitingApprovalError
		if err != nil && !errors.As(err, &pending) {
			return command.goalDeferredFailure(action, err)
		}
		// Original V1 derived review is authoritative only after the exact durable
		// preauthorized grant is consumed; cold-read to reject mismatched/partial return.
		observed, readErr := command.Service.ReadDeferredGoalContinuationV1(ctx, scope, r, p.grantDigest)
		if ctx.Err() != nil {
			return command.goalDeferredFailure(action, ctx.Err())
		}
		if readErr != nil {
			return command.goalDeferredFailure(action, readErr)
		}
		return command.reportGoalDeferredAdvance(ctx, action, p.json, r, p.grantDigest, observed, view, err)
	}
}

func validGoalDeferredObservation(r app.GoalDeferredContinuationReviewV1, grant string, v app.GoalDeferredContinuationObservationV1) bool {
	if v.GrantDigest != grant || v.ReviewDigest != r.Digest || v.ExpiresAt.IsZero() {
		return false
	}
	switch v.Status {
	case "grant_recorded":
		return v.DerivedReview == nil && v.Current == nil
	case "advance_reserved", "attempt_recorded":
		d := v.DerivedReview
		if d == nil || d.Next.Checkpoint.TaskID != r.Next.TaskID || d.Next.Checkpoint.CriterionID != r.NextCriterionID || !reflect.DeepEqual(d.Admission, r.Admission) {
			return false
		}
		return (v.Status == "advance_reserved" && v.Current == nil) || (v.Status == "attempt_recorded" && v.Current != nil && v.Current.ID == r.Next.TaskID)
	default:
		return false
	}
}
func (command Command) reportGoalDeferredAdvance(ctx context.Context, action string, jsonOutput bool, r app.GoalDeferredContinuationReviewV1, grant string, observed app.GoalDeferredContinuationObservationV1, view app.TaskView, err error) int {
	if ctx.Err() != nil {
		return command.goalDeferredFailure(action, ctx.Err())
	}
	var pending *ports.WaitingApprovalError
	waiting := errors.As(err, &pending)
	if err != nil && !waiting {
		return command.goalDeferredFailure(action, err)
	}
	if !validGoalDeferredObservation(r, grant, observed) || observed.Status != "attempt_recorded" || !reflect.DeepEqual(*observed.Current, view) {
		return command.goalDeferredFailure(action, nil)
	}
	b, w := view.WorkflowBinding, view.Workflow
	derived := observed.DerivedReview
	if view.ID != r.Next.TaskID || b == nil || w == nil || !b.Attached || b.GoalSequenceDigest != derived.Next.Checkpoint.SequenceDigest ||
		b.AuthorizedRevision != r.Admission.Anchor.TaskRevision || b.DefinitionRevision != r.Admission.Anchor.DefinitionRevision || b.ReviewedPlanDigest != r.Admission.Anchor.Digest ||
		b.ConfigFingerprint != r.Admission.ConfigFingerprint || w.WorkflowID != b.WorkflowID || w.TaskID != string(view.ID) ||
		(waiting && (pending == nil || pending.RunID == "" || pending.OperationID == "" || pending.Fingerprint == "" || w.PendingApproval == nil ||
			w.PendingApproval.RunID != pending.RunID || w.PendingApproval.OperationID != pending.OperationID || w.PendingApproval.Fingerprint != pending.Fingerprint)) {
		return command.goalDeferredFailure(action, nil)
	}
	if waiting {
		err = preparedSkillCLIError{cause: err, message: "original deferred next task waiting for exact tool approval"}
	}
	return command.reportTaskExecution("task "+action, jsonOutput, view, err)
}
