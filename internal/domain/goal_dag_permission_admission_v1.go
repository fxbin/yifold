// Original native Goal DAG permission-mode facts. This is not a grant issuer,
// a cold capability token, or an inference from a missing ledger.
package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	GoalDAGPermissionRouteFieldV1     = "goal_dag_permission_route_v1"
	GoalDAGPermissionAdmissionFieldV1 = "goal_dag_permission_admission_v1"
	GoalDAGPermissionReviewV1         = "review"
	GoalDAGPermissionSmartV1          = "smart"
	GoalDAGPermissionAutonomousV1     = "autonomous"
	GoalDAGPermissionManualV1         = "manual_review"
	GoalDAGPermissionConsentOnlyV1    = "scoped_consent_only"
	GoalDAGPermissionPatchV1          = "scoped_patch"
)

var ErrGoalDAGPermissionAdmissionV1 = errors.New("original goal DAG permission admission unproved")
var nativeGoalDAGRunIDV1 = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var nativeGoalDAGCreationIDV1 = regexp.MustCompile(`^evt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// GoalDAGPermissionRouteV1 freezes the selected route and exact preexisting
// parent review facts at the original RunCreated. The parent graph receipt is
// not scope-mode consent. A scoped route additionally needs seq2 grant facts.
type GoalDAGPermissionRouteV1 struct {
	Version                     uint32                        `json:"version"`
	Mode                        string                        `json:"mode"`
	Execution                   string                        `json:"execution"`
	GoalID                      string                        `json:"goal_id"`
	GoalRevision                uint64                        `json:"goal_revision"`
	ParentScopeDigest           string                        `json:"parent_scope_digest"`
	ParentTaskDigest            string                        `json:"parent_task_digest"`
	AcceptanceDigest            string                        `json:"acceptance_digest"`
	GraphDigest                 string                        `json:"graph_digest"`
	ParentGrantDigest           string                        `json:"parent_grant_digest"`
	ParentApprovalReceiptDigest string                        `json:"parent_approval_receipt_digest"`
	ParentMandateDigest         string                        `json:"parent_mandate_digest,omitempty"`
	ParentAcceptedAt            time.Time                     `json:"parent_accepted_at"`
	ParentExpiresAt             time.Time                     `json:"parent_expires_at"`
	NodeDigest                  string                        `json:"node_digest"`
	ClaimDigest                 string                        `json:"claim_digest"`
	AttachedTaskDigest          string                        `json:"attached_task_digest"`
	ReviewedPlanDigest          string                        `json:"reviewed_plan_digest"`
	WorkflowID                  string                        `json:"workflow_id"`
	WorkflowCreatedHash         string                        `json:"workflow_created_hash"`
	WorkerStartedHash           string                        `json:"worker_started_hash"`
	TaskID                      string                        `json:"task_id"`
	TaskRevision                uint64                        `json:"task_revision"`
	WorkerRunID                 RunID                         `json:"worker_run_id"`
	WorkerCreationEventID       string                        `json:"worker_creation_event_id"`
	SessionID                   string                        `json:"session_id"`
	WorkspaceHash               string                        `json:"workspace_hash"`
	ConfigFingerprint           string                        `json:"config_fingerprint"`
	ToolManifestDigest          string                        `json:"tool_manifest_digest"`
	OwnerScopeDigest            string                        `json:"owner_scope_digest"`
	PrincipalDigest             string                        `json:"principal_digest"`
	NativeSelectedScope         *GoalDAGNativeSelectedScopeV1 `json:"native_selected_scope,omitempty"`
}

func nativeGoalDAGTimeV1(t time.Time) bool { return !t.IsZero() && t.Location() == time.UTC }
func (r GoalDAGPermissionRouteV1) Validate() error {
	if r.Version != 1 || !scopedApprovalIDV1(r.GoalID) || r.GoalRevision == 0 || r.GoalRevision >= 1<<53 || !scopedApprovalIDV1(r.TaskID) || r.TaskRevision == 0 || r.TaskRevision >= 1<<53 || !nativeGoalDAGRunIDV1.MatchString(string(r.WorkerRunID)) || !nativeGoalDAGCreationIDV1.MatchString(r.WorkerCreationEventID) || !scopedApprovalIDV1(r.SessionID) || !nativeGoalDAGTimeV1(r.ParentAcceptedAt) || !nativeGoalDAGTimeV1(r.ParentExpiresAt) || (!r.ParentExpiresAt.After(r.ParentAcceptedAt) || r.ParentExpiresAt.Sub(r.ParentAcceptedAt) > 24*time.Hour) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	if (r.Mode == GoalDAGPermissionReviewV1 && r.Execution != GoalDAGPermissionManualV1) || ((r.Mode == GoalDAGPermissionSmartV1 || r.Mode == GoalDAGPermissionAutonomousV1) && !oneOf(r.Execution, GoalDAGPermissionConsentOnlyV1, GoalDAGPermissionPatchV1)) || !oneOf(r.Mode, GoalDAGPermissionReviewV1, GoalDAGPermissionSmartV1, GoalDAGPermissionAutonomousV1) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	for _, d := range []string{r.ParentScopeDigest, r.ParentTaskDigest, r.AcceptanceDigest, r.GraphDigest, r.ParentGrantDigest, r.ParentApprovalReceiptDigest, r.NodeDigest, r.ClaimDigest, r.AttachedTaskDigest, r.ReviewedPlanDigest, r.WorkflowCreatedHash, r.WorkerStartedHash, r.WorkspaceHash, r.ConfigFingerprint, r.ToolManifestDigest, r.OwnerScopeDigest, r.PrincipalDigest} {
		if !boundedApprovalDigestV1(d) {
			return ErrGoalDAGPermissionAdmissionV1
		}
	}
	if (r.ParentMandateDigest != "" && !boundedApprovalDigestV1(r.ParentMandateDigest)) || r.WorkflowID != "wf_goal_dag_claim_v1_"+strings.TrimPrefix(r.ClaimDigest, "sha256:") || r.WorkflowCreatedHash == r.WorkerStartedHash {
		return ErrGoalDAGPermissionAdmissionV1
	}
	if r.NativeSelectedScope != nil {
		return r.NativeSelectedScope.validateFor(r)
	}
	return nil
}
func nativeGoalDAGPermissionDigestV1(prefix string, v any) (string, error) {
	raw, e := json.Marshal(v)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte(prefix+"\x00"), raw...))), nil
}
func (r GoalDAGPermissionRouteV1) Digest() (string, error) {
	if e := r.Validate(); e != nil {
		return "", e
	}
	return nativeGoalDAGPermissionDigestV1("yifold-goal-dag-original-permission-route-v1", r)
}
func (r GoalDAGPermissionRouteV1) IsManualReview() bool {
	return r.Validate() == nil && r.Mode == GoalDAGPermissionReviewV1 && r.Execution == GoalDAGPermissionManualV1
}

// Scoped facts are bound to the real native user's durable original grant.
// No digest here is itself an authentication or a reconstructed live owner.
type GoalDAGPermissionScopedGrantV1 struct {
	GrantID             string    `json:"grant_id"`
	ScopeKeyDigest      string    `json:"scope_key_digest"`
	GrantDigest         string    `json:"grant_digest"`
	ReviewDigest        string    `json:"review_digest"`
	ScopeAnchorDigest   string    `json:"scope_anchor_digest"`
	ConsentID           string    `json:"consent_id"`
	ConsentProofDigest  string    `json:"consent_proof_digest"`
	OwnerScopeDigest    string    `json:"owner_scope_digest"`
	PrincipalDigest     string    `json:"principal_digest"`
	GenesisHeadSequence uint64    `json:"genesis_head_sequence"`
	GenesisHeadHash     string    `json:"genesis_head_hash"`
	ApprovedAt          time.Time `json:"approved_at"`
	ExpiresAt           time.Time `json:"expires_at"`
}

func (g GoalDAGPermissionScopedGrantV1) Validate() error {
	if !boundedApprovalIdentifierV1(g.GrantID, "grant_") || !boundedApprovalIdentifierV1(g.ConsentID, "consent_") || g.GenesisHeadSequence != 0 || g.GenesisHeadHash != g.GrantDigest || !nativeGoalDAGTimeV1(g.ApprovedAt) || !nativeGoalDAGTimeV1(g.ExpiresAt) || !g.ExpiresAt.After(g.ApprovedAt) || g.ExpiresAt.Sub(g.ApprovedAt) > 24*time.Hour {
		return ErrGoalDAGPermissionAdmissionV1
	}
	for _, d := range []string{g.ScopeKeyDigest, g.GrantDigest, g.ReviewDigest, g.ScopeAnchorDigest, g.ConsentProofDigest, g.OwnerScopeDigest, g.PrincipalDigest, g.GenesisHeadHash} {
		if !boundedApprovalDigestV1(d) {
			return ErrGoalDAGPermissionAdmissionV1
		}
	}
	return nil
}

type GoalDAGPermissionAdmissionV1 struct {
	Version             uint32                                 `json:"version"`
	RouteDigest         string                                 `json:"route_digest"`
	CreationSequence    uint64                                 `json:"creation_sequence"`
	CreationEventHash   string                                 `json:"creation_event_hash"`
	ScopedGrant         *GoalDAGPermissionScopedGrantV1        `json:"scoped_grant,omitempty"`
	NativeSelectedScope *GoalDAGNativeSelectedScopeAdmissionV1 `json:"native_selected_scope,omitempty"`
}

func (a GoalDAGPermissionAdmissionV1) Validate() error {
	if a.Version != 1 || a.CreationSequence != 1 || !boundedApprovalDigestV1(a.RouteDigest) || !boundedApprovalDigestV1(a.CreationEventHash) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	if a.NativeSelectedScope != nil {
		if a.ScopedGrant == nil || a.NativeSelectedScope.validate() != nil {
			return ErrGoalDAGPermissionAdmissionV1
		}
	}
	if a.ScopedGrant != nil {
		return a.ScopedGrant.Validate()
	}
	return nil
}
func (a GoalDAGPermissionAdmissionV1) Digest() (string, error) {
	if e := a.Validate(); e != nil {
		return "", e
	}
	return nativeGoalDAGPermissionDigestV1("yifold-goal-dag-original-permission-admission-v1", a)
}
func (a GoalDAGPermissionAdmissionV1) Matches(r GoalDAGPermissionRouteV1, createdHash string, createdAt, startedAt time.Time) bool {
	d, e := r.Digest()
	if e != nil || a.Validate() != nil || a.RouteDigest != d || a.CreationEventHash != "sha256:"+createdHash || createdAt.Before(r.ParentAcceptedAt) || startedAt.Before(createdAt) || !startedAt.Before(r.ParentExpiresAt) {
		return false
	}
	if r.NativeSelectedScope != nil {
		return a.NativeSelectedScope != nil && a.NativeSelectedScope.matches(*r.NativeSelectedScope, a.ScopedGrant, createdAt, startedAt)
	}
	if a.NativeSelectedScope != nil {
		return false
	}
	if r.IsManualReview() {
		return a.ScopedGrant == nil
	}
	g := a.ScopedGrant
	return g != nil && g.OwnerScopeDigest == r.OwnerScopeDigest && g.PrincipalDigest == r.PrincipalDigest && !g.ApprovedAt.Before(createdAt) && !startedAt.Before(g.ApprovedAt) && startedAt.Before(g.ExpiresAt) && !g.ExpiresAt.After(r.ParentExpiresAt)
}
func (a GoalDAGPermissionAdmissionV1) permitsAttempt(r GoalDAGPermissionRouteV1, p ScopedApprovalAttemptedPayloadV1) bool {
	g := a.ScopedGrant
	return (r.NativeSelectedScope == nil || r.NativeSelectedScope.permitsLiteral(p)) && r.Execution == GoalDAGPermissionPatchV1 && g != nil && p.GrantDigest == g.GrantDigest && p.ReviewDigest == g.ReviewDigest && p.OwnerScopeDigest == g.OwnerScopeDigest && p.ConsentProofDigest == g.ConsentProofDigest && p.ScopeKind == "goal" && p.ScopeID == r.GoalID && p.ScopeRevision == r.GoalRevision && p.ScopeAnchorDigest == g.ScopeAnchorDigest && p.TaskID == r.TaskID && p.TaskRevision == r.TaskRevision && p.SessionID == r.SessionID && p.Role == "worker" && p.ToolManifestDigest == r.ToolManifestDigest && p.ConfigFingerprint == r.ConfigFingerprint && p.GrantExpiresAt.Equal(g.ExpiresAt)
}

// Strict JSON for marked payloads only. Detect decoded duplicate names before
// normalization; exact typed roundtrip rejects absent required fields, null,
// case aliases and extras while allowing ordinary member order/whitespace.
func nativeGoalDAGStrictJSONV1(raw []byte) ([]byte, error) {
	if !utf8.Valid(raw) {
		return nil, ErrGoalDAGPermissionAdmissionV1
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		if depth > 64 {
			return nil, ErrGoalDAGPermissionAdmissionV1
		}
		tok, e := d.Token()
		if e != nil {
			return nil, e
		}
		switch tok {
		case json.Delim('{'):
			m := map[string]any{}
			for d.More() {
				k, e := d.Token()
				n, ok := k.(string)
				if e != nil || !ok {
					return nil, ErrGoalDAGPermissionAdmissionV1
				}
				if _, exists := m[n]; exists {
					return nil, ErrGoalDAGPermissionAdmissionV1
				}
				v, e := read(depth + 1)
				if e != nil {
					return nil, e
				}
				m[n] = v
			}
			end, e := d.Token()
			if e != nil || end != json.Delim('}') {
				return nil, ErrGoalDAGPermissionAdmissionV1
			}
			return m, nil
		case json.Delim('['):
			a := []any{}
			for d.More() {
				v, e := read(depth + 1)
				if e != nil {
					return nil, e
				}
				a = append(a, v)
			}
			end, e := d.Token()
			if e != nil || end != json.Delim(']') {
				return nil, ErrGoalDAGPermissionAdmissionV1
			}
			return a, nil
		default:
			return tok, nil
		}
	}
	v, e := read(0)
	if e != nil {
		return nil, e
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, ErrGoalDAGPermissionAdmissionV1
	}
	return json.Marshal(v)
}
func nativeGoalDAGExactDecodeV1(raw json.RawMessage, out any) error {
	if len(raw) == 0 || len(raw) > 16<<10 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	canonical, e := nativeGoalDAGStrictJSONV1(raw)
	if e != nil || json.Unmarshal(raw, out) != nil {
		return ErrGoalDAGPermissionAdmissionV1
	}
	typed, e := json.Marshal(out)
	if e != nil {
		return ErrGoalDAGPermissionAdmissionV1
	}
	normalized, e := nativeGoalDAGStrictJSONV1(typed)
	if e != nil || !bytes.Equal(canonical, normalized) {
		return ErrGoalDAGPermissionAdmissionV1
	}
	return nil
}
func decodeGoalDAGPermissionRouteV1(raw json.RawMessage) (GoalDAGPermissionRouteV1, error) {
	var r GoalDAGPermissionRouteV1
	if nativeGoalDAGExactDecodeV1(raw, &r) != nil || r.Validate() != nil {
		return GoalDAGPermissionRouteV1{}, ErrGoalDAGPermissionAdmissionV1
	}
	return r, nil
}
func decodeGoalDAGPermissionAdmissionV1(raw json.RawMessage) (GoalDAGPermissionAdmissionV1, error) {
	var a GoalDAGPermissionAdmissionV1
	if nativeGoalDAGExactDecodeV1(raw, &a) != nil || a.Validate() != nil {
		return GoalDAGPermissionAdmissionV1{}, ErrGoalDAGPermissionAdmissionV1
	}
	return a, nil
}
func validateNativeGoalDAGPermissionPayloadV1(typ EventType, raw json.RawMessage) error {
	if typ != EventRunCreated && typ != EventRunStarted {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	} // normal historical validator reports malformed outer payload
	key := GoalDAGPermissionRouteFieldV1
	if typ == EventRunStarted {
		key = GoalDAGPermissionAdmissionFieldV1
	}
	inner, ok := obj[key]
	if !ok {
		return nil
	}
	if _, e := nativeGoalDAGStrictJSONV1(raw); e != nil {
		return ErrGoalDAGPermissionAdmissionV1
	}
	if typ == EventRunCreated {
		_, e := decodeGoalDAGPermissionRouteV1(inner)
		return e
	}
	_, e := decodeGoalDAGPermissionAdmissionV1(inner)
	return e
}

// GoalDAGPermissionFactsV1 supplies factual paired evidence for App's cold
// source matching. An unmarked run is never affirmative legacy authority.
func (p RunProjection) GoalDAGPermissionFactsV1() (GoalDAGPermissionRouteV1, GoalDAGPermissionAdmissionV1, bool) {
	r, a := p.goalDAGPermissionRouteV1, p.goalDAGPermissionAdmissionV1
	if r.NativeSelectedScope != nil {
		n := *r.NativeSelectedScope
		if n.WindowV2 != nil {
			w := *n.WindowV2
			n.WindowV2 = &w
		}
		r.NativeSelectedScope = &n
	}
	if a.NativeSelectedScope != nil {
		n := *a.NativeSelectedScope
		if n.WindowV2 != nil {
			w := *n.WindowV2
			n.WindowV2 = &w
		}
		a.NativeSelectedScope = &n
	}
	if a.ScopedGrant != nil {
		g := *a.ScopedGrant
		a.ScopedGrant = &g
	}
	return r, a, r.Version == 1 && a.Version == 1
}
