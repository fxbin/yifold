//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// One live scoped-only original cohort. The issued owner row is an historical
// genesis receipt; this private factual complete claim receipt supersedes it.
// No child preparation, dispatch, native Run, cold constructor or token.
type goalDAGParentScopedCohortV1 struct {
	self     *goalDAGParentScopedCohortV1
	owner    *goalDAGParentScopedOwnerV1
	current  task.Task
	claims   []task.GoalDAGParentCapacityClaimViewV1
	deadline time.Time
}
type goalDAGParentScopedClaimCheckpointV1 func(task.ID, int) error

func (o *goalDAGParentScopedOwnerV1) cohortDeadlineV1() (time.Time, error) {
	if o == nil || o.self != o || o.held.Load() || o.intent == nil || o.intent.self != o.intent || !o.intent.used.Load() || o.grant.Validate() != nil {
		return time.Time{}, ErrTaskConflict
	}
	review := o.intent.review
	// AuthDeadline retains the original monotonic origin. Translate the exact
	// reviewed UTC expiry on that origin, never reconstruct from the cold clock.
	if review.AuthDeadline.IsZero() || !o.grant.Review.ExpiresAt.Equal(review.Review.ExpiresAt) || review.Review.ExpiresAt.Before(review.AuthDeadline.UTC()) || !reflect.DeepEqual(o.grant.Review, review.Review) {
		return time.Time{}, ErrTaskConflict
	}
	end := review.AuthDeadline.Add(review.Review.ExpiresAt.Sub(review.AuthDeadline.UTC()))
	if !time.Now().Before(end) || !o.grant.Review.ActiveAt(time.Now().UTC()) {
		return time.Time{}, ErrTaskConflict
	}
	return end, nil
}
func (o *goalDAGParentScopedOwnerV1) checkCohortStageV1(ctx context.Context, s Service, lease *lock.Lock, row task.Task, completed int, deadline time.Time) error {
	if o == nil || o.self != o || o.held.Load() || ctx == nil || ctx.Err() != nil || lease == nil || !time.Now().Before(deadline) || !o.grant.Review.ActiveAt(time.Now().UTC()) {
		return ErrTaskConflict
	}
	i, a := o.intent, o.intent.activation
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	selection := task.GoalDAGParentNativeSelectionV1{Roster: i.review.Roster, ScopedPermission: true}
	if lease.RequireExistingPinned(lp, a.locker) != nil || a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selection) != nil {
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || v.Sequence != uint64(3+completed) || v.NativeScope == nil || v.SharedOutput != nil || v.NativeScope.Pending != nil || v.NativeScope.Grant == nil || v.NativeScope.Pin == nil || v.NativeScope.Snapshot == nil || v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || v.NativeScope.Snapshot.Head != o.head || o.head.Sequence != 0 || !v.NativeScope.Selection.ScopedPermission || v.NativeScope.Selection.SharedOutput || !reflect.DeepEqual(v.NativeScope.Selection.Roster, i.review.Roster) || !reflect.DeepEqual(*v.NativeScope.Grant, o.grant) || completed < 0 || completed > len(i.review.Roster.Members) || len(v.Claims) != completed || v.ActiveSlots != completed {
		return ErrTaskConflict
	}
	expected := task.GoalDAGParentScopedPermissionPinV1{Device: o.pin.Device, Inode: o.pin.Inode, DirectoryDevice: o.pin.DirectoryDevice, DirectoryInode: o.pin.DirectoryInode, ScopeKey: o.pin.ScopeKey, GrantDigest: o.pin.GrantDigest}
	if *v.NativeScope.Pin != expected {
		return ErrTaskConflict
	}
	// Exact ordered original prefix of the static cohort, with no extra claims,
	// park, or earlier Ask. Partial admission never yields a cohort.
	for j, member := range i.review.Roster.Members {
		fact, fe := i.review.Roster.CurrentWorkerClaim(row, member.Subject)
		if j < completed {
			if fe != nil || fact.TaskID != task.ID(member.Subject.TaskID) || fact.Parked || fact.LastAsk != nil || fact.ClaimDigest == "" || fact.NodeDigest != member.NodeDigest || fact.PhysicalScopeDigest != member.PhysicalScopeDigest {
				return ErrTaskConflict
			}
		} else if fe == nil {
			return ErrTaskConflict
		}
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, row) || goalDAGParentClaimOriginV1(a, i.genesis, cold) != nil || !i.ledgerExact(ctx, o.grant, o.pin, o.head) || i.checkChildren(ctx, s, false) != nil {
		return ErrTaskConflict
	}
	// No child has been modified or contacted; repeat original physical and
	// selected/unselected ledger observations immediately before next CAS/return.
	if lease.RequireExistingPinned(lp, a.locker) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selection) != nil || !i.ledgerExact(ctx, o.grant, o.pin, o.head) || ctx.Err() != nil || !time.Now().Before(deadline) {
		return ErrTaskConflict
	}
	after, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(after, row) || lease.RequireExistingPinned(lp, a.locker) != nil {
		return ErrTaskConflict
	}
	return nil
}

// Sequential, not a database atomic batch. Only all-original readback after
// every exact single-row CAS yields the private cohort. Unknown or partial
// outcomes poison the original one-use owner and retain recorded claims.
func (s Service) claimGoalDAGParentScopedCohortV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, checkpoint goalDAGParentScopedClaimCheckpointV1) (out *goalDAGParentScopedCohortV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.held.Load() || !o.claimUsed.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	defer func() {
		if out == nil {
			o.held.Store(true)
			retErr = errors.Join(retErr, errGoalDAGParentScopedHoldV1)
		}
	}()
	deadline, e := o.cohortDeadlineV1()
	if e != nil {
		return nil, e
	}
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	i, a := o.intent, o.intent.activation
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	selection := task.GoalDAGParentNativeSelectionV1{Roster: i.review.Roster, ScopedPermission: true}
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return nil, e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out = nil
			retErr = errors.Join(retErr, e)
		}
	}()
	row := o.current
	if o.checkCohortStageV1(ac, s, lease, row, 0, deadline) != nil {
		return nil, ErrTaskConflict
	}
	for j, member := range i.review.Roster.Members {
		v, e := task.ReadGoalDAGParentCapacityV1(row)
		if e != nil {
			return nil, e
		}
		id := task.ID(member.Subject.TaskID)
		next, e := task.AdvanceGoalDAGParentCapacityV1(row, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, id, nil, time.Now().UTC())
		if e != nil {
			return nil, e
		}
		if lease.RequireExistingPinned(lp, a.locker) != nil || ac.Err() != nil || !time.Now().Before(deadline) || goalDAGParentUnselectedLedgerAbsentV1(ac, a, selection) != nil || !i.ledgerExact(ac, o.grant, o.pin, o.head) {
			return nil, ErrTaskConflict
		}
		receipt, e := tasksqlite.CommitGoalDAGParentCapacityV1(ac, i.parentPin, row, next)
		if e != nil || !receipt.Confirmed || !reflect.DeepEqual(receipt.Current, next) {
			return nil, errGoalDAGParentScopedHoldV1
		}
		if checkpoint != nil && checkpoint(id, j+1) != nil {
			return nil, errGoalDAGParentScopedHoldV1
		}
		if o.checkCohortStageV1(ac, s, lease, next, j+1, deadline) != nil {
			return nil, errGoalDAGParentScopedHoldV1
		}
		row = next
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || len(v.Claims) != len(i.review.Roster.Members) || o.checkCohortStageV1(ac, s, lease, row, len(v.Claims), deadline) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	cohort := &goalDAGParentScopedCohortV1{owner: o, current: row, claims: v.Claims, deadline: deadline}
	cohort.self = cohort
	return cohort, nil
}
