//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

var errGoalDAGNativeBudgetCohortPrepareHoldV1 = errors.New("original budget cohort claim/preparation retained; no retry or live permit")

// This is the same factual receipt as scoped-only preparation, not a second
// progress store or a transferable execution permit.
type goalDAGNativeBudgetCohortPreparationV1 = goalDAGScopedCohortPreparationV1

// A cold exact observation of one actual same-invocation budget cohort.
// Never take the parent lease under a child lease, never infer latest,
// never acquire a new live owner from a serialized claim.
func goalDAGNativeBudgetPreparedParentV1(ctx context.Context, o *goalDAGParentNativeBudgetOwnerV1, c *goalDAGParentNativeBudgetCohortV1) (string, error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.budget == nil || o.budget.held.Load() || !o.claimUsed.Load() || c == nil || c.self != c || c.owner != o || !time.Now().Before(c.deadline) {
		return "", ErrTaskConflict
	}
	budget := o.budget
	i, a := budget.intent, budget.intent.activation
	deadline, e := o.budgetCohortDeadlineV1()
	local := budget.current.Load()
	if e != nil || deadline != c.deadline || local == nil || !reflect.DeepEqual(*local, c.current) || a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || !goalDAGSelectedLockCurrentV1(budget.parentPath(), a.locker) {
		return "", ErrTaskConflict
	}
	selected, e := i.nativeSelection.cloneV1(i)
	v, ve := task.ReadGoalDAGParentCapacityV1(c.current)
	n := len(c.children)
	if e != nil || ve != nil || n == 0 || v.Sequence != uint64(3+n) || len(v.Claims) != n || v.ActiveSlots != n || !reflect.DeepEqual(v.Claims, c.claims) || v.NativeScope == nil || !reflect.DeepEqual(v.NativeScope.Selection, selected) || v.NativeScope.Grant != nil || v.NativeScope.Pin != nil || v.NativeScope.Snapshot != nil || v.NativeScope.Pending != nil || v.SharedOutput == nil || v.SharedOutput.Head == nil || v.SharedOutput.Head.Sequence != 0 || v.SharedOutput.ReservedRequests != 0 || v.SharedOutput.PendingRequests != 0 || v.SharedOutput.Breached || selected.Roster.ValidateSharedOutput(c.current.GoalDAGParentAuthority.Mandate, budget.mandate) != nil {
		return "", ErrTaskConflict
	}
	head, e := contract.SharedModelOutputGenesisHeadV1(budget.mandate.Review)
	if e != nil || head != *v.SharedOutput.Head || budget.checkIdentity(c.current, budget.identity, head) != nil {
		return "", ErrTaskConflict
	}
	for j, child := range c.children {
		claim, e := selected.Roster.CurrentWorkerClaim(c.current, child.child.member.Subject)
		event := c.current.GoalDAGParentAuthority.Events[j+3]
		if e != nil || claim.Parked || claim.LastAsk != nil || claim.TaskID != child.child.original.ID || claim.NodeDigest != child.child.member.NodeDigest || claim.PhysicalScopeDigest != child.child.member.PhysicalScopeDigest || event.Kind != task.GoalDAGParentCapacityClaimV1 || event.TaskID != claim.TaskID || event.ClaimDigest != claim.ClaimDigest {
			return "", ErrTaskConflict
		}
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, budget.parentPin, c.current.ID, c.current.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, c.current) || goalDAGParentClaimOriginV1(a, o.genesis, cold) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selected) != nil {
		return "", ErrTaskConflict
	}
	sources, e := budget.sources(ctx)
	if e != nil || len(sources) != len(selected.Roster.Members) {
		return "", ErrTaskConflict
	}
	for _, src := range sources {
		if src.State != workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1 || len(src.Events) != 0 {
			return "", ErrTaskConflict
		}
	}
	read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, budget.identity.LedgerPath, budget.identity.Pin, budget.identity.ParentTaskID, budget.mandate.Review, head, budget.sources)
	if e != nil || len(read.Events) != 0 || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selected) != nil || a.pristineExternal(ctx) != nil || ctx.Err() != nil || !time.Now().Before(deadline) {
		return "", ErrTaskConflict
	}
	after, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, budget.parentPin, c.current.ID, c.current.Revision, v.HeadDigest)
	local = budget.current.Load()
	if e != nil || !reflect.DeepEqual(after, c.current) || local == nil || !reflect.DeepEqual(*local, c.current) || !goalDAGSelectedLockCurrentV1(budget.parentPath(), a.locker) {
		return "", ErrTaskConflict
	}
	return v.HeadDigest, nil
}
func (s Service) claimAndPrepareGoalDAGParentNativeBudgetCohortV1(ctx context.Context, o *goalDAGParentNativeBudgetOwnerV1) (goalDAGNativeBudgetCohortPreparationV1, error) {
	return s.claimAndPrepareGoalDAGParentNativeBudgetCohortObservedV1(ctx, o, nil, nil)
}

// Inline actual native budget cohort only. No detached cohort input, legacy
// claim callback, child attach, Workflow/Run birth or model.
func (s Service) claimAndPrepareGoalDAGParentNativeBudgetCohortObservedV1(ctx context.Context, o *goalDAGParentNativeBudgetOwnerV1, afterClaims func() error, afterChildCommit func(task.ID, int) error) (out goalDAGNativeBudgetCohortPreparationV1, retErr error) {
	out.ReviewOnly = true
	c, e := s.claimGoalDAGParentNativeBudgetCohortV1(ctx, o, nil)
	if e != nil || c == nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	out.ClaimsConfirmed = true
	out.ParentRevision = c.current.Revision
	defer func() {
		if !out.Prepared {
			o.budget.held.Store(true)
			retErr = errors.Join(retErr, errGoalDAGNativeBudgetCohortPrepareHoldV1)
		}
	}()
	v, e := task.ReadGoalDAGParentCapacityV1(c.current)
	if e != nil {
		return out, e
	}
	out.ParentHead = v.HeadDigest
	ac, cancel := context.WithDeadline(ctx, c.deadline)
	defer cancel()
	proof := &goalDAGNativeSelectedChildrenV1{budgetOwner: o, budgetCohort: c}
	if e = s.prepareGoalDAGNativeSelectedChildrenV1(ac, proof, &out, afterClaims, afterChildCommit); e != nil {
		return out, e
	}
	out.Prepared = true
	return out, nil
}
