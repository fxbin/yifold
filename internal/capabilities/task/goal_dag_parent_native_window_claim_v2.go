package task

import (
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

const GoalDAGParentNativeWindowClaimedV2 = "native_window_claimed_v2"

// A bounded parent reservation only. No child birth, permission, provider,
// physical occupancy or actual model usage is established by this fact.
type GoalDAGNativeWindowMemberClaimV2 struct {
	Version                                                            int
	ParentID                                                           ID
	PriorParentRevision, PriorParentSequence                           uint64
	PriorParentHead                                                    string
	PolicyDigest, GraphDigest, MandateDigest                           string
	SelectionDigest, SelectionEventHash                                string
	WindowOrdinal, MemberOrdinal, RemainingOwedEvents                  uint64
	TaskID                                                             ID
	NodeDigest, GoalCriterionID, ChildCriterionID, PhysicalScopeDigest string
	WorkerCoordinateDigest, ReviewerCoordinateDigest                   string
	MaxModelRequests                                                   uint64
	ClaimedAt                                                          time.Time
	Digest                                                             string
}

type GoalDAGNativeWindowClaimObservationV2 struct {
	Claim     GoalDAGNativeWindowMemberClaimV2
	EventHash string
}

func (c GoalDAGNativeWindowMemberClaimV2) ExpectedDigest() (string, error) {
	c.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-member-reservation.v2", c)
}

func deriveGoalDAGNativeWindowMemberClaimV2(t Task, v GoalDAGParentCapacityViewV1, id ID, at time.Time) (GoalDAGNativeWindowMemberClaimV2, error) {
	var zero GoalDAGNativeWindowMemberClaimV2
	a := t.GoalDAGParentAuthority
	s, p := v.WindowSelectionV2, v.WindowV2
	n := len(v.WindowClaimsV2)
	if a == nil || s == nil || p == nil || len(a.Events) < 2 || v.Sequence != 2+uint64(n) || n >= len(s.Nodes) || v.ActiveSlots != n || len(v.Claims) != 0 || v.NativeScope != nil || v.SharedOutput != nil || !a.Mandate.active(at) || !p.active(at) || v.Sequence > uint64(len(a.Events)) || at.Before(a.Events[v.Sequence-1].At) {
		return zero, ErrConflict
	}
	m := a.Mandate
	selected := s.Nodes[n]
	if selected.TaskID != id || len(selected.Prerequisites) != 0 || selected.Prerequisites == nil || v.ActiveSlots >= m.Graph.MaxParallel || v.ClaimedModelRequests > m.Graph.TotalMaxModelRequests || selected.MaxModelRequests > m.Graph.TotalMaxModelRequests-v.ClaimedModelRequests {
		return zero, ErrConflict
	}
	var physical string
	for _, node := range m.Graph.Nodes {
		if node.TaskID == id {
			nd, e := node.Digest()
			if e != nil || nd != selected.NodeDigest || node.GoalCriterionID != selected.GoalCriterionID || node.ChildCriterionID != selected.ChildCriterionID || node.MaxModelRequests != selected.MaxModelRequests || len(node.DependsOn) != 0 {
				return zero, ErrConflict
			}
			physical = node.PhysicalScopeDigest
		}
	}
	if physical == "" {
		return zero, ErrConflict
	}
	for _, c := range v.WindowClaimsV2 {
		if c.Claim.TaskID == id || c.Claim.PhysicalScopeDigest == physical {
			return zero, ErrConflict
		}
	}
	ordinal := uint64(n + 1)
	if s.OwedEvents != 2*uint64(len(s.Nodes))+1 || s.OwedEvents < ordinal {
		return zero, ErrConflict
	}
	owed := s.OwedEvents - ordinal
	// Total declared policy events exclude the initial native declaration.
	if v.Sequence+1+owed > GoalDAGParentCapacityMaxEventsV1 || v.Sequence+owed > p.MaxEvents || m.Graph.GoalRevision+1+v.Sequence+1+owed > GoalDAGMaxRequestsV1 {
		return zero, ErrConflict
	}
	c := GoalDAGNativeWindowMemberClaimV2{Version: 2, ParentID: t.ID, PriorParentRevision: m.Graph.GoalRevision + 1 + v.Sequence, PriorParentSequence: v.Sequence, PriorParentHead: v.HeadDigest, PolicyDigest: p.Digest, GraphDigest: m.GraphDigest, MandateDigest: m.MandateDigest, SelectionDigest: s.Digest, SelectionEventHash: a.Events[1].EventHash, WindowOrdinal: s.Ordinal, MemberOrdinal: ordinal, RemainingOwedEvents: owed, TaskID: id, NodeDigest: selected.NodeDigest, GoalCriterionID: selected.GoalCriterionID, ChildCriterionID: selected.ChildCriterionID, PhysicalScopeDigest: physical, WorkerCoordinateDigest: selected.WorkerCoordinateDigest, ReviewerCoordinateDigest: selected.ReviewerCoordinateDigest, MaxModelRequests: selected.MaxModelRequests, ClaimedAt: at}
	var e error
	c.Digest, e = c.ExpectedDigest()
	if e != nil {
		return zero, e
	}
	return c, nil
}

func PreviewGoalDAGNativeWindowClaimV2(prior Task, head string, id ID, at time.Time) (GoalDAGNativeWindowMemberClaimV2, error) {
	v, e := ReadGoalDAGParentCapacityV1(prior)
	if e != nil || v.HeadDigest != head || at.Before(prior.UpdatedAt) {
		return GoalDAGNativeWindowMemberClaimV2{}, ErrConflict
	}
	return deriveGoalDAGNativeWindowMemberClaimV2(prior, v, id, at)
}

func applyGoalDAGNativeWindowClaimEventV2(t Task, v *GoalDAGParentCapacityViewV1, row GoalDAGParentCapacityEventV1) error {
	if row.Kind != GoalDAGParentNativeWindowClaimedV2 || row.WindowClaimV2 == nil || row.WindowSelectionV2 != nil || row.WindowV2 != nil || row.TaskID != "" || row.NodeDigest != "" || row.ClaimDigest != "" || row.Observation != nil || row.ParkedEventHash != "" || row.SharedOutput != nil || row.NativeScope != nil {
		return ErrConflict
	}
	want, e := deriveGoalDAGNativeWindowMemberClaimV2(t, *v, row.WindowClaimV2.TaskID, row.At)
	if e != nil || !reflect.DeepEqual(want, *row.WindowClaimV2) {
		return ErrConflict
	}
	v.WindowClaimsV2 = append(v.WindowClaimsV2, GoalDAGNativeWindowClaimObservationV2{Claim: want, EventHash: row.EventHash})
	v.ActiveSlots++
	v.ClaimedModelRequests += want.MaxModelRequests
	v.Sequence = row.Sequence
	v.HeadDigest = row.EventHash
	return nil
}

func ClaimGoalDAGNativeWindowMemberV2(prior Task, head string, claim GoalDAGNativeWindowMemberClaimV2, at time.Time) (Task, error) {
	want, e := PreviewGoalDAGNativeWindowClaimV2(prior, head, claim.TaskID, at)
	if e != nil || !reflect.DeepEqual(want, claim) || prior.Revision >= GoalDAGMaxRequestsV1 {
		return Task{}, ErrConflict
	}
	row := GoalDAGParentCapacityEventV1{Sequence: want.PriorParentSequence + 1, PreviousHash: head, Kind: GoalDAGParentNativeWindowClaimedV2, At: at, WindowClaimV2: &want}
	row.EventHash, e = row.expectedHash()
	if e != nil {
		return Task{}, e
	}
	next := cloneGoalDAGParentTaskV1(prior)
	next.Revision++
	next.UpdatedAt = at
	next.GoalDAGParentAuthority.Events = append(next.GoalDAGParentAuthority.Events, row)
	if next.ValidateSchema() != nil {
		return Task{}, ErrConflict
	}
	return next, nil
}

func ValidateGoalDAGNativeWindowClaimTransitionV2(prior, next Task, assigned bool) error {
	if assigned || prior.ID != next.ID || next.ValidateSchema() != nil || next.GoalDAGParentAuthority == nil || len(next.GoalDAGParentAuthority.Events) < 3 {
		return ErrConflict
	}
	row := next.GoalDAGParentAuthority.Events[len(next.GoalDAGParentAuthority.Events)-1]
	if row.WindowClaimV2 == nil {
		return ErrConflict
	}
	want, e := ClaimGoalDAGNativeWindowMemberV2(prior, row.PreviousHash, *row.WindowClaimV2, row.At)
	if e != nil || !reflect.DeepEqual(want, next) {
		return ErrConflict
	}
	return nil
}
