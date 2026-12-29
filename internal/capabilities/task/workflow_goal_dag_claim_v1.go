// [INPUT]: 原普通未绑定子 Task 与父 Goal 一次性领取、原审阅计划的冻结坐标。
// [OUTPUT]: 专属 prepared-only 绑定与严格 CAS 形状；没有运行、挂接或验收权限。
// [POS]: 本地领域证据，App 后续须在父/子原锁分别冷查实际 claim/grant 和当前计划。
package task

import (
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	// New clients retain the claim; older clients reject schema9, not discard it.
	GoalDAGClaimSchemaVersionV1                                          = 9
	GoalDAGClaimBindingModeV1                                            = "goal-dag-claim-v1"
	GoalDAGNativeClaimBindingModeV1                                      = "goal-dag-native-claim-v1"
	GoalDAGNativeSelectedClaimBindingModeV1                              = "goal-dag-native-selected-claim-v1"
	goalDAGClaimWorkflowPrefixV1                                         = "wf_goal_dag_claim_v1_"
	GoalDAGClaimCASPrepareV1                GoalParallelBatchCASActionV1 = "prepare_goal_dag_claim_v1"
	GoalDAGClaimCASAttachV1                 GoalParallelBatchCASActionV1 = "attach_goal_dag_claim_v1"
	GoalDAGNativeSelectedClaimCASAttachV1   GoalParallelBatchCASActionV1 = "attach_goal_dag_native_selected_claim_v1"
	goalDAGClaimMaxIntegerV1                                             = 1<<53 - 1
)

var goalDAGClaimTaskIDV1 = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// GoalDAGClaimBindingV1 binds only the original child row and exact reviewed
// claim references. Matching digests do not authenticate a grant, prove an
// observed predecessor, or authorize preparation/attachment by themselves.
type GoalDAGClaimBindingV1 struct {
	Version                  int                               `json:"version"`
	GoalID                   ID                                `json:"goal_id"`
	GoalRevision             uint64                            `json:"goal_revision"`
	ParentScopeDigest        string                            `json:"parent_scope_digest"`
	ParentTaskDigest         string                            `json:"parent_task_digest"`
	ParentAcceptanceDigest   string                            `json:"parent_acceptance_digest"`
	GraphDigest              string                            `json:"graph_digest"`
	GrantDigest              string                            `json:"grant_digest"`
	NodeDigest               string                            `json:"node_digest"`
	ClaimDigest              string                            `json:"claim_digest"`
	GoalCriterionID          string                            `json:"goal_criterion_id"`
	ChildCriterionID         string                            `json:"child_criterion_id"`
	ChildTaskID              ID                                `json:"child_task_id"`
	ChildTaskRevision        uint64                            `json:"child_task_revision"`
	ChildTaskDigest          string                            `json:"child_task_digest"`
	ChildUpdatedAt           time.Time                         `json:"child_updated_at"`
	ChildWorkspaceHash       string                            `json:"child_workspace_hash"`
	ChildStateScopeHash      string                            `json:"child_state_scope_hash"`
	ChildPhysicalScopeDigest string                            `json:"child_physical_scope_digest"`
	ChildAcceptanceDigest    string                            `json:"child_acceptance_digest"`
	DefinitionID             string                            `json:"definition_id"`
	DefinitionRevision       uint64                            `json:"definition_revision"`
	DefinitionArtifact       contract.Ref                      `json:"definition_artifact"`
	PlanDigest               string                            `json:"plan_digest"`
	ConfigFingerprint        string                            `json:"config_fingerprint"`
	MaxModelRequests         uint64                            `json:"max_model_requests"`
	NativeParent             *GoalDAGNativeParentClaimAnchorV1 `json:"native_parent_v1,omitempty"`
	Attachment               *GoalDAGClaimAttachmentV1         `json:"attachment_v1,omitempty"`
}

// GoalDAGClaimAttachmentV1 freezes exactly the original schema12 creation and
// the prepared Task coordinates. The source event and live claim are verified
// by App, not inferred from these digests. No Run, recovery or acceptance authority.
type GoalDAGClaimAttachmentV1 struct {
	Version                         int                              `json:"version"`
	PreparedRevision                uint64                           `json:"prepared_revision"`
	PreparedUpdatedAt               time.Time                        `json:"prepared_updated_at"`
	PreparedTaskDigest              string                           `json:"prepared_task_digest"`
	BindingDigest                   string                           `json:"binding_digest"`
	CreatedSequence                 uint64                           `json:"created_sequence"`
	CreatedEventID                  string                           `json:"created_event_id"`
	CreatedAt                       time.Time                        `json:"created_at"`
	CreatedEventHash                string                           `json:"created_event_hash"`
	CreatedMarkerDigest             string                           `json:"created_marker_digest"`
	SessionID                       string                           `json:"session_id"`
	WorkerRunID                     string                           `json:"worker_run_id"`
	WorkerCreationEventID           string                           `json:"worker_creation_event_id"`
	WorkerConfigFingerprint         string                           `json:"worker_config_fingerprint"`
	NativeSelectedMode              GoalDAGNativeSelectedModeV1      `json:"native_selected_mode,omitempty"`
	NativeSelectionDigest           string                           `json:"native_selection_digest,omitempty"`
	NativeWorkerCoordinateDigest    string                           `json:"native_worker_coordinate_digest,omitempty"`
	NativeScopedPermissionPinDigest string                           `json:"native_scoped_permission_pin_digest,omitempty"`
	NativeWorkerRole                string                           `json:"native_worker_role,omitempty"`
	WindowV2                        *GoalDAGNativeWindowAttachmentV2 `json:"window_v2,omitempty"`
}

var goalDAGAttachWorkflowEventIDV1 = regexp.MustCompile(`^wfe_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalDAGAttachSessionIDV1 = regexp.MustCompile(`^session_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalDAGAttachRunIDV1 = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalDAGAttachCreationIDV1 = regexp.MustCompile(`^evt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// One common factual scope-pin framing for the selected Workflow/Task/Run
// references. Actual ledger existence and ownership remain App proofs.
func GoalDAGNativeScopedPermissionPinDigestV1(p GoalDAGParentScopedPermissionPinV1, g contract.ScopedPermissionGrantV1) (string, error) {
	if g.Validate() != nil || !p.valid(g) {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.native-scoped-permission-pin.v1", p)
}

// Exact factual shared ledger pin domain; not a live owner, authority or file
// availability. App must rederive it from the actual original parent and ledger.
func GoalDAGNativeSharedOutputPinDigestV1(p GoalDAGParentSharedOutputPinV1, parent GoalDAGParentCapacityMandateV1, m GoalDAGParentSharedOutputMandateV1) (string, error) {
	if parent.Validate() != nil || !m.valid(parent, m.ApprovedAt) || !p.valid(parent.Graph.GoalID, m) {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.native-shared-output-pin.v1", p)
}

func (a GoalDAGClaimAttachmentV1) validNativeSelected(d *GoalDAGClaimBindingV1) bool {
	if a.WindowV2 != nil || d.NativeParent != nil && (d.NativeParent.WindowV2 != nil || d.NativeParent.SelectedMode == GoalDAGNativeWindowScopedV2) {
		return a.validWindowV2(d)
	}
	if d.NativeParent == nil {
		return a.NativeSelectedMode == "" && a.NativeSelectionDigest == "" && a.NativeWorkerCoordinateDigest == "" && a.NativeScopedPermissionPinDigest == "" && a.NativeWorkerRole == ""
	}
	n := d.NativeParent
	return n.SelectedMode == GoalDAGNativeScopedOnlyV1 && a.NativeSelectedMode == n.SelectedMode && a.NativeSelectionDigest == n.SelectionDigest && a.NativeWorkerCoordinateDigest == n.NativeCoordinateDigest &&
		contract.ValidEvidenceDigest(a.NativeScopedPermissionPinDigest) && a.NativeWorkerRole == "worker" &&
		a.PreparedUpdatedAt.Equal(n.PreparedAt) && a.CreatedAt.Before(n.ExpiresAt) &&
		a.SessionID == n.Worker.SessionID && a.WorkerRunID == n.Worker.RunID && a.WorkerCreationEventID == n.Worker.CreationEventID && a.WorkerConfigFingerprint == n.Worker.ConfigFingerprint
}

func (a GoalDAGClaimAttachmentV1) valid(d *GoalDAGClaimBindingV1) bool {
	if d == nil || a.Version != 1 || a.PreparedRevision != d.ChildTaskRevision+1 || a.PreparedRevision >= goalDAGClaimMaxIntegerV1 || a.PreparedUpdatedAt.IsZero() || a.PreparedUpdatedAt.Location() != time.UTC || a.PreparedUpdatedAt.Before(d.ChildUpdatedAt) || a.CreatedAt.IsZero() || a.CreatedAt.Location() != time.UTC || a.CreatedAt.Before(a.PreparedUpdatedAt) || a.CreatedSequence != 1 || !goalDAGAttachWorkflowEventIDV1.MatchString(a.CreatedEventID) || !goalDAGAttachSessionIDV1.MatchString(a.SessionID) || !goalDAGAttachRunIDV1.MatchString(a.WorkerRunID) || !goalDAGAttachCreationIDV1.MatchString(a.WorkerCreationEventID) {
		return false
	}
	if !a.validNativeSelected(d) {
		return false
	}
	for _, digest := range []string{a.PreparedTaskDigest, a.BindingDigest, "sha256:" + a.CreatedEventHash, a.CreatedMarkerDigest, a.WorkerConfigFingerprint} {
		if !contract.ValidEvidenceDigest(digest) {
			return false
		}
	}
	return true
}

// GoalDAGClaimWorkflowIDV1 is a reserved identity distinct from ordinary
// reviewed, recurring, and parallel workflows. No Workflow is created here.
func GoalDAGClaimWorkflowIDV1(digest string) string {
	if !contract.ValidEvidenceDigest(digest) {
		return ""
	}
	return goalDAGClaimWorkflowPrefixV1 + strings.TrimPrefix(digest, "sha256:")
}

// HasGoalDAGClaimV1 recognizes reserved mode, prefix or field including malformed
// declarations. None may be reclassified as an ordinary binding.
func (b *WorkflowBinding) HasGoalDAGClaimV1() bool {
	return b != nil && (b.GoalDAGClaim != nil || b.PlanMode == GoalDAGClaimBindingModeV1 || b.PlanMode == GoalDAGNativeClaimBindingModeV1 || b.PlanMode == GoalDAGNativeSelectedClaimBindingModeV1 || b.PlanMode == GoalDAGNativeWindowClaimBindingModeV2 || strings.HasPrefix(b.WorkflowID, goalDAGClaimWorkflowPrefixV1))
}

func (t Task) hasGoalDAGClaimV1() bool {
	return t.SchemaVersion == GoalDAGClaimSchemaVersionV1 || t.WorkflowBinding.HasGoalDAGClaimV1()
}

func (b *WorkflowBinding) ValidateGoalDAGClaimV1() error {
	if !b.HasGoalDAGClaimV1() {
		return nil
	}
	d := b.GoalDAGClaim
	if d == nil || d.Version != 1 || b.PlanMode != goalDAGClaimBindingModeV1(d.NativeParent) || b.GoalParallelBatch != nil || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil ||
		b.PreparedGoalSequenceDigest != "" || b.GoalSequenceDigest != "" || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || b.ReworkAttempts != 0 || b.Attached != (d.Attachment != nil) ||
		!goalDAGClaimTaskIDV1.MatchString(string(d.GoalID)) || !goalDAGClaimTaskIDV1.MatchString(string(d.ChildTaskID)) || d.GoalID == d.ChildTaskID ||
		d.GoalRevision == 0 || d.GoalRevision > goalDAGClaimMaxIntegerV1 || d.ChildTaskRevision == 0 || d.ChildTaskRevision >= goalDAGClaimMaxIntegerV1 || d.ChildTaskRevision != b.AuthorizedRevision ||
		d.ChildUpdatedAt.IsZero() || d.ChildUpdatedAt.Location() != time.UTC || !contract.ValidAcceptanceIdentifier(d.GoalCriterionID) || !contract.ValidAcceptanceIdentifier(d.ChildCriterionID) ||
		d.ParentScopeDigest == d.ChildPhysicalScopeDigest || d.DefinitionID != "wfl_task_plan_"+string(d.ChildTaskID) || d.DefinitionID != b.DefinitionID ||
		d.DefinitionRevision == 0 || d.DefinitionRevision > goalDAGClaimMaxIntegerV1 || d.DefinitionRevision != b.DefinitionRevision ||
		!reflect.DeepEqual(d.DefinitionArtifact, b.DefinitionArtifact) || d.DefinitionArtifact.Bytes <= 0 || d.DefinitionArtifact.Bytes > 512*1024 || d.DefinitionArtifact.MediaType != "application/json" || d.DefinitionArtifact.TruncatedPreview != "" ||
		d.PlanDigest != b.ReviewedPlanDigest || d.ConfigFingerprint != b.ConfigFingerprint || d.MaxModelRequests == 0 || d.MaxModelRequests > goalDAGClaimMaxIntegerV1 || d.MaxModelRequests != b.MaxModelRequests ||
		b.WorkflowID != GoalDAGClaimWorkflowIDV1(d.ClaimDigest) || (d.Attachment != nil && !d.Attachment.valid(d)) {
		return ErrConflict
	}
	if d.NativeParent != nil && !d.NativeParent.valid(d) {
		return ErrConflict
	}
	for _, x := range []string{d.ParentScopeDigest, d.ParentTaskDigest, d.ParentAcceptanceDigest, d.GraphDigest, d.GrantDigest, d.NodeDigest, d.ClaimDigest, d.ChildTaskDigest, d.ChildWorkspaceHash, d.ChildStateScopeHash, d.ChildPhysicalScopeDigest, d.ChildAcceptanceDigest, d.DefinitionArtifact.SHA256, d.PlanDigest, d.ConfigFingerprint} {
		if !contract.ValidEvidenceDigest(x) {
			return ErrConflict
		}
	}
	return nil
}

// GoalDAGChildTaskDigestV1 reproduces the B118 canonical original Task identity,
// not a claim view or a purported current completed Task.
func GoalDAGChildTaskDigestV1(t Task) (string, error) {
	if t.SchemaVersion != SchemaVersion || t.WorkflowBinding != nil || t.State != Active || t.Completion != nil || t.Definition.IssueSource != nil || t.GoalAggregateAcceptance != nil || t.WorkerDecisionThroughReviewAcceptance != nil ||
		!goalDAGClaimTaskIDV1.MatchString(string(t.ID)) || !contract.ValidEvidenceDigest(t.WorkspaceHash) || t.Revision == 0 || t.Revision >= goalDAGClaimMaxIntegerV1 || t.UpdatedAt.IsZero() || t.UpdatedAt.Location() != time.UTC || t.ValidateSchema() != nil {
		return "", ErrConflict
	}
	if _, structured, e := t.Definition.Contract(); e != nil || !structured {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.task.v1", t)
}

func validateGoalDAGClaimTaskV1(t Task) error {
	b := t.WorkflowBinding
	if t.SchemaVersion != GoalDAGClaimSchemaVersionV1 || !b.HasGoalDAGClaimV1() || b.ValidateGoalDAGClaimV1() != nil || t.Definition.IssueSource != nil || t.GoalAggregateAcceptance != nil || t.WorkerDecisionThroughReviewAcceptance != nil || t.State != Active || t.Completion != nil {
		return ErrConflict
	}
	d := b.GoalDAGClaim
	if d.NativeParent != nil {
		at := d.NativeParent.PreparedAt
		if b.Attached {
			at = d.Attachment.CreatedAt
		}
		if !t.UpdatedAt.Equal(at) {
			return ErrConflict
		}
	}
	revision := d.ChildTaskRevision + 1
	if b.Attached {
		revision++
	}
	if t.ID != d.ChildTaskID || t.WorkspaceHash != d.ChildWorkspaceHash || t.Revision != revision || t.Definition.AcceptanceDigest != d.ChildAcceptanceDigest || t.UpdatedAt.Before(d.ChildUpdatedAt) || t.UpdatedAt.Location() != time.UTC {
		return ErrConflict
	}
	c, structured, e := t.Definition.Contract()
	if e != nil || !structured {
		return ErrConflict
	}
	found := false
	for _, criterion := range c.Criteria {
		if criterion.ID == d.ChildCriterionID && criterion.Required {
			found = true
		}
	}
	if !found {
		return ErrConflict
	}
	prior := t
	prior.SchemaVersion = SchemaVersion
	prior.Revision = d.ChildTaskRevision
	prior.UpdatedAt = d.ChildUpdatedAt
	prior.WorkflowBinding = nil
	digest, e := GoalDAGChildTaskDigestV1(prior)
	if e != nil || digest != d.ChildTaskDigest {
		return ErrConflict
	}
	if b.Attached {
		a := d.Attachment
		if t.UpdatedAt.Before(a.CreatedAt) {
			return ErrConflict
		}
		// Re-create only the exact prepared row, removing the optional attachment reference.
		prepared := t
		prepared.Revision = a.PreparedRevision
		prepared.UpdatedAt = a.PreparedUpdatedAt
		binding := *b
		claim := *d
		claim.Attachment = nil
		binding.GoalDAGClaim = &claim
		binding.Attached = false
		prepared.WorkflowBinding = &binding
		taskDigest, e := GoalDAGPreparedTaskDigestV1(prepared)
		bindingDigest, be := GoalDAGPreparedBindingDigestV1(binding)
		if e != nil || be != nil || taskDigest != a.PreparedTaskDigest || bindingDigest != a.BindingDigest {
			return ErrConflict
		}
	}
	return nil
}

// PrepareGoalDAGClaimV1 forms the next local CAS candidate. Caller must already
// have independently reread the parent receipt, original child and exact plan.
// A separate dedicated attachment reference is allowed only after App verifies the original creation; no Complete method exists.
func (t *Task) PrepareGoalDAGClaimV1(b WorkflowBinding) error {
	if b.GoalDAGClaim != nil && b.GoalDAGClaim.NativeParent != nil {
		return ErrConflict
	}
	return t.prepareGoalDAGClaimCandidateV1(b)
}

func (t *Task) prepareGoalDAGClaimCandidateV1(b WorkflowBinding) error {
	if t == nil {
		return ErrConflict
	}
	digest, e := GoalDAGChildTaskDigestV1(*t)
	if e != nil || !b.HasGoalDAGClaimV1() || b.ValidateGoalDAGClaimV1() != nil || b.Attached || b.GoalDAGClaim.Attachment != nil || b.GoalDAGClaim.ChildTaskDigest != digest || b.GoalDAGClaim.ChildTaskRevision != t.Revision || !b.GoalDAGClaim.ChildUpdatedAt.Equal(t.UpdatedAt) {
		return ErrConflict
	}
	copyBinding := b
	value := *b.GoalDAGClaim
	if value.NativeParent != nil {
		native := *value.NativeParent
		if native.WindowV2 != nil {
			w := *native.WindowV2
			native.WindowV2 = &w
		}
		value.NativeParent = &native
	}
	copyBinding.GoalDAGClaim = &value
	next := *t
	next.SchemaVersion = GoalDAGClaimSchemaVersionV1
	next.WorkflowBinding = &copyBinding
	if value.NativeParent != nil {
		next.UpdatedAt = value.NativeParent.PreparedAt
	}
	validated := next
	validated.Revision++
	if validateGoalDAGClaimTaskV1(validated) != nil {
		return ErrConflict
	}
	*t = next
	return nil
}

// GoalDAGPreparedTaskDigestV1 and GoalDAGPreparedBindingDigestV1 reproduce the
// original same-invocation prepared witness framing, not a purported attached row.
func GoalDAGPreparedTaskDigestV1(t Task) (string, error) {
	if t.WorkflowBinding == nil || t.WorkflowBinding.Attached || validateGoalDAGClaimTaskV1(t) != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.prepared-task.v1", t)
}
func GoalDAGPreparedBindingDigestV1(b WorkflowBinding) (string, error) {
	if !b.HasGoalDAGClaimV1() || b.Attached || b.ValidateGoalDAGClaimV1() != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.claim-binding.v1", b)
}

// AttachGoalDAGClaimV1 forms only the dedicated next CAS candidate. App must
// independently read the actual original WorkflowCreated, marker, definition and
// live parent/child witness first. This method cannot create or start a Workflow.
func (t *Task) AttachGoalDAGClaimV1(a GoalDAGClaimAttachmentV1) error {
	if t == nil || t.WorkflowBinding != nil && t.WorkflowBinding.GoalDAGClaim != nil && t.WorkflowBinding.GoalDAGClaim.NativeParent != nil {
		return ErrConflict
	}
	td, e := GoalDAGPreparedTaskDigestV1(*t)
	if e != nil {
		return ErrConflict
	}
	b := t.WorkflowBinding
	bd, e := GoalDAGPreparedBindingDigestV1(*b)
	if e != nil || !a.valid(b.GoalDAGClaim) || a.PreparedRevision != t.Revision || !a.PreparedUpdatedAt.Equal(t.UpdatedAt) || a.PreparedTaskDigest != td || a.BindingDigest != bd {
		return ErrConflict
	}
	next := *t
	binding := *b
	claim := *b.GoalDAGClaim
	pin := a
	claim.Attachment = &pin
	binding.GoalDAGClaim = &claim
	binding.Attached = true
	next.WorkflowBinding = &binding
	validated := next
	validated.UpdatedAt = a.CreatedAt
	validated.Revision++
	if validateGoalDAGClaimTaskV1(validated) != nil {
		return ErrConflict
	}
	*t = next
	return nil
}

// AttachGoalDAGNativeSelectedClaimV1 constructs only the selected original
// schema9 next-row candidate. A trusted App must prove actual dedicated
// Workflow creation, exact parent scope/ledger and entire live cohort first.
func (t *Task) AttachGoalDAGNativeSelectedClaimV1(a GoalDAGClaimAttachmentV1) error {
	if t == nil || t.WorkflowBinding == nil || t.WorkflowBinding.GoalDAGClaim == nil || t.WorkflowBinding.GoalDAGClaim.NativeParent == nil ||
		t.WorkflowBinding.PlanMode != GoalDAGNativeSelectedClaimBindingModeV1 || t.WorkflowBinding.GoalDAGClaim.NativeParent.SelectedMode != GoalDAGNativeScopedOnlyV1 || t.WorkflowBinding.Attached {
		return ErrConflict
	}
	td, e := GoalDAGPreparedTaskDigestV1(*t)
	b := t.WorkflowBinding
	bd, be := GoalDAGPreparedBindingDigestV1(*b)
	if e != nil || be != nil || !a.valid(b.GoalDAGClaim) || a.PreparedRevision != t.Revision || !a.PreparedUpdatedAt.Equal(t.UpdatedAt) || a.PreparedTaskDigest != td || a.BindingDigest != bd {
		return ErrConflict
	}
	next := *t
	binding := *b
	claim := *b.GoalDAGClaim
	pin := a
	claim.Attachment = &pin
	binding.GoalDAGClaim = &claim
	binding.Attached = true
	next.WorkflowBinding = &binding
	next.UpdatedAt = a.CreatedAt
	validated := next
	validated.Revision++
	if validateGoalDAGClaimTaskV1(validated) != nil {
		return ErrConflict
	}
	*t = next
	return nil
}

// Existing attached Task digest domain; only exact valid selected attached
// rows are accepted here, not a claimed digest or a generic current row.
func GoalDAGNativeSelectedAttachedTaskDigestV1(t Task) (string, error) {
	if t.WorkflowBinding == nil || !t.WorkflowBinding.Attached || t.WorkflowBinding.PlanMode != GoalDAGNativeSelectedClaimBindingModeV1 || validateGoalDAGClaimTaskV1(t) != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.attached-task.v1", t)
}

func validateGoalDAGClaimAttachmentTransitionV1(previous, current Task, assigned bool) error {
	if assigned || previous.SchemaVersion != GoalDAGClaimSchemaVersionV1 || current.SchemaVersion != GoalDAGClaimSchemaVersionV1 || previous.WorkflowBinding == nil || previous.WorkflowBinding.Attached || current.WorkflowBinding == nil || !current.WorkflowBinding.Attached || current.ValidateSchema() != nil || previous.Revision+1 != current.Revision || previous.ID != current.ID || previous.WorkspaceHash != current.WorkspaceHash {
		return ErrConflict
	}
	a := current.WorkflowBinding.GoalDAGClaim.Attachment
	td, e := GoalDAGPreparedTaskDigestV1(previous)
	bd, be := GoalDAGPreparedBindingDigestV1(*previous.WorkflowBinding)
	if e != nil || be != nil || a == nil || a.PreparedTaskDigest != td || a.BindingDigest != bd || a.PreparedRevision != previous.Revision || !a.PreparedUpdatedAt.Equal(previous.UpdatedAt) {
		return ErrConflict
	}
	// Only attach bit, exact optional receipt, revision and UTC update time change.
	expected := previous
	expected.Revision = current.Revision
	expected.UpdatedAt = current.UpdatedAt
	binding := *previous.WorkflowBinding
	claim := *binding.GoalDAGClaim
	pin := *a
	claim.Attachment = &pin
	binding.GoalDAGClaim = &claim
	binding.Attached = true
	expected.WorkflowBinding = &binding
	if !reflect.DeepEqual(expected, current) {
		return ErrConflict
	}
	return nil
}

func validateGoalDAGClaimTransitionV1(previous, current Task, assigned bool, action GoalParallelBatchCASActionV1) error {
	if action == GoalDAGClaimCASAttachV1 || action == GoalDAGNativeSelectedClaimCASAttachV1 || action == GoalDAGNativeWindowClaimCASAttachV2 {
		native := func(t Task) bool {
			return t.WorkflowBinding != nil && t.WorkflowBinding.GoalDAGClaim != nil && t.WorkflowBinding.GoalDAGClaim.NativeParent != nil
		}
		selected := func(t Task) bool {
			return native(t) && t.WorkflowBinding.PlanMode == GoalDAGNativeSelectedClaimBindingModeV1 && t.WorkflowBinding.GoalDAGClaim.NativeParent.SelectedMode == GoalDAGNativeScopedOnlyV1
		}
		if action == GoalDAGClaimCASAttachV1 && (native(previous) || native(current)) || action == GoalDAGNativeSelectedClaimCASAttachV1 && (!selected(previous) || !selected(current)) || action == GoalDAGNativeWindowClaimCASAttachV2 && (!goalDAGNativeWindowTaskV2(previous) || !goalDAGNativeWindowTaskV2(current)) {
			return ErrConflict
		}
		return validateGoalDAGClaimAttachmentTransitionV1(previous, current, assigned)
	}
	if (action != GoalDAGClaimCASPrepareV1 && action != GoalDAGNativeWindowClaimCASPrepareV2) || assigned || previous.hasGoalDAGClaimV1() || previous.SchemaVersion != SchemaVersion || current.SchemaVersion != GoalDAGClaimSchemaVersionV1 || current.ValidateSchema() != nil || current.WorkflowBinding.Attached || previous.Revision+1 != current.Revision || previous.ID != current.ID || previous.WorkspaceHash != current.WorkspaceHash {
		return ErrConflict
	}
	window := current.WorkflowBinding.GoalDAGClaim.NativeParent != nil && current.WorkflowBinding.GoalDAGClaim.NativeParent.WindowV2 != nil
	if window != (action == GoalDAGNativeWindowClaimCASPrepareV2) {
		return ErrConflict
	}
	digest, e := GoalDAGChildTaskDigestV1(previous)
	if e != nil || digest != current.WorkflowBinding.GoalDAGClaim.ChildTaskDigest || !previous.UpdatedAt.Equal(current.WorkflowBinding.GoalDAGClaim.ChildUpdatedAt) {
		return ErrConflict
	}
	// Compare the original row reconstructed by schema9 validation, not just the
	// caller's digest. Only schema/binding/revision/time are allowed to change.
	expected := previous
	expected.SchemaVersion = current.SchemaVersion
	expected.Revision = current.Revision
	expected.UpdatedAt = current.UpdatedAt
	expected.WorkflowBinding = current.WorkflowBinding
	if !reflect.DeepEqual(expected, current) {
		return ErrConflict
	}
	return nil
}
