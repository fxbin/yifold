//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Private synthetic native parent owner. No production reviewer identity mint,
// cold constructor or route. Exact original native coordinate provenance is
// supplied by a trusted isolated fixture; current source is reopened and read
// independently from its pinned original physical journal (no hot WAL bypass).
type goalDAGParentBudgetReviewV1 struct {
	Review                           contract.SharedModelOutputBudgetReviewV1
	Members                          []task.GoalDAGParentSharedOutputMemberV1
	Challenge, Principal, ParentHead string
	ParentRevision                   uint64
	ExpiresAt, AuthDeadline          time.Time
}
type goalDAGParentBudgetAuthenticateV1 func(context.Context, goalDAGParentBudgetReviewV1) error

// Test-only trusted identity observation. Nil means explicitly original not-created
// and is only accepted when the whole original native journal slot is absent.
type goalDAGParentBudgetJournalIdentityV1 func(context.Context, task.ID) (os.FileInfo, error)
type goalDAGParentBudgetCheckpointV1 func(string) error

const (
	goalDAGBudgetAfterIssueV1    = "after_issue_confirmed"
	goalDAGBudgetAfterCreateV1   = "after_ledger_create_confirmed"
	goalDAGBudgetAfterBindV1     = "after_ledger_bind_confirmed"
	goalDAGBudgetBeforePublishV1 = "after_ledger_event_before_parent_publish"
	goalDAGBudgetAfterPublishV1  = "after_parent_publish_confirmed"
)

type goalDAGParentBudgetIntentV1 struct {
	self            *goalDAGParentBudgetIntentV1
	used            atomic.Bool
	activation      *goalDAGParentActivationV1
	row             task.Task
	review          goalDAGParentBudgetReviewV1
	authenticate    goalDAGParentBudgetAuthenticateV1
	sourceIdentity  goalDAGParentBudgetJournalIdentityV1
	nativeSelection *goalDAGParentNativeBudgetSelectionV1
	reviewClock     time.Time
}
type goalDAGParentBudgetOwnerV1 struct {
	self        *goalDAGParentBudgetOwnerV1
	intent      *goalDAGParentBudgetIntentV1
	mandate     task.GoalDAGParentSharedOutputMandateV1
	parentPin   tasksqlite.GoalDAGParentCapacityPinV1
	ledgerPath  string
	identity    sharedModelOutputParentIdentityV1
	current     atomic.Pointer[task.Task]
	held        atomic.Bool
	mutation    sync.Mutex
	sourceMu    sync.Mutex
	journalPins map[task.ID]os.FileInfo
	checkpoint  goalDAGParentBudgetCheckpointV1
}
type goalDAGParentBudgetMutationV1 struct {
	owner  *goalDAGParentBudgetOwnerV1
	lease  *lock.Lock
	active atomic.Bool
}
type goalDAGParentBudgetMutationKeyV1 struct{}

var _ sharedModelOutputParentGateV1 = (*goalDAGParentBudgetOwnerV1)(nil)

func cloneGoalDAGParentBudgetReviewV1(r goalDAGParentBudgetReviewV1) goalDAGParentBudgetReviewV1 {
	r.Review.Participants = slices.Clone(r.Review.Participants)
	r.Members = slices.Clone(r.Members)
	return r
}
func (s Service) newGoalDAGParentBudgetIntentV1(ctx context.Context, a *goalDAGParentActivationV1, result goalDAGParentActivationResultV1, r contract.SharedModelOutputBudgetReviewV1, members []task.GoalDAGParentSharedOutputMemberV1, ttl time.Duration, auth goalDAGParentBudgetAuthenticateV1, sourceIdentity goalDAGParentBudgetJournalIdentityV1) (*goalDAGParentBudgetIntentV1, error) {
	if ctx == nil || ctx.Err() != nil || a == nil || a.self != a || !a.used.Load() || !result.ReviewOnly || !result.Confirmed || auth == nil || sourceIdentity == nil || ttl <= 0 {
		return nil, ErrTaskConflict
	}
	row := result.Current
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || v.Sequence != 0 || v.HeadDigest != result.AttemptedHead || row.Revision != result.AttemptedRevision || row.GoalDAGParentAuthority.Mandate.GraphDigest != a.review.GraphDigest || row.GoalDAGParentAuthority.Mandate.Principal != a.review.Principal {
		return nil, ErrTaskConflict
	}
	original, e := task.OriginalGoalDAGParentCapacityTaskV1(row)
	if e != nil || !reflect.DeepEqual(original, a.origin) {
		return nil, ErrTaskConflict
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		return nil, e
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, pin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, row) || goalDAGParentClaimOriginV1(a, result, cold) != nil || goalDAGParentClaimScopePinsV1(a) != nil {
		return nil, ErrTaskConflict
	}
	if e = a.pristineExternal(ctx); e != nil {
		return nil, e
	}
	if e = a.recheckChildren(ctx, s); e != nil {
		return nil, e
	}
	reviewClock := time.Now()
	now := reviewClock.UTC()
	expires := now.Add(ttl)
	if expires.After(row.GoalDAGParentAuthority.Mandate.ExpiresAt) {
		return nil, ErrTaskConflict
	}
	deadline := now.Add(min(ttl, task.GoalDAGParentCapacityMaxActivationDelayV1))
	challenge, e := scopedPermissionRandomV1("goal_budget_")
	if e != nil {
		return nil, e
	}
	review := cloneGoalDAGParentBudgetReviewV1(goalDAGParentBudgetReviewV1{Review: r, Members: members, Challenge: challenge, Principal: a.review.Principal, ParentHead: v.HeadDigest, ParentRevision: row.Revision, ExpiresAt: expires, AuthDeadline: deadline})
	dummy, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-budget-review-only.v1", review)
	if e != nil {
		return nil, e
	}
	if _, e = task.NewGoalDAGParentSharedOutputMandateV1(row.GoalDAGParentAuthority.Mandate, review.Review, review.Members, review.Principal, dummy, now, expires); e != nil {
		return nil, e
	}
	i := &goalDAGParentBudgetIntentV1{activation: a, row: cold, review: review, authenticate: auth, sourceIdentity: sourceIdentity, reviewClock: reviewClock}
	i.self = i
	return i, nil
}
func (i *goalDAGParentBudgetIntentV1) presentation() (goalDAGParentBudgetReviewV1, error) {
	if i == nil || i.self != i || i.used.Load() {
		return goalDAGParentBudgetReviewV1{}, ErrTaskConflict
	}
	return cloneGoalDAGParentBudgetReviewV1(i.review), nil
}
func (o *goalDAGParentBudgetOwnerV1) child(id task.ID) (goalDAGObservedScopeV1, bool) {
	a := o.intent.activation
	for n, item := range a.items {
		if item.TaskID == id {
			return a.children[n], true
		}
	}
	return goalDAGObservedScopeV1{}, false
}
func (o *goalDAGParentBudgetOwnerV1) sources(ctx context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
	if o == nil || o.self != o || o.held.Load() || ctx == nil || ctx.Err() != nil {
		return nil, ErrTaskConflict
	}
	o.sourceMu.Lock()
	defer o.sourceMu.Unlock()
	var out []workflowsqlite.SharedModelOutputLedgerSourceV1
	for i, b := range o.mandate.Members {
		p := o.mandate.Review.Participants[i]
		child, ok := o.child(b.TaskID)
		if !ok || child.recheck() != nil || child.hash != p.WorkspaceHash || child.physical != p.PhysicalScopeDigest {
			return nil, ErrTaskConflict
		}
		path := goalDAGWorkerJournalPathV1(child)
		pin, e := o.intent.sourceIdentity(ctx, b.TaskID)
		if e != nil {
			return nil, e
		}
		previous := o.journalPins[b.TaskID]
		src := workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: p.ID, PhysicalScopeDigest: p.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1}
		if pin == nil {
			if previous != nil {
				return nil, ErrTaskConflict
			}
			for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
				if _, e = os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
					return nil, ErrTaskConflict
				}
			}
		} else {
			// Exact registered original journal, private file and physical root; no
			// automatic discovery/rebind if a file appear/disappear or is replaced.
			actual, e := goalDAGWorkerJournalObjectV1(child)
			if e != nil || !sameExperienceFileV1(pin, actual) || (previous != nil && (!os.SameFile(previous, actual) || previous.Mode() != actual.Mode())) {
				return nil, ErrTaskConflict
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, path, actual)
			if e != nil {
				return nil, e
			}
			ids, ie := j.RunIDs(ctx)
			ev, le := j.Load(ctx, p.RunID)
			e = errors.Join(ie, le, j.Close())
			if e != nil {
				return nil, e
			}
			allowed := map[string]bool{}
			for k, m := range o.mandate.Members {
				if m.TaskID == b.TaskID {
					allowed[string(o.mandate.Review.Participants[k].RunID)] = true
				}
			}
			for _, id := range ids {
				if !allowed[string(id)] {
					return nil, ErrTaskConflict
				}
			}
			after, e := goalDAGWorkerJournalObjectV1(child)
			if e != nil || !sameExperienceFileV1(actual, after) || child.recheck() != nil {
				return nil, ErrTaskConflict
			}
			o.journalPins[b.TaskID] = actual
			if len(ev) != 0 {
				src.State = workflowsqlite.SharedModelOutputLedgerSourcePresentV1
				src.Events = ev
			}
		}
		out = append(out, src)
	}
	return out, nil
}
func (o *goalDAGParentBudgetOwnerV1) parentPath() string {
	a := o.intent.activation
	return workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
}
func (o *goalDAGParentBudgetOwnerV1) requireParentLease(ctx context.Context, l *lock.Lock) error {
	if o == nil || o.self != o || o.held.Load() || ctx == nil || ctx.Err() != nil || l == nil {
		return ErrTaskConflict
	}
	a := o.intent.activation
	if e := l.RequireExistingPinned(o.parentPath(), a.locker); e != nil {
		return e
	}
	if o.intent.nativeSelection != nil {
		if _, e := o.intent.nativeSelection.deadlineV1(o.intent, false); e != nil {
			return e
		}
	}
	if o.intent.nativeSelection != nil && o.intent.nativeSelection.oppositeAbsentV1(ctx, o.intent) != nil {
		return ErrTaskConflict
	}
	return a.pristineExternal(ctx)
}
func (o *goalDAGParentBudgetOwnerV1) exactRow(ctx context.Context, l *lock.Lock, row task.Task) error {
	if e := o.requireParentLease(ctx, l); e != nil {
		return e
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil {
		return e
	}
	actual, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, o.parentPin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(actual, row) {
		return ErrTaskConflict
	}
	return o.requireParentLease(ctx, l)
}
func (o *goalDAGParentBudgetOwnerV1) commit(ctx context.Context, l *lock.Lock, prior, next task.Task, phase string) error {
	if e := o.exactRow(ctx, l, prior); e != nil {
		return e
	}
	r, e := tasksqlite.CommitGoalDAGParentCapacityV1(ctx, o.parentPin, prior, next)
	if e != nil || !r.Confirmed || !reflect.DeepEqual(r.Current, next) {
		o.held.Store(true)
		return errSharedModelOutputGateHoldV1
	}
	if o.checkpoint != nil && phase != "" && o.checkpoint(phase) != nil {
		o.held.Store(true)
		return errSharedModelOutputGateHoldV1
	}
	if e = o.exactRow(ctx, l, next); e != nil {
		o.held.Store(true)
		return e
	}
	x := next
	o.current.Store(&x)
	return nil
}
func (s Service) issueGoalDAGParentBudgetV1(ctx context.Context, i *goalDAGParentBudgetIntentV1, challenge string, checkpoint goalDAGParentBudgetCheckpointV1) (out *goalDAGParentBudgetOwnerV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || i == nil || i.self != i || challenge != i.review.Challenge || !i.used.CompareAndSwap(false, true) || !time.Now().Before(i.review.AuthDeadline) {
		return nil, ErrTaskConflict
	}
	authDeadline := i.review.AuthDeadline
	if i.nativeSelection != nil {
		var e error
		authDeadline, e = i.nativeSelection.deadlineV1(i, true)
		if e != nil {
			return nil, e
		}
	}
	authCtx, cancel := context.WithDeadline(ctx, authDeadline)
	defer cancel()
	if i.nativeSelection != nil && i.nativeSelection.oppositeAbsentV1(authCtx, i) != nil {
		return nil, ErrTaskConflict
	}
	if e := i.authenticate(authCtx, cloneGoalDAGParentBudgetReviewV1(i.review)); e != nil || authCtx.Err() != nil {
		return nil, ErrTaskConflict
	}
	approved := time.Now().UTC()
	if !approved.Before(i.review.AuthDeadline) {
		return nil, ErrTaskConflict
	}
	proof, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-budget-auth.v1", struct {
		Review     goalDAGParentBudgetReviewV1
		ApprovedAt time.Time
	}{i.review, approved})
	if e != nil {
		return nil, e
	}
	if i.nativeSelection != nil {
		proof, e = i.nativeSelection.authProofV1(i, proof)
		if e != nil {
			return nil, e
		}
	}
	m, e := task.NewGoalDAGParentSharedOutputMandateV1(i.row.GoalDAGParentAuthority.Mandate, i.review.Review, i.review.Members, i.review.Principal, proof, approved, i.review.ExpiresAt)
	if e != nil {
		return nil, e
	}
	a := i.activation
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		return nil, e
	}
	name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(i.row.ID), m.Review.OwnerScopeDigest)
	if e != nil {
		return nil, e
	}
	path := filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), name)
	o := &goalDAGParentBudgetOwnerV1{intent: i, mandate: m, parentPin: pin, ledgerPath: path, journalPins: map[task.ID]os.FileInfo{}, checkpoint: checkpoint}
	o.self = o
	original := i.row
	o.current.Store(&original)
	l, e := lock.AcquireExistingPinned(o.parentPath(), a.locker)
	if e != nil {
		return nil, e
	}
	defer func() {
		if e := l.Release(); e != nil {
			o.held.Store(true)
			out = nil
			retErr = errors.Join(retErr, errSharedModelOutputGateHoldV1)
		}
	}()
	if e = o.exactRow(authCtx, l, i.row); e != nil {
		return nil, e
	}
	if e = a.recheckChildren(authCtx, s); e != nil {
		return nil, e
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
			return nil, ErrTaskConflict
		}
	}
	sources, e := o.sources(authCtx)
	if e != nil {
		return nil, e
	}
	for _, v := range sources {
		if v.State != workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1 || len(v.Events) != 0 {
			return nil, ErrTaskConflict
		}
	}
	prior, head := i.row, i.review.ParentHead
	if i.nativeSelection != nil {
		prior, head, e = i.nativeSelection.declareV1(authCtx, s, o, l, m)
		if e != nil {
			return nil, e
		}
	}
	next, e := task.AdvanceGoalDAGParentSharedOutputV1(prior, head, task.GoalDAGParentSharedOutputIssueV1, task.GoalDAGParentSharedOutputEvidenceV1{Mandate: &m}, time.Now().UTC())
	if e != nil {
		return nil, e
	}
	if e = o.commit(authCtx, l, prior, next, goalDAGBudgetAfterIssueV1); e != nil {
		return nil, e
	}
	// The only Create call, after native tombstone readback. Any failure burns
	// the still-existing original parent issue event; no retry or cleanup.
	lp, g, e := workflowsqlite.CreateSharedModelOutputLedgerV1(authCtx, path, a.dirs[2], string(i.row.ID), m.Review, o.sources)
	if e != nil {
		o.held.Store(true)
		return nil, errSharedModelOutputGateHoldV1
	}
	if checkpoint != nil && checkpoint(goalDAGBudgetAfterCreateV1) != nil {
		o.held.Store(true)
		return nil, errSharedModelOutputGateHoldV1
	}
	read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(authCtx, path, lp, string(i.row.ID), m.Review, g, o.sources)
	if e != nil || len(read.Events) != 0 {
		o.held.Store(true)
		return nil, errSharedModelOutputGateHoldV1
	}
	v, e := task.ReadGoalDAGParentCapacityV1(next)
	if e != nil {
		return nil, e
	}
	tp := task.GoalDAGParentSharedOutputPinV1{Device: lp.Device, Inode: lp.Inode, DirectoryDevice: lp.DirectoryDevice, DirectoryInode: lp.DirectoryInode, ParentTaskID: i.row.ID, ScopeKey: lp.ScopeKey, ReviewDigest: lp.ReviewDigest}
	bound, e := task.AdvanceGoalDAGParentSharedOutputV1(next, v.HeadDigest, task.GoalDAGParentSharedOutputBindV1, task.GoalDAGParentSharedOutputEvidenceV1{Pin: &tp, Head: &g}, time.Now().UTC())
	if e != nil {
		return nil, e
	}
	if e = o.commit(authCtx, l, next, bound, goalDAGBudgetAfterBindV1); e != nil {
		return nil, e
	}
	o.identity = sharedModelOutputParentIdentityV1{ParentTaskID: string(i.row.ID), OwnerScopeDigest: m.Review.OwnerScopeDigest, ReviewDigest: lp.ReviewDigest, LedgerPath: path, Pin: lp}
	// Parent bind alone cannot prove the ledger still exists at this physical
	// slot. Repeat exact genesis/child/row observations before returning owner.
	read, e = workflowsqlite.ReadSharedModelOutputLedgerV1(authCtx, path, lp, string(i.row.ID), m.Review, g, o.sources)
	if e != nil || len(read.Events) != 0 || o.exactRow(authCtx, l, bound) != nil || goalDAGParentClaimScopePinsV1(a) != nil || a.recheckChildren(authCtx, s) != nil {
		o.held.Store(true)
		return nil, errSharedModelOutputGateHoldV1
	}
	if i.nativeSelection != nil && i.nativeSelection.boundV1(o, bound) != nil {
		o.held.Store(true)
		return nil, errSharedModelOutputGateHoldV1
	}
	return o, nil
}

func (o *goalDAGParentBudgetOwnerV1) withParentMutationV1(ctx context.Context, fn func(context.Context) error) (retErr error) {
	if o == nil || o.self != o || o.held.Load() || ctx == nil || ctx.Err() != nil || fn == nil {
		return ErrTaskConflict
	}
	o.mutation.Lock()
	defer o.mutation.Unlock()
	l, e := lock.AcquireExistingPinned(o.parentPath(), o.intent.activation.locker)
	if e != nil {
		return e
	}
	defer func() {
		if e := l.Release(); e != nil {
			o.held.Store(true)
			retErr = errors.Join(retErr, errSharedModelOutputGateHoldV1)
		}
	}()
	row := o.current.Load()
	if row == nil || o.exactRow(ctx, l, *row) != nil {
		o.held.Store(true)
		return errSharedModelOutputGateHoldV1
	}
	w := &goalDAGParentBudgetMutationV1{owner: o, lease: l}
	w.active.Store(true)
	defer w.active.Store(false)
	scoped := context.WithValue(ctx, goalDAGParentBudgetMutationKeyV1{}, w)
	retErr = fn(scoped)
	row = o.current.Load()
	if row == nil || o.exactRow(scoped, l, *row) != nil {
		o.held.Store(true)
		return errors.Join(retErr, errSharedModelOutputGateHoldV1)
	}
	v, e := task.ReadGoalDAGParentSharedOutputV1(*row)
	if e != nil || v.Head == nil {
		o.held.Store(true)
		return errSharedModelOutputGateHoldV1
	}
	if _, e = workflowsqlite.ReadSharedModelOutputLedgerV1(scoped, o.identity.LedgerPath, o.identity.Pin, o.identity.ParentTaskID, o.mandate.Review, *v.Head, o.sources); e != nil {
		o.held.Store(true)
		return errors.Join(retErr, errSharedModelOutputGateHoldV1)
	}
	return retErr
}
func (o *goalDAGParentBudgetOwnerV1) observeWithLease(ctx context.Context, fn func(*lock.Lock, task.Task) error) (retErr error) {
	if o == nil || o.self != o || o.held.Load() || ctx == nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	if w, ok := ctx.Value(goalDAGParentBudgetMutationKeyV1{}).(*goalDAGParentBudgetMutationV1); ok {
		if w.owner != o || !w.active.Load() {
			return ErrTaskConflict
		}
		row := o.current.Load()
		if row == nil || o.exactRow(ctx, w.lease, *row) != nil {
			return ErrTaskConflict
		}
		return fn(w.lease, *row)
	}
	l, e := lock.AcquireExistingPinned(o.parentPath(), o.intent.activation.locker)
	if e != nil {
		return e
	}
	defer func() {
		if e := l.Release(); e != nil {
			o.held.Store(true)
			retErr = errors.Join(retErr, errSharedModelOutputGateHoldV1)
		}
	}()
	row := o.current.Load()
	if row == nil || o.exactRow(ctx, l, *row) != nil {
		return ErrTaskConflict
	}
	return fn(l, *row)
}
func (o *goalDAGParentBudgetOwnerV1) checkIdentity(row task.Task, id sharedModelOutputParentIdentityV1, h contract.SharedModelOutputBudgetHeadV1) error {
	v, e := task.ReadGoalDAGParentSharedOutputV1(row)
	if e != nil || id != o.identity || v.Pin == nil || v.Head == nil || *v.Head != h || v.MandateDigest != o.mandate.Digest || v.Pin.Device != id.Pin.Device || v.Pin.Inode != id.Pin.Inode || v.Pin.DirectoryDevice != id.Pin.DirectoryDevice || v.Pin.DirectoryInode != id.Pin.DirectoryInode || v.Pin.ScopeKey != id.Pin.ScopeKey || v.Pin.ReviewDigest != id.Pin.ReviewDigest || !time.Now().Before(o.mandate.ExpiresAt) {
		return ErrTaskConflict
	}
	return nil
}
func (o *goalDAGParentBudgetOwnerV1) verifySharedOutputHeadV1(ctx context.Context, id sharedModelOutputParentIdentityV1, h contract.SharedModelOutputBudgetHeadV1) error {
	e := o.observeWithLease(ctx, func(_ *lock.Lock, row task.Task) error {
		if e := o.checkIdentity(row, id, h); e != nil {
			return e
		}
		_, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, id.LedgerPath, id.Pin, id.ParentTaskID, o.mandate.Review, h, o.sources)
		return e
	})
	if e != nil {
		o.held.Store(true)
	}
	return e
}
func (o *goalDAGParentBudgetOwnerV1) verifySharedOutputMemberV1(ctx context.Context, id sharedModelOutputParentIdentityV1, p contract.SharedModelOutputParticipantV1, state string, pin os.FileInfo) error {
	return o.observeWithLease(ctx, func(_ *lock.Lock, row task.Task) error {
		v, e := task.ReadGoalDAGParentSharedOutputV1(row)
		if e != nil || v.Head == nil || o.checkIdentity(row, id, *v.Head) != nil {
			return ErrTaskConflict
		}
		c, e := task.ReadGoalDAGParentCapacityV1(row)
		if e != nil {
			return e
		}
		for n, m := range o.mandate.Members {
			if m.ParticipantID != p.ID || o.mandate.Review.Participants[n] != p {
				continue
			}
			child, ok := o.child(m.TaskID)
			if !ok || child.recheck() != nil || child.scope.StateDir != state || pin == nil || !os.SameFile(child.roots.files[1], pin) || child.roots.files[1].Mode() != pin.Mode() {
				return ErrTaskConflict
			}
			for _, claim := range c.Claims {
				if claim.TaskID == m.TaskID && !claim.Parked && claim.NodeDigest == m.NodeDigest && claim.PhysicalScopeDigest == p.PhysicalScopeDigest {
					return nil
				}
			}
		}
		return ErrTaskConflict
	})
}
func (o *goalDAGParentBudgetOwnerV1) advanceSharedOutputHeadV1(ctx context.Context, id sharedModelOutputParentIdentityV1, old contract.SharedModelOutputBudgetHeadV1, r workflowsqlite.SharedModelOutputLedgerReceiptV1) error {
	if ctx == nil {
		return ErrTaskConflict
	}
	w, ok := ctx.Value(goalDAGParentBudgetMutationKeyV1{}).(*goalDAGParentBudgetMutationV1)
	if !ok || w.owner != o || !w.active.Load() {
		return ErrTaskConflict
	}
	e := o.observeWithLease(ctx, func(l *lock.Lock, row task.Task) error {
		if o.checkIdentity(row, id, old) != nil || !r.Confirmed || r.Attempted.PrevHash != old.Hash || r.Attempted.Sequence != old.Sequence+1 || r.Head.Hash != r.Attempted.EventHash || r.Head.Sequence != r.Attempted.Sequence {
			return ErrTaskConflict
		}
		read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, id.LedgerPath, id.Pin, id.ParentTaskID, o.mandate.Review, r.Head, o.sources)
		if e != nil || len(read.Events) == 0 || !reflect.DeepEqual(read.Events[len(read.Events)-1], r.Attempted) {
			return ErrTaskConflict
		}
		if o.checkpoint != nil && o.checkpoint(goalDAGBudgetBeforePublishV1) != nil {
			return ErrTaskConflict
		}
		v, e := task.ReadGoalDAGParentCapacityV1(row)
		if e != nil {
			return e
		}
		next, e := task.AdvanceGoalDAGParentSharedOutputV1(row, v.HeadDigest, task.GoalDAGParentSharedOutputPublishV1, task.GoalDAGParentSharedOutputEvidenceV1{Publication: &r.Attempted, Head: &r.Head}, time.Now().UTC())
		if e != nil {
			return e
		}
		if e = o.commit(ctx, l, row, next, goalDAGBudgetAfterPublishV1); e != nil {
			return e
		}
		_, e = workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, id.LedgerPath, id.Pin, id.ParentTaskID, o.mandate.Review, r.Head, o.sources)
		return e
	})
	if e != nil {
		o.held.Store(true)
		return errSharedModelOutputGateHoldV1
	}
	return nil
}

// Future B211 integration must adopt only this exact original capacity CAS
// result under the same parent mutation lease, never a latest-row refresh.
// This method does not perform the claim or grant a child dispatch.
func (o *goalDAGParentBudgetOwnerV1) adoptParentCapacityConfirmedV1(ctx context.Context, prior task.Task, result tasksqlite.GoalDAGParentCapacityCommitV1) error {
	if ctx == nil || o == nil || o.self != o || o.held.Load() {
		return ErrTaskConflict
	}
	w, ok := ctx.Value(goalDAGParentBudgetMutationKeyV1{}).(*goalDAGParentBudgetMutationV1)
	if !ok || w.owner != o || !w.active.Load() {
		return ErrTaskConflict
	}
	current := o.current.Load()
	if current == nil || !reflect.DeepEqual(*current, prior) || !result.Confirmed || result.AttemptedRevision != result.Current.Revision || result.Current.GoalDAGParentAuthority == nil || len(result.Current.GoalDAGParentAuthority.Events) == 0 || task.ValidateGoalDAGParentCapacityTransitionV1(prior, result.Current, false) != nil {
		o.held.Store(true)
		return ErrTaskConflict
	}
	tail := result.Current.GoalDAGParentAuthority.Events[len(result.Current.GoalDAGParentAuthority.Events)-1]
	if tail.SharedOutput != nil || tail.EventHash != result.AttemptedHead {
		o.held.Store(true)
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentSharedOutputV1(prior)
	after, ae := task.ReadGoalDAGParentSharedOutputV1(result.Current)
	if e != nil || ae != nil || !reflect.DeepEqual(v.Pin, after.Pin) || !reflect.DeepEqual(v.Head, after.Head) || v.MandateDigest != after.MandateDigest || v.ReservedRequests != after.ReservedRequests || v.PendingRequests != after.PendingRequests || v.Breached != after.Breached || o.exactRow(ctx, w.lease, result.Current) != nil {
		o.held.Store(true)
		return ErrTaskConflict
	}
	raw, e := json.Marshal(result.Current)
	var x task.Task
	if e != nil || json.Unmarshal(raw, &x) != nil || x.ValidateSchema() != nil {
		o.held.Store(true)
		return ErrTaskConflict
	}
	o.current.Store(&x)
	return nil
}
