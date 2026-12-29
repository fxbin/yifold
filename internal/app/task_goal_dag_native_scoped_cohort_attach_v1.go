//go:build darwin || linux

// [INPUT]: original prospectively reviewed birth-required scoped owner.
// [OUTPUT]: factual all-original selected WorkflowCreated and attached Tasks.
// [POS]: same invocation complete claim/prepare/attach, no detached receipt,
// native Run, model, acceptance, retry or live birth permit.
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errGoalDAGScopedNativeAttachmentHoldV1 = errors.New("original native scoped attachment retained; no retry or live birth permit")

type goalDAGScopedNativeAttachmentChildReceiptV1 struct {
	TaskID                                             task.ID
	WorkflowID                                         workflow.ID
	AttemptedCreatedEventID, AttemptedCreatedEventHash string
	WorkflowCreated                                    bool
	AttemptedAttachedRevision                          uint64
	AttemptedAttachedTaskDigest, AttemptedMarkerDigest string
	AttachmentConfirmed                                bool
}
type goalDAGScopedNativeAttachmentV1 struct {
	ReviewOnly, AllAttached bool
	Preparation             goalDAGScopedCohortPreparationV1
	Children                []goalDAGScopedNativeAttachmentChildReceiptV1
}

// Original physical and committed facts remain only in the inline request.
// Future birth must consume this same invocation, not re-mint from its public
// factual result. Retain exact established lock identities for existing-only
// reacquisition; do not create new locks after attach or an unknown write.
type goalDAGScopedNativeAttachedChildFactsV1 struct {
	taskID                            task.ID
	dirs                              [3]os.FileInfo
	workflowLockDir, workflowLockFile os.FileInfo
	definitionJSON                    []byte
	created, started                  workflow.Event
	receipt                           task.GoalDAGClaimAttachmentV1
	attached                          task.Task
	attachedDigest                    string
	birth                             *goalDAGScopedBirthPairChildV1
}
type goalDAGScopedNativeAttachRequestV1 struct {
	out                         *goalDAGScopedNativeAttachmentV1
	states                      []goalDAGScopedNativeAttachedChildFactsV1
	afterCreated, afterAttached func(task.ID, int) error
	binding                     *goalDAGScopedNativeBindRequestV1
}

func (s Service) claimPrepareAndAttachGoalDAGNativeScopedCohortV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) (goalDAGScopedNativeAttachmentV1, error) {
	return s.claimPrepareAndAttachGoalDAGNativeScopedCohortObservedV1(ctx, o, nil, nil)
}
func (s Service) claimPrepareAndAttachGoalDAGNativeScopedCohortObservedV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, afterCreated, afterAttached func(task.ID, int) error) (out goalDAGScopedNativeAttachmentV1, err error) {
	out.ReviewOnly = true
	request := &goalDAGScopedNativeAttachRequestV1{out: &out, afterCreated: afterCreated, afterAttached: afterAttached}
	out.Preparation, err = s.claimPrepareNativeScopedCohortInlineV1(ctx, o, nil, nil, request)
	return out, err
}

// Observe original child directory pins under the original child workspace
// lease before spending any parent claim. No Workflow ID/lock is minted here.
func (s Service) preflightNativeScopedAttachmentDirsV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, children []goalDAGNativeSelectedChildFactsV1) ([]goalDAGScopedNativeAttachedChildFactsV1, error) {
	if ctx == nil || ctx.Err() != nil || !o.cohortBirthReviewedV1() || o.claimUsed.Load() || len(children) != len(o.intent.review.Roster.Members) {
		return nil, ErrTaskConflict
	}
	states := make([]goalDAGScopedNativeAttachedChildFactsV1, 0, len(children))
	for _, c := range children {
		st := goalDAGScopedNativeAttachedChildFactsV1{taskID: c.original.ID}
		lease, e := lock.AcquireExistingPinned(c.lockPath(), c.locker)
		if e != nil {
			return nil, e
		}
		e = func() error {
			if e := lease.RequireExistingPinned(c.lockPath(), c.locker); e != nil {
				return e
			}
			if e := c.recheck(ctx, s, task.Task{}, "", o.intent.review.Roster); e != nil {
				return e
			}
			if e := c.leafExact(ctx, o.intent); e != nil {
				return e
			}
			var e error
			st.dirs, e = goalDAGScopedParentDirsV1(c.child)
			if e != nil {
				return e
			}
			dbDir := filepath.Dir(workflowDBPath(c.child.scope.StateDir, c.child.hash))
			if dbDir != filepath.Dir(c.child.scope.databasePath(c.child.hash)) {
				return ErrTaskConflict
			}
			dir := filepath.Join(dbDir, "workflow-locks")
			if _, e = os.Lstat(dir); e == nil {
				if _, e = projectVerificationPairPrivateDir(dir); e != nil {
					return e
				}
			} else if !errors.Is(e, os.ErrNotExist) {
				return e
			}
			repin, e := goalDAGScopedParentDirsV1(c.child)
			if e != nil || !goalDAGScopedSamePinsV1(st.dirs, repin) {
				return ErrTaskConflict
			}
			return lease.RequireExistingPinned(c.lockPath(), c.locker)
		}()
		if e = errors.Join(e, lease.Release()); e != nil {
			return nil, e
		}
		states = append(states, st)
	}
	return states, nil
}

func goalDAGScopedNativeAttachParentV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1) (task.Task, task.GoalDAGParentNativeRosterV1, string, int, error) {
	var zero task.Task
	var zr task.GoalDAGParentNativeRosterV1
	if p == nil || p.scopedOwner == nil || p.scopedCohort == nil || !p.scopedOwner.cohortBirthReviewedV1() {
		return zero, zr, "", 0, ErrTaskConflict
	}
	parent, roster, mode, n, e := p.metadata()
	if e != nil || mode != task.GoalDAGNativeScopedOnlyV1 || p.validateOrder(roster, n) != nil {
		return zero, zr, "", 0, ErrTaskConflict
	}
	head, e := p.parent(ctx)
	if e != nil {
		return zero, zr, "", 0, e
	}
	v, e := task.ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.HeadDigest != head || v.NativeScope == nil || !v.NativeScope.Selection.CohortBirthRequired || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 {
		return zero, zr, "", 0, ErrTaskConflict
	}
	return parent, roster, head, n, nil
}

func goalDAGNativeScopedCreatedExactV1(ctx context.Context, c *goalDAGNativeSelectedChildFactsV1, st *goalDAGScopedNativeAttachedChildFactsV1) error {
	if st.created.Seq != 1 || st.created.WorkflowID != workflow.ID(c.prepared.WorkflowBinding.WorkflowID) || st.created.WorkspaceHash != c.child.hash {
		return ErrTaskConflict
	}
	path := workflowDBPath(c.child.scope.StateDir, c.child.hash)
	info, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, c.child.databaseFiles[1]) || info.Mode() != c.child.databaseFiles[1].Mode() {
		return ErrTaskConflict
	}
	id := workflow.ID(c.prepared.WorkflowBinding.WorkflowID)
	createdHead := workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: st.created.EventHash}
	if st.started.Seq == 0 {
		actual, e := goalDAGAttachmentReadCreatedV1(ctx, c.child, st.created)
		if e != nil || !reflect.DeepEqual(actual, st.created) {
			return ErrTaskConflict
		}
		if e = workflowsqlite.RequireColdGoalDAGNativeSelectedCreatedReservationV1(ctx, path, info, c.child.hash, id, createdHead, domain.RunID(c.member.Subject.RunID), c.member.CreationEventID); e != nil {
			return e
		}
	} else {
		if st.attached.ID == "" || st.started.Seq != 2 || st.started.Type != workflow.EventStepStarted || st.started.WorkflowID != id || st.started.WorkspaceHash != c.child.hash || st.started.PrevHash != st.created.EventHash {
			return ErrTaskConflict
		}
		boundHead := workflowsqlite.ColdWorkflowHeadV1{Sequence: 2, EventHash: st.started.EventHash}
		chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, c.child.hash, id, &boundHead)
		if e != nil || len(chain.Events) != 2 || !reflect.DeepEqual(chain.Events[0], st.created) || !reflect.DeepEqual(chain.Events[1], st.started) || chain.Snapshot == nil || chain.Snapshot.LastSeq != 2 || chain.Snapshot.GoalDAGClaimIntent == nil || !chain.Snapshot.GoalDAGClaimIntent.HasNativeSelectedClaimV1() {
			return ErrTaskConflict
		}
		if e = workflowsqlite.RequireColdGoalDAGNativeSelectedFirstWorkerReservationV1(ctx, path, info, c.child.hash, id, createdHead, boundHead, domain.RunID(c.member.Subject.RunID), c.member.CreationEventID); e != nil {
			return e
		}
	}
	lockPath := workflowInstanceLockPath(c.child.scope.StateDir, c.child.hash, id)
	lockDir, e := projectVerificationPairPrivateDir(filepath.Dir(lockPath))
	lockFile, fe := os.Lstat(lockPath)
	resolved, re := filepath.EvalSymlinks(lockPath)
	if e != nil || fe != nil || re != nil || resolved != lockPath || !goalDAGNativeWorkflowSameV1(st.workflowLockDir, lockDir) || !goalDAGNativeWorkflowLockPrivateFileV1(lockFile) || !goalDAGNativeWorkflowSameV1(st.workflowLockFile, lockFile) {
		return ErrTaskConflict
	}
	return nil
}

// Check the exact own prepared/created/attached prefix only. No generic latest
// row adoption. Attached prefix is reconstructed from its original prepared
// row and exact own receipt, because the live B251 matcher requires the
// original current row still be prepared.
func (s Service) recheckNativeScopedAttachmentChildrenV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, states []goalDAGScopedNativeAttachedChildFactsV1) error {
	parent, roster, head, n, e := goalDAGScopedNativeAttachParentV1(ctx, p)
	if e != nil || len(states) != n {
		return ErrTaskConflict
	}
	if e = s.recheckNativeScopedAttachmentChildrenAgainstParentV1(ctx, p, states, parent, roster, head, n); e != nil {
		return e
	}
	after, _, h, _, e := goalDAGScopedNativeAttachParentV1(ctx, p)
	if e != nil || h != head || !reflect.DeepEqual(after, parent) {
		return ErrTaskConflict
	}
	return nil
}

// Factual child/Workflow/Journal observation against the exact original
// prebirth parent anchor. It is not a current parent authority check.
func (s Service) recheckNativeScopedAttachmentChildrenAgainstParentV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, states []goalDAGScopedNativeAttachedChildFactsV1, parent task.Task, roster task.GoalDAGParentNativeRosterV1, head string, n int) error {
	return s.recheckNativeScopedAttachmentChildrenWithInitialAskV1(ctx, p, states, parent, roster, head, n, nil)
}
func (s Service) recheckNativeScopedAttachmentChildrenWithInitialAskV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, states []goalDAGScopedNativeAttachedChildFactsV1, parent task.Task, roster task.GoalDAGParentNativeRosterV1, head string, n int, active *goalDAGScopedNativeInitialAskSessionV1) error {
	return s.recheckNativeScopedAttachmentChildrenWithDualAskV1(ctx, p, states, parent, roster, head, n, active, nil)
}
func (s Service) recheckNativeScopedAttachmentChildrenWithDualAskV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, states []goalDAGScopedNativeAttachedChildFactsV1, parent task.Task, roster task.GoalDAGParentNativeRosterV1, head string, n int, active *goalDAGScopedNativeInitialAskSessionV1, dual *goalDAGScopedNativeDualInitialAskV1) error {
	if p == nil || len(states) != n || p.validateOrder(roster, n) != nil || goalDAGScopedBirthPrefixV1(states) != nil || (active != nil && dual != nil) {
		return ErrTaskConflict
	}
	prefix := true
	bindPrefix := true
	for j := 0; j < n; j++ {
		c, st := p.child(j), &states[j]
		if st.started.Seq == 0 {
			bindPrefix = false
		} else if !bindPrefix || st.attached.ID == "" {
			return ErrTaskConflict
		}
		if c.prepared.ID == "" || st.taskID != c.original.ID || c.prepared.ID != st.taskID || c.child.recheck() != nil || !goalDAGSelectedLockCurrentV1(c.lockPath(), c.locker) || rejectResidentMiniMaxReservedMutationV1(c.child.scope.StateDir) != nil {
			return ErrTaskConflict
		}
		dirs, e := goalDAGScopedParentDirsV1(c.child)
		if e != nil || !goalDAGScopedSamePinsV1(st.dirs, dirs) {
			return ErrTaskConflict
		}
		expected, e := c.expectedPrepared(parent, head, roster, c.prepared.WorkflowBinding.GoalDAGClaim.NativeParent.PreparedAt)
		if e != nil {
			return e
		}
		expected.Revision++
		if !reflect.DeepEqual(expected, c.prepared) {
			return ErrTaskConflict
		}
		fp, cap, e := goalDAGNativeChildWorkerFactsV1(ctx, c.child, c.node, c.original)
		regFP, manifest, me := goalDAGParentScopedWorkerCoordinatesV1(ctx, c.child, c.node)
		var observed error
		if dual != nil {
			observed = dual.journalCurrent(ctx, p, c, st, j)
		} else {
			observed = goalDAGScopedInitialAskJournalCurrentV1(ctx, p, c, st, j, active)
		}
		if e != nil || me != nil || fp != c.member.Subject.ConfigFingerprint || regFP != fp || cap != c.member.MaxModelRequests || manifest != c.member.Subject.ToolManifestDigest || c.leafExact(ctx, p.scopedOwner.intent) != nil || observed != nil {
			return ErrTaskConflict
		}
		current, assign, e := tasksqlite.ReadColdTask(ctx, c.child.scope.databasePath(c.child.hash), c.original.ID)
		if e != nil || len(assign) != 0 {
			return ErrTaskConflict
		}
		if st.created.Seq == 0 {
			prefix = false
			if st.attached.ID != "" || !reflect.DeepEqual(current, c.prepared) || goalDAGAttachmentChildHistoryClearV1(ctx, c.child) != nil {
				return ErrTaskConflict
			}
			continue
		}
		if !prefix {
			return ErrTaskConflict
		}
		if e = goalDAGNativeScopedCreatedExactV1(ctx, c, st); e != nil {
			return e
		}
		if st.birth != nil && st.birth.confirmed {
			original := st.birth.fact
			again, e := goalDAGScopedBirthDraftsV1(p, c, st, parent, original.Events[0].OccurredAt, original.Events[1].OccurredAt, original.Events[1].EventID)
			if e != nil || !reflect.DeepEqual(again, original) {
				return errors.Join(ErrTaskConflict, e)
			}
		}

		raw, e := goalDAGAttachmentDefinitionBytesV1(c.child, c.prepared)
		if e != nil || !bytes.Equal(raw, st.definitionJSON) {
			return ErrTaskConflict
		}
		if st.attached.ID == "" {
			prefix = false
			if !reflect.DeepEqual(current, c.prepared) {
				return ErrTaskConflict
			}
			a, e := s.goalDAGNativeSelectedAttachmentCandidateV1(ctx, p.scopedOwner, parent, c.prepared, st.created, raw)
			if e != nil || !reflect.DeepEqual(a, st.receipt) {
				return ErrTaskConflict
			}
		} else {
			next := c.prepared
			if e = next.AttachGoalDAGNativeSelectedClaimV1(st.receipt); e != nil {
				return e
			}
			next.Revision++
			digest, e := task.GoalDAGNativeSelectedAttachedTaskDigestV1(current)
			if e != nil || digest != st.attachedDigest || !reflect.DeepEqual(next, st.attached) || !reflect.DeepEqual(current, st.attached) {
				return ErrTaskConflict
			}
			snapshot, e := workflow.Project([]workflow.Event{st.created})
			if e != nil || snapshot.GoalDAGClaimIntent == nil || !snapshot.GoalDAGClaimIntent.HasNativeSelectedClaimV1() {
				return ErrTaskConflict
			}
			marker, e := canonicaljson.Fingerprint("yifold.goal-dag.workflow-created-marker.v1", *snapshot.GoalDAGClaimIntent)
			if e != nil || marker != st.receipt.CreatedMarkerDigest || st.receipt.CreatedEventHash != st.created.EventHash {
				return ErrTaskConflict
			}
		}
		if c.child.recheck() != nil {
			return ErrTaskConflict
		}
	}
	return nil
}

// This helper is called only by the closed inline scope owner continuation.
// No public/saved receipt can become the original B250 proof.
func (s Service) attachNativeScopedSelectedChildrenV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, request *goalDAGScopedNativeAttachRequestV1) error {
	if request == nil || request.out == nil || request.out.AllAttached || len(request.out.Children) != 0 {
		return ErrTaskConflict
	}
	parent, _, _, n, e := goalDAGScopedNativeAttachParentV1(ctx, p)
	if e != nil || len(request.states) != n {
		return ErrTaskConflict
	}
	states := request.states
	checkAll := func() error { return s.recheckNativeScopedAttachmentChildrenV1(ctx, p, states) }
	if e = checkAll(); e != nil {
		return e
	}
	for j := 0; j < n; j++ {
		c, st := p.child(j), &states[j]
		e = func() (err error) {
			id := workflow.ID(c.prepared.WorkflowBinding.WorkflowID)
			wfLease, e := acquireGoalDAGNativeSelectedWorkflowLockV1(ctx, c.child, id, st.dirs)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, wfLease.Release()) }()
			childLease, e := lock.AcquireExistingPinned(c.lockPath(), c.locker)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, childLease.Release()) }()
			require := func() error {
				return errors.Join(wfLease.Require(ctx), childLease.RequireExistingPinned(c.lockPath(), c.locker))
			}
			if e = require(); e != nil {
				return e
			}
			st.workflowLockDir, st.workflowLockFile = wfLease.dirInfo, wfLease.fileInfo
			if e = checkAll(); e != nil {
				return e
			}
			raw, e := goalDAGAttachmentDefinitionBytesV1(c.child, c.prepared)
			if e != nil {
				return e
			}
			payload, e := s.goalDAGNativeSelectedPreparedWorkflowPayloadV1(ctx, p.scopedOwner, parent, c.prepared, raw)
			if e != nil {
				return e
			}
			body, e := canonicaljson.Marshal(payload)
			if e != nil {
				return e
			}
			if e = checkAll(); e != nil {
				return e
			}
			if e = require(); e != nil {
				return e
			}
			st.definitionJSON = append([]byte(nil), raw...)
			request.out.Children = append(request.out.Children, goalDAGScopedNativeAttachmentChildReceiptV1{TaskID: c.original.ID, WorkflowID: id})
			out := &request.out.Children[len(request.out.Children)-1]
			created, e := workflowsqlite.AppendGoalDAGNativeSelectedClaimCreatedV1(ctx, workflowDBPath(c.child.scope.StateDir, c.child.hash), c.child.databaseFiles[1], workflow.EventDraft{WorkflowID: id, WorkspaceHash: c.child.hash, Type: workflow.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: body}, raw)
			out.AttemptedCreatedEventID, out.AttemptedCreatedEventHash = created.EventID, created.EventHash
			if e != nil {
				return e
			}
			actual, e := goalDAGAttachmentReadCreatedV1(ctx, c.child, created)
			if e != nil {
				return e
			}
			st.created = actual
			if e = goalDAGNativeScopedCreatedExactV1(ctx, c, st); e != nil {
				return e
			}
			a, e := s.goalDAGNativeSelectedAttachmentCandidateV1(ctx, p.scopedOwner, parent, c.prepared, actual, raw)
			if e != nil {
				return e
			}
			st.receipt = a
			out.WorkflowCreated = true
			if request.afterCreated != nil {
				if e = request.afterCreated(c.original.ID, j+1); e != nil {
					return e
				}
			}
			if e = checkAll(); e != nil {
				return e
			}
			if e = require(); e != nil {
				return e
			}
			draft := c.prepared
			if e = draft.AttachGoalDAGNativeSelectedClaimV1(a); e != nil {
				return e
			}
			res, e := tasksqlite.CommitGoalDAGNativeSelectedClaimAttachmentV1(ctx, c.child.scope.databasePath(c.child.hash), c.child.databaseFiles[0], c.prepared, draft)
			out.AttemptedAttachedRevision, out.AttemptedAttachedTaskDigest, out.AttemptedMarkerDigest = res.AttemptedRevision, res.AttemptedTaskDigest, res.AttemptedMarkerDigest
			if e != nil || !res.Confirmed {
				return errors.Join(ErrTaskConflict, e)
			}
			expected := draft
			expected.Revision++
			digest, de := task.GoalDAGNativeSelectedAttachedTaskDigestV1(res.Current)
			if de != nil || digest != res.AttemptedTaskDigest || !reflect.DeepEqual(expected, res.Current) || res.AttemptedMarkerDigest != a.CreatedMarkerDigest || res.AttemptedCreatedEventHash != a.CreatedEventHash {
				return ErrTaskConflict
			}
			st.attached, st.attachedDigest = res.Current, digest
			out.AttachmentConfirmed = true
			if request.afterAttached != nil {
				if e = request.afterAttached(c.original.ID, j+1); e != nil {
					return e
				}
			}
			if e = checkAll(); e != nil {
				return e
			}
			return require()
		}()
		if e != nil {
			return e
		}
	}
	if e = checkAll(); e != nil {
		return e
	}
	for _, st := range states {
		if st.attached.ID == "" {
			return ErrTaskConflict
		}
	}
	request.out.AllAttached = true
	return nil
}
