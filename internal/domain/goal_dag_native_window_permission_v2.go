// A Window V2 native Worker birth is only a typed factual commitment.
// The original Task/Workflow/parent/ledger and physical owner must be
// independently observed by App. A rehashed foreign shape is not authority.
package domain

import (
	"regexp"
	"time"
	"unicode/utf8"
)

const GoalDAGNativeWindowScopedV2 = "window_scoped_v2"
const goalDAGNativeWindowBindingModeV2 = "goal-dag-native-window-claim-v2"
const goalDAGNativeWindowBirthMaxAgeV2 = 5 * time.Minute

var nativeWindowSessionIDV2 = regexp.MustCompile(`^session_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var nativeWindowWorkflowEventIDV2 = regexp.MustCompile(`^wfe_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// Exactly the initial selected two-root Window. The other reviewed roles
// are only reserved coordinates, not additional Run facts or permissions.
type GoalDAGNativeWindowScopeV2 struct {
	Version                           uint32    `json:"version"`
	BindingMode                       string    `json:"binding_mode"`
	WindowOrdinal                     uint64    `json:"window_ordinal"`
	WindowMemberOrdinal               uint64    `json:"window_member_ordinal"`
	WindowPolicyDigest                string    `json:"window_policy_digest"`
	WindowPolicyApprovalReceiptDigest string    `json:"window_policy_approval_receipt_digest"`
	WindowPolicyApprovedAt            time.Time `json:"window_policy_approved_at"`
	WindowPolicyExpiresAt             time.Time `json:"window_policy_expires_at"`
	WindowSelectionDigest             string    `json:"window_selection_digest"`
	WindowSelectionEventHash          string    `json:"window_selection_event_hash"`
	WindowSelectedAt                  time.Time `json:"window_selected_at"`
	WindowMemberSelectionDigest       string    `json:"window_member_selection_digest"`
	PreIssueParentSequence            uint64    `json:"pre_issue_parent_sequence"`
	PreIssueParentRevision            uint64    `json:"pre_issue_parent_revision"`
	PreIssueParentHead                string    `json:"pre_issue_parent_head"`
	PreIssueParentUpdatedAt           time.Time `json:"pre_issue_parent_updated_at"`
	WindowIssueDigest                 string    `json:"window_issue_digest"`
	WindowIssueEventHash              string    `json:"window_issue_event_hash"`
	WindowScopeBindDigest             string    `json:"window_scope_bind_digest"`
	WindowScopeBindEventHash          string    `json:"window_scope_bind_event_hash"`
	WindowScopeAnchorDigest           string    `json:"window_scope_anchor_digest"`
	WindowScopeKey                    string    `json:"window_scope_key"`
	WindowMarkerDigest                string    `json:"window_marker_digest"`
	GoalCriterionID                   string    `json:"goal_criterion_id"`
	ChildCriterionID                  string    `json:"child_criterion_id"`
	NodeMaxModelRequests              uint64    `json:"node_max_model_requests"`
	OriginalChildTaskDigest           string    `json:"original_child_task_digest"`
	OriginalChildRevision             uint64    `json:"original_child_revision"`
	OriginalChildUpdatedAt            time.Time `json:"original_child_updated_at"`
	PreparedTaskDigest                string    `json:"prepared_task_digest"`
	PreparedBindingDigest             string    `json:"prepared_binding_digest"`
	PreparedRevision                  uint64    `json:"prepared_revision"`
	AttachedBindingDigest             string    `json:"attached_binding_digest"`
	WorkflowCreatedEventID            string    `json:"workflow_created_event_id"`
	WorkflowCreatedAt                 time.Time `json:"workflow_created_at"`
	WorkflowStartedEventID            string    `json:"workflow_started_event_id"`
	WorkflowStartedAt                 time.Time `json:"workflow_started_at"`
	WorkerRole                        string    `json:"worker_role"`
	ReviewerRole                      string    `json:"reviewer_role"`
	ReviewerRunID                     RunID     `json:"reviewer_run_id"`
	ReviewerCreationEventID           string    `json:"reviewer_creation_event_id"`
	ReviewerSessionID                 string    `json:"reviewer_session_id"`
	ReviewerConfigFingerprint         string    `json:"reviewer_config_fingerprint"`
	ReviewerToolManifestDigest        string    `json:"reviewer_tool_manifest_digest"`
	ReviewerMaxModelRequests          uint64    `json:"reviewer_max_model_requests"`
	ReviewerCoordinateDigest          string    `json:"reviewer_coordinate_digest"`
}

// Exact scalar commitment shapes matching the original Window parent
// reservation and roster scope domains, without importing a capability.
// The independent full B390 child selection, B402 marker, B398 row and
// original scope bind/physical pin remain App-verified commitments.
type nativeWindowClaimCommitmentV2 struct {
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
type nativeWindowClaimEventCommitmentV2 struct {
	Sequence      uint64                        `json:"sequence"`
	PreviousHash  string                        `json:"previous_hash"`
	Kind          string                        `json:"kind"`
	TaskID        string                        `json:"task_id"`
	NodeDigest    string                        `json:"node_digest"`
	ClaimDigest   string                        `json:"claim_digest"`
	At            time.Time                     `json:"at"`
	EventHash     string                        `json:"event_hash"`
	WindowClaimV2 nativeWindowClaimCommitmentV2 `json:"window_claim_v2"`
}
type nativeWindowMemberSelectionCommitmentV2 struct{ Policy, Window, Claim, ClaimEventHash, Coordinate string }
type nativeWindowScopeAnchorCommitmentV2 struct {
	Roster, ParentHead, ParentScope, SelectionEvent string
	Goal                                            string
	OriginalRevision, ParentRevision                uint64
}

func (w GoalDAGNativeWindowScopeV2) claimPreimageV2(r GoalDAGPermissionRouteV1, n GoalDAGNativeSelectedScopeV1) nativeWindowClaimCommitmentV2 {
	return nativeWindowClaimCommitmentV2{Version: 2, ParentID: r.GoalID, PriorParentRevision: r.GoalRevision + n.ClaimSequence, PriorParentSequence: n.ClaimSequence - 1, PriorParentHead: n.ClaimPreviousHash, PolicyDigest: w.WindowPolicyDigest, GraphDigest: r.GraphDigest, MandateDigest: r.ParentMandateDigest, SelectionDigest: w.WindowSelectionDigest, SelectionEventHash: w.WindowSelectionEventHash, WindowOrdinal: w.WindowOrdinal, MemberOrdinal: w.WindowMemberOrdinal, RemainingOwedEvents: 5 - w.WindowMemberOrdinal, TaskID: r.TaskID, NodeDigest: r.NodeDigest, GoalCriterionID: w.GoalCriterionID, ChildCriterionID: w.ChildCriterionID, PhysicalScopeDigest: n.ChildPhysicalScopeDigest, WorkerCoordinateDigest: n.NativeCoordinateDigest, ReviewerCoordinateDigest: w.ReviewerCoordinateDigest, MaxModelRequests: w.NodeMaxModelRequests, ClaimedAt: n.ClaimedAt}
}
func (w GoalDAGNativeWindowScopeV2) claimDigestV2(r GoalDAGPermissionRouteV1, n GoalDAGNativeSelectedScopeV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.native-window-member-reservation.v2", w.claimPreimageV2(r, n))
}
func (w GoalDAGNativeWindowScopeV2) claimEventHashV2(r GoalDAGPermissionRouteV1, n GoalDAGNativeSelectedScopeV1) (string, error) {
	p := w.claimPreimageV2(r, n)
	p.Digest = r.ClaimDigest
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.native-parent-capacity-event.v1", nativeWindowClaimEventCommitmentV2{Sequence: n.ClaimSequence, PreviousHash: n.ClaimPreviousHash, Kind: "native_window_claimed_v2", At: n.ClaimedAt, WindowClaimV2: p})
}
func (w GoalDAGNativeWindowScopeV2) memberSelectionDigestV2(r GoalDAGPermissionRouteV1, n GoalDAGNativeSelectedScopeV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.native-window-member-selection.v2", nativeWindowMemberSelectionCommitmentV2{w.WindowPolicyDigest, w.WindowSelectionDigest, r.ClaimDigest, n.ClaimEventHash, n.NativeCoordinateDigest})
}
func (w GoalDAGNativeWindowScopeV2) scopeAnchorV2(r GoalDAGPermissionRouteV1, n GoalDAGNativeSelectedScopeV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.native-window-scoped-roster-anchor.v2", nativeWindowScopeAnchorCommitmentV2{n.RosterDigest, w.PreIssueParentHead, r.ParentScopeDigest, w.WindowSelectionEventHash, r.GoalID, r.GoalRevision, w.PreIssueParentRevision})
}
func (w GoalDAGNativeWindowScopeV2) reviewerCoordinateV2(r GoalDAGPermissionRouteV1, n GoalDAGNativeSelectedScopeV1) (string, error) {
	subject := nativeSelectedSubjectV1{r.WorkspaceHash, r.TaskID, r.TaskRevision, w.ReviewerSessionID, string(w.ReviewerRunID), w.ReviewerRole, w.ReviewerConfigFingerprint, w.ReviewerToolManifestDigest}
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.parent-native-coordinate.v1", nativeSelectedCoordinateCommitmentV1{subject, w.ReviewerCreationEventID, r.NodeDigest, n.ChildPhysicalScopeDigest, r.ReviewedPlanDigest, w.ReviewerMaxModelRequests})
}
func distinctWindowDigestsV2(v ...string) bool {
	seen := map[string]bool{}
	for _, s := range v {
		if !boundedApprovalDigestV1(s) || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}
func (n GoalDAGNativeSelectedScopeV1) windowBirthMarkedV2() bool {
	return n.Version == 2 || n.SelectedMode == GoalDAGNativeWindowScopedV2 || n.WindowV2 != nil
}
func (w GoalDAGNativeWindowScopeV2) validateForV2(r GoalDAGPermissionRouteV1, n GoalDAGNativeSelectedScopeV1) error {
	fail := ErrGoalDAGPermissionAdmissionV1
	if w.Version != 2 || w.BindingMode != goalDAGNativeWindowBindingModeV2 || n.Version != 2 || n.SelectedMode != GoalDAGNativeWindowScopedV2 || r.Mode != GoalDAGPermissionSmartV1 || r.Execution != GoalDAGPermissionPatchV1 || r.TaskID == r.GoalID || r.ParentMandateDigest == "" || r.ParentMandateDigest != r.ParentGrantDigest || n.SharedOutputMandateDigest != "" || n.Grant.Validate() != nil {
		return fail
	}
	if w.WindowOrdinal != 1 || w.WindowMemberOrdinal < 1 || w.WindowMemberOrdinal > 2 || n.ClaimSequence != w.WindowMemberOrdinal+2 || n.DeclarationSequence != 1 || w.PreIssueParentSequence != 4 || n.IssueSequence != 5 || n.BindSequence != 6 || n.ObservedParentSequence != 6 ||
		r.GoalRevision >= (1<<53)-7 || w.PreIssueParentRevision != r.GoalRevision+5 || n.ObservedParentRevision != r.GoalRevision+7 ||
		n.ObservedParentHead != n.BindEventHash || w.WindowScopeBindEventHash != n.BindEventHash || w.WindowIssueEventHash != n.IssueEventHash ||
		n.ObservedParentUpdatedAt != n.BoundAt || w.WindowScopeAnchorDigest != n.Grant.ScopeAnchorDigest || w.WindowScopeKey != n.Grant.ScopeKeyDigest {
		return fail
	}
	if w.WindowMemberOrdinal == 1 {
		if n.ClaimPreviousHash != w.WindowSelectionEventHash || w.PreIssueParentHead == n.ClaimEventHash {
			return fail
		}
	} else {
		if n.ClaimPreviousHash == w.WindowSelectionEventHash || w.PreIssueParentHead != n.ClaimEventHash || !w.PreIssueParentUpdatedAt.Equal(n.ClaimedAt) {
			return fail
		}
	}
	if !scopedApprovalIDV1(w.GoalCriterionID) || !scopedApprovalIDV1(w.ChildCriterionID) || w.WorkerRole != "worker" || w.ReviewerRole != "reviewer" ||
		!nativeWindowSessionIDV2.MatchString(r.SessionID) || !nativeWindowSessionIDV2.MatchString(w.ReviewerSessionID) || !nativeGoalDAGRunIDV1.MatchString(string(w.ReviewerRunID)) || !nativeGoalDAGCreationIDV1.MatchString(w.ReviewerCreationEventID) ||
		r.WorkerRunID == w.ReviewerRunID || r.WorkerCreationEventID == w.ReviewerCreationEventID || r.SessionID == w.ReviewerSessionID ||
		w.NodeMaxModelRequests >= 1<<53 || n.MaxModelRequests == 0 || n.MaxModelRequests >= w.NodeMaxModelRequests || w.ReviewerMaxModelRequests != w.NodeMaxModelRequests-n.MaxModelRequests {
		return fail
	}
	if w.OriginalChildRevision == 0 || w.OriginalChildRevision >= (1<<53)-2 || w.PreparedRevision != w.OriginalChildRevision+1 || r.TaskRevision != w.OriginalChildRevision+2 ||
		!nativeWindowWorkflowEventIDV2.MatchString(w.WorkflowCreatedEventID) || !nativeWindowWorkflowEventIDV2.MatchString(w.WorkflowStartedEventID) || w.WorkflowCreatedEventID == w.WorkflowStartedEventID ||
		n.ChildPhysicalScopeDigest == r.ParentScopeDigest {
		return fail
	}
	for _, d := range []string{n.SelectionDigest, n.ClaimPreviousHash, n.ClaimEventHash, n.ObservedParentHead, n.RosterDigest, n.NativeCoordinateDigest, n.ChildPhysicalScopeDigest, n.DeclarationEventHash, n.IssueEventHash, n.BindEventHash, n.ScopePinDigest, w.WindowPolicyDigest, w.WindowPolicyApprovalReceiptDigest, w.WindowSelectionDigest, w.WindowSelectionEventHash, w.WindowMemberSelectionDigest, w.PreIssueParentHead, w.WindowIssueDigest, w.WindowIssueEventHash, w.WindowScopeBindDigest, w.WindowScopeBindEventHash, w.WindowScopeAnchorDigest, w.WindowScopeKey, w.WindowMarkerDigest, w.OriginalChildTaskDigest, w.PreparedTaskDigest, w.PreparedBindingDigest, w.AttachedBindingDigest, w.ReviewerConfigFingerprint, w.ReviewerToolManifestDigest, w.ReviewerCoordinateDigest} {
		if !boundedApprovalDigestV1(d) {
			return fail
		}
	}
	if !distinctWindowDigestsV2(r.ParentApprovalReceiptDigest, w.WindowPolicyApprovalReceiptDigest, n.Grant.ConsentProofDigest) ||
		!distinctWindowDigestsV2(n.DeclarationEventHash, w.WindowSelectionEventHash, n.ClaimEventHash, n.IssueEventHash, n.BindEventHash) ||
		!distinctWindowDigestsV2(w.WindowPolicyDigest, w.WindowSelectionDigest, w.WindowMemberSelectionDigest, n.SelectionDigest, r.ClaimDigest, n.Grant.GrantDigest, w.WindowIssueDigest, w.WindowScopeBindDigest, w.WindowMarkerDigest) ||
		!distinctWindowDigestsV2(w.OriginalChildTaskDigest, w.PreparedTaskDigest, r.AttachedTaskDigest, w.PreparedBindingDigest, w.AttachedBindingDigest, r.WorkflowCreatedHash, r.WorkerStartedHash) ||
		n.NativeCoordinateDigest == w.ReviewerCoordinateDigest {
		return fail
	}
	g := n.Grant
	if g.OwnerScopeDigest != r.OwnerScopeDigest || g.PrincipalDigest != r.PrincipalDigest || g.ExpiresAt.After(r.ParentExpiresAt) || g.ExpiresAt.After(w.WindowPolicyExpiresAt) || w.WindowPolicyExpiresAt.After(r.ParentExpiresAt) {
		return fail
	}
	last := r.ParentAcceptedAt
	for _, at := range []time.Time{w.WindowPolicyApprovedAt, n.DeclaredAt, w.WindowSelectedAt, n.ClaimedAt, w.PreIssueParentUpdatedAt, g.ApprovedAt, n.IssuedAt, n.BoundAt, n.PreparedAt, w.WorkflowCreatedAt, w.WorkflowStartedAt} {
		if !nativeGoalDAGTimeV1(at) || at.Before(last) {
			return fail
		}
		last = at
	}
	if !nativeGoalDAGTimeV1(w.OriginalChildUpdatedAt) || w.OriginalChildUpdatedAt.After(n.PreparedAt) ||
		!nativeGoalDAGTimeV1(w.WindowPolicyExpiresAt) || !w.WindowPolicyExpiresAt.After(w.WindowPolicyApprovedAt) ||
		!nativeGoalDAGTimeV1(n.ExpiresAt) || !n.ExpiresAt.After(w.WorkflowStartedAt) ||
		n.DeclaredAt.Sub(w.WindowPolicyApprovedAt) > goalDAGNativeWindowBirthMaxAgeV2 ||
		n.IssuedAt.Sub(g.ApprovedAt) > goalDAGNativeWindowBirthMaxAgeV2 ||
		w.WorkflowStartedAt.Sub(n.BoundAt) > goalDAGNativeWindowBirthMaxAgeV2 {
		return fail
	}
	expiry := r.ParentExpiresAt
	if w.WindowPolicyExpiresAt.Before(expiry) {
		expiry = w.WindowPolicyExpiresAt
	}
	if g.ExpiresAt.Before(expiry) {
		expiry = g.ExpiresAt
	}
	if !expiry.Equal(n.ExpiresAt) {
		return fail
	}
	for _, v := range []struct {
		want string
		fn   func() (string, error)
	}{
		{r.ClaimDigest, func() (string, error) { return w.claimDigestV2(r, n) }},
		{n.ClaimEventHash, func() (string, error) { return w.claimEventHashV2(r, n) }},
		{n.NativeCoordinateDigest, func() (string, error) { return n.coordinateDigest(r) }},
		{w.ReviewerCoordinateDigest, func() (string, error) { return w.reviewerCoordinateV2(r, n) }},
		{w.WindowMemberSelectionDigest, func() (string, error) { return w.memberSelectionDigestV2(r, n) }},
		{g.ScopeAnchorDigest, func() (string, error) { return w.scopeAnchorV2(r, n) }},
		{g.ScopeKeyDigest, func() (string, error) { return n.scopeKey(r) }},
	} {
		actual, err := v.fn()
		if err != nil || actual != v.want {
			return fail
		}
	}
	if !utf8.ValidString(n.LiteralPath) || !scopedApprovalPathV1(n.LiteralPath) || containsNativeScopeControlV1(n.LiteralPath) || n.MaxFootprintBytes == 0 || n.MaxFootprintBytes > 64<<20 || !(n.LiteralMode == "create" && n.InitialPreimage == "absent" || n.LiteralMode == "update" && boundedApprovalDigestV1(n.InitialPreimage)) {
		return fail
	}
	return nil
}

func (w GoalDAGNativeWindowScopeV2) matchesCreatedAtV2(n GoalDAGNativeSelectedScopeV1, at time.Time, maxRequests uint64) bool {
	return nativeGoalDAGTimeV1(at) && !at.Before(w.WorkflowStartedAt) && at.Before(n.ExpiresAt) && n.Grant.ApprovedAt.Before(at) && at.Sub(n.BoundAt) <= goalDAGNativeWindowBirthMaxAgeV2 && maxRequests == n.MaxModelRequests
}

// A paired factual receipt repeats the original Window-specific commitments
// in the existing selected admission envelope. The enclosing RouteDigest
// binds the entire exact Created route and the existing creation hash binds
// the original first event. No additional authority is issued here.
type GoalDAGNativeWindowScopeAdmissionV2 struct {
	Version                  uint32 `json:"version"`
	WindowOrdinal            uint64 `json:"window_ordinal"`
	WindowMemberOrdinal      uint64 `json:"window_member_ordinal"`
	WindowPolicyDigest       string `json:"window_policy_digest"`
	WindowSelectionDigest    string `json:"window_selection_digest"`
	WindowSelectionEventHash string `json:"window_selection_event_hash"`
	WindowScopeBindDigest    string `json:"window_scope_bind_digest"`
	WindowMarkerDigest       string `json:"window_marker_digest"`
	AttachedBindingDigest    string `json:"attached_binding_digest"`
}

func (a GoalDAGNativeSelectedScopeAdmissionV1) validateWindowV2() error {
	w := a.WindowV2
	if a.Version != 2 || w == nil || w.Version != 2 || w.WindowOrdinal != 1 || w.WindowMemberOrdinal < 1 || w.WindowMemberOrdinal > 2 || a.ParentSequence != 6 || a.ParentRevision <= a.ParentSequence || a.ParentRevision >= 1<<53 || a.GenesisHeadSequence != 0 || a.GenesisHeadHash != a.GrantDigest {
		return ErrGoalDAGPermissionAdmissionV1
	}
	for _, d := range []string{a.SelectionDigest, a.ParentHead, a.ScopePinDigest, a.GrantDigest, a.GenesisHeadHash, w.WindowPolicyDigest, w.WindowSelectionDigest, w.WindowSelectionEventHash, w.WindowScopeBindDigest, w.WindowMarkerDigest, w.AttachedBindingDigest} {
		if !boundedApprovalDigestV1(d) {
			return ErrGoalDAGPermissionAdmissionV1
		}
	}
	return nil
}
func (a GoalDAGNativeSelectedScopeAdmissionV1) matchesWindowV2(n GoalDAGNativeSelectedScopeV1, g *GoalDAGPermissionScopedGrantV1, createdAt, startedAt time.Time) bool {
	w := n.WindowV2
	v := a.WindowV2
	return n.Version == 2 && n.SelectedMode == GoalDAGNativeWindowScopedV2 && w != nil && v != nil && a.validateWindowV2() == nil &&
		g != nil && *g == n.Grant && a.SelectionDigest == n.SelectionDigest && a.ParentSequence == n.ObservedParentSequence && a.ParentRevision == n.ObservedParentRevision && a.ParentHead == n.ObservedParentHead && a.ScopePinDigest == n.ScopePinDigest && a.GrantDigest == n.Grant.GrantDigest && a.GenesisHeadHash == n.Grant.GenesisHeadHash &&
		v.WindowOrdinal == w.WindowOrdinal && v.WindowMemberOrdinal == w.WindowMemberOrdinal && v.WindowPolicyDigest == w.WindowPolicyDigest && v.WindowSelectionDigest == w.WindowSelectionDigest && v.WindowSelectionEventHash == w.WindowSelectionEventHash && v.WindowScopeBindDigest == w.WindowScopeBindDigest && v.WindowMarkerDigest == w.WindowMarkerDigest && v.AttachedBindingDigest == w.AttachedBindingDigest &&
		w.matchesCreatedAtV2(n, createdAt, n.MaxModelRequests) && nativeGoalDAGTimeV1(startedAt) && !startedAt.Before(createdAt) && startedAt.Before(n.ExpiresAt) && startedAt.Sub(n.BoundAt) <= goalDAGNativeWindowBirthMaxAgeV2
}
