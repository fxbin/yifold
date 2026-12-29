// Exact native child preparation, reusing the reserved schema9 Task CAS.
// App must independently authenticate the parent and hold the original child
// workspace lease; this storage receipt is not a live execution permit.
package sqlite

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

var ErrGoalDAGNativeChildPrepareUnconfirmedV1 = errors.New("original native DAG child preparation unconfirmed; no retry or live permit")

type GoalDAGNativeChildPrepareCommitV1 struct {
	AttemptedRevision                           uint64
	AttemptedTaskDigest, AttemptedBindingDigest string
	Confirmed                                   bool
	Current                                     task.Task
}

func CommitGoalDAGNativeClaimPreparationV1(ctx context.Context, path string, expected os.FileInfo, prior, draft task.Task) (GoalDAGNativeChildPrepareCommitV1, error) {
	return commitGoalDAGNativeClaimPreparationObservedV1(ctx, path, expected, prior, draft, nil)
}

func commitGoalDAGNativeClaimPreparationObservedV1(ctx context.Context, path string, expected os.FileInfo, prior, draft task.Task, afterCommit func() error) (GoalDAGNativeChildPrepareCommitV1, error) {
	var out GoalDAGNativeChildPrepareCommitV1
	if ctx == nil || ctx.Err() != nil || draft.WorkflowBinding == nil || draft.WorkflowBinding.GoalDAGClaim == nil || draft.WorkflowBinding.GoalDAGClaim.NativeParent == nil || draft.Revision != prior.Revision {
		return out, task.ErrConflict
	}
	anchor := draft.WorkflowBinding.GoalDAGClaim.NativeParent
	fresh := func() bool {
		now := time.Now().UTC()
		return !now.Before(anchor.PreparedAt) && now.Before(anchor.ExpiresAt) && now.Sub(anchor.PreparedAt) <= task.GoalDAGParentCapacityMaxActivationDelayV1
	}
	if !fresh() {
		return out, task.ErrConflict
	}
	next := draft
	next.Revision++
	if task.ValidateGoalParallelBatchTransitionForV1(prior, next, false, task.GoalDAGClaimCASPrepareV1) != nil {
		return out, task.ErrConflict
	}
	td, e := task.GoalDAGPreparedTaskDigestV1(next)
	bd, be := task.GoalDAGPreparedBindingDigestV1(*next.WorkflowBinding)
	if e != nil || be != nil {
		return out, errors.Join(task.ErrConflict, e, be)
	}
	// Use existing private original rollback-DB physical pin primitives; never
	// create parent/child directories or DBs, and retain no unknown write permit.
	pin, e := ObserveGoalDAGParentCapacityPinV1(path, expected)
	if e != nil {
		return out, e
	}
	before, e := pin.cold()
	if e != nil {
		return out, e
	}
	current, assign, e := ReadColdTask(ctx, path, prior.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(current, prior) {
		return out, errors.Join(task.ErrConflict, e)
	}
	if e = pin.live(); e != nil {
		return out, e
	}
	store, e := OpenExistingPinned(ctx, path, before)
	if e != nil {
		return out, e
	}
	if e = pin.live(); e != nil || !fresh() || ctx.Err() != nil {
		return out, errors.Join(task.ErrConflict, e, ctx.Err(), store.Close())
	}
	out.AttemptedRevision, out.AttemptedTaskDigest, out.AttemptedBindingDigest = next.Revision, td, bd
	// Same existing strict schema9 compare-and-swap implementation, but only this
	// explicit native ingress can call it with the native parent anchor.
	e = store.commit(ctx, draft, nil, task.GoalDAGClaimCASPrepareV1)
	if ce := store.Close(); e != nil || ce != nil {
		return out, errors.Join(ErrGoalDAGNativeChildPrepareUnconfirmedV1, e, ce)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrGoalDAGNativeChildPrepareUnconfirmedV1, e)
		}
	}
	if _, e = pin.cold(); e != nil {
		return out, errors.Join(ErrGoalDAGNativeChildPrepareUnconfirmedV1, e)
	}
	current, assign, e = ReadColdTask(ctx, path, next.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(current, next) || !fresh() || ctx.Err() != nil {
		return out, errors.Join(ErrGoalDAGNativeChildPrepareUnconfirmedV1, e, ctx.Err())
	}
	if _, e = pin.cold(); e != nil {
		return out, errors.Join(ErrGoalDAGNativeChildPrepareUnconfirmedV1, e)
	}
	out.Confirmed, out.Current = true, current
	return out, nil
}
