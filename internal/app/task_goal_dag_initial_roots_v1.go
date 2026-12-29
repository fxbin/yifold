// 原 Goal 的首批根任务：串行持久准入、独立作用域并行执行，绝不从观察结果释放容量。
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Each result is an observation, not acceptance or a retry/dispatch permit.
type goalDAGInitialRootOutcomeV1 struct {
	TaskID  TaskID
	Outcome goalDAGRootWorkerOutcomeV1
	Err     error
}

type goalDAGInitialGrantPinV1 struct {
	parent   goalDAGObservedScopeV1
	grant    goalDAGGrantRecordV1
	grantPin goalSequenceFilePinV2
	baseInfo os.FileInfo
	lockInfo os.FileInfo
}

// Parent workspace lock is acquired only during cold admission inspection.
// Never call the existing claim/prepare/attach or worker entry under this lock.
func (service Service) inspectGoalDAGInitialGrantV1(ctx context.Context, parent goalDAGObservedScopeV1, plan GoalDAGPlanV1, digest string, initialItems []GoalDAGPreviewItemV1) (out goalDAGInitialGrantPinV1, err error) {
	if ctx == nil || ctx.Err() != nil || !validResidentDigest(digest) || parent.physical != plan.ParentScopeDigest {
		return out, ErrTaskConflict
	}
	lockPath := workspaceLockPath(parent.scope.StateDir, parent.hash)
	lockInfo, e := os.Lstat(lockPath)
	if e != nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	lease, e := lock.AcquireExistingPinned(lockPath, lockInfo)
	if e != nil {
		return out, e
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	if e = rejectResidentMiniMaxControlV1(parent.scope.StateDir); e != nil {
		return out, e
	}
	if _, e = service.recheckGoalDAGParentV1(ctx, parent, plan); e != nil {
		return out, e
	}
	if initialItems != nil {
		expected, e := plan.Digest()
		if e != nil {
			return out, e
		}
		preview, e := service.PreviewGoalDAGV1(ctx, parent.scope, plan.GoalID, plan.GoalRevision, initialItems, plan.MaxParallel)
		if e != nil || !preview.ReviewOnly || preview.Digest != expected {
			return out, errors.Join(ErrTaskConflict, e)
		}
	}
	_, control, physical, e := goalContinuationScopeV1(parent.scope)
	if e != nil || physical != parent.physical {
		return out, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return out, e
	}
	defer base.Close()
	info, e := base.Stat(".")
	if e != nil {
		return out, e
	}
	if e = requireGoalDAGParentModeClearV1(ctx, parent, plan, base); e != nil {
		return out, e
	}
	g, pin, e := readGoalDAGGrantV1(base, plan, digest)
	if e != nil || !g.active(time.Now().UTC()) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGControlBaseContainsV1(control, base, pin); e != nil {
		return out, e
	}
	if initialItems != nil {
		// This route only starts the initial wave, never redeems a previous claim
		// (including claim-only crash/unknown history or another scheduler's work).
		for _, n := range plan.Nodes {
			if e = goalDAGAbsentV1(base, goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, n.GoalCriterionID)); e != nil {
				return out, e
			}
		}
	}
	if e = parent.recheck(); e != nil || !g.active(time.Now().UTC()) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	return goalDAGInitialGrantPinV1{parent: parent, grant: g, grantPin: pin, baseInfo: info, lockInfo: lockInfo}, nil
}
func (p goalDAGInitialGrantPinV1) sameGrant(q goalDAGInitialGrantPinV1) bool {
	return sameGoalDAGLiveScopeV1(p.parent, q.parent) && p.grant == q.grant && p.grantPin.Name == q.grantPin.Name && p.baseInfo != nil && q.baseInfo != nil && os.SameFile(p.baseInfo, q.baseInfo) && p.grantPin.Info != nil && q.grantPin.Info != nil && os.SameFile(p.grantPin.Info, q.grantPin.Info) && bytes.Equal(p.grantPin.Raw, q.grantPin.Raw)
}
func (p goalDAGInitialGrantPinV1) same(q goalDAGInitialGrantPinV1) bool {
	return p.sameGrant(q) && p.lockInfo != nil && q.lockInfo != nil && os.SameFile(p.lockInfo, q.lockInfo) && p.lockInfo.Mode() == q.lockInfo.Mode()
}
func (p goalDAGInitialGrantPinV1) matchesToken(t *goalDAGAttachTokenV1) bool {
	if t == nil || t.self != t || t.witness == nil || t.witness.self != t.witness || t.witness.phase.Load() != goalDAGLiveAttachedV1 || !t.coordinatesValid() {
		return false
	}
	w := t.witness
	return p.sameGrant(goalDAGInitialGrantPinV1{parent: w.parent, grant: w.grant, grantPin: w.grantPin, baseInfo: w.baseInfo})
}

// The supplied items must be the entire original reviewed graph. Roots are
// sorted by the same canonical identity as the frozen plan, not caller order.
// Reserve at most the reviewed cap without backfilling on failed/unknown
// admission; all successful live attaches then run independently in parallel.
func (service Service) runGoalDAGInitialRootsV1(ctx context.Context, parentInput TaskScope, input GoalDAGPlanV1, grantDigest string, items []GoalDAGPreviewItemV1, onEvent EventSink) ([]goalDAGInitialRootOutcomeV1, error) {
	if ctx == nil || ctx.Err() != nil || !validResidentDigest(grantDigest) {
		return nil, ErrTaskConflict
	}
	plan, e := input.Normalize()
	if e != nil || len(items) != len(plan.Nodes) {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	items = slices.Clone(items)
	byID := make(map[TaskID]GoalDAGPreviewItemV1, len(items))
	for i := range items {
		items[i].DependsOn = slices.Clone(items[i].DependsOn)
		it := items[i]
		n, ok := goalDAGFindNodeV1(plan, it.TaskID)
		deps := slices.Clone(it.DependsOn)
		slices.Sort(deps)
		if !ok || it.Plan != n.Plan || it.GoalCriterionID != n.GoalCriterionID || !slices.Equal(deps, n.DependsOn) {
			return nil, ErrTaskConflict
		}
		if _, exists := byID[it.TaskID]; exists {
			return nil, ErrTaskConflict
		}
		byID[it.TaskID] = it
	}
	parent, e := observeGoalDAGScopeV1(parentInput)
	if e != nil {
		return nil, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return nil, e
	}
	pin, e := service.inspectGoalDAGInitialGrantV1(ctx, parent, plan, grantDigest, items)
	if e != nil {
		return nil, e
	}
	outcomes := make([]goalDAGInitialRootOutcomeV1, len(plan.Nodes))
	selected := make([]int, 0, plan.MaxParallel)
	for i, n := range plan.Nodes {
		outcomes[i].TaskID = n.TaskID
		switch {
		case len(n.DependsOn) != 0:
			outcomes[i].Outcome.Phase = "dependency_blocked"
		case len(selected) >= plan.MaxParallel:
			outcomes[i].Outcome.Phase = "capacity_deferred"
		default:
			selected = append(selected, i)
			outcomes[i].Outcome.Phase = "admission_hold"
		}
	}
	// Admission and attachment are entirely serialized; no provider has been
	// constructed yet. Never reserve replacements when a selected root fails.
	tokens := make([]*goalDAGAttachTokenV1, len(selected))
	var stopped error
	for slot, i := range selected {
		if stopped != nil {
			outcomes[i].Err = stopped
			continue
		}
		now, e := service.inspectGoalDAGInitialGrantV1(ctx, parent, plan, grantDigest, nil)
		if e != nil || !pin.same(now) {
			stopped = errors.Join(ErrTaskConflict, e)
			outcomes[i].Err = stopped
			continue
		}
		out, t, e := service.admitGoalDAGRootFirstWorkerV1(ctx, parent.scope, plan, grantDigest, byID[plan.Nodes[i].TaskID])
		outcomes[i].Outcome = out
		if e != nil || !out.Attachment.Attached {
			outcomes[i].Err = errors.Join(ErrTaskConflict, e)
			continue
		}
		if !pin.matchesToken(t) {
			if t != nil && t.self == t && t.witness != nil && t.witness.self == t.witness {
				t.witness.phase.CompareAndSwap(goalDAGLiveAttachedV1, goalDAGLiveFailedV1)
			}
			stopped = ErrTaskConflict
			outcomes[i].Outcome.Phase = "attachment_hold"
			outcomes[i].Err = stopped
			continue
		}
		tokens[slot] = t
	}
	// A changed parent lock or grant is global, not an unrelated child failure.
	// No prior successfully attached token may escape this last common gate.
	if stopped == nil {
		now, e := service.inspectGoalDAGInitialGrantV1(ctx, parent, plan, grantDigest, nil)
		if e != nil || !pin.same(now) {
			stopped = errors.Join(ErrTaskConflict, e)
		}
	}
	if stopped != nil {
		for slot, i := range selected {
			t := tokens[slot]
			if t == nil {
				continue
			}
			t.witness.phase.CompareAndSwap(goalDAGLiveAttachedV1, goalDAGLiveFailedV1)
			tokens[slot] = nil
			outcomes[i].Outcome.Phase = "attachment_hold"
			outcomes[i].Err = stopped
		}
	}
	// No parent lock is held while independent native Workers execute. All
	// actual run IDs and scopes are already reserved, no new goroutine admits.
	var wg sync.WaitGroup
	var eventMu sync.Mutex
	var sink EventSink
	if onEvent != nil {
		sink = func(e domain.Event) { eventMu.Lock(); defer eventMu.Unlock(); onEvent(e) }
	}
	for slot, i := range selected {
		t := tokens[slot]
		if t == nil {
			continue
		}
		wg.Add(1)
		go func(index int, t *goalDAGAttachTokenV1) {
			defer wg.Done()
			o := &outcomes[index]
			o.Outcome.Phase = "worker_hold"
			worker, e := service.dispatchGoalDAGFirstWorkerV1(ctx, plan, byID[o.TaskID], t, sink)
			o.Outcome.Worker = worker
			if e != nil || !worker.RunObserved || !worker.AttemptRecorded {
				o.Err = errors.Join(ErrTaskConflict, e)
				return
			}
			o.Outcome.Phase = "worker_observed"
		}(i, t)
	}
	wg.Wait()
	var combined error
	for i := range outcomes {
		combined = errors.Join(combined, outcomes[i].Err)
	}
	return outcomes, combined
}
