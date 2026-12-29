package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	GoalDAGNativeSelectedScopeOnlyV1     = "scoped_only"
	GoalDAGNativeSelectedScopeCombinedV1 = "combined"
)

// An explicit pre-existing original Goal scoped selection. These recorded
// coordinates bind the B229 selected child and original B213 parent review;
// they neither authenticate a live owner nor prove the physical ledger.
type GoalDAGNativeSelectedScopeV1 struct {
	WindowV2                  *GoalDAGNativeWindowScopeV2    `json:"window_v2,omitempty"`
	Version                   uint32                         `json:"version"`
	SelectedMode              string                         `json:"selected_mode"`
	SelectionDigest           string                         `json:"selection_digest"`
	ClaimSequence             uint64                         `json:"claim_sequence"`
	ClaimPreviousHash         string                         `json:"claim_previous_hash"`
	ClaimEventHash            string                         `json:"claim_event_hash"`
	ClaimedAt                 time.Time                      `json:"claimed_at"`
	ObservedParentSequence    uint64                         `json:"observed_parent_sequence"`
	ObservedParentRevision    uint64                         `json:"observed_parent_revision"`
	ObservedParentHead        string                         `json:"observed_parent_head"`
	ObservedParentUpdatedAt   time.Time                      `json:"observed_parent_updated_at"`
	PreparedAt                time.Time                      `json:"prepared_at"`
	ExpiresAt                 time.Time                      `json:"expires_at"`
	RosterDigest              string                         `json:"roster_digest"`
	NativeCoordinateDigest    string                         `json:"native_coordinate_digest"`
	ChildPhysicalScopeDigest  string                         `json:"child_physical_scope_digest"`
	MaxModelRequests          uint64                         `json:"max_model_requests"`
	SharedOutputMandateDigest string                         `json:"shared_output_mandate_digest,omitempty"`
	DeclarationSequence       uint64                         `json:"declaration_sequence"`
	DeclarationEventHash      string                         `json:"declaration_event_hash"`
	DeclaredAt                time.Time                      `json:"declared_at"`
	IssueSequence             uint64                         `json:"issue_sequence"`
	IssueEventHash            string                         `json:"issue_event_hash"`
	IssuedAt                  time.Time                      `json:"issued_at"`
	BindSequence              uint64                         `json:"bind_sequence"`
	BindEventHash             string                         `json:"bind_event_hash"`
	BoundAt                   time.Time                      `json:"bound_at"`
	ScopePinDigest            string                         `json:"scope_pin_digest"`
	Grant                     GoalDAGPermissionScopedGrantV1 `json:"grant"`
	LiteralPath               string                         `json:"literal_path"`
	LiteralMode               string                         `json:"literal_mode"`
	InitialPreimage           string                         `json:"initial_preimage"`
	MaxFootprintBytes         uint64                         `json:"max_footprint_bytes"`
}

// These six closed shapes reproduce the original capability commitments
// exactly. The domain remains stdlib-only: no dependency on a capability or
// internal canonical JSON package and no general-purpose fingerprint API.
type nativeSelectedClaimCommitmentV1 struct {
	MandateDigest, GraphDigest, NodeDigest string
	TaskID                                 string
	Sequence                               uint64
	At                                     time.Time
}
type nativeSelectedClaimEventCommitmentV1 struct {
	Sequence     uint64    `json:"sequence"`
	PreviousHash string    `json:"previous_hash"`
	Kind         string    `json:"kind"`
	TaskID       string    `json:"task_id"`
	NodeDigest   string    `json:"node_digest"`
	ClaimDigest  string    `json:"claim_digest"`
	At           time.Time `json:"at"`
	EventHash    string    `json:"event_hash"`
}
type nativeSelectedSubjectV1 struct {
	WorkspaceHash      string `json:"workspace_hash"`
	TaskID             string `json:"task_id"`
	TaskRevision       uint64 `json:"task_revision"`
	SessionID          string `json:"session_id"`
	RunID              string `json:"run_id"`
	Role               string `json:"role"`
	ConfigFingerprint  string `json:"config_fingerprint"`
	ToolManifestDigest string `json:"tool_manifest_digest"`
}
type nativeSelectedCoordinateCommitmentV1 struct {
	Subject                                                              nativeSelectedSubjectV1
	CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
	MaxModelRequests                                                     uint64
}
type nativeSelectedSelectionCommitmentV1 struct {
	Mode                                                                                                     string
	ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
}
type nativeSelectedScopeAnchorCommitmentV1 struct {
	ParentMandate, Graph, GraphApprovalReceipt, ParentScope, Roster string
	GoalID                                                          string
	GoalRevision                                                    uint64
}
type nativeSelectedScopeKeyCommitmentV1 struct{ Owner, Kind, ID string }
type nativeSelectedCommitmentV1 interface {
	nativeSelectedClaimCommitmentV1 | nativeSelectedClaimEventCommitmentV1 |
		nativeSelectedCoordinateCommitmentV1 | nativeSelectedSelectionCommitmentV1 |
		nativeSelectedScopeAnchorCommitmentV1 | nativeSelectedScopeKeyCommitmentV1 |
		nativeWindowClaimCommitmentV2 | nativeWindowClaimEventCommitmentV2 | nativeWindowMemberSelectionCommitmentV2 | nativeWindowScopeAnchorCommitmentV2
}

// The closed input shapes contain only strings, uint64, UTC timestamps and
// fixed nested subject fields. They cannot contain floats or arbitrary raw
// JSON. Reuse the existing strict domain parser for duplicate/trailing input
// and sorted keys, then preserve original non-HTML-escaped canonical bytes
// (without converting integers through float64).
func nativeSelectedCommitmentFingerprintV1[T nativeSelectedCommitmentV1](prefix string, value T) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	normalized, err := nativeGoalDAGStrictJSONV1(raw)
	if err != nil {
		return "", err
	}
	dec := json.NewDecoder(bytes.NewReader(normalized))
	dec.UseNumber()
	var object map[string]any
	if err = dec.Decode(&object); err != nil {
		return "", err
	}
	if object == nil {
		return "", ErrGoalDAGPermissionAdmissionV1
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err = enc.Encode(object); err != nil {
		return "", err
	}
	canonical := buf.Bytes()
	if len(canonical) == 0 || canonical[len(canonical)-1] != 0x0a {
		return "", ErrGoalDAGPermissionAdmissionV1
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte(prefix+"\x00"), canonical[:len(canonical)-1]...))), nil
}
func (n GoalDAGNativeSelectedScopeV1) claimDigest(r GoalDAGPermissionRouteV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.native-parent-capacity-claim.v1", nativeSelectedClaimCommitmentV1{r.ParentMandateDigest, r.GraphDigest, r.NodeDigest, r.TaskID, n.ClaimSequence, n.ClaimedAt})
}
func (n GoalDAGNativeSelectedScopeV1) claimEventHash(r GoalDAGPermissionRouteV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.native-parent-capacity-event.v1", nativeSelectedClaimEventCommitmentV1{n.ClaimSequence, n.ClaimPreviousHash, "claim", r.TaskID, r.NodeDigest, r.ClaimDigest, n.ClaimedAt, ""})
}
func (n GoalDAGNativeSelectedScopeV1) coordinateDigest(r GoalDAGPermissionRouteV1) (string, error) {
	subject := nativeSelectedSubjectV1{r.WorkspaceHash, r.TaskID, r.TaskRevision, r.SessionID, string(r.WorkerRunID), "worker", r.ConfigFingerprint, r.ToolManifestDigest}
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.parent-native-coordinate.v1", nativeSelectedCoordinateCommitmentV1{subject, r.WorkerCreationEventID, r.NodeDigest, n.ChildPhysicalScopeDigest, r.ReviewedPlanDigest, n.MaxModelRequests})
}
func (n GoalDAGNativeSelectedScopeV1) selectionDigest(r GoalDAGPermissionRouteV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.native-selected-claim.v1", nativeSelectedSelectionCommitmentV1{n.SelectedMode, r.ParentMandateDigest, n.ObservedParentHead, r.ClaimDigest, n.ClaimEventHash, r.GraphDigest, r.NodeDigest, n.RosterDigest, n.NativeCoordinateDigest, n.Grant.GrantDigest, n.SharedOutputMandateDigest})
}
func (n GoalDAGNativeSelectedScopeV1) scopeAnchor(r GoalDAGPermissionRouteV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold.goal-dag.parent-native-static-scope-anchor.v1", nativeSelectedScopeAnchorCommitmentV1{r.ParentMandateDigest, r.GraphDigest, r.ParentApprovalReceiptDigest, r.ParentScopeDigest, n.RosterDigest, r.GoalID, r.GoalRevision})
}
func (n GoalDAGNativeSelectedScopeV1) scopeKey(r GoalDAGPermissionRouteV1) (string, error) {
	return nativeSelectedCommitmentFingerprintV1("yifold-scoped-permission-owner-scope-v1", nativeSelectedScopeKeyCommitmentV1{r.OwnerScopeDigest, "goal", r.GoalID})
}
func (n GoalDAGNativeSelectedScopeV1) validateFor(r GoalDAGPermissionRouteV1) error {
	if n.windowBirthMarkedV2() {
		if n.WindowV2 == nil {
			return ErrGoalDAGPermissionAdmissionV1
		}
		return n.WindowV2.validateForV2(r, n)
	}
	if n.Version != 1 || r.ParentMandateDigest == "" || r.ParentMandateDigest != r.ParentGrantDigest || !oneOf(r.Mode, GoalDAGPermissionSmartV1, GoalDAGPermissionAutonomousV1) || r.Execution != GoalDAGPermissionPatchV1 || r.TaskRevision < 3 || r.TaskID == r.GoalID || n.MaxModelRequests == 0 || n.MaxModelRequests >= 1<<53 || n.ChildPhysicalScopeDigest == r.ParentScopeDigest || n.Grant.Validate() != nil {
		return ErrGoalDAGPermissionAdmissionV1
	}
	minClaim := uint64(4)
	switch n.SelectedMode {
	case GoalDAGNativeSelectedScopeOnlyV1:
		if n.SharedOutputMandateDigest != "" || !n.ExpiresAt.Equal(n.Grant.ExpiresAt) {
			return ErrGoalDAGPermissionAdmissionV1
		}
	case GoalDAGNativeSelectedScopeCombinedV1:
		minClaim = 6
		if !boundedApprovalDigestV1(n.SharedOutputMandateDigest) || n.SharedOutputMandateDigest == n.Grant.GrantDigest {
			return ErrGoalDAGPermissionAdmissionV1
		}
	default:
		return ErrGoalDAGPermissionAdmissionV1
	}
	if n.DeclarationSequence != 1 || n.IssueSequence != 2 || n.BindSequence != 3 || n.ClaimSequence < minClaim || n.ObservedParentSequence < n.ClaimSequence || n.ObservedParentSequence > 256 || r.GoalRevision >= uint64(1<<53-1)-n.ObservedParentSequence || n.ObservedParentRevision != r.GoalRevision+1+n.ObservedParentSequence || (n.ObservedParentSequence == n.ClaimSequence) != (n.ObservedParentHead == n.ClaimEventHash) || n.SelectedMode == GoalDAGNativeSelectedScopeOnlyV1 && n.ClaimSequence == 4 && n.ClaimPreviousHash != n.BindEventHash {
		return ErrGoalDAGPermissionAdmissionV1
	}
	for _, d := range []string{n.SelectionDigest, n.ClaimPreviousHash, n.ClaimEventHash, n.ObservedParentHead, n.RosterDigest, n.NativeCoordinateDigest, n.ChildPhysicalScopeDigest, n.DeclarationEventHash, n.IssueEventHash, n.BindEventHash, n.ScopePinDigest} {
		if !boundedApprovalDigestV1(d) {
			return ErrGoalDAGPermissionAdmissionV1
		}
	}
	seen := map[string]bool{r.ParentMandateDigest: true}
	for _, d := range []string{n.DeclarationEventHash, n.IssueEventHash, n.BindEventHash, n.ClaimEventHash} {
		if seen[d] {
			return ErrGoalDAGPermissionAdmissionV1
		}
		seen[d] = true
	}
	g := n.Grant
	if g.OwnerScopeDigest != r.OwnerScopeDigest || g.PrincipalDigest != r.PrincipalDigest || g.ConsentProofDigest == r.ParentApprovalReceiptDigest || g.ApprovedAt.Before(r.ParentAcceptedAt) || g.ExpiresAt.After(r.ParentExpiresAt) || n.ExpiresAt.After(g.ExpiresAt) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	// A roster declaration may precede the separately reviewed scope. Both
	// graph and scope approval must precede issue; no order is invented between
	// declaration and explicit scope consent.
	if !nativeGoalDAGTimeV1(n.DeclaredAt) || n.DeclaredAt.Before(r.ParentAcceptedAt) || n.IssuedAt.Before(n.DeclaredAt) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	last := g.ApprovedAt
	for _, at := range []time.Time{n.IssuedAt, n.BoundAt, n.ClaimedAt, n.ObservedParentUpdatedAt, n.PreparedAt, n.ExpiresAt} {
		if !nativeGoalDAGTimeV1(at) || at.Before(last) {
			return ErrGoalDAGPermissionAdmissionV1
		}
		last = at
	}
	if !n.ExpiresAt.After(n.PreparedAt) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	for _, v := range []struct {
		want string
		fn   func(GoalDAGPermissionRouteV1) (string, error)
	}{{r.ClaimDigest, n.claimDigest}, {n.ClaimEventHash, n.claimEventHash}, {n.NativeCoordinateDigest, n.coordinateDigest}, {n.SelectionDigest, n.selectionDigest}, {g.ScopeAnchorDigest, n.scopeAnchor}, {g.ScopeKeyDigest, n.scopeKey}} {
		d, e := v.fn(r)
		if e != nil || d != v.want {
			return ErrGoalDAGPermissionAdmissionV1
		}
	}
	if !utf8.ValidString(n.LiteralPath) || !scopedApprovalPathV1(n.LiteralPath) || containsNativeScopeControlV1(n.LiteralPath) || n.MaxFootprintBytes == 0 || n.MaxFootprintBytes > 64<<20 || !(n.LiteralMode == "create" && n.InitialPreimage == "absent" || n.LiteralMode == "update" && boundedApprovalDigestV1(n.InitialPreimage)) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	return nil
}
func containsNativeScopeControlV1(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
func (n GoalDAGNativeSelectedScopeV1) matchesCreatedAt(at time.Time, maxRequests uint64) bool {
	if n.windowBirthMarkedV2() {
		return n.WindowV2 != nil && n.WindowV2.matchesCreatedAtV2(n, at, maxRequests)
	}
	return !at.Before(n.PreparedAt) && at.Before(n.ExpiresAt) && n.Grant.ApprovedAt.Before(at) && maxRequests == n.MaxModelRequests
}
func (r GoalDAGPermissionRouteV1) nativeSelectedActiveAtV1(at time.Time) bool {
	return r.NativeSelectedScope == nil || at.Before(r.NativeSelectedScope.ExpiresAt)
}
func (n GoalDAGNativeSelectedScopeV1) permitsLiteral(p ScopedApprovalAttemptedPayloadV1) bool {
	return !n.windowBirthMarkedV2() && p.PatchPath == n.LiteralPath && p.PatchBefore == n.InitialPreimage && p.PatchBytes > 0 && p.PatchBytes <= n.MaxFootprintBytes
}

// The paired original first Worker admission retains the exact pre-existing
// scope genesis and reviewed current parent head. No rolling/adopted scope is
// allowed at birth. A later original Reviewer has its own budget-only record.
type GoalDAGNativeSelectedScopeAdmissionV1 struct {
	WindowV2            *GoalDAGNativeWindowScopeAdmissionV2 `json:"window_v2,omitempty"`
	Version             uint32                               `json:"version"`
	SelectionDigest     string                               `json:"selection_digest"`
	ParentSequence      uint64                               `json:"parent_sequence"`
	ParentRevision      uint64                               `json:"parent_revision"`
	ParentHead          string                               `json:"parent_head"`
	ScopePinDigest      string                               `json:"scope_pin_digest"`
	GrantDigest         string                               `json:"grant_digest"`
	GenesisHeadSequence uint64                               `json:"genesis_head_sequence"`
	GenesisHeadHash     string                               `json:"genesis_head_hash"`
}

func (a GoalDAGNativeSelectedScopeAdmissionV1) validate() error {
	if a.Version == 2 || a.WindowV2 != nil {
		return a.validateWindowV2()
	}
	if a.Version != 1 || a.ParentSequence < 4 || a.ParentSequence > 256 || a.ParentRevision <= a.ParentSequence || a.ParentRevision >= 1<<53 || a.GenesisHeadSequence != 0 || a.GenesisHeadHash != a.GrantDigest {
		return ErrGoalDAGPermissionAdmissionV1
	}
	for _, d := range []string{a.SelectionDigest, a.ParentHead, a.ScopePinDigest, a.GrantDigest, a.GenesisHeadHash} {
		if !boundedApprovalDigestV1(d) {
			return ErrGoalDAGPermissionAdmissionV1
		}
	}
	return nil
}
func (a GoalDAGNativeSelectedScopeAdmissionV1) matches(n GoalDAGNativeSelectedScopeV1, g *GoalDAGPermissionScopedGrantV1, createdAt, startedAt time.Time) bool {
	if n.windowBirthMarkedV2() || a.Version == 2 || a.WindowV2 != nil {
		return a.matchesWindowV2(n, g, createdAt, startedAt)
	}
	return a.validate() == nil && g != nil && *g == n.Grant && a.SelectionDigest == n.SelectionDigest && a.ParentSequence == n.ObservedParentSequence && a.ParentRevision == n.ObservedParentRevision && a.ParentHead == n.ObservedParentHead && a.ScopePinDigest == n.ScopePinDigest && a.GrantDigest == n.Grant.GrantDigest && a.GenesisHeadHash == n.Grant.GenesisHeadHash && n.Grant.ApprovedAt.Before(createdAt) && !createdAt.Before(n.PreparedAt) && !startedAt.Before(createdAt) && startedAt.Before(n.ExpiresAt)
}
func (n GoalDAGNativeSelectedScopeV1) matchesShared(r GoalDAGSharedOutputRouteV1) bool {
	return n.SelectedMode == GoalDAGNativeSelectedScopeCombinedV1 && r.SelectedMode == GoalDAGSharedOutputCombinedModeV1 && r.Role == GoalDAGSharedOutputWorkerRoleV1 && r.SelectionDigest == n.SelectionDigest && r.ClaimSequence == n.ClaimSequence && r.ClaimEventHash == n.ClaimEventHash && r.ObservedParentSequence == n.ObservedParentSequence && r.ObservedParentRevision == n.ObservedParentRevision && r.ObservedParentHead == n.ObservedParentHead && r.RosterDigest == n.RosterDigest && r.NativeCoordinateDigest == n.NativeCoordinateDigest && r.AnchorWorkerCoordinateDigest == n.NativeCoordinateDigest && r.ChildPhysicalScopeDigest == n.ChildPhysicalScopeDigest && r.MaxModelRequests == n.MaxModelRequests && r.ScopedGrantDigest == n.Grant.GrantDigest && r.SharedOutputMandateDigest == n.SharedOutputMandateDigest && r.SharedOutputPinDigest != n.ScopePinDigest && r.SharedOutputReviewDigest != n.Grant.ReviewDigest && r.PreparedAt.Equal(n.PreparedAt) && r.ExpiresAt.Equal(n.ExpiresAt)
}
