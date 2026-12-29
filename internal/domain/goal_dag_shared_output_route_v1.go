package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	GoalDAGSharedOutputRouteFieldV1     = "goal_dag_shared_output_route_v1"
	GoalDAGSharedOutputAdmissionFieldV1 = "goal_dag_shared_output_admission_v1"
	GoalDAGSharedOutputOnlyModeV1       = "shared_output_only"
	GoalDAGSharedOutputCombinedModeV1   = "combined"
	GoalDAGSharedOutputWorkerRoleV1     = "worker"
	GoalDAGSharedOutputReviewerRoleV1   = "reviewer"
)

var ErrGoalDAGSharedOutputAdmissionV1 = errors.New("original goal DAG shared-output admission unproved")

// The route is a factual reference to the original selected parent and member.
// It cannot authenticate the physical ledger, the live host, or permission.
type GoalDAGSharedOutputRouteV1 struct {
	Version                      uint32    `json:"version"`
	SelectedMode                 string    `json:"selected_mode"`
	SelectionDigest              string    `json:"selection_digest"`
	GoalID                       string    `json:"goal_id"`
	GoalRevision                 uint64    `json:"goal_revision"`
	ParentScopeDigest            string    `json:"parent_scope_digest"`
	ParentMandateDigest          string    `json:"parent_mandate_digest"`
	GraphDigest                  string    `json:"graph_digest"`
	NodeDigest                   string    `json:"node_digest"`
	ClaimDigest                  string    `json:"claim_digest"`
	ClaimSequence                uint64    `json:"claim_sequence"`
	ClaimEventHash               string    `json:"claim_event_hash"`
	ObservedParentSequence       uint64    `json:"observed_parent_sequence"`
	ObservedParentRevision       uint64    `json:"observed_parent_revision"`
	ObservedParentHead           string    `json:"observed_parent_head"`
	RosterDigest                 string    `json:"roster_digest"`
	AnchorWorkerCoordinateDigest string    `json:"anchor_worker_coordinate_digest"`
	NativeCoordinateDigest       string    `json:"native_coordinate_digest"`
	ScopedGrantDigest            string    `json:"scoped_grant_digest,omitempty"`
	SharedOutputMandateDigest    string    `json:"shared_output_mandate_digest"`
	SharedOutputReviewDigest     string    `json:"shared_output_review_digest"`
	SharedOutputPinDigest        string    `json:"shared_output_pin_digest"`
	TaskID                       string    `json:"task_id"`
	TaskRevision                 uint64    `json:"task_revision"`
	ChildPhysicalScopeDigest     string    `json:"child_physical_scope_digest"`
	AttachedTaskDigest           string    `json:"attached_task_digest"`
	ReviewedPlanDigest           string    `json:"reviewed_plan_digest"`
	WorkflowID                   string    `json:"workflow_id"`
	WorkflowCreatedHash          string    `json:"workflow_created_hash"`
	StepStartedHash              string    `json:"step_started_hash"`
	ParticipantID                string    `json:"participant_id"`
	Role                         string    `json:"role"`
	MemberRunID                  RunID     `json:"member_run_id"`
	MemberCreationEventID        string    `json:"member_creation_event_id"`
	SessionID                    string    `json:"session_id"`
	WorkspaceHash                string    `json:"workspace_hash"`
	ConfigFingerprint            string    `json:"config_fingerprint"`
	ToolManifestDigest           string    `json:"tool_manifest_digest"`
	MaxModelRequests             uint64    `json:"max_model_requests"`
	MinRequestOutput             uint64    `json:"min_request_output"`
	MaxRequestOutput             uint64    `json:"max_request_output"`
	ParentAcceptedAt             time.Time `json:"parent_accepted_at"`
	PreparedAt                   time.Time `json:"prepared_at"`
	ExpiresAt                    time.Time `json:"expires_at"`
}

func (r GoalDAGSharedOutputRouteV1) Validate() error {
	const nmax = uint64(1<<53 - 1)
	if r.Version != 1 || !scopedApprovalIDV1(r.GoalID) || !scopedApprovalIDV1(r.TaskID) || r.GoalID == r.TaskID || r.GoalRevision == 0 || r.GoalRevision >= nmax || r.TaskRevision == 0 || r.TaskRevision >= nmax || !nativeGoalDAGRunIDV1.MatchString(string(r.MemberRunID)) || !nativeGoalDAGCreationIDV1.MatchString(r.MemberCreationEventID) || !scopedApprovalIDV1(r.SessionID) || r.MaxModelRequests == 0 || r.MaxModelRequests > nmax || r.MinRequestOutput == 0 || r.MaxRequestOutput < r.MinRequestOutput || r.MaxRequestOutput > nmax {
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	minClaim := uint64(4)
	switch r.SelectedMode {
	case GoalDAGSharedOutputOnlyModeV1:
		if r.ScopedGrantDigest != "" {
			return ErrGoalDAGSharedOutputAdmissionV1
		}
	case GoalDAGSharedOutputCombinedModeV1:
		minClaim = 6
		if !boundedApprovalDigestV1(r.ScopedGrantDigest) {
			return ErrGoalDAGSharedOutputAdmissionV1
		}
	default:
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	switch r.Role {
	case GoalDAGSharedOutputWorkerRoleV1:
		if r.NativeCoordinateDigest != r.AnchorWorkerCoordinateDigest {
			return ErrGoalDAGSharedOutputAdmissionV1
		}
	case GoalDAGSharedOutputReviewerRoleV1:
		if r.NativeCoordinateDigest == r.AnchorWorkerCoordinateDigest {
			return ErrGoalDAGSharedOutputAdmissionV1
		}
	default:
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	if r.ClaimSequence < minClaim || r.ObservedParentSequence < r.ClaimSequence || r.ObservedParentSequence >= nmax-r.GoalRevision || r.ObservedParentRevision != r.GoalRevision+1+r.ObservedParentSequence || (r.ObservedParentSequence == r.ClaimSequence) != (r.ObservedParentHead == r.ClaimEventHash) || r.WorkflowID != "wf_goal_dag_claim_v1_"+strings.TrimPrefix(r.ClaimDigest, "sha256:") || r.WorkflowCreatedHash == r.StepStartedHash || r.ParentScopeDigest == r.ChildPhysicalScopeDigest {
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	for _, d := range []string{r.SelectionDigest, r.ParentScopeDigest, r.ParentMandateDigest, r.GraphDigest, r.NodeDigest, r.ClaimDigest, r.ClaimEventHash, r.ObservedParentHead, r.RosterDigest, r.AnchorWorkerCoordinateDigest, r.NativeCoordinateDigest, r.SharedOutputMandateDigest, r.SharedOutputReviewDigest, r.SharedOutputPinDigest, r.ChildPhysicalScopeDigest, r.AttachedTaskDigest, r.ReviewedPlanDigest, r.WorkflowCreatedHash, r.StepStartedHash, r.ParticipantID, r.WorkspaceHash, r.ConfigFingerprint, r.ToolManifestDigest} {
		if !boundedApprovalDigestV1(d) {
			return ErrGoalDAGSharedOutputAdmissionV1
		}
	}
	if !nativeGoalDAGTimeV1(r.ParentAcceptedAt) || !nativeGoalDAGTimeV1(r.PreparedAt) || !nativeGoalDAGTimeV1(r.ExpiresAt) || r.PreparedAt.Before(r.ParentAcceptedAt) || !r.ExpiresAt.After(r.PreparedAt) || r.ExpiresAt.Sub(r.ParentAcceptedAt) > 24*time.Hour {
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	return nil
}
func (r GoalDAGSharedOutputRouteV1) Digest() (string, error) {
	if r.Validate() != nil {
		return "", ErrGoalDAGSharedOutputAdmissionV1
	}
	return nativeGoalDAGPermissionDigestV1("yifold-goal-dag-shared-output-route-v1", r)
}

// The paired native seq2 record binds the exact original creation and the
// observed parent/ledger coordinate; it is not evidence that those sources
// physically exist or a permit for a model request.
type GoalDAGSharedOutputAdmissionV1 struct {
	Version            uint32    `json:"version"`
	RouteDigest        string    `json:"route_digest"`
	CreationSequence   uint64    `json:"creation_sequence"`
	CreationEventHash  string    `json:"creation_event_hash"`
	ParentSequence     uint64    `json:"parent_sequence"`
	ParentRevision     uint64    `json:"parent_revision"`
	ParentHead         string    `json:"parent_head"`
	BudgetHeadSequence uint64    `json:"budget_head_sequence"`
	BudgetHeadHash     string    `json:"budget_head_hash"`
	AdmittedAt         time.Time `json:"admitted_at"`
}

func (a GoalDAGSharedOutputAdmissionV1) Validate() error {
	const nmax = uint64(1<<53 - 1)
	if a.Version != 1 || a.CreationSequence != 1 || a.ParentSequence < 4 || a.ParentSequence >= nmax || a.ParentRevision <= a.ParentSequence || a.ParentRevision > nmax || a.BudgetHeadSequence > a.ParentSequence || !nativeGoalDAGTimeV1(a.AdmittedAt) {
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	for _, d := range []string{a.RouteDigest, a.CreationEventHash, a.ParentHead, a.BudgetHeadHash} {
		if !boundedApprovalDigestV1(d) {
			return ErrGoalDAGSharedOutputAdmissionV1
		}
	}
	return nil
}
func (a GoalDAGSharedOutputAdmissionV1) Digest() (string, error) {
	if a.Validate() != nil {
		return "", ErrGoalDAGSharedOutputAdmissionV1
	}
	return nativeGoalDAGPermissionDigestV1("yifold-goal-dag-shared-output-admission-v1", a)
}
func (a GoalDAGSharedOutputAdmissionV1) Matches(r GoalDAGSharedOutputRouteV1, createdHash string, createdAt, startedAt time.Time) bool {
	d, e := r.Digest()
	return e == nil && a.Validate() == nil && a.RouteDigest == d && a.CreationEventHash == "sha256:"+createdHash && a.ParentSequence >= r.ObservedParentSequence && a.ParentSequence < uint64(1<<53-1)-r.GoalRevision && a.ParentRevision == r.GoalRevision+1+a.ParentSequence && (a.ParentSequence == r.ObservedParentSequence) == (a.ParentHead == r.ObservedParentHead) && !createdAt.Before(r.PreparedAt) && !startedAt.Before(createdAt) && startedAt.Before(r.ExpiresAt) && a.AdmittedAt.Equal(startedAt)
}

func (r GoalDAGSharedOutputRouteV1) matchesPermissionV1(p *GoalDAGPermissionRouteV1) bool {
	if r.Role == GoalDAGSharedOutputReviewerRoleV1 {
		return p == nil
	}
	if p == nil || p.Validate() != nil || p.GoalID != r.GoalID || p.GoalRevision != r.GoalRevision || p.ParentScopeDigest != r.ParentScopeDigest || p.ParentMandateDigest != r.ParentMandateDigest || p.GraphDigest != r.GraphDigest || p.NodeDigest != r.NodeDigest || p.ClaimDigest != r.ClaimDigest || p.AttachedTaskDigest != r.AttachedTaskDigest || p.ReviewedPlanDigest != r.ReviewedPlanDigest || p.WorkflowID != r.WorkflowID || p.WorkflowCreatedHash != r.WorkflowCreatedHash || p.WorkerStartedHash != r.StepStartedHash || p.TaskID != r.TaskID || p.TaskRevision != r.TaskRevision || p.WorkerRunID != r.MemberRunID || p.WorkerCreationEventID != r.MemberCreationEventID || p.SessionID != r.SessionID || p.WorkspaceHash != r.WorkspaceHash || p.ConfigFingerprint != r.ConfigFingerprint || p.ToolManifestDigest != r.ToolManifestDigest || !p.ParentAcceptedAt.Equal(r.ParentAcceptedAt) || p.ParentExpiresAt.Before(r.ExpiresAt) {
		return false
	}
	if p.NativeSelectedScope != nil {
		return p.NativeSelectedScope.matchesShared(r)
	}
	if r.SelectedMode == GoalDAGSharedOutputOnlyModeV1 {
		return p.IsManualReview()
	}
	return !p.IsManualReview()
}
func (r GoalDAGSharedOutputRouteV1) matchesCreatedV1(event Event, p RunCreatedPayload) bool {
	if r.Validate() != nil || event.Seq != 1 || event.RunID != r.MemberRunID || event.EventID != r.MemberCreationEventID || event.WorkspaceHash != r.WorkspaceHash || p.ConfigFingerprint != r.ConfigFingerprint || p.SessionID != r.SessionID || event.TurnID != nil || event.OperationID != nil || event.AttemptID != nil || p.PrevRunID != "" || p.ParentRunID != "" || p.ForkSource != nil || len(p.PriorContextRef) != 0 || len(p.ProjectInstructionsRef) != 0 || event.OccurredAt.Before(r.PreparedAt) || !event.OccurredAt.Before(r.ExpiresAt) || !r.matchesPermissionV1(p.GoalDAGPermissionRouteV1) {
		return false
	}
	type ref struct {
		MediaType string `json:"media_type"`
		SHA256    string `json:"sha256"`
		Bytes     int64  `json:"bytes"`
	}
	var envelope struct {
		TaskRef          *ref   `json:"task_ref"`
		ConfigRef        *ref   `json:"config_ref"`
		MaxModelRequests uint64 `json:"workflow_max_model_requests"`
	}
	return json.Unmarshal(event.Payload, &envelope) == nil && envelope.TaskRef != nil && envelope.ConfigRef != nil && envelope.TaskRef.MediaType == "application/vnd.yifold.workflow-run+json" && envelope.ConfigRef.MediaType == "application/json" && boundedApprovalDigestV1(envelope.TaskRef.SHA256) && boundedApprovalDigestV1(envelope.ConfigRef.SHA256) && envelope.TaskRef.Bytes > 0 && envelope.ConfigRef.Bytes > 0 && envelope.MaxModelRequests == r.MaxModelRequests
}
func validateNativeGoalDAGSharedOutputPayloadV1(typ EventType, raw json.RawMessage) error {
	if typ != EventRunCreated && typ != EventRunStarted {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	key := GoalDAGSharedOutputRouteFieldV1
	if typ == EventRunStarted {
		key = GoalDAGSharedOutputAdmissionFieldV1
	}
	inner, ok := obj[key]
	if !ok {
		return nil
	}
	if _, e := nativeGoalDAGStrictJSONV1(raw); e != nil {
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	if typ == EventRunCreated {
		var r GoalDAGSharedOutputRouteV1
		if nativeGoalDAGExactDecodeV1(inner, &r) != nil || r.Validate() != nil {
			return ErrGoalDAGSharedOutputAdmissionV1
		}
		return nil
	}
	var a GoalDAGSharedOutputAdmissionV1
	if nativeGoalDAGExactDecodeV1(inner, &a) != nil || a.Validate() != nil {
		return ErrGoalDAGSharedOutputAdmissionV1
	}
	return nil
}

// Selected may be true before seq2. A missing pair is not authority.
func (p RunProjection) GoalDAGSharedOutputSelectedV1() bool {
	return p.goalDAGSharedOutputRouteV1.Version == 1
}
func (p RunProjection) GoalDAGSharedOutputFactsV1() (GoalDAGSharedOutputRouteV1, GoalDAGSharedOutputAdmissionV1, bool) {
	r, a := p.goalDAGSharedOutputRouteV1, p.goalDAGSharedOutputAdmissionV1
	return r, a, r.Version == 1 && a.Version == 1
}
