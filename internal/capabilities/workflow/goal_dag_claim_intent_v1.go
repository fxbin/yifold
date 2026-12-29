package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	// GoalDAGClaimIntentEventSchemaV1 is reserved exclusively for a DAG original child creation.
	GoalDAGClaimIntentEventSchemaV1     uint32 = 12
	GoalDAGClaimWorkflowIDPrefixV1             = "wf_goal_dag_claim_v1_"
	MaxGoalDAGClaimIntentPayloadBytesV1        = 16 << 10
	goalDAGClaimIntentFieldV1                  = "goal_dag_claim_intent_v1"
	goalDAGIntentMaxNumberV1                   = 1<<53 - 1
)

const (
	GoalDAGNativeSelectedBindingModeV1 = "goal-dag-native-selected-claim-v1"
	GoalDAGNativeScopedOnlyModeV1      = "scoped_only"
	goalDAGNativeSelectedMaxEventsV1   = 256
)

// Comparable scalar extension to the existing schema12 marker. All fields are
// omitted for old file-grant markers. P0 accepts scoped-only; budget/combined
// require their distinct original Reviewer reservation path before activation.
type GoalDAGNativeSelectedClaimV1 struct {
	BindingMode               string `json:"binding_mode,omitempty"`
	SelectedMode              string `json:"selected_mode,omitempty"`
	SelectionDigest           string `json:"selection_digest,omitempty"`
	ParentMandateDigest       string `json:"parent_mandate_digest,omitempty"`
	ClaimSequence             uint64 `json:"claim_sequence,omitempty"`
	ClaimPreviousHash         string `json:"claim_previous_hash,omitempty"`
	ClaimEventHash            string `json:"claim_event_hash,omitempty"`
	ClaimedAt                 string `json:"claimed_at,omitempty"`
	ObservedParentSequence    uint64 `json:"observed_parent_sequence,omitempty"`
	ObservedParentRevision    uint64 `json:"observed_parent_revision,omitempty"`
	ObservedParentHead        string `json:"observed_parent_head,omitempty"`
	ObservedParentUpdatedAt   string `json:"observed_parent_updated_at,omitempty"`
	PreparedAt                string `json:"prepared_at,omitempty"`
	ExpiresAt                 string `json:"expires_at,omitempty"`
	RosterDigest              string `json:"roster_digest,omitempty"`
	NativeCoordinateDigest    string `json:"native_coordinate_digest,omitempty"`
	ScopedGrantDigest         string `json:"scoped_grant_digest,omitempty"`
	ScopedPermissionPinDigest string `json:"scoped_permission_pin_digest,omitempty"`
	WorkerRole                string `json:"worker_role,omitempty"`
	WorkerToolManifestDigest  string `json:"worker_tool_manifest_digest,omitempty"`
	WorkerMaxModelRequests    uint64 `json:"worker_max_model_requests,omitempty"`
	GoalDAGNativeWindowClaimFactsV2
}

func (m GoalDAGClaimIntentV1) HasNativeSelectedClaimV1() bool {
	return m.GoalDAGNativeSelectedClaimV1 != (GoalDAGNativeSelectedClaimV1{})
}

func goalDAGNativeSelectedTimeV1(s string) (time.Time, bool) {
	t, e := time.Parse(time.RFC3339Nano, s)
	return t, e == nil && !t.IsZero() && t.Location() == time.UTC && t.Format(time.RFC3339Nano) == s
}

func (m GoalDAGClaimIntentV1) nativeSelectedAtV1(at time.Time) bool {
	if m.SelectedMode == GoalDAGNativeWindowScopedModeV2 {
		return m.nativeWindowAtV2(at)
	}
	if !m.HasNativeSelectedClaimV1() {
		return true
	}
	prepared, pok := goalDAGNativeSelectedTimeV1(m.PreparedAt)
	expiry, eok := goalDAGNativeSelectedTimeV1(m.ExpiresAt)
	return pok && eok && !at.IsZero() && at.Location() == time.UTC && !at.Before(prepared) && at.Before(expiry)
}

// Reproduce the frozen B229 selection and B213 Worker-coordinate domains.
// This validates shape and exact internal framing, not actual parent/ledger
// existence or an owner. The live App must independently derive every field.
func (m GoalDAGClaimIntentV1) validNativeSelectedV1(workspace, session string) bool {
	if !m.HasNativeSelectedClaimV1() {
		return true
	}
	if m.SelectedMode == GoalDAGNativeWindowScopedModeV2 {
		return m.validNativeWindowV2(workspace, session)
	}
	if m.GoalDAGNativeWindowClaimFactsV2 != (GoalDAGNativeWindowClaimFactsV2{}) {
		return false
	}
	if m.BindingMode != GoalDAGNativeSelectedBindingModeV1 || m.SelectedMode != GoalDAGNativeScopedOnlyModeV1 || m.ParentMandateDigest != m.GrantDigest ||
		m.ClaimSequence < 4 || m.ClaimSequence > goalDAGNativeSelectedMaxEventsV1 || m.ObservedParentSequence < m.ClaimSequence || m.ObservedParentSequence > goalDAGNativeSelectedMaxEventsV1 ||
		m.GoalRevision >= goalDAGIntentMaxNumberV1-m.ObservedParentSequence || m.ObservedParentRevision != m.GoalRevision+1+m.ObservedParentSequence ||
		(m.ClaimSequence == m.ObservedParentSequence) != (m.ClaimEventHash == m.ObservedParentHead) ||
		m.ChildTaskRevision > goalDAGIntentMaxNumberV1-2 || m.WorkerRole != "worker" || m.WorkerMaxModelRequests == 0 || m.WorkerMaxModelRequests > m.MaxModelRequests || m.ScopedGrantDigest == m.ParentMandateDigest {
		return false
	}
	for _, d := range []string{m.SelectionDigest, m.ParentMandateDigest, m.ClaimPreviousHash, m.ClaimEventHash, m.ObservedParentHead, m.RosterDigest, m.NativeCoordinateDigest, m.ScopedGrantDigest, m.ScopedPermissionPinDigest, m.WorkerToolManifestDigest} {
		if !contract.ValidEvidenceDigest(d) {
			return false
		}
	}
	claimed, cok := goalDAGNativeSelectedTimeV1(m.ClaimedAt)
	observed, ook := goalDAGNativeSelectedTimeV1(m.ObservedParentUpdatedAt)
	prepared, pok := goalDAGNativeSelectedTimeV1(m.PreparedAt)
	expiry, eok := goalDAGNativeSelectedTimeV1(m.ExpiresAt)
	if !cok || !ook || !pok || !eok || observed.Before(claimed) || prepared.Before(observed) || !expiry.After(prepared) || expiry.Sub(claimed) > 24*time.Hour {
		return false
	}
	// Exact claim event subset: B190's optional Ask/park/scope/budget
	// members are absent on a native capacity claim. Cross-capability owner
	// verification remains App's responsibility.
	claim, e := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-claim.v1", struct {
		MandateDigest, GraphDigest, NodeDigest string
		TaskID                                 string
		Sequence                               uint64
		At                                     time.Time
	}{m.ParentMandateDigest, m.GraphDigest, m.NodeDigest, m.ChildTaskID, m.ClaimSequence, claimed})
	if e != nil || claim != m.ClaimDigest {
		return false
	}
	claimEvent, e := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", struct {
		Sequence     uint64    `json:"sequence"`
		PreviousHash string    `json:"previous_hash"`
		Kind         string    `json:"kind"`
		TaskID       string    `json:"task_id"`
		NodeDigest   string    `json:"node_digest"`
		ClaimDigest  string    `json:"claim_digest"`
		At           time.Time `json:"at"`
		EventHash    string    `json:"event_hash"`
	}{m.ClaimSequence, m.ClaimPreviousHash, "claim", m.ChildTaskID, m.NodeDigest, m.ClaimDigest, claimed, ""})
	if e != nil || claimEvent != m.ClaimEventHash {
		return false
	}
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: workspace, TaskID: m.ChildTaskID, TaskRevision: m.ChildTaskRevision + 2, SessionID: session, RunID: m.WorkerRunID, Role: m.WorkerRole, ConfigFingerprint: m.WorkerConfigFingerprint, ToolManifestDigest: m.WorkerToolManifestDigest}
	if !subject.Valid() {
		return false
	}
	coordinate, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              contract.ScopedPermissionSubjectV1
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{subject, m.WorkerCreationEventID, m.NodeDigest, m.ChildPhysicalScopeDigest, m.ReviewedPlanDigest, m.WorkerMaxModelRequests})
	if e != nil || coordinate != m.NativeCoordinateDigest {
		return false
	}
	selection, e := canonicaljson.Fingerprint("yifold.goal-dag.native-selected-claim.v1", struct {
		Mode                                                                                                     string
		ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
	}{m.SelectedMode, m.ParentMandateDigest, m.ObservedParentHead, m.ClaimDigest, m.ClaimEventHash, m.GraphDigest, m.NodeDigest, m.RosterDigest, m.NativeCoordinateDigest, m.ScopedGrantDigest, ""})
	return e == nil && selection == m.SelectionDigest
}

// GoalDAGClaimIntentV1 fixes the original prepared Task and parent claim plus
// the preallocated first Worker coordinates. It is not a live dispatch witness.
type GoalDAGClaimIntentV1 struct {
	Version                  int    `json:"version"`
	GoalID                   string `json:"goal_id"`
	GoalRevision             uint64 `json:"goal_revision"`
	ParentScopeDigest        string `json:"parent_scope_digest"`
	GraphDigest              string `json:"graph_digest"`
	GrantDigest              string `json:"grant_digest"`
	NodeDigest               string `json:"node_digest"`
	ClaimDigest              string `json:"claim_digest"`
	GoalCriterionID          string `json:"goal_criterion_id"`
	ChildCriterionID         string `json:"child_criterion_id"`
	ChildTaskID              string `json:"child_task_id"`
	ChildTaskRevision        uint64 `json:"child_task_revision"`
	PreparedRevision         uint64 `json:"prepared_revision"`
	PreparedTaskDigest       string `json:"prepared_task_digest"`
	BindingDigest            string `json:"binding_digest"`
	ChildPhysicalScopeDigest string `json:"child_physical_scope_digest"`
	ReviewedPlanDigest       string `json:"reviewed_plan_digest"`
	MaxModelRequests         uint64 `json:"max_model_requests"`
	WorkerRunID              string `json:"worker_run_id"`
	WorkerCreationEventID    string `json:"worker_creation_event_id"`
	WorkerConfigFingerprint  string `json:"worker_config_fingerprint"`
	GoalDAGNativeSelectedClaimV1
}

var goalDAGIntentRunIDV1 = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalDAGIntentCreationIDV1 = regexp.MustCompile(`^evt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// IsGoalDAGClaimWorkflowIDV1 reserves the entire namespace, including damaged suffixes.
func IsGoalDAGClaimWorkflowIDV1(id ID) bool {
	return strings.HasPrefix(string(id), GoalDAGClaimWorkflowIDPrefixV1)
}
func GoalDAGClaimWorkflowIDV1(claim string) ID {
	if !contract.ValidEvidenceDigest(claim) {
		return ""
	}
	return ID(GoalDAGClaimWorkflowIDPrefixV1 + strings.TrimPrefix(claim, "sha256:"))
}

func validGoalDAGClaimWorkflowIDV1(id ID) bool {
	return IsGoalDAGClaimWorkflowIDV1(id) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(string(id), GoalDAGClaimWorkflowIDPrefixV1))
}

// GoalDAGClaimPlanSHA256V1 uses the existing ordinary instance plan framing.
// It is separate from the user-reviewed Task plan digest in the claim intent.
func GoalDAGClaimPlanSHA256V1(steps []StepSpec, artifact, configuration string) string {
	body, err := json.Marshal(struct {
		Steps             []StepSpec `json:"steps"`
		TaskSHA256        string     `json:"task_sha256"`
		ConfigFingerprint string     `json:"config_fingerprint"`
	}{steps, artifact, configuration})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(body))
}

func validGoalDAGClaimIntentV1(id ID, workspace string, created RunCreatedPayload) bool {
	m := created.GoalDAGClaimIntent
	if m == nil || m.Version != 1 || id != GoalDAGClaimWorkflowIDV1(m.ClaimDigest) || !contract.ValidEvidenceDigest(workspace) ||
		!goalMemoryTaskID.MatchString(m.GoalID) || !goalMemoryTaskID.MatchString(m.ChildTaskID) || m.GoalID == m.ChildTaskID || m.ChildTaskID != created.TaskID || m.GoalRevision == 0 || m.GoalRevision > goalDAGIntentMaxNumberV1 || m.ChildTaskRevision == 0 || m.ChildTaskRevision >= goalDAGIntentMaxNumberV1 || m.PreparedRevision != m.ChildTaskRevision+1 ||
		!contract.ValidAcceptanceIdentifier(m.GoalCriterionID) || !contract.ValidAcceptanceIdentifier(m.ChildCriterionID) || m.ParentScopeDigest == m.ChildPhysicalScopeDigest || m.MaxModelRequests == 0 || m.MaxModelRequests > goalDAGIntentMaxNumberV1 ||
		!goalDAGIntentRunIDV1.MatchString(m.WorkerRunID) || !goalDAGIntentCreationIDV1.MatchString(m.WorkerCreationEventID) || !goalMemorySessionID.MatchString(created.SessionID) ||
		created.AuthorizationSource != TaskWorkflowAuthorization || created.HostLaunch != nil || created.GoalWorkerMemoryIntent != nil || created.ManualSkillStartIntent != nil || created.ManualSkillReferenceStartIntent != nil || created.Task != (StepIO{}) || created.Definition == nil || created.Definition.Validate() != nil || created.Definition.ID != DefinitionID("wfl_task_plan_"+m.ChildTaskID) || created.Definition.Artifact.TruncatedPreview != "" ||
		created.PlanSHA256 != GoalDAGClaimPlanSHA256V1(created.Steps, created.Definition.Artifact.SHA256, created.ConfigFingerprint) {
		return false
	}
	for _, d := range []string{m.ParentScopeDigest, m.GraphDigest, m.GrantDigest, m.NodeDigest, m.ClaimDigest, m.PreparedTaskDigest, m.BindingDigest, m.ChildPhysicalScopeDigest, m.ReviewedPlanDigest, m.WorkerConfigFingerprint, created.Definition.Artifact.SHA256, created.ConfigFingerprint, created.PlanSHA256} {
		if !contract.ValidEvidenceDigest(d) {
			return false
		}
	}
	if !m.validNativeSelectedV1(workspace, created.SessionID) {
		return false
	}
	ids := [...]string{"worker", "program", "review", "accept"}
	kinds := [...]string{StepKindExecute, StepKindVerify, StepKindReview, StepKindAccept}
	if len(created.Steps) != len(ids) {
		return false
	}
	for i, step := range created.Steps {
		if step.ID != ids[i] || step.Index != i || step.Kind != kinds[i] || step.MaxAttempts != 1 || step.RetryFrom != "" {
			return false
		}
		if i == 1 {
			if !slices.Equal(step.Inputs, []string{"worker"}) {
				return false
			}
		} else if len(step.Inputs) != 0 {
			return false
		}
	}
	return true
}

func goalDAGClaimIntentVersionV1(draft EventDraft, seq uint64, prevHash string) (uint32, error) {
	bad := errors.New("invalid Goal DAG claim creation")
	if draft.Type != EventRunCreated || seq != 1 || prevHash != GenesisHash || !validGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > MaxGoalDAGClaimIntentPayloadBytesV1 || !utf8.Valid(draft.Payload) {
		return 0, bad
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(draft.Payload)
	var created RunCreatedPayload
	if err != nil || json.Unmarshal(normalized, &created) != nil || !validGoalDAGClaimIntentV1(draft.WorkflowID, draft.WorkspaceHash, created) || !created.GoalDAGClaimIntent.nativeSelectedAtV1(draft.OccurredAt) {
		return 0, bad
	}
	typed, err := canonicaljson.Marshal(created)
	if err != nil || !bytes.Equal(normalized, typed) {
		return 0, bad
	}
	return GoalDAGClaimIntentEventSchemaV1, nil
}

// ValidateGoalDAGClaimDefinitionV1 binds the exact reviewed definition bytes and
// creation metadata; caller must independently verify the prepared Task and live parent receipts.
func ValidateGoalDAGClaimDefinitionV1(event Event, definitionJSON []byte) error {
	bad := errors.New("goal DAG claim definition mismatch")
	if event.SchemaVersion != GoalDAGClaimIntentEventSchemaV1 || ValidateOrdinaryEventSchema(event) != nil || len(definitionJSON) == 0 || len(definitionJSON) > MaxDefinitionArtifactBytes {
		return bad
	}
	var created RunCreatedPayload
	if json.Unmarshal(event.Payload, &created) != nil || !validGoalDAGClaimIntentV1(event.WorkflowID, event.WorkspaceHash, created) {
		return bad
	}
	ref := created.Definition
	if int64(len(definitionJSON)) != ref.Artifact.Bytes || fmt.Sprintf("sha256:%x", sha256.Sum256(definitionJSON)) != ref.Artifact.SHA256 {
		return bad
	}
	var def Definition
	decoder := json.NewDecoder(bytes.NewReader(definitionJSON))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&def) != nil || decoder.Decode(&struct{}{}) != io.EOF || def.Validate() != nil || ValidateStageModelBudgetArtifactV1(definitionJSON, def) != nil || def.ID != ref.ID || def.Revision != ref.Revision || def.WorkspaceHash != event.WorkspaceHash || def.Verification == nil || def.PlanMode != "" || def.ParallelBudgets != nil || def.ProjectedBaseline != nil || def.IssueSourceDigest != "" || def.MaxModelRequests != created.GoalDAGClaimIntent.MaxModelRequests || len(def.Nodes) != len(created.Steps) {
		return bad
	}
	if m := created.GoalDAGClaimIntent; m.HasNativeSelectedClaimV1() {
		limit, _, e := def.StageModelRequestLimitV1("worker")
		if e != nil || limit != m.WorkerMaxModelRequests || def.Nodes[0].CapabilityProfile != CapabilityProfileFileEditOnly || def.ApprovalWaitSeconds != 0 {
			return bad
		}
		if m.SelectedMode == GoalDAGNativeWindowScopedModeV2 {
			review, partitioned, e := def.StageModelRequestLimitV1("review")
			if e != nil || !partitioned || review != m.ReviewerMaxModelRequests {
				return bad
			}
		}
	}
	for i, n := range def.Nodes {
		s := created.Steps[i]
		if n.ID != s.ID || n.Kind != s.Kind || n.MaxAttempts != s.MaxAttempts || n.RetryFrom != s.RetryFrom || !slices.Equal(n.Inputs, s.Inputs) {
			return bad
		}
	}
	return nil
}
