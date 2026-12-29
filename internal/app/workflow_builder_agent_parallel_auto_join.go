// 已明确审阅的单次有限自动汇合；无跨进程复活、续派或自动验收。
package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// BuilderAgentParallelAutoJoinLocatorV1 只表明原授权已预留此身份，不证明 Join 已创建或存活。
type BuilderAgentParallelAutoJoinLocatorV1 struct {
	Mode     string       `json:"mode"`
	StepID   string       `json:"step_id"`
	RunID    domain.RunID `json:"run_id"`
	Deadline string       `json:"deadline"`
}

func builderParallelAutoGrantLiveV1(ctx context.Context, c workflow.BuilderAgentParallelRootsClaimV1) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	if c.AutoJoin == nil {
		return true
	}
	deadline, e := workflow.BuilderAgentParallelAutoJoinDeadlineV1(c)
	reviewed, re := time.Parse(time.RFC3339Nano, c.ReviewedAt)
	at := time.Now().UTC()
	return e == nil && re == nil && !at.Before(reviewed) && at.Before(deadline)
}

func builderParallelAutoAnchorLiveV1(ctx context.Context, s builderParallelScopeV1, info os.FileInfo, c workflow.BuilderAgentParallelRootsClaimV1) bool {
	st, e := os.Lstat(workspaceLockPath(s.scope.StateDir, s.hash))
	return e == nil && info != nil && os.SameFile(info, st) && s.unchanged() && rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) == nil && builderParallelAutoGrantLiveV1(ctx, c)
}

func builderParallelAutoSavedDraftV1(ctx context.Context, s builderParallelScopeV1, c workflow.BuilderAgentParallelRootsClaimV1) bool {
	v, e := (Service{}).ReadWorkflowBuilderVersion(ctx, s.scope, c.DraftID, c.DraftRevision)
	return e == nil && v.ID == c.DraftID && v.Revision == c.DraftRevision && v.Review.Digest == c.DraftDigest && v.Review.IntentDigest == c.IntentDigest && reflect.DeepEqual(v.Review.Draft, c.Draft)
}

// PreviewBuilderAgentParallelAutoJoinV1 冻结原 graph、三份预留身份和一次有限授权。
func (service Service) PreviewBuilderAgentParallelAutoJoinV1(ctx context.Context, scope WorkflowScope, sel BuilderAgentSelection) (BuilderAgentParallelRootsReviewV1, error) {
	v, _, _, e := service.prepareBuilderParallelRootsV1(ctx, scope, sel, nil, true)
	return v, e
}

// StartBuilderAgentParallelAutoJoinV1 只允许此原确认调用在同一工作区租约内汇合。
func (service Service) StartBuilderAgentParallelAutoJoinV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, expected string, sink EventSink) (BuilderAgentParallelJoinViewV1, error) {
	return service.startBuilderParallelAutoJoinWithHostV1(ctx, input, requested, expected, sink, nil)
}

// Only the consumed original detached-host witness can enter the same
// existing root/Join execution path; public foreground calls pass nil.
func (service Service) startBuilderParallelAutoJoinWithHostV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, expected string, sink EventSink, host *builderAutoJoinHostWitnessV1) (out BuilderAgentParallelJoinViewV1, err error) {
	if ctx == nil || requested.Claim.AutoJoin == nil || expected == "" || expected != requested.Claim.ReviewDigest {
		return out, workflow.ErrConflict
	}
	root, err := service.startBuilderParallelRootsV1(ctx, input, requested, expected, sink, host, func(runCtx context.Context, w *builderParallelWaveV1, sink EventSink) error {
		var e error
		out, e = service.startBuilderParallelAutoJoinOnLeaseV1(runCtx, input, requested, w, sink)
		return e
	})
	if out.WorkflowID == "" && root.WorkflowID != "" && root.ReviewDigest == expected {
		readCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
		defer stop()
		var e error
		out, e = service.ReadBuilderAgentParallelJoinV1(readCtx, input, requested.Claim.LaunchID)
		err = errors.Join(err, e)
	}
	return out, err
}

func (service Service) startBuilderParallelAutoJoinOnLeaseV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, w *builderParallelWaveV1, sink EventSink) (out BuilderAgentParallelJoinViewV1, err error) {
	if w == nil || ctx == nil {
		return out, workflow.ErrConflict
	}
	w.mu.Lock()
	stopped := !w.active && w.lease != nil
	w.mu.Unlock()
	s, cfg, store, r := w.s, w.cfg, w.store, w.reservation
	c := r.Claim
	if !stopped || store == nil || c.AutoJoin == nil || r.Join != nil || r.Decision != nil || !reflect.DeepEqual(c, requested.Claim) || !builderParallelAutoAnchorLiveV1(ctx, s, w.lockInfo, c) || builderAutoJoinHostAllowedV1(ctx, s, c, w.host) != nil {
		return out, workflow.ErrConflict
	}
	sel := BuilderAgentSelection{DraftID: c.DraftID, Revision: c.DraftRevision, Preset: c.ProviderPreset, LaunchID: c.LaunchID, ParallelBudget: c.Budget}
	again, scope, derived, e := service.prepareBuilderParallelRootsV1(ctx, input, sel, &c, true)
	if e != nil || !reflect.DeepEqual(again, requested) || scope.digest != s.digest || derived.Fingerprint() != cfg.Fingerprint() {
		return out, workflow.ErrConflict
	}
	current, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, c.LaunchID)
	if e != nil || !sameBuilderParallelHeadV1(current, r) {
		return out, workflow.ErrConflict
	}
	jf, e := openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	active, ae := jf.NonTerminalRuns(ctx, s.hash)
	occupied, oe := jf.Load(ctx, c.AutoJoin.Join.RunID)
	facts, fe := readBuilderParallelRootFactsV1(ctx, s, r, jf)
	ce := jf.Close()
	if ae != nil || oe != nil || fe != nil || ce != nil || len(active) != 0 || len(occupied) != 0 {
		return out, errors.Join(workflow.ErrConflict, ae, oe, fe, ce)
	}
	estimated := (len(facts.context) + len(c.Draft.Nodes[2].Goal) + 8192 + 1) / 2
	if cfg.Context.MaxPromptTokens > 0 && estimated > cfg.Context.MaxPromptTokens || cfg.Budget.MaxInputTokens > 0 && estimated > cfg.Budget.MaxInputTokens {
		return out, workflow.ErrConflict
	}
	join := workflow.BuilderAgentParallelJoinClaimV1{
		RootClaimHash: r.Event.EventHash, Roots: facts.proofs, ContextDigest: workflow.BuilderAgentParallelGoalDigestV1(facts.context), ContextBytes: int64(len(facts.context)),
		ReviewedAt: c.ReviewedAt, ValidUntil: c.ValidUntil, AutoJoinGrantDigest: c.ReviewDigest,
	}
	join.Claims[0] = c.AutoJoin.Join
	join.ReviewDigest, e = workflow.BuilderAgentParallelJoinReviewDigestV1(s.hash, join)
	if e != nil {
		return out, e
	}
	if _, e = workflow.NewBuilderAgentParallelJoinEventV1(r, join, time.Now().UTC()); e != nil {
		return out, e
	}
	// 同一排他租约内临近领取重核原身份、两根终态、未占用的第三身份和原期限。
	jf, e = openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	nowFacts, fe := readBuilderParallelRootFactsV1(ctx, s, r, jf)
	active, ae = jf.NonTerminalRuns(ctx, s.hash)
	occupied, oe = jf.Load(ctx, c.AutoJoin.Join.RunID)
	ce = jf.Close()
	if fe != nil || ae != nil || oe != nil || ce != nil || !reflect.DeepEqual(facts, nowFacts) || len(active) != 0 || len(occupied) != 0 {
		return out, errors.Join(workflow.ErrConflict, fe, ae, oe, ce)
	}
	if _, e = builderParallelJoinConfigV1(s, r); e != nil || !builderParallelAutoSavedDraftV1(ctx, s, c) || !builderParallelAutoAnchorLiveV1(ctx, s, w.lockInfo, c) || builderAutoJoinHostAllowedV1(ctx, s, c, w.host) != nil {
		return out, workflow.ErrConflict
	}
	receipt, e := store.ClaimBuilderAgentParallelJoinV1(ctx, s.hash, c.LaunchID, join, join.ReviewDigest)
	if e != nil || !receipt.Confirmed {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	r, e = store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, c.LaunchID)
	if e != nil || r.JoinEvent == nil || r.JoinEvent.EventHash != receipt.Attempted.EventHash || r.Join == nil || !reflect.DeepEqual(*r.Join, join) {
		return out, workflow.ErrConflict
	}
	return service.runBuilderParallelJoinClaimedV1(ctx, input, s, cfg, r, facts, store, w.lease, w.lockInfo, sink, w.host)
}
