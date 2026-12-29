package task

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

func TestB341NativeWindowDeclarationV2(t *testing.T) {
	f := b315New(t)
	next, e := DeclareGoalDAGNativeWindowV2(f.parent, f.m.MandateDigest, f.p, b190At(30))
	if e != nil {
		t.Fatal(e)
	}
	v, e := ReadGoalDAGParentCapacityV1(next)
	if e != nil || v.WindowV2 == nil || !reflect.DeepEqual(*v.WindowV2, f.p) || !v.ReviewOnly || v.Sequence != 1 || v.ActiveSlots != 0 || v.ClaimedModelRequests != 0 || len(v.Claims) != 0 || v.NativeScope != nil || v.SharedOutput != nil || next.ID != f.parent.ID || next.Revision != f.parent.Revision+1 {
		t.Fatal("real declaration facts", e)
	}
	row := next.GoalDAGParentAuthority.Events[0]
	preview, e := PreviewGoalDAGNativeWindowV2(f.parent, f.p, nil, b190At(30))
	if e != nil || row.Kind != GoalDAGParentNativeWindowDeclaredV2 || row.PreviousHash != f.m.MandateDigest || row.EventHash != v.HeadDigest || row.EventHash == preview.Digest || row.TaskID != "" || row.NodeDigest != "" || row.ClaimDigest != "" || row.Observation != nil || row.SharedOutput != nil || row.NativeScope != nil {
		t.Fatal("wrong real event", e)
	}
	if ValidateGoalDAGNativeWindowDeclarationTransitionV2(f.parent, next, false) != nil || ValidateGoalDAGParentCapacityTransitionV1(f.parent, next, false) == nil || ValidateGoalDAGNativeWindowDeclarationTransitionV2(f.parent, next, true) == nil {
		t.Fatal("transition partition")
	}
	if _, e = DeclareGoalDAGNativeWindowV2(next, v.HeadDigest, f.p, b190At(31)); e == nil {
		t.Fatal("duplicate")
	}
	if _, e = AdvanceGoalDAGParentCapacityV1(next, v.HeadDigest, GoalDAGParentCapacityClaimV1, f.ids[0], nil, b190At(31)); e == nil {
		t.Fatal("old root in declared mode")
	}
	// Real-shaped rehashed old root after declaration must also fail replay.
	forged := cloneGoalDAGParentTaskV1(next)
	var node GoalDAGNodeV1
	for _, n := range f.m.Graph.Nodes {
		if n.TaskID == f.ids[0] {
			node = n
		}
	}
	nd, _ := node.Digest()
	old := GoalDAGParentCapacityEventV1{Sequence: 2, PreviousHash: v.HeadDigest, Kind: GoalDAGParentCapacityClaimV1, TaskID: node.TaskID, NodeDigest: nd, At: b190At(31)}
	old.ClaimDigest, _ = goalDAGParentClaimDigestV1(f.m, old)
	old.EventHash, _ = old.expectedHash()
	forged.GoalDAGParentAuthority.Events = append(forged.GoalDAGParentAuthority.Events, old)
	forged.Revision++
	forged.UpdatedAt = old.At
	if forged.ValidateSchema() == nil {
		t.Fatal("rehashed legacy claim accepted")
	}
	// No mutable alias connects caller policy or returned view to the durable candidate.
	f.p.Members[0].Subject.SessionID = "caller mutation"
	v.WindowV2.Members[0].Subject.SessionID = "view mutation"
	if next.ValidateSchema() != nil {
		t.Fatal("mutability escaped")
	}
}

func TestB341WindowDeclarationRejectsPolicyAndEventDrift(t *testing.T) {
	for _, name := range []string{"wrong principal", "wrong graph", "wrong cap", "event budget", "unusable", "expired", "future approval", "wrong member", "wrong head", "old active", "wrong row kind", "extra claim", "extra native scope", "policy nil"} {
		t.Run(name, func(t *testing.T) {
			f := b315New(t)
			at, head := b190At(30), f.m.MandateDigest
			p := *cloneGoalDAGNativeWindowPolicyV2(&f.p)
			switch name {
			case "wrong principal":
				p.Principal = "other"
			case "wrong graph":
				p.GraphDigest = b190Digest(8888)
			case "wrong cap":
				p.Members[0].MaxModelRequests++
			case "event budget":
				p.MaxEvents = GoalDAGParentCapacityMaxEventsV1
			case "unusable":
				p.MaxEvents = 3
			case "expired":
				at = p.ExpiresAt
			case "future approval":
				at = b190At(21)
			case "wrong member":
				p.Members[0].Subject.TaskID = string(f.ids[1])
			case "wrong head":
				head = b190Digest(8887)
			case "old active":
				var e error
				f.parent, e = AdvanceGoalDAGParentCapacityV1(f.parent, head, GoalDAGParentCapacityClaimV1, f.ids[0], nil, b190At(25))
				if e != nil {
					t.Fatal(e)
				}
				head = f.parent.GoalDAGParentAuthority.Events[0].EventHash
			case "wrong row kind", "extra claim", "extra native scope", "policy nil":
				n, e := DeclareGoalDAGNativeWindowV2(f.parent, head, p, at)
				if e != nil {
					t.Fatal(e)
				}
				row := &n.GoalDAGParentAuthority.Events[0]
				switch name {
				case "wrong row kind":
					row.Kind = GoalDAGParentCapacityClaimV1
				case "extra claim":
					row.ClaimDigest = b190Digest(8889)
				case "extra native scope":
					row.NativeScope = &GoalDAGParentScopedPermissionEvidenceV1{}
				case "policy nil":
					row.WindowV2 = nil
				}
				row.EventHash, _ = row.expectedHash()
				if n.ValidateSchema() == nil || ValidateGoalDAGNativeWindowDeclarationTransitionV2(f.parent, n, false) == nil {
					t.Fatal("rehashed drift accepted")
				}
				return
			}
			p.Digest, _ = p.ExpectedDigest()
			if n, e := DeclareGoalDAGNativeWindowV2(f.parent, head, p, at); e == nil || n.ID != "" {
				t.Fatal("invalid declaration")
			}
		})
	}
}

func TestB341OldNativeNilBytesAndPath(t *testing.T) {
	f := b315New(t)
	next, e := AdvanceGoalDAGParentCapacityV1(f.parent, f.m.MandateDigest, GoalDAGParentCapacityClaimV1, f.ids[0], nil, b190At(30))
	if e != nil || ValidateGoalDAGParentCapacityTransitionV1(f.parent, next, false) != nil {
		t.Fatal("old path", e)
	}
	r := next.GoalDAGParentAuthority.Events[0]
	type oldEvent struct {
		Sequence        uint64                                   `json:"sequence"`
		PreviousHash    string                                   `json:"previous_hash"`
		Kind            string                                   `json:"kind"`
		TaskID          ID                                       `json:"task_id"`
		NodeDigest      string                                   `json:"node_digest"`
		ClaimDigest     string                                   `json:"claim_digest"`
		Observation     *GoalDAGParentCapacityAskV1              `json:"observation,omitempty"`
		ParkedEventHash string                                   `json:"parked_event_hash,omitempty"`
		At              any                                      `json:"at"`
		EventHash       string                                   `json:"event_hash"`
		SharedOutput    *GoalDAGParentSharedOutputEvidenceV1     `json:"shared_output,omitempty"`
		NativeScope     *GoalDAGParentScopedPermissionEvidenceV1 `json:"native_scope,omitempty"`
	}
	old := oldEvent{r.Sequence, r.PreviousHash, r.Kind, r.TaskID, r.NodeDigest, r.ClaimDigest, r.Observation, r.ParkedEventHash, r.At, r.EventHash, r.SharedOutput, r.NativeScope}
	a, _ := json.Marshal(r)
	b, _ := json.Marshal(old)
	old.EventHash = ""
	digest, e := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", old)
	if e != nil || digest != r.EventHash || string(a) != string(b) {
		t.Fatal("old nil event compatibility")
	}
}
