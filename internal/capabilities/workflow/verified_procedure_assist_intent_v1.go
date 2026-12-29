package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	VerifiedProcedureAssistIntentEventSchemaV1     uint32 = 13
	VerifiedProcedureAssistManualAskV1                    = "manual_ask"
	MaxVerifiedProcedureAssistIntentPayloadBytesV1        = 16 << 10
	verifiedProcedureAssistIntentFieldV1                  = "verified_procedure_assist_intent_v1"
)

// Creation-only historical marker for the exact original ordinary reserved
// Task. It is not source authentication, an effect approval or live start
// authority. A future dedicated App must retain the same actual source owner.
type VerifiedProcedureAssistIntentV1 struct {
	Version                 int          `json:"version"`
	ApprovalMode            string       `json:"approval_mode"`
	TaskID                  string       `json:"task_id"`
	OriginalRevision        uint64       `json:"original_revision"`
	PreparedRevision        uint64       `json:"prepared_revision"`
	ReservedRevision        uint64       `json:"reserved_revision"`
	PreparedReviewDigest    string       `json:"prepared_review_digest"`
	SelectionIntentDigest   string       `json:"selection_intent_digest"`
	ReservedTaskDigest      string       `json:"reserved_task_digest"`
	ReservedBindingDigest   string       `json:"reserved_binding_digest"`
	SourcePinDigest         string       `json:"source_pin_digest"`
	ScopeDigest             string       `json:"scope_digest"`
	ReviewedPlanDigest      string       `json:"reviewed_plan_digest"`
	AcceptanceDigest        string       `json:"acceptance_digest"`
	MaterialRef             contract.Ref `json:"material_ref"`
	SelectedAt              time.Time    `json:"selected_at"`
	ExpiresAt               time.Time    `json:"expires_at"`
	MaxModelRequests        uint64       `json:"max_model_requests"`
	WorkerRunID             string       `json:"worker_run_id"`
	WorkerCreationEventID   string       `json:"worker_creation_event_id"`
	WorkerConfigFingerprint string       `json:"worker_config_fingerprint"`
}

func (m VerifiedProcedureAssistIntentV1) Validate() error {
	bad := errors.New("invalid verified procedure assist intent")
	if m.Version != 1 || m.ApprovalMode != VerifiedProcedureAssistManualAskV1 || !goalMemoryTaskID.MatchString(m.TaskID) || m.OriginalRevision == 0 || m.OriginalRevision >= goalDAGIntentMaxNumberV1-1 || m.PreparedRevision != m.OriginalRevision+1 || m.ReservedRevision != m.PreparedRevision+1 ||
		m.MaxModelRequests == 0 || m.MaxModelRequests > goalDAGIntentMaxNumberV1 ||
		!goalDAGIntentRunIDV1.MatchString(m.WorkerRunID) || !goalDAGIntentCreationIDV1.MatchString(m.WorkerCreationEventID) ||
		m.SelectedAt.IsZero() || m.SelectedAt.Location() != time.UTC || m.ExpiresAt.Location() != time.UTC || !m.ExpiresAt.After(m.SelectedAt) || m.ExpiresAt.Sub(m.SelectedAt) > 5*time.Minute ||
		m.MaterialRef.MediaType != "text/plain" || m.MaterialRef.TruncatedPreview != "" || m.MaterialRef.Bytes <= 0 || m.MaterialRef.Bytes > MaxVerifiedProcedureAssistIntentPayloadBytesV1 {
		return bad
	}
	for _, d := range []string{m.PreparedReviewDigest, m.SelectionIntentDigest, m.ReservedTaskDigest, m.ReservedBindingDigest, m.SourcePinDigest, m.ScopeDigest, m.ReviewedPlanDigest, m.AcceptanceDigest, m.MaterialRef.SHA256, m.WorkerConfigFingerprint} {
		if !contract.ValidEvidenceDigest(d) {
			return bad
		}
	}
	return nil
}

func VerifiedProcedureAssistWorkflowMarkerDigestV1(m VerifiedProcedureAssistIntentV1) (string, error) {
	if e := m.Validate(); e != nil {
		return "", e
	}
	return canonicaljson.Fingerprint("yifold.verified-procedure.workflow-created-marker.v1", m)
}

func validVerifiedProcedureAssistCreationV1(id ID, workspace string, at time.Time, created RunCreatedPayload) bool {
	m := created.VerifiedProcedureAssistIntent
	if m == nil || m.Validate() != nil || !contract.ValidEvidenceDigest(workspace) || at.IsZero() || at.Location() != time.UTC || at.Before(m.SelectedAt) || !at.Before(m.ExpiresAt) ||
		m.TaskID != created.TaskID || !goalMemorySessionID.MatchString(created.SessionID) || !validDefinitionID(created.SessionID) ||
		created.AuthorizationSource != TaskWorkflowAuthorization || created.HostLaunch != nil || created.GoalWorkerMemoryIntent != nil || created.ManualSkillStartIntent != nil || created.ManualSkillReferenceStartIntent != nil || created.GoalDAGClaimIntent != nil || created.Task != (StepIO{}) ||
		created.Definition == nil || created.Definition.Validate() != nil || created.Definition.ID != DefinitionID("wfl_task_plan_"+m.TaskID) || created.Definition.Revision > goalDAGIntentMaxNumberV1 ||
		!contract.ValidEvidenceDigest(created.ConfigFingerprint) || !contract.ValidEvidenceDigest(created.PlanSHA256) ||
		created.PlanSHA256 != GoalDAGClaimPlanSHA256V1(created.Steps, created.Definition.Artifact.SHA256, created.ConfigFingerprint) {
		return false
	}
	material := fmt.Sprintf("yifold-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", m.ReviewedPlanDigest, created.Definition.Artifact.SHA256, created.ConfigFingerprint, m.MaxModelRequests)
	if string(id) != fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(material))) {
		return false
	}
	ids := [...]string{"worker", "program", "review", "accept"}
	kinds := [...]string{StepKindExecute, StepKindVerify, StepKindReview, StepKindAccept}
	if len(created.Steps) != len(ids) {
		return false
	}
	for i, s := range created.Steps {
		if s.ID != ids[i] || s.Kind != kinds[i] || s.Index != i || s.MaxAttempts != 1 || s.RetryFrom != "" {
			return false
		}
		if i == 1 {
			if !slices.Equal(s.Inputs, []string{"worker"}) {
				return false
			}
		} else if len(s.Inputs) != 0 {
			return false
		}
	}
	return true
}

func verifiedProcedureAssistIntentVersionV1(draft EventDraft, seq uint64, prevHash string) (uint32, error) {
	bad := errors.New("invalid verified procedure assist creation")
	if draft.Type != EventRunCreated || seq != 1 || prevHash != GenesisHash || len(draft.Payload) == 0 || len(draft.Payload) > MaxVerifiedProcedureAssistIntentPayloadBytesV1 || !utf8.Valid(draft.Payload) {
		return 0, bad
	}
	normalized, e := canonicaljson.NormalizeObjectMembers(draft.Payload)
	var created RunCreatedPayload
	if e != nil || json.Unmarshal(normalized, &created) != nil || !validVerifiedProcedureAssistCreationV1(draft.WorkflowID, draft.WorkspaceHash, draft.OccurredAt, created) {
		return 0, bad
	}
	typed, e := canonicaljson.Marshal(created)
	if e != nil || !bytes.Equal(normalized, typed) {
		return 0, bad
	}
	return VerifiedProcedureAssistIntentEventSchemaV1, nil
}

// ValidateVerifiedProcedureAssistDefinitionV1 binds actual native frozen
// bytes to the marker. The future dedicated App must independently bind the
// selected Task/source receipts and verify its actual manual Ask configuration.
func ValidateVerifiedProcedureAssistDefinitionV1(event Event, definitionJSON []byte) error {
	bad := errors.New("verified procedure assist definition mismatch")
	if event.SchemaVersion != VerifiedProcedureAssistIntentEventSchemaV1 || VerifyChain([]Event{event}) != nil || len(definitionJSON) == 0 || len(definitionJSON) > MaxDefinitionArtifactBytes {
		return bad
	}
	var created RunCreatedPayload
	if json.Unmarshal(event.Payload, &created) != nil || !validVerifiedProcedureAssistCreationV1(event.WorkflowID, event.WorkspaceHash, event.OccurredAt, created) {
		return bad
	}
	ref, m := created.Definition, created.VerifiedProcedureAssistIntent
	if int64(len(definitionJSON)) != ref.Artifact.Bytes || fmt.Sprintf("sha256:%x", sha256.Sum256(definitionJSON)) != ref.Artifact.SHA256 {
		return bad
	}
	decoder := json.NewDecoder(bytes.NewReader(definitionJSON))
	decoder.DisallowUnknownFields()
	var def Definition
	if decoder.Decode(&def) != nil || decoder.Decode(&struct{}{}) != io.EOF || def.Validate() != nil || def.SchemaVersion != DefinitionSchemaVersion || def.ID != ref.ID || def.Revision != ref.Revision || def.WorkspaceHash != event.WorkspaceHash || def.PlanMode != "" || def.ParallelBudgets != nil || def.StageModelBudgets != nil || def.ApprovalWaitSeconds != 0 || def.ProjectedBaseline != nil || def.IssueSourceDigest != "" || def.Verification == nil || def.Verification.Digest != m.AcceptanceDigest || def.MaxModelRequests != m.MaxModelRequests || len(def.Nodes) != len(created.Steps) || def.Nodes[0].CapabilityProfile != CapabilityProfileFileEditOnly {
		return bad
	}
	canonical, e := contract.EncodeRedactedJSON(def)
	if e != nil || !bytes.Equal(canonical, definitionJSON) {
		return bad
	}
	for i, n := range def.Nodes {
		step := created.Steps[i]
		if n.ID != step.ID || n.Kind != step.Kind || n.MaxAttempts != step.MaxAttempts || n.RetryFrom != step.RetryFrom || !slices.Equal(n.Inputs, step.Inputs) {
			return bad
		}
	}
	return nil
}

// Material is bounded data only. Its exact B204 procedural semantics and
// physical content source remain a separate independently verified App fact.
func ValidateVerifiedProcedureAssistMaterialV1(event Event, material []byte) error {
	bad := errors.New("verified procedure assist material mismatch")
	if event.SchemaVersion != VerifiedProcedureAssistIntentEventSchemaV1 || VerifyChain([]Event{event}) != nil || len(material) == 0 || len(material) > MaxVerifiedProcedureAssistIntentPayloadBytesV1 || !utf8.Valid(material) || !bytes.Equal(material, contract.Redact(material)) {
		return bad
	}
	var p RunCreatedPayload
	if json.Unmarshal(event.Payload, &p) != nil {
		return bad
	}
	// Match the existing B204 envelope framing without duplicating its memory
	// capability procedure semantics or accepting a new material source.
	normalized, e := canonicaljson.NormalizeObjectMembers(material)
	var envelope struct {
		Kind      string          `json:"kind"`
		Boundary  string          `json:"boundary"`
		Procedure json.RawMessage `json:"procedure"`
	}
	decoder := json.NewDecoder(bytes.NewReader(material))
	decoder.DisallowUnknownFields()
	if e != nil || !bytes.Equal(normalized, material) || decoder.Decode(&envelope) != nil || decoder.Decode(&struct{}{}) != io.EOF || envelope.Kind != "verified_procedure_reference" || envelope.Boundary != "Historical verified checklist only; revalidate current target; no authority or acceptance." || len(envelope.Procedure) == 0 || envelope.Procedure[0] != '{' {
		return bad
	}
	ref := p.VerifiedProcedureAssistIntent.MaterialRef
	if int64(len(material)) != ref.Bytes || fmt.Sprintf("sha256:%x", sha256.Sum256(material)) != ref.SHA256 {
		return bad
	}
	return nil
}
