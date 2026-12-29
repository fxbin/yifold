package task

import (
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const GoalDAGNativeWindowClaimCASAttachV2 GoalParallelBatchCASActionV1 = "attach_goal_dag_native_window_claim_v2"

// GoalDAGNativeWindowAttachmentV2 is a factual, prepared-to-attached
// commitment to one original Window bound6 member. It is not a Workflow
// event, current owner, Reviewer Run, or execution/approval authority.
type GoalDAGNativeWindowAttachmentV2 struct {
	Version                  int                         `json:"version"`
	WindowOrdinal            uint64                      `json:"window_ordinal"`
	ParentRevision           uint64                      `json:"parent_revision"`
	ParentSequence           uint64                      `json:"parent_sequence"`
	ParentHead               string                      `json:"parent_head"`
	PolicyDigest             string                      `json:"policy_digest"`
	WindowSelectionDigest    string                      `json:"window_selection_digest"`
	WindowSelectionEventHash string                      `json:"window_selection_event_hash"`
	ScopeBindDigest          string                      `json:"scope_bind_digest"`
	ScopeBindEventHash       string                      `json:"scope_bind_event_hash"`
	GrantDigest              string                      `json:"grant_digest"`
	ScopePinDigest           string                      `json:"scope_pin_digest"`
	ReviewerMember           GoalDAGParentNativeMemberV1 `json:"reviewer_member"`
}

// A future owner must independently prove these exact original Created
// coordinates and marker. This pure contract does not create or verify storage.
type GoalDAGNativeWindowCreatedFactsV2 struct {
	EventID      string
	At           time.Time
	EventHash    string
	MarkerDigest string
}

func goalDAGNativeWindowTaskV2(t Task) bool {
	b := t.WorkflowBinding
	return b != nil && b.PlanMode == GoalDAGNativeWindowClaimBindingModeV2 && b.GoalDAGClaim != nil && b.GoalDAGClaim.NativeParent != nil && b.GoalDAGClaim.NativeParent.WindowV2 != nil && b.GoalDAGClaim.NativeParent.SelectedMode == GoalDAGNativeWindowScopedV2
}

func (a GoalDAGClaimAttachmentV1) validWindowV2(d *GoalDAGClaimBindingV1) bool {
	if d == nil || d.NativeParent == nil || d.NativeParent.WindowV2 == nil || a.WindowV2 == nil {
		return false
	}
	n, w, x := d.NativeParent, d.NativeParent.WindowV2, a.WindowV2
	if n.SelectedMode != GoalDAGNativeWindowScopedV2 || !n.valid(d) || x.Version != 2 ||
		x.WindowOrdinal != w.Claim.WindowOrdinal || x.WindowOrdinal != w.Bind.WindowOrdinal ||
		x.ParentRevision != n.ObservedParentRevision || x.ParentSequence != 6 || x.ParentSequence != n.ObservedParentSequence || x.ParentHead != n.ObservedParentHead ||
		x.PolicyDigest != w.Claim.PolicyDigest || x.WindowSelectionDigest != w.Claim.SelectionDigest || x.WindowSelectionEventHash != w.Claim.SelectionEventHash ||
		x.ScopeBindDigest != w.Bind.Digest || x.ScopeBindEventHash != n.ObservedParentHead || x.GrantDigest != n.ScopedGrantDigest || x.GrantDigest != w.Bind.GrantDigest ||
		a.NativeSelectedMode != GoalDAGNativeWindowScopedV2 || a.NativeSelectionDigest != n.SelectionDigest || a.NativeWorkerCoordinateDigest != n.NativeCoordinateDigest ||
		a.NativeWorkerRole != contract.SharedModelOutputWorkerV1 || !a.PreparedUpdatedAt.Equal(n.PreparedAt) || !a.CreatedAt.Before(n.ExpiresAt) ||
		a.CreatedAt.Sub(n.ObservedParentUpdatedAt) > GoalDAGParentCapacityMaxActivationDelayV1 ||
		a.SessionID != n.Worker.SessionID || a.WorkerRunID != n.Worker.RunID || a.WorkerCreationEventID != n.Worker.CreationEventID || a.WorkerConfigFingerprint != n.Worker.ConfigFingerprint {
		return false
	}
	// The validated B390 anchor already commits to the exact typed bind pin.
	// Full grant/pin validation is repeated whenever the original parent is supplied.
	pin, e := canonicaljson.Fingerprint("yifold.goal-dag.native-scoped-permission-pin.v1", w.Bind.Pin)
	if e != nil || !contract.ValidEvidenceDigest(pin) || x.ScopePinDigest != pin || a.NativeScopedPermissionPinDigest != pin {
		return false
	}
	reviewer := x.ReviewerMember
	rs := reviewer.Subject
	rd, re := reviewer.NativeCoordinateDigest()
	return re == nil && rd == w.Claim.ReviewerCoordinateDigest && rd != n.NativeCoordinateDigest &&
		rs.Role == contract.SharedModelOutputReviewerV1 && reviewer.PatchLeaf == nil &&
		rs.TaskID == string(d.ChildTaskID) && rs.TaskRevision == d.ChildTaskRevision+2 && rs.WorkspaceHash == d.ChildWorkspaceHash &&
		reviewer.NodeDigest == d.NodeDigest && reviewer.PhysicalScopeDigest == d.ChildPhysicalScopeDigest && reviewer.ReviewedPlanDigest == d.PlanDigest &&
		reviewer.MaxModelRequests <= d.MaxModelRequests && rs.RunID != n.Worker.RunID && rs.SessionID != n.Worker.SessionID && reviewer.CreationEventID != n.Worker.CreationEventID
}

// NewGoalDAGNativeWindowAttachmentV2 rederives the exact original bound6
// member, grant and prepared binding from the supplied parent. The caller's
// Created coordinates are facts only, not independent source authentication.
func NewGoalDAGNativeWindowAttachmentV2(parent Task, head string, original, prepared Task, created GoalDAGNativeWindowCreatedFactsV2) (GoalDAGClaimAttachmentV1, error) {
	var zero GoalDAGClaimAttachmentV1
	if !goalDAGNativeWindowTaskV2(prepared) || prepared.WorkflowBinding.Attached ||
		ValidateGoalDAGNativeWindowPreparedFromParentV2(parent, head, original, prepared, created.At) != nil {
		return zero, ErrConflict
	}
	v, e := ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.WindowV2 == nil || v.WindowScopeIssueV2 == nil || v.WindowScopeBindV2 == nil || v.Sequence != 6 || parent.GoalDAGParentAuthority == nil {
		return zero, ErrConflict
	}
	d := prepared.WorkflowBinding.GoalDAGClaim
	n := d.NativeParent
	var reviewer GoalDAGParentNativeMemberV1
	count := 0
	for _, m := range v.WindowV2.Members {
		if m.Subject.TaskID == string(original.ID) && m.Subject.Role == contract.SharedModelOutputReviewerV1 {
			reviewer = m
			count++
		}
	}
	grant := v.WindowScopeIssueV2.Issue.Grant
	pin, pe := GoalDAGNativeScopedPermissionPinDigestV1(n.WindowV2.Bind.Pin, grant)
	td, te := GoalDAGPreparedTaskDigestV1(prepared)
	bd, be := GoalDAGPreparedBindingDigestV1(*prepared.WorkflowBinding)
	if count != 1 || pe != nil || te != nil || be != nil || !grant.Review.ActiveAt(created.At) {
		return zero, ErrConflict
	}
	x := GoalDAGNativeWindowAttachmentV2{Version: 2, WindowOrdinal: n.WindowV2.Claim.WindowOrdinal, ParentRevision: parent.Revision, ParentSequence: v.Sequence, ParentHead: head,
		PolicyDigest: n.WindowV2.Claim.PolicyDigest, WindowSelectionDigest: n.WindowV2.Claim.SelectionDigest, WindowSelectionEventHash: n.WindowV2.Claim.SelectionEventHash,
		ScopeBindDigest: n.WindowV2.Bind.Digest, ScopeBindEventHash: n.ObservedParentHead, GrantDigest: n.ScopedGrantDigest, ScopePinDigest: pin, ReviewerMember: reviewer.clone()}
	a := GoalDAGClaimAttachmentV1{Version: 1, PreparedRevision: prepared.Revision, PreparedUpdatedAt: prepared.UpdatedAt, PreparedTaskDigest: td, BindingDigest: bd, CreatedSequence: 1,
		CreatedEventID: created.EventID, CreatedAt: created.At, CreatedEventHash: created.EventHash, CreatedMarkerDigest: created.MarkerDigest,
		SessionID: n.Worker.SessionID, WorkerRunID: n.Worker.RunID, WorkerCreationEventID: n.Worker.CreationEventID, WorkerConfigFingerprint: n.Worker.ConfigFingerprint,
		NativeSelectedMode: GoalDAGNativeWindowScopedV2, NativeSelectionDigest: n.SelectionDigest, NativeWorkerCoordinateDigest: n.NativeCoordinateDigest, NativeScopedPermissionPinDigest: pin, NativeWorkerRole: contract.SharedModelOutputWorkerV1, WindowV2: &x}
	if !a.valid(d) {
		return zero, ErrConflict
	}
	return a, nil
}

// AttachGoalDAGNativeWindowClaimV2 forms only the next local candidate.
// The caller must still independently prove actual WorkflowCreated and
// original parent/child ownership; no Workflow or Run is created by this API.
func (t *Task) AttachGoalDAGNativeWindowClaimV2(a GoalDAGClaimAttachmentV1) error {
	if t == nil || !goalDAGNativeWindowTaskV2(*t) || t.WorkflowBinding.Attached || a.WindowV2 == nil {
		return ErrConflict
	}
	td, e := GoalDAGPreparedTaskDigestV1(*t)
	b := t.WorkflowBinding
	bd, be := GoalDAGPreparedBindingDigestV1(*b)
	if e != nil || be != nil || !a.valid(b.GoalDAGClaim) || a.PreparedRevision != t.Revision || !a.PreparedUpdatedAt.Equal(t.UpdatedAt) || a.PreparedTaskDigest != td || a.BindingDigest != bd {
		return ErrConflict
	}
	next := *t
	binding := *b
	claim := *b.GoalDAGClaim
	pin := a
	window := *a.WindowV2
	window.ReviewerMember = window.ReviewerMember.clone()
	pin.WindowV2 = &window
	claim.Attachment = &pin
	binding.GoalDAGClaim = &claim
	binding.Attached = true
	next.WorkflowBinding = &binding
	next.UpdatedAt = a.CreatedAt
	validated := next
	validated.Revision++
	if validateGoalDAGClaimTaskV1(validated) != nil {
		return ErrConflict
	}
	*t = next
	return nil
}

func GoalDAGNativeWindowAttachedTaskDigestV2(t Task) (string, error) {
	if !goalDAGNativeWindowTaskV2(t) || !t.WorkflowBinding.Attached || validateGoalDAGClaimTaskV1(t) != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.window-attached-task.v2", t)
}
func GoalDAGNativeWindowAttachedBindingDigestV2(t Task) (string, error) {
	if !goalDAGNativeWindowTaskV2(t) || !t.WorkflowBinding.Attached || validateGoalDAGClaimTaskV1(t) != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.window-attached-binding.v2", *t.WorkflowBinding)
}

// ValidateGoalDAGNativeWindowAttachedFromParentV2 only reproduces the exact
// prepared/attached candidate against the current original parent bound6.
func ValidateGoalDAGNativeWindowAttachedFromParentV2(parent Task, head string, original, prepared, attached Task, now time.Time) error {
	if !goalDAGNativeWindowTaskV2(attached) || !attached.WorkflowBinding.Attached || attached.WorkflowBinding.GoalDAGClaim.Attachment == nil {
		return ErrConflict
	}
	d := attached.WorkflowBinding.GoalDAGClaim
	a := d.Attachment
	if now.Location() != time.UTC || now.Before(a.CreatedAt) || !now.Before(d.NativeParent.ExpiresAt) || now.Sub(parent.UpdatedAt) > GoalDAGParentCapacityMaxActivationDelayV1 {
		return ErrConflict
	}
	created := GoalDAGNativeWindowCreatedFactsV2{EventID: a.CreatedEventID, At: a.CreatedAt, EventHash: a.CreatedEventHash, MarkerDigest: a.CreatedMarkerDigest}
	want, e := NewGoalDAGNativeWindowAttachmentV2(parent, head, original, prepared, created)
	if e != nil || !reflect.DeepEqual(want, *a) {
		return ErrConflict
	}
	expected := prepared
	if e = expected.AttachGoalDAGNativeWindowClaimV2(want); e != nil {
		return ErrConflict
	}
	expected.Revision++
	if !reflect.DeepEqual(expected, attached) || validateGoalDAGClaimTransitionV1(prepared, attached, false, GoalDAGNativeWindowClaimCASAttachV2) != nil {
		return ErrConflict
	}
	return nil
}
