//go:build darwin || linux

// [INPUT]: same original prospectively reviewed scoped-only live cohort after
// every actual original child Journal pair and rooted artifact publication.
// [OUTPUT]: one exact parent-row factual birth confirmation; no execution permit.
// [POS]: no parent/child lease nesting, no cold adoption/replay/first send.
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"sync/atomic"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errGoalDAGNativeParentBirthPublishHoldV1 = errors.New("original native parent birth publication unconfirmed; retain original facts, no retry or dispatch")

type goalDAGScopedBirthPublishResultV1 struct {
	ReviewOnly, ParentConfirmed      bool
	Pairs                            goalDAGScopedBirthPairResultV1
	AttemptedParentRevision          uint64
	AttemptedParentHead, BirthDigest string
}
type goalDAGScopedBirthPublishRequestV1 struct {
	self       *goalDAGScopedBirthPublishRequestV1
	original   *goalDAGParentScopedOwnerV1
	out        *goalDAGScopedBirthPublishResultV1
	used       atomic.Bool
	checkpoint func(string) error
	runtime    *goalDAGScopedRuntimeOwnerRequestV1
}

func (s Service) claimPrepareAttachBindBirthPublishNativeScopedCohortV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) (goalDAGScopedBirthPublishResultV1, error) {
	return s.claimPrepareAttachBindBirthPublishNativeScopedCohortObservedV1(ctx, o, nil)
}
func (s Service) claimPrepareAttachBindBirthPublishNativeScopedCohortObservedV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, checkpoint func(string) error) (out goalDAGScopedBirthPublishResultV1, err error) {
	return s.claimPrepareAttachBindBirthPublishNativeScopedCohortInlineV1(ctx, o, checkpoint, nil)
}
func (s Service) claimPrepareAttachBindBirthPublishNativeScopedCohortInlineV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, checkpoint func(string) error, runtime *goalDAGScopedRuntimeOwnerRequestV1) (out goalDAGScopedBirthPublishResultV1, err error) {
	out.ReviewOnly = true
	if runtime != nil && !runtime.validInitialModeBeforeClaimV1(o) {
		return out, ErrTaskConflict
	}

	pairOut := &out.Pairs
	pairOut.ReviewOnly = true
	aout := &pairOut.Artifacts
	aout.ReviewOnly = true
	aout.Draft.ReviewOnly = true
	aout.Draft.Binding.ReviewOnly = true
	aout.Draft.Binding.Attachment.ReviewOnly = true
	pub := &goalDAGScopedBirthPublishRequestV1{original: o, out: &out, checkpoint: checkpoint, runtime: runtime}
	pub.self = pub
	a := &goalDAGScopedBirthArtifactRequestV1{out: aout, original: o, pair: &goalDAGScopedBirthPairRequestV1{out: pairOut, original: o, publication: pub}}
	defer a.close()
	req := &goalDAGScopedNativeAttachRequestV1{out: &aout.Draft.Binding.Attachment, binding: &goalDAGScopedNativeBindRequestV1{out: &aout.Draft.Binding, draft: &goalDAGScopedBirthDraftRequestV1{out: &aout.Draft, artifact: a}}}
	aout.Draft.Binding.Attachment.Preparation, err = s.claimPrepareNativeScopedCohortInlineV1(ctx, o, nil, nil, req)
	return out, err
}
func (p *goalDAGScopedBirthPublishRequestV1) observe(stage string) error {
	if p.checkpoint != nil {
		return p.checkpoint(stage)
	}
	return nil
}

// Independently observe the current expected parent under its original lease.
// After publication the immutable original prebirth row remains the child
// binding anchor, but is no longer the current parent. Never normalize this
// distinction by accepting a later row or by minting another owner.
func (s Service) goalDAGScopedParentBirthCurrentV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, lease *lock.Lock, prior, expected task.Task, birth *task.GoalDAGParentNativeCohortBirthV1) error {
	return s.goalDAGScopedParentBirthCurrentCheckedV1(ctx, p, lease, nil, prior, expected, birth)
}

// Closed physical branches: original parent FD for publication, or original
// child+Workflow FD for postbirth immutable parent observation. Never nested.
func (s Service) goalDAGScopedParentBirthCurrentCheckedV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, lease *lock.Lock, child *goalDAGScopedNativeInitialAskSessionV1, prior, expected task.Task, birth *task.GoalDAGParentNativeCohortBirthV1) error {
	if ctx == nil || ctx.Err() != nil || p == nil || p.scopedOwner == nil || p.scopedCohort == nil || (lease == nil) == (child == nil) || (child != nil && birth == nil) {
		return ErrTaskConflict
	}
	o, c := p.scopedOwner, p.scopedCohort
	if !o.cohortBirthReviewedV1() || !o.claimUsed.Load() || o.held.Load() || c.self != c || c.owner != o || !reflect.DeepEqual(c.current, prior) {
		return ErrTaskConflict
	}
	deadline, e := o.cohortDeadlineV1()
	if e != nil || !deadline.Equal(c.deadline) || !time.Now().Before(deadline) {
		return ErrTaskConflict
	}
	i, a := o.intent, o.intent.activation
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	before, e := task.ReadGoalDAGParentCapacityV1(prior)
	if e != nil || before.NativeScope == nil || before.NativeScope.Birth != nil || before.NativeScope.OwedBirthSlots != 1 || before.NativeScope.Pending != nil || before.Sequence != uint64(3+len(i.review.Roster.Members)) || len(before.Claims) != len(i.review.Roster.Members) || before.ActiveSlots != len(before.Claims) || !reflect.DeepEqual(before.Claims, c.claims) || before.SharedOutput != nil {
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(expected)
	if e != nil || v.NativeScope == nil || v.SharedOutput != nil || v.NativeScope.Pending != nil || v.NativeScope.Grant == nil || v.NativeScope.Pin == nil || v.NativeScope.Snapshot == nil || v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || v.NativeScope.Snapshot.Head != o.head || o.head.Sequence != 0 || !reflect.DeepEqual(*v.NativeScope.Grant, o.grant) || !reflect.DeepEqual(v.Claims, before.Claims) || v.ActiveSlots != before.ActiveSlots || !reflect.DeepEqual(v.NativeScope.Selection, before.NativeScope.Selection) || !v.NativeScope.Selection.CohortBirthRequired || !v.NativeScope.Selection.ScopedPermission || v.NativeScope.Selection.SharedOutput {
		return ErrTaskConflict
	}
	pin := task.GoalDAGParentScopedPermissionPinV1{Device: o.pin.Device, Inode: o.pin.Inode, DirectoryDevice: o.pin.DirectoryDevice, DirectoryInode: o.pin.DirectoryInode, ScopeKey: o.pin.ScopeKey, GrantDigest: o.pin.GrantDigest}
	if *v.NativeScope.Pin != pin {
		return ErrTaskConflict
	}
	if birth == nil {
		if !reflect.DeepEqual(expected, prior) || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 || v.Sequence != before.Sequence {
			return ErrTaskConflict
		}
		if h, e := goalDAGScopedPreparedParentV1(ctx, o, c); e != nil || h != before.HeadDigest {
			return ErrTaskConflict
		}
	} else {
		if v.Sequence != before.Sequence+1 || expected.Revision != prior.Revision+1 || v.NativeScope.Birth == nil || !reflect.DeepEqual(*v.NativeScope.Birth, *birth) || v.NativeScope.OwedBirthSlots != 0 || task.ValidateGoalDAGParentCapacityTransitionV1(prior, expected, false) != nil {
			return ErrTaskConflict
		}
	}
	physical := func() bool {
		owned := false
		if lease != nil {
			owned = lease.RequireExistingPinned(lp, a.locker) == nil
		} else {
			owned = child.self == child && child.original == o && child.owner != nil && child.owner.proof == p && child.requireLease(ctx) == nil && goalDAGSelectedLockCurrentV1(lp, a.locker)
		}
		return owned && a.pristineExternal(ctx) == nil && goalDAGParentClaimScopePinsV1(a) == nil && goalDAGParentUnselectedLedgerAbsentV1(ctx, a, v.NativeScope.Selection) == nil && i.ledgerExact(ctx, o.grant, o.pin, o.head) && ctx.Err() == nil && time.Now().Before(deadline)
	}
	if !physical() {
		return ErrTaskConflict
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, expected.ID, expected.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, expected) || goalDAGParentClaimOriginV1(a, i.genesis, cold) != nil || !physical() {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// Derive the proof only from the same in-memory original owner plus independent
// actual cold observations; no digest, receipt, path or Run ID supplied by a
// later caller is a substitute. The original prebirth row is the only child
// anchor, even when a separately verified current parent has advanced by one.
func (s Service) deriveNativeScopedParentBirthV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1, prior task.Task) (task.GoalDAGParentNativeCohortBirthV1, error) {
	var zero task.GoalDAGParentNativeCohortBirthV1
	r := goalDAGScopedPairRequestV1(req)
	if ctx == nil || ctx.Err() != nil || p == nil || r == nil || r.original != p.scopedOwner || r.out == nil || !r.out.AllPairsBorn || !r.attempted || !req.binding.draft.artifact.out.Complete {
		return zero, ErrTaskConflict
	}
	original, roster, mode, n, e := p.metadata()
	if e != nil || mode != task.GoalDAGNativeScopedOnlyV1 || !reflect.DeepEqual(original, prior) || p.validateOrder(roster, n) != nil || len(req.states) != n || len(req.binding.draft.artifact.states) != n || len(r.out.Children) != n {
		return zero, ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(prior)
	if e != nil || v.NativeScope == nil || v.NativeScope.Grant == nil || v.NativeScope.Pin == nil || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 || v.Sequence != uint64(3+n) {
		return zero, ErrTaskConflict
	}
	if e = s.recheckNativeScopedAttachmentChildrenAgainstParentV1(ctx, p, req.states, prior, roster, v.HeadDigest, n); e != nil {
		return zero, e
	}
	if e = s.recheckNativeScopedBirthArtifactsV1(ctx, p, req); e != nil {
		return zero, e
	}
	pin, e := task.GoalDAGNativeScopedPermissionPinDigestV1(*v.NativeScope.Pin, *v.NativeScope.Grant)
	if e != nil {
		return zero, e
	}
	b := task.GoalDAGParentNativeCohortBirthV1{Version: 1, PriorParentSequence: v.Sequence, PriorParentRevision: prior.Revision, PriorParentHead: v.HeadDigest, RosterDigest: roster.Digest, ScopeGrantDigest: v.NativeScope.Pin.GrantDigest, ScopePinDigest: pin}
	for j := 0; j < n; j++ {
		c, st := p.child(j), &req.states[j]
		art := &req.binding.draft.artifact.states[j]
		if st.birth == nil || !st.birth.confirmed || st.birth.pin.File == nil || st.birth.pin.Directory == nil || !r.out.Children[j].Initialized || !r.out.Children[j].Confirmed || r.out.Children[j].TaskID != c.original.ID || st.attached.WorkflowBinding == nil {
			return zero, ErrTaskConflict
		}
		row, assign, e := tasksqlite.ReadColdTask(ctx, c.child.scope.databasePath(c.child.hash), c.original.ID)
		if e != nil || len(assign) != 0 || !reflect.DeepEqual(row, st.attached) || row.WorkflowBinding == nil || row.WorkflowBinding.GoalDAGClaim == nil || row.WorkflowBinding.GoalDAGClaim.NativeParent == nil || !row.WorkflowBinding.Attached {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		anchor := row.WorkflowBinding.GoalDAGClaim.NativeParent
		td, e := task.GoalDAGNativeSelectedAttachedTaskDigestV1(row)
		bd, be := canonicaljson.Fingerprint("yifold.goal-dag.native-selected-attached-binding.v1", *row.WorkflowBinding)
		if e != nil || be != nil || td != st.attachedDigest || td == "" || !contract.ValidEvidenceDigest(bd) {
			return zero, ErrTaskConflict
		}
		wfPath := workflowDBPath(c.child.scope.StateDir, c.child.hash)
		wfPin, e := os.Lstat(wfPath)
		if e != nil || !os.SameFile(wfPin, c.child.databaseFiles[1]) || wfPin.Mode() != c.child.databaseFiles[1].Mode() {
			return zero, ErrTaskConflict
		}
		wid := workflow.ID(row.WorkflowBinding.WorkflowID)
		wh := workflowsqlite.ColdWorkflowHeadV1{Sequence: 2, EventHash: st.started.EventHash}
		chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, wfPath, wfPin, c.child.hash, wid, &wh)
		if e != nil || len(chain.Events) != 2 || !reflect.DeepEqual(chain.Events[0], st.created) || !reflect.DeepEqual(chain.Events[1], st.started) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		actual, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(ctx, goalDAGWorkerJournalPathV1(c.child), st.birth.pin, st.birth.fact.Events, st.birth.fact.Route)
		if e != nil || !reflect.DeepEqual(actual, st.birth.fact.Events) || !reflect.DeepEqual(actual, r.out.Children[j].Attempted) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		actualFact, e := goalDAGScopedBirthDraftsV1(p, c, st, prior, actual[0].OccurredAt, actual[1].OccurredAt, actual[1].EventID)
		if e != nil || !reflect.DeepEqual(actualFact, st.birth.fact) || !reflect.DeepEqual(actual, actualFact.Events) || actualFact.ConfigRef != art.objects[0].Ref || actualFact.TaskRef != art.objects[1].Ref || !bytes.Equal(actualFact.ConfigJSON, art.objects[0].Raw) || !bytes.Equal(actualFact.TaskJSON, art.objects[1].Raw) || art.objects[0].file == nil || art.objects[1].file == nil || !art.objectCurrent(&art.objects[0]) || !art.objectCurrent(&art.objects[1]) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		rd, e := actualFact.Route.Digest()
		memberCoord, ce := c.member.NativeCoordinateDigest()
		event := prior.GoalDAGParentAuthority.Events[3+j]
		claim, cle := roster.CurrentWorkerClaim(prior, c.member.Subject)
		if e != nil || ce != nil || cle != nil || claim.Parked || claim.LastAsk != nil || claim.ClaimDigest != row.WorkflowBinding.GoalDAGClaim.ClaimDigest || event.Kind != task.GoalDAGParentCapacityClaimV1 || event.TaskID != row.ID || event.Sequence != anchor.ClaimSequence || event.EventHash != anchor.ClaimEventHash || anchor.ObservedParentHead != v.HeadDigest || memberCoord != anchor.NativeCoordinateDigest || r.out.Children[j].RunID != actual[0].RunID || string(actual[0].RunID) != c.member.Subject.RunID || actual[0].EventID != c.member.CreationEventID {
			return zero, ErrTaskConflict
		}
		if j > 0 && b.Children[j-1].TaskID >= row.ID {
			return zero, ErrTaskConflict
		}
		b.Children = append(b.Children, task.GoalDAGNativeCohortChildBirthV1{TaskID: row.ID, AttachedRevision: row.Revision, AttachedTaskDigest: td, AttachedBindingDigest: bd, ClaimSequence: event.Sequence, ClaimEventHash: event.EventHash, ClaimDigest: claim.ClaimDigest, SelectionDigest: anchor.SelectionDigest, NativeCoordinateDigest: memberCoord, PhysicalScopeDigest: c.child.physical, WorkflowID: string(wid), WorkflowCreatedHash: "sha256:" + chain.Events[0].EventHash, WorkflowStartedHash: "sha256:" + chain.Events[1].EventHash, RunID: string(actual[0].RunID), CreationEventID: actual[0].EventID, SessionID: actualFact.Route.SessionID, RunCreatedHash: "sha256:" + actual[0].EventHash, RunStartedHash: "sha256:" + actual[1].EventHash, PermissionRouteDigest: rd})
	}
	if e = s.recheckNativeScopedBirthArtifactsV1(ctx, p, req); e != nil {
		return zero, e
	}
	b.Digest, e = b.ExpectedDigest()
	if e != nil {
		return zero, e
	}
	return b, nil
}

func (s Service) publishNativeScopedParentBirthV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1) (retErr error) {
	r := goalDAGScopedPairRequestV1(req)
	if r == nil || r.publication == nil || p == nil || p.scopedOwner == nil {
		return ErrTaskConflict
	}
	x, o := r.publication, p.scopedOwner
	defer func() {
		if x.out == nil || !x.out.ParentConfirmed {
			o.held.Store(true)
			retErr = errors.Join(retErr, errGoalDAGNativeParentBirthPublishHoldV1)
		}
	}()
	if x.self != x || x.original != o || x.out == nil || x.out.ParentConfirmed || x.out.AttemptedParentRevision != 0 || x.out.AttemptedParentHead != "" || x.out.BirthDigest != "" || r.out != &x.out.Pairs || !x.used.CompareAndSwap(false, true) || !r.out.AllPairsBorn {
		return ErrTaskConflict
	}
	prior, _, _, _, e := goalDAGScopedNativeAttachParentV1(ctx, p)
	if e != nil {
		return e
	}
	i, a := o.intent, o.intent.activation
	deadline, e := o.cohortDeadlineV1()
	if e != nil {
		return e
	}
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	// Last child lease has returned before this original parent-only lease.
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return e
	}
	defer func() {
		if le := lease.Release(); le != nil {
			x.out.ParentConfirmed = false
			retErr = errors.Join(retErr, le)
		}
	}()
	if e = s.goalDAGScopedParentBirthCurrentV1(ac, p, lease, prior, prior, nil); e != nil {
		return e
	}
	b, e := s.deriveNativeScopedParentBirthV1(ac, p, req, prior)
	if e != nil {
		return e
	}
	// Synthetic callback only; re-observe entire actual cohort after it. Never
	// hold a real human/network callback under this parent-only lease.
	if x.checkpoint != nil {
		if e = x.observe("before_parent_birth"); e != nil {
			return e
		}
		again, e := s.deriveNativeScopedParentBirthV1(ac, p, req, prior)
		if e != nil || !reflect.DeepEqual(again, b) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	if e = s.goalDAGScopedParentBirthCurrentV1(ac, p, lease, prior, prior, nil); e != nil {
		return e
	}
	next, e := task.AdvanceGoalDAGParentScopedPermissionV1(prior, b.PriorParentHead, task.GoalDAGParentNativeCohortBirthConfirmedV1, task.GoalDAGParentScopedPermissionEvidenceV1{Birth: &b}, time.Now().UTC())
	if e != nil {
		return e
	}
	view, e := task.ReadGoalDAGParentCapacityV1(next)
	if e != nil || view.NativeScope == nil || view.NativeScope.Birth == nil || !reflect.DeepEqual(*view.NativeScope.Birth, b) || view.NativeScope.OwedBirthSlots != 0 {
		return ErrTaskConflict
	}
	if e = lease.RequireExistingPinned(lp, a.locker); e != nil || ac.Err() != nil || !time.Now().Before(deadline) || !i.ledgerExact(ac, o.grant, o.pin, o.head) || goalDAGParentUnselectedLedgerAbsentV1(ac, a, view.NativeScope.Selection) != nil {
		return ErrTaskConflict
	}
	receipt, e := tasksqlite.CommitGoalDAGParentCapacityV1(ac, i.parentPin, prior, next)
	x.out.AttemptedParentRevision, x.out.AttemptedParentHead = receipt.AttemptedRevision, receipt.AttemptedHead
	if receipt.AttemptedRevision != 0 {
		x.out.BirthDigest = b.Digest
	}
	if e != nil || !receipt.Confirmed || receipt.AttemptedRevision != next.Revision || receipt.AttemptedHead != view.HeadDigest || !reflect.DeepEqual(receipt.Current, next) {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = x.observe("after_parent_birth"); e != nil {
		return e
	}
	// The actual parent may contain the fact even on any following HOLD. Never
	// re-enter an old prior-row path, downgrade, undo, or promote cold history.
	if e = s.goalDAGScopedParentBirthCurrentV1(ac, p, lease, prior, next, &b); e != nil {
		return e
	}
	actual, e := s.deriveNativeScopedParentBirthV1(ac, p, req, prior)
	if e != nil || !reflect.DeepEqual(actual, b) {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = s.goalDAGScopedParentBirthCurrentV1(ac, p, lease, prior, next, &b); e != nil {
		return e
	}
	if x.runtime != nil {
		if e = x.runtime.recordConfirmed(x, prior, next, b); e != nil {
			return e
		}
	}
	x.out.ParentConfirmed = true
	return nil
}
