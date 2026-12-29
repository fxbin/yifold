package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const RetainedPatchDispositionFieldV1 = "retained_patch_disposition_v1"
const RetainedPatchUnresolvedV1 = "retained_unresolved"
const RetainedPatchManualSourceV1 = "manual-approved-once"

var ErrRetainedPatchDispositionV1 = errors.New("invalid original retained patch disposition")

// RetainedPatchObjectV1 contains local physical observations, not a grant.
// IdentityDigest is an opaque physical object identity, distinct from bytes.
type RetainedPatchObjectV1 struct {
	IdentityDigest string `json:"identity_digest"`
	SHA256         string `json:"sha256"`
	Bytes          uint64 `json:"bytes"`
	Mode           uint32 `json:"mode"`
	OwnerUID       uint32 `json:"owner_uid"`
	GroupGID       uint32 `json:"group_gid"`
	MetadataDigest string `json:"metadata_digest"`
}

// Only a known B180 update's retained-unresolved fact can be encoded. This
// version cannot express removal, cleanup consent, launch or replay authority.
// Physical authenticity remains the responsibility of the native host and cold
// verifier. Legacy absence does not become an affirmative disposition proof.
type RetainedPatchDispositionV1 struct {
	Version                  uint32                `json:"version"`
	Disposition              string                `json:"disposition"`
	WorkspaceHash            string                `json:"workspace_hash"`
	ConfigFingerprint        string                `json:"config_fingerprint"`
	RouteDigest              string                `json:"route_digest"`
	AdmissionDigest          string                `json:"admission_digest"`
	RunID                    RunID                 `json:"run_id"`
	TurnID                   TurnID                `json:"turn_id"`
	OperationID              OperationID           `json:"operation_id"`
	AskSequence              uint64                `json:"ask_sequence"`
	AskEventHash             string                `json:"ask_event_hash"`
	ApprovalSequence         uint64                `json:"approval_sequence"`
	ApprovalEventHash        string                `json:"approval_event_hash"`
	AuthorizationSource      string                `json:"authorization_source"`
	ScopedGrantDigest        string                `json:"scoped_grant_digest,omitempty"`
	LedgerConsumeSequence    uint64                `json:"ledger_consume_sequence,omitempty"`
	LedgerConsumeEventHash   string                `json:"ledger_consume_event_hash,omitempty"`
	StartedSequence          uint64                `json:"started_sequence"`
	StartedEventHash         string                `json:"started_event_hash"`
	OperationFingerprint     string                `json:"operation_fingerprint"`
	ProposalArgumentsDigest  string                `json:"proposal_arguments_digest"`
	ExecutionArgumentsDigest string                `json:"execution_arguments_digest"`
	PhysicalBindingDigest    string                `json:"physical_binding_digest"`
	PhysicalRootDigest       string                `json:"physical_root_digest"`
	ParentIdentityDigest     string                `json:"parent_identity_digest"`
	SubjectBeforeDigest      string                `json:"subject_before_digest"`
	SubjectAfterDigest       string                `json:"subject_after_digest"`
	PatchPath                string                `json:"patch_path"`
	PatchMode                string                `json:"patch_mode"`
	RetainedName             string                `json:"retained_name"`
	Before                   RetainedPatchObjectV1 `json:"before"`
	After                    RetainedPatchObjectV1 `json:"after"`
	PublishedAt              time.Time             `json:"published_at"`
}

func (o RetainedPatchObjectV1) valid() bool {
	return boundedApprovalDigestV1(o.IdentityDigest) && boundedApprovalDigestV1(o.SHA256) && boundedApprovalDigestV1(o.MetadataDigest) && o.Bytes <= 64<<20 && o.Mode <= 0777 && o.Mode&0022 == 0
}
func (r RetainedPatchDispositionV1) Validate() error {
	if r.Version != 1 || r.Disposition != RetainedPatchUnresolvedV1 || !nativeGoalDAGRunIDV1.MatchString(string(r.RunID)) || !scopedApprovalIDV1(string(r.TurnID)) || !scopedApprovalIDV1(string(r.OperationID)) || r.AskSequence == 0 || r.AskSequence >= 1<<53-4 || r.StartedSequence >= 1<<53 || r.StartedSequence <= r.ApprovalSequence || r.AskEventHash == r.ApprovalEventHash || r.AskEventHash == r.StartedEventHash || r.ApprovalEventHash == r.StartedEventHash || !scopedApprovalPathV1(r.PatchPath) || r.PatchMode != "update" || !r.Before.valid() || !r.After.valid() || r.Before.IdentityDigest == r.After.IdentityDigest || r.Before.SHA256 == r.After.SHA256 || r.Before.Mode != r.After.Mode || r.Before.OwnerUID != r.After.OwnerUID || r.Before.GroupGID != r.After.GroupGID || r.Before.MetadataDigest != r.After.MetadataDigest || r.Before.Bytes > 64<<20-r.After.Bytes || r.SubjectBeforeDigest == r.SubjectAfterDigest || !nativeGoalDAGTimeV1(r.PublishedAt) {
		return ErrRetainedPatchDispositionV1
	}
	for _, d := range []string{r.WorkspaceHash, r.ConfigFingerprint, r.RouteDigest, r.AdmissionDigest, r.AskEventHash, r.ApprovalEventHash, r.StartedEventHash, r.OperationFingerprint, r.ProposalArgumentsDigest, r.ExecutionArgumentsDigest, r.PhysicalBindingDigest, r.PhysicalRootDigest, r.ParentIdentityDigest, r.SubjectBeforeDigest, r.SubjectAfterDigest} {
		if !boundedApprovalDigestV1(d) {
			return ErrRetainedPatchDispositionV1
		}
	}
	suffix, ok := strings.CutPrefix(r.RetainedName, ".yifold-scoped-patch-")
	if !ok || len(suffix) != 32 {
		return ErrRetainedPatchDispositionV1
	}
	for _, c := range suffix {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return ErrRetainedPatchDispositionV1
		}
	}
	switch r.AuthorizationSource {
	case RetainedPatchManualSourceV1:
		if r.ApprovalSequence != r.AskSequence+1 || r.ScopedGrantDigest != "" || r.LedgerConsumeSequence != 0 || r.LedgerConsumeEventHash != "" {
			return ErrRetainedPatchDispositionV1
		}
	case ScopedApprovalSourceV1:
		if r.ApprovalSequence != r.AskSequence+2 || !boundedApprovalDigestV1(r.ScopedGrantDigest) || r.LedgerConsumeSequence == 0 || r.LedgerConsumeSequence > 4096 || !boundedApprovalDigestV1(r.LedgerConsumeEventHash) {
			return ErrRetainedPatchDispositionV1
		}
	default:
		return ErrRetainedPatchDispositionV1
	}
	return nil
}

// Old events without the explicitly new field retain their existing behavior.
// New field requires recursively unambiguous canonical object members before
// normalization (including null/alias/duplicate rejection).
func validateRetainedPatchDraftAmbiguityV1(raw json.RawMessage) error {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return nil
	}
	if _, ok := object[RetainedPatchDispositionFieldV1]; !ok {
		return nil
	}
	if _, e := normalizeContainedMCPObject(raw); e != nil {
		return ErrRetainedPatchDispositionV1
	}
	return nil
}
func decodeRetainedPatchDispositionV1(raw json.RawMessage) (RetainedPatchDispositionV1, error) {
	var r RetainedPatchDispositionV1
	if len(raw) == 0 || len(raw) > 16<<10 || !exactContainedMCPObject(raw, &r) || r.Validate() != nil {
		return RetainedPatchDispositionV1{}, ErrRetainedPatchDispositionV1
	}
	return r, nil
}

func validateRetainedPatchTerminalV1(raw json.RawMessage, object map[string]json.RawMessage) error {
	body, ok := object[RetainedPatchDispositionFieldV1]
	if !ok {
		return nil
	}
	if e := validateRetainedPatchDraftAmbiguityV1(raw); e != nil {
		return e
	}
	r, e := decodeRetainedPatchDispositionV1(body)
	if e != nil {
		return e
	}
	var tool string
	var result struct {
		OK        *bool   `json:"ok"`
		Code      string  `json:"code"`
		SHA256    string  `json:"sha256"`
		Bytes     *uint64 `json:"bytes"`
		Truncated *bool   `json:"truncated"`
		Data      struct {
			Path   string `json:"path"`
			Before string `json:"before_hash"`
			After  string `json:"after_hash"`
		} `json:"data"`
	}
	if json.Unmarshal(object["tool_name"], &tool) != nil || tool != "apply_patch" || json.Unmarshal(object["result"], &result) != nil || result.OK == nil || !*result.OK || result.Code != "ok" || result.SHA256 != r.After.SHA256 || result.Bytes == nil || *result.Bytes != r.After.Bytes || result.Truncated == nil || *result.Truncated || result.Data.Path != r.PatchPath || result.Data.Before != r.Before.SHA256 || result.Data.After != r.After.SHA256 {
		return ErrRetainedPatchDispositionV1
	}
	return nil
}

// Extract only a syntactically valid factual observation, not proof the
// surrounding event chain or physical effect is authentic. Cold callers must
// independently verify the original chain and physical receipt. Absence is
// distinctly historical and never authorizes cleanup.
func RetainedPatchDispositionFromEventV1(e Event) (RetainedPatchDispositionV1, bool, error) {
	var zero RetainedPatchDispositionV1
	var object map[string]json.RawMessage
	if json.Unmarshal(e.Payload, &object) != nil {
		return zero, false, ErrRetainedPatchDispositionV1
	}
	raw, ok := object[RetainedPatchDispositionFieldV1]
	if !ok {
		return zero, false, nil
	}
	if e.Type != EventOperationSucceeded || validateRetainedPatchTerminalV1(e.Payload, object) != nil {
		return zero, false, ErrRetainedPatchDispositionV1
	}
	r, err := decodeRetainedPatchDispositionV1(raw)
	return r, err == nil, err
}

// Actual replay establishes exact same original marked authorization and
// operation coordinates, but cannot attest physical state or permit cleanup.
func retainedPatchNormalizedProposalDigestV1(e Event) string {
	var body struct {
		Tool string          `json:"tool_name"`
		Args json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(e.Payload, &body) != nil || body.Tool != "apply_patch" || len(body.Args) == 0 || len(body.Args) > 1<<20 {
		return ""
	}
	raw, e2 := normalizeContainedMCPObject(body.Args)
	if e2 != nil {
		return ""
	}
	hash := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(hash[:])
}

func (p *RunProjection) validateRetainedPatchSuccessV1(e Event, record *operationRecord) error {
	r, present, err := RetainedPatchDispositionFromEventV1(e)
	if err != nil || !present {
		return err
	}
	route, admission, ok := p.GoalDAGPermissionFactsV1()
	if !ok || route.Execution == GoalDAGPermissionConsentOnlyV1 || record == nil || e.TurnID == nil || e.OperationID == nil || p.PendingOperation == nil {
		return ErrRetainedPatchDispositionV1
	}
	rd, er := route.Digest()
	ad, ea := admission.Digest()
	pending := p.PendingOperation
	if er != nil || ea != nil || r.RouteDigest != rd || r.AdmissionDigest != ad || r.WorkspaceHash != e.WorkspaceHash || r.ConfigFingerprint != p.ConfigFingerprint || r.RunID != e.RunID || r.TurnID != *e.TurnID || r.OperationID != *e.OperationID || record.turnID != r.TurnID || pending.ID != r.OperationID || pending.ToolName != "apply_patch" || pending.SideEffectClass != "workspace" || pending.MutationBarrier || r.AskSequence != record.approvalWaitAskSequence || r.AskEventHash != "sha256:"+record.approvalWaitAskHash || r.ApprovalSequence != record.retainedApprovalSequence || r.ApprovalEventHash != "sha256:"+record.retainedApprovalHash || r.AuthorizationSource != record.retainedApprovalSource || r.StartedSequence != p.LastMutationSeq || r.StartedEventHash != "sha256:"+pending.StartedEventHash || r.OperationFingerprint != record.retainedApprovalFingerprint || r.OperationFingerprint != p.operationFingerprints[r.OperationID] || r.ProposalArgumentsDigest != record.scopedProposalV1.Digest || record.scopedProposalV1.Tool != "apply_patch" || record.scopedProposalV1.Path != r.PatchPath || record.scopedProposalV1.Mode != r.PatchMode || record.scopedProposalV1.Before != r.Before.SHA256 || pending.PlannedPath != r.PatchPath || pending.PlannedBefore != r.Before.SHA256 || pending.PlannedAfter != r.After.SHA256 || record.retainedBeforeRefSHA != r.Before.SHA256 || record.retainedBeforeRefBytes == nil || *record.retainedBeforeRefBytes != r.Before.Bytes || r.PublishedAt.Before(record.retainedStartedAt) || r.PublishedAt.After(e.OccurredAt) || !r.PublishedAt.Before(route.ParentExpiresAt) {
		return ErrRetainedPatchDispositionV1
	}
	if route.IsManualReview() {
		if r.AuthorizationSource != RetainedPatchManualSourceV1 || record.retainedPolicyRule != "approved_once" || p.WorkspaceObservation != r.SubjectBeforeDigest || r.ExecutionArgumentsDigest != record.retainedNormalizedProposalDigest || record.scopedAttemptSequenceV1 != 0 {
			return ErrRetainedPatchDispositionV1
		}
	} else {
		a := record.scopedAttemptV1
		if route.Execution != GoalDAGPermissionPatchV1 || r.AuthorizationSource != ScopedApprovalSourceV1 || record.retainedPolicyRule != ScopedApprovalRuleV1 || r.ScopedGrantDigest != a.GrantDigest || r.LedgerConsumeSequence != record.retainedLedgerSequence || r.LedgerConsumeEventHash != record.retainedLedgerHash || r.PhysicalBindingDigest != a.ExecutionBindingDigest || r.ExecutionArgumentsDigest != a.ArgumentsDigest || r.Before.Bytes+r.After.Bytes != a.PatchBytes || !r.PublishedAt.Before(a.GrantExpiresAt) {
			return ErrRetainedPatchDispositionV1
		}
	}
	return nil
}
