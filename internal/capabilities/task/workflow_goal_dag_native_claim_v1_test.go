package task

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b215NativeFixture(t *testing.T) (Task, GoalDAGParentCapacityMandateV1, []Task) {
	t.Helper()
	parent, e := New(b190Digest(1), Definition{Goal: "synthetic parent", Criteria: []contract.AcceptanceCriterion{{ID: "a", Statement: "A", Required: true, Checks: []string{"a-check"}}, {ID: "b", Statement: "B", Required: true, Checks: []string{"b-check"}}}}, b190At(10))
	if e != nil {
		t.Fatal(e)
	}
	pd, e := GoalDAGChildTaskDigestV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	g := GoalDAGPlanV1{Version: 1, GoalID: parent.ID, GoalRevision: parent.Revision, ParentScopeDigest: b190Digest(10), ParentTaskDigest: pd, AcceptanceDigest: parent.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 8}
	var children []Task
	for i, c := range parent.Definition.Criteria {
		childC := c
		childC.ID = "child"
		child, e := New(b190Digest(300+i), Definition{Goal: "synthetic child", Criteria: []contract.AcceptanceCriterion{childC}}, b190At(11))
		if e != nil {
			t.Fatal(e)
		}
		d, e := GoalDAGChildTaskDigestV1(child)
		if e != nil {
			t.Fatal(e)
		}
		g.Nodes = append(g.Nodes, GoalDAGNodeV1{TaskID: child.ID, GoalCriterionID: c.ID, ChildCriterionID: childC.ID, Plan: ReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: 2, Digest: b190Digest(100 + i)}, Definition: GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(child.ID), Revision: 2, Artifact: contract.Ref{SHA256: b190Digest(200 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: child.WorkspaceHash, StateScopeHash: b190Digest(400 + i), PhysicalScopeDigest: b190Digest(500 + i), ConfigFingerprint: b190Digest(600 + i), TaskDigest: d, MaxModelRequests: 4, DependsOn: []ID{}})
		children = append(children, child)
	}
	m, e := NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b190Digest(999), b190At(20), b190At(1000))
	if e != nil {
		t.Fatal(e)
	}
	active, e := ActivateGoalDAGParentCapacityV1(parent, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	return active, m, children
}
func b215Coordinates() GoalDAGNativeWorkerCoordinatesV1 {
	return GoalDAGNativeWorkerCoordinatesV1{RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: b190Digest(800), MaxModelRequests: 3}
}
func b215Claimed(t *testing.T) (Task, Task, GoalDAGNativeWorkerCoordinatesV1) {
	p, _, children := b215NativeFixture(t)
	child := children[0]
	q, e := AdvanceGoalDAGParentCapacityV1(p, b190View(t, p).HeadDigest, GoalDAGParentCapacityClaimV1, child.ID, nil, b190At(22))
	if e != nil {
		t.Fatal(e)
	}
	return q, child, b215Coordinates()
}
func b215Binding(t *testing.T, p, c Task, coords GoalDAGNativeWorkerCoordinatesV1, roster *GoalDAGParentNativeRosterV1, at int64) WorkflowBinding {
	t.Helper()
	b, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, coords, roster, b190At(at))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestGoalDAGNativeClaimB215LegacyFence(t *testing.T) {
	p, c, coords := b215Claimed(t)
	b := b215Binding(t, p, c, coords, nil, 23)
	copy := c
	if e := copy.PrepareGoalDAGClaimV1(b); e == nil {
		t.Fatal("old dedicated domain preparation admitted explicit native claim")
	}
	if e := c.PrepareGoalDAGNativeClaimV1(b); e != nil {
		t.Fatal(e)
	}
	c.Revision++
	if e := c.ValidateSchema(); e != nil || c.WorkflowBinding.Attached || c.WorkflowBinding.GoalDAGClaim.NativeParent.Worker != coords {
		t.Fatal("native prepared", e)
	}
	if e := c.AttachWorkflow(); e == nil {
		t.Fatal("generic attach allowed")
	}
	if e := c.RecordProgress(Progress{Summary: "old generic"}); e == nil {
		t.Fatal("generic progress allowed")
	}
}
func TestGoalDAGNativeClaimB215AnchorAndScope(t *testing.T) {
	p, c, coords := b215Claimed(t)
	b := b215Binding(t, p, c, coords, nil, 23)
	a := b.GoalDAGClaim.NativeParent
	v := b190View(t, p)
	if a.ClaimSequence != 1 || a.ClaimEventHash != v.HeadDigest || a.ObservedParentRevision != p.Revision || a.ObservedParentHead != v.HeadDigest || b.WorkflowID != GoalDAGClaimWorkflowIDV1(v.Claims[0].ClaimDigest) || b.GoalDAGClaim.GrantDigest != p.GoalDAGParentAuthority.Mandate.MandateDigest {
		t.Fatal("native exact original anchor")
	}
	for _, kind := range []string{"claim hash", "claim previous", "claim seq", "mandate", "observed head", "observed rev", "claimed time", "worker id", "worker cap", "missing roster half", "prepared time"} {
		t.Run(kind, func(t *testing.T) {
			raw, _ := json.Marshal(b)
			var changed WorkflowBinding
			_ = json.Unmarshal(raw, &changed)
			a := changed.GoalDAGClaim.NativeParent
			switch kind {
			case "claim hash":
				a.ClaimEventHash = b190Digest(5000)
			case "claim previous":
				a.ClaimPreviousHash = b190Digest(5000)
			case "claim seq":
				a.ClaimSequence++
			case "mandate":
				a.MandateDigest = b190Digest(5000)
			case "observed head":
				a.ObservedParentHead = b190Digest(5000)
			case "observed rev":
				a.ObservedParentRevision++
			case "claimed time":
				a.ClaimedAt = b190At(21)
			case "worker id":
				a.Worker.RunID = "foreign"
			case "worker cap":
				a.Worker.MaxModelRequests = 99
			case "missing roster half":
				a.RosterDigest = b190Digest(5000)
			case "prepared time":
				a.PreparedAt = b190At(21)
			}
			if changed.ValidateGoalDAGClaimV1() == nil {
				t.Fatal("invalid anchor accepted")
			}
		})
	}
	for _, kind := range []string{"stale head", "expired", "wrong child", "wrong child definition", "bad coordinates"} {
		t.Run(kind, func(t *testing.T) {
			x := c
			head := v.HeadDigest
			at := b190At(23)
			w := coords
			switch kind {
			case "stale head":
				head = b190Digest(5000)
			case "expired":
				at = b190At(1000)
			case "wrong child":
				x.ID = ID(domain.NewID("task"))
			case "wrong child definition":
				x.Progress.Summary = "synthetic drift"
			case "bad coordinates":
				w.SessionID = "bad"
			}
			if _, e := NewGoalDAGNativeClaimBindingV1(p, head, x, w, nil, at); e == nil {
				t.Fatal("stale/foreign parent or child accepted")
			}
		})
	}
	q := c
	if e := q.PrepareGoalDAGNativeClaimV1(b); e != nil {
		t.Fatal(e)
	}
	q.Revision++
	a.Worker.RunID = string(domain.NewRunID())
	if q.WorkflowBinding.GoalDAGClaim.NativeParent.Worker.RunID != coords.RunID {
		t.Fatal("caller pointer alias")
	}
	if !q.UpdatedAt.Equal(b190At(23)) {
		t.Fatal("prepared timestamp not frozen")
	}
}
func b215Roster(t *testing.T, m GoalDAGParentCapacityMandateV1) (GoalDAGParentNativeRosterV1, GoalDAGParentSharedOutputMandateV1) {
	t.Helper()
	var members []GoalDAGParentNativeMemberV1
	for i, n := range m.Graph.Nodes {
		d, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for j, role := range []string{"worker", "reviewer"} {
			cap := uint64(3)
			var leaf *GoalDAGReviewedPatchLeafV1
			if j == 0 {
				leaf = &GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			} else {
				cap = 1
			}
			members = append(members, GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: b190Digest(1100 + i*2 + j), ToolManifestDigest: b190Digest(1200 + i*2 + j)}, CreationEventID: domain.NewID("evt"), NodeDigest: d, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: cap, PatchLeaf: leaf})
		}
	}
	roster, e := NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	review := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 262144, ReviewerReserve: 65536, AllowDownsize: true}
	var bindings []GoalDAGParentSharedOutputMemberV1
	for i, member := range roster.Members {
		d, e := member.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		id := b190Digest(1500 + i)
		s := member.Subject
		review.Participants = append(review.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: s.Role, RunID: domain.RunID(s.RunID), CreationEventID: member.CreationEventID, WorkspaceHash: s.WorkspaceHash, PhysicalScopeDigest: member.PhysicalScopeDigest, ConfigFingerprint: s.ConfigFingerprint, MaxRequestOutput: 32768, MinRequestOutput: 1})
		bindings = append(bindings, GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: ID(s.TaskID), NodeDigest: member.NodeDigest, NativeCoordinateDigest: d, MaxModelRequests: member.MaxModelRequests})
	}
	sort.Slice(review.Participants, func(i, j int) bool { return review.Participants[i].ID < review.Participants[j].ID })
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].ParticipantID < bindings[j].ParticipantID })
	budget, e := NewGoalDAGParentSharedOutputMandateV1(m, review, bindings, m.Principal, b190Digest(1600), b190At(22), b190At(900))
	if e != nil {
		t.Fatal(e)
	}
	return roster, budget
}
func b215RosterCoords(t *testing.T, r GoalDAGParentNativeRosterV1, id ID) GoalDAGNativeWorkerCoordinatesV1 {
	t.Helper()
	for _, m := range r.Members {
		if m.Subject.TaskID == string(id) && m.Subject.Role == "worker" {
			s := m.Subject
			return GoalDAGNativeWorkerCoordinatesV1{RunID: s.RunID, SessionID: s.SessionID, CreationEventID: m.CreationEventID, ConfigFingerprint: s.ConfigFingerprint, ToolManifestDigest: s.ToolManifestDigest, MaxModelRequests: m.MaxModelRequests}
		}
	}
	t.Fatal("missing worker")
	return GoalDAGNativeWorkerCoordinatesV1{}
}
func TestGoalDAGNativeClaimB215RosterAndShared(t *testing.T) {
	p, m, children := b215NativeFixture(t)
	c := children[0]
	roster, budget := b215Roster(t, m)
	coords := b215RosterCoords(t, roster, c.ID)
	p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: roster, SharedOutput: true}}, 22)
	p = b207Advance(t, p, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &budget}, 22)
	pin := b207Pin(t, p, budget)
	genesis, _ := contract.SharedModelOutputGenesisHeadV1(budget.Review)
	p = b207Advance(t, p, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &genesis}, 23)
	p = b190Step(t, p, GoalDAGParentCapacityClaimV1, c.ID, nil, 24)
	b := b215Binding(t, p, c, coords, &roster, 25)
	if b.GoalDAGClaim.NativeParent.RosterDigest != roster.Digest || b.GoalDAGClaim.NativeParent.NativeCoordinateDigest == "" || b.GoalDAGClaim.NativeParent.ExpiresAt != budget.ExpiresAt {
		t.Fatal("roster/expiry not frozen")
	}
	if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, coords, nil, b190At(25)); e == nil {
		t.Fatal("shared silently used no roster")
	}
	for _, kind := range []string{"run", "session", "creation", "config", "manifest", "cap", "different valid roster"} {
		t.Run(kind, func(t *testing.T) {
			w := coords
			r := roster
			switch kind {
			case "run":
				w.RunID = string(domain.NewRunID())
			case "session":
				w.SessionID = domain.NewID("session")
			case "creation":
				w.CreationEventID = domain.NewID("evt")
			case "config":
				w.ConfigFingerprint = b190Digest(2000)
			case "manifest":
				w.ToolManifestDigest = b190Digest(2000)
			case "cap":
				w.MaxModelRequests--
			case "different valid roster":
				r, _ = b215Roster(t, m)
				w = b215RosterCoords(t, r, c.ID)
			}
			if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, w, &r, b190At(25)); e == nil {
				t.Fatal("different preallocated identity admitted")
			}
		})
	}
	// Shared roster's existing old scalar coordinate facts cannot mint actual
	// permission. This builder retains only reviewed identity and native claim.
	raw, _ := json.Marshal(b)
	for _, kind := range []string{"run", "session", "creation", "config", "manifest", "cap"} {
		var changed WorkflowBinding
		_ = json.Unmarshal(raw, &changed)
		w := &changed.GoalDAGClaim.NativeParent.Worker
		switch kind {
		case "run":
			w.RunID = string(domain.NewRunID())
		case "session":
			w.SessionID = domain.NewID("session")
		case "creation":
			w.CreationEventID = domain.NewID("evt")
		case "config":
			w.ConfigFingerprint = b190Digest(2050)
		case "manifest":
			w.ToolManifestDigest = b190Digest(2050)
		case "cap":
			w.MaxModelRequests--
		}
		if changed.ValidateGoalDAGClaimV1() == nil {
			t.Fatal("changed stored coordinate passed exact B213 digest", kind)
		}
	}
	if !strings.Contains(string(raw), "native_parent_v1") {
		t.Fatal("missing explicit discriminator")
	}
	var round WorkflowBinding
	_ = json.Unmarshal(raw, &round)
	if !reflect.DeepEqual(round, b) {
		t.Fatal("native wire mismatch")
	}
}
func TestGoalDAGNativeClaimB215PriorRunNotFresh(t *testing.T) {
	p, c, coords := b215Claimed(t)
	n := b190View(t, p).Claims[0]
	// Reuse real domain Ask fixture shape then ensure even reacquired claim is
	// not a fresh original child coordinate.
	obs := GoalDAGParentCapacityAskV1{ObservationEpochDigest: b190Digest(3001), ChildTaskRevision: c.Revision + 2, ChildTaskDigest: b190Digest(3002), ChildBindingDigest: b190Digest(3003), PhysicalScopeDigest: n.PhysicalScopeDigest, WorkflowID: GoalDAGClaimWorkflowIDV1(n.ClaimDigest), WorkflowSequence: 2, WorkflowEventHash: b190Digest(3004), RunID: coords.RunID, CreationEventID: coords.CreationEventID, AskSequence: 10, AskEventHash: b190Digest(3005), OperationID: "synthetic_ask", Fingerprint: b190Digest(3006), QuiescenceDigest: b190Digest(3007)}
	p = b190Step(t, p, GoalDAGParentCapacityParkV1, c.ID, &obs, 23)
	if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, coords, nil, b190At(24)); e == nil {
		t.Fatal("parked admitted")
	}
	obs.ObservationEpochDigest = b190Digest(3008)
	p = b190Step(t, p, GoalDAGParentCapacityReacquireV1, c.ID, &obs, 24)
	if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, coords, nil, b190At(25)); e == nil {
		t.Fatal("reacquired original Run re-minted")
	}
}

func b215ScopeReview(t *testing.T, m GoalDAGParentCapacityMandateV1, r GoalDAGParentNativeRosterV1) contract.ScopedPermissionReviewV1 {
	t.Helper()
	anchor, e := r.ScopeAnchorDigest(m)
	if e != nil {
		t.Fatal(e)
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: string(m.Graph.GoalID), ScopeRevision: m.Graph.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: b190At(22), ExpiresAt: b190At(800), Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	for _, member := range r.Members {
		if member.PatchLeaf != nil {
			review.Subjects = append(review.Subjects, member.Subject)
			review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: member.Subject.RunID, Path: member.PatchLeaf.Path})
		}
	}
	if r.ValidateScopedReview(m, review) != nil {
		t.Fatal("scope fixture")
	}
	return review
}
func TestGoalDAGNativeClaimB215DurableRosterRequired(t *testing.T) {
	t.Run("detached pure roster on static graph", func(t *testing.T) {
		p, m, children := b215NativeFixture(t)
		c := children[0]
		roster, _ := b215Roster(t, m)
		coords := b215RosterCoords(t, roster, c.ID)
		p = b190Step(t, p, GoalDAGParentCapacityClaimV1, c.ID, nil, 22)
		if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, coords, &roster, b190At(23)); e == nil {
			t.Fatal("detached roster admitted on static native claim")
		}
	})
	t.Run("detached historical shared budget", func(t *testing.T) {
		p, m, children := b215NativeFixture(t)
		c := children[0]
		r, budget := b215Roster(t, m)
		p = b207Advance(t, p, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &budget}, 22)
		pin := b207Pin(t, p, budget)
		head, _ := contract.SharedModelOutputGenesisHeadV1(budget.Review)
		p = b207Advance(t, p, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &head}, 23)
		p = b190Step(t, p, GoalDAGParentCapacityClaimV1, c.ID, nil, 24)
		if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, b215RosterCoords(t, r, c.ID), &r, b190At(25)); e == nil {
			t.Fatal("detached B207 budget admitted native child without durable roster")
		}
	})
	t.Run("scoped current original roster", func(t *testing.T) {
		p, m, children := b215NativeFixture(t)
		c := children[0]
		r, _ := b215Roster(t, m)
		p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: true}}, 22)
		grant := b213bGrant(t, b215ScopeReview(t, m, r))
		p = b213bBindScope(t, p, m, grant)
		p = b213bClaim(t, p, c.ID, 26)
		coords := b215RosterCoords(t, r, c.ID)
		if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, b215Coordinates(), nil, b190At(27)); e == nil {
			t.Error("scoped-only declared roster omitted")
		}
		forged, _ := b215Roster(t, m)
		if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, b215RosterCoords(t, forged, c.ID), &forged, b190At(27)); e == nil {
			t.Error("different valid roster used instead of durable original")
		}
		good := b215Binding(t, p, c, coords, &r, 27)
		if good.GoalDAGClaim.NativeParent.ExpiresAt != grant.Review.ExpiresAt {
			t.Error("scoped lifetime not clamped")
		}
		p = b213bClaim(t, p, children[1].ID, 28)
		consumption := b213bConsumption(grant.Review.Subjects[0], grant.Review.PatchRoots[0].Path, 1)
		ev := b213bLedgerEvidence(t, p, grant, consumption, nil, 30)
		pending := b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, ev, 30)
		if _, e := NewGoalDAGNativeClaimBindingV1(pending, b190View(t, pending).HeadDigest, c, coords, &r, b190At(31)); e == nil {
			t.Error("pending scoped ledger admitted native preparation")
		}
		p = b213bAdvance(t, pending, GoalDAGParentScopedPermissionPublishV1, ev, 31)
		revoke := &contract.ScopedPermissionRevocationV1{PrincipalDigest: grant.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b190Digest(2700)}
		rev := b213bLedgerEvidence(t, p, grant, nil, revoke, 32)
		p = b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, rev, 32)
		p = b213bAdvance(t, p, GoalDAGParentScopedPermissionPublishV1, rev, 33)
		if _, e := NewGoalDAGNativeClaimBindingV1(p, b190View(t, p).HeadDigest, c, coords, &r, b190At(34)); e == nil {
			t.Error("revoked scope admitted native preparation")
		}
	})
}
