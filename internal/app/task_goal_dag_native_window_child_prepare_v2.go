//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errGoalDAGNativeWindowPrepareHoldV2 = errors.New("original native Window child preparation unconfirmed; keep original rows, no retry or attach")

const (
	goalDAGWindowBeforeChildPrepareV2 = "window_before_child_prepare"
	goalDAGWindowAfterChildCommitV2   = "window_after_child_commit_observation"
	goalDAGWindowAfterChildReleaseV2  = "window_after_child_release"
)

type goalDAGNativeWindowPrepareCheckpointV2 func(string, task.ID) error

type goalDAGNativeWindowPreparedMemberV2 struct {
	TaskID                                      task.ID
	AttemptedRevision                           uint64
	AttemptedTaskDigest, AttemptedBindingDigest string
	Confirmed                                   bool
	Current                                     task.Task
}
type goalDAGNativeWindowPrepareOutcomeV2 struct {
	ReviewOnly, Complete bool
	Scope                goalDAGNativeWindowScopeOutcomeV2
	Members              []goalDAGNativeWindowPreparedMemberV2
}
type goalDAGWindowPrepareChildV2 struct {
	index    int
	original task.Task
	expected *task.Task
	locker   os.FileInfo
	dirs     [3]os.FileInfo
}

// This stamp exists only in the private issuer after its original parent
// lease closed successfully. A cold bound6 result cannot reconstruct it.
type goalDAGNativeWindowPrepareBoundV2 struct {
	self   *goalDAGNativeWindowPrepareBoundV2
	ctx    context.Context
	parent task.Task
	head   string
	grant  contract.ScopedPermissionGrantV1
	pin    workflowsqlite.ScopedPermissionLedgerPinV1
	ledger contract.ScopedPermissionHeadV1
}
type goalDAGNativeWindowPrepareRequestV2 struct {
	self       *goalDAGNativeWindowPrepareRequestV2
	bound      *goalDAGNativeWindowPrepareBoundV2
	intent     *goalDAGNativeWindowScopeIntentV2
	ctx        context.Context
	used       atomic.Bool
	children   []goalDAGWindowPrepareChildV2
	selected   []int
	checkpoint goalDAGNativeWindowPrepareCheckpointV2
	out        *goalDAGNativeWindowPrepareOutcomeV2
}

func (r *goalDAGNativeWindowPrepareRequestV2) beforeIssue(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2) bool {
	return r != nil && r.self == r && r.intent == i && r.ctx != nil && r.ctx.Err() == nil && ctx != nil && ctx.Err() == nil && !r.used.Load() && r.bound == nil && r.out != nil && len(r.children) == 4 && len(r.selected) == 2
}

func (s Service) newGoalDAGNativeWindowPrepareRequestV2(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2, out *goalDAGNativeWindowPrepareOutcomeV2, checkpoint goalDAGNativeWindowPrepareCheckpointV2) (*goalDAGNativeWindowPrepareRequestV2, error) {
	if ctx == nil || ctx.Err() != nil || i == nil || i.used.Load() || !i.reviewExactV2() || out == nil || i.exactRowV2(ctx, s, nil, i.prior, false) != nil {
		return nil, ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(i.prior)
	a := i.activation
	if e != nil || v.WindowSelectionV2 == nil || len(v.WindowSelectionV2.Nodes) != 2 || len(v.WindowClaimsV2) != 2 || len(a.items) != 4 || len(a.children) != 4 {
		return nil, ErrTaskConflict
	}
	r := &goalDAGNativeWindowPrepareRequestV2{intent: i, ctx: ctx, out: out, checkpoint: checkpoint}
	r.self = r
	for index, item := range a.items {
		child := a.children[index]
		node, ok := goalDAGFindNodeV1(a.review.Graph, item.TaskID)
		original, assign, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), item.TaskID)
		d, de := task.GoalDAGChildTaskDigestV1(original)
		dirs, di := goalDAGScopedParentDirsV1(child)
		lp := workspaceLockPath(child.scope.StateDir, child.hash)
		locker, le := scopedPermissionExistingLockV1(lp)
		if !ok || e != nil || de != nil || d != node.TaskDigest || len(assign) != 0 || di != nil || le != nil || !goalDAGSelectedLockCurrentV1(lp, locker) || child.recheck() != nil {
			return nil, ErrTaskConflict
		}
		original, e = windowScopeCloneV2(original)
		if e != nil {
			return nil, e
		}
		r.children = append(r.children, goalDAGWindowPrepareChildV2{index: index, original: original, locker: locker, dirs: dirs})
	}
	for j, n := range v.WindowSelectionV2.Nodes {
		if v.WindowClaimsV2[j].Claim.TaskID != n.TaskID || v.WindowClaimsV2[j].Claim.MemberOrdinal != uint64(j+1) {
			return nil, ErrTaskConflict
		}
		index := -1
		for k, c := range r.children {
			if c.original.ID == n.TaskID {
				if index != -1 {
					return nil, ErrTaskConflict
				}
				index = k
			}
		}
		if index < 0 || len(r.selected) > 0 && r.selected[0] == index {
			return nil, ErrTaskConflict
		}
		r.selected = append(r.selected, index)
	}
	if !r.beforeIssue(ctx, i) || i.exactRowV2(ctx, s, nil, i.prior, false) != nil {
		return nil, ErrTaskConflict
	}
	return r, nil
}

// Whole-cohort one-shot original invocation only. Neither the factual scope
// result nor a cold bound6 can mint a new preparation request.
func (s Service) issueAndPrepareGoalDAGNativeWindowScopeV2(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2, challenge, digest string, scopeCheckpoint goalDAGNativeWindowScopeCheckpointV2, childCheckpoint goalDAGNativeWindowPrepareCheckpointV2) (out goalDAGNativeWindowPrepareOutcomeV2, err error) {
	out.ReviewOnly = true
	req, e := s.newGoalDAGNativeWindowPrepareRequestV2(ctx, i, &out, childCheckpoint)
	if e != nil {
		return out, errors.Join(errGoalDAGNativeWindowPrepareHoldV2, e)
	}
	out.Scope, err = s.issueGoalDAGNativeWindowScopeInlineV2(ctx, i, challenge, digest, scopeCheckpoint, req)
	return out, err
}

func (r *goalDAGNativeWindowPrepareRequestV2) live(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2) bool {
	return r != nil && r.self == r && r.intent == i && r.ctx != nil && r.ctx.Err() == nil && ctx != nil && ctx.Err() == nil && r.used.Load() && r.bound != nil && r.bound.self == r.bound && r.bound.ctx == ctx && i.used.Load() && time.Now().Before(i.deadline) && i.reviewExactV2() && r.out != nil && len(r.children) == 4 && len(r.selected) == 2
}

func (r *goalDAGNativeWindowPrepareRequestV2) parentExact(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2, parent task.Task, head string, g contract.ScopedPermissionGrantV1, p workflowsqlite.ScopedPermissionLedgerPinV1, h contract.ScopedPermissionHeadV1) error {
	a := i.activation
	if !r.live(ctx, i) || a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || !goalDAGSelectedLockCurrentV1(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) || goalDAGParentClaimOriginV1(a, i.genesis, parent) != nil || !i.ledgerExactV2(ctx, g, p, h) {
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.Sequence != 6 || v.HeadDigest != head || v.WindowSelectionV2 == nil || len(v.WindowSelectionV2.Nodes) != 2 || len(v.WindowClaimsV2) != 2 || v.WindowScopeIssueV2 == nil || v.WindowScopeBindV2 == nil || v.NativeScope != nil || v.SharedOutput != nil || h.Sequence != 0 || !reflect.DeepEqual(v.WindowScopeIssueV2.Issue.Grant, g) {
		return ErrTaskConflict
	}
	for j, index := range r.selected {
		if index < 0 || index >= len(r.children) || v.WindowSelectionV2.Nodes[j].TaskID != r.children[index].original.ID || v.WindowClaimsV2[j].Claim.TaskID != r.children[index].original.ID || v.WindowClaimsV2[j].Claim.MemberOrdinal != uint64(j+1) {
			return ErrTaskConflict
		}
	}
	got, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, parent.ID, parent.Revision, head)
	if e != nil || !reflect.DeepEqual(got, parent) || !i.ledgerExactV2(ctx, g, p, h) || !goalDAGSelectedLockCurrentV1(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) {
		return ErrTaskConflict
	}
	return ctx.Err()
}

// Own prepared prefix is checked differently from untouched strict original
// rows; no use of B381's all-pristine child observer after the first CAS.
func (r *goalDAGNativeWindowPrepareRequestV2) exactChildren(ctx context.Context, s Service, i *goalDAGNativeWindowScopeIntentV2, parent task.Task, head string) error {
	a := i.activation
	criteria, ok, e := a.origin.Definition.Contract()
	if e != nil || !ok || criteria.Digest != a.review.Graph.AcceptanceDigest {
		return ErrTaskConflict
	}
	prefix := true
	selected := map[int]bool{}
	for _, idx := range r.selected {
		selected[idx] = true
		if r.children[idx].expected == nil {
			prefix = false
		} else if !prefix {
			return ErrTaskConflict
		}
	}
	for j, c := range r.children {
		item := a.items[j]
		child := a.children[j]
		if c.index != j || item.TaskID != c.original.ID || child.recheck() != nil || !goalDAGSelectedLockCurrentV1(workspaceLockPath(child.scope.StateDir, child.hash), c.locker) ||
			rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir) != nil || goalDAGAttachmentChildHistoryClearV1(ctx, child) != nil || goalDAGAttachmentNoJournalV1(child) != nil {
			return ErrTaskConflict
		}
		dirs, e := goalDAGScopedParentDirsV1(child)
		if e != nil || !goalDAGScopedSamePinsV1(c.dirs, dirs) {
			return ErrTaskConflict
		}
		node, ok := goalDAGFindNodeV1(a.review.Graph, item.TaskID)
		if !ok || goalDAGPreparationCheckPlanV1(ctx, child, node, c.original) != nil {
			return ErrTaskConflict
		}
		var criterion contract.AcceptanceCriterion
		found := false
		for _, x := range criteria.Criteria {
			if x.ID == item.GoalCriterionID && x.Required {
				criterion = x
				found = true
			}
		}
		if !found {
			return ErrTaskConflict
		}
		current, assign, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), c.original.ID)
		if e != nil || len(assign) != 0 {
			return ErrTaskConflict
		}
		if c.expected == nil {
			if !reflect.DeepEqual(current, c.original) || s.recheckGoalDAGClaimNodeV1(ctx, child, item, criterion, node) != nil {
				return ErrTaskConflict
			}
		} else if !selected[j] || !reflect.DeepEqual(current, *c.expected) || task.ValidateGoalDAGNativeWindowPreparedFromParentV2(parent, head, c.original, current, time.Now().UTC()) != nil {
			return ErrTaskConflict
		}
		if selected[j] {
			var w, rv task.GoalDAGParentNativeMemberV1
			wc, rc := 0, 0
			for _, x := range i.review.Roster.Members {
				m := x.Member
				if m.Subject.TaskID != string(c.original.ID) {
					continue
				}
				switch m.Subject.Role {
				case "worker":
					w = m
					wc++
				case "reviewer":
					rv = m
					rc++
				}
			}
			if wc != 1 || rc != 1 || w.PatchLeaf == nil || rv.PatchLeaf != nil {
				return ErrTaskConflict
			}
			facts, e := goalDAGNativeBudgetRoleCoordinatesV1(ctx, child, node)
			if e != nil || facts.workerConfig != w.Subject.ConfigFingerprint || facts.workerManifest != w.Subject.ToolManifestDigest || facts.workerCap != w.MaxModelRequests || facts.reviewConfig != rv.Subject.ConfigFingerprint || facts.reviewManifest != rv.Subject.ToolManifestDigest || facts.reviewCap != rv.MaxModelRequests {
				return ErrTaskConflict
			}
			leaf, e := goalDAGParentScopedLeafV1(ctx, child, *w.PatchLeaf)
			before, ok := i.leaves[c.original.ID]
			if e != nil || !ok || !goalDAGParentScopedSameLeafV1(before, leaf) {
				return ErrTaskConflict
			}
		}
	}
	return ctx.Err()
}

func (s Service) prepareLiveGoalDAGNativeWindowChildrenV2(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2, r *goalDAGNativeWindowPrepareRequestV2) error {
	hold := func(e error) error { return errors.Join(errGoalDAGNativeWindowPrepareHoldV2, e) }
	if r == nil || r.self != r || r.intent != i || r.bound == nil || r.bound.self != r.bound || r.bound.ctx != ctx || !r.used.CompareAndSwap(false, true) {
		return hold(ErrTaskConflict)
	}
	bound := r.bound
	parent, head, g, p, h := bound.parent, bound.head, bound.grant, bound.pin, bound.ledger
	check := func() error {
		if e := r.parentExact(ctx, i, parent, head, g, p, h); e != nil {
			return e
		}
		if e := r.exactChildren(ctx, s, i, parent, head); e != nil {
			return e
		}
		return r.parentExact(ctx, i, parent, head, g, p, h)
	}
	if e := check(); e != nil {
		return hold(e)
	}
	for _, idx := range r.selected {
		c := &r.children[idx]
		child := i.activation.children[idx]
		id := c.original.ID
		if r.checkpoint != nil {
			if e := r.checkpoint(goalDAGWindowBeforeChildPrepareV2, id); e != nil {
				return hold(e)
			}
		}
		if e := check(); e != nil {
			return hold(e)
		}
		lp := workspaceLockPath(child.scope.StateDir, child.hash)
		l, e := lock.AcquireExistingPinned(lp, c.locker)
		if e != nil {
			return hold(e)
		}
		facts := goalDAGNativeWindowPreparedMemberV2{TaskID: id}
		prepared, e := func() (out task.Task, retErr error) {
			defer func() {
				if e := l.Release(); e != nil {
					out = task.Task{}
					retErr = errors.Join(retErr, e)
				}
			}()
			if l.RequireExistingPinned(lp, c.locker) != nil || check() != nil {
				return out, ErrTaskConflict
			}
			b, e := task.NewGoalDAGNativeWindowClaimBindingV2(parent, head, c.original, time.Now().UTC())
			if e != nil {
				return out, e
			}
			draft := c.original
			if e = draft.PrepareGoalDAGNativeWindowClaimV2(b); e != nil {
				return out, e
			}
			if l.RequireExistingPinned(lp, c.locker) != nil || check() != nil {
				return out, ErrTaskConflict
			}
			result, e := tasksqlite.CommitGoalDAGNativeWindowClaimPreparationV2(ctx, i.parentPin, parent, head, child.scope.databasePath(child.hash), child.databaseFiles[0], c.original, draft)
			facts.AttemptedRevision, facts.AttemptedTaskDigest, facts.AttemptedBindingDigest = result.AttemptedRevision, result.AttemptedTaskDigest, result.AttemptedBindingDigest
			expected := draft
			expected.Revision++
			if e != nil || !result.Confirmed || !reflect.DeepEqual(result.Current, expected) {
				return out, errors.Join(e, ErrTaskConflict)
			}
			if r.checkpoint != nil {
				if e = r.checkpoint(goalDAGWindowAfterChildCommitV2, id); e != nil {
					return out, e
				}
			}
			c.expected = &expected
			if l.RequireExistingPinned(lp, c.locker) != nil || check() != nil {
				return out, ErrTaskConflict
			}
			return expected, nil
		}()
		if e != nil {
			r.out.Members = append(r.out.Members, facts)
			return hold(e)
		}
		if r.checkpoint != nil {
			if e = r.checkpoint(goalDAGWindowAfterChildReleaseV2, id); e != nil {
				r.out.Members = append(r.out.Members, facts)
				return hold(e)
			}
		}
		if e = check(); e != nil {
			r.out.Members = append(r.out.Members, facts)
			return hold(e)
		}
		facts.Confirmed, facts.Current = true, prepared
		r.out.Members = append(r.out.Members, facts)
	}
	// The last member's post-release check already verifies the complete
	// prepared prefix, untouched dependents, original parent and zero ledger
	// after its last checkpoint and lease release. No callback, I/O or
	// authority transition occurs between that proof and this return.
	// Repeating the identical full scan here only consumes the original
	// deadline; do not substitute a weaker check at any earlier barrier.
	if len(r.selected) != 2 || len(r.out.Members) != 2 {
		return hold(ErrTaskConflict)
	}
	for j, idx := range r.selected {
		if idx < 0 || idx >= len(r.children) || !r.out.Members[j].Confirmed || r.out.Members[j].TaskID != r.children[idx].original.ID {
			return hold(ErrTaskConflict)
		}
	}
	// Explicit wall/monotonic deadline, even if context timer delivery
	// lags. The original same-invocation context cannot be rearmed.
	if ctx.Err() != nil || !time.Now().Before(i.deadline) {
		return hold(ErrTaskConflict)
	}
	r.out.Complete = true
	return nil
}
