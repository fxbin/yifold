package task

import (
	"reflect"
	"sort"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type b315Fixture struct {
	parent  Task
	m       GoalDAGParentCapacityMandateV1
	members []GoalDAGParentNativeMemberV1
	p       GoalDAGNativeWindowPolicyV2
	events  []GoalDAGNativeWindowEventV2
	ids     []ID
}

func b315Graph(t *testing.T) (Task, GoalDAGParentCapacityMandateV1, []GoalDAGParentNativeMemberV1, []ID) {
	t.Helper()
	criteria := []contract.AcceptanceCriterion{}
	var children []Task
	for i, id := range []string{"a", "b", "c", "d"} {
		criterion := contract.AcceptanceCriterion{ID: id, Statement: "synthetic " + id, Required: true, Checks: []string{"check"}}
		criteria = append(criteria, criterion)
		criterion.ID = "child"
		child, e := New(b190Digest(200+i), Definition{Goal: "synthetic " + id, Criteria: []contract.AcceptanceCriterion{criterion}}, b190At(11))
		if e != nil {
			t.Fatal(e)
		}
		children = append(children, child)
	}
	parent, e := New(b190Digest(1), Definition{Goal: "synthetic original DAG", Criteria: criteria}, b190At(10))
	if e != nil {
		t.Fatal(e)
	}
	pd, e := GoalDAGChildTaskDigestV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	sort.Slice(children, func(i, j int) bool { return children[i].ID < children[j].ID })
	g := GoalDAGPlanV1{Version: 1, GoalID: parent.ID, GoalRevision: parent.Revision, ParentScopeDigest: b190Digest(2), ParentTaskDigest: pd, AcceptanceDigest: parent.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 16}
	ids := []ID{}
	var members []GoalDAGParentNativeMemberV1
	for i, c := range children {
		cd, e := GoalDAGChildTaskDigestV1(c)
		if e != nil {
			t.Fatal(e)
		}
		n := GoalDAGNodeV1{TaskID: c.ID, GoalCriterionID: criteria[i].ID, ChildCriterionID: "child", Plan: ReviewAnchor{TaskRevision: c.Revision, DefinitionRevision: 2, Digest: b190Digest(300 + i)}, Definition: GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(c.ID), Revision: 2, Artifact: contract.Ref{SHA256: b190Digest(400 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: c.WorkspaceHash, StateScopeHash: b190Digest(500 + i), PhysicalScopeDigest: b190Digest(600 + i), TaskDigest: cd, ConfigFingerprint: b190Digest(700 + i), MaxModelRequests: 4, DependsOn: []ID{}}
		if i == 2 {
			n.DependsOn = []ID{children[1].ID}
		}
		if i == 3 {
			n.DependsOn = []ID{children[0].ID}
		}
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		g.Nodes = append(g.Nodes, n)
		ids = append(ids, c.ID)
		for j, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			var leaf *GoalDAGReviewedPatchLeafV1
			if j == 0 {
				leaf = &GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			}
			members = append(members, GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: b190Digest(800 + i*2 + j), ToolManifestDigest: b190Digest(900 + i*2 + j)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: 2, PatchLeaf: leaf})
		}
	}
	m, e := NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b190Digest(1000), b190At(20), b190At(1000))
	if e != nil {
		t.Fatal(e)
	}
	active, e := ActivateGoalDAGParentCapacityV1(parent, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	return active, m, members, ids
}
func TestNativeWindowV2B315OldFeatureGap(t *testing.T) {
	parent, m, members, ids := b315Graph(t)
	if _, e := NewGoalDAGParentNativeRosterV1(m, members); e == nil {
		t.Fatal("old V1 allowed full graph beyond root cohort")
	}
	if _, e := AdvanceGoalDAGParentCapacityV1(parent, m.MandateDigest, GoalDAGParentCapacityClaimV1, ids[2], nil, b190At(22)); e == nil {
		t.Fatal("old dependent claim admitted")
	}
	// Old root claim still works on original schema10, no V2 rewrite.
	if _, e := AdvanceGoalDAGParentCapacityV1(parent, m.MandateDigest, GoalDAGParentCapacityClaimV1, ids[0], nil, b190At(22)); e != nil {
		t.Fatal(e)
	}
}
func b315New(t *testing.T) *b315Fixture {
	t.Helper()
	parent, m, members, ids := b315Graph(t)
	p, e := NewGoalDAGNativeWindowPolicyV2(m, b190Digest(1001), m.Principal, b190At(22), b190At(900), 4, 64, members)
	if e != nil {
		t.Fatal(e)
	}
	return &b315Fixture{parent: parent, m: m, members: members, p: p, ids: ids}
}
func (f *b315Fixture) at() int64 { return 30 + int64(len(f.events)) }
func (f *b315Fixture) replay(t *testing.T) *nativeWindowReplayV2 {
	t.Helper()
	r, e := replayNativeWindowV2(f.parent, f.p, f.events)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func (f *b315Fixture) append(t *testing.T, d GoalDAGNativeWindowEventV2) {
	t.Helper()
	d.At = b190At(f.at())
	e, err := DraftGoalDAGNativeWindowShadowV2(f.parent, f.p, f.events, f.replay(t).v.HeadDigest, d)
	if err != nil {
		t.Fatal(d.Kind, err)
	}
	f.events = append(f.events, e)
}
func (f *b315Fixture) refused(t *testing.T, d GoalDAGNativeWindowEventV2) {
	t.Helper()
	v := f.replay(t).v
	d.At = b190At(f.at())
	if e, err := DraftGoalDAGNativeWindowShadowV2(f.parent, f.p, f.events, v.HeadDigest, d); err == nil || e.EventHash != "" {
		t.Fatal("shadow unsafe", d.Kind, err)
	}
	if !reflect.DeepEqual(v, f.replay(t).v) {
		t.Fatal("old prefix changed")
	}
}
func (f *b315Fixture) selectWindow(t *testing.T) GoalDAGNativeWindowSelectionV2 {
	t.Helper()
	s, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, b190At(f.at()))
	if e != nil {
		t.Fatal(e)
	}
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowSelectV2, Selection: &s})
	return s
}
func (f *b315Fixture) birth(t *testing.T) GoalDAGNativeWindowBirthV2 {
	t.Helper()
	r := f.replay(t)
	s := r.pending
	b := GoalDAGNativeWindowBirthV2{Version: 2, PolicyDigest: f.p.Digest, WindowDigest: s.Digest}
	for i, x := range s.Nodes {
		c := r.claims[x.TaskID]
		m := r.members[x.TaskID][contract.SharedModelOutputWorkerV1]
		v := 2000 + int(c.view.ClaimSequence)*30 + i
		coord, e := m.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		sel, e := nativeWindowMemberSelectionDigestV2(f.p.Digest, s.Digest, c.view.ClaimDigest, c.view.ClaimEventHash, coord)
		if e != nil {
			t.Fatal(e)
		}
		b.Children = append(b.Children, GoalDAGNativeCohortChildBirthV1{TaskID: x.TaskID, AttachedRevision: m.Subject.TaskRevision, AttachedTaskDigest: b190Digest(v), AttachedBindingDigest: b190Digest(v + 1), ClaimSequence: c.view.ClaimSequence, ClaimEventHash: c.view.ClaimEventHash, ClaimDigest: c.view.ClaimDigest, SelectionDigest: sel, NativeCoordinateDigest: coord, PhysicalScopeDigest: m.PhysicalScopeDigest, WorkflowID: GoalDAGClaimWorkflowIDV1(c.view.ClaimDigest), WorkflowCreatedHash: b190Digest(v + 2), WorkflowStartedHash: b190Digest(v + 3), RunID: m.Subject.RunID, CreationEventID: m.CreationEventID, SessionID: m.Subject.SessionID, RunCreatedHash: b190Digest(v + 4), RunStartedHash: b190Digest(v + 5), PermissionRouteDigest: b190Digest(v + 6)})
	}
	b.Digest, _ = b.ExpectedDigest()
	return b
}
func (f *b315Fixture) first(t *testing.T) {
	t.Helper()
	s := f.selectWindow(t)
	if len(s.Nodes) != 2 || s.Nodes[0].TaskID != f.ids[0] || s.Nodes[1].TaskID != f.ids[1] {
		t.Fatal(s)
	}
	for _, n := range s.Nodes {
		f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowClaimV2, TaskID: n.TaskID})
	}
	b := f.birth(t)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowBornV2, Birth: &b})
}
func (f *b315Fixture) ask(t *testing.T, id ID) GoalDAGParentCapacityAskV1 {
	t.Helper()
	r := f.replay(t)
	c := r.claims[id]
	b := c.birth
	return GoalDAGParentCapacityAskV1{ObservationEpochDigest: b190Digest(3001), ChildTaskRevision: b.AttachedRevision, ChildTaskDigest: b.AttachedTaskDigest, ChildBindingDigest: b.AttachedBindingDigest, PhysicalScopeDigest: b.PhysicalScopeDigest, WorkflowID: b.WorkflowID, WorkflowSequence: 2, WorkflowEventHash: b.WorkflowStartedHash, RunID: b.RunID, CreationEventID: b.CreationEventID, AskSequence: 7, AskEventHash: b190Digest(3002), OperationID: domain.NewID("op"), Fingerprint: b190Digest(3003), QuiescenceDigest: b190Digest(3004)}
}
func (f *b315Fixture) proof(t *testing.T, id ID) GoalDAGNativeWindowAcceptedProofV2 {
	t.Helper()
	r := f.replay(t)
	c := r.claims[id]
	b := c.birth
	n := r.nodes[id]
	worker := r.members[id][contract.SharedModelOutputWorkerV1]
	reviewer := r.members[id][contract.SharedModelOutputReviewerV1]
	v := 4000 + int(c.view.ClaimSequence)*30
	p := GoalDAGNativeWindowAcceptedProofV2{Version: 2, PolicyDigest: f.p.Digest, GraphDigest: f.m.GraphDigest, MandateDigest: f.m.MandateDigest, WindowDigest: c.view.WindowDigest, BirthDigest: c.view.BirthDigest, TaskID: id, GoalCriterionID: n.GoalCriterionID, ChildCriterionID: n.ChildCriterionID, NodeDigest: c.view.NodeDigest, ClaimDigest: c.view.ClaimDigest, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, DefinitionSHA256: n.Definition.Artifact.SHA256, NativeSelectionDigest: b.SelectionDigest, NativeCoordinateDigest: b.NativeCoordinateDigest, AttachedRevision: b.AttachedRevision, CompletedRevision: n.Plan.TaskRevision + 3, AttachedTaskDigest: b.AttachedTaskDigest, AttachedBindingDigest: b.AttachedBindingDigest, CompletedTaskDigest: b190Digest(v), CompletionReceiptDigest: b190Digest(v + 1), WorkflowID: b.WorkflowID, WorkflowCreatedHash: b.WorkflowCreatedHash, WorkflowStartedHash: b.WorkflowStartedHash, WorkflowHeadSequence: 9, ReviewFinishedHash: b190Digest(v + 2), GateHash: b190Digest(v + 3), FinishedHash: b190Digest(v + 4), Worker: GoalDAGNativeWindowTerminalV2{worker.Subject.RunID, worker.CreationEventID, 10, b190Digest(v + 5)}, Program: GoalDAGNativeWindowTerminalV2{string(domain.NewRunID()), domain.NewID("evt"), 8, b190Digest(v + 6)}, Reviewer: GoalDAGNativeWindowTerminalV2{reviewer.Subject.RunID, reviewer.CreationEventID, 9, b190Digest(v + 7)}, SubjectVersion: b190Digest(v + 8), ReviewReceiptSHA256: b190Digest(v + 9), ReviewReportSHA256: b190Digest(v + 10), DecisionDigest: b190Digest(v + 11), PrincipalDigest: b190Digest(v + 12), CompletedAt: b190At(f.at())}
	p.Digest, _ = p.ExpectedDigest()
	return p
}
func TestNativeWindowV2B315HeldIndependentAndDependency(t *testing.T) {
	f := b315New(t)
	parentBefore := cloneGoalDAGParentTaskV1(f.parent)
	f.first(t)
	a, b := f.ids[0], f.ids[1]
	ask := f.ask(t, a)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowParkV2, TaskID: a, Ask: &ask})
	if v := f.replay(t).v; v.ActiveSlots != 1 || v.ClaimedModelRequests != 8 {
		t.Fatal(v)
	}
	if _, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, b190At(f.at())); e == nil {
		t.Fatal("unaccepted predecessor unlocked C/D")
	}
	p := f.proof(t, b)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: b, Accepted: &p})
	v := f.replay(t).v
	if v.ActiveSlots != 0 || v.ClaimedModelRequests != 8 || !v.Claims[0].Parked || !v.Claims[1].Accepted {
		t.Fatal(v)
	}
	s := f.selectWindow(t)
	if len(s.Nodes) != 1 || s.Nodes[0].TaskID != f.ids[2] || len(s.Nodes[0].Prerequisites) != 1 || s.Nodes[0].Prerequisites[0].TaskID != b || s.Nodes[0].Prerequisites[0].AcceptedProofDigest != p.Digest {
		t.Fatal(s)
	}
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowClaimV2, TaskID: f.ids[2]})
	birth := f.birth(t)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowBornV2, Birth: &birth})
	v = f.replay(t).v
	if v.ActiveSlots != 1 || v.ClaimedModelRequests != 12 || len(v.Claims) != 3 || !v.Claims[0].Parked || !v.Claims[1].Accepted || !v.Claims[2].Born || !reflect.DeepEqual(parentBefore, f.parent) {
		t.Fatal(v)
	}
	if _, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, b190At(f.at())); e == nil {
		t.Fatal("D unlocked by wrong predecessor")
	}
	ask.ObservationEpochDigest = b190Digest(3101)
	ask.QuiescenceDigest = b190Digest(3102)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowReacquireV2, TaskID: a, Ask: &ask, ParkedEventHash: v.Claims[0].ParkedEventHash})
	if v = f.replay(t).v; v.ActiveSlots != 2 || v.ClaimedModelRequests != 12 {
		t.Fatal(v)
	}
	// No real schema10 mutation; prior native V1 remains exactly as read.
	if len(f.parent.GoalDAGParentAuthority.Events) != 0 {
		t.Fatal("shadow became parent event")
	}
}
func TestNativeWindowV2B315InvalidReview(t *testing.T) {
	f := b315New(t)
	for _, mode := range []string{"duplicate run", "duplicate creation", "duplicate session", "wrong cap", "missing role", "purpose collision", "wrong graph", "expired scope", "legacy mode"} {
		t.Run(mode, func(t *testing.T) {
			q := f.p
			q.Members = append([]GoalDAGParentNativeMemberV1{}, q.Members...)
			switch mode {
			case "duplicate run":
				q.Members[1].Subject.RunID = q.Members[0].Subject.RunID
			case "duplicate creation":
				q.Members[1].CreationEventID = q.Members[0].CreationEventID
			case "duplicate session":
				q.Members[1].Subject.SessionID = q.Members[0].Subject.SessionID
			case "wrong cap":
				q.Members[0].MaxModelRequests++
			case "missing role":
				q.Members = q.Members[1:]
			case "purpose collision":
				q.ApprovalReceiptDigest = f.m.ApprovalReceiptDigest
			case "wrong graph":
				q.GraphDigest = b190Digest(7000)
			case "expired scope":
				q.ExpiresAt = b190At(1001)
			case "legacy mode":
				q.Mode = "legacy"
			}
			q.Digest, _ = q.ExpectedDigest()
			if q.Validate(f.m) == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
}
func TestNativeWindowV2B315Hold(t *testing.T) {
	f := b315New(t)
	s, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, nil, b190At(f.at()))
	if e != nil {
		t.Fatal(e)
	}
	bad := s
	bad.Nodes = append([]GoalDAGNativeWindowNodeV2{}, s.Nodes...)
	bad.Nodes[0], bad.Nodes[1] = bad.Nodes[1], bad.Nodes[0]
	bad.Digest, _ = bad.ExpectedDigest()
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowSelectV2, Selection: &bad})
	if _, e = DraftGoalDAGNativeWindowShadowV2(f.parent, f.p, nil, b190Digest(9999), GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowSelectV2, Selection: &s, At: b190At(f.at())}); e == nil {
		t.Fatal("stale head")
	}
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowSelectV2, Selection: &s})
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowClaimV2, TaskID: f.ids[1]})
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowClaimV2, TaskID: f.ids[0]})
	if _, e = PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, b190At(f.at())); e == nil {
		t.Fatal("unknown partial birth opened next")
	}
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowBornV2, Birth: &GoalDAGNativeWindowBirthV2{Version: 2}})
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowClaimV2, TaskID: f.ids[1]})
	birth := f.birth(t)
	partial := birth
	partial.Children = partial.Children[:1]
	partial.Digest, _ = partial.ExpectedDigest()
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowBornV2, Birth: &partial})
	wrong := birth
	wrong.Children = append([]GoalDAGNativeCohortChildBirthV1{}, birth.Children...)
	wrong.Children[0].SelectionDigest = b190Digest(9990)
	wrong.Digest, _ = wrong.ExpectedDigest()
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowBornV2, Birth: &wrong})
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowBornV2, Birth: &birth})
	a, b := f.ids[0], f.ids[1]
	ask := f.ask(t, a)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowParkV2, TaskID: a, Ask: &ask})
	held := f.proof(t, a)
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: a, Accepted: &held})
	for _, mode := range []string{"legacy completion", "foreign claim", "wrong birth", "foreign review", "program reserved", "duplicate decision", "empty report", "wrong revision", "copied proof"} {
		t.Run(mode, func(t *testing.T) {
			p := f.proof(t, b)
			switch mode {
			case "legacy completion":
				p.NativeSelectionDigest = ""
			case "foreign claim":
				p.ClaimDigest = b190Digest(9992)
			case "wrong birth":
				p.BirthDigest = b190Digest(9993)
			case "foreign review":
				p.Reviewer.RunID = f.members[1].Subject.RunID
			case "program reserved":
				p.Program.RunID = f.members[0].Subject.RunID
			case "duplicate decision":
				p.DecisionDigest = f.p.ApprovalReceiptDigest
			case "empty report":
				p.ReviewReportSHA256 = ""
			case "wrong revision":
				p.CompletedRevision--
			case "copied proof":
				p = held
			}
			p.Digest, _ = p.ExpectedDigest()
			f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: b, Accepted: &p})
		})
	}
	p := f.proof(t, b)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: b, Accepted: &p})
	next, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, b190At(f.at()))
	if e != nil {
		t.Fatal(e)
	}
	next.Nodes[0].Prerequisites[0].AcceptedProofDigest = b190Digest(9990)
	next.Digest, _ = next.ExpectedDigest()
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowSelectV2, Selection: &next})
	if _, e = PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, f.p.ExpiresAt); e == nil {
		t.Fatal("expired preview")
	}
	tampered := append([]GoalDAGNativeWindowEventV2{}, f.events...)
	tampered[1].TaskID = f.ids[3]
	if _, e = ReadGoalDAGNativeWindowShadowV2(f.parent, f.p, tampered); e == nil {
		t.Fatal("tampered history")
	}
}

func TestNativeWindowV2B315BoundsAndDeterminism(t *testing.T) {
	t.Run("short event cap cannot open unfinishable selected window", func(t *testing.T) {
		f := b315New(t)
		p, e := NewGoalDAGNativeWindowPolicyV2(f.m, b190Digest(1001), f.m.Principal, b190At(22), b190At(900), 4, 5, f.members)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = PreviewGoalDAGNativeWindowV2(f.parent, p, nil, b190At(30)); e == nil {
			t.Fatal("opened window without required terminal positions")
		}
	})
	t.Run("reserve terminal positions before park", func(t *testing.T) {
		f := b315New(t)
		p, e := NewGoalDAGNativeWindowPolicyV2(f.m, b190Digest(1001), f.m.Principal, b190At(22), b190At(900), 4, 6, f.members)
		if e != nil {
			t.Fatal(e)
		}
		f.p = p
		f.first(t)
		ask := f.ask(t, f.ids[0])
		f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowParkV2, TaskID: f.ids[0], Ask: &ask})
		for _, id := range f.ids[:2] {
			proof := f.proof(t, id)
			f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: id, Accepted: &proof})
		}
		v := f.replay(t).v
		if v.ActiveSlots != 0 || v.ClaimedModelRequests != 8 || v.ParentSequence != 6 {
			t.Fatal(v)
		}
		if _, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, b190At(f.at())); e == nil {
			t.Fatal("event cap widened")
		}
	})
	t.Run("window bound without budget refund", func(t *testing.T) {
		f := b315New(t)
		p, e := NewGoalDAGNativeWindowPolicyV2(f.m, b190Digest(1001), f.m.Principal, b190At(22), b190At(900), 1, 64, f.members)
		if e != nil {
			t.Fatal(e)
		}
		f.p = p
		f.first(t)
		proof := f.proof(t, f.ids[1])
		f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: f.ids[1], Accepted: &proof})
		if _, e = PreviewGoalDAGNativeWindowV2(f.parent, f.p, f.events, b190At(f.at())); e == nil {
			t.Fatal("window bound widened")
		}
	})
	t.Run("three ready originals select lowest two only", func(t *testing.T) {
		f := b315New(t)
		graph, _ := f.m.Graph.Normalize()
		graph.Nodes[2].DependsOn = []ID{}
		m, e := NewGoalDAGParentCapacityMandateV1(graph, f.m.Principal, f.m.ApprovalReceiptDigest, f.m.ApprovedAt, f.m.ExpiresAt)
		if e != nil {
			t.Fatal(e)
		}
		members := append([]GoalDAGParentNativeMemberV1{}, f.members...)
		for i := range members {
			if ID(members[i].Subject.TaskID) == f.ids[2] {
				members[i].NodeDigest, _ = graph.Nodes[2].Digest()
			}
		}
		p, e := NewGoalDAGNativeWindowPolicyV2(m, b190Digest(1001), m.Principal, b190At(22), b190At(900), 4, 64, members)
		if e != nil {
			t.Fatal(e)
		}
		original, e := OriginalGoalDAGParentCapacityTaskV1(f.parent)
		if e != nil {
			t.Fatal(e)
		}
		parent, e := ActivateGoalDAGParentCapacityV1(original, m, b190At(21))
		if e != nil {
			t.Fatal(e)
		}
		s, e := PreviewGoalDAGNativeWindowV2(parent, p, nil, b190At(30))
		if e != nil || len(s.Nodes) != 2 || s.Nodes[0].TaskID != f.ids[0] || s.Nodes[1].TaskID != f.ids[1] {
			t.Fatal(s, e)
		}
	})
}

func TestNativeWindowV2B315ExactEmptyPrerequisiteBytes(t *testing.T) {
	f := b315New(t)
	s, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, nil, b190At(f.at()))
	if e != nil {
		t.Fatal(e)
	}
	// Mutating canonical empty [] to absent/null changes the actual reviewed
	// bytes even if the copied old digest remains valid after coercion.
	s.Nodes[0].Prerequisites = nil
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowSelectV2, Selection: &s})
}

func TestNativeWindowV2B315LatestActivityChronology(t *testing.T) {
	f := b315New(t)
	f.first(t)
	a := f.ids[0]
	ask := f.ask(t, a)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowParkV2, TaskID: a, Ask: &ask})
	park := f.replay(t).v.Claims[0].ParkedEventHash
	ask.ObservationEpochDigest = b190Digest(9970)
	ask.QuiescenceDigest = b190Digest(9971)
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowReacquireV2, TaskID: a, Ask: &ask, ParkedEventHash: park})
	p := f.proof(t, a)
	p.CompletedAt = f.events[len(f.events)-2].At
	p.Digest, _ = p.ExpectedDigest()
	f.refused(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: a, Accepted: &p})
	p.CompletedAt = f.events[len(f.events)-1].At
	p.Digest, _ = p.ExpectedDigest()
	f.append(t, GoalDAGNativeWindowEventV2{Kind: GoalDAGNativeWindowAcceptedV2, TaskID: a, Accepted: &p})
	if !f.replay(t).v.Claims[0].Accepted {
		t.Fatal("exact latest activity proof held")
	}
}
func TestNativeWindowV2B315RequiresPristineParent(t *testing.T) {
	f := b315New(t)
	progressed, e := AdvanceGoalDAGParentCapacityV1(f.parent, f.m.MandateDigest, GoalDAGParentCapacityClaimV1, f.ids[0], nil, b190At(25))
	if e != nil {
		t.Fatal(e)
	}
	if progressed.Revision == f.parent.Revision {
		t.Fatal("not progressed")
	}
	// Old planner received no parent body; it could still select original A
	// despite the actual canonical parent row already having claimed it.
	if s, e := PreviewGoalDAGNativeWindowV2(progressed, f.p, nil, b190At(30)); e == nil || len(s.Nodes) != 0 {
		t.Fatal("progressed original parent ignored", e)
	}
	if s, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, nil, b190At(30)); e != nil || len(s.Nodes) != 2 || s.PriorParentHead != f.m.MandateDigest || s.PriorParentRevision != f.parent.Revision {
		t.Fatal("actual pristine parent", s, e)
	}
	forged := f.parent
	forged.Revision++
	if _, e := PreviewGoalDAGNativeWindowV2(forged, f.p, nil, b190At(30)); e == nil {
		t.Fatal("forged pristine revision")
	}
	other := f.parent
	other.UpdatedAt = b190At(22)
	if _, e := PreviewGoalDAGNativeWindowV2(other, f.p, nil, b190At(30)); e == nil {
		t.Fatal("forged pristine time")
	}

}
