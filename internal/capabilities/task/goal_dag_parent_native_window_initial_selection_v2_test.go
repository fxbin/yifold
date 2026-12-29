package task

import (
	"reflect"
	"slices"
	"testing"
)

func b347Declared(t *testing.T) (*b315Fixture, Task, GoalDAGParentCapacityViewV1) {
	t.Helper()
	f := b315New(t)
	declared, e := DeclareGoalDAGNativeWindowV2(f.parent, f.m.MandateDigest, f.p, b190At(30))
	if e != nil {
		t.Fatal(e)
	}
	v, e := ReadGoalDAGParentCapacityV1(declared)
	if e != nil || v.Sequence != 1 || v.WindowV2 == nil || v.WindowSelectionV2 != nil {
		t.Fatal("actual-shaped declared parent", e)
	}
	return f, declared, v
}

func TestB347InitialNativeSelectionOnlyRoots(t *testing.T) {
	f, parent, v := b347Declared(t)
	s, e := PreviewGoalDAGNativeWindowInitialSelectionV2(parent, v.HeadDigest, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	roots := []ID{f.ids[0], f.ids[1]}
	slices.Sort(roots)
	if len(s.Nodes) != 2 || s.Nodes[0].TaskID != roots[0] || s.Nodes[1].TaskID != roots[1] || s.Nodes[0].Prerequisites == nil || s.Nodes[1].Prerequisites == nil || len(s.Nodes[0].Prerequisites) != 0 || len(s.Nodes[1].Prerequisites) != 0 || s.OwedEvents != 5 || s.PriorParentRevision != parent.Revision || s.PriorParentSequence != 1 || s.PriorParentHead != v.HeadDigest || s.PriorParentHead == f.m.MandateDigest {
		t.Fatal("wrong canonical initial ready roots")
	}
	shadow, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, nil, b190At(31))
	if e != nil || s.Digest == shadow.Digest || s.PriorParentHead == shadow.PriorParentHead {
		t.Fatal("shadow identity substitution", e)
	}
	next, e := SelectGoalDAGNativeWindowInitialV2(parent, v.HeadDigest, s, b190At(31))
	if e != nil {
		t.Fatal(e)
	}
	w, e := ReadGoalDAGParentCapacityV1(next)
	if e != nil || w.Sequence != 2 || w.HeadDigest != next.GoalDAGParentAuthority.Events[1].EventHash || w.WindowV2.Digest != f.p.Digest || !reflect.DeepEqual(*w.WindowSelectionV2, s) || w.ActiveSlots != 0 || w.ClaimedModelRequests != 0 || len(w.Claims) != 0 || w.NativeScope != nil || w.SharedOutput != nil || !w.ReviewOnly || next.ID != parent.ID || next.Revision != parent.Revision+1 || !reflect.DeepEqual(next.GoalDAGParentAuthority.Events[0], parent.GoalDAGParentAuthority.Events[0]) {
		t.Fatal("selection altered actual authority", e)
	}
	if ValidateGoalDAGNativeWindowInitialSelectionTransitionV2(parent, next, false) != nil || ValidateGoalDAGNativeWindowInitialSelectionTransitionV2(parent, next, true) == nil || ValidateGoalDAGParentCapacityTransitionV1(parent, next, false) == nil || ValidateGoalDAGNativeWindowDeclarationTransitionV2(parent, next, false) == nil {
		t.Fatal("selection transition partition")
	}
	if _, e = PreviewGoalDAGNativeWindowInitialSelectionV2(next, w.HeadDigest, b190At(32)); e == nil {
		t.Fatal("duplicate/refill")
	}
	if _, e = AdvanceGoalDAGParentCapacityV1(next, w.HeadDigest, GoalDAGParentCapacityClaimV1, roots[0], nil, b190At(32)); e == nil {
		t.Fatal("legacy claim after selection")
	}
	s.Nodes[0].NodeDigest = "caller mutation"
	w.WindowSelectionV2.Nodes[1].NodeDigest = "view mutation"
	if next.ValidateSchema() != nil {
		t.Fatal("selection alias")
	}
}

func TestB347SelectionRejectsDriftAndForgedEvent(t *testing.T) {
	for _, name := range []string{"wrong head", "expired", "before declaration", "wrong order", "dependent", "omitted empty prerequisite", "fabricated accepted proof", "wrong cap", "wrong owed", "wrong coordinate", "shadow head", "wrong parent revision", "wrong policy", "wrong event kind", "unexpected claim", "extra scope", "duplicate selection"} {
		t.Run(name, func(t *testing.T) {
			f, parent, v := b347Declared(t)
			s, e := PreviewGoalDAGNativeWindowInitialSelectionV2(parent, v.HeadDigest, b190At(31))
			if e != nil {
				t.Fatal(e)
			}
			switch name {
			case "wrong head":
				if _, e = PreviewGoalDAGNativeWindowInitialSelectionV2(parent, b190Digest(8480), b190At(31)); e == nil {
					t.Fatal("wrong head")
				}
				return
			case "expired":
				if _, e = PreviewGoalDAGNativeWindowInitialSelectionV2(parent, v.HeadDigest, f.p.ExpiresAt); e == nil {
					t.Fatal("expiry")
				}
				return
			case "before declaration":
				if _, e = PreviewGoalDAGNativeWindowInitialSelectionV2(parent, v.HeadDigest, b190At(29)); e == nil {
					t.Fatal("retroactive")
				}
				return
			case "wrong order":
				s.Nodes[0], s.Nodes[1] = s.Nodes[1], s.Nodes[0]
			case "dependent":
				s.Nodes[0].TaskID = f.ids[2]
			case "omitted empty prerequisite":
				s.Nodes[0].Prerequisites = nil
			case "fabricated accepted proof":
				s.Nodes[0].Prerequisites = []GoalDAGNativeWindowInitialPrerequisiteV2{{f.ids[1], b190Digest(8481), b190Digest(8482)}}
			case "wrong cap":
				s.Nodes[0].MaxModelRequests++
			case "wrong owed":
				s.OwedEvents--
			case "wrong coordinate":
				s.Nodes[0].WorkerCoordinateDigest = b190Digest(8483)
			case "shadow head":
				s.PriorParentHead = f.m.MandateDigest
			case "wrong parent revision":
				s.PriorParentRevision--
			case "wrong policy":
				s.PolicyDigest = b190Digest(8484)
			case "wrong event kind", "unexpected claim", "extra scope", "duplicate selection":
				next, e := SelectGoalDAGNativeWindowInitialV2(parent, v.HeadDigest, s, b190At(31))
				if e != nil {
					t.Fatal(e)
				}
				row := &next.GoalDAGParentAuthority.Events[1]
				switch name {
				case "wrong event kind":
					row.Kind = GoalDAGParentCapacityClaimV1
				case "unexpected claim":
					row.ClaimDigest = b190Digest(8485)
				case "extra scope":
					row.NativeScope = &GoalDAGParentScopedPermissionEvidenceV1{}
				case "duplicate selection":
					q := *row
					q.Sequence = 3
					q.PreviousHash = row.EventHash
					q.At = b190At(32)
					q.EventHash, _ = q.expectedHash()
					next.GoalDAGParentAuthority.Events = append(next.GoalDAGParentAuthority.Events, q)
					next.Revision++
					next.UpdatedAt = q.At
				}
				row.EventHash, _ = row.expectedHash()
				if next.ValidateSchema() == nil || ValidateGoalDAGNativeWindowInitialSelectionTransitionV2(parent, next, false) == nil {
					t.Fatal("rehash event admitted")
				}
				return
			}
			s.Digest, _ = s.ExpectedDigest()
			if n, e := SelectGoalDAGNativeWindowInitialV2(parent, v.HeadDigest, s, b190At(31)); e == nil || n.ID != "" {
				t.Fatal("forged selection")
			}
			// Rehash the real event independently, not just constructor rejection.
			good, _ := PreviewGoalDAGNativeWindowInitialSelectionV2(parent, v.HeadDigest, b190At(31))
			next, e := SelectGoalDAGNativeWindowInitialV2(parent, v.HeadDigest, good, b190At(31))
			if e != nil {
				t.Fatal(e)
			}
			row := &next.GoalDAGParentAuthority.Events[1]
			row.WindowSelectionV2 = &s
			row.EventHash, _ = row.expectedHash()
			if next.ValidateSchema() == nil {
				t.Fatal("rehashed malformed current selection")
			}
		})
	}
}
