package task

import (
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	GoalDAGNativeWindowScopedV2           GoalDAGNativeSelectedModeV1  = "window_scoped_v2"
	GoalDAGNativeWindowClaimBindingModeV2                              = "goal-dag-native-window-claim-v2"
	GoalDAGNativeWindowClaimCASPrepareV2  GoalParallelBatchCASActionV1 = "prepare_goal_dag_native_window_claim_v2"
)

// Prepared-only factual commitment. This is not a live parent, physical
// ledger proof, authenticated grant or an execution permit.
type GoalDAGNativeWindowChildAnchorV2 struct {
	Version                                           int
	WorkerLeaf                                        GoalDAGReviewedPatchLeafV1
	Claim                                             GoalDAGNativeWindowMemberClaimV2
	Bind                                              GoalDAGNativeWindowScopeBindV2
	PolicyExpiresAt, MandateExpiresAt, GrantExpiresAt time.Time
}

func (a GoalDAGNativeParentClaimAnchorV1) windowSelectionDigestV2(d *GoalDAGClaimBindingV1) (string, error) {
	a.SelectionDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-child-selection.v2", struct {
		Anchor                                    GoalDAGNativeParentClaimAnchorV1
		Claim, Graph, Node, Child, Plan, Physical string
	}{a, d.ClaimDigest, d.GraphDigest, d.NodeDigest, d.ChildTaskDigest, d.PlanDigest, d.ChildPhysicalScopeDigest})
}

// Self-contained history validation of the exact recorded event preimages.
// Rehashed foreign parent-shaped facts are NOT source authentication: App
// must independently observe the original exact parent, ledger and owner.
func (a GoalDAGNativeParentClaimAnchorV1) validWindowV2(d *GoalDAGClaimBindingV1) bool {
	w := a.WindowV2
	if d == nil || w == nil || w.Version != 2 || !w.WorkerLeaf.Valid() || a.SelectedMode != GoalDAGNativeWindowScopedV2 || a.RosterDigest == "" || a.SharedOutputMandateDigest != "" || a.ScopedGrantDigest == "" || a.SelectionDigest == "" || !contract.ValidEvidenceDigest(a.Worker.ToolManifestDigest) {
		return false
	}
	c, b := w.Claim, w.Bind
	if c.Version != 2 || b.Version != 2 || c.ParentID != d.GoalID || b.ParentID != d.GoalID || c.TaskID != d.ChildTaskID ||
		c.GraphDigest != d.GraphDigest || b.GraphDigest != d.GraphDigest || c.MandateDigest != d.GrantDigest || b.MandateDigest != d.GrantDigest ||
		c.PolicyDigest != b.PolicyDigest || c.SelectionDigest != b.SelectionDigest || c.SelectionEventHash != b.SelectionEventHash ||
		c.WindowOrdinal != 1 || b.WindowOrdinal != 1 || c.MemberOrdinal == 0 || c.PriorParentSequence != 1+c.MemberOrdinal ||
		c.PriorParentRevision != d.GoalRevision+1+c.PriorParentSequence || c.PriorParentSequence+1 != a.ClaimSequence || c.PriorParentHead != a.ClaimPreviousHash ||
		c.ClaimedAt != a.ClaimedAt || c.Digest != d.ClaimDigest || c.NodeDigest != d.NodeDigest || c.GoalCriterionID != d.GoalCriterionID || c.ChildCriterionID != d.ChildCriterionID ||
		c.PhysicalScopeDigest != d.ChildPhysicalScopeDigest || c.MaxModelRequests != d.MaxModelRequests || c.WorkerCoordinateDigest != a.NativeCoordinateDigest ||
		c.PriorParentSequence+2 > b.PriorParentSequence || b.PriorParentSequence+1 != a.ObservedParentSequence || b.PriorParentRevision+1 != a.ObservedParentRevision ||
		b.RosterDigest != a.RosterDigest || b.GrantDigest != a.ScopedGrantDigest || b.BoundAt != a.ObservedParentUpdatedAt || b.BoundAt.Before(c.ClaimedAt) ||
		b.GenesisHead.Sequence != 0 || b.GenesisHead.Hash != b.GrantDigest || b.Pin.ScopeKey != b.ScopeKey || b.Pin.GrantDigest != b.GrantDigest ||
		b.Pin.Device == 0 || b.Pin.Device != b.Pin.DirectoryDevice || b.Pin.Inode == 0 || b.Pin.DirectoryInode == 0 || b.Pin.Inode == b.Pin.DirectoryInode {
		return false
	}
	for _, h := range []string{c.PolicyDigest, c.SelectionDigest, c.SelectionEventHash, c.ReviewerCoordinateDigest, b.ScopeAnchorDigest, b.ScopeKey, b.IssueDigest, b.IssueEventHash, b.PriorParentHead, b.RosterDigest, b.GrantDigest} {
		if !contract.ValidEvidenceDigest(h) {
			return false
		}
	}
	if b.PriorParentSequence < 4 || c.MemberOrdinal > b.PriorParentSequence-3 || b.ExistingOwedEvents != b.PriorParentSequence-2 || c.RemainingOwedEvents != 2*(b.PriorParentSequence-3)+1-c.MemberOrdinal {
		return false
	}
	if b.PriorParentHead != b.IssueEventHash || c.ReviewerCoordinateDigest == c.WorkerCoordinateDigest {
		return false
	}
	ch, e := c.ExpectedDigest()
	bh, be := b.ExpectedDigest()
	ce := GoalDAGParentCapacityEventV1{Sequence: c.PriorParentSequence + 1, PreviousHash: c.PriorParentHead, Kind: GoalDAGParentNativeWindowClaimedV2, At: c.ClaimedAt, WindowClaimV2: &c}
	br := GoalDAGParentCapacityEventV1{Sequence: b.PriorParentSequence + 1, PreviousHash: b.PriorParentHead, Kind: GoalDAGParentNativeWindowScopeBoundV2, At: b.BoundAt, WindowScopeBindV2: &b}
	eh, ee := ce.expectedHash()
	ph, pe := br.expectedHash()
	if e != nil || be != nil || ee != nil || pe != nil || ch != c.Digest || bh != b.Digest || eh != a.ClaimEventHash || ph != a.ObservedParentHead {
		return false
	}
	for _, at := range []time.Time{w.PolicyExpiresAt, w.MandateExpiresAt, w.GrantExpiresAt} {
		if at.Location() != time.UTC || !at.After(a.PreparedAt) {
			return false
		}
	}
	expiry := w.MandateExpiresAt
	if w.PolicyExpiresAt.Before(expiry) {
		expiry = w.PolicyExpiresAt
	}
	if w.GrantExpiresAt.Before(expiry) {
		expiry = w.GrantExpiresAt
	}
	if !expiry.Equal(a.ExpiresAt) || a.PreparedAt.Sub(b.BoundAt) > GoalDAGParentCapacityMaxActivationDelayV1 {
		return false
	}
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: d.ChildWorkspaceHash, TaskID: string(d.ChildTaskID), TaskRevision: d.ChildTaskRevision + 2, SessionID: a.Worker.SessionID, RunID: a.Worker.RunID, Role: contract.SharedModelOutputWorkerV1, ConfigFingerprint: a.Worker.ConfigFingerprint, ToolManifestDigest: a.Worker.ToolManifestDigest}
	member := GoalDAGParentNativeMemberV1{Subject: subject, PatchLeaf: &w.WorkerLeaf, CreationEventID: a.Worker.CreationEventID, NodeDigest: d.NodeDigest, PhysicalScopeDigest: d.ChildPhysicalScopeDigest, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: a.Worker.MaxModelRequests}
	cd, err := member.NativeCoordinateDigest()
	digest, de := a.windowSelectionDigestV2(d)
	return err == nil && de == nil && cd == a.NativeCoordinateDigest && digest == a.SelectionDigest
}

// Shared pure original bound-parent facts, never an attachment or live
// authority. The B390 child constructor still verifies the actual original
// Task against the parent graph before forming the complete binding.
type goalDAGNativeWindowPreparedFactsV2 struct {
	Node     GoalDAGNodeV1
	Claim    GoalDAGNativeWindowClaimObservationV2
	Anchor   GoalDAGNativeParentClaimAnchorV1
	Reviewer GoalDAGParentNativeMemberV1
}

func deriveGoalDAGNativeWindowPreparedFactsV2(parent Task, head string, childID ID, at time.Time) (goalDAGNativeWindowPreparedFactsV2, error) {
	var zero goalDAGNativeWindowPreparedFactsV2
	v, e := ReadGoalDAGParentCapacityV1(parent)
	a := parent.GoalDAGParentAuthority
	if e != nil || a == nil || v.WindowV2 == nil || v.WindowSelectionV2 == nil || v.WindowScopeIssueV2 == nil || v.WindowScopeBindV2 == nil || v.HeadDigest != head || v.NativeScope != nil || v.SharedOutput != nil || len(v.Claims) != 0 || !v.ReviewOnly || at.Location() != time.UTC || at.Before(parent.UpdatedAt) || at.Sub(parent.UpdatedAt) > GoalDAGParentCapacityMaxActivationDelayV1 || !a.Mandate.active(at) || !v.WindowV2.active(at) || !v.WindowScopeIssueV2.Issue.Grant.Review.ActiveAt(at) {
		return zero, ErrConflict
	}
	m := a.Mandate
	bind := v.WindowScopeBindV2.Bind
	if v.Sequence != bind.PriorParentSequence+1 || len(v.WindowClaimsV2) != len(v.WindowSelectionV2.Nodes) || v.ActiveSlots != len(v.WindowClaimsV2) {
		return zero, ErrConflict
	}
	// Reconstruct only the original native selected prefix, not a reduced static graph.
	prior := cloneGoalDAGParentTaskV1(parent)
	prior.Revision = bind.PriorParentRevision - 1
	prior.GoalDAGParentAuthority.Events = prior.GoalDAGParentAuthority.Events[:bind.PriorParentSequence-1]
	prior.UpdatedAt = prior.GoalDAGParentAuthority.Events[len(prior.GoalDAGParentAuthority.Events)-1].At
	r, re := PreviewGoalDAGNativeWindowSelectedRosterV2(prior, prior.GoalDAGParentAuthority.Events[len(prior.GoalDAGParentAuthority.Events)-1].EventHash, v.WindowScopeIssueV2.Issue.IntentAt)
	if re != nil || r.Digest != bind.RosterDigest {
		return zero, ErrConflict
	}
	var node GoalDAGNodeV1
	for _, n := range m.Graph.Nodes {
		if n.TaskID == childID {
			node = n
			break
		}
	}
	if node.TaskID == "" || len(node.DependsOn) != 0 {
		return zero, ErrConflict
	}
	nd, ne := node.Digest()
	if ne != nil {
		return zero, ErrConflict
	}
	var claim GoalDAGNativeWindowClaimObservationV2
	for _, x := range v.WindowClaimsV2 {
		if x.Claim.TaskID == childID {
			claim = x
			break
		}
	}
	var worker, reviewer GoalDAGNativeWindowSelectedMemberV2
	for _, x := range r.Members {
		if x.Member.Subject.TaskID == string(childID) {
			switch x.Member.Subject.Role {
			case contract.SharedModelOutputWorkerV1:
				worker = x
			case contract.SharedModelOutputReviewerV1:
				reviewer = x
			}
		}
	}
	if claim.Claim.TaskID == "" || worker.ClaimDigest != claim.Claim.Digest || reviewer.ClaimDigest != claim.Claim.Digest || worker.ClaimEventHash != claim.EventHash || reviewer.ClaimEventHash != claim.EventHash || worker.CoordinateDigest != claim.Claim.WorkerCoordinateDigest || reviewer.CoordinateDigest != claim.Claim.ReviewerCoordinateDigest {
		return zero, ErrConflict
	}
	ws := worker.Member.Subject
	coords := GoalDAGNativeWorkerCoordinatesV1{RunID: ws.RunID, CreationEventID: worker.Member.CreationEventID, SessionID: ws.SessionID, ConfigFingerprint: ws.ConfigFingerprint, ToolManifestDigest: ws.ToolManifestDigest, MaxModelRequests: worker.Member.MaxModelRequests}
	if !coords.valid() {
		return zero, ErrConflict
	}
	expiry := m.ExpiresAt
	if v.WindowV2.ExpiresAt.Before(expiry) {
		expiry = v.WindowV2.ExpiresAt
	}
	ge := v.WindowScopeIssueV2.Issue.Grant.Review.ExpiresAt
	if ge.Before(expiry) {
		expiry = ge
	}
	if worker.Member.PatchLeaf == nil {
		return zero, ErrConflict
	}
	w := GoalDAGNativeWindowChildAnchorV2{Version: 2, WorkerLeaf: *worker.Member.PatchLeaf, Claim: claim.Claim, Bind: bind, PolicyExpiresAt: v.WindowV2.ExpiresAt, MandateExpiresAt: m.ExpiresAt, GrantExpiresAt: ge}
	anchor := GoalDAGNativeParentClaimAnchorV1{Version: 1, MandateDigest: m.MandateDigest, ClaimSequence: claim.Claim.PriorParentSequence + 1, ClaimPreviousHash: claim.Claim.PriorParentHead, ClaimEventHash: claim.EventHash, ClaimedAt: claim.Claim.ClaimedAt, ObservedParentSequence: v.Sequence, ObservedParentRevision: parent.Revision, ObservedParentHead: head, ObservedParentUpdatedAt: parent.UpdatedAt, PreparedAt: at, ExpiresAt: expiry, Worker: coords, RosterDigest: bind.RosterDigest, NativeCoordinateDigest: worker.CoordinateDigest, SelectedMode: GoalDAGNativeWindowScopedV2, ScopedGrantDigest: bind.GrantDigest, WindowV2: &w}
	// The exact B390 digest frames only these six immutable commitment
	// fields and the complete original anchor. Do not substitute a shadow.
	d := &GoalDAGClaimBindingV1{ClaimDigest: claim.Claim.Digest, GraphDigest: m.GraphDigest, NodeDigest: nd, ChildTaskDigest: node.TaskDigest, PlanDigest: node.Plan.Digest, ChildPhysicalScopeDigest: node.PhysicalScopeDigest}
	anchor.SelectionDigest, e = anchor.windowSelectionDigestV2(d)
	if e != nil {
		return zero, e
	}
	return goalDAGNativeWindowPreparedFactsV2{Node: node, Claim: claim, Anchor: anchor, Reviewer: reviewer.Member.clone()}, nil
}

// Derive only from the complete original first native Window bind. No caller
// supplied roster, coordinate or claim can replace the selected parent facts.
func NewGoalDAGNativeWindowClaimBindingV2(parent Task, head string, original Task, at time.Time) (WorkflowBinding, error) {
	var zero WorkflowBinding
	facts, e := deriveGoalDAGNativeWindowPreparedFactsV2(parent, head, original.ID, at)
	if e != nil {
		return zero, e
	}
	node, claim, anchor := facts.Node, facts.Claim, facts.Anchor
	m := parent.GoalDAGParentAuthority.Mandate
	if !goalDAGNativeClaimCriteriaV1(parent, original, node) {
		return zero, ErrConflict
	}
	cd, ce := GoalDAGChildTaskDigestV1(original)
	nd, ne := node.Digest()
	if ce != nil || ne != nil || cd != node.TaskDigest || original.Revision != node.Plan.TaskRevision || original.WorkspaceHash != node.WorkspaceHash {
		return zero, ErrConflict
	}

	d := &GoalDAGClaimBindingV1{Version: 1, GoalID: m.Graph.GoalID, GoalRevision: m.Graph.GoalRevision, ParentScopeDigest: m.Graph.ParentScopeDigest, ParentTaskDigest: m.Graph.ParentTaskDigest, ParentAcceptanceDigest: m.Graph.AcceptanceDigest, GraphDigest: m.GraphDigest, GrantDigest: m.MandateDigest, NodeDigest: nd, ClaimDigest: claim.Claim.Digest, GoalCriterionID: node.GoalCriterionID, ChildCriterionID: node.ChildCriterionID, ChildTaskID: original.ID, ChildTaskRevision: original.Revision, ChildTaskDigest: cd, ChildUpdatedAt: original.UpdatedAt, ChildWorkspaceHash: node.WorkspaceHash, ChildStateScopeHash: node.StateScopeHash, ChildPhysicalScopeDigest: node.PhysicalScopeDigest, ChildAcceptanceDigest: original.Definition.AcceptanceDigest, DefinitionID: node.Definition.ID, DefinitionRevision: node.Definition.Revision, DefinitionArtifact: node.Definition.Artifact, PlanDigest: node.Plan.Digest, ConfigFingerprint: node.ConfigFingerprint, MaxModelRequests: node.MaxModelRequests, NativeParent: &anchor}
	b := WorkflowBinding{WorkflowID: GoalDAGClaimWorkflowIDV1(d.ClaimDigest), PlanMode: GoalDAGNativeWindowClaimBindingModeV2, GoalDAGClaim: d, DefinitionID: d.DefinitionID, DefinitionRevision: d.DefinitionRevision, DefinitionArtifact: d.DefinitionArtifact, ConfigFingerprint: d.ConfigFingerprint, AuthorizedRevision: d.ChildTaskRevision, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: d.MaxModelRequests}
	if b.ValidateGoalDAGClaimV1() != nil {
		return zero, ErrConflict
	}
	return b, nil
}

func (t *Task) PrepareGoalDAGNativeWindowClaimV2(b WorkflowBinding) error {
	if b.GoalDAGClaim == nil || b.GoalDAGClaim.NativeParent == nil || b.GoalDAGClaim.NativeParent.WindowV2 == nil || b.PlanMode != GoalDAGNativeWindowClaimBindingModeV2 {
		return ErrConflict
	}
	return t.prepareGoalDAGClaimCandidateV1(b)
}

// Explicit current-source gate available to future physical owner. Never
// accepts a caller-authenticated digest or a later parent head.
func ValidateGoalDAGNativeWindowPreparedFromParentV2(parent Task, head string, original, prepared Task, now time.Time) error {
	if prepared.WorkflowBinding == nil || prepared.WorkflowBinding.GoalDAGClaim == nil || prepared.WorkflowBinding.GoalDAGClaim.NativeParent == nil {
		return ErrConflict
	}
	anchor := prepared.WorkflowBinding.GoalDAGClaim.NativeParent
	at := anchor.PreparedAt
	if now.Location() != time.UTC || now.Before(at) || !now.Before(anchor.ExpiresAt) || now.Sub(parent.UpdatedAt) > GoalDAGParentCapacityMaxActivationDelayV1 {
		return ErrConflict
	}
	b, e := NewGoalDAGNativeWindowClaimBindingV2(parent, head, original, at)
	if e != nil {
		return e
	}
	expected := original
	if e = expected.PrepareGoalDAGNativeWindowClaimV2(b); e != nil {
		return e
	}
	expected.Revision++
	if !reflect.DeepEqual(expected, prepared) || validateGoalDAGClaimTransitionV1(original, prepared, false, GoalDAGNativeWindowClaimCASPrepareV2) != nil {
		return ErrConflict
	}
	return nil
}
