package task

import (
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

// A selected original member's full reviewed role, linked to the actual
// reservation event. CoordinateDigest alone intentionally excludes PatchLeaf.
type GoalDAGNativeWindowSelectedMemberV2 struct {
	Member                                        GoalDAGParentNativeMemberV1
	CoordinateDigest, ClaimDigest, ClaimEventHash string
}

// Factual preview for the fully reserved original initial window. It is NOT
// a new Task, new scope key, permission review, grant, ledger or live owner.
type GoalDAGNativeWindowSelectedRosterV2 struct {
	Version                                                                 int
	ParentID                                                                ID
	OriginalGoalRevision, ParentRevision, ParentSequence, WindowOrdinal     uint64
	ParentHead, ParentScopeDigest, GraphDigest, MandateDigest, PolicyDigest string
	OriginalApprovalReceiptDigest, PolicyApprovalReceiptDigest, Principal   string
	SelectionDigest, SelectionEventHash                                     string
	Members                                                                 []GoalDAGNativeWindowSelectedMemberV2
	Digest                                                                  string
}

func (r GoalDAGNativeWindowSelectedRosterV2) ExpectedDigest() (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-selected-roster.v2", r)
}

// ScopeAnchor is distinct from the static V1 anchor but never creates a
// ledger namespace. Actual ScopeKey MUST remain the existing owner+goal ID
// of the original contract; later windows cannot silently refill it.
func (r GoalDAGNativeWindowSelectedRosterV2) scopeAnchor() (string, error) {
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-scoped-roster-anchor.v2", struct {
		Roster, ParentHead, ParentScope, SelectionEvent string
		Goal                                            ID
		OriginalRevision, ParentRevision                uint64
	}{r.Digest, r.ParentHead, r.ParentScopeDigest, r.SelectionEventHash, r.ParentID, r.OriginalGoalRevision, r.ParentRevision})
}

func PreviewGoalDAGNativeWindowSelectedRosterV2(parent Task, head string, at time.Time) (GoalDAGNativeWindowSelectedRosterV2, error) {
	var zero GoalDAGNativeWindowSelectedRosterV2
	v, e := ReadGoalDAGParentCapacityV1(parent)
	a := parent.GoalDAGParentAuthority
	if e != nil || a == nil || v.WindowV2 == nil || v.WindowSelectionV2 == nil || v.HeadDigest != head || v.NativeScope != nil || v.SharedOutput != nil || len(v.Claims) != 0 || !v.ReviewOnly || at.Before(parent.UpdatedAt) {
		return zero, ErrConflict
	}
	s, p, m := v.WindowSelectionV2, v.WindowV2, a.Mandate
	n := len(s.Nodes)
	if n == 0 || len(v.WindowClaimsV2) != n || v.ActiveSlots != n || v.Sequence != 2+uint64(n) || len(a.Events) != int(v.Sequence) || !m.active(at) || !p.active(at) || s.Ordinal != 1 {
		return zero, ErrConflict
	}
	out := GoalDAGNativeWindowSelectedRosterV2{Version: 2, ParentID: parent.ID, OriginalGoalRevision: m.Graph.GoalRevision, ParentRevision: parent.Revision, ParentSequence: v.Sequence, WindowOrdinal: s.Ordinal, ParentHead: v.HeadDigest, ParentScopeDigest: m.Graph.ParentScopeDigest, GraphDigest: m.GraphDigest, MandateDigest: m.MandateDigest, PolicyDigest: p.Digest, OriginalApprovalReceiptDigest: m.ApprovalReceiptDigest, PolicyApprovalReceiptDigest: p.ApprovalReceiptDigest, Principal: m.Principal, SelectionDigest: s.Digest, SelectionEventHash: a.Events[1].EventHash, Members: []GoalDAGNativeWindowSelectedMemberV2{}}
	selected := map[ID]GoalDAGNativeWindowClaimObservationV2{}
	expected := map[ID]GoalDAGNativeWindowInitialNodeV2{}
	var reserved uint64
	for i, node := range s.Nodes {
		c := v.WindowClaimsV2[i]
		if c.Claim.TaskID != node.TaskID || c.Claim.MemberOrdinal != uint64(i+1) || c.EventHash != a.Events[2+i].EventHash || c.Claim.SelectionDigest != s.Digest || c.Claim.SelectionEventHash != out.SelectionEventHash || c.Claim.MaxModelRequests != node.MaxModelRequests || c.Claim.WorkerCoordinateDigest != node.WorkerCoordinateDigest || c.Claim.ReviewerCoordinateDigest != node.ReviewerCoordinateDigest || c.Claim.NodeDigest != node.NodeDigest || reserved > m.Graph.TotalMaxModelRequests || node.MaxModelRequests > m.Graph.TotalMaxModelRequests-reserved {
			return zero, ErrConflict
		}
		selected[node.TaskID] = c
		expected[node.TaskID] = node
		reserved += node.MaxModelRequests
	}
	if reserved != v.ClaimedModelRequests || len(selected) != n {
		return zero, ErrConflict
	}
	roles := map[ID]map[string]bool{}
	sums := map[ID]uint64{}
	for _, member := range p.Members {
		id := ID(member.Subject.TaskID)
		claim, ok := selected[id]
		if !ok {
			continue
		}
		node := expected[id]
		d, de := member.NativeCoordinateDigest()
		if de != nil || member.NodeDigest != node.NodeDigest || member.PhysicalScopeDigest != claim.Claim.PhysicalScopeDigest || sums[id] > node.MaxModelRequests || member.MaxModelRequests > node.MaxModelRequests-sums[id] {
			return zero, ErrConflict
		}
		if roles[id] == nil {
			roles[id] = map[string]bool{}
		}
		role := member.Subject.Role
		if roles[id][role] || (role != "worker" && role != "reviewer") || role == "worker" && (member.PatchLeaf == nil || d != node.WorkerCoordinateDigest) || role == "reviewer" && (member.PatchLeaf != nil || d != node.ReviewerCoordinateDigest) {
			return zero, ErrConflict
		}
		roles[id][role] = true
		sums[id] += member.MaxModelRequests
		out.Members = append(out.Members, GoalDAGNativeWindowSelectedMemberV2{Member: member.clone(), CoordinateDigest: d, ClaimDigest: claim.Claim.Digest, ClaimEventHash: claim.EventHash})
	}
	if len(out.Members) != 2*n {
		return zero, ErrConflict
	}
	for id, node := range expected {
		if !roles[id]["worker"] || !roles[id]["reviewer"] || sums[id] != node.MaxModelRequests {
			return zero, ErrConflict
		}
	}
	out.Digest, e = out.ExpectedDigest()
	if e != nil {
		return zero, e
	}
	return out, nil
}

// Returns an anchor only if the caller's entire roster is exactly the
// currently selected factual original. It cannot authenticate user consent.
func GoalDAGNativeWindowSelectedScopeAnchorV2(parent Task, head string, r GoalDAGNativeWindowSelectedRosterV2, at time.Time) (string, error) {
	current, e := PreviewGoalDAGNativeWindowSelectedRosterV2(parent, head, at)
	if e != nil || !reflect.DeepEqual(current, r) {
		return "", ErrConflict
	}
	return current.scopeAnchor()
}

// Pure feasibility for a future separately authenticated scoped permission
// review. Same original Goal scope ID/revision; no owner identity is inferred
// or new ScopeKey minted. Selected Reviewer is never a patch subject.
type GoalDAGNativeWindowScopeFeasibilityV2 struct {
	ScopeKind, ScopeID                                                   string
	ScopeRevision                                                        uint64
	ScopeAnchorDigest, RosterDigest                                      string
	IssuedAt, ExpiresAt                                                  time.Time
	Subjects                                                             []contract.ScopedPermissionSubjectV1
	PatchRoots                                                           []contract.ScopedPermissionPatchRootV1
	Budget                                                               contract.ScopedPermissionBudgetV1
	ExistingOwedEvents, AdditionalRequiredEvents, RemainingEventCapacity uint64
}

// Conservatively reserve one future roster marker, issue/bind (2),
// each approved action intent/publish (2), and revoke intent/publish (2).
// Existing B356 owed birth+acceptance slots remain untouched; no permission
// event, consumption, release, model accounting or actual review is created.
func PreviewGoalDAGNativeWindowScopeFeasibilityV2(parent Task, head string, r GoalDAGNativeWindowSelectedRosterV2, budget contract.ScopedPermissionBudgetV1, issued, expires time.Time) (GoalDAGNativeWindowScopeFeasibilityV2, error) {
	var zero GoalDAGNativeWindowScopeFeasibilityV2
	anchor, e := GoalDAGNativeWindowSelectedScopeAnchorV2(parent, head, r, issued)
	if e != nil || !budget.Valid() || budget.MaxPrograms != 0 || budget.MaxPatchBytes == 0 || expires.Location() != time.UTC || !expires.After(issued) || expires.Sub(issued) > contract.ScopedPermissionMaxLifetimeV1 {
		return zero, ErrConflict
	}
	v, e := ReadGoalDAGParentCapacityV1(parent)
	if e != nil || expires.After(v.WindowV2.ExpiresAt) || expires.After(parent.GoalDAGParentAuthority.Mandate.ExpiresAt) {
		return zero, ErrConflict
	}
	out := GoalDAGNativeWindowScopeFeasibilityV2{ScopeKind: "goal", ScopeID: string(parent.ID), ScopeRevision: r.OriginalGoalRevision, ScopeAnchorDigest: anchor, RosterDigest: r.Digest, IssuedAt: issued, ExpiresAt: expires, Budget: budget, Subjects: []contract.ScopedPermissionSubjectV1{}, PatchRoots: []contract.ScopedPermissionPatchRootV1{}}
	var maxFootprint uint64
	for _, x := range r.Members {
		m := x.Member
		if m.Subject.Role != "worker" {
			continue
		}
		if m.PatchLeaf == nil || !m.PatchLeaf.Valid() || m.PatchLeaf.MaxFootprintBytes > budget.MaxSinglePatchBytes || m.PatchLeaf.MaxFootprintBytes > ^uint64(0)-maxFootprint {
			return zero, ErrConflict
		}
		maxFootprint += m.PatchLeaf.MaxFootprintBytes
		out.Subjects = append(out.Subjects, m.Subject)
		out.PatchRoots = append(out.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: m.Subject.RunID, Path: m.PatchLeaf.Path})
	}
	if len(out.Subjects) == 0 || budget.MaxActions > uint64(len(out.Subjects)) || budget.MaxPatchBytes > maxFootprint {
		return zero, ErrConflict
	}
	n := uint64(len(v.WindowClaimsV2))
	out.ExistingOwedEvents = v.WindowSelectionV2.OwedEvents - n
	out.AdditionalRequiredEvents = 5 + 2*budget.MaxActions
	// Native declaration is excluded from the reviewed MaxEvents.
	total := v.Sequence + out.ExistingOwedEvents + out.AdditionalRequiredEvents
	if total > GoalDAGParentCapacityMaxEventsV1 || total-1 > v.WindowV2.MaxEvents || parent.Revision+out.ExistingOwedEvents+out.AdditionalRequiredEvents > GoalDAGMaxRequestsV1 {
		return zero, ErrConflict
	}
	out.RemainingEventCapacity = v.WindowV2.MaxEvents - (total - 1)
	return out, nil
}
