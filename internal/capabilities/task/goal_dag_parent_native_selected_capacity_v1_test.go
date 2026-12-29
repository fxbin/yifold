package task

import (
	"reflect"
	"testing"
)

func b313Born(t *testing.T) (Task, GoalDAGParentNativeCohortBirthV1) {
	t.Helper()
	p, _, _, _ := b253Ready(t, true)
	proof := b253Proof(t, p)
	p = b213bAdvance(t, p, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, 29)
	return p, proof
}
func b313Ask(t *testing.T, p Task, c GoalDAGNativeCohortChildBirthV1, n int) GoalDAGParentCapacityAskV1 {
	t.Helper()
	a := b190Ask(t, p, c.TaskID, n)
	a.ChildTaskRevision = c.AttachedRevision
	a.ChildTaskDigest = c.AttachedTaskDigest
	a.ChildBindingDigest = c.AttachedBindingDigest
	a.PhysicalScopeDigest = c.PhysicalScopeDigest
	a.WorkflowID = c.WorkflowID
	a.WorkflowSequence = 2
	a.WorkflowEventHash = c.WorkflowStartedHash
	a.RunID = c.RunID
	a.CreationEventID = c.CreationEventID
	return a
}
func TestNativeCohortBirthCapacityB313ForgedAnchorDenied(t *testing.T) {
	p, proof := b313Born(t)
	first, other := proof.Children[0], proof.Children[1]
	exact := b313Ask(t, p, first, 1)
	for _, tc := range []struct {
		name   string
		mutate func(*GoalDAGParentCapacityAskV1)
	}{
		{"attached_task", func(a *GoalDAGParentCapacityAskV1) { a.ChildTaskDigest = other.AttachedTaskDigest }},
		{"attached_binding", func(a *GoalDAGParentCapacityAskV1) { a.ChildBindingDigest = other.AttachedBindingDigest }},
		{"workflow_started", func(a *GoalDAGParentCapacityAskV1) { a.WorkflowEventHash = other.WorkflowStartedHash }},
		{"workflow_created_as_started", func(a *GoalDAGParentCapacityAskV1) { a.WorkflowEventHash = first.WorkflowCreatedHash }},
		{"revision", func(a *GoalDAGParentCapacityAskV1) { a.ChildTaskRevision++ }},
		{"physical", func(a *GoalDAGParentCapacityAskV1) { a.PhysicalScopeDigest = other.PhysicalScopeDigest }},
		{"other_run", func(a *GoalDAGParentCapacityAskV1) { a.RunID = other.RunID; a.CreationEventID = other.CreationEventID }},
		{"prebirth_ask_sequence", func(a *GoalDAGParentCapacityAskV1) { a.AskSequence = 2 }},
		{"birth_hash_as_ask", func(a *GoalDAGParentCapacityAskV1) { a.AskEventHash = first.RunStartedHash }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := exact
			tc.mutate(&a)
			if _, e := AdvanceGoalDAGParentCapacityV1(p, b190View(t, p).HeadDigest, GoalDAGParentCapacityParkV1, first.TaskID, &a, b190At(30)); e == nil {
				t.Fatal("postbirth forged anchor accepted")
			}
		})
	}
}
func TestNativeCohortBirthCapacityB313ParkReacquireOriginal(t *testing.T) {
	p, proof := b313Born(t)
	first, other := proof.Children[0], proof.Children[1]
	before := b190View(t, p)
	a := b313Ask(t, p, first, 1)
	parked := b190Step(t, p, GoalDAGParentCapacityParkV1, first.TaskID, &a, 30)
	v := b190View(t, parked)
	if v.ActiveSlots != before.ActiveSlots-1 || v.ClaimedModelRequests != before.ClaimedModelRequests || len(v.Claims) != len(before.Claims) || !b190Claim(t, parked, first.TaskID).Parked || b190Claim(t, parked, other.TaskID).Parked || !reflect.DeepEqual(v.NativeScope.Birth, &proof) || v.NativeScope.OwedReacquireSlots != 1 || !reflect.DeepEqual(v.NativeScope.Snapshot, before.NativeScope.Snapshot) {
		t.Fatal("park changed unrelated resources/birth/ledger")
	}
	if _, e := AdvanceGoalDAGParentCapacityV1(parked, v.HeadDigest, GoalDAGParentCapacityReacquireV1, first.TaskID, &a, b190At(31)); e == nil {
		t.Fatal("same observation epoch reused")
	}
	a.ObservationEpochDigest = b190Digest(99001)
	a.QuiescenceDigest = b190Digest(99002)
	forged := a
	forged.WorkflowEventHash = other.WorkflowStartedHash
	if _, e := AdvanceGoalDAGParentCapacityV1(parked, v.HeadDigest, GoalDAGParentCapacityReacquireV1, first.TaskID, &forged, b190At(31)); e == nil {
		t.Fatal("substituted original Ask")
	}
	reacquired := b190Step(t, parked, GoalDAGParentCapacityReacquireV1, first.TaskID, &a, 31)
	after := b190View(t, reacquired)
	if after.ActiveSlots != before.ActiveSlots || after.ClaimedModelRequests != before.ClaimedModelRequests || after.NativeScope.OwedReacquireSlots != 0 || b190Claim(t, reacquired, first.TaskID).Parked || b190Claim(t, reacquired, other.TaskID).Parked || !reflect.DeepEqual(after.NativeScope.Birth, &proof) {
		t.Fatal("reacquire altered sibling or original birth")
	}
	if _, e := AdvanceGoalDAGParentCapacityV1(reacquired, after.HeadDigest, GoalDAGParentCapacityParkV1, first.TaskID, &a, b190At(32)); e == nil {
		t.Fatal("same Ask replay")
	}
	// Original same Run, later distinct Ask only, no model/authority inference.
	a.ObservationEpochDigest = b190Digest(99003)
	a.QuiescenceDigest = b190Digest(99004)
	a.AskSequence++
	a.AskEventHash = b190Digest(99005)
	a.OperationID = b190Ask(t, reacquired, first.TaskID, 9).OperationID
	_ = b190Step(t, reacquired, GoalDAGParentCapacityParkV1, first.TaskID, &a, 32)
}
func TestNativeCohortBirthCapacityB313LegacySelectionUnchanged(t *testing.T) {
	p, _, r, _ := b253Ready(t, false)
	id := ID(r.Members[0].Subject.TaskID)
	a := b190Ask(t, p, id, 1)
	a.RunID = r.Members[0].Subject.RunID
	a.CreationEventID = r.Members[0].CreationEventID
	parked := b190Step(t, p, GoalDAGParentCapacityParkV1, id, &a, 30)
	if !b190Claim(t, parked, id).Parked || b190View(t, parked).NativeScope.Birth != nil {
		t.Fatal("historical flagless selected mode changed")
	}
}
