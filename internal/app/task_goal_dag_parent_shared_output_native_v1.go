//go:build darwin || linux

package app

import (
	"context"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const goalDAGBudgetAfterNativeDeclareV1 = "after_native_budget_roster_confirmed"

// Only the original trusted live budget review may declare this exact
// budget-only selection. No scope grant or child dispatch follows.
type goalDAGParentNativeBudgetReviewV1 struct {
	Selection task.GoalDAGParentNativeSelectionV1
	Budget    goalDAGParentBudgetReviewV1
}
type goalDAGParentNativeBudgetAuthenticateV1 func(context.Context, goalDAGParentNativeBudgetReviewV1) error
type goalDAGParentNativeBudgetSelectionV1 struct {
	owner                        *goalDAGParentBudgetIntentV1
	selection                    task.GoalDAGParentNativeSelectionV1
	authDeadline, expiryDeadline time.Time
}
type goalDAGParentNativeBudgetOwnerV1 struct {
	self      *goalDAGParentNativeBudgetOwnerV1
	budget    *goalDAGParentBudgetOwnerV1
	genesis   goalDAGParentActivationResultV1
	claimUsed atomic.Bool
}
type goalDAGParentNativeBudgetIntentV1 struct {
	self   *goalDAGParentNativeBudgetIntentV1
	roster *goalDAGParentRosterBudgetIntentV1
}

func (n *goalDAGParentNativeBudgetSelectionV1) cloneV1(i *goalDAGParentBudgetIntentV1) (task.GoalDAGParentNativeSelectionV1, error) {
	if n == nil || i == nil || n.owner != i || i.nativeSelection != n || i.row.GoalDAGParentAuthority == nil || !n.selection.SharedOutput || n.selection.ScopedPermission {
		return task.GoalDAGParentNativeSelectionV1{}, ErrTaskConflict
	}
	r, e := cloneGoalDAGParentNativeRosterV1(i.row.GoalDAGParentAuthority.Mandate, n.selection.Roster)
	if e != nil {
		return task.GoalDAGParentNativeSelectionV1{}, e
	}
	return task.GoalDAGParentNativeSelectionV1{Roster: r, SharedOutput: true}, nil
}

// Retain the original monotonic review clock; never mint a new deadline
// from a cold UTC expiry or a later observed parent row.
func (n *goalDAGParentNativeBudgetSelectionV1) deadlineV1(i *goalDAGParentBudgetIntentV1, authentication bool) (time.Time, error) {
	if n == nil || i == nil || n.owner != i || i.nativeSelection != n || i.reviewClock.IsZero() {
		return time.Time{}, ErrTaskConflict
	}
	auth := i.reviewClock.Add(i.review.AuthDeadline.Sub(i.reviewClock.UTC()))
	expiry := i.reviewClock.Add(i.review.ExpiresAt.Sub(i.reviewClock.UTC()))
	if auth != n.authDeadline || expiry != n.expiryDeadline || !auth.UTC().Equal(i.review.AuthDeadline) || !expiry.UTC().Equal(i.review.ExpiresAt) || expiry.Before(auth) {
		return time.Time{}, ErrTaskConflict
	}
	end := expiry
	if authentication {
		end = auth
	}
	now := time.Now()
	if !now.Before(end) || !now.UTC().Before(end.UTC()) {
		return time.Time{}, ErrTaskConflict
	}
	return end, nil
}

func (n *goalDAGParentNativeBudgetSelectionV1) oppositeAbsentV1(ctx context.Context, i *goalDAGParentBudgetIntentV1) error {
	selection, e := n.cloneV1(i)
	if e != nil {
		return e
	}
	return goalDAGParentUnselectedLedgerAbsentV1(ctx, i.activation, selection)
}

func (n *goalDAGParentNativeBudgetSelectionV1) authProofV1(i *goalDAGParentBudgetIntentV1, original string) (string, error) {
	s, e := n.cloneV1(i)
	if e != nil || !contract.ValidEvidenceDigest(original) {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.native-budget-selection-auth.v1", struct {
		Selection              task.GoalDAGParentNativeSelectionV1
		OriginalBudgetApproval string
	}{s, original})
}

func (s Service) newGoalDAGParentNativeBudgetIntentV1(ctx context.Context, a *goalDAGParentActivationV1, genesis goalDAGParentActivationResultV1, roster task.GoalDAGParentNativeRosterV1, total, reserve uint64, downsize bool, limits []goalDAGParentRosterOutputLimitV1, ttl time.Duration, auth goalDAGParentNativeBudgetAuthenticateV1, sourceIdentity goalDAGParentBudgetJournalIdentityV1) (*goalDAGParentNativeBudgetIntentV1, error) {
	if auth == nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, task.GoalDAGParentNativeSelectionV1{Roster: roster, SharedOutput: true}) != nil {
		return nil, ErrTaskConflict
	}
	r, e := s.newGoalDAGParentRosterBudgetIntentV1(ctx, a, genesis, roster, total, reserve, downsize, limits, ttl, func(c context.Context, x goalDAGParentRosterBudgetReviewV1) error {
		return auth(c, goalDAGParentNativeBudgetReviewV1{Selection: task.GoalDAGParentNativeSelectionV1{Roster: x.Roster, SharedOutput: true}, Budget: x.Budget})
	}, sourceIdentity)
	if e != nil {
		return nil, e
	}
	frozen, e := cloneGoalDAGParentNativeRosterV1(r.budget.row.GoalDAGParentAuthority.Mandate, r.roster)
	if e != nil {
		return nil, e
	}
	clock := r.budget.reviewClock
	r.budget.nativeSelection = &goalDAGParentNativeBudgetSelectionV1{owner: r.budget, selection: task.GoalDAGParentNativeSelectionV1{Roster: frozen, SharedOutput: true}, authDeadline: clock.Add(r.budget.review.AuthDeadline.Sub(clock.UTC())), expiryDeadline: clock.Add(r.budget.review.ExpiresAt.Sub(clock.UTC()))}
	if _, e := r.budget.nativeSelection.deadlineV1(r.budget, true); e != nil {
		return nil, e
	}
	if r.budget.nativeSelection.oppositeAbsentV1(ctx, r.budget) != nil {
		return nil, ErrTaskConflict
	}
	i := &goalDAGParentNativeBudgetIntentV1{roster: r}
	i.self = i
	return i, nil
}
func (i *goalDAGParentNativeBudgetIntentV1) presentation() (goalDAGParentNativeBudgetReviewV1, error) {
	if i == nil || i.self != i || i.roster == nil {
		return goalDAGParentNativeBudgetReviewV1{}, ErrTaskConflict
	}
	r, e := i.roster.presentation()
	if e != nil {
		return goalDAGParentNativeBudgetReviewV1{}, e
	}
	selected, e := i.roster.budget.nativeSelection.cloneV1(i.roster.budget)
	if e != nil || !reflect.DeepEqual(selected.Roster, r.Roster) {
		return goalDAGParentNativeBudgetReviewV1{}, ErrTaskConflict
	}
	return goalDAGParentNativeBudgetReviewV1{Selection: selected, Budget: r.Budget}, nil
}

func (s Service) issueGoalDAGParentNativeBudgetV1(ctx context.Context, i *goalDAGParentNativeBudgetIntentV1, challenge string, checkpoint goalDAGParentBudgetCheckpointV1) (*goalDAGParentNativeBudgetOwnerV1, error) {
	if i == nil || i.self != i || i.roster == nil || i.roster.budget.nativeSelection == nil {
		return nil, ErrTaskConflict
	}
	o, e := s.issueGoalDAGParentRosterBudgetV1(ctx, i.roster, challenge, checkpoint)
	if e != nil {
		return nil, e
	}
	if o == nil || o.budget == nil || o.budget.intent == nil {
		return nil, ErrTaskConflict
	}
	row := o.budget.current.Load()
	if row == nil || o.budget.intent.nativeSelection.boundV1(o.budget, *row) != nil || o.budget.intent.nativeSelection.oppositeAbsentV1(ctx, o.budget.intent) != nil {
		o.budget.held.Store(true)
		return nil, ErrTaskConflict
	}
	n := &goalDAGParentNativeBudgetOwnerV1{budget: o.budget, genesis: i.roster.genesis}
	n.self = n
	return n, nil
}

// Declaration is persisted on the same original Task row before budget issue,
// under the existing short B212 parent lease. Once confirmed, no cold replay
// can recreate an intent after an unknown acknowledgment.
func (n *goalDAGParentNativeBudgetSelectionV1) declareV1(ctx context.Context, s Service, o *goalDAGParentBudgetOwnerV1, l *lock.Lock, m task.GoalDAGParentSharedOutputMandateV1) (task.Task, string, error) {
	i := o.intent
	selected, e := n.cloneV1(i)
	if e != nil || selected.Roster.ValidateSharedOutput(i.row.GoalDAGParentAuthority.Mandate, m) != nil {
		return task.Task{}, "", ErrTaskConflict
	}
	prior := i.row
	v, e := task.ReadGoalDAGParentCapacityV1(prior)
	if e != nil || v.Sequence != 0 || v.NativeScope != nil || v.SharedOutput != nil || v.HeadDigest != i.review.ParentHead || o.exactRow(ctx, l, prior) != nil {
		return task.Task{}, "", ErrTaskConflict
	}
	next, e := task.AdvanceGoalDAGParentScopedPermissionV1(prior, v.HeadDigest, task.GoalDAGParentNativeRosterDeclaredV1, task.GoalDAGParentScopedPermissionEvidenceV1{Selection: &selected}, time.Now().UTC())
	if e != nil {
		return task.Task{}, "", e
	}
	if e = o.commit(ctx, l, prior, next, goalDAGBudgetAfterNativeDeclareV1); e != nil {
		return task.Task{}, "", e
	}
	x, e := task.ReadGoalDAGParentCapacityV1(next)
	if e != nil || x.Sequence != 1 || x.NativeScope == nil || !reflect.DeepEqual(x.NativeScope.Selection, selected) || x.SharedOutput != nil || goalDAGParentClaimScopePinsV1(i.activation) != nil || i.activation.recheckChildren(ctx, s) != nil {
		o.held.Store(true)
		return task.Task{}, "", errSharedModelOutputGateHoldV1
	}
	return next, x.HeadDigest, nil
}
func (n *goalDAGParentNativeBudgetSelectionV1) boundV1(o *goalDAGParentBudgetOwnerV1, row task.Task) error {
	selected, e := n.cloneV1(o.intent)
	if e != nil {
		return e
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || v.Sequence != 3 || v.NativeScope == nil || !reflect.DeepEqual(v.NativeScope.Selection, selected) || v.NativeScope.Grant != nil || v.NativeScope.Pin != nil || v.SharedOutput == nil || v.SharedOutput.Head == nil || v.SharedOutput.Head.Sequence != 0 || v.SharedOutput.Pin == nil || len(v.Claims) != 0 || selected.Roster.ValidateSharedOutput(row.GoalDAGParentAuthority.Mandate, o.mandate) != nil {
		return ErrTaskConflict
	}
	return nil
}
