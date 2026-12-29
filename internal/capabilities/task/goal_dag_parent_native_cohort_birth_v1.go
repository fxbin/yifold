// Native cohort birth records factual all-member evidence on the original
// parent row. Physical journal/Workflow proof and live admission stay App-only.
package task

import (
	"slices"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const GoalDAGParentNativeCohortBirthConfirmedV1 = "native_cohort_birth_confirmed"
const nativeScopeMaxBirthEventBytesV1 = 32 << 10

type GoalDAGNativeCohortChildBirthV1 struct {
	TaskID                 ID     `json:"task_id"`
	AttachedRevision       uint64 `json:"attached_revision"`
	AttachedTaskDigest     string `json:"attached_task_digest"`
	AttachedBindingDigest  string `json:"attached_binding_digest"`
	ClaimSequence          uint64 `json:"claim_sequence"`
	ClaimEventHash         string `json:"claim_event_hash"`
	ClaimDigest            string `json:"claim_digest"`
	SelectionDigest        string `json:"selection_digest"`
	NativeCoordinateDigest string `json:"native_coordinate_digest"`
	PhysicalScopeDigest    string `json:"physical_scope_digest"`
	WorkflowID             string `json:"workflow_id"`
	WorkflowCreatedHash    string `json:"workflow_created_hash"`
	WorkflowStartedHash    string `json:"workflow_started_hash"`
	RunID                  string `json:"run_id"`
	CreationEventID        string `json:"creation_event_id"`
	SessionID              string `json:"session_id"`
	RunCreatedHash         string `json:"run_created_hash"`
	RunStartedHash         string `json:"run_started_hash"`
	PermissionRouteDigest  string `json:"permission_route_digest"`
}
type GoalDAGParentNativeCohortBirthV1 struct {
	Version             int                               `json:"version"`
	PriorParentSequence uint64                            `json:"prior_parent_sequence"`
	PriorParentRevision uint64                            `json:"prior_parent_revision"`
	PriorParentHead     string                            `json:"prior_parent_head"`
	RosterDigest        string                            `json:"roster_digest"`
	ScopeGrantDigest    string                            `json:"scope_grant_digest"`
	ScopePinDigest      string                            `json:"scope_pin_digest"`
	Children            []GoalDAGNativeCohortChildBirthV1 `json:"children"`
	Digest              string                            `json:"digest"`
}

func (b GoalDAGParentNativeCohortBirthV1) ExpectedDigest() (string, error) {
	b.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-cohort-birth.v1", b)
}
func cloneGoalDAGNativeCohortBirthV1(b *GoalDAGParentNativeCohortBirthV1) *GoalDAGParentNativeCohortBirthV1 {
	if b == nil {
		return nil
	}
	q := *b
	q.Children = slices.Clone(b.Children)
	return &q
}
func nativeScopeBirthSelectionV1(s GoalDAGParentNativeSelectionV1) bool {
	if s.BudgetCohortBirthRequired {
		if s.CohortBirthRequired || s.ScopedPermission || !s.SharedOutput || len(s.Roster.Members) < 4 || len(s.Roster.Members)%2 != 0 {
			return false
		}
		// Complete role pairs and cap sums are already enforced by roster.Validate.
		workers, reviewers := 0, 0
		for _, m := range s.Roster.Members {
			switch m.Subject.Role {
			case contract.SharedModelOutputWorkerV1:
				if m.PatchLeaf == nil {
					return false
				}
				workers++
			case contract.SharedModelOutputReviewerV1:
				if m.PatchLeaf != nil {
					return false
				}
				reviewers++
			default:
				return false
			}
		}
		return workers == reviewers
	}

	if !s.CohortBirthRequired {
		return true
	}
	if !s.ScopedPermission || s.SharedOutput || len(s.Roster.Members) < 2 {
		return false
	}
	for _, m := range s.Roster.Members {
		if m.Subject.Role != contract.SharedModelOutputWorkerV1 || m.PatchLeaf == nil {
			return false
		}
	}
	return true
}
func (b GoalDAGParentNativeCohortBirthV1) valid(parent GoalDAGParentCapacityMandateV1, event GoalDAGParentCapacityEventV1, prefix []GoalDAGParentCapacityEventV1, v *GoalDAGParentScopedPermissionViewV1, claims map[ID]GoalDAGParentCapacityClaimViewV1) bool {
	if v == nil || !v.Selection.CohortBirthRequired || !nativeScopeBirthSelectionV1(v.Selection) || v.Birth != nil || v.Grant == nil || v.Pin == nil || v.Snapshot == nil || v.Pending != nil || !v.Grant.Review.ActiveAt(event.At) || v.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || v.Snapshot.Head.Sequence != 0 || v.Snapshot.Head.Hash != v.Pin.GrantDigest {
		return false
	}
	n := len(v.Selection.Roster.Members)
	if b.Version != 1 || len(b.Children) != n || len(claims) != n || len(parent.Graph.Nodes) != n || len(prefix) != 3+n || event.Sequence != uint64(4+n) || b.PriorParentSequence != uint64(3+n) || b.PriorParentRevision != parent.Graph.GoalRevision+1+b.PriorParentSequence || b.PriorParentHead != event.PreviousHash || b.RosterDigest != v.Selection.Roster.Digest || b.ScopeGrantDigest != v.Pin.GrantDigest {
		return false
	}
	pin, e := GoalDAGNativeScopedPermissionPinDigestV1(*v.Pin, *v.Grant)
	if e != nil || pin != b.ScopePinDigest {
		return false
	}
	d, e := b.ExpectedDigest()
	if e != nil || d != b.Digest {
		return false
	}
	if prefix[0].Kind != GoalDAGParentNativeRosterDeclaredV1 || prefix[1].Kind != GoalDAGParentScopedPermissionIssueV1 || prefix[2].Kind != GoalDAGParentScopedPermissionBindV1 {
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
	for i, c := range b.Children {
		m := v.Selection.Roster.Members[i]
		if i > 0 && b.Children[i-1].TaskID >= c.TaskID {
			return false
		}
		if c.TaskID != ID(m.Subject.TaskID) || c.AttachedRevision != m.Subject.TaskRevision || c.RunID != m.Subject.RunID || c.CreationEventID != m.CreationEventID || c.SessionID != m.Subject.SessionID || c.PhysicalScopeDigest != m.PhysicalScopeDigest {
			return false
		}
		claim, ok := claims[c.TaskID]
		ce, exists := byClaim[c.TaskID]
		if !ok || !exists || claim.Parked || claim.LastAsk != nil || claim.ClaimDigest != c.ClaimDigest || claim.NodeDigest != m.NodeDigest || claim.PhysicalScopeDigest != m.PhysicalScopeDigest || ce.Sequence != c.ClaimSequence || ce.EventHash != c.ClaimEventHash || ce.ClaimDigest != c.ClaimDigest || c.WorkflowID != GoalDAGClaimWorkflowIDV1(c.ClaimDigest) {
			return false
		}
		cd, e := m.NativeCoordinateDigest()
		if e != nil || cd != c.NativeCoordinateDigest {
			return false
		}
		a := GoalDAGNativeParentClaimAnchorV1{SelectedMode: GoalDAGNativeScopedOnlyV1, MandateDigest: parent.MandateDigest, ObservedParentHead: b.PriorParentHead, ClaimEventHash: ce.EventHash, RosterDigest: b.RosterDigest, NativeCoordinateDigest: cd, ScopedGrantDigest: b.ScopeGrantDigest}
		sd, e := a.selectionDigest(&GoalDAGClaimBindingV1{ClaimDigest: claim.ClaimDigest, GraphDigest: parent.GraphDigest, NodeDigest: m.NodeDigest})
		if e != nil || sd != c.SelectionDigest {
			return false
		}
		for _, h := range []string{c.AttachedTaskDigest, c.AttachedBindingDigest, c.WorkflowCreatedHash, c.WorkflowStartedHash, c.RunCreatedHash, c.RunStartedHash, c.PermissionRouteDigest} {
			if !contract.ValidEvidenceDigest(h) || used[h] {
				return false
			}
			used[h] = true
		}
		// Parent scope and claims are actual replay facts; these child content
		// hashes are committed evidence only, never a physical existence proof.
	}
	return true
}
func (s *goalDAGParentScopedPermissionReplayV1) birthOwed() uint64 {
	if s.view != nil && s.view.Selection.BudgetCohortBirthRequired {
		if s.view.BudgetBirth == nil {
			return 1
		}
		return 0
	}

	if s.view == nil || !s.view.Selection.CohortBirthRequired || s.view.Birth != nil {
		return 0
	}
	if s.view.Snapshot != nil && s.view.Snapshot.Usage.Revoked {
		return 0
	}
	// Preserve reserve for any unresolved revoke; only confirmed revocation
	// releases it. Expired histories remain factual and cannot append.
	return 1
}
