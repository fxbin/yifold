package task

import (
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"reflect"
	"testing"
	"time"
)

func b190Digest(i int) string { return fmt.Sprintf("sha256:%064x", i) }
func b190Parent(t *testing.T) Task {
	t.Helper()
	p, e := New(b190Digest(1), Definition{Goal: "parent", Criteria: []contract.AcceptanceCriterion{{ID: "a", Statement: "A", Required: true, Checks: []string{"a-check"}}, {ID: "b", Statement: "B", Required: true, Checks: []string{"b-check"}}, {ID: "c", Statement: "C", Required: true, Checks: []string{"c-check"}}}}, time.Unix(10, 0).UTC())
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestGoalDAGParentReservedGenericFenceB190(t *testing.T) {
	for _, kind := range []string{"progress", "pause", "prepare", "ordinary CAS", "assignment CAS"} {
		t.Run(kind, func(t *testing.T) {
			p := b190Parent(t)
			p.SchemaVersion = 10
			var e error
			switch kind {
			case "progress":
				e = p.RecordProgress(Progress{Summary: "generic"})
			case "pause":
				e = p.Transition(Paused, nil)
			case "prepare":
				e = p.PrepareWorkflow(WorkflowBinding{WorkflowID: "ordinary", DefinitionID: "plan", DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: b190Digest(2)}, ConfigFingerprint: b190Digest(3), AuthorizedRevision: p.Revision})
			case "ordinary CAS", "assignment CAS":
				q := p
				q.Revision++
				e = ValidateGoalParallelBatchTransitionV1(p, q, kind == "assignment CAS")
			}
			if e == nil {
				t.Fatal("reserved parent shape admitted generic mutation")
			}
		})
	}
}

func b190At(i int64) time.Time { return time.Unix(i, 0).UTC() }
func b190Fixture(t *testing.T, maxParallel int) (Task, GoalDAGParentCapacityMandateV1, []ID) {
	t.Helper()
	p := b190Parent(t)
	d, e := GoalDAGChildTaskDigestV1(p)
	if e != nil {
		t.Fatal(e)
	}
	g := GoalDAGPlanV1{Version: 1, GoalID: p.ID, GoalRevision: p.Revision, ParentScopeDigest: b190Digest(10), ParentTaskDigest: d, AcceptanceDigest: p.Definition.AcceptanceDigest, MaxParallel: maxParallel, TotalMaxModelRequests: 12}
	ids := []ID{ID(domain.NewID("task")), ID(domain.NewID("task")), ID(domain.NewID("task"))}
	for i, id := range ids {
		n := GoalDAGNodeV1{TaskID: id, GoalCriterionID: []string{"a", "b", "c"}[i], ChildCriterionID: "child",
			Plan: ReviewAnchor{TaskRevision: 1, DefinitionRevision: 2, Digest: b190Digest(101 + i)}, Definition: GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(id), Revision: 2, Artifact: contract.Ref{SHA256: b190Digest(201 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: b190Digest(301 + i), StateScopeHash: b190Digest(401 + i), PhysicalScopeDigest: b190Digest(501 + i), ConfigFingerprint: b190Digest(601 + i), TaskDigest: b190Digest(701 + i), MaxModelRequests: 4, DependsOn: []ID{}}
		if i == 2 {
			n.DependsOn = []ID{ids[0]}
		}
		g.Nodes = append(g.Nodes, n)
	}
	m, e := NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b190Digest(99), b190At(20), b190At(1000))
	if e != nil {
		t.Fatal(e)
	}
	return p, m, ids
}
func b190View(t *testing.T, p Task) GoalDAGParentCapacityViewV1 {
	t.Helper()
	v, e := ReadGoalDAGParentCapacityV1(p)
	if e != nil || !v.ReviewOnly {
		t.Fatal(v, e)
	}
	return v
}
func b190Claim(t *testing.T, p Task, id ID) GoalDAGParentCapacityClaimViewV1 {
	t.Helper()
	for _, c := range b190View(t, p).Claims {
		if c.TaskID == id {
			return c
		}
	}
	t.Fatal("missing claim")
	return GoalDAGParentCapacityClaimViewV1{}
}
func b190Step(t *testing.T, p Task, kind string, id ID, obs *GoalDAGParentCapacityAskV1, at int64) Task {
	t.Helper()
	v := b190View(t, p)
	q, e := AdvanceGoalDAGParentCapacityV1(p, v.HeadDigest, kind, id, obs, b190At(at))
	if e != nil || ValidateGoalDAGParentCapacityTransitionV1(p, q, false) != nil {
		t.Fatal("valid candidate", kind, e)
	}
	return q
}
func b190Ask(t *testing.T, p Task, id ID, n int) GoalDAGParentCapacityAskV1 {
	c := b190Claim(t, p, id)
	return GoalDAGParentCapacityAskV1{ObservationEpochDigest: b190Digest(800 + n), ChildTaskRevision: 3, ChildTaskDigest: b190Digest(810 + n), ChildBindingDigest: b190Digest(820 + n), PhysicalScopeDigest: c.PhysicalScopeDigest, WorkflowID: GoalDAGClaimWorkflowIDV1(c.ClaimDigest), WorkflowSequence: 2, WorkflowEventHash: b190Digest(830 + n), RunID: string(domain.NewID("run")), CreationEventID: string(domain.NewID("evt")), AskSequence: 7, AskEventHash: b190Digest(840 + n), OperationID: string(domain.NewID("op")), Fingerprint: b190Digest(850 + n), QuiescenceDigest: b190Digest(860 + n)}
}
func TestGoalDAGParentAuthorityB190Lifecycle(t *testing.T) {
	p, m, ids := b190Fixture(t, 1)
	a, b, c := ids[0], ids[1], ids[2]
	q, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil || ValidateGoalDAGParentCapacityTransitionV1(p, q, false) != nil {
		t.Fatal(e)
	}
	original, e := OriginalGoalDAGParentCapacityTaskV1(q)
	if e != nil || !reflect.DeepEqual(original, p) {
		t.Fatal("origin drift", e)
	}
	if q.SchemaVersion != 10 || q.Revision != p.Revision+1 || q.State != Active || q.WorkflowBinding != nil || q.Completion != nil || q.RecordProgress(Progress{}) == nil || q.Transition(Paused, nil) == nil || q.PrepareWorkflow(WorkflowBinding{}) == nil || q.AttachWorkflow() == nil || ValidateGoalParallelBatchTransitionV1(p, q, false) == nil || ValidateGoalParallelBatchTransitionV1(q, q, true) == nil || ValidateGoalDAGParentCapacityTransitionV1(p, q, true) == nil {
		t.Fatal("generic action or assignment admitted")
	}
	v := b190View(t, q)
	if v.Sequence != 0 || v.HeadDigest != m.MandateDigest || v.ActiveSlots != 0 || v.ClaimedModelRequests != 0 {
		t.Fatal(v)
	}
	q = b190Step(t, q, GoalDAGParentCapacityClaimV1, a, nil, 22)
	v = b190View(t, q)
	if v.ActiveSlots != 1 || v.ClaimedModelRequests != 4 || len(v.Claims) != 1 {
		t.Fatal(v)
	}
	for _, id := range ids {
		if _, e = AdvanceGoalDAGParentCapacityV1(q, v.HeadDigest, GoalDAGParentCapacityClaimV1, id, nil, b190At(23)); e == nil {
			t.Fatal("cap/duplicate/dependency admitted", id)
		}
	}
	askA := b190Ask(t, q, a, 1)
	q = b190Step(t, q, GoalDAGParentCapacityParkV1, a, &askA, 23)
	v = b190View(t, q)
	if v.ActiveSlots != 0 || v.ClaimedModelRequests != 4 || !b190Claim(t, q, a).Parked {
		t.Fatal(v)
	}
	q = b190Step(t, q, GoalDAGParentCapacityClaimV1, b, nil, 24)
	v = b190View(t, q)
	if v.ActiveSlots != 1 || v.ClaimedModelRequests != 8 || len(v.Claims) != 2 {
		t.Fatal(v)
	}
	askA.ObservationEpochDigest = b190Digest(901)
	if _, e = AdvanceGoalDAGParentCapacityV1(q, v.HeadDigest, GoalDAGParentCapacityReacquireV1, a, &askA, b190At(25)); e == nil {
		t.Fatal("unrelated B still occupies cap")
	}
	askB := b190Ask(t, q, b, 2)
	q = b190Step(t, q, GoalDAGParentCapacityParkV1, b, &askB, 25)
	q = b190Step(t, q, GoalDAGParentCapacityReacquireV1, a, &askA, 26)
	v = b190View(t, q)
	if v.ActiveSlots != 1 || v.ClaimedModelRequests != 8 || b190Claim(t, q, a).Parked || !b190Claim(t, q, b).Parked {
		t.Fatal(v)
	}
	oldHead := v.HeadDigest
	askA.ObservationEpochDigest = b190Digest(902)
	if _, e = AdvanceGoalDAGParentCapacityV1(q, oldHead, GoalDAGParentCapacityParkV1, a, &askA, b190At(27)); e == nil {
		t.Fatal("same Ask replay parked")
	}
	oldOp := askA.OperationID
	askA.AskSequence++
	askA.AskEventHash = b190Digest(903)
	askA.OperationID = string(domain.NewID("op"))
	q = b190Step(t, q, GoalDAGParentCapacityParkV1, a, &askA, 27)
	v = b190View(t, q)
	if v.ActiveSlots != 0 || v.ClaimedModelRequests != 8 {
		t.Fatal(v)
	}
	if _, e = AdvanceGoalDAGParentCapacityV1(q, v.HeadDigest, GoalDAGParentCapacityClaimV1, c, nil, b190At(28)); e == nil {
		t.Fatal("unaccepted A unlocked descendant")
	}
	if _, e = AdvanceGoalDAGParentCapacityV1(q, oldHead, GoalDAGParentCapacityReacquireV1, a, &askA, b190At(28)); e == nil {
		t.Fatal("old head replay")
	}
	askA.ObservationEpochDigest = b190Digest(901)
	if _, e = AdvanceGoalDAGParentCapacityV1(q, v.HeadDigest, GoalDAGParentCapacityReacquireV1, a, &askA, b190At(28)); e == nil {
		t.Fatal("old observation epoch replay")
	}
	askA.ObservationEpochDigest = b190Digest(904)
	z := b190Step(t, q, GoalDAGParentCapacityReacquireV1, a, &askA, 28)
	zv := b190View(t, z)
	askA.ObservationEpochDigest = b190Digest(905)
	askA.AskSequence++
	askA.AskEventHash = b190Digest(906)
	askA.OperationID = oldOp
	if _, e = AdvanceGoalDAGParentCapacityV1(z, zv.HeadDigest, GoalDAGParentCapacityParkV1, a, &askA, b190At(29)); e == nil {
		t.Fatal("old operation identity replay")
	}

	raw, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	var cold Task
	if e = json.Unmarshal(raw, &cold); e != nil || cold.ValidateSchema() != nil || !reflect.DeepEqual(cold, q) {
		t.Fatal("cold canonical shape", e)
	}
	prior, e := OriginalGoalDAGParentCapacityTaskV1(q)
	if e != nil || !reflect.DeepEqual(prior, p) {
		t.Fatal("original changed", e)
	}
	downgrade := q
	downgrade.GoalDAGParentAuthority = nil
	downgrade.SchemaVersion = SchemaVersion
	downgrade.Revision++
	if ValidateGoalParallelBatchTransitionV1(q, downgrade, false) == nil || ValidateGoalDAGParentCapacityTransitionV1(q, downgrade, false) == nil {
		t.Fatal("downgrade accepted")
	}
}
func TestGoalDAGParentAuthorityB190Denials(t *testing.T) {
	p, m, ids := b190Fixture(t, 2)
	a, b := ids[0], ids[1]
	if _, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(400)); e == nil {
		t.Fatal("stale unconsumed mandate activation")
	}
	base, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	q := b190Step(t, base, GoalDAGParentCapacityClaimV1, a, nil, 22)
	q = b190Step(t, q, GoalDAGParentCapacityClaimV1, b, nil, 23)
	ask := b190Ask(t, q, a, 1)
	park := b190Step(t, q, GoalDAGParentCapacityParkV1, a, &ask, 24)
	for _, name := range []string{"wrong original task", "wrong origin revision", "wrong origin time", "wrong graph", "old schema marker", "missing marker", "unknown accepted", "event gap", "wrong prev", "event hash", "event tail deleted", "overbound events", "mixed child binding", "fake completion", "time drift", "null events"} {
		t.Run(name, func(t *testing.T) {
			x := cloneGoalDAGParentTaskV1(park)
			r := x.GoalDAGParentAuthority
			switch name {
			case "wrong original task":
				x.Definition.Goal = "changed"
			case "wrong origin revision":
				r.Mandate.Graph.GoalRevision++
			case "wrong origin time":
				r.OriginUpdatedAt = b190At(11)
			case "wrong graph":
				r.Mandate.GraphDigest = b190Digest(999)
			case "old schema marker":
				x.SchemaVersion = 1
			case "missing marker":
				x.GoalDAGParentAuthority = nil
			case "unknown accepted":
				r.Events[0].Kind = "accepted"
			case "event gap":
				r.Events[0].Sequence++
			case "wrong prev":
				r.Events[0].PreviousHash = b190Digest(999)
			case "event hash":
				r.Events[0].EventHash = b190Digest(999)
			case "event tail deleted":
				r.Events = r.Events[:len(r.Events)-1]
			case "overbound events":
				r.Events = make([]GoalDAGParentCapacityEventV1, GoalDAGParentCapacityMaxEventsV1+1)
			case "mixed child binding":
				x.WorkflowBinding = &WorkflowBinding{}
			case "fake completion":
				x.Completion = &Evidence{RunID: "run_fake"}
			case "time drift":
				x.UpdatedAt = b190At(25)
			case "null events":
				r.Events = nil
			}
			if x.ValidateSchema() == nil {
				t.Fatal("malformed parent accepted")
			}
		})
	}
	v := b190View(t, park)
	for _, name := range []string{"same epoch", "wrong ask", "wrong run", "wrong creation", "wrong workflow", "wrong child revision", "wrong child digest", "wrong child binding", "wrong physical", "wrong fingerprint", "wrong operation", "zero quiescence", "expired", "clock rollback"} {
		t.Run(name, func(t *testing.T) {
			x := ask
			if name != "same epoch" {
				x.ObservationEpochDigest = b190Digest(991)
			}
			at := b190At(25)
			switch name {
			case "wrong ask":
				x.AskEventHash = b190Digest(990)
			case "wrong run":
				x.RunID = string(domain.NewID("run"))
			case "wrong creation":
				x.CreationEventID = string(domain.NewID("evt"))
			case "wrong workflow":
				x.WorkflowID = "foreign"
			case "wrong child revision":
				x.ChildTaskRevision++
			case "wrong child digest":
				x.ChildTaskDigest = b190Digest(990)
			case "wrong child binding":
				x.ChildBindingDigest = b190Digest(990)
			case "wrong physical":
				x.PhysicalScopeDigest = b190Digest(990)
			case "wrong fingerprint":
				x.Fingerprint = b190Digest(990)
			case "wrong operation":
				x.OperationID = "foreign"
			case "zero quiescence":
				x.QuiescenceDigest = b190Digest(0)
			case "expired":
				at = b190At(1000)
			case "clock rollback":
				at = b190At(23)
			}
			if _, e = AdvanceGoalDAGParentCapacityV1(park, v.HeadDigest, GoalDAGParentCapacityReacquireV1, a, &x, at); e == nil {
				t.Fatal("invalid original Ask reacquired")
			}
		})
	}
	alias := b190Ask(t, park, b, 2)
	alias.RunID = ask.RunID
	alias.CreationEventID = ask.CreationEventID
	if _, e = AdvanceGoalDAGParentCapacityV1(park, v.HeadDigest, GoalDAGParentCapacityParkV1, b, &alias, b190At(25)); e == nil {
		t.Fatal("cross-child alias")
	}
	if _, e = ActivateGoalDAGParentCapacityV1(park, m, b190At(25)); e == nil {
		t.Fatal("reserved parent reactivated")
	}
	// Even a structurally valid alternate fresh mandate cannot revise the current authority.
	altered, e := NewGoalDAGParentCapacityMandateV1(m.Graph, "other_operator", b190Digest(992), b190At(20), b190At(1000))
	if e != nil {
		t.Fatal(e)
	}
	alternate, e := ActivateGoalDAGParentCapacityV1(p, altered, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	if ValidateGoalDAGParentCapacityTransitionV1(base, alternate, false) == nil {
		t.Fatal("mandate switched")
	}
}
