// Pure reserved ordinary assisted-task intent. This metadata never grants a
// tool, model send, Workflow creation, Task acceptance or source authenticity.
package task

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	VerifiedProcedureAssistSchemaVersionV1                                 = 11
	VerifiedProcedureAssistBindingModeV1                                   = "verified-procedure-assist-v1"
	VerifiedProcedureAssistCASReserveV1       GoalParallelBatchCASActionV1 = "verified_procedure_assist_reserve_v1"
	verifiedProcedureAssistMaxNumberV1                                     = (1 << 53) - 1
	verifiedProcedureAssistMaxMaterialBytesV1                              = 16 << 10
)

// Exact B204 canonical metadata receipt; no second authorization truth or
// source body. The independently observed App receipt is the source.
type VerifiedProcedurePreparedReviewV1 struct {
	Version               int    `json:"version"`
	ReviewOnly            bool   `json:"review_only"`
	TaskID                ID     `json:"task_id"`
	OriginalRevision      uint64 `json:"original_revision"`
	PreparedRevision      uint64 `json:"prepared_revision"`
	WorkflowID            string `json:"workflow_id"`
	PreparedTaskDigest    string `json:"prepared_task_digest"`
	PreparedBindingDigest string `json:"prepared_binding_digest"`
	PlanDigest            string `json:"plan_digest"`
	ReferenceDigest       string `json:"reference_digest"`
	ProcedureDigest       string `json:"procedure_digest"`
	ChoiceArtifactDigest  string `json:"choice_artifact_digest"`
	MaterialSHA256        string `json:"material_sha256"`
	MaterialBytes         int64  `json:"material_bytes"`
	Digest                string `json:"digest"`
}

// The local App must independently authenticate and refresh the selected
// current source, recipe, current target and material; these opaque digest
// anchors do not prove those facts. Expiry limits initial use, never erases
// the durable historical reserved marker. This phase supports no attachment.
type VerifiedProcedureAssistIntentV1 struct {
	Version           int                               `json:"version"`
	Receipt           VerifiedProcedurePreparedReviewV1 `json:"receipt"`
	PreparedUpdatedAt time.Time                         `json:"prepared_updated_at"`
	SelectedAt        time.Time                         `json:"selected_at"`
	ExpiresAt         time.Time                         `json:"expires_at"`
	ScopeDigest       string                            `json:"scope_digest"`
}

var verifiedProcedureTaskIDV1 = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func verifiedProcedureNativeTimeV1(t time.Time) bool { return !t.IsZero() && t.Location() == time.UTC }
func VerifiedProcedurePreparedReviewDigestV1(r VerifiedProcedurePreparedReviewV1) (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("yifold.verified-procedure.prepared-review.v1", r)
}
func (r VerifiedProcedurePreparedReviewV1) Validate() error {
	if r.Version != 1 || !r.ReviewOnly || !verifiedProcedureTaskIDV1.MatchString(string(r.TaskID)) || r.OriginalRevision == 0 || r.OriginalRevision >= verifiedProcedureAssistMaxNumberV1-1 || r.PreparedRevision != r.OriginalRevision+1 || r.MaterialBytes <= 0 || r.MaterialBytes > verifiedProcedureAssistMaxMaterialBytesV1 {
		return ErrConflict
	}
	raw, ok := strings.CutPrefix(r.WorkflowID, "wf_reviewed_limit_")
	if !ok || !contract.ValidEvidenceDigest("sha256:"+raw) {
		return ErrConflict
	}
	for _, d := range []string{r.PreparedTaskDigest, r.PreparedBindingDigest, r.PlanDigest, r.ReferenceDigest, r.ProcedureDigest, r.ChoiceArtifactDigest, r.MaterialSHA256, r.Digest} {
		if !contract.ValidEvidenceDigest(d) {
			return ErrConflict
		}
	}
	d, e := VerifiedProcedurePreparedReviewDigestV1(r)
	if e != nil || d != r.Digest {
		return ErrConflict
	}
	return nil
}
func (i VerifiedProcedureAssistIntentV1) Validate() error {
	if i.Version != 1 || i.Receipt.Validate() != nil || !verifiedProcedureNativeTimeV1(i.PreparedUpdatedAt) || !verifiedProcedureNativeTimeV1(i.SelectedAt) || !verifiedProcedureNativeTimeV1(i.ExpiresAt) || i.SelectedAt.Before(i.PreparedUpdatedAt) || !i.ExpiresAt.After(i.SelectedAt) || !contract.ValidEvidenceDigest(i.ScopeDigest) {
		return ErrConflict
	}
	return nil
}
func (i VerifiedProcedureAssistIntentV1) Digest() (string, error) {
	if i.Validate() != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.verified-procedure.assist-intent.v1", i)
}
func (b *WorkflowBinding) HasVerifiedProcedureAssistV1() bool {
	return b != nil && (b.VerifiedProcedureAssist != nil || strings.EqualFold(b.PlanMode, VerifiedProcedureAssistBindingModeV1))
}
func (t Task) HasVerifiedProcedureAssistV1() bool {
	return t.SchemaVersion == VerifiedProcedureAssistSchemaVersionV1 || t.WorkflowBinding.HasVerifiedProcedureAssistV1()
}

func verifiedProcedureOrdinaryPreparedBindingV1(id ID, b WorkflowBinding) bool {
	if !verifiedProcedureTaskIDV1.MatchString(string(id)) || b.PlanMode != "" || b.HasVerifiedProcedureAssistV1() || b.GoalDAGClaim != nil || b.GoalParallelBatch != nil || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil || b.PreparedGoalSequenceDigest != "" || b.GoalSequenceDigest != "" || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || b.Attached || b.ReworkAttempts != 0 || b.DefinitionID != "wfl_task_plan_"+string(id) || b.DefinitionRevision == 0 || b.DefinitionRevision > verifiedProcedureAssistMaxNumberV1 || b.AuthorizedRevision == 0 || b.AuthorizedRevision >= verifiedProcedureAssistMaxNumberV1-1 || b.MaxModelRequests == 0 || b.MaxModelRequests > verifiedProcedureAssistMaxNumberV1 || b.DefinitionArtifact.Bytes <= 0 || b.DefinitionArtifact.Bytes > 512*1024 || b.DefinitionArtifact.MediaType != "application/json" || b.DefinitionArtifact.TruncatedPreview != "" {
		return false
	}
	for _, d := range []string{b.DefinitionArtifact.SHA256, b.ConfigFingerprint, b.ReviewedPlanDigest} {
		if !contract.ValidEvidenceDigest(d) {
			return false
		}
	}
	material := fmt.Sprintf("yifold-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", b.ReviewedPlanDigest, b.DefinitionArtifact.SHA256, b.ConfigFingerprint, b.MaxModelRequests)
	return b.WorkflowID == fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(material)))
}
func verifiedProcedurePreparedTaskOKV1(t Task) bool {
	b := t.WorkflowBinding
	if t.SchemaVersion != SchemaVersion || t.HasVerifiedProcedureAssistV1() || t.HasGoalDAGParentAuthorityV1() || t.Definition.IssueSource != nil || t.GoalAggregateAcceptance != nil || t.WorkerDecisionThroughReviewAcceptance != nil || t.State != Active || t.Completion != nil || b == nil || !verifiedProcedureOrdinaryPreparedBindingV1(t.ID, *b) || t.Revision != b.AuthorizedRevision+1 || t.Revision >= verifiedProcedureAssistMaxNumberV1 || !contract.ValidEvidenceDigest(t.WorkspaceHash) || !verifiedProcedureNativeTimeV1(t.CreatedAt) || !verifiedProcedureNativeTimeV1(t.UpdatedAt) || t.UpdatedAt.Before(t.CreatedAt) || t.ValidateSchema() != nil {
		return false
	}
	_, structured, e := t.Definition.Contract()
	return e == nil && structured
}
func VerifiedProcedurePreparedTaskDigestV1(t Task) (string, error) {
	if !verifiedProcedurePreparedTaskOKV1(t) {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.verified-procedure.prepared-task.v1", t)
}
func VerifiedProcedurePreparedBindingDigestV1(b WorkflowBinding) (string, error) {
	id, ok := strings.CutPrefix(b.DefinitionID, "wfl_task_plan_")
	if !ok || !verifiedProcedureOrdinaryPreparedBindingV1(ID(id), b) {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.verified-procedure.prepared-binding.v1", b)
}
func verifiedProcedureAssistPriorMatchesV1(prior Task, i VerifiedProcedureAssistIntentV1) bool {
	if i.Validate() != nil || !verifiedProcedurePreparedTaskOKV1(prior) || i.Receipt.TaskID != prior.ID || i.Receipt.OriginalRevision != prior.WorkflowBinding.AuthorizedRevision || i.Receipt.PreparedRevision != prior.Revision || i.Receipt.WorkflowID != prior.WorkflowBinding.WorkflowID || i.Receipt.PlanDigest != prior.WorkflowBinding.ReviewedPlanDigest || !i.PreparedUpdatedAt.Equal(prior.UpdatedAt) {
		return false
	}
	d, e := VerifiedProcedurePreparedTaskDigestV1(prior)
	b, be := VerifiedProcedurePreparedBindingDigestV1(*prior.WorkflowBinding)
	return e == nil && be == nil && d == i.Receipt.PreparedTaskDigest && b == i.Receipt.PreparedBindingDigest
}

func validateVerifiedProcedureAssistTaskV1(t Task) error {
	b := t.WorkflowBinding
	if t.SchemaVersion != VerifiedProcedureAssistSchemaVersionV1 || b == nil || b.PlanMode != VerifiedProcedureAssistBindingModeV1 || b.VerifiedProcedureAssist == nil || b.Attached || t.State != Active || t.Completion != nil {
		return ErrConflict
	}
	i := *b.VerifiedProcedureAssist
	if i.Validate() != nil || t.Revision != i.Receipt.PreparedRevision+1 || !verifiedProcedureNativeTimeV1(t.UpdatedAt) || !t.UpdatedAt.Equal(i.SelectedAt) {
		return ErrConflict
	}
	// Reconstruct only the exact prior prepared row. All other current fields
	// and immutable binding coordinates must agree with the reviewed receipt.
	prior := t
	prior.SchemaVersion = SchemaVersion
	prior.Revision = i.Receipt.PreparedRevision
	prior.UpdatedAt = i.PreparedUpdatedAt
	old := *b
	old.PlanMode = ""
	old.VerifiedProcedureAssist = nil
	prior.WorkflowBinding = &old
	if !verifiedProcedureAssistPriorMatchesV1(prior, i) {
		return ErrConflict
	}
	return nil
}

// Forms one next-CAS candidate only, retaining the previous revision for the
// existing storage convention. No persistent activation or execution here.
func (t *Task) ReserveVerifiedProcedureAssistV1(intent VerifiedProcedureAssistIntentV1) error {
	if t == nil || !verifiedProcedureAssistPriorMatchesV1(*t, intent) {
		return ErrConflict
	}
	next := *t
	binding := *t.WorkflowBinding
	copyIntent := intent
	binding.PlanMode = VerifiedProcedureAssistBindingModeV1
	binding.VerifiedProcedureAssist = &copyIntent
	next.SchemaVersion = VerifiedProcedureAssistSchemaVersionV1
	next.WorkflowBinding = &binding
	next.UpdatedAt = intent.SelectedAt
	persisted := next
	persisted.Revision++
	if validateVerifiedProcedureAssistTaskV1(persisted) != nil {
		return ErrConflict
	}
	*t = next
	return nil
}
func validateVerifiedProcedureAssistTransitionV1(previous, current Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if action != VerifiedProcedureAssistCASReserveV1 || assigned || previous.HasVerifiedProcedureAssistV1() || current.SchemaVersion != VerifiedProcedureAssistSchemaVersionV1 || current.Revision != previous.Revision+1 || current.ValidateSchema() != nil || current.WorkflowBinding == nil || current.WorkflowBinding.VerifiedProcedureAssist == nil {
		return ErrConflict
	}
	expected := previous
	if e := expected.ReserveVerifiedProcedureAssistV1(*current.WorkflowBinding.VerifiedProcedureAssist); e != nil {
		return ErrConflict
	}
	expected.Revision++
	if !reflect.DeepEqual(expected, current) {
		return ErrConflict
	}
	return nil
}
