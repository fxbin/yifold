// Prospective budget-only cohort birth receipt. Parent replay authenticates
// original reviewed identities and immutable order, never physical proof or
// a live model/effect permit. Reviewer is reserved, not born or started here.
package task

import (
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"slices"
)

const GoalDAGParentNativeBudgetCohortBirthConfirmedV1 = "native_budget_cohort_birth_confirmed"
const nativeBudgetMaxBirthEventBytesV1 = 64 << 10

type GoalDAGNativeBudgetRoleReservationV1 struct {
	Role               string `json:"role"`
	CoordinateDigest   string `json:"coordinate_digest"`
	ParticipantID      string `json:"participant_id"`
	RunID              string `json:"run_id"`
	CreationEventID    string `json:"creation_event_id"`
	SessionID          string `json:"session_id"`
	ConfigFingerprint  string `json:"config_fingerprint"`
	ToolManifestDigest string `json:"tool_manifest_digest"`
	MaxModelRequests   uint64 `json:"max_model_requests"`
	MinRequestOutput   uint64 `json:"min_request_output"`
	MaxRequestOutput   uint64 `json:"max_request_output"`
}
type GoalDAGNativeBudgetCohortChildBirthV1 struct {
	TaskID                            ID                                   `json:"task_id"`
	AttachedRevision                  uint64                               `json:"attached_revision"`
	AttachedTaskDigest                string                               `json:"attached_task_digest"`
	AttachedBindingDigest             string                               `json:"attached_binding_digest"`
	ClaimSequence                     uint64                               `json:"claim_sequence"`
	ClaimEventHash                    string                               `json:"claim_event_hash"`
	ClaimDigest                       string                               `json:"claim_digest"`
	SelectionDigest                   string                               `json:"selection_digest"`
	PhysicalScopeDigest               string                               `json:"physical_scope_digest"`
	WorkflowID                        string                               `json:"workflow_id"`
	WorkflowCreatedHash               string                               `json:"workflow_created_hash"`
	WorkflowCreatedMarkerDigest       string                               `json:"workflow_created_marker_digest"`
	WorkerStepStartedHash             string                               `json:"worker_step_started_hash"`
	Worker                            GoalDAGNativeBudgetRoleReservationV1 `json:"worker"`
	WorkerRunCreatedHash              string                               `json:"worker_run_created_hash"`
	WorkerRunStartedHash              string                               `json:"worker_run_started_hash"`
	WorkerSharedOutputRouteDigest     string                               `json:"worker_shared_output_route_digest"`
	WorkerSharedOutputAdmissionDigest string                               `json:"worker_shared_output_admission_digest"`
	ReviewerReserved                  GoalDAGNativeBudgetRoleReservationV1 `json:"reviewer_reserved"`
}
type GoalDAGParentNativeBudgetCohortBirthV1 struct {
	Version                   int                                     `json:"version"`
	PriorParentSequence       uint64                                  `json:"prior_parent_sequence"`
	PriorParentRevision       uint64                                  `json:"prior_parent_revision"`
	PriorParentHead           string                                  `json:"prior_parent_head"`
	RosterDigest              string                                  `json:"roster_digest"`
	SharedOutputMandateDigest string                                  `json:"shared_output_mandate_digest"`
	SharedOutputReviewDigest  string                                  `json:"shared_output_review_digest"`
	SharedOutputPinDigest     string                                  `json:"shared_output_pin_digest"`
	SharedOutputGenesisHash   string                                  `json:"shared_output_genesis_hash"`
	Children                  []GoalDAGNativeBudgetCohortChildBirthV1 `json:"children"`
	Digest                    string                                  `json:"digest"`
}

func (b GoalDAGParentNativeBudgetCohortBirthV1) ExpectedDigest() (string, error) {
	b.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-budget-cohort-birth.v1", b)
}
func cloneGoalDAGNativeBudgetCohortBirthV1(b *GoalDAGParentNativeBudgetCohortBirthV1) *GoalDAGParentNativeBudgetCohortBirthV1 {
	if b == nil {
		return nil
	}
	q := *b
	q.Children = slices.Clone(b.Children)
	return &q
}

// Native-selected participant identity uses the exact B217 roster/coordinate
// frame. Both role reservations are derived from independently reviewed facts.
func goalDAGNativeBudgetBirthRoleV1(r GoalDAGParentNativeRosterV1, m GoalDAGParentSharedOutputMandateV1, member GoalDAGParentNativeMemberV1) (GoalDAGNativeBudgetRoleReservationV1, bool) {
	var zero GoalDAGNativeBudgetRoleReservationV1
	coordinate, e := member.NativeCoordinateDigest()
	if e != nil {
		return zero, false
	}
	id, e := canonicaljson.Fingerprint("yifold.goal-dag.roster-output-participant.v1", struct{ Roster, Coordinate string }{r.Digest, coordinate})
	if e != nil || len(m.Members) != len(m.Review.Participants) {
		return zero, false
	}
	for j, b := range m.Members {
		if b.ParticipantID != id {
			continue
		}
		p := m.Review.Participants[j]
		s := member.Subject
		if b.TaskID != ID(s.TaskID) || b.NodeDigest != member.NodeDigest || b.NativeCoordinateDigest != coordinate || b.MaxModelRequests != member.MaxModelRequests || p.ID != id || p.Role != s.Role || string(p.RunID) != s.RunID || p.CreationEventID != member.CreationEventID || p.WorkspaceHash != s.WorkspaceHash || p.PhysicalScopeDigest != member.PhysicalScopeDigest || p.ConfigFingerprint != s.ConfigFingerprint {
			return zero, false
		}
		return GoalDAGNativeBudgetRoleReservationV1{Role: s.Role, CoordinateDigest: coordinate, ParticipantID: id, RunID: s.RunID, CreationEventID: member.CreationEventID, SessionID: s.SessionID, ConfigFingerprint: s.ConfigFingerprint, ToolManifestDigest: s.ToolManifestDigest, MaxModelRequests: member.MaxModelRequests, MinRequestOutput: p.MinRequestOutput, MaxRequestOutput: p.MaxRequestOutput}, true
	}
	return zero, false
}
func goalDAGNativeBudgetBirthMandateMatchesV1(parent GoalDAGParentCapacityMandateV1, r GoalDAGParentNativeRosterV1, m GoalDAGParentSharedOutputMandateV1) bool {
	if r.ValidateSharedOutput(parent, m) != nil || m.Review.Validate() != nil || len(r.Members) != 2*len(parent.Graph.Nodes) {
		return false
	}
	for _, member := range r.Members {
		if _, ok := goalDAGNativeBudgetBirthRoleV1(r, m, member); !ok {
			return false
		}
	}
	return true
}
func (b GoalDAGParentNativeBudgetCohortBirthV1) valid(parent GoalDAGParentCapacityMandateV1, event GoalDAGParentCapacityEventV1, prefix []GoalDAGParentCapacityEventV1, v *GoalDAGParentScopedPermissionViewV1, claims map[ID]GoalDAGParentCapacityClaimViewV1, budget *goalDAGParentSharedOutputReplayV1) bool {
	if v == nil || !v.Selection.BudgetCohortBirthRequired || !nativeScopeBirthSelectionV1(v.Selection) || v.BudgetBirth != nil || v.Birth != nil || v.Grant != nil || v.Pin != nil || v.Snapshot != nil || v.Pending != nil || budget == nil || budget.mandate == nil || !budget.view.Issued || budget.view.Pin == nil || budget.view.Head == nil || budget.view.Breached || budget.view.ReservedRequests != 0 || budget.view.PendingRequests != 0 || len(budget.reservations) != 0 || len(budget.closed) != 0 || !event.At.Before(budget.mandate.ExpiresAt) || event.At.Before(budget.mandate.ApprovedAt) {
		return false
	}
	n := len(parent.Graph.Nodes)
	r := v.Selection.Roster
	m := *budget.mandate
	if b.Version != 1 || n < 2 || len(b.Children) != n || len(claims) != n || len(prefix) != 3+n || event.Sequence != uint64(4+n) || b.PriorParentSequence != uint64(3+n) || b.PriorParentRevision != parent.Graph.GoalRevision+1+b.PriorParentSequence || b.PriorParentHead != event.PreviousHash || b.RosterDigest != r.Digest || b.SharedOutputMandateDigest != m.Digest || b.SharedOutputReviewDigest != budget.view.Pin.ReviewDigest || !goalDAGNativeBudgetBirthMandateMatchesV1(parent, r, m) {
		return false
	}
	pin, e := GoalDAGNativeSharedOutputPinDigestV1(*budget.view.Pin, parent, m)
	genesis, ge := contract.SharedModelOutputGenesisHeadV1(m.Review)
	if e != nil || ge != nil || pin != b.SharedOutputPinDigest || genesis != *budget.view.Head || genesis.Hash != b.SharedOutputGenesisHash {
		return false
	}
	dig, e := b.ExpectedDigest()
	if e != nil || dig != b.Digest {
		return false
	}
	if prefix[0].Kind != GoalDAGParentNativeRosterDeclaredV1 || prefix[1].Kind != GoalDAGParentSharedOutputIssueV1 || prefix[2].Kind != GoalDAGParentSharedOutputBindV1 {
		return false
	}
	byClaim := map[ID]GoalDAGParentCapacityEventV1{}
	for _, ce := range prefix[3:] {
		if ce.Kind != GoalDAGParentCapacityClaimV1 {
			return false
		}
		byClaim[ce.TaskID] = ce
	}
	used := map[string]bool{}
	for j, c := range b.Children {
		if j > 0 && b.Children[j-1].TaskID >= c.TaskID {
			return false
		}
		var worker, reviewer GoalDAGParentNativeMemberV1
		for _, member := range r.Members {
			if member.Subject.TaskID == string(c.TaskID) {
				if member.Subject.Role == contract.SharedModelOutputWorkerV1 {
					worker = member
				} else if member.Subject.Role == contract.SharedModelOutputReviewerV1 {
					reviewer = member
				}
			}
		}
		wr, wok := goalDAGNativeBudgetBirthRoleV1(r, m, worker)
		rr, rok := goalDAGNativeBudgetBirthRoleV1(r, m, reviewer)
		if !wok || !rok || wr.Role != contract.SharedModelOutputWorkerV1 || rr.Role != contract.SharedModelOutputReviewerV1 || wr != c.Worker || rr != c.ReviewerReserved || c.AttachedRevision != worker.Subject.TaskRevision || c.PhysicalScopeDigest != worker.PhysicalScopeDigest {
			return false
		}
		claim, ok := claims[c.TaskID]
		ce, exists := byClaim[c.TaskID]
		if !ok || !exists || claim.Parked || claim.LastAsk != nil || claim.ClaimDigest != c.ClaimDigest || claim.NodeDigest != worker.NodeDigest || claim.PhysicalScopeDigest != worker.PhysicalScopeDigest || ce.Sequence != c.ClaimSequence || ce.EventHash != c.ClaimEventHash || ce.ClaimDigest != c.ClaimDigest || c.WorkflowID != GoalDAGClaimWorkflowIDV1(c.ClaimDigest) {
			return false
		}
		a := GoalDAGNativeParentClaimAnchorV1{SelectedMode: GoalDAGNativeSharedOutputOnlyV1, MandateDigest: parent.MandateDigest, ObservedParentHead: b.PriorParentHead, ClaimEventHash: ce.EventHash, RosterDigest: b.RosterDigest, NativeCoordinateDigest: wr.CoordinateDigest, SharedOutputMandateDigest: b.SharedOutputMandateDigest}
		sd, e := a.selectionDigest(&GoalDAGClaimBindingV1{ClaimDigest: claim.ClaimDigest, GraphDigest: parent.GraphDigest, NodeDigest: worker.NodeDigest})
		if e != nil || sd != c.SelectionDigest {
			return false
		}
		for _, h := range []string{c.AttachedTaskDigest, c.AttachedBindingDigest, c.WorkflowCreatedHash, c.WorkflowCreatedMarkerDigest, c.WorkerStepStartedHash, c.WorkerRunCreatedHash, c.WorkerRunStartedHash, c.WorkerSharedOutputRouteDigest, c.WorkerSharedOutputAdmissionDigest} {
			if !contract.ValidEvidenceDigest(h) || used[h] {
				return false
			}
			used[h] = true
		}
	}
	return true
}
