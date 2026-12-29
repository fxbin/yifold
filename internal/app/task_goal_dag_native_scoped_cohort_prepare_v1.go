//go:build darwin || linux

// [INPUT]: one live original scoped-only Goal owner.
// [OUTPUT]: factual all-original prepared child Task rows, never a permit.
// [POS]: one inline claim, no cold owner adoption, Workflow/Run or model.
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errGoalDAGScopedCohortPrepareHoldV1 = errors.New("original scoped cohort claim/preparation retained; no retry or live permit")

type goalDAGNativeSelectedChildFactsV1 struct {
	child              goalDAGObservedScopeV1
	item               GoalDAGPreviewItemV1
	node               GoalDAGNodeV1
	criterion          contract.AcceptanceCriterion
	member             task.GoalDAGParentNativeMemberV1
	original, prepared task.Task
	locker             os.FileInfo
}
type goalDAGScopedCohortChildReceiptV1 struct {
	TaskID                                    task.ID
	AttemptedRevision                         uint64
	PreparedTaskDigest, PreparedBindingDigest string
	StorageConfirmed                          bool
}
type goalDAGScopedCohortPreparationV1 struct {
	ReviewOnly, ClaimsConfirmed, Prepared bool
	ParentRevision                        uint64
	ParentHead                            string
	Children                              []goalDAGScopedCohortChildReceiptV1
}

func (c goalDAGNativeSelectedChildFactsV1) lockPath() string {
	return workspaceLockPath(c.child.scope.StateDir, c.child.hash)
}
func goalDAGSelectedLockCurrentV1(path string, original os.FileInfo) bool {
	canonical, e := filepath.EvalSymlinks(path)
	if e != nil || canonical != path {
		return false
	}
	now, e := scopedPermissionExistingLockV1(path)
	return e == nil && goalDAGParentScopedSameObjectV1(original, now)
}
func (c goalDAGNativeSelectedChildFactsV1) coordinates() task.GoalDAGNativeWorkerCoordinatesV1 {
	m := c.member
	return task.GoalDAGNativeWorkerCoordinatesV1{RunID: m.Subject.RunID, CreationEventID: m.CreationEventID, SessionID: m.Subject.SessionID, ConfigFingerprint: m.Subject.ConfigFingerprint, ToolManifestDigest: m.Subject.ToolManifestDigest, MaxModelRequests: m.MaxModelRequests}
}

// Neutral original child facts; never an authority or a write. An exact
// own-prepared prefix is reconstructed only from the original graph snapshot
// and the same live current parent, not a caller-provided latest row.
func (c goalDAGNativeSelectedChildFactsV1) expectedPrepared(parent task.Task, head string, roster task.GoalDAGParentNativeRosterV1, at time.Time) (task.Task, error) {
	binding, e := task.NewGoalDAGNativeClaimBindingV1(parent, head, c.original, c.coordinates(), &roster, at)
	if e != nil {
		return task.Task{}, e
	}
	draft := c.original
	if e = draft.PrepareGoalDAGNativeClaimV1(binding); e != nil {
		return task.Task{}, e
	}
	return draft, nil
}

func (c goalDAGNativeSelectedChildFactsV1) recheck(ctx context.Context, s Service, parent task.Task, head string, roster task.GoalDAGParentNativeRosterV1) error {
	if ctx == nil || ctx.Err() != nil || c.child.recheck() != nil || !goalDAGSelectedLockCurrentV1(c.lockPath(), c.locker) || rejectResidentMiniMaxReservedMutationV1(c.child.scope.StateDir) != nil {
		return ErrTaskConflict
	}
	row, assign, e := tasksqlite.ReadColdTask(ctx, c.child.scope.databasePath(c.child.hash), c.item.TaskID)
	if e != nil || len(assign) != 0 {
		return errors.Join(ErrTaskConflict, e)
	}
	if c.prepared.ID == "" {
		if !reflect.DeepEqual(row, c.original) || goalDAGParentClaimFreshChildV1(ctx, s, c.child, c.item, c.criterion, c.node) != nil {
			return ErrTaskConflict
		}
	} else {
		if !reflect.DeepEqual(row, c.prepared) || row.WorkflowBinding == nil || row.WorkflowBinding.GoalDAGClaim == nil || row.WorkflowBinding.GoalDAGClaim.NativeParent == nil || row.WorkflowBinding.Attached {
			return ErrTaskConflict
		}
		expected, e := c.expectedPrepared(parent, head, roster, row.WorkflowBinding.GoalDAGClaim.NativeParent.PreparedAt)
		if e != nil {
			return e
		}
		expected.Revision++
		if !reflect.DeepEqual(expected, row) || row.ValidateSchema() != nil {
			return ErrTaskConflict
		}
	}
	fp, cap, e := goalDAGNativeChildWorkerFactsV1(ctx, c.child, c.node, c.original)
	exactFP, manifest, me := goalDAGParentScopedWorkerCoordinatesV1(ctx, c.child, c.node)
	if e != nil || me != nil || fp != exactFP || fp != c.member.Subject.ConfigFingerprint || manifest != c.member.Subject.ToolManifestDigest || cap != c.member.MaxModelRequests {
		return errors.Join(ErrTaskConflict, e, me)
	}
	if goalDAGAttachmentChildHistoryClearV1(ctx, c.child) != nil || goalDAGAttachmentNoJournalV1(c.child) != nil || !goalDAGSelectedLockCurrentV1(c.lockPath(), c.locker) {
		return ErrTaskConflict
	}
	return c.child.recheck()
}

func (c goalDAGNativeSelectedChildFactsV1) leafExact(ctx context.Context, i *goalDAGParentScopedIntentV1) error {
	if c.member.PatchLeaf == nil {
		return ErrTaskConflict
	}
	leaf, e := goalDAGParentScopedLeafV1(ctx, c.child, *c.member.PatchLeaf)
	before, ok := i.leaves[c.item.TaskID]
	if e != nil || !ok || !goalDAGParentScopedSameLeafV1(before, leaf) {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// Each original child is observed under its own already existing FD lock.
// No parent lease is held here; all locks release before B224 is invoked.
func (s Service) preflightGoalDAGScopedChildrenV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) ([]goalDAGNativeSelectedChildFactsV1, error) {
	i, a := o.intent, o.intent.activation
	criteria, structured, e := a.origin.Definition.Contract()
	if e != nil || !structured || len(i.review.Roster.Members) != len(a.items) {
		return nil, ErrTaskConflict
	}
	out := make([]goalDAGNativeSelectedChildFactsV1, 0, len(a.items))
	for _, m := range i.review.Roster.Members {
		if ctx.Err() != nil || o.claimUsed.Load() || o.held.Load() || m.Subject.Role != "worker" || m.PatchLeaf == nil {
			return nil, ErrTaskConflict
		}
		c := goalDAGNativeSelectedChildFactsV1{member: m}
		for j, item := range a.items {
			if string(item.TaskID) == m.Subject.TaskID {
				c.item, c.child = item, a.children[j]
				break
			}
		}
		node, ok := goalDAGFindNodeV1(a.review.Graph, c.item.TaskID)
		if !ok {
			return nil, ErrTaskConflict
		}
		c.node = node
		for _, criterion := range criteria.Criteria {
			if criterion.ID == c.item.GoalCriterionID && criterion.Required {
				c.criterion = criterion
				break
			}
		}
		if c.criterion.ID == "" {
			return nil, ErrTaskConflict
		}
		c.locker, e = scopedPermissionExistingLockV1(c.lockPath())
		if e != nil {
			return nil, e
		}
		lease, e := lock.AcquireExistingPinned(c.lockPath(), c.locker)
		if e != nil {
			return nil, e
		}
		e = func() error {
			if lease.RequireExistingPinned(c.lockPath(), c.locker) != nil {
				return ErrTaskConflict
			}
			var assign []task.Assignment
			var e error
			c.original, assign, e = tasksqlite.ReadColdTask(ctx, c.child.scope.databasePath(c.child.hash), c.item.TaskID)
			if e != nil || len(assign) != 0 {
				return errors.Join(ErrTaskConflict, e)
			}
			if e = c.recheck(ctx, s, task.Task{}, "", i.review.Roster); e != nil {
				return e
			}
			if e = c.leafExact(ctx, i); e != nil {
				return e
			}
			return lease.RequireExistingPinned(c.lockPath(), c.locker)
		}()
		if e = errors.Join(e, lease.Release()); e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, nil
}

// This private proof receives only the complete B224 cohort produced within
// the current invocation. No cold result can recreate a cohort or authority.
func goalDAGScopedPreparedParentV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, c *goalDAGParentScopedCohortV1) (string, error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.held.Load() || !o.claimUsed.Load() || c == nil || c.self != c || c.owner != o || !time.Now().Before(c.deadline) {
		return "", ErrTaskConflict
	}
	i, a := o.intent, o.intent.activation
	deadline, e := o.cohortDeadlineV1()
	if e != nil || !deadline.Equal(c.deadline) || a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || !goalDAGSelectedLockCurrentV1(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) {
		return "", ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(c.current)
	n := len(i.review.Roster.Members)
	if e != nil || v.Sequence != uint64(3+n) || len(v.Claims) != n || v.ActiveSlots != n || !reflect.DeepEqual(v.Claims, c.claims) || v.NativeScope == nil || v.NativeScope.Pending != nil || v.SharedOutput != nil || v.NativeScope.Grant == nil || v.NativeScope.Pin == nil || v.NativeScope.Snapshot == nil || v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || v.NativeScope.Snapshot.Head != o.head || o.head.Sequence != 0 || !v.NativeScope.Selection.ScopedPermission || v.NativeScope.Selection.SharedOutput || !reflect.DeepEqual(v.NativeScope.Selection.Roster, i.review.Roster) || !reflect.DeepEqual(*v.NativeScope.Grant, o.grant) {
		return "", ErrTaskConflict
	}
	pin := task.GoalDAGParentScopedPermissionPinV1{Device: o.pin.Device, Inode: o.pin.Inode, DirectoryDevice: o.pin.DirectoryDevice, DirectoryInode: o.pin.DirectoryInode, ScopeKey: o.pin.ScopeKey, GrantDigest: o.pin.GrantDigest}
	if *v.NativeScope.Pin != pin {
		return "", ErrTaskConflict
	}
	for j, member := range i.review.Roster.Members {
		claim, ce := i.review.Roster.CurrentWorkerClaim(c.current, member.Subject)
		event := c.current.GoalDAGParentAuthority.Events[j+3]
		if ce != nil || claim.Parked || claim.LastAsk != nil || claim.TaskID != task.ID(member.Subject.TaskID) || claim.NodeDigest != member.NodeDigest || claim.PhysicalScopeDigest != member.PhysicalScopeDigest || event.Kind != task.GoalDAGParentCapacityClaimV1 || event.TaskID != claim.TaskID || event.ClaimDigest != claim.ClaimDigest {
			return "", ErrTaskConflict
		}
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, c.current.ID, c.current.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, c.current) || goalDAGParentClaimOriginV1(a, i.genesis, cold) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, v.NativeScope.Selection) != nil || !i.ledgerExact(ctx, o.grant, o.pin, o.head) || a.pristineExternal(ctx) != nil || ctx.Err() != nil || !time.Now().Before(c.deadline) {
		return "", ErrTaskConflict
	}
	return v.HeadDigest, nil
}

func (s Service) claimAndPrepareGoalDAGParentScopedCohortV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) (goalDAGScopedCohortPreparationV1, error) {
	return s.claimAndPrepareGoalDAGParentScopedCohortObservedV1(ctx, o, nil, nil)
}

// The checkpoints are solely synthetic observers of actual committed steps.
// There is no separate entry accepting a previously returned cohort or receipt.
func (s Service) claimAndPrepareGoalDAGParentScopedCohortObservedV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, afterClaims func() error, afterChildCommit func(task.ID, int) error) (goalDAGScopedCohortPreparationV1, error) {
	return s.claimPrepareNativeScopedCohortInlineV1(ctx, o, afterClaims, afterChildCommit, nil)
}

// Closed inline continuation; the actual selected proof never leaves this
// original claim invocation. Historical prepare-only remains unchanged.
func (s Service) claimPrepareNativeScopedCohortInlineV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, afterClaims func() error, afterChildCommit func(task.ID, int) error, attachment *goalDAGScopedNativeAttachRequestV1) (out goalDAGScopedCohortPreparationV1, retErr error) {
	out.ReviewOnly = true
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.held.Load() || o.claimUsed.Load() {
		return out, ErrTaskConflict
	}
	if attachment != nil && (!o.cohortBirthReviewedV1() || attachment.out == nil || attachment.out.AllAttached || len(attachment.states) != 0) {
		return out, ErrTaskConflict
	}
	deadline, e := o.cohortDeadlineV1()
	if e != nil {
		return out, e
	}
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	a := o.intent.activation
	// Reuse B224's existing exact issuance proof under the parent lock, then
	// release it before touching any original child lock.
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
	if e != nil {
		return out, e
	}
	e = o.checkCohortStageV1(ac, s, lease, o.current, 0, deadline)
	if e = errors.Join(e, lease.Release()); e != nil {
		return out, e
	}
	children, e := s.preflightGoalDAGScopedChildrenV1(ac, o)
	if e != nil {
		return out, e
	}
	if attachment != nil {
		attachment.states, e = s.preflightNativeScopedAttachmentDirsV1(ac, o, children)
		if e != nil || !o.cohortBirthReviewedV1() {
			return out, errors.Join(ErrTaskConflict, e)
		}
	}
	if attachment != nil && attachment.binding != nil && attachment.binding.draft != nil && attachment.binding.draft.artifact != nil {
		if e = s.preflightNativeScopedBirthArtifactDirsV1(ac, o, children, attachment); e != nil {
			return out, e
		}
	}
	if goalDAGScopedPairRequestV1(attachment) != nil {
		if e = s.preflightNativeScopedBirthPairsV1(ac, o, children, attachment); e != nil {
			return out, e
		}
	}
	// Only actual B224 one-use owner claim; future shared budget uses a different
	// typed source, never this scope-only ingress or the old per-root callback.
	cohort, e := s.claimGoalDAGParentScopedCohortV1(ac, o, nil)
	if e != nil || cohort == nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	out.ClaimsConfirmed = true
	out.ParentRevision = cohort.current.Revision
	defer func() {
		pair := goalDAGScopedPairRequestV1(attachment)
		if !out.Prepared || pair != nil && !pair.out.AllPairsBorn || attachment != nil && (!attachment.out.AllAttached || attachment.binding != nil && (!attachment.binding.out.AllBound || attachment.binding.draft != nil && (!attachment.binding.draft.out.Complete || attachment.binding.draft.artifact != nil && !attachment.binding.draft.artifact.out.Complete))) {
			o.held.Store(true)
			retErr = errors.Join(retErr, errGoalDAGScopedCohortPrepareHoldV1)
			if attachment != nil {
				retErr = errors.Join(retErr, errGoalDAGScopedNativeAttachmentHoldV1)
			}
		}
	}()
	// Preserve the exact already-returned B224 coordinates even if the
	// subsequent independent re-observation cannot confirm the current row.
	claimView, e := task.ReadGoalDAGParentCapacityV1(cohort.current)
	if e != nil {
		return out, e
	}
	out.ParentHead = claimView.HeadDigest
	proof := &goalDAGNativeSelectedChildrenV1{scopedOwner: o, scopedCohort: cohort, scopedChildren: children}
	if e = s.prepareGoalDAGNativeSelectedChildrenV1(ac, proof, &out, afterClaims, afterChildCommit); e != nil {
		return out, e
	}
	out.Prepared = true
	if attachment != nil {
		if e = s.attachNativeScopedSelectedChildrenV1(ac, proof, attachment); e != nil {
			return out, e
		}
		if attachment.binding != nil {
			if e = s.bindNativeScopedSelectedChildrenV1(ac, proof, attachment); e != nil {
				return out, e
			}
		}
	}
	return out, nil
}
