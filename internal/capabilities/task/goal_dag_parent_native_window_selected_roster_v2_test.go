package task

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func b366ClaimAll(t *testing.T, p Task, v GoalDAGParentCapacityViewV1) (Task, GoalDAGParentCapacityViewV1) {
	t.Helper()
	for i, n := range v.WindowSelectionV2.Nodes {
		c, e := PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, n.TaskID, b190At(32+int64(i)))
		if e != nil {
			t.Fatal(e)
		}
		p, e = ClaimGoalDAGNativeWindowMemberV2(p, v.HeadDigest, c, c.ClaimedAt)
		if e != nil {
			t.Fatal(e)
		}
		v, e = ReadGoalDAGParentCapacityV1(p)
		if e != nil {
			t.Fatal(e)
		}
	}
	return p, v
}

func b366Fixture(t *testing.T) (*b315Fixture, Task, GoalDAGParentCapacityViewV1, GoalDAGNativeWindowSelectedRosterV2) {
	t.Helper()
	f, p, v := b356Selected(t)
	p, v = b366ClaimAll(t, p, v)
	r, e := PreviewGoalDAGNativeWindowSelectedRosterV2(p, v.HeadDigest, b190At(35))
	if e != nil {
		t.Fatal(e)
	}
	return f, p, v, r
}

func b366Budget() contract.ScopedPermissionBudgetV1 {
	return contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}
}

func TestB366SelectedRosterExactOriginalAndFeasibility(t *testing.T) {
	f, p, v, r := b366Fixture(t)
	before, _ := json.Marshal(p)
	if r.ParentID != p.ID || r.ParentRevision != p.Revision || r.ParentSequence != 4 || r.ParentHead != v.HeadDigest || r.OriginalGoalRevision != f.m.Graph.GoalRevision || r.SelectionDigest != v.WindowSelectionV2.Digest || r.SelectionEventHash != p.GoalDAGParentAuthority.Events[1].EventHash || r.PolicyDigest != f.p.Digest || r.ParentScopeDigest != f.m.Graph.ParentScopeDigest || r.GraphDigest != f.m.GraphDigest || r.MandateDigest != f.m.MandateDigest || r.PolicyApprovalReceiptDigest != f.p.ApprovalReceiptDigest || r.OriginalApprovalReceiptDigest != f.m.ApprovalReceiptDigest || r.Principal != f.m.Principal || len(r.Members) != 4 {
		t.Fatal("original native roster coordinates")
	}
	for _, x := range r.Members {
		if x.Member.Subject.TaskID == string(f.ids[2]) || x.Member.Subject.TaskID == string(f.ids[3]) {
			t.Fatal("future dependent authority")
		}
		exact := false
		for _, c := range v.WindowClaimsV2 {
			if c.Claim.TaskID == ID(x.Member.Subject.TaskID) && x.ClaimDigest == c.Claim.Digest && x.ClaimEventHash == c.EventHash {
				exact = true
			}
		}
		if !exact {
			t.Fatal("claim provenance")
		}
	}
	if _, e := NewGoalDAGParentNativeRosterV1(f.m, f.p.Members); e == nil {
		t.Fatal("legacy static graph widened")
	}
	a, e := GoalDAGNativeWindowSelectedScopeAnchorV2(p, v.HeadDigest, r, b190At(35))
	if e != nil {
		t.Fatal(e)
	}
	again, e := GoalDAGNativeWindowSelectedScopeAnchorV2(p, v.HeadDigest, r, b190At(36))
	if e != nil || again != a {
		t.Fatal("anchor should remain same while exact source current", e)
	}
	out, e := PreviewGoalDAGNativeWindowScopeFeasibilityV2(p, v.HeadDigest, r, b366Budget(), b190At(35), b190At(100))
	if e != nil || out.ScopeKind != "goal" || out.ScopeID != string(f.m.Graph.GoalID) || out.ScopeRevision != f.m.Graph.GoalRevision || out.ScopeAnchorDigest != a || out.RosterDigest != r.Digest || len(out.Subjects) != 2 || len(out.PatchRoots) != 2 || out.ExistingOwedEvents != 3 || out.AdditionalRequiredEvents != 9 || out.RemainingEventCapacity != f.p.MaxEvents-15 {
		t.Fatal("pure feasibility", e)
	}
	for i, s := range out.Subjects {
		if s.Role != "worker" || out.PatchRoots[i].SubjectRunID != s.RunID || out.PatchRoots[i].Path != "fixture.txt" {
			t.Fatal("role/literal scope")
		}
	}
	for i := range r.Members {
		if r.Members[i].Member.PatchLeaf != nil {
			r.Members[i].Member.PatchLeaf.Path = "mutated"
			break
		}
	}
	after, _ := json.Marshal(p)
	if !reflect.DeepEqual(before, after) || p.ValidateSchema() != nil {
		t.Fatal("roster aliases native parent")
	}
}

func TestB366RosterRejectsUnclaimedAndForged(t *testing.T) {
	f, p, v := b356Selected(t)
	if _, e := PreviewGoalDAGNativeWindowSelectedRosterV2(p, v.HeadDigest, b190At(35)); e == nil {
		t.Fatal("unclaimed selected")
	}
	c, e := PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, v.WindowSelectionV2.Nodes[0].TaskID, b190At(32))
	if e != nil {
		t.Fatal(e)
	}
	p, e = ClaimGoalDAGNativeWindowMemberV2(p, v.HeadDigest, c, c.ClaimedAt)
	if e != nil {
		t.Fatal(e)
	}
	v, e = ReadGoalDAGParentCapacityV1(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := PreviewGoalDAGNativeWindowSelectedRosterV2(p, v.HeadDigest, b190At(35)); e == nil {
		t.Fatal("partially claimed selected")
	}
	if _, e := PreviewGoalDAGNativeWindowSelectedRosterV2(f.parent, f.m.MandateDigest, b190At(35)); e == nil {
		t.Fatal("pristine or shadow source")
	}
	for _, name := range []string{"head", "revision", "parent", "policy", "selection event", "claim event", "claim digest", "coordinate", "foreign task", "role", "leaf same coordinate", "duplicate", "order", "omit", "principal", "approval", "scope"} {
		t.Run(name, func(t *testing.T) {
			f, p, v, r := b366Fixture(t)
			switch name {
			case "head":
				r.ParentHead = f.m.MandateDigest
			case "revision":
				r.ParentRevision++
			case "parent":
				r.ParentID = f.ids[3]
			case "policy":
				r.PolicyDigest = b190Digest(999)
			case "selection event":
				r.SelectionEventHash = b190Digest(999)
			case "claim event":
				r.Members[0].ClaimEventHash = b190Digest(999)
			case "claim digest":
				r.Members[0].ClaimDigest = b190Digest(999)
			case "coordinate":
				r.Members[0].CoordinateDigest = b190Digest(999)
			case "foreign task":
				r.Members[0].Member.Subject.TaskID = string(f.ids[3])
			case "role":
				r.Members[0].Member.Subject.Role = "worker"
			case "leaf same coordinate":
				for i := range r.Members {
					if r.Members[i].Member.PatchLeaf != nil {
						r.Members[i].Member.PatchLeaf.Path = "different.txt"
						break
					}
				}
			case "duplicate":
				r.Members[0] = r.Members[1]
			case "order":
				r.Members[0], r.Members[1] = r.Members[1], r.Members[0]
			case "omit":
				r.Members = r.Members[:3]
			case "principal":
				r.Principal = "other"
			case "approval":
				r.PolicyApprovalReceiptDigest = r.OriginalApprovalReceiptDigest
			case "scope":
				r.ParentScopeDigest = b190Digest(999)
			}
			r.Digest, _ = r.ExpectedDigest()
			if _, e := GoalDAGNativeWindowSelectedScopeAnchorV2(p, v.HeadDigest, r, b190At(35)); e == nil {
				t.Fatal("forged roster anchor")
			}
			if out, e := PreviewGoalDAGNativeWindowScopeFeasibilityV2(p, v.HeadDigest, r, b366Budget(), b190At(35), b190At(100)); e == nil || out.ScopeAnchorDigest != "" {
				t.Fatal("forged roster feasibility")
			}
		})
	}
}

func TestB366ScopeFeasibilityLimitsAndNoRefill(t *testing.T) {
	f, p, v, r := b366Fixture(t)
	for _, name := range []string{"program", "actions", "patch bound", "single bound", "expired", "future expiry", "before head", "stale head"} {
		t.Run(name, func(t *testing.T) {
			b := b366Budget()
			issued, expires, head := b190At(35), b190At(100), v.HeadDigest
			switch name {
			case "program":
				b.MaxPrograms = 1
			case "actions":
				b.MaxActions = 3
			case "patch bound":
				b.MaxPatchBytes = 129
			case "single bound":
				b.MaxSinglePatchBytes = 63
			case "expired":
				issued = f.p.ExpiresAt
				expires = b190At(950)
			case "future expiry":
				expires = b190At(901)
			case "before head":
				issued = b190At(30)
			case "stale head":
				head = f.m.MandateDigest
			}
			if _, e := PreviewGoalDAGNativeWindowScopeFeasibilityV2(p, head, r, b, issued, expires); e == nil {
				t.Fatal("invalid budget/time/head")
			}
		})
	}
	// A historically valid minimal window with no extra scope-stage slots
	// remains a valid reservation, never a silently expanded authority.
	policy, e := NewGoalDAGNativeWindowPolicyV2(f.m, f.p.ApprovalReceiptDigest, f.p.Principal, f.p.ApprovedAt, f.p.ExpiresAt, 4, 6, f.p.Members)
	if e != nil {
		t.Fatal(e)
	}
	declared, e := DeclareGoalDAGNativeWindowV2(f.parent, f.m.MandateDigest, policy, b190At(30))
	if e != nil {
		t.Fatal(e)
	}
	x, e := ReadGoalDAGParentCapacityV1(declared)
	if e != nil {
		t.Fatal(e)
	}
	s, e := PreviewGoalDAGNativeWindowInitialSelectionV2(declared, x.HeadDigest, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	selected, e := SelectGoalDAGNativeWindowInitialV2(declared, x.HeadDigest, s, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	x, e = ReadGoalDAGParentCapacityV1(selected)
	if e != nil {
		t.Fatal(e)
	}
	complete, x := b366ClaimAll(t, selected, x)
	roster, e := PreviewGoalDAGNativeWindowSelectedRosterV2(complete, x.HeadDigest, b190At(35))
	if e != nil {
		t.Fatal("minimal valid factual roster", e)
	}
	if _, e = PreviewGoalDAGNativeWindowScopeFeasibilityV2(complete, x.HeadDigest, roster, b366Budget(), b190At(35), b190At(100)); e == nil {
		t.Fatal("silent scope slot refill")
	}
}
