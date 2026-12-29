// Exact selected original child attached-row CAS, no Workflow/Run creation.
// App must independently prove the actual selected marker and complete live
// cohort under the original child/workflow locks.
package sqlite

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

var ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1 = errors.New("original selected DAG child attachment unconfirmed; no retry or live permit")

type GoalDAGNativeSelectedChildAttachCommitV1 struct {
	AttemptedRevision                                                     uint64
	AttemptedTaskDigest, AttemptedMarkerDigest, AttemptedCreatedEventHash string
	Confirmed                                                             bool
	Current                                                               task.Task
}

func CommitGoalDAGNativeSelectedClaimAttachmentV1(ctx context.Context, path string, expected os.FileInfo, prior, draft task.Task) (GoalDAGNativeSelectedChildAttachCommitV1, error) {
	return commitGoalDAGNativeSelectedClaimAttachmentObservedV1(ctx, path, expected, prior, draft, nil)
}

func commitGoalDAGNativeSelectedClaimAttachmentObservedV1(ctx context.Context, path string, expected os.FileInfo, prior, draft task.Task, afterCommit func() error) (GoalDAGNativeSelectedChildAttachCommitV1, error) {
	var out GoalDAGNativeSelectedChildAttachCommitV1
	if ctx == nil || ctx.Err() != nil || draft.WorkflowBinding == nil || draft.WorkflowBinding.GoalDAGClaim == nil || draft.WorkflowBinding.GoalDAGClaim.NativeParent == nil || draft.WorkflowBinding.GoalDAGClaim.Attachment == nil || draft.Revision != prior.Revision {
		return out, task.ErrConflict
	}
	claim := draft.WorkflowBinding.GoalDAGClaim
	anchor, a := claim.NativeParent, claim.Attachment
	fresh := func() bool {
		now := time.Now().UTC()
		return !now.Before(a.CreatedAt) && now.Before(anchor.ExpiresAt) && now.Sub(a.CreatedAt) <= task.GoalDAGParentCapacityMaxActivationDelayV1
	}
	if !fresh() {
		return out, task.ErrConflict
	}
	next := draft
	next.Revision++
	if task.ValidateGoalParallelBatchTransitionForV1(prior, next, false, task.GoalDAGNativeSelectedClaimCASAttachV1) != nil {
		return out, task.ErrConflict
	}
	td, e := task.GoalDAGNativeSelectedAttachedTaskDigestV1(next)
	if e != nil {
		return out, e
	}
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
	out.AttemptedRevision, out.AttemptedTaskDigest, out.AttemptedMarkerDigest, out.AttemptedCreatedEventHash = next.Revision, td, a.CreatedMarkerDigest, a.CreatedEventHash
	e = store.commit(ctx, draft, nil, task.GoalDAGNativeSelectedClaimCASAttachV1)
	if ce := store.Close(); e != nil || ce != nil {
		return out, errors.Join(ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1, e, ce)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1, e)
		}
	}
	if _, e = pin.cold(); e != nil {
		return out, errors.Join(ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1, e)
	}
	current, assign, e = ReadColdTask(ctx, path, next.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(current, next) || !fresh() || ctx.Err() != nil {
		return out, errors.Join(ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1, e, ctx.Err())
	}
	exact, e := task.GoalDAGNativeSelectedAttachedTaskDigestV1(current)
	if e != nil || exact != td {
		return out, errors.Join(ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1, e)
	}
	if _, e = pin.cold(); e != nil {
		return out, errors.Join(ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1, e)
	}
	out.Confirmed, out.Current = true, current
	return out, nil
}
