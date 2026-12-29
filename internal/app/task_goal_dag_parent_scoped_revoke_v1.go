//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Distinct original-owner revocation decision, never the original scope or
// graph approval. Only the trusted local callback authenticates this display.
type goalDAGParentScopedRevokeReviewV1 struct {
	Original                             goalDAGParentScopedReviewV1
	GrantDigest, ParentHead, ChallengeID string
	ParentRevision                       uint64
	LedgerHead                           contract.ScopedPermissionHeadV1
	AuthDeadline                         time.Time
}
type goalDAGParentScopedRevokeAuthenticateV1 func(context.Context, goalDAGParentScopedRevokeReviewV1) error
type goalDAGParentScopedRevokeCheckpointV1 func(string) error

const (
	goalDAGParentScopedAfterRevokeIntentV1  = "after_revoke_intent_confirmed"
	goalDAGParentScopedAfterRevokeLedgerV1  = "after_revoke_ledger_confirmed"
	goalDAGParentScopedAfterRevokePublishV1 = "after_revoke_parent_confirmed"
)

type goalDAGParentScopedRevokeIntentV1 struct {
	self   *goalDAGParentScopedRevokeIntentV1
	owner  *goalDAGParentScopedOwnerV1
	used   atomic.Bool
	review goalDAGParentScopedRevokeReviewV1
	digest string
	auth   goalDAGParentScopedRevokeAuthenticateV1
}
type goalDAGParentScopedRevokeResultV1 struct {
	ReviewOnly, Confirmed bool
	Current               task.Task
	Head                  contract.ScopedPermissionHeadV1
}

func (r *goalDAGParentScopedRevokeIntentV1) copyReview() (goalDAGParentScopedRevokeReviewV1, error) {
	q := r.review
	var e error
	q.Original, e = r.owner.intent.copyReview()
	return q, e
}
func (r *goalDAGParentScopedRevokeIntentV1) presentation() (goalDAGParentScopedRevokeReviewV1, string, error) {
	if r == nil || r.self != r || r.used.Load() {
		return goalDAGParentScopedRevokeReviewV1{}, "", ErrTaskConflict
	}
	q, e := r.copyReview()
	return q, r.digest, e
}

// Consume the same exclusive initial action latch as the cohort claim. An
// abandoned, refused, expired or uncertain revocation cannot reopen claims.
// No lease or mutex is held across the actual human authentication callback.
func (s Service) newGoalDAGParentScopedRevokeIntentV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, ttl time.Duration, auth goalDAGParentScopedRevokeAuthenticateV1) (out *goalDAGParentScopedRevokeIntentV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.held.Load() || auth == nil || ttl <= 0 || !o.claimUsed.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	defer func() {
		if out == nil {
			o.held.Store(true)
			retErr = errors.Join(retErr, errGoalDAGParentScopedHoldV1)
		}
	}()
	scopeDeadline, e := o.cohortDeadlineV1()
	if e != nil {
		return nil, e
	}
	deadline := time.Now().Add(min(ttl, task.GoalDAGParentCapacityMaxActivationDelayV1))
	if scopeDeadline.Before(deadline) {
		deadline = scopeDeadline
	}
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	i, a := o.intent, o.intent.activation
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
	if e != nil {
		return nil, e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out = nil
			retErr = errors.Join(retErr, e)
		}
	}()
	if o.checkCohortStageV1(ac, s, lease, o.current, 0, scopeDeadline) != nil {
		return nil, ErrTaskConflict
	}
	grant, e := o.grant.Digest()
	if e != nil {
		return nil, e
	}
	v, e := task.ReadGoalDAGParentCapacityV1(o.current)
	if e != nil {
		return nil, e
	}
	original, e := i.copyReview()
	if e != nil {
		return nil, e
	}
	challenge, e := scopedPermissionRandomV1("goal_scope_revoke_")
	if e != nil {
		return nil, e
	}
	review := goalDAGParentScopedRevokeReviewV1{Original: original, GrantDigest: grant, ParentHead: v.HeadDigest, ChallengeID: challenge, ParentRevision: o.current.Revision, LedgerHead: o.head, AuthDeadline: deadline}
	digest, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-scoped-revoke-review.v1", review)
	if e != nil {
		return nil, e
	}
	r := &goalDAGParentScopedRevokeIntentV1{owner: o, review: review, digest: digest, auth: auth}
	r.self = r
	return r, nil
}

func (r *goalDAGParentScopedRevokeIntentV1) exactLedger(ctx context.Context, physical *contract.ScopedPermissionLedgerEventV1) (contract.ScopedPermissionLedgerSnapshotV1, error) {
	o, i := r.owner, r.owner.intent
	h := o.head
	if physical != nil {
		h = contract.ScopedPermissionHeadV1{Sequence: physical.Sequence, Hash: physical.EventHash}
	}
	got, e := workflowsqlite.ReadScopedPermissionLedgerV1(ctx, i.path, o.pin, o.grant, h)
	if e != nil {
		return contract.ScopedPermissionLedgerSnapshotV1{}, e
	}
	if physical == nil {
		if len(got.Events) != 0 || got.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) {
			return contract.ScopedPermissionLedgerSnapshotV1{}, ErrTaskConflict
		}
	} else if len(got.Events) != 1 || !reflect.DeepEqual(got.Events[0], *physical) || !got.Snapshot.Usage.Revoked || got.Snapshot.Usage.ConsumedActions != 0 {
		return contract.ScopedPermissionLedgerSnapshotV1{}, ErrTaskConflict
	}
	return got.Snapshot, nil
}

// Preclaim only. Parent phase 0 is bound/genesis, phase1 is exact pending
// revoke (physical may still be genesis or exact revoked receipt), phase2 is
// exact published revoke. Never "adopt" a cold record or infer from absence.
func (r *goalDAGParentScopedRevokeIntentV1) exactStage(ctx context.Context, s Service, l *lock.Lock, row task.Task, phase int, ev *contract.ScopedPermissionLedgerEventV1, physical *contract.ScopedPermissionLedgerEventV1) error {
	o, i := r.owner, r.owner.intent
	a := i.activation
	if ctx == nil || ctx.Err() != nil || o.held.Load() || !time.Now().Before(r.review.AuthDeadline) || !o.grant.Review.ActiveAt(time.Now().UTC()) || l == nil || phase < 0 || phase > 2 || phase == 0 && (ev != nil || physical != nil) || phase > 0 && ev == nil || phase == 2 && physical == nil {
		return ErrTaskConflict
	}
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	selection := task.GoalDAGParentNativeSelectionV1{Roster: i.review.Roster, ScopedPermission: true}
	if l.RequireExistingPinned(lp, a.locker) != nil || a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selection) != nil {
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || v.Sequence != uint64(3+phase) || row.Revision != r.review.ParentRevision+uint64(phase) || v.NativeScope == nil || v.SharedOutput != nil || len(v.Claims) != 0 || v.ActiveSlots != 0 || v.NativeScope.Grant == nil || v.NativeScope.Pin == nil || v.NativeScope.Snapshot == nil || !reflect.DeepEqual(v.NativeScope.Selection, selection) || !reflect.DeepEqual(*v.NativeScope.Grant, o.grant) {
		return ErrTaskConflict
	}
	// Rebind the original displayed grant, native bind event and exact ledger
	// genesis on every phase; an equal-looking detached owner cannot authorize.
	grantDigest, e := o.grant.Digest()
	if e != nil || grantDigest != r.review.GrantDigest || o.head != r.review.LedgerHead || o.head.Sequence != 0 || len(row.GoalDAGParentAuthority.Events) < 3 || row.GoalDAGParentAuthority.Events[2].Kind != task.GoalDAGParentScopedPermissionBindV1 || row.GoalDAGParentAuthority.Events[2].EventHash != r.review.ParentHead || phase == 0 && v.HeadDigest != r.review.ParentHead || physical != nil && !reflect.DeepEqual(*physical, *ev) {
		return ErrTaskConflict
	}
	pin := task.GoalDAGParentScopedPermissionPinV1{Device: o.pin.Device, Inode: o.pin.Inode, DirectoryDevice: o.pin.DirectoryDevice, DirectoryInode: o.pin.DirectoryInode, ScopeKey: o.pin.ScopeKey, GrantDigest: o.pin.GrantDigest}
	if pin != *v.NativeScope.Pin {
		return ErrTaskConflict
	}
	parentSnap, e := contract.ProjectScopedPermissionLedgerV1(o.grant, nil)
	if e != nil {
		return e
	}
	if phase == 1 {
		if v.NativeScope.Pending == nil || !reflect.DeepEqual(*v.NativeScope.Pending, *ev) {
			return ErrTaskConflict
		}
	}
	if phase != 1 && v.NativeScope.Pending != nil {
		return ErrTaskConflict
	}
	if phase == 2 {
		parentSnap, e = contract.ProjectScopedPermissionLedgerV1(o.grant, []contract.ScopedPermissionLedgerEventV1{*ev})
		if e != nil {
			return e
		}
	}
	if *v.NativeScope.Snapshot != parentSnap {
		return ErrTaskConflict
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, row) || goalDAGParentClaimOriginV1(a, i.genesis, cold) != nil || i.checkChildren(ctx, s, false) != nil {
		return ErrTaskConflict
	}
	snap, e := r.exactLedger(ctx, physical)
	if e != nil {
		return e
	}
	expected := parentSnap
	if phase == 1 && physical != nil {
		expected, e = contract.ProjectScopedPermissionLedgerV1(o.grant, []contract.ScopedPermissionLedgerEventV1{*ev})
		if e != nil {
			return e
		}
	}
	if snap != expected || l.RequireExistingPinned(lp, a.locker) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selection) != nil {
		return ErrTaskConflict
	}
	if cold, e = tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, row.ID, row.Revision, v.HeadDigest); e != nil || !reflect.DeepEqual(cold, row) {
		return ErrTaskConflict
	}
	snap, e = r.exactLedger(ctx, physical)
	if e != nil || snap != expected || ctx.Err() != nil || !time.Now().Before(r.review.AuthDeadline) {
		return ErrTaskConflict
	}
	return nil
}
func (r *goalDAGParentScopedRevokeIntentV1) commit(ctx context.Context, s Service, l *lock.Lock, row task.Task, phase int, ev contract.ScopedPermissionLedgerEventV1, checkpoint goalDAGParentScopedRevokeCheckpointV1) (task.Task, error) {
	var pending, physical *contract.ScopedPermissionLedgerEventV1
	kind, label := task.GoalDAGParentScopedPermissionIntentV1, goalDAGParentScopedAfterRevokeIntentV1
	if phase == 1 {
		pending, physical = &ev, &ev
		kind, label = task.GoalDAGParentScopedPermissionPublishV1, goalDAGParentScopedAfterRevokePublishV1
	}
	if r.exactStage(ctx, s, l, row, phase, pending, physical) != nil {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil {
		return task.Task{}, e
	}
	h := contract.ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
	next, e := task.AdvanceGoalDAGParentScopedPermissionV1(row, v.HeadDigest, kind, task.GoalDAGParentScopedPermissionEvidenceV1{Head: &h, LedgerEvent: &ev}, time.Now().UTC())
	if e != nil {
		return task.Task{}, e
	}
	i, a := r.owner.intent, r.owner.intent.activation
	if l.RequireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) != nil || ctx.Err() != nil {
		return task.Task{}, ErrTaskConflict
	}
	receipt, e := tasksqlite.CommitGoalDAGParentCapacityV1(ctx, i.parentPin, row, next)
	if e != nil || !receipt.Confirmed || !reflect.DeepEqual(receipt.Current, next) {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	if checkpoint != nil && checkpoint(label) != nil {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	if r.exactStage(ctx, s, l, next, phase+1, &ev, physical) != nil {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	return next, nil
}
func (s Service) revokeGoalDAGParentScopedPermissionV1(ctx context.Context, r *goalDAGParentScopedRevokeIntentV1, challenge, digest string, checkpoint goalDAGParentScopedRevokeCheckpointV1) (out *goalDAGParentScopedRevokeResultV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || r == nil || r.self != r || r.owner == nil || r.owner.self != r.owner || r.owner.held.Load() || !r.owner.claimUsed.Load() || challenge != r.review.ChallengeID || digest != r.digest || !r.used.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	o, i := r.owner, r.owner.intent
	defer func() {
		o.held.Store(true)
		if out == nil {
			retErr = errors.Join(retErr, errGoalDAGParentScopedHoldV1)
		}
	}()
	ac, cancel := context.WithDeadline(ctx, r.review.AuthDeadline)
	defer cancel()
	a := i.activation
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	// Resolve exact original live source before prompting, then release lease.
	l, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return nil, e
	}
	priorErr := r.exactStage(ac, s, l, o.current, 0, nil, nil)
	releaseErr := l.Release()
	if priorErr != nil || releaseErr != nil {
		return nil, ErrTaskConflict
	}
	review, e := r.copyReview()
	if e != nil {
		return nil, e
	}
	if e = r.auth(ac, review); e != nil || ac.Err() != nil || !time.Now().Before(r.review.AuthDeadline) {
		return nil, ErrTaskConflict
	}
	cid, e := scopedPermissionRandomV1("consent_")
	if e != nil {
		return nil, e
	}
	proof, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-scoped-revoke-auth.v1", struct {
		Review     goalDAGParentScopedRevokeReviewV1
		ConsentID  string
		ApprovedAt time.Time
	}{r.review, cid, time.Now().UTC()})
	if e != nil {
		return nil, e
	}
	rev := contract.ScopedPermissionRevocationV1{PrincipalDigest: o.grant.PrincipalDigest, ConsentID: cid, ConsentProofDigest: proof}
	l, e = lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return nil, e
	}
	defer func() {
		if e := l.Release(); e != nil {
			out = nil
			retErr = errors.Join(retErr, e)
		}
	}()
	if r.exactStage(ac, s, l, o.current, 0, nil, nil) != nil {
		return nil, ErrTaskConflict
	}
	ev, e := contract.NewScopedPermissionLedgerEventV1(o.grant, o.head, time.Now().UTC(), nil, &rev)
	if e != nil {
		return nil, e
	}
	pending, e := r.commit(ac, s, l, o.current, 0, ev, checkpoint)
	if e != nil {
		return nil, e
	}
	if r.exactStage(ac, s, l, pending, 1, &ev, nil) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	rc, e := workflowsqlite.AppendScopedPermissionLedgerPreparedV1(ac, i.path, o.pin, o.grant, o.head, ev)
	h := contract.ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
	if e != nil || !rc.Confirmed || rc.Head != h || !reflect.DeepEqual(rc.Attempted, ev) {
		return nil, errGoalDAGParentScopedHoldV1
	}
	if checkpoint != nil && checkpoint(goalDAGParentScopedAfterRevokeLedgerV1) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	if r.exactStage(ac, s, l, pending, 1, &ev, &ev) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	published, e := r.commit(ac, s, l, pending, 1, ev, checkpoint)
	if e != nil {
		return nil, e
	}
	if r.exactStage(ac, s, l, published, 2, &ev, &ev) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	return &goalDAGParentScopedRevokeResultV1{ReviewOnly: true, Confirmed: true, Current: published, Head: h}, nil
}
