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

// Closed pair of the two actual live selected owner types. No callback can
// stand in for a current parent, ledger, roster or original complete claim.
type goalDAGNativeSelectedChildrenV1 struct {
	scopedOwner    *goalDAGParentScopedOwnerV1
	scopedCohort   *goalDAGParentScopedCohortV1
	scopedChildren []goalDAGNativeSelectedChildFactsV1
	budgetOwner    *goalDAGParentNativeBudgetOwnerV1
	budgetCohort   *goalDAGParentNativeBudgetCohortV1
}

func (p *goalDAGNativeSelectedChildrenV1) metadata() (task.Task, task.GoalDAGParentNativeRosterV1, task.GoalDAGNativeSelectedModeV1, int, error) {
	if p == nil {
		return task.Task{}, task.GoalDAGParentNativeRosterV1{}, "", 0, ErrTaskConflict
	}
	if p.scopedOwner != nil && p.scopedCohort != nil && p.budgetOwner == nil && p.budgetCohort == nil && len(p.scopedChildren) > 0 {
		o, c := p.scopedOwner, p.scopedCohort
		if o.self == o && o.intent != nil && c.self == c && c.owner == o && len(p.scopedChildren) == len(o.intent.review.Roster.Members) {
			return c.current, o.intent.review.Roster, task.GoalDAGNativeScopedOnlyV1, len(p.scopedChildren), nil
		}
	} else if p.budgetOwner != nil && p.budgetCohort != nil && p.scopedOwner == nil && p.scopedCohort == nil && len(p.scopedChildren) == 0 {
		o, c := p.budgetOwner, p.budgetCohort
		if o.self == o && o.budget != nil && o.budget.intent != nil && o.budget.intent.nativeSelection != nil && c.self == c && c.owner == o && len(c.children) > 0 {
			selected, e := o.budget.intent.nativeSelection.cloneV1(o.budget.intent)
			if e == nil && len(c.children)*2 == len(selected.Roster.Members) {
				return c.current, selected.Roster, task.GoalDAGNativeSharedOutputOnlyV1, len(c.children), nil
			}
		}
	}
	return task.Task{}, task.GoalDAGParentNativeRosterV1{}, "", 0, ErrTaskConflict
}
func (p *goalDAGNativeSelectedChildrenV1) child(j int) *goalDAGNativeSelectedChildFactsV1 {
	if p.scopedOwner != nil {
		return &p.scopedChildren[j]
	}
	return &p.budgetCohort.children[j].child
}
func (p *goalDAGNativeSelectedChildrenV1) parent(ctx context.Context) (string, error) {
	if _, _, _, _, e := p.metadata(); e != nil {
		return "", e
	}
	if p.scopedOwner != nil {
		return goalDAGScopedPreparedParentV1(ctx, p.scopedOwner, p.scopedCohort)
	}
	return goalDAGNativeBudgetPreparedParentV1(ctx, p.budgetOwner, p.budgetCohort)
}
func (p *goalDAGNativeSelectedChildrenV1) validateOrder(roster task.GoalDAGParentNativeRosterV1, n int) error {
	j := 0
	for _, m := range roster.Members {
		if m.Subject.Role != contract.SharedModelOutputWorkerV1 {
			continue
		}
		if j >= n {
			return ErrTaskConflict
		}
		c := p.child(j)
		nd, e := c.node.Digest()
		if e != nil || !reflect.DeepEqual(c.member, m) || c.original.ID != task.ID(m.Subject.TaskID) || c.item.TaskID != c.original.ID || c.node.TaskID != c.original.ID || nd != m.NodeDigest || c.child.physical != m.PhysicalScopeDigest || c.child.hash != m.Subject.WorkspaceHash {
			return ErrTaskConflict
		}
		if p.budgetOwner != nil {
			found := false
			for _, r := range roster.Members {
				if r.Subject.TaskID == m.Subject.TaskID && r.Subject.Role == contract.SharedModelOutputReviewerV1 {
					found = reflect.DeepEqual(r, p.budgetCohort.children[j].reviewer)
					break
				}
			}
			if !found {
				return ErrTaskConflict
			}
		}
		j++
	}
	if j != n {
		return ErrTaskConflict
	}
	return nil
}
func (p *goalDAGNativeSelectedChildrenV1) checkRoles(ctx context.Context, j int) error {
	if p.scopedOwner != nil {
		return p.scopedChildren[j].leafExact(ctx, p.scopedOwner.intent)
	}
	return p.budgetCohort.children[j].rolesExactV1(ctx)
}
func (p *goalDAGNativeSelectedChildrenV1) matchesAnchor(mode task.GoalDAGNativeSelectedModeV1, a *task.GoalDAGNativeParentClaimAnchorV1) bool {
	if a == nil || a.SelectedMode != mode {
		return false
	}
	if p.scopedOwner != nil {
		return mode == task.GoalDAGNativeScopedOnlyV1 && a.ScopedGrantDigest == p.scopedOwner.pin.GrantDigest && a.SharedOutputMandateDigest == ""
	}
	return mode == task.GoalDAGNativeSharedOutputOnlyV1 && a.SharedOutputMandateDigest == p.budgetOwner.budget.mandate.Digest && a.ScopedGrantDigest == ""
}

// Shared physical preparation. Check the exact complete selected parent and
// every original child or own prepared prefix before and after each write.
// Parent is cold read while a child FD lease is held; never take a parent lock.
func (s Service) prepareGoalDAGNativeSelectedChildrenV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, out *goalDAGScopedCohortPreparationV1, afterClaims func() error, afterChildCommit func(task.ID, int) error) error {
	if ctx == nil || ctx.Err() != nil || out == nil || !out.ClaimsConfirmed || out.Prepared || len(out.Children) != 0 {
		return ErrTaskConflict
	}
	parent, roster, mode, n, e := p.metadata()
	if e != nil || parent.Revision != out.ParentRevision || p.validateOrder(roster, n) != nil {
		return ErrTaskConflict
	}
	head, e := p.parent(ctx)
	if e != nil || head != out.ParentHead {
		return errors.Join(ErrTaskConflict, e)
	}
	checkAll := func() error {
		if h, e := p.parent(ctx); e != nil || h != head {
			return ErrTaskConflict
		}
		for j := 0; j < n; j++ {
			c := p.child(j)
			if e := c.recheck(ctx, s, parent, head, roster); e != nil {
				return e
			}
			if e := p.checkRoles(ctx, j); e != nil {
				return e
			}
		}
		if h, e := p.parent(ctx); e != nil || h != head {
			return ErrTaskConflict
		}
		return nil
	}
	if afterClaims != nil {
		if e = afterClaims(); e != nil {
			return e
		}
	}
	if e = checkAll(); e != nil {
		return e
	}
	for j := 0; j < n; j++ {
		c := p.child(j)
		e = func() (err error) {
			childLease, e := lock.AcquireExistingPinned(c.lockPath(), c.locker)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, childLease.Release()) }()
			if e = childLease.RequireExistingPinned(c.lockPath(), c.locker); e != nil {
				return e
			}
			if e = checkAll(); e != nil {
				return e
			}
			draft, e := c.expectedPrepared(parent, head, roster, time.Now().UTC())
			if e != nil {
				return e
			}
			if draft.WorkflowBinding == nil || draft.WorkflowBinding.GoalDAGClaim == nil || draft.WorkflowBinding.PlanMode != task.GoalDAGNativeSelectedClaimBindingModeV1 || !p.matchesAnchor(mode, draft.WorkflowBinding.GoalDAGClaim.NativeParent) {
				return ErrTaskConflict
			}
			if e = goalDAGPreparationNoWorkflowV1(ctx, c.child, draft.WorkflowBinding.WorkflowID); e != nil {
				return e
			}
			if h, e := p.parent(ctx); e != nil || h != head {
				return ErrTaskConflict
			}
			if e = childLease.RequireExistingPinned(c.lockPath(), c.locker); e != nil {
				return e
			}
			res, e := tasksqlite.CommitGoalDAGNativeClaimPreparationV1(ctx, c.child.scope.databasePath(c.child.hash), c.child.databaseFiles[0], c.original, draft)
			out.Children = append(out.Children, goalDAGScopedCohortChildReceiptV1{TaskID: c.original.ID, AttemptedRevision: res.AttemptedRevision, PreparedTaskDigest: res.AttemptedTaskDigest, PreparedBindingDigest: res.AttemptedBindingDigest, StorageConfirmed: res.Confirmed})
			if e != nil || !res.Confirmed {
				return errors.Join(ErrTaskConflict, e)
			}
			expected := draft
			expected.Revision++
			if !reflect.DeepEqual(expected, res.Current) || res.AttemptedRevision != expected.Revision {
				return ErrTaskConflict
			}
			td, te := task.GoalDAGPreparedTaskDigestV1(res.Current)
			bd, be := task.GoalDAGPreparedBindingDigestV1(*res.Current.WorkflowBinding)
			if te != nil || be != nil || td != res.AttemptedTaskDigest || bd != res.AttemptedBindingDigest {
				return ErrTaskConflict
			}
			c.prepared = res.Current
			if afterChildCommit != nil {
				if e = afterChildCommit(c.original.ID, j+1); e != nil {
					return e
				}
			}
			if e = checkAll(); e != nil {
				return e
			}
			return childLease.RequireExistingPinned(c.lockPath(), c.locker)
		}()
		if e != nil {
			return e
		}
	}
	return checkAll()
}
