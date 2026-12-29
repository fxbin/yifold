// Native parent anchor for the already reserved schema9 child. This is pure
// reviewed coordinate evidence, never a live owner, physical proof or grant.
package task

import (
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

type GoalDAGNativeWorkerCoordinatesV1 struct {
	RunID              string `json:"run_id"`
	CreationEventID    string `json:"creation_event_id"`
	SessionID          string `json:"session_id"`
	ConfigFingerprint  string `json:"config_fingerprint"`
	ToolManifestDigest string `json:"tool_manifest_digest,omitempty"`
	MaxModelRequests   uint64 `json:"max_model_requests"`
}

func (c GoalDAGNativeWorkerCoordinatesV1) valid() bool {
	return goalDAGAttachRunIDV1.MatchString(c.RunID) && goalDAGAttachCreationIDV1.MatchString(c.CreationEventID) && goalDAGAttachSessionIDV1.MatchString(c.SessionID) && contract.ValidEvidenceDigest(c.ConfigFingerprint) && (c.ToolManifestDigest == "" || contract.ValidEvidenceDigest(c.ToolManifestDigest)) && c.MaxModelRequests > 0 && c.MaxModelRequests <= GoalDAGMaxRequestsV1
}

// Explicit selected mode is separate from legacy and static native claims.
// It is a factual anchor, not an owner or a permission.
type GoalDAGNativeSelectedModeV1 string

const (
	GoalDAGNativeScopedOnlyV1       GoalDAGNativeSelectedModeV1 = "scoped_only"
	GoalDAGNativeSharedOutputOnlyV1 GoalDAGNativeSelectedModeV1 = "shared_output_only"
	GoalDAGNativeCombinedV1         GoalDAGNativeSelectedModeV1 = "combined"
)

func goalDAGClaimBindingModeV1(a *GoalDAGNativeParentClaimAnchorV1) string {
	if a == nil {
		return GoalDAGClaimBindingModeV1
	}
	if a.SelectedMode == GoalDAGNativeWindowScopedV2 || a.WindowV2 != nil {
		return GoalDAGNativeWindowClaimBindingModeV2
	}
	if a.SelectedMode != "" {
		return GoalDAGNativeSelectedClaimBindingModeV1
	}
	return GoalDAGNativeClaimBindingModeV1
}

type GoalDAGNativeParentClaimAnchorV1 struct {
	Version                   int                               `json:"version"`
	MandateDigest             string                            `json:"mandate_digest"`
	ClaimSequence             uint64                            `json:"claim_sequence"`
	ClaimPreviousHash         string                            `json:"claim_previous_hash"`
	ClaimEventHash            string                            `json:"claim_event_hash"`
	ClaimedAt                 time.Time                         `json:"claimed_at"`
	ObservedParentSequence    uint64                            `json:"observed_parent_sequence"`
	ObservedParentRevision    uint64                            `json:"observed_parent_revision"`
	ObservedParentHead        string                            `json:"observed_parent_head"`
	ObservedParentUpdatedAt   time.Time                         `json:"observed_parent_updated_at"`
	PreparedAt                time.Time                         `json:"prepared_at"`
	ExpiresAt                 time.Time                         `json:"expires_at"`
	Worker                    GoalDAGNativeWorkerCoordinatesV1  `json:"worker"`
	RosterDigest              string                            `json:"roster_digest,omitempty"`
	NativeCoordinateDigest    string                            `json:"native_coordinate_digest,omitempty"`
	SelectedMode              GoalDAGNativeSelectedModeV1       `json:"selected_mode,omitempty"`
	ScopedGrantDigest         string                            `json:"scoped_grant_digest,omitempty"`
	SharedOutputMandateDigest string                            `json:"shared_output_mandate_digest,omitempty"`
	SelectionDigest           string                            `json:"selection_digest,omitempty"`
	WindowV2                  *GoalDAGNativeWindowChildAnchorV2 `json:"window_v2,omitempty"`
}

// Bind the explicit selection to the original current parent/claim and
// roster, so independent source comparisons cannot confuse selection modes.
// This checksum does not authenticate the original durable row or ledgers.
func (a GoalDAGNativeParentClaimAnchorV1) selectionDigest(d *GoalDAGClaimBindingV1) (string, error) {
	return canonicaljson.Fingerprint("yifold.goal-dag.native-selected-claim.v1", struct {
		Mode                                                                                                     GoalDAGNativeSelectedModeV1
		ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
	}{a.SelectedMode, a.MandateDigest, a.ObservedParentHead, d.ClaimDigest, a.ClaimEventHash, d.GraphDigest, d.NodeDigest, a.RosterDigest, a.NativeCoordinateDigest, a.ScopedGrantDigest, a.SharedOutputMandateDigest})
}

func (a GoalDAGNativeParentClaimAnchorV1) validSelection(d *GoalDAGClaimBindingV1) bool {
	if a.SelectedMode == "" {
		return a.RosterDigest == "" && a.NativeCoordinateDigest == "" && a.ScopedGrantDigest == "" && a.SharedOutputMandateDigest == "" && a.SelectionDigest == ""
	}
	scoped, shared := false, false
	switch a.SelectedMode {
	case GoalDAGNativeScopedOnlyV1:
		scoped = true
	case GoalDAGNativeSharedOutputOnlyV1:
		shared = true
	case GoalDAGNativeCombinedV1:
		scoped, shared = true, true
	default:
		return false
	}
	// The durable declaration + each selected issue/bind precedes every claim.
	minClaim := uint64(4)
	if scoped && shared {
		minClaim = 6
	}
	if a.ClaimSequence < minClaim || !contract.ValidEvidenceDigest(a.RosterDigest) || !contract.ValidEvidenceDigest(a.NativeCoordinateDigest) || !contract.ValidEvidenceDigest(a.Worker.ToolManifestDigest) ||
		scoped != (a.ScopedGrantDigest != "") || shared != (a.SharedOutputMandateDigest != "") ||
		scoped && !contract.ValidEvidenceDigest(a.ScopedGrantDigest) || shared && !contract.ValidEvidenceDigest(a.SharedOutputMandateDigest) ||
		scoped && shared && a.ScopedGrantDigest == a.SharedOutputMandateDigest {
		return false
	}
	digest, e := a.selectionDigest(d)
	return e == nil && contract.ValidEvidenceDigest(a.SelectionDigest) && digest == a.SelectionDigest
}

func (a GoalDAGNativeParentClaimAnchorV1) valid(d *GoalDAGClaimBindingV1) bool {
	if d == nil || a.Version != 1 || a.MandateDigest != d.GrantDigest || !contract.ValidEvidenceDigest(a.MandateDigest) || a.ClaimSequence == 0 || a.ClaimSequence > GoalDAGParentCapacityMaxEventsV1 || a.ObservedParentSequence < a.ClaimSequence || a.ObservedParentSequence > GoalDAGParentCapacityMaxEventsV1 || d.GoalRevision >= GoalDAGMaxRequestsV1-a.ObservedParentSequence || a.ObservedParentRevision != d.GoalRevision+1+a.ObservedParentSequence || !contract.ValidEvidenceDigest(a.ClaimPreviousHash) || !contract.ValidEvidenceDigest(a.ClaimEventHash) || !contract.ValidEvidenceDigest(a.ObservedParentHead) || a.ObservedParentSequence == a.ClaimSequence && a.ObservedParentHead != a.ClaimEventHash || a.ClaimedAt.IsZero() || a.ClaimedAt.Location() != time.UTC || a.ObservedParentUpdatedAt.Location() != time.UTC || a.ObservedParentUpdatedAt.Before(a.ClaimedAt) || a.PreparedAt.Location() != time.UTC || a.PreparedAt.Before(a.ObservedParentUpdatedAt) || a.ExpiresAt.Location() != time.UTC || !a.ExpiresAt.After(a.PreparedAt) || !a.Worker.valid() || a.Worker.MaxModelRequests > d.MaxModelRequests || d.ChildTaskRevision > GoalDAGMaxRequestsV1-2 {
		return false
	}
	if a.ClaimSequence == 1 && a.ClaimPreviousHash != a.MandateDigest {
		return false
	}
	if a.WindowV2 != nil || a.SelectedMode == GoalDAGNativeWindowScopedV2 {
		return a.validWindowV2(d)
	}
	if !a.validSelection(d) {
		return false
	}
	if a.RosterDigest != "" {
		// Reproduce B213's exact reviewed coordinate framing without inferring a
		// patch leaf or permission. The full original roster remains mandatory in
		// the constructor and the future authenticated App owner.
		subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: d.ChildWorkspaceHash, TaskID: string(d.ChildTaskID), TaskRevision: d.ChildTaskRevision + 2, SessionID: a.Worker.SessionID, RunID: a.Worker.RunID, Role: contract.SharedModelOutputWorkerV1, ConfigFingerprint: a.Worker.ConfigFingerprint, ToolManifestDigest: a.Worker.ToolManifestDigest}
		digest, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-native-coordinate.v1", struct {
			Subject                                                              contract.ScopedPermissionSubjectV1
			CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
			MaxModelRequests                                                     uint64
		}{subject, a.Worker.CreationEventID, d.NodeDigest, d.ChildPhysicalScopeDigest, d.PlanDigest, a.Worker.MaxModelRequests})
		if e != nil || digest != a.NativeCoordinateDigest {
			return false
		}
	}
	// Recompute exactly the native parent claim event, not the old O_EXCL file
	// claim domain. A coherent anchor is still not a current parent observation.
	m := GoalDAGParentCapacityMandateV1{MandateDigest: a.MandateDigest, GraphDigest: d.GraphDigest}
	event := GoalDAGParentCapacityEventV1{Sequence: a.ClaimSequence, PreviousHash: a.ClaimPreviousHash, Kind: GoalDAGParentCapacityClaimV1, TaskID: d.ChildTaskID, NodeDigest: d.NodeDigest, ClaimDigest: d.ClaimDigest, At: a.ClaimedAt}
	claim, e := goalDAGParentClaimDigestV1(m, event)
	h, he := event.expectedHash()
	return e == nil && he == nil && claim == d.ClaimDigest && h == a.ClaimEventHash
}

func goalDAGNativeClaimCriteriaV1(parent, child Task, n GoalDAGNodeV1) bool {
	pc, pok, e := parent.Definition.Contract()
	if e != nil || !pok {
		return false
	}
	cc, cok, e := child.Definition.Contract()
	if e != nil || !cok {
		return false
	}
	var p contract.AcceptanceCriterion
	for _, c := range pc.Criteria {
		if c.ID == n.GoalCriterionID && c.Required {
			p = c
		}
	}
	if p.ID == "" {
		return false
	}
	var match string
	for _, c := range cc.Criteria {
		if c.Statement == p.Statement && c.Required == p.Required && reflect.DeepEqual(c.Checks, p.Checks) {
			if match != "" {
				return false
			}
			match = c.ID
		}
	}
	return match == n.ChildCriterionID
}

// NewGoalDAGNativeClaimBindingV1 derives one prepared candidate from an
// independently authenticated original parent current head supplied by App.
// The optional full reviewed roster pins the original coordinates; shared
// output requires that roster and its exact actual bound parent review.
func NewGoalDAGNativeClaimBindingV1(parent Task, expectedHead string, original Task, coords GoalDAGNativeWorkerCoordinatesV1, roster *GoalDAGParentNativeRosterV1, at time.Time) (WorkflowBinding, error) {
	var zero WorkflowBinding
	v, e := ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.HeadDigest != expectedHead || !coords.valid() || at.Location() != time.UTC || at.Before(parent.UpdatedAt) {
		return zero, ErrConflict
	}
	m := parent.GoalDAGParentAuthority.Mandate
	if !m.active(at) {
		return zero, ErrConflict
	}
	var node GoalDAGNodeV1
	for _, n := range m.Graph.Nodes {
		if n.TaskID == original.ID {
			node = n
			break
		}
	}
	if node.TaskID == "" || len(node.DependsOn) != 0 || coords.MaxModelRequests > node.MaxModelRequests || !goalDAGNativeClaimCriteriaV1(parent, original, node) {
		return zero, ErrConflict
	}
	cd, e := GoalDAGChildTaskDigestV1(original)
	nd, ne := node.Digest()
	if e != nil || ne != nil || cd != node.TaskDigest || original.Revision != node.Plan.TaskRevision || original.WorkspaceHash != node.WorkspaceHash {
		return zero, ErrConflict
	}
	var claim GoalDAGParentCapacityClaimViewV1
	for _, c := range v.Claims {
		if c.TaskID == original.ID {
			claim = c
			break
		}
	}
	if claim.TaskID == "" || claim.Parked || claim.LastAsk != nil || claim.NodeDigest != nd || claim.PhysicalScopeDigest != node.PhysicalScopeDigest || claim.MaxModelRequests != node.MaxModelRequests {
		return zero, ErrConflict
	}
	var event GoalDAGParentCapacityEventV1
	for _, row := range parent.GoalDAGParentAuthority.Events {
		if row.Kind == GoalDAGParentCapacityClaimV1 && row.TaskID == original.ID && row.ClaimDigest == claim.ClaimDigest {
			event = row
			break
		}
	}
	if event.Sequence == 0 {
		return zero, ErrConflict
	}
	a := GoalDAGNativeParentClaimAnchorV1{Version: 1, MandateDigest: m.MandateDigest, ClaimSequence: event.Sequence, ClaimPreviousHash: event.PreviousHash, ClaimEventHash: event.EventHash, ClaimedAt: event.At, ObservedParentSequence: v.Sequence, ObservedParentRevision: parent.Revision, ObservedParentHead: v.HeadDigest, ObservedParentUpdatedAt: parent.UpdatedAt, PreparedAt: at, ExpiresAt: m.ExpiresAt, Worker: coords}
	// A detached review or a historical B207 budget is not authority for
	// this new native preparation. New selected paths must retain the exact
	// original durable B213b roster and all explicitly selected active gates.
	if v.NativeScope == nil {
		if roster != nil || v.SharedOutput != nil {
			return zero, ErrConflict
		}
	} else {
		selection := v.NativeScope
		switch {
		case selection.Selection.ScopedPermission && selection.Selection.SharedOutput:
			a.SelectedMode = GoalDAGNativeCombinedV1
		case selection.Selection.ScopedPermission:
			a.SelectedMode = GoalDAGNativeScopedOnlyV1
		case selection.Selection.SharedOutput:
			a.SelectedMode = GoalDAGNativeSharedOutputOnlyV1
		default:
			return zero, ErrConflict
		}
		if roster == nil || !reflect.DeepEqual(*roster, selection.Selection.Roster) || selection.Selection.SharedOutput != (v.SharedOutput != nil) {
			return zero, ErrConflict
		}
		if selection.Selection.ScopedPermission {
			if selection.Grant == nil || selection.Pin == nil || selection.Snapshot == nil || selection.Pending != nil || selection.Snapshot.Usage.Revoked || !selection.Grant.Review.ActiveAt(at) || roster.ValidateScopedGrant(m, *selection.Grant) != nil {
				return zero, ErrConflict
			}
			a.ScopedGrantDigest, e = selection.Grant.Digest()
			if e != nil || a.ScopedGrantDigest != selection.Pin.GrantDigest {
				return zero, ErrConflict
			}
			if selection.Grant.Review.ExpiresAt.Before(a.ExpiresAt) {
				a.ExpiresAt = selection.Grant.Review.ExpiresAt
			}
		} else if selection.Grant != nil || selection.Pin != nil || selection.Snapshot != nil || selection.Pending != nil {
			return zero, ErrConflict
		}
	}
	if roster != nil {
		if roster.Validate(m) != nil {
			return zero, ErrConflict
		}
		var member GoalDAGParentNativeMemberV1
		for _, row := range roster.Members {
			if row.Subject.TaskID == string(original.ID) && row.Subject.Role == contract.SharedModelOutputWorkerV1 {
				member = row
				break
			}
		}
		subj := member.Subject
		if subj.RunID != coords.RunID || subj.SessionID != coords.SessionID || member.CreationEventID != coords.CreationEventID || subj.ConfigFingerprint != coords.ConfigFingerprint || subj.ToolManifestDigest != coords.ToolManifestDigest || member.MaxModelRequests != coords.MaxModelRequests {
			return zero, ErrConflict
		}
		fact, fe := roster.CurrentWorkerClaim(parent, subj)
		d, de := member.NativeCoordinateDigest()
		if fe != nil || de != nil || !reflect.DeepEqual(fact, claim) {
			return zero, ErrConflict
		}
		a.RosterDigest, a.NativeCoordinateDigest = roster.Digest, d
	}
	if v.SharedOutput != nil {
		if roster == nil || !v.SharedOutput.Issued || v.SharedOutput.Pin == nil || v.SharedOutput.Head == nil || v.SharedOutput.Breached {
			return zero, ErrConflict
		}
		var shared *GoalDAGParentSharedOutputMandateV1
		for _, row := range parent.GoalDAGParentAuthority.Events {
			if row.Kind == GoalDAGParentSharedOutputIssueV1 && row.SharedOutput != nil {
				shared = row.SharedOutput.Mandate
			}
		}
		if shared == nil || shared.Digest != v.SharedOutput.MandateDigest || !at.Before(shared.ExpiresAt) || roster.ValidateSharedOutput(m, *shared) != nil {
			return zero, ErrConflict
		}
		a.SharedOutputMandateDigest = shared.Digest
		if shared.ExpiresAt.Before(a.ExpiresAt) {
			a.ExpiresAt = shared.ExpiresAt
		}
	}
	d := &GoalDAGClaimBindingV1{Version: 1, GoalID: m.Graph.GoalID, GoalRevision: m.Graph.GoalRevision, ParentScopeDigest: m.Graph.ParentScopeDigest, ParentTaskDigest: m.Graph.ParentTaskDigest, ParentAcceptanceDigest: m.Graph.AcceptanceDigest, GraphDigest: m.GraphDigest, GrantDigest: m.MandateDigest, NodeDigest: nd, ClaimDigest: claim.ClaimDigest, GoalCriterionID: node.GoalCriterionID, ChildCriterionID: node.ChildCriterionID, ChildTaskID: original.ID, ChildTaskRevision: original.Revision, ChildTaskDigest: cd, ChildUpdatedAt: original.UpdatedAt, ChildWorkspaceHash: node.WorkspaceHash, ChildStateScopeHash: node.StateScopeHash, ChildPhysicalScopeDigest: node.PhysicalScopeDigest, ChildAcceptanceDigest: original.Definition.AcceptanceDigest, DefinitionID: node.Definition.ID, DefinitionRevision: node.Definition.Revision, DefinitionArtifact: node.Definition.Artifact, PlanDigest: node.Plan.Digest, ConfigFingerprint: node.ConfigFingerprint, MaxModelRequests: node.MaxModelRequests, NativeParent: &a}
	if a.SelectedMode != "" {
		a.SelectionDigest, e = a.selectionDigest(d)
		if e != nil {
			return zero, e
		}
	}
	b := WorkflowBinding{WorkflowID: GoalDAGClaimWorkflowIDV1(d.ClaimDigest), PlanMode: goalDAGClaimBindingModeV1(&a), GoalDAGClaim: d, DefinitionID: d.DefinitionID, DefinitionRevision: d.DefinitionRevision, DefinitionArtifact: d.DefinitionArtifact, ConfigFingerprint: d.ConfigFingerprint, AuthorizedRevision: d.ChildTaskRevision, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: d.MaxModelRequests}
	if b.ValidateGoalDAGClaimV1() != nil {
		return zero, ErrConflict
	}
	return b, nil
}

// PrepareGoalDAGNativeClaimV1 is pure candidate construction; mutable native
// storage must still independently verify the exact original child and App
// must hold the original live parent claim owner. No Workflow/Run creation.
func (t *Task) PrepareGoalDAGNativeClaimV1(b WorkflowBinding) error {
	if b.GoalDAGClaim == nil || b.GoalDAGClaim.NativeParent == nil || b.GoalDAGClaim.NativeParent.WindowV2 != nil || b.GoalDAGClaim.NativeParent.SelectedMode == GoalDAGNativeWindowScopedV2 {
		return ErrConflict
	}
	return t.prepareGoalDAGClaimCandidateV1(b)
}
