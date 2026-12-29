package task

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

func b398Prepared(t *testing.T, parent Task, v GoalDAGParentCapacityViewV1, original Task) Task {
	t.Helper()
	b, e := NewGoalDAGNativeWindowClaimBindingV2(parent, v.HeadDigest, original, b190At(39))
	if e != nil {
		t.Fatal(e)
	}
	p := original
	if e = p.PrepareGoalDAGNativeWindowClaimV2(b); e != nil {
		t.Fatal(e)
	}
	p.Revision++
	return p
}

func b398Created() GoalDAGNativeWindowCreatedFactsV2 {
	return GoalDAGNativeWindowCreatedFactsV2{EventID: domain.NewID("wfe"), At: b190At(40), EventHash: strings.TrimPrefix(b190Digest(419), "sha256:"), MarkerDigest: b190Digest(420)}
}

func TestB398WindowExactOriginalAttachedFactual(t *testing.T) {
	parent, v, children := b390Original(t)
	before, _ := json.Marshal(parent)
	for j, original := range children[:2] {
		prepared := b398Prepared(t, parent, v, original)
		b, e := NewGoalDAGNativeWindowAttachmentV2(parent, v.HeadDigest, original, prepared, b398Created())
		if e != nil {
			t.Fatal(e)
		}
		n := prepared.WorkflowBinding.GoalDAGClaim.NativeParent
		x := b.WindowV2
		if x == nil || x.ParentSequence != 6 || x.ParentHead != v.HeadDigest || x.ParentRevision != parent.Revision || x.WindowOrdinal != 1 || x.WindowSelectionDigest != n.WindowV2.Claim.SelectionDigest || b.NativeSelectionDigest != n.SelectionDigest || x.ScopeBindDigest != v.WindowScopeBindV2.Bind.Digest || x.ScopeBindEventHash != v.HeadDigest || x.ReviewerMember.Subject.TaskID != string(original.ID) || x.ReviewerMember.PatchLeaf != nil || x.ReviewerMember.Subject.RunID == n.Worker.RunID || x.ReviewerMember.Subject.SessionID == n.Worker.SessionID || x.ReviewerMember.CreationEventID == n.Worker.CreationEventID {
			t.Fatal("original attached facts", j)
		}
		attached := prepared
		if attached.AttachGoalDAGClaimV1(b) == nil || attached.AttachGoalDAGNativeSelectedClaimV1(b) == nil || attached.AttachWorkflow() == nil {
			t.Fatal("old attach admitted Window")
		}
		attached = prepared
		if e = attached.AttachGoalDAGNativeWindowClaimV2(b); e != nil {
			t.Fatal(e)
		}
		attached.Revision++
		if attached.Revision != original.Revision+2 || attached.ValidateSchema() != nil || !attached.WorkflowBinding.Attached ||
			ValidateGoalDAGNativeWindowAttachedFromParentV2(parent, v.HeadDigest, original, prepared, attached, b190At(41)) != nil ||
			ValidateGoalParallelBatchTransitionForV1(prepared, attached, false, GoalDAGNativeWindowClaimCASAttachV2) != nil ||
			ValidateGoalParallelBatchTransitionForV1(prepared, attached, false, GoalDAGClaimCASAttachV1) == nil ||
			ValidateGoalParallelBatchTransitionForV1(prepared, attached, false, GoalDAGNativeSelectedClaimCASAttachV1) == nil ||
			ValidateGoalParallelBatchTransitionForV1(prepared, attached, true, GoalDAGNativeWindowClaimCASAttachV2) == nil {
			t.Fatal("exclusive factual attached CAS", j)
		}
		td, te := GoalDAGNativeWindowAttachedTaskDigestV2(attached)
		bd, be := GoalDAGNativeWindowAttachedBindingDigestV2(attached)
		if te != nil || be != nil || td == bd || td == b.PreparedTaskDigest || bd == b.BindingDigest {
			t.Fatal("distinct attached facts", te, be)
		}
		if _, e = GoalDAGNativeSelectedAttachedTaskDigestV1(attached); e == nil {
			t.Fatal("legacy selected digest accepted V2")
		}
		if e = attached.AttachGoalDAGNativeWindowClaimV2(b); e == nil {
			t.Fatal("duplicate attach")
		}
		b.WindowV2.ReviewerMember.Subject.RunID = "tampered"
		if attached.ValidateSchema() != nil {
			t.Fatal("attached aliases receipt")
		}
		raw, _ := json.Marshal(attached)
		var round Task
		if json.Unmarshal(raw, &round) != nil || round.ValidateSchema() != nil {
			t.Fatal("cold schema")
		}
		again, _ := json.Marshal(round)
		if !reflect.DeepEqual(raw, again) {
			t.Fatal("cold bytes changed")
		}
	}
	after, _ := json.Marshal(parent)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("parent mutated")
	}
}

func TestB398WindowAttachmentHolds(t *testing.T) {
	parent, v, children := b390Original(t)
	original := children[0]
	prepared := b398Prepared(t, parent, v, original)
	for _, mode := range []string{"no_window", "wrong_head", "wrong_policy", "wrong_selection", "wrong_bind", "wrong_pin", "wrong_grant", "wrong_reviewer_role", "wrong_reviewer_run", "wrong_reviewer_task", "worker_coord", "expired", "wrong_created_seq", "old_mode", "wrong_digest"} {
		t.Run(mode, func(t *testing.T) {
			a, e := NewGoalDAGNativeWindowAttachmentV2(parent, v.HeadDigest, original, prepared, b398Created())
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "no_window":
				a.WindowV2 = nil
			case "wrong_head":
				a.WindowV2.ParentHead = b190Digest(991)
			case "wrong_policy":
				a.WindowV2.PolicyDigest = b190Digest(992)
			case "wrong_selection":
				a.WindowV2.WindowSelectionDigest = b190Digest(993)
			case "wrong_bind":
				a.WindowV2.ScopeBindDigest = b190Digest(994)
			case "wrong_pin":
				a.WindowV2.ScopePinDigest = b190Digest(995)
			case "wrong_grant":
				a.WindowV2.GrantDigest = b190Digest(996)
			case "wrong_reviewer_role":
				a.WindowV2.ReviewerMember.Subject.Role = "worker"
			case "wrong_reviewer_run":
				a.WindowV2.ReviewerMember.Subject.RunID = a.WorkerRunID
			case "wrong_reviewer_task":
				a.WindowV2.ReviewerMember.Subject.TaskID = string(children[1].ID)
			case "worker_coord":
				a.WorkerRunID = a.WindowV2.ReviewerMember.Subject.RunID
			case "expired":
				a.CreatedAt = b190At(100)
			case "wrong_created_seq":
				a.CreatedSequence = 2
			case "old_mode":
				a.NativeSelectedMode = GoalDAGNativeScopedOnlyV1
			case "wrong_digest":
				a.PreparedTaskDigest = b190Digest(997)
			}
			copy := prepared
			before, _ := json.Marshal(copy)
			if copy.AttachGoalDAGNativeWindowClaimV2(a) == nil {
				t.Fatal("malformed attached")
			}
			after, _ := json.Marshal(copy)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("failed attach mutated original")
			}
		})
	}
	facts := b398Created()
	for _, j := range []int{2, 3} {
		if _, e := NewGoalDAGNativeWindowAttachmentV2(parent, v.HeadDigest, children[j], prepared, facts); e == nil {
			t.Fatal("dependent attached")
		}
	}
	a, e := NewGoalDAGNativeWindowAttachmentV2(parent, v.HeadDigest, original, prepared, facts)
	if e != nil {
		t.Fatal(e)
	}
	attached := prepared
	if e = attached.AttachGoalDAGNativeWindowClaimV2(a); e != nil {
		t.Fatal(e)
	}
	attached.Revision++
	if ValidateGoalDAGNativeWindowAttachedFromParentV2(parent, b190Digest(998), original, prepared, attached, b190At(41)) == nil ||
		ValidateGoalDAGNativeWindowAttachedFromParentV2(parent, v.HeadDigest, original, prepared, attached, b190At(100)) == nil {
		t.Fatal("wrong current parent or expiry")
	}
}

func TestB398WindowAttachmentOldNativeBytes(t *testing.T) {
	p, c, coords := b215Claimed(t)
	b := b215Binding(t, p, c, coords, nil, 23)
	raw, _ := json.Marshal(b)
	var round WorkflowBinding
	if json.Unmarshal(raw, &round) != nil || round.ValidateGoalDAGClaimV1() != nil {
		t.Fatal("old binding")
	}
	again, _ := json.Marshal(round)
	if !reflect.DeepEqual(raw, again) || strings.Contains(string(raw), "window_v2") {
		t.Fatal("old bytes changed")
	}
}
