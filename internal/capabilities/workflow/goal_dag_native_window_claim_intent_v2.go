package workflow

import (
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	GoalDAGNativeWindowBindingModeV2     = "goal-dag-native-window-claim-v2"
	GoalDAGNativeWindowScopedModeV2      = "window_scoped_v2"
	goalDAGNativeWindowActivationLimitV2 = 5 * time.Minute
)

// Comparable, omitted scalar Window facts. Original parent, prepared Task,
// physical pin and grant remain independently observed App witnesses.
type GoalDAGNativeWindowClaimFactsV2 struct {
	WindowOrdinal              uint64 `json:"window_ordinal,omitempty"`
	WindowMemberOrdinal        uint64 `json:"window_member_ordinal,omitempty"`
	WindowPolicyDigest         string `json:"window_policy_digest,omitempty"`
	WindowSelectionDigest      string `json:"window_selection_digest,omitempty"`
	WindowSelectionEventHash   string `json:"window_selection_event_hash,omitempty"`
	WindowScopeBindDigest      string `json:"window_scope_bind_digest,omitempty"`
	WindowScopeBindEventHash   string `json:"window_scope_bind_event_hash,omitempty"`
	WindowScopeAnchorDigest    string `json:"window_scope_anchor_digest,omitempty"`
	WindowIssueDigest          string `json:"window_issue_digest,omitempty"`
	WindowIssueEventHash       string `json:"window_issue_event_hash,omitempty"`
	WindowScopeKey             string `json:"window_scope_key,omitempty"`
	WindowMarkerDigest         string `json:"window_marker_digest,omitempty"`
	ReviewerRole               string `json:"reviewer_role,omitempty"`
	ReviewerRunID              string `json:"reviewer_run_id,omitempty"`
	ReviewerCreationEventID    string `json:"reviewer_creation_event_id,omitempty"`
	ReviewerSessionID          string `json:"reviewer_session_id,omitempty"`
	ReviewerConfigFingerprint  string `json:"reviewer_config_fingerprint,omitempty"`
	ReviewerToolManifestDigest string `json:"reviewer_tool_manifest_digest,omitempty"`
	ReviewerMaxModelRequests   uint64 `json:"reviewer_max_model_requests,omitempty"`
	ReviewerCoordinateDigest   string `json:"reviewer_coordinate_digest,omitempty"`
}

// Exact pure native Window claim framing. No Task package dependency.
type goalDAGWindowClaimPreimageV2 struct {
	Version                                                            int
	ParentID                                                           string
	PriorParentRevision, PriorParentSequence                           uint64
	PriorParentHead                                                    string
	PolicyDigest, GraphDigest, MandateDigest                           string
	SelectionDigest, SelectionEventHash                                string
	WindowOrdinal, MemberOrdinal, RemainingOwedEvents                  uint64
	TaskID                                                             string
	NodeDigest, GoalCriterionID, ChildCriterionID, PhysicalScopeDigest string
	WorkerCoordinateDigest, ReviewerCoordinateDigest                   string
	MaxModelRequests                                                   uint64
	ClaimedAt                                                          time.Time
	Digest                                                             string
}

func (m GoalDAGClaimIntentV1) windowClaimHashesV2(claimed time.Time) (string, string, error) {
	c := goalDAGWindowClaimPreimageV2{Version: 2, ParentID: m.GoalID, PriorParentRevision: m.GoalRevision + m.ClaimSequence, PriorParentSequence: m.ClaimSequence - 1, PriorParentHead: m.ClaimPreviousHash, PolicyDigest: m.WindowPolicyDigest, GraphDigest: m.GraphDigest, MandateDigest: m.ParentMandateDigest, SelectionDigest: m.WindowSelectionDigest, SelectionEventHash: m.WindowSelectionEventHash, WindowOrdinal: m.WindowOrdinal, MemberOrdinal: m.WindowMemberOrdinal, RemainingOwedEvents: 5 - m.WindowMemberOrdinal, TaskID: m.ChildTaskID, NodeDigest: m.NodeDigest, GoalCriterionID: m.GoalCriterionID, ChildCriterionID: m.ChildCriterionID, PhysicalScopeDigest: m.ChildPhysicalScopeDigest, WorkerCoordinateDigest: m.NativeCoordinateDigest, ReviewerCoordinateDigest: m.ReviewerCoordinateDigest, MaxModelRequests: m.MaxModelRequests, ClaimedAt: claimed}
	h, e := canonicaljson.Fingerprint("yifold.goal-dag.native-window-member-reservation.v2", c)
	if e != nil {
		return "", "", e
	}
	c.Digest = h
	event, e := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", struct {
		Sequence      uint64                       `json:"sequence"`
		PreviousHash  string                       `json:"previous_hash"`
		Kind          string                       `json:"kind"`
		TaskID        string                       `json:"task_id"`
		NodeDigest    string                       `json:"node_digest"`
		ClaimDigest   string                       `json:"claim_digest"`
		At            time.Time                    `json:"at"`
		EventHash     string                       `json:"event_hash"`
		WindowClaimV2 goalDAGWindowClaimPreimageV2 `json:"window_claim_v2"`
	}{m.ClaimSequence, m.ClaimPreviousHash, "native_window_claimed_v2", "", "", "", claimed, "", c})
	return h, event, e
}

// The checksum commits to the full supplied scalar marker and both session
// contexts. It never authenticates the supplied source or live owner.
func (m GoalDAGClaimIntentV1) ExpectedNativeWindowMarkerDigestV2(workspace, session string) (string, error) {
	m.WindowMarkerDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-workflow-created-marker.v2", struct {
		Marker                         GoalDAGClaimIntentV1
		WorkspaceHash, WorkerSessionID string
	}{m, workspace, session})
}
func (m GoalDAGClaimIntentV1) windowRoleCoordinateV2(workspace, session, run, creation, role, config, manifest string, max uint64) (string, error) {
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: workspace, TaskID: m.ChildTaskID, TaskRevision: m.ChildTaskRevision + 2, SessionID: session, RunID: run, Role: role, ConfigFingerprint: config, ToolManifestDigest: manifest}
	if !subject.Valid() || !goalDAGIntentRunIDV1.MatchString(run) || !goalDAGIntentCreationIDV1.MatchString(creation) || !goalMemorySessionID.MatchString(session) {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              contract.ScopedPermissionSubjectV1
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{subject, creation, m.NodeDigest, m.ChildPhysicalScopeDigest, m.ReviewedPlanDigest, max})
}
func (m GoalDAGClaimIntentV1) nativeWindowAtV2(at time.Time) bool {
	bound, bok := goalDAGNativeSelectedTimeV1(m.ObservedParentUpdatedAt)
	prepared, pok := goalDAGNativeSelectedTimeV1(m.PreparedAt)
	expiry, eok := goalDAGNativeSelectedTimeV1(m.ExpiresAt)
	return bok && pok && eok && !at.IsZero() && at.Location() == time.UTC && !at.Before(prepared) && at.Before(expiry) && at.Sub(bound) <= goalDAGNativeWindowActivationLimitV2
}
func (m GoalDAGClaimIntentV1) validNativeWindowV2(workspace, session string) bool {
	if m.BindingMode != GoalDAGNativeWindowBindingModeV2 || m.SelectedMode != GoalDAGNativeWindowScopedModeV2 || m.ParentMandateDigest != m.GrantDigest || m.WindowOrdinal != 1 || m.WindowMemberOrdinal < 1 || m.WindowMemberOrdinal > 2 || m.ClaimSequence != m.WindowMemberOrdinal+2 || m.ObservedParentSequence != 6 || m.GoalRevision >= goalDAGIntentMaxNumberV1-6 || m.ObservedParentRevision != m.GoalRevision+7 || m.WindowScopeBindEventHash != m.ObservedParentHead || m.ObservedParentHead == m.ClaimEventHash || m.ScopedGrantDigest == m.ParentMandateDigest || m.ChildTaskRevision > goalDAGIntentMaxNumberV1-2 || m.WorkerRole != "worker" || m.ReviewerRole != "reviewer" || m.WorkerMaxModelRequests == 0 || m.WorkerMaxModelRequests >= m.MaxModelRequests || m.ReviewerMaxModelRequests != m.MaxModelRequests-m.WorkerMaxModelRequests || m.WorkerRunID == m.ReviewerRunID || m.WorkerCreationEventID == m.ReviewerCreationEventID || session == m.ReviewerSessionID || m.NativeCoordinateDigest == m.ReviewerCoordinateDigest {
		return false
	}
	for _, h := range []string{m.SelectionDigest, m.ParentMandateDigest, m.ClaimPreviousHash, m.ClaimEventHash, m.ObservedParentHead, m.RosterDigest, m.NativeCoordinateDigest, m.ScopedGrantDigest, m.ScopedPermissionPinDigest, m.WorkerToolManifestDigest, m.ReviewerCoordinateDigest, m.ReviewerConfigFingerprint, m.ReviewerToolManifestDigest, m.WindowPolicyDigest, m.WindowSelectionDigest, m.WindowSelectionEventHash, m.WindowScopeBindDigest, m.WindowScopeBindEventHash, m.WindowScopeAnchorDigest, m.WindowIssueDigest, m.WindowIssueEventHash, m.WindowScopeKey, m.WindowMarkerDigest} {
		if !contract.ValidEvidenceDigest(h) {
			return false
		}
	}
	claimed, cok := goalDAGNativeSelectedTimeV1(m.ClaimedAt)
	bound, bok := goalDAGNativeSelectedTimeV1(m.ObservedParentUpdatedAt)
	prepared, pok := goalDAGNativeSelectedTimeV1(m.PreparedAt)
	expiry, eok := goalDAGNativeSelectedTimeV1(m.ExpiresAt)
	if !cok || !bok || !pok || !eok || bound.Before(claimed) || prepared.Before(bound) || !expiry.After(prepared) || expiry.Sub(claimed) > 24*time.Hour || !m.nativeWindowAtV2(prepared) {
		return false
	}
	// Only A follows the selection event itself; B follows A. App separately
	// observes the complete actual original parent prefix and physical grant.
	if (m.WindowMemberOrdinal == 1) != (m.ClaimPreviousHash == m.WindowSelectionEventHash) {
		return false
	}
	claim, event, e := m.windowClaimHashesV2(claimed)
	w, we := m.windowRoleCoordinateV2(workspace, session, m.WorkerRunID, m.WorkerCreationEventID, m.WorkerRole, m.WorkerConfigFingerprint, m.WorkerToolManifestDigest, m.WorkerMaxModelRequests)
	r, re := m.windowRoleCoordinateV2(workspace, m.ReviewerSessionID, m.ReviewerRunID, m.ReviewerCreationEventID, m.ReviewerRole, m.ReviewerConfigFingerprint, m.ReviewerToolManifestDigest, m.ReviewerMaxModelRequests)
	digest, de := m.ExpectedNativeWindowMarkerDigestV2(workspace, session)
	return e == nil && we == nil && re == nil && de == nil && claim == m.ClaimDigest && event == m.ClaimEventHash && w == m.NativeCoordinateDigest && r == m.ReviewerCoordinateDigest && digest == m.WindowMarkerDigest
}
