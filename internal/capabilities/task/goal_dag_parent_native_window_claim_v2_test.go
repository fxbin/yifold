package task

import (
	"reflect"
	"testing"
)

func b356Selected(t *testing.T) (*b315Fixture, Task, GoalDAGParentCapacityViewV1) {
	t.Helper()
	f, p, v := b347Declared(t)
	s, e := PreviewGoalDAGNativeWindowInitialSelectionV2(p, v.HeadDigest, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	p, e = SelectGoalDAGNativeWindowInitialV2(p, v.HeadDigest, s, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	v, e = ReadGoalDAGParentCapacityV1(p)
	if e != nil {
		t.Fatal(e)
	}
	return f, p, v
}

func TestB356NativeWindowCanonicalReservations(t *testing.T) {
	f, p, v := b356Selected(t)
	selected := v.WindowSelectionV2
	if len(selected.Nodes) != 2 || v.ActiveSlots != 0 || len(v.WindowClaimsV2) != 0 {
		t.Fatal("selected original")
	}
	if _, e := PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, selected.Nodes[1].TaskID, b190At(32)); e == nil {
		t.Fatal("out of canonical order")
	}
	if _, e := PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, f.ids[2], b190At(32)); e == nil {
		t.Fatal("dependent claim")
	}
	for i, n := range selected.Nodes {
		c, e := PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, n.TaskID, b190At(32+int64(i)))
		if e != nil {
			t.Fatal(e)
		}
		if c.PriorParentSequence != uint64(2+i) || c.PriorParentRevision != p.Revision || c.PriorParentHead != v.HeadDigest || c.MemberOrdinal != uint64(i+1) || c.RemainingOwedEvents != uint64(4-i) || c.SelectionDigest != selected.Digest || c.SelectionEventHash != p.GoalDAGParentAuthority.Events[1].EventHash || c.WindowOrdinal != 1 || c.TaskID != n.TaskID || c.WorkerCoordinateDigest != n.WorkerCoordinateDigest || c.ReviewerCoordinateDigest != n.ReviewerCoordinateDigest || c.MaxModelRequests != n.MaxModelRequests {
			t.Fatal("claim exact source")
		}
		next, e := ClaimGoalDAGNativeWindowMemberV2(p, v.HeadDigest, c, b190At(32+int64(i)))
		if e != nil {
			t.Fatal(e)
		}
		if ValidateGoalDAGNativeWindowClaimTransitionV2(p, next, false) != nil || ValidateGoalDAGNativeWindowClaimTransitionV2(p, next, true) == nil || ValidateGoalDAGParentCapacityTransitionV1(p, next, false) == nil || ValidateGoalDAGNativeWindowInitialSelectionTransitionV2(p, next, false) == nil {
			t.Fatal("claim CAS partition")
		}
		w, e := ReadGoalDAGParentCapacityV1(next)
		if e != nil || w.Sequence != uint64(3+i) || w.ActiveSlots != i+1 || w.ClaimedModelRequests != v.ClaimedModelRequests+n.MaxModelRequests || len(w.WindowClaimsV2) != i+1 || len(w.Claims) != 0 || w.NativeScope != nil || w.SharedOutput != nil || !w.ReviewOnly || !reflect.DeepEqual(w.WindowClaimsV2[i].Claim, c) || w.WindowClaimsV2[i].EventHash != w.HeadDigest || !reflect.DeepEqual(next.GoalDAGParentAuthority.Events[:2], p.GoalDAGParentAuthority.Events[:2]) {
			t.Fatal("parent-only reservations", e)
		}
		if _, e = PreviewGoalDAGNativeWindowClaimV2(next, w.HeadDigest, n.TaskID, b190At(34)); e == nil {
			t.Fatal("duplicate")
		}
		c.NodeDigest = "mutated caller"
		w.WindowClaimsV2[i].Claim.NodeDigest = "mutated view"
		if next.ValidateSchema() != nil {
			t.Fatal("aliased claim")
		}
		p = next
		v, e = ReadGoalDAGParentCapacityV1(p)
		if e != nil {
			t.Fatal(e)
		}
	}
	if _, e := PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, f.ids[3], b190At(35)); e == nil {
		t.Fatal("refill/dependent")
	}
	if _, e := AdvanceGoalDAGParentCapacityV1(p, v.HeadDigest, GoalDAGParentCapacityClaimV1, f.ids[3], nil, b190At(35)); e == nil {
		t.Fatal("legacy mode reuse")
	}
}

func TestB356NativeWindowForgedReservations(t *testing.T) {
	for _, name := range []string{"parent", "revision", "sequence", "head", "policy", "graph", "mandate", "selection", "selection event", "window ordinal", "member ordinal", "owed", "task", "node", "goal criterion", "child criterion", "physical", "worker", "reviewer", "max requests", "time", "mixed legacy", "mixed declaration", "mixed selection", "mixed scope", "wrong kind"} {
		t.Run(name, func(t *testing.T) {
			f, p, v := b356Selected(t)
			c, e := PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, v.WindowSelectionV2.Nodes[0].TaskID, b190At(32))
			if e != nil {
				t.Fatal(e)
			}
			next, e := ClaimGoalDAGNativeWindowMemberV2(p, v.HeadDigest, c, c.ClaimedAt)
			if e != nil {
				t.Fatal(e)
			}
			row := &next.GoalDAGParentAuthority.Events[2]
			switch name {
			case "parent":
				c.ParentID = f.ids[3]
			case "revision":
				c.PriorParentRevision++
			case "sequence":
				c.PriorParentSequence++
			case "head":
				c.PriorParentHead = f.m.MandateDigest
			case "policy":
				c.PolicyDigest = b190Digest(901)
			case "graph":
				c.GraphDigest = b190Digest(902)
			case "mandate":
				c.MandateDigest = b190Digest(903)
			case "selection":
				c.SelectionDigest = b190Digest(904)
			case "selection event":
				c.SelectionEventHash = b190Digest(905)
			case "window ordinal":
				c.WindowOrdinal++
			case "member ordinal":
				c.MemberOrdinal++
			case "owed":
				c.RemainingOwedEvents--
			case "task":
				c.TaskID = f.ids[2]
			case "node":
				c.NodeDigest = b190Digest(906)
			case "goal criterion":
				c.GoalCriterionID = "other"
			case "child criterion":
				c.ChildCriterionID = "other"
			case "physical":
				c.PhysicalScopeDigest = b190Digest(907)
			case "worker":
				c.WorkerCoordinateDigest = b190Digest(908)
			case "reviewer":
				c.ReviewerCoordinateDigest = b190Digest(909)
			case "max requests":
				c.MaxModelRequests++
			case "time":
				c.ClaimedAt = b190At(33)
			case "mixed legacy":
				row.ClaimDigest = b190Digest(910)
			case "mixed declaration":
				row.WindowV2 = v.WindowV2
			case "mixed selection":
				row.WindowSelectionV2 = v.WindowSelectionV2
			case "mixed scope":
				row.NativeScope = &GoalDAGParentScopedPermissionEvidenceV1{}
			case "wrong kind":
				row.Kind = GoalDAGParentCapacityClaimV1
			}
			c.Digest, _ = c.ExpectedDigest()
			row.WindowClaimV2 = &c
			row.EventHash, _ = row.expectedHash()
			if next.ValidateSchema() == nil || ValidateGoalDAGNativeWindowClaimTransitionV2(p, next, false) == nil {
				t.Fatal("rehashed malformed native claim")
			}
		})
	}
}
