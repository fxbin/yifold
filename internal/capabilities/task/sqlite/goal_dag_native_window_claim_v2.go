package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"os"
	"reflect"
	"sync/atomic"
	"time"
)

// Prepared-row factual persistence, not a live owner or scoped ledger grant.
var ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2 = errors.New("original native window child preparation unconfirmed; retain original row, no retry or permit")

type goalDAGNativeWindowPrepareWitnessV2 struct {
	self                       *goalDAGNativeWindowPrepareWitnessV2
	used                       atomic.Bool
	parentPin, childPin        GoalDAGParentCapacityPinV1
	parent, prior, draft, next task.Task
	head                       string
}

func (w *goalDAGNativeWindowPrepareWitnessV2) consume(d task.Task) bool {
	return w != nil && w.self == w && reflect.DeepEqual(w.draft, d) && w.used.CompareAndSwap(false, true)
}
func (w *goalDAGNativeWindowPrepareWitnessV2) recheck(ctx context.Context) error {
	if w == nil || w.self != w || ctx == nil || ctx.Err() != nil || w.parentPin.file == nil || w.parentPin.dir == nil || w.childPin.file == nil || w.childPin.dir == nil || os.SameFile(w.parentPin.file, w.childPin.file) || os.SameFile(w.parentPin.dir, w.childPin.dir) || w.parentPin.path == w.childPin.path || w.parent.ID == w.prior.ID || w.parent.WorkspaceHash == w.prior.WorkspaceHash || w.childPin.live() != nil {
		return task.ErrConflict
	}
	actual, e := ReadColdGoalDAGParentCapacityV1(ctx, w.parentPin, w.parent.ID, w.parent.Revision, w.head)
	if e != nil || !reflect.DeepEqual(actual, w.parent) || w.childPin.live() != nil {
		return errors.Join(task.ErrConflict, e)
	}
	return task.ValidateGoalDAGNativeWindowPreparedFromParentV2(actual, w.head, w.prior, w.next, time.Now().UTC())
}
func windowPrepareCopyV2(v task.Task) (task.Task, error) {
	var out task.Task
	b, e := json.Marshal(v)
	if e != nil {
		return out, e
	}
	e = json.Unmarshal(b, &out)
	if e != nil || !reflect.DeepEqual(v, out) {
		return task.Task{}, errors.Join(task.ErrConflict, e)
	}
	return out, nil
}

// The App must independently witness original owner, physical scopes and
// live ledger. This method rechecks the original current parent and separate
// original pinned child rollback DB; no re-dispatch or automatic adoption.
func CommitGoalDAGNativeWindowClaimPreparationV2(ctx context.Context, parentPin GoalDAGParentCapacityPinV1, parent task.Task, head, childPath string, expected os.FileInfo, prior, draft task.Task) (GoalDAGNativeChildPrepareCommitV1, error) {
	return commitGoalDAGNativeWindowClaimPreparationObservedV2(ctx, parentPin, parent, head, childPath, expected, prior, draft, nil)
}
func commitGoalDAGNativeWindowClaimPreparationObservedV2(ctx context.Context, parentPin GoalDAGParentCapacityPinV1, parent task.Task, head, childPath string, expected os.FileInfo, prior, draft task.Task, afterCommit func() error) (GoalDAGNativeChildPrepareCommitV1, error) {
	var out GoalDAGNativeChildPrepareCommitV1
	if ctx == nil || ctx.Err() != nil || draft.Revision != prior.Revision || draft.WorkflowBinding == nil || draft.WorkflowBinding.GoalDAGClaim == nil || draft.WorkflowBinding.GoalDAGClaim.NativeParent == nil || draft.WorkflowBinding.PlanMode != task.GoalDAGNativeWindowClaimBindingModeV2 {
		return out, task.ErrConflict
	}
	p, e := windowPrepareCopyV2(parent)
	if e != nil {
		return out, e
	}
	c, e := windowPrepareCopyV2(prior)
	if e != nil {
		return out, e
	}
	d, e := windowPrepareCopyV2(draft)
	if e != nil {
		return out, e
	}
	next := d
	next.Revision++
	if e = task.ValidateGoalDAGNativeWindowPreparedFromParentV2(p, head, c, next, time.Now().UTC()); e != nil {
		return out, e
	}
	pin, e := ObserveGoalDAGParentCapacityPinV1(childPath, expected)
	if e != nil {
		return out, e
	}
	w := &goalDAGNativeWindowPrepareWitnessV2{parentPin: parentPin, childPin: pin, parent: p, prior: c, draft: d, next: next, head: head}
	w.self = w
	if e = w.recheck(ctx); e != nil {
		return out, e
	}
	before, e := pin.cold()
	if e != nil {
		return out, e
	}
	actual, assign, e := ReadColdTask(ctx, childPath, c.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(actual, c) {
		return out, errors.Join(task.ErrConflict, e)
	}
	if e = w.recheck(ctx); e != nil {
		return out, e
	}
	td, e := task.GoalDAGPreparedTaskDigestV1(next)
	bd, be := task.GoalDAGPreparedBindingDigestV1(*next.WorkflowBinding)
	if e != nil || be != nil {
		return out, errors.Join(task.ErrConflict, e, be)
	}
	store, e := OpenExistingPinned(ctx, childPath, before)
	if e != nil {
		return out, e
	}
	if e = w.recheck(ctx); e != nil {
		return out, errors.Join(e, store.Close())
	}
	store.nativeWindowPrepare = w
	out.AttemptedRevision, out.AttemptedTaskDigest, out.AttemptedBindingDigest = next.Revision, td, bd
	e = store.commit(ctx, d, nil, task.GoalDAGNativeWindowClaimCASPrepareV2)
	if ce := store.Close(); e != nil || ce != nil {
		return out, errors.Join(ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2, e, ce)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2, e)
		}
	}
	if _, e = pin.cold(); e != nil {
		return out, errors.Join(ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2, e)
	}
	actual, assign, e = ReadColdTask(ctx, childPath, next.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(actual, next) {
		return out, errors.Join(ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2, e, task.ErrConflict)
	}
	if e = w.recheck(ctx); e != nil {
		return out, errors.Join(ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2, e)
	}
	if _, e = pin.cold(); e != nil {
		return out, errors.Join(ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2, e)
	}
	out.Confirmed, out.Current = true, actual
	return out, nil
}
