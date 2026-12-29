package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"
	"time"
)

const ScopedApprovalSourceV1 = "scoped-user-grant"
const ScopedApprovalRuleV1 = "approved_scoped_once_v1"

var ErrScopedApprovalUnresolvedV1 = errors.New("scoped approval attempt unresolved; original operation held")

// ScopedApprovalAttemptedPayloadV1 锚定原 Ask 及拟消费范围；先于独立授权账本消费。
// 声明仅为审计事实，不能认证原操作者，亦不能据此恢复活体权限。
type ScopedApprovalAttemptedPayloadV1 struct {
	AuthorizationSource    string    `json:"authorization_source"`
	GrantDigest            string    `json:"grant_digest"`
	ReviewDigest           string    `json:"review_digest"`
	OwnerScopeDigest       string    `json:"owner_scope_digest"`
	ConsentProofDigest     string    `json:"consent_proof_digest"`
	ExecutionBindingDigest string    `json:"execution_binding_digest"`
	ScopeKind              string    `json:"scope_kind"`
	ScopeID                string    `json:"scope_id"`
	ScopeRevision          uint64    `json:"scope_revision"`
	ScopeAnchorDigest      string    `json:"scope_anchor_digest"`
	TaskID                 string    `json:"task_id"`
	TaskRevision           uint64    `json:"task_revision"`
	SessionID              string    `json:"session_id"`
	Role                   string    `json:"role"`
	ToolManifestDigest     string    `json:"tool_manifest_digest"`
	ConfigFingerprint      string    `json:"config_fingerprint"`
	AskSequence            uint64    `json:"ask_sequence"`
	AskEventHash           string    `json:"ask_event_hash"`
	Fingerprint            string    `json:"fingerprint"`
	ArgumentsDigest        string    `json:"arguments_digest"`
	ArgumentsBytes         uint64    `json:"arguments_bytes"`
	Tool                   string    `json:"tool"`
	PatchPath              string    `json:"patch_path"`
	PatchBefore            string    `json:"patch_before"`
	PatchAfter             string    `json:"patch_after"`
	PatchBytes             uint64    `json:"patch_bytes"`
	GrantExpiresAt         time.Time `json:"grant_expires_at"`
}

func scopedApprovalIDV1(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
func scopedApprovalPathV1(s string) bool {
	if len(s) == 0 || len(s) > 512 || path.IsAbs(s) || path.Clean(s) != s || strings.ContainsAny(s, "\\:\x00\r\n\t") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part {
			return false
		}
	}
	return true
}
func (p ScopedApprovalAttemptedPayloadV1) Validate() error {
	if p.AuthorizationSource != ScopedApprovalSourceV1 || (p.ScopeKind != "project" && p.ScopeKind != "goal" && p.ScopeKind != "session") || !scopedApprovalIDV1(p.ScopeID) || p.ScopeRevision == 0 || !scopedApprovalIDV1(p.TaskID) || p.TaskRevision == 0 || !scopedApprovalIDV1(p.SessionID) || (p.ScopeKind == "session" && p.ScopeID != p.SessionID) || (p.Role != "worker" && p.Role != "standalone") || p.AskSequence == 0 || p.AskSequence >= 1<<53-1 || p.ArgumentsBytes == 0 || p.ArgumentsBytes > 1<<20 || p.Tool != "apply_patch" || !scopedApprovalPathV1(p.PatchPath) || (p.PatchBefore != "absent" && !boundedApprovalDigestV1(p.PatchBefore)) || p.PatchBytes == 0 || p.PatchBytes > 64<<20 || p.GrantExpiresAt.IsZero() || p.GrantExpiresAt.Location() != time.UTC {
		return ErrScopedApprovalUnresolvedV1
	}
	for _, d := range []string{p.GrantDigest, p.ReviewDigest, p.OwnerScopeDigest, p.ConsentProofDigest, p.ExecutionBindingDigest, p.ScopeAnchorDigest, p.ToolManifestDigest, p.ConfigFingerprint, p.AskEventHash, p.Fingerprint, p.ArgumentsDigest, p.PatchAfter} {
		if !boundedApprovalDigestV1(d) {
			return ErrScopedApprovalUnresolvedV1
		}
	}
	return nil
}

// ScopedApprovalGrantedPayloadV1 记录独立账本已消耗原尝试，区别于人工批准。
type ScopedApprovalGrantedPayloadV1 struct {
	AuthorizationSource    string    `json:"authorization_source"`
	GrantDigest            string    `json:"grant_digest"`
	ReviewDigest           string    `json:"review_digest"`
	AskSequence            uint64    `json:"ask_sequence"`
	AskEventHash           string    `json:"ask_event_hash"`
	AttemptSequence        uint64    `json:"attempt_sequence"`
	AttemptEventHash       string    `json:"attempt_event_hash"`
	Fingerprint            string    `json:"fingerprint"`
	LedgerConsumeSequence  uint64    `json:"ledger_consume_sequence"`
	LedgerConsumeEventHash string    `json:"ledger_consume_event_hash"`
	SourceProofDigest      string    `json:"source_proof_digest"`
	GrantExpiresAt         time.Time `json:"grant_expires_at"`
}

func (p ScopedApprovalGrantedPayloadV1) Validate() error {
	if p.AuthorizationSource != ScopedApprovalSourceV1 || p.AskSequence == 0 || p.AskSequence >= 1<<53-1 || p.AttemptSequence != p.AskSequence+1 || p.AttemptEventHash == p.AskEventHash || p.LedgerConsumeSequence == 0 || p.LedgerConsumeSequence > 4096 || p.GrantExpiresAt.IsZero() || p.GrantExpiresAt.Location() != time.UTC {
		return ErrScopedApprovalUnresolvedV1
	}
	for _, d := range []string{p.GrantDigest, p.ReviewDigest, p.AskEventHash, p.AttemptEventHash, p.Fingerprint, p.LedgerConsumeEventHash, p.SourceProofDigest} {
		if !boundedApprovalDigestV1(d) {
			return ErrScopedApprovalUnresolvedV1
		}
	}
	return nil
}
func (p ScopedApprovalGrantedPayloadV1) MatchesAttempt(a ScopedApprovalAttemptedPayloadV1, seq uint64, hash string) bool {
	return p.Validate() == nil && a.Validate() == nil && p.GrantDigest == a.GrantDigest && p.ReviewDigest == a.ReviewDigest && p.AskSequence == a.AskSequence && p.AskEventHash == a.AskEventHash && p.AttemptSequence == seq && p.AttemptEventHash == "sha256:"+hash && p.Fingerprint == a.Fingerprint && p.GrantExpiresAt.Equal(a.GrantExpiresAt)
}

type scopedApprovalProposalV1 struct {
	Digest                   string
	Bytes                    uint64
	Tool, Path, Mode, Before string
}

func scopedApprovalProposalFromEventV1(e Event) scopedApprovalProposalV1 {
	var p struct {
		Tool string          `json:"tool_name"`
		Args json.RawMessage `json:"arguments"`
	}
	var q struct {
		Path   string `json:"path"`
		Mode   string `json:"mode"`
		Before string `json:"expected_sha256"`
	}
	if e.Type != EventToolCallProposed || json.Unmarshal(e.Payload, &p) != nil || p.Tool != "apply_patch" || len(p.Args) == 0 || len(p.Args) > 1<<20 || json.Unmarshal(p.Args, &q) != nil {
		return scopedApprovalProposalV1{}
	}
	h := sha256.Sum256(p.Args)
	return scopedApprovalProposalV1{Digest: "sha256:" + hex.EncodeToString(h[:]), Bytes: uint64(len(p.Args)), Tool: p.Tool, Path: q.Path, Mode: q.Mode, Before: q.Before}
}
func (p scopedApprovalProposalV1) matches(a ScopedApprovalAttemptedPayloadV1) bool {
	return p.Tool == a.Tool && p.Digest == a.ArgumentsDigest && p.Bytes == a.ArgumentsBytes && p.Path == a.PatchPath && p.Before == a.PatchBefore && ((p.Mode == "create" && p.Before == "absent") || (p.Mode == "update" && p.Before != "absent"))
}

// UnresolvedScopedApprovalV1 只识别消费前/消费后但尚未确认 started 的原操作。
// 普通 Resume/Run 不得替这个未知授权补写、重新人工批准或启动。
func (p RunProjection) UnresolvedScopedApprovalV1() (OperationID, bool) {
	for id, r := range p.operations {
		if r != nil && r.scopedAttemptSequenceV1 != 0 && (r.state == operationAwaitingApprove || r.state == operationApprovalGranted || r.state == operationAuthorized) {
			return id, true
		}
	}
	return "", false
}
func (p RunProjection) scopedApprovalTransitionV1(e Event) error {
	id, ok := p.UnresolvedScopedApprovalV1()
	if !ok {
		return nil
	}
	r := p.operations[id]
	if e.OperationID == nil || *e.OperationID != id || e.TurnID == nil || *e.TurnID != r.turnID {
		return ErrScopedApprovalUnresolvedV1
	}
	expected := EventApprovalGrantedScopedV1
	if r.state == operationApprovalGranted {
		expected = EventPolicyDecided
	} else if r.state == operationAuthorized {
		expected = EventOperationStarted
	}
	if e.Type != expected || e.OccurredAt.Before(r.scopedLastAtV1) {
		return ErrScopedApprovalUnresolvedV1
	}
	return nil
}

// Reject duplicate keys before normalizing new security-bearing payloads. They
// are flat by design; all exact typed fields are validated separately.
func validateScopedApprovalDraftAmbiguityV1(raw json.RawMessage) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, e := d.Token()
	if e != nil || start != json.Delim('{') {
		return ErrScopedApprovalUnresolvedV1
	}
	seen := map[string]bool{}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		if e != nil || !ok || seen[name] {
			return ErrScopedApprovalUnresolvedV1
		}
		seen[name] = true
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return ErrScopedApprovalUnresolvedV1
		}
	}
	end, e := d.Token()
	if e != nil || end != json.Delim('}') {
		return ErrScopedApprovalUnresolvedV1
	}
	if _, e = d.Token(); e != io.EOF {
		return ErrScopedApprovalUnresolvedV1
	}
	return nil
}

// ScopedApprovalHeldV1 additionally recognizes already-started, unsettled
// scoped operations. Generic Run/Resume must not redispatch these either.
func (p RunProjection) ScopedApprovalHeldV1() (OperationID, bool) {
	if id, ok := p.UnresolvedScopedApprovalV1(); ok {
		return id, true
	}
	for id, r := range p.operations {
		if r != nil && r.scopedAttemptSequenceV1 != 0 && r.state == operationStarted {
			return id, true
		}
	}
	return "", false
}
