package task

import (
	"reflect"
	"time"
)

// GoalDAGParentNativeWindowDeclaredV2 is a real parent-chain policy fact, not a shadow event.
// P0 records only the policy and never allocates a claim or releases a slot.
const GoalDAGParentNativeWindowDeclaredV2 = "native_window_policy_declared_v2"

func cloneGoalDAGNativeWindowPolicyV2(p *GoalDAGNativeWindowPolicyV2) *GoalDAGNativeWindowPolicyV2 {
	if p == nil {
		return nil
	}
	out := *p
	out.Members = make([]GoalDAGParentNativeMemberV1, len(p.Members))
	for i, m := range p.Members {
		out.Members[i] = m.clone()
	}
	return &out
}

func hasGoalDAGNativeWindowDeclarationV2(t Task) bool {
	if t.GoalDAGParentAuthority == nil {
		return false
	}
	for _, e := range t.GoalDAGParentAuthority.Events {
		if e.Kind == GoalDAGParentNativeWindowDeclaredV2 || e.WindowV2 != nil || e.Kind == GoalDAGParentNativeWindowInitialSelectedV2 || e.WindowSelectionV2 != nil || e.Kind == GoalDAGParentNativeWindowClaimedV2 || e.WindowClaimV2 != nil {
			return true
		}
	}
	return false
}

// validateGoalDAGWindowDeclarationEventV2 validates one factual native mode marker.
// Shadow feasibility is read-only: no shadow event, claim/hash or occupancy is persisted.
func validateGoalDAGWindowDeclarationEventV2(t Task, e GoalDAGParentCapacityEventV1) error {
	a := t.GoalDAGParentAuthority
	if a == nil || len(a.Events) == 0 || !reflect.DeepEqual(a.Events[0], e) || e.WindowSelectionV2 != nil || e.WindowClaimV2 != nil || e.Kind != GoalDAGParentNativeWindowDeclaredV2 || e.Sequence != 1 || e.PreviousHash != a.Mandate.MandateDigest || e.TaskID != "" || e.NodeDigest != "" || e.ClaimDigest != "" || e.Observation != nil || e.ParkedEventHash != "" || e.SharedOutput != nil || e.NativeScope != nil || e.WindowV2 == nil {
		return ErrConflict
	}
	p := e.WindowV2
	if p.Validate(a.Mandate) != nil || p.MaxEvents >= GoalDAGParentCapacityMaxEventsV1 || p.ApprovedAt.Before(a.ActivatedAt) || !p.active(e.At) || !a.Mandate.active(e.At) || e.At.Sub(p.ApprovedAt) > GoalDAGParentCapacityMaxActivationDelayV1 || a.Mandate.Graph.GoalRevision+2 > GoalDAGMaxRequestsV1-p.MaxEvents {
		return ErrConflict
	}
	pristine := cloneGoalDAGParentTaskV1(t)
	pristine.Revision = a.Mandate.Graph.GoalRevision + 1
	pristine.UpdatedAt = a.ActivatedAt
	pristine.GoalDAGParentAuthority.Events = []GoalDAGParentCapacityEventV1{}
	first, err := PreviewGoalDAGNativeWindowV2(pristine, *p, nil, e.At)
	if err != nil || len(first.Nodes) == 0 {
		return ErrConflict
	}
	return nil
}

// DeclareGoalDAGNativeWindowV2 constructs the single native parent declaration candidate.
// Structural review fields cannot authenticate consent or authorize execution.
func DeclareGoalDAGNativeWindowV2(prior Task, expectedHead string, policy GoalDAGNativeWindowPolicyV2, at time.Time) (Task, error) {
	v, e := ReadGoalDAGParentCapacityV1(prior)
	if e != nil || v.HeadDigest != expectedHead || v.Sequence != 0 || v.WindowV2 != nil || v.ActiveSlots != 0 || v.ClaimedModelRequests != 0 || len(v.Claims) != 0 || v.NativeScope != nil || v.SharedOutput != nil || prior.Revision >= GoalDAGMaxRequestsV1 {
		return Task{}, ErrConflict
	}
	row := GoalDAGParentCapacityEventV1{Sequence: 1, PreviousHash: v.HeadDigest, Kind: GoalDAGParentNativeWindowDeclaredV2, At: at, WindowV2: cloneGoalDAGNativeWindowPolicyV2(&policy)}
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

// ValidateGoalDAGNativeWindowDeclarationTransitionV2 is disjoint from the old capacity transition.
// Only the canonical single new declaration candidate can reach the dedicated storage CAS.
func ValidateGoalDAGNativeWindowDeclarationTransitionV2(prior, next Task, assigned bool) error {
	if assigned || next.ValidateSchema() != nil || prior.ID != next.ID || next.GoalDAGParentAuthority == nil || len(next.GoalDAGParentAuthority.Events) != 1 {
		return ErrConflict
	}
	row := next.GoalDAGParentAuthority.Events[0]
	if row.WindowV2 == nil {
		return ErrConflict
	}
	want, e := DeclareGoalDAGNativeWindowV2(prior, row.PreviousHash, *row.WindowV2, row.At)
	if e != nil || !reflect.DeepEqual(want, next) {
		return ErrConflict
	}
	return nil
}
