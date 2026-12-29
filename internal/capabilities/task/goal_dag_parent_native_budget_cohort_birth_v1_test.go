package task

import (
	"bytes"
	"encoding/json"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func b275Mandate(t *testing.T, m GoalDAGParentCapacityMandateV1, r GoalDAGParentNativeRosterV1) GoalDAGParentSharedOutputMandateV1 {
	t.Helper()
	review := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 64, ReviewerReserve: 16, AllowDownsize: true}
	var bindings []GoalDAGParentSharedOutputMemberV1
	for _, x := range r.Members {
		coordinate, e := x.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		id, e := canonicaljson.Fingerprint("yifold.goal-dag.roster-output-participant.v1", struct{ Roster, Coordinate string }{r.Digest, coordinate})
		if e != nil {
			t.Fatal(e)
		}
		s := x.Subject
		review.Participants = append(review.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: s.Role, RunID: domain.RunID(s.RunID), CreationEventID: x.CreationEventID, WorkspaceHash: s.WorkspaceHash, PhysicalScopeDigest: x.PhysicalScopeDigest, ConfigFingerprint: s.ConfigFingerprint, MinRequestOutput: 8, MaxRequestOutput: 16})
		bindings = append(bindings, GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: ID(s.TaskID), NodeDigest: x.NodeDigest, NativeCoordinateDigest: coordinate, MaxModelRequests: x.MaxModelRequests})
	}
	sort.Slice(review.Participants, func(i, j int) bool { return review.Participants[i].ID < review.Participants[j].ID })
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].ParticipantID < bindings[j].ParticipantID })
	b, e := NewGoalDAGParentSharedOutputMandateV1(m, review, bindings, m.Principal, b190Digest(6900), b190At(23), b190At(900))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func b275Ready(t *testing.T, flag bool) (Task, GoalDAGParentCapacityMandateV1, GoalDAGParentNativeRosterV1, GoalDAGParentSharedOutputMandateV1) {
	t.Helper()
	p, m, r, _ := b213Fixture(t, true)
	p, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(map[string]any{"roster": r, "scoped_permission": false, "shared_output": true, "budget_cohort_birth_required": flag})
	if e != nil {
		t.Fatal(e)
	}
	var selection GoalDAGParentNativeSelectionV1
	if e = json.Unmarshal(raw, &selection); e != nil {
		t.Fatal(e)
	}
	p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &selection}, 22)
	b := b275Mandate(t, m, r)
	p = b207Advance(t, p, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, 23)
	pin := b207Pin(t, p, b)
	head, e := contract.SharedModelOutputGenesisHeadV1(b.Review)
	if e != nil {
		t.Fatal(e)
	}
	p = b207Advance(t, p, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &head}, 24)
	for j, n := range m.Graph.Nodes {
		p = b213bClaim(t, p, n.TaskID, int64(25+j))
	}
	return p, m, r, b
}
func b275Reserve(t *testing.T, b GoalDAGParentSharedOutputMandateV1, role string) GoalDAGParentSharedOutputEvidenceV1 {
	t.Helper()
	head, e := contract.SharedModelOutputGenesisHeadV1(b.Review)
	if e != nil {
		t.Fatal(e)
	}
	for _, participant := range b.Review.Participants {
		if participant.Role == role {
			src := b207Source(t, participant)
			r, e := contract.ReserveSharedModelOutputV1(b.Review, nil, head, []contract.SharedModelOutputRunSourceV1{src}, participant.ID, 16)
			if e != nil {
				t.Fatal(e)
			}
			return GoalDAGParentSharedOutputEvidenceV1{Head: b207Head(r), Publication: &r}
		}
	}
	t.Fatal("missing role")
	return GoalDAGParentSharedOutputEvidenceV1{}
}
func TestNativeBudgetCohortBirthB275PrebirthReservationRed(t *testing.T) {
	p, _, _, b := b275Ready(t, true)
	if _, e := AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, GoalDAGParentSharedOutputPublishV1, b275Reserve(t, b, "worker"), b190At(28)); e == nil {
		t.Fatal("prospective budget-only birth gate admitted prebirth reservation publication")
	}
}

func b275Proof(t *testing.T, p Task, m GoalDAGParentCapacityMandateV1, r GoalDAGParentNativeRosterV1, b GoalDAGParentSharedOutputMandateV1) GoalDAGParentNativeBudgetCohortBirthV1 {
	t.Helper()
	v := b190View(t, p)
	sv, e := ReadGoalDAGParentSharedOutputV1(p)
	if e != nil || sv.Pin == nil || sv.Head == nil {
		t.Fatal("original budget bound", e)
	}
	pin, e := GoalDAGNativeSharedOutputPinDigestV1(*sv.Pin, m, b)
	if e != nil {
		t.Fatal(e)
	}
	proof := GoalDAGParentNativeBudgetCohortBirthV1{Version: 1, PriorParentSequence: v.Sequence, PriorParentRevision: p.Revision, PriorParentHead: v.HeadDigest, RosterDigest: r.Digest, SharedOutputMandateDigest: b.Digest, SharedOutputReviewDigest: sv.Pin.ReviewDigest, SharedOutputPinDigest: pin, SharedOutputGenesisHash: sv.Head.Hash}
	for i, w := range r.Members {
		if w.Subject.Role != contract.SharedModelOutputWorkerV1 {
			continue
		}
		var reviewer GoalDAGParentNativeMemberV1
		for _, q := range r.Members {
			if q.Subject.TaskID == w.Subject.TaskID && q.Subject.Role == contract.SharedModelOutputReviewerV1 {
				reviewer = q
				break
			}
		}
		wr, ok := goalDAGNativeBudgetBirthRoleV1(r, b, w)
		rr, rok := goalDAGNativeBudgetBirthRoleV1(r, b, reviewer)
		if !ok || !rok {
			t.Fatal("exact role facts")
		}
		var ce GoalDAGParentCapacityEventV1
		for _, q := range p.GoalDAGParentAuthority.Events {
			if q.Kind == GoalDAGParentCapacityClaimV1 && q.TaskID == ID(w.Subject.TaskID) {
				ce = q
			}
		}
		a := GoalDAGNativeParentClaimAnchorV1{SelectedMode: GoalDAGNativeSharedOutputOnlyV1, MandateDigest: m.MandateDigest, ObservedParentHead: v.HeadDigest, ClaimEventHash: ce.EventHash, RosterDigest: r.Digest, NativeCoordinateDigest: wr.CoordinateDigest, SharedOutputMandateDigest: b.Digest}
		sd, e := a.selectionDigest(&GoalDAGClaimBindingV1{ClaimDigest: ce.ClaimDigest, GraphDigest: m.GraphDigest, NodeDigest: w.NodeDigest})
		if e != nil {
			t.Fatal(e)
		}
		h := func(j int) string { return b190Digest(9000 + i*100 + j) }
		proof.Children = append(proof.Children, GoalDAGNativeBudgetCohortChildBirthV1{TaskID: ID(w.Subject.TaskID), AttachedRevision: w.Subject.TaskRevision, AttachedTaskDigest: h(1), AttachedBindingDigest: h(2), ClaimSequence: ce.Sequence, ClaimEventHash: ce.EventHash, ClaimDigest: ce.ClaimDigest, SelectionDigest: sd, PhysicalScopeDigest: w.PhysicalScopeDigest, WorkflowID: GoalDAGClaimWorkflowIDV1(ce.ClaimDigest), WorkflowCreatedHash: h(3), WorkflowCreatedMarkerDigest: h(4), WorkerStepStartedHash: h(5), Worker: wr, WorkerRunCreatedHash: h(6), WorkerRunStartedHash: h(7), WorkerSharedOutputRouteDigest: h(8), WorkerSharedOutputAdmissionDigest: h(9), ReviewerReserved: rr})
	}
	proof.Digest, e = proof.ExpectedDigest()
	if e != nil {
		t.Fatal(e)
	}
	return proof
}
func TestNativeBudgetCohortBirthB275ExactOnceAndRoleFence(t *testing.T) {
	p, m, r, b := b275Ready(t, true)
	v := b213bView(t, p)
	if !v.Selection.BudgetCohortBirthRequired || v.OwedBirthSlots != 1 || v.Birth != nil || v.BudgetBirth != nil {
		t.Fatal("missing original budget birth reserve")
	}
	proof := b275Proof(t, p, m, r, b)
	q := b213bAdvance(t, p, GoalDAGParentNativeBudgetCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{BudgetBirth: &proof}, 28)
	after := b213bView(t, q)
	if !reflect.DeepEqual(after.BudgetBirth, &proof) || after.Birth != nil || after.OwedBirthSlots != 0 || after.CapacityFreeSlots != v.CapacityFreeSlots || !after.ReviewOnly || q.Revision != p.Revision+1 {
		t.Fatal("exact one parent event reserve", after)
	}
	raw, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	var cold Task
	if e = json.Unmarshal(raw, &cold); e != nil || !reflect.DeepEqual(b213bView(t, cold), after) {
		t.Fatal("exact cold birth replay", e)
	}
	if bytes.Contains(raw, []byte("reviewer_run_started_hash")) || bytes.Contains(raw, []byte("reviewer_run_created_hash")) {
		t.Fatal("reserved Reviewer presented as born")
	}
	b213bReject(t, q, GoalDAGParentNativeBudgetCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{BudgetBirth: &proof}, 29)
	if _, e = AdvanceGoalDAGParentSharedOutputV1(q, b190View(t, q).HeadDigest, GoalDAGParentSharedOutputPublishV1, b275Reserve(t, b, "reviewer"), b190At(29)); e == nil {
		t.Fatal("reserved-only Reviewer admitted before separate stage proof")
	}
	ev := b275Reserve(t, b, "worker")
	next := b207Advance(t, q, GoalDAGParentSharedOutputPublishV1, ev, 29)
	sv, e := ReadGoalDAGParentSharedOutputV1(next)
	if e != nil || sv.PendingRequests != 1 || sv.ReservedRequests != 1 {
		t.Fatal("exact prior Worker role publication", e)
	}
	if _, e = AdvanceGoalDAGParentSharedOutputV1(next, b190View(t, next).HeadDigest, GoalDAGParentSharedOutputPublishV1, ev, b190At(30)); e == nil {
		t.Fatal("pending original attempt replay")
	}
}
func TestNativeBudgetCohortBirthB275Strict(t *testing.T) {
	p, m, r, b := b275Ready(t, true)
	cases := map[string]func(*GoalDAGParentNativeBudgetCohortBirthV1){
		"partial": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children = x.Children[:1] }, "duplicate": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[1] = x.Children[0] }, "unsorted": func(x *GoalDAGParentNativeBudgetCohortBirthV1) {
			x.Children[0], x.Children[1] = x.Children[1], x.Children[0]
		}, "head": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.PriorParentHead = b190Digest(9999) }, "rev": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.PriorParentRevision++ }, "seq": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.PriorParentSequence-- }, "roster": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.RosterDigest = b190Digest(9999) }, "mandate": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.SharedOutputMandateDigest = b190Digest(9999) }, "review": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.SharedOutputReviewDigest = b190Digest(9999) }, "pin": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.SharedOutputPinDigest = b190Digest(9999) }, "genesis": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.SharedOutputGenesisHash = b190Digest(9999) },
		"claim": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].ClaimDigest = b190Digest(9999) }, "claim event": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].ClaimEventHash = b190Digest(9999) }, "selection": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].SelectionDigest = b190Digest(9999) }, "physical": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].PhysicalScopeDigest = b190Digest(9999) }, "attached revision": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].AttachedRevision-- }, "workflow": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].WorkflowID = x.Children[1].WorkflowID }, "worker role": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].Worker.Role = "reviewer" }, "worker cap": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].Worker.MaxModelRequests++ }, "worker participant": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].Worker.ParticipantID = b190Digest(9999) }, "reviewer identity": func(x *GoalDAGParentNativeBudgetCohortBirthV1) {
			x.Children[0].ReviewerReserved.RunID = x.Children[1].ReviewerReserved.RunID
		}, "reviewer coordinate": func(x *GoalDAGParentNativeBudgetCohortBirthV1) {
			x.Children[0].ReviewerReserved.CoordinateDigest = b190Digest(9999)
		}, "reviewer limit": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].ReviewerReserved.MaxRequestOutput++ }, "reviewer config": func(x *GoalDAGParentNativeBudgetCohortBirthV1) {
			x.Children[0].ReviewerReserved.ConfigFingerprint = b190Digest(9999)
		}, "reviewer manifest": func(x *GoalDAGParentNativeBudgetCohortBirthV1) {
			x.Children[0].ReviewerReserved.ToolManifestDigest = b190Digest(9999)
		}, "worker route empty": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].WorkerSharedOutputRouteDigest = "" }, "worker admission duplicate": func(x *GoalDAGParentNativeBudgetCohortBirthV1) {
			x.Children[0].WorkerSharedOutputAdmissionDigest = x.Children[1].WorkerRunCreatedHash
		}, "created marker empty": func(x *GoalDAGParentNativeBudgetCohortBirthV1) { x.Children[0].WorkflowCreatedMarkerDigest = "" },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			proof := b275Proof(t, p, m, r, b)
			mut(&proof)
			proof.Digest, _ = proof.ExpectedDigest()
			b213bReject(t, p, GoalDAGParentNativeBudgetCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{BudgetBirth: &proof}, 28)
		})
	}
	partial := cloneGoalDAGParentTaskV1(p)
	n := len(partial.GoalDAGParentAuthority.Events)
	partial.GoalDAGParentAuthority.Events = partial.GoalDAGParentAuthority.Events[:n-1]
	partial.Revision--
	partial.UpdatedAt = partial.GoalDAGParentAuthority.Events[n-2].At
	proof := b275Proof(t, p, m, r, b)
	b213bReject(t, partial, GoalDAGParentNativeBudgetCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{BudgetBirth: &proof}, 28)
}
func TestNativeBudgetCohortBirthB275LegacyAndProspectiveReserve(t *testing.T) {
	old, m, r, b := b275Ready(t, false)
	v := b213bView(t, old)
	if v.OwedBirthSlots != 0 || v.BudgetBirth != nil || v.Selection.BudgetCohortBirthRequired {
		t.Fatal("old budget mode changed")
	}
	raw, _ := json.Marshal(old)
	if bytes.Contains(raw, []byte("budget_cohort_birth_required")) || bytes.Contains(raw, []byte("\"budget_birth\"")) {
		t.Fatal("old budget wire changed")
	}
	proof := b275Proof(t, old, m, r, b)
	b213bReject(t, old, GoalDAGParentNativeBudgetCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{BudgetBirth: &proof}, 28)
	_ = b207Advance(t, old, GoalDAGParentSharedOutputPublishV1, b275Reserve(t, b, "worker"), 28)
	p, m, r, _ := b213Fixture(t, true)
	cap := m.Graph.TotalMaxModelRequests
	p.Revision = GoalDAGMaxRequestsV1 - (6 + 2*cap)
	digest, e := GoalDAGChildTaskDigestV1(p)
	if e != nil {
		t.Fatal(e)
	}
	g := m.Graph
	g.GoalRevision = p.Revision
	g.ParentTaskDigest = digest
	m, e = NewGoalDAGParentCapacityMandateV1(g, m.Principal, m.ApprovalReceiptDigest, m.ApprovedAt, m.ExpiresAt)
	if e != nil {
		t.Fatal(e)
	}
	r, e = NewGoalDAGParentNativeRosterV1(m, r.Members)
	if e != nil {
		t.Fatal(e)
	}
	p, e = ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	legacy := b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, SharedOutput: true}}, 22)
	if q := b213bView(t, legacy); q.CapacityFreeSlots != 0 || q.OwedBirthSlots != 0 {
		t.Fatal("legacy near revision cap changed", q)
	}
	b213bReject(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, SharedOutput: true, BudgetCohortBirthRequired: true}}, 22)
	for _, s := range []GoalDAGParentNativeSelectionV1{{Roster: r, ScopedPermission: true, BudgetCohortBirthRequired: true}, {Roster: r, ScopedPermission: true, SharedOutput: true, BudgetCohortBirthRequired: true}, {Roster: r, SharedOutput: true, CohortBirthRequired: true, BudgetCohortBirthRequired: true}} {
		b213bReject(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &s}, 22)
	}
	// Pure row headroom accounting: same synthetic serialized Task, one new
	// budget birth reserve consumes a conservative 64KiB, never old scope bytes.
	rr := goalDAGParentScopedPermissionReplayV1{view: &GoalDAGParentScopedPermissionViewV1{Selection: GoalDAGParentNativeSelectionV1{SharedOutput: true}, OwedBirthSlots: 0}}
	dummy := legacy
	dummy.Definition.Goal = strings.Repeat("x", int(goalDAGParentSharedOutputMaxRowBytesV1/2))
	var bs goalDAGParentSharedOutputReplayV1
	bs.view.Issued = true
	if e = rr.checkRow(dummy, 250, &bs); e != nil {
		t.Fatal("legacy row headroom fixture", e)
	}
	dRaw, _ := json.Marshal(dummy)
	room := int(goalDAGParentSharedOutputMaxRowBytesV1) - len(dRaw) - 512 - int(GoalDAGParentCapacityMaxEventsV1-250)*(goalDAGParentSharedOutputMaxTailEventBytesV1+1) - 1024
	dummy.Definition.Goal += strings.Repeat("x", room)
	if e = rr.checkRow(dummy, 250, &bs); e != nil {
		t.Fatal("old near row limit", e)
	}
	rr.view.Selection.BudgetCohortBirthRequired = true
	rr.view.OwedBirthSlots = 1
	if e = rr.checkRow(dummy, 250, &bs); e == nil {
		t.Fatal("prospective conservative birth row bytes not reserved")
	}
}

func TestNativeBudgetCohortBirthB275OriginalIssueAndCrossKind(t *testing.T) {
	p, m, r, _ := b213Fixture(t, true)
	p, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, SharedOutput: true, BudgetCohortBirthRequired: true}}, 22)
	// A historically valid opaque participant mapping cannot enter the new
	// prospective route, where the original B217 canonical participant IDs
	// must be committed before any ledger issuance or claim.
	arbitrary := b213bBudget(t, m, r, b190Digest(6900))
	if r.ValidateSharedOutput(m, arbitrary) != nil {
		t.Fatal("fixture not legacy-valid")
	}
	if _, e = AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &arbitrary}, b190At(23)); e == nil {
		t.Fatal("noncanonical participant roster could never reach birth")
	}
	p, m, r, b := b275Ready(t, true)
	proof := b275Proof(t, p, m, r, b)
	b213bReject(t, p, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{BudgetBirth: &proof}, 28)
	b213bReject(t, p, GoalDAGParentNativeBudgetCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{BudgetBirth: &proof, Birth: &GoalDAGParentNativeCohortBirthV1{}}, 28)
	if _, e = AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, GoalDAGParentSharedOutputPublishV1, b275Reserve(t, b, "reviewer"), b190At(28)); e == nil {
		t.Fatal("prebirth Reviewer publication admitted")
	}
}
