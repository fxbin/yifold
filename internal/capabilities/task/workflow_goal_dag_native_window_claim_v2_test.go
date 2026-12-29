package task

import (
	"encoding/json"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"reflect"
	"sort"
	"testing"
	"time"
)

func b390Original(t *testing.T) (Task, GoalDAGParentCapacityViewV1, []Task) {
	return b390OriginalWithGrantExpiry(t, b190At(100))
}
func b390OriginalWithGrantExpiry(t *testing.T, expiry time.Time) (Task, GoalDAGParentCapacityViewV1, []Task) {
	t.Helper()
	parent, m, members, children := b390Graph(t)
	policy, e := NewGoalDAGNativeWindowPolicyV2(m, b190Digest(1001), m.Principal, b190At(22), b190At(900), 4, 64, members)
	if e != nil {
		t.Fatal(e)
	}
	parent, e = DeclareGoalDAGNativeWindowV2(parent, m.MandateDigest, policy, b190At(30))
	if e != nil {
		t.Fatal(e)
	}
	v, e := ReadGoalDAGParentCapacityV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	s, e := PreviewGoalDAGNativeWindowInitialSelectionV2(parent, v.HeadDigest, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	parent, e = SelectGoalDAGNativeWindowInitialV2(parent, v.HeadDigest, s, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	v, e = ReadGoalDAGParentCapacityV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	parent, v = b366ClaimAll(t, parent, v)
	roster, e := PreviewGoalDAGNativeWindowSelectedRosterV2(parent, v.HeadDigest, b190At(35))
	if e != nil {
		t.Fatal(e)
	}
	grant := b373Grant(t, parent, v, roster)
	grant.Review.ExpiresAt = expiry
	grant.ReviewDigest, e = grant.Review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	issue, e := PreviewGoalDAGNativeWindowScopeIssueV2(parent, v.HeadDigest, grant, b190At(37))
	if e != nil {
		t.Fatal(e)
	}
	parent, e = RecordGoalDAGNativeWindowScopeIssueIntentV2(parent, v.HeadDigest, issue, issue.IntentAt)
	if e != nil {
		t.Fatal(e)
	}
	v, e = ReadGoalDAGParentCapacityV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	h, e := contract.ScopedPermissionGenesisHeadV1(grant)
	if e != nil {
		t.Fatal(e)
	}
	pin := GoalDAGParentScopedPermissionPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ScopeKey: issue.ScopeKey, GrantDigest: issue.GrantDigest}
	bind, e := PreviewGoalDAGNativeWindowScopeBindV2(parent, v.HeadDigest, pin, h, b190At(38))
	if e != nil {
		t.Fatal(e)
	}
	parent, e = BindGoalDAGNativeWindowScopeGenesisV2(parent, v.HeadDigest, bind, bind.BoundAt)
	if e != nil {
		t.Fatal(e)
	}
	v, e = ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.Sequence != 6 {
		t.Fatal("original bind6", e)
	}
	return parent, v, children
}
func b390Coords(v GoalDAGParentCapacityViewV1, original Task) GoalDAGNativeWorkerCoordinatesV1 {
	for _, m := range v.WindowV2.Members {
		if m.Subject.TaskID == string(original.ID) && m.Subject.Role == contract.SharedModelOutputWorkerV1 {
			return GoalDAGNativeWorkerCoordinatesV1{RunID: m.Subject.RunID, SessionID: m.Subject.SessionID, CreationEventID: m.CreationEventID, ConfigFingerprint: m.Subject.ConfigFingerprint, ToolManifestDigest: m.Subject.ToolManifestDigest, MaxModelRequests: m.MaxModelRequests}
		}
	}
	return GoalDAGNativeWorkerCoordinatesV1{}
}
func TestB390ExactSelectedOriginalPreparedOnly(t *testing.T) {
	parent, v, children := b390Original(t)
	before, _ := json.Marshal(parent)
	for j, c := range children {
		if _, e := NewGoalDAGNativeClaimBindingV1(parent, v.HeadDigest, c, b390Coords(v, c), nil, b190At(39)); e == nil {
			t.Fatal("old static unexpectedly accepted true native scope")
		}
		b, e := NewGoalDAGNativeWindowClaimBindingV2(parent, v.HeadDigest, c, b190At(39))
		if j >= 2 {
			if e == nil {
				t.Fatal("dependent prepared")
			}
			continue
		}
		if e != nil {
			t.Fatal(j, e)
		}
		a := b.GoalDAGClaim.NativeParent
		if a.WindowV2 == nil || a.SelectedMode != GoalDAGNativeWindowScopedV2 || b.PlanMode != GoalDAGNativeWindowClaimBindingModeV2 || a.ClaimSequence != uint64(j+3) || a.ObservedParentSequence != 6 || a.ObservedParentHead != v.HeadDigest || a.ClaimEventHash != v.WindowClaimsV2[j].EventHash || b.GoalDAGClaim.ClaimDigest != v.WindowClaimsV2[j].Claim.Digest || a.ScopeGrantMismatchForTest(v) || a.Worker != b390Coords(v, c) || a.ExpiresAt != b190At(100) {
			t.Fatal("original claim/bind/role/expiry coordinates", j)
		}
		prev := c
		if e = c.PrepareGoalDAGNativeClaimV1(b); e == nil {
			t.Fatal("V1 prepare admitted V2")
		}
		c = prev
		if e = c.PrepareGoalDAGClaimV1(b); e == nil {
			t.Fatal("legacy prepare admitted V2")
		}
		c = prev
		if e = c.PrepareGoalDAGNativeWindowClaimV2(b); e != nil {
			t.Fatal(e)
		}
		c.Revision++
		if c.ValidateSchema() != nil || c.WorkflowBinding.Attached || ValidateGoalDAGNativeWindowPreparedFromParentV2(parent, v.HeadDigest, prev, c, b190At(39)) != nil || ValidateGoalParallelBatchTransitionForV1(prev, c, false, GoalDAGNativeWindowClaimCASPrepareV2) != nil || ValidateGoalParallelBatchTransitionForV1(prev, c, false, GoalDAGClaimCASPrepareV1) == nil || ValidateGoalParallelBatchTransitionForV1(prev, c, true, GoalDAGNativeWindowClaimCASPrepareV2) == nil || c.AttachWorkflow() == nil || c.AttachGoalDAGNativeSelectedClaimV1(GoalDAGClaimAttachmentV1{}) == nil {
			t.Fatal("prepared mode partition", j)
		}
		if e = c.PrepareGoalDAGNativeWindowClaimV2(b); e == nil {
			t.Fatal("duplicate prepared")
		}
		a.WindowV2.WorkerLeaf.Path = "drift.txt"
		if c.ValidateSchema() != nil {
			t.Fatal("prepared aliases caller")
		}
	}
	after, _ := json.Marshal(parent)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("parent mutation")
	}
}
func (a GoalDAGNativeParentClaimAnchorV1) ScopeGrantMismatchForTest(v GoalDAGParentCapacityViewV1) bool {
	return a.ScopedGrantDigest != v.WindowScopeBindV2.Bind.GrantDigest || a.WindowV2.Bind != v.WindowScopeBindV2.Bind
}
func TestB390MalformedAndStaleHold(t *testing.T) {
	parent, v, children := b390Original(t)
	c := children[0]
	if _, e := NewGoalDAGNativeWindowClaimBindingV2(parent, b190Digest(9999), c, b190At(39)); e == nil {
		t.Fatal("wrong head")
	}
	if _, e := NewGoalDAGNativeWindowClaimBindingV2(parent, v.HeadDigest, c, b190At(100)); e == nil {
		t.Fatal("expired grant")
	}
	if _, e := NewGoalDAGNativeWindowClaimBindingV2(parent, v.HeadDigest, c, b190At(37)); e == nil {
		t.Fatal("before native bind")
	}
	drift := c
	drift.Revision++
	if _, e := NewGoalDAGNativeWindowClaimBindingV2(parent, v.HeadDigest, drift, b190At(39)); e == nil {
		t.Fatal("child drift")
	}
	before := cloneGoalDAGParentTaskV1(parent)
	before.Revision--
	before.GoalDAGParentAuthority.Events = before.GoalDAGParentAuthority.Events[:5]
	before.UpdatedAt = before.GoalDAGParentAuthority.Events[4].At
	if _, e := NewGoalDAGNativeWindowClaimBindingV2(before, before.GoalDAGParentAuthority.Events[4].EventHash, c, b190At(39)); e == nil {
		t.Fatal("unbound issue")
	}
	for _, name := range []string{"no anchor", "wrong mode", "claim event", "claim digest", "rehashed role", "bind hash", "scope pin", "scope leaf", "forged expiry", "legacy binding", "wrong child"} {
		t.Run(name, func(t *testing.T) {
			b, e := NewGoalDAGNativeWindowClaimBindingV2(parent, v.HeadDigest, c, b190At(39))
			if e != nil {
				t.Fatal(e)
			}
			d := b.GoalDAGClaim
			a := d.NativeParent
			switch name {
			case "no anchor":
				a.WindowV2 = nil
			case "wrong mode":
				a.SelectedMode = GoalDAGNativeScopedOnlyV1
			case "claim event":
				a.ClaimEventHash = b190Digest(890)
			case "claim digest":
				a.WindowV2.Claim.Digest = b190Digest(891)
			case "rehashed role":
				a.Worker.SessionID = b390Coords(v, children[1]).SessionID
			case "bind hash":
				a.ObservedParentHead = b190Digest(892)
			case "scope pin":
				a.WindowV2.Bind.Pin.Inode = 0
			case "scope leaf":
				a.WindowV2.WorkerLeaf.Path = "else.txt"
			case "forged expiry":
				a.WindowV2.GrantExpiresAt = b190At(101)
				a.ExpiresAt = b190At(101)
			case "legacy binding":
				b.PlanMode = GoalDAGNativeSelectedClaimBindingModeV1
			case "wrong child":
				d.ChildTaskID = children[1].ID
			}
			// Some coherent, rehashed structural assertions (e.g. alternate leaf or
			// expiry) cannot authenticate a source. Both the source gate AND old
			// routes must reject, even if the pure shape can be rehashed.
			a.SelectionDigest, _ = a.windowSelectionDigestV2(d)
			draft := c
			err := draft.PrepareGoalDAGNativeWindowClaimV2(b)
			if err == nil {
				if name != "scope leaf" && name != "forged expiry" {
					t.Fatal("incoherent shape accepted")
				}
				draft.Revision++
				if ValidateGoalDAGNativeWindowPreparedFromParentV2(parent, v.HeadDigest, c, draft, b190At(39)) == nil {
					t.Fatal("tamper passed exact source")
				}
			}
		})
	}
}
func TestB390CurrentObservationBoundary(t *testing.T) {
	parent, v, children := b390Original(t)
	original := children[0]
	b, e := NewGoalDAGNativeWindowClaimBindingV2(parent, v.HeadDigest, original, b190At(39))
	if e != nil {
		t.Fatal(e)
	}
	draft := original
	if e = draft.PrepareGoalDAGNativeWindowClaimV2(b); e != nil {
		t.Fatal(e)
	}
	draft.Revision++
	for _, now := range []time.Time{b190At(38), b190At(100), b190At(101), b190At(39).In(time.FixedZone("foreign", 0))} {
		if ValidateGoalDAGNativeWindowPreparedFromParentV2(parent, v.HeadDigest, original, draft, now) == nil {
			t.Fatal("invalid observation accepted", now)
		}
	}
	if ValidateGoalDAGNativeWindowPreparedFromParentV2(parent, v.HeadDigest, original, draft, b190At(39)) != nil {
		t.Fatal("exact observation")
	}
	// A separate reviewed synthetic scope remains valid across the existing age cap.
	p, w, cs := b390OriginalWithGrantExpiry(t, b190At(700))
	original = cs[0]
	b, e = NewGoalDAGNativeWindowClaimBindingV2(p, w.HeadDigest, original, b190At(39))
	if e != nil {
		t.Fatal(e)
	}
	draft = original
	if e = draft.PrepareGoalDAGNativeWindowClaimV2(b); e != nil {
		t.Fatal(e)
	}
	draft.Revision++
	boundary := p.UpdatedAt.Add(GoalDAGParentCapacityMaxActivationDelayV1)
	if !boundary.Before(b.GoalDAGClaim.NativeParent.ExpiresAt) || !boundary.Add(time.Nanosecond).Before(b.GoalDAGClaim.NativeParent.PreparedAt.Add(GoalDAGParentCapacityMaxActivationDelayV1)) || ValidateGoalDAGNativeWindowPreparedFromParentV2(p, w.HeadDigest, original, draft, boundary) != nil || ValidateGoalDAGNativeWindowPreparedFromParentV2(p, w.HeadDigest, original, draft, boundary.Add(time.Nanosecond)) == nil {
		t.Fatal("independent activation-age boundary")
	}

}
func TestB390OldNativeBytesAndModeFence(t *testing.T) {
	p, c, coords := b215Claimed(t)
	b := b215Binding(t, p, c, coords, nil, 23)
	raw, _ := json.Marshal(b)
	var round WorkflowBinding
	if json.Unmarshal(raw, &round) != nil {
		t.Fatal("legacy decode")
	}
	again, _ := json.Marshal(round)
	if !reflect.DeepEqual(raw, again) || round.GoalDAGClaim.NativeParent.WindowV2 != nil || round.ValidateGoalDAGClaimV1() != nil {
		t.Fatal("legacy bytes changed")
	}
	old := c
	if old.PrepareGoalDAGNativeClaimV1(b) != nil {
		t.Fatal("old prepare")
	}
	old.Revision++
	if ValidateGoalParallelBatchTransitionForV1(c, old, false, GoalDAGClaimCASPrepareV1) != nil || ValidateGoalParallelBatchTransitionForV1(c, old, false, GoalDAGNativeWindowClaimCASPrepareV2) == nil {
		t.Fatal("old mode partition")
	}
}

func b390Graph(t *testing.T) (Task, GoalDAGParentCapacityMandateV1, []GoalDAGParentNativeMemberV1, []Task) {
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
		n := GoalDAGNodeV1{TaskID: c.ID, GoalCriterionID: c.Definition.Goal[len(c.Definition.Goal)-1:], ChildCriterionID: "child", Plan: ReviewAnchor{TaskRevision: c.Revision, DefinitionRevision: 2, Digest: b190Digest(300 + i)}, Definition: GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(c.ID), Revision: 2, Artifact: contract.Ref{SHA256: b190Digest(400 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: c.WorkspaceHash, StateScopeHash: b190Digest(500 + i), PhysicalScopeDigest: b190Digest(600 + i), TaskDigest: cd, ConfigFingerprint: b190Digest(700 + i), MaxModelRequests: 4, DependsOn: []ID{}}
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
	return active, m, members, children
}
