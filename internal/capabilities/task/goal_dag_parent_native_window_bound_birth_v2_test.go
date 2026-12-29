package task

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

func b399Children(t *testing.T, parent Task, v GoalDAGParentCapacityViewV1, originals []Task) []GoalDAGNativeWindowBoundChildBirthV2 {
	t.Helper()
	out := make([]GoalDAGNativeWindowBoundChildBirthV2, 0, 2)
	for i, node := range v.WindowSelectionV2.Nodes {
		var original Task
		for _, x := range originals {
			if x.ID == node.TaskID {
				original = x
				break
			}
		}
		if original.ID == "" {
			t.Fatal("missing original member")
		}
		prepared := b398Prepared(t, parent, v, original)
		created := b398Created()
		created.EventHash = strings.TrimPrefix(b190Digest(5100+i*20), "sha256:")
		created.MarkerDigest = b190Digest(5101 + i*20)
		attachment, e := NewGoalDAGNativeWindowAttachmentV2(parent, v.HeadDigest, original, prepared, created)
		if e != nil {
			t.Fatal("exact B398 candidate", e)
		}
		attached := prepared
		if e = attached.AttachGoalDAGNativeWindowClaimV2(attachment); e != nil {
			t.Fatal(e)
		}
		attached.Revision++
		if e = ValidateGoalDAGNativeWindowAttachedFromParentV2(parent, v.HeadDigest, original, prepared, attached, b190At(41)); e != nil {
			t.Fatal(e)
		}
		td, e := GoalDAGNativeWindowAttachedTaskDigestV2(attached)
		if e != nil {
			t.Fatal(e)
		}
		bd, e := GoalDAGNativeWindowAttachedBindingDigestV2(attached)
		if e != nil {
			t.Fatal(e)
		}
		d := prepared.WorkflowBinding.GoalDAGClaim
		a := d.NativeParent
		facts, e := deriveGoalDAGNativeWindowPreparedFactsV2(parent, v.HeadDigest, original.ID, prepared.UpdatedAt)
		if e != nil || !reflect.DeepEqual(facts.Anchor, *a) {
			t.Fatal("B390 shared digest/anchor extraction changed actual prepared facts", e)
		}
		c := v.WindowClaimsV2[i]
		ms, e := nativeWindowMemberSelectionDigestV2(c.Claim.PolicyDigest, c.Claim.SelectionDigest, c.Claim.Digest, c.EventHash, a.NativeCoordinateDigest)
		if e != nil || ms == a.SelectionDigest {
			t.Fatal("selection domains conflated", e)
		}
		out = append(out, GoalDAGNativeWindowBoundChildBirthV2{TaskID: original.ID, NodeDigest: d.NodeDigest, PlanDigest: d.PlanDigest, PhysicalScopeDigest: d.ChildPhysicalScopeDigest, MaxModelRequests: d.MaxModelRequests,
			ClaimSequence: a.ClaimSequence, ClaimDigest: d.ClaimDigest, ClaimEventHash: a.ClaimEventHash,
			WindowMemberSelectionDigest: ms, ChildPreparedSelectionDigest: a.SelectionDigest, WorkerCoordinateDigest: a.NativeCoordinateDigest, ReviewerCoordinateDigest: c.Claim.ReviewerCoordinateDigest,
			OriginalChildUpdatedAt: original.UpdatedAt, Attachment: attachment, AttachedRevision: attached.Revision, AttachedTaskDigest: td, AttachedBindingDigest: bd,
			WorkflowID: attached.WorkflowBinding.WorkflowID, WorkflowStartedSequence: 2, WorkflowStartedEventID: domain.NewID("wfe"), WorkflowStartedHash: b190Digest(5102 + i*20), WorkflowStartedAt: b190At(42),
			RunCreatedSequence: 1, RunStartedSequence: 2, RunCreatedEventID: a.Worker.CreationEventID, RunStartedEventID: domain.NewID("evt"),
			RunCreatedHash: b190Digest(5103 + i*20), RunStartedHash: b190Digest(5104 + i*20), RunCreatedAt: b190At(43), RunStartedAt: b190At(44), PermissionRouteDigest: b190Digest(5105 + i*20)})
	}
	return out
}

func TestB399NativeWindowBound6Birth7Exact(t *testing.T) {
	p, v, originals := b390Original(t)
	priorBytes, _ := json.Marshal(p)
	prefixBytes, _ := json.Marshal(p.GoalDAGParentAuthority.Events)
	originalBytes, _ := json.Marshal(originals)
	children := b399Children(t, p, v, originals)
	b, e := PreviewGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, children, b190At(45))
	if e != nil {
		t.Fatal("first original native birth", e)
	}
	if b.ExistingOwedEvents != 2 || b.AdditionalOwedScopeEvents != v.WindowScopeBindV2.Bind.AdditionalOwedScopeEvents || b.AdditionalOwedScopeEvents == 0 || b.RemainingEventCapacity != v.WindowScopeBindV2.Bind.RemainingEventCapacity || b.PriorParentSequence != 6 || b.PriorParentHead != v.HeadDigest || b.BindEventHash != v.HeadDigest || b.GenesisHead != v.WindowScopeBindV2.Bind.GenesisHead {
		t.Fatal("owed birth only")
	}
	next, e := ConfirmGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, b, b.ConfirmedAt)
	if e != nil {
		t.Fatal(e)
	}
	if next.Revision != p.Revision+1 || next.ValidateSchema() != nil || ValidateGoalDAGNativeWindowBoundBirthTransitionV2(p, next, false) != nil || ValidateGoalDAGNativeWindowBoundBirthTransitionV2(p, next, true) == nil {
		t.Fatal("exact parent candidate")
	}
	got, e := ReadGoalDAGParentCapacityV1(next)
	if e != nil || got.Sequence != 7 || got.WindowBirthV2 == nil || !reflect.DeepEqual(got.WindowBirthV2.Birth, b) || got.WindowBirthV2.EventHash != got.HeadDigest || got.ActiveSlots != v.ActiveSlots || got.ClaimedModelRequests != v.ClaimedModelRequests || !reflect.DeepEqual(got.WindowClaimsV2, v.WindowClaimsV2) || !reflect.DeepEqual(got.WindowScopeBindV2, v.WindowScopeBindV2) || !reflect.DeepEqual(got.WindowScopeIssueV2, v.WindowScopeIssueV2) || got.NativeScope != nil || got.SharedOutput != nil || len(got.Claims) != 0 || !got.ReviewOnly {
		t.Fatal("birth altered original reservations or authority", e)
	}
	prefixAfter, _ := json.Marshal(next.GoalDAGParentAuthority.Events[:6])
	priorAfter, _ := json.Marshal(p)
	originalAfter, _ := json.Marshal(originals)
	if !reflect.DeepEqual(prefixBytes, prefixAfter) || !reflect.DeepEqual(priorBytes, priorAfter) || !reflect.DeepEqual(originalBytes, originalAfter) {
		t.Fatal("old six events or original children changed")
	}
	if _, e = PreviewGoalDAGNativeWindowBoundBirthV2(next, got.HeadDigest, children, b190At(46)); e == nil {
		t.Fatal("duplicate birth")
	}
	if _, e = NewGoalDAGNativeWindowClaimBindingV2(next, got.HeadDigest, originals[2], b190At(46)); e == nil {
		t.Fatal("birth accepted successor")
	}
	if _, e = AdvanceGoalDAGParentCapacityV1(next, got.HeadDigest, GoalDAGParentCapacityClaimV1, originals[2].ID, nil, b190At(46)); e == nil {
		t.Fatal("legacy successor mode")
	}
	children[0].Attachment.WindowV2.ReviewerMember.Subject.RunID = "alias"
	b.Children[0].Attachment.WindowV2.ReviewerMember.Subject.RunID = "alias"
	if next.ValidateSchema() != nil {
		t.Fatal("birth aliases caller receipt")
	}
	cold, _ := json.Marshal(next)
	var round Task
	if json.Unmarshal(cold, &round) != nil || round.ValidateSchema() != nil {
		t.Fatal("cold birth replay")
	}
	again, _ := json.Marshal(round)
	if !reflect.DeepEqual(cold, again) {
		t.Fatal("cold birth bytes changed")
	}
}

func TestB399NativeWindowBoundBirthRejectsRehashedDrift(t *testing.T) {
	p, v, originals := b390Original(t)
	for _, mode := range []string{"swapped_selection", "selection_from_initial", "claim_event", "worker_coord", "reviewer_coord", "reviewer_member", "child_physical", "child_plan", "child_cap", "unselected", "duplicate", "missing", "reordered", "prepared_time", "attachment_time", "attached_revision", "attached_task_digest", "attached_binding_digest", "workflow_created", "workflow_started_seq", "run_creation_id", "run_started_seq", "run_started_at", "event_alias", "scope_pin", "scope_grant", "wrong_parent_prefix", "wrong_grant", "wrong_scope_reserve"} {
		t.Run(mode, func(t *testing.T) {
			children := b399Children(t, p, v, originals)
			b, e := PreviewGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, children, b190At(45))
			if e != nil {
				t.Fatal(e)
			}
			c := &b.Children[0]
			switch mode {
			case "swapped_selection":
				c.WindowMemberSelectionDigest, c.ChildPreparedSelectionDigest = c.ChildPreparedSelectionDigest, c.WindowMemberSelectionDigest
			case "selection_from_initial":
				c.WindowMemberSelectionDigest = v.WindowSelectionV2.Digest
			case "claim_event":
				c.ClaimEventHash = b190Digest(5999)
			case "worker_coord":
				c.WorkerCoordinateDigest = c.ReviewerCoordinateDigest
			case "reviewer_coord":
				c.ReviewerCoordinateDigest = c.WorkerCoordinateDigest
			case "reviewer_member":
				c.Attachment.WindowV2.ReviewerMember.Subject.RunID = c.Attachment.WorkerRunID
			case "child_physical":
				c.PhysicalScopeDigest = b190Digest(5999)
			case "child_plan":
				c.PlanDigest = b190Digest(5999)
			case "child_cap":
				c.MaxModelRequests++
			case "unselected":
				c.TaskID = originals[2].ID
			case "duplicate":
				b.Children[1] = b.Children[0]
			case "missing":
				b.Children = b.Children[:1]
			case "reordered":
				b.Children[0], b.Children[1] = b.Children[1], b.Children[0]
			case "prepared_time":
				c.Attachment.PreparedUpdatedAt = b190At(37)
			case "attachment_time":
				c.Attachment.CreatedAt = b190At(43)
			case "attached_revision":
				c.AttachedRevision++
			case "attached_task_digest":
				c.AttachedTaskDigest = c.Attachment.PreparedTaskDigest
			case "attached_binding_digest":
				c.AttachedBindingDigest = c.Attachment.BindingDigest
			case "workflow_created":
				c.Attachment.CreatedSequence = 2
			case "workflow_started_seq":
				c.WorkflowStartedSequence = 1
			case "run_creation_id":
				c.RunCreatedEventID = domain.NewID("evt")
			case "run_started_seq":
				c.RunStartedSequence = 3
			case "run_started_at":
				c.RunStartedAt = b190At(46)
			case "event_alias":
				c.RunStartedHash = c.RunCreatedHash
			case "scope_pin":
				b.ScopePinDigest = b190Digest(5999)
			case "scope_grant":
				c.Attachment.WindowV2.GrantDigest = b190Digest(5999)
			case "wrong_parent_prefix":
				b.PriorParentHead = b190Digest(5999)
			case "wrong_grant":
				b.GrantDigest = b190Digest(5999)
			case "wrong_scope_reserve":
				b.AdditionalOwedScopeEvents--
			}
			b.Digest, e = b.ExpectedDigest()
			if e != nil {
				t.Fatal(e)
			}
			if _, e = ConfirmGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, b, b.ConfirmedAt); e == nil {
				t.Fatal("accepted rehashed drift")
			}
		})
	}
	children := b399Children(t, p, v, originals)
	if _, e := PreviewGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, children, b190At(100)); e == nil {
		t.Fatal("expired original grant")
	}
	if _, e := PreviewGoalDAGNativeWindowBoundBirthV2(p, b190Digest(5999), children, b190At(45)); e == nil {
		t.Fatal("foreign parent head")
	}
}

func TestB399NativeWindowBirthUnionAndExtraEvent(t *testing.T) {
	p, v, originals := b390Original(t)
	b, e := PreviewGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, b399Children(t, p, v, originals), b190At(45))
	if e != nil {
		t.Fatal(e)
	}
	next, e := ConfirmGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, b, b.ConfirmedAt)
	if e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"duplicate8", "unknown8", "legacy_kind", "hidden_claim", "hidden_bind", "hidden_scope", "early_hidden_birth"} {
		t.Run(mode, func(t *testing.T) {
			n := cloneGoalDAGParentTaskV1(next)
			i := 6
			if mode == "early_hidden_birth" {
				n = cloneGoalDAGParentTaskV1(p)
				i = 0
				n.GoalDAGParentAuthority.Events[i].WindowBirthV2 = cloneGoalDAGNativeWindowBoundBirthV2(&b)
			}
			if mode == "duplicate8" || mode == "unknown8" {
				r := n.GoalDAGParentAuthority.Events[6]
				r.PreviousHash = r.EventHash
				r.Sequence++
				r.At = b190At(46)
				if mode == "unknown8" {
					r.Kind = "unknown_window"
					r.WindowBirthV2 = nil
				}
				n.GoalDAGParentAuthority.Events = append(n.GoalDAGParentAuthority.Events, r)
				n.Revision++
				n.UpdatedAt = r.At
				i = 7
			}
			r := &n.GoalDAGParentAuthority.Events[i]
			switch mode {
			case "legacy_kind":
				r.Kind = GoalDAGParentCapacityClaimV1
			case "hidden_claim":
				x := v.WindowClaimsV2[0].Claim
				r.WindowClaimV2 = &x
			case "hidden_bind":
				x := v.WindowScopeBindV2.Bind
				r.WindowScopeBindV2 = &x
			case "hidden_scope":
				r.NativeScope = &GoalDAGParentScopedPermissionEvidenceV1{}
			}
			for j := i; j < len(n.GoalDAGParentAuthority.Events); j++ {
				x := &n.GoalDAGParentAuthority.Events[j]
				if j > 0 {
					x.PreviousHash = n.GoalDAGParentAuthority.Events[j-1].EventHash
				}
				x.EventHash, e = x.expectedHash()
				if e != nil {
					t.Fatal(e)
				}
			}
			if n.ValidateSchema() == nil {
				t.Fatal("accepted foreign/duplicate birth variant")
			}
		})
	}
}
