// 普通目标原有限 2–8 阶段的审阅、一次许可、前台观察与原领取冷读。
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
	goalSequenceReviewActionV3 = "review-goal-bounded-sequence"
	goalSequenceGrantActionV3  = "grant-goal-bounded-sequence"
	goalSequenceWatchActionV3  = "watch-goal-bounded-sequence"
	goalSequenceReadActionV3   = "read-goal-bounded-sequence"
)

type goalSequenceCLIArgsV3 struct {
	goalDeferredCLIArgs
}

func goalSequenceUsageV3(action string) string {
	if action == goalSequenceReviewActionV3 {
		return "Usage: yifold task " + action + " <original-handoff.json> --total-model-requests <exact-sum> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]"
	}
	old := ""
	switch action {
	case goalSequenceGrantActionV3:
		old = goalDeferredGrantAction
	case goalSequenceWatchActionV3:
		old = goalDeferredWaitAction
	case goalSequenceReadActionV3:
		old = goalDeferredReadAction
	}
	return strings.Replace(goalDeferredUsage(old), old, action, 1)
}
func parseGoalSequenceCLIArgsV3(action string, args []string) (goalSequenceCLIArgsV3, bool) {
	var out goalSequenceCLIArgsV3
	if action != goalSequenceReviewActionV3 {
		old := ""
		switch action {
		case goalSequenceGrantActionV3:
			old = goalDeferredGrantAction
		case goalSequenceWatchActionV3:
			old = goalDeferredWaitAction
		case goalSequenceReadActionV3:
			old = goalDeferredReadAction
		default:
			return out, false
		}
		p, ok := parseGoalDeferredCLIArgs(old, args)
		out.goalDeferredCLIArgs = p
		return out, ok
	}
	keys := map[string]bool{"--workspace": true, "--state-dir": true, "--config": false, "--total-model-requests": true}
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--json" {
			if out.json {
				return goalSequenceCLIArgsV3{}, false
			}
			out.json = true
			continue
		}
		if _, known := keys[arg]; known {
			if i+1 >= len(args) || values[arg] != "" || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return goalSequenceCLIArgsV3{}, false
			}
			i++
			values[arg] = args[i]
			continue
		}
		if strings.HasPrefix(arg, "-") || out.file != "" || !reviewedSkillAbsolutePath(arg) {
			return goalSequenceCLIArgsV3{}, false
		}
		out.file = arg
	}
	for k, required := range keys {
		if required && values[k] == "" {
			return goalSequenceCLIArgsV3{}, false
		}
	}
	out.workspace, out.state, out.configPath = values["--workspace"], values["--state-dir"], values["--config"]
	if out.file == "" || !reviewedSkillAbsolutePath(out.workspace) || !reviewedSkillAbsolutePath(out.state) || (out.configPath != "" && !reviewedSkillAbsolutePath(out.configPath)) {
		return goalSequenceCLIArgsV3{}, false
	}
	total, tok := preparedSkillCLIRevision(values["--total-model-requests"])
	if !tok || total < 2 {
		return goalSequenceCLIArgsV3{}, false
	}
	out.total = total
	return out, true
}
func decodeGoalSequenceReviewV3(raw []byte, expected string) (app.GoalSequenceContinuationReviewV3, bool) {
	var r app.GoalSequenceContinuationReviewV3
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
		return app.GoalSequenceContinuationReviewV3{}, false
	}
	canonical, e := canonicaljson.Marshal(r)
	if e != nil || !bytes.Equal(canonical, normalized) || r.Version != 3 || !r.ReviewOnly || len(r.Tail) < 1 || len(r.Tail) > 7 || len(r.Original.Sequence.Candidates) != len(r.Tail)+1 || r.Digest != expected || !contract.ValidEvidenceDigest(r.ScopeDigest) {
		return app.GoalSequenceContinuationReviewV3{}, false
	}
	unsigned := r
	unsigned.Digest = ""
	d, e := canonicaljson.Fingerprint("yifold.goal-sequence-continuation.review.v3", unsigned)
	if e != nil || d != expected {
		return app.GoalSequenceContinuationReviewV3{}, false
	}
	return r, true
}
func (command Command) goalSequenceFailureV3(action string, e error) int {
	switch action {
	case goalSequenceGrantActionV3:
		fmt.Fprintln(command.Stderr, "original bounded sequence grant not confirmed; use read-goal-bounded-sequence with the exact original review and grant or decision; do not retry")
	case goalSequenceWatchActionV3:
		fmt.Fprintln(command.Stderr, "original bounded sequence watch stopped without confirmed final Ask; use read-goal-bounded-sequence with exact original grant; do not restart or skip a claimed stage")
	default:
		fmt.Fprintln(command.Stderr, "original bounded sequence review or grant not confirmed")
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
func validGoalSequenceObservationV3(r app.GoalSequenceContinuationReviewV3, digest string, o app.GoalSequenceContinuationObservationV3) bool {
	if len(r.Tail) < 1 || len(r.Tail) > 7 || len(o.Stages) != len(r.Tail) || o.ReviewDigest != r.Digest || o.GrantDigest != digest || o.ExpiresAt.IsZero() {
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
func (command Command) reportGoalSequenceWatchV3(ctx context.Context, p goalSequenceCLIArgsV3, r app.GoalSequenceContinuationReviewV3, o app.GoalSequenceContinuationObservationV3, cold, v app.TaskView, e error) int {
	if ctx.Err() != nil {
		return command.goalSequenceFailureV3(goalSequenceWatchActionV3, ctx.Err())
	}
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || waiting == nil || !validGoalSequenceObservationV3(r, p.grantDigest, o) || o.Status != "claims_recorded" ||
		!reflect.DeepEqual(cold, v) || v.ID != r.Tail[len(r.Tail)-1].TaskID {
		return command.goalSequenceFailureV3(goalSequenceWatchActionV3, e)
	}
	for _, stage := range o.Stages {
		if stage.Status != "original_claim_recorded" {
			return command.goalSequenceFailureV3(goalSequenceWatchActionV3, nil)
		}
	}
	b, w := v.WorkflowBinding, v.Workflow
	anchor := r.Tail[len(r.Tail)-1].Admission.Anchor
	if b == nil || w == nil || !b.Attached || b.GoalSequenceDigest != r.Original.Checkpoint.SequenceDigest ||
		b.AuthorizedRevision != anchor.TaskRevision || b.DefinitionRevision != anchor.DefinitionRevision || b.ReviewedPlanDigest != anchor.Digest ||
		b.ConfigFingerprint != r.Tail[len(r.Tail)-1].Admission.ConfigFingerprint || w.WorkflowID != b.WorkflowID || w.TaskID != string(v.ID) ||
		w.PendingApproval == nil || waiting.RunID == "" || waiting.OperationID == "" || waiting.Fingerprint == "" ||
		w.PendingApproval.RunID != waiting.RunID || w.PendingApproval.OperationID != waiting.OperationID || w.PendingApproval.Fingerprint != waiting.Fingerprint {
		return command.goalSequenceFailureV3(goalSequenceWatchActionV3, nil)
	}
	return command.reportTaskExecution("task "+goalSequenceWatchActionV3, p.json, v, preparedSkillCLIError{cause: e, message: "original final selected task waiting for exact tool approval"})
}
func (command Command) taskGoalSequenceContinuationV3(ctx context.Context, action string, args []string) int {
	label := "task " + action
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalSequenceUsageV3(action))
		return ExitOK
	}
	p, ok := parseGoalSequenceCLIArgsV3(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, goalSequenceUsageV3(action))
		return ExitUsage
	}
	if ctx.Err() != nil {
		return command.goalSequenceFailureV3(action, ctx.Err())
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.file) || (p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath)) {
		return command.goalSequenceFailureV3(action, nil)
	}
	limit := int64(goalDeferredReviewMaxBytes)
	if action == goalSequenceReviewActionV3 {
		limit = app.GoalHandoffMaxBytes
	}
	raw, e := readBoundedCandidate(p.file, limit)
	if e != nil {
		return command.goalSequenceFailureV3(action, e)
	}
	var r app.GoalSequenceContinuationReviewV3
	if action != goalSequenceReviewActionV3 {
		r, ok = decodeGoalSequenceReviewV3(raw, p.decision.ReviewDigest)
		if !ok {
			fmt.Fprintln(command.Stderr, "an exact original bounded sequence review and digest are required")
			return ExitUsage
		}
		if p.grantDigest == "" {
			p.grantDigest, e = app.GoalSequenceContinuationGrantDigestV3(r, p.decision)
			if e != nil {
				return command.goalSequenceFailureV3(action, e)
			}
		}
	}
	cfg, e := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if e != nil {
		return command.goalSequenceFailureV3(action, e)
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	switch action {
	case goalSequenceReviewActionV3:
		r, e = command.Service.ReviewGoalSequenceContinuationV3(ctx, scope, raw, p.total)
		if ctx.Err() != nil {
			return command.goalSequenceFailureV3(action, ctx.Err())
		}
		if e != nil || r.Version != 3 || !r.ReviewOnly || !contract.ValidEvidenceDigest(r.Digest) || len(r.Tail) < 1 || len(r.Tail) > 7 || r.TotalMaxModelRequests != p.total {
			return command.goalSequenceFailureV3(action, e)
		}
		return command.writeJSONOutput(label, r)
	case goalSequenceGrantActionV3:
		g, e := command.Service.GrantGoalSequenceContinuationV3(ctx, scope, r, p.decision)
		if ctx.Err() != nil {
			return command.goalSequenceFailureV3(action, ctx.Err())
		}
		if e != nil || g.Version != 3 || g.ReviewDigest != r.Digest || g.GrantDigest != p.grantDigest || !g.AcceptedAt.Equal(p.decision.AcceptedAt) || !g.ExpiresAt.Equal(p.decision.ExpiresAt) {
			return command.goalSequenceFailureV3(action, e)
		}
		return command.writeJSONOutput(label, g)
	case goalSequenceReadActionV3:
		o, e := command.Service.ReadGoalSequenceContinuationV3(ctx, scope, r, p.grantDigest)
		if ctx.Err() != nil {
			return command.goalSequenceFailureV3(action, ctx.Err())
		}
		if e != nil || !validGoalSequenceObservationV3(r, p.grantDigest, o) {
			return command.goalSequenceFailureV3(action, e)
		}
		return command.writeJSONOutput(label, o)
	default:
		v, e := command.Service.WatchGoalSequenceContinuationV3(ctx, scope, r, p.grantDigest, app.GoalSequenceContinuationWatchOptionsV2{
			ReloadConfigPath: &p.configPath, OnWaiting: func(id app.TaskID) { fmt.Fprintln(command.Stderr, "waiting for exact original Task acceptance:", id) },
		})
		if ctx.Err() != nil {
			return command.goalSequenceFailureV3(action, ctx.Err())
		}
		var waiting *ports.WaitingApprovalError
		if v.ID == "" || !errors.As(e, &waiting) {
			return command.goalSequenceFailureV3(action, e)
		}
		o, readErr := command.Service.ReadGoalSequenceContinuationV3(ctx, scope, r, p.grantDigest)
		if readErr != nil {
			return command.goalSequenceFailureV3(action, readErr)
		}
		cold, readErr := command.Service.GetTask(ctx, scope, r.Tail[len(r.Tail)-1].TaskID)
		if readErr != nil {
			return command.goalSequenceFailureV3(action, readErr)
		}
		return command.reportGoalSequenceWatchV3(ctx, p, r, o, cold, v, e)
	}
}
