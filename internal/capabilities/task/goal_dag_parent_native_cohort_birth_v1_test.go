package task

import (
	"bytes"
	"encoding/json"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"reflect"
	"testing"
)

func TestNativeCohortBirthB253PrebirthIntentBlocked(t *testing.T) {
	p, m, r, v := b213Fixture(t, false)
	p, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(map[string]any{"roster": r, "scoped_permission": true, "shared_output": false, "cohort_birth_required": true})
	if e != nil {
		t.Fatal(e)
	}
	var s GoalDAGParentNativeSelectionV1
	if e = json.Unmarshal(raw, &s); e != nil {
		t.Fatal(e)
	}
	p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &s}, 22)
	g := b213bGrant(t, v)
	p = b213bBindScope(t, p, m, g)
	for j, n := range m.Graph.Nodes {
		p = b213bClaim(t, p, n.TaskID, int64(26+j))
	}
	ev := b213bLedgerEvidence(t, p, g, b213bConsumption(g.Review.Subjects[0], g.Review.PatchRoots[0].Path, 1), nil, 30)
	if _, e = AdvanceGoalDAGParentScopedPermissionV1(p, b190View(t, p).HeadDigest, GoalDAGParentScopedPermissionIntentV1, ev, b190At(30)); e == nil {
		t.Fatal("old domain discarded explicit birth barrier selection; prebirth scope consumption intent accepted")
	}
}

func b253Ready(t *testing.T, flag bool) (Task, GoalDAGParentCapacityMandateV1, GoalDAGParentNativeRosterV1, contract.ScopedPermissionGrantV1) {
	t.Helper()
	p, m, r, v := b213Fixture(t, false)
	p, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: true, CohortBirthRequired: flag}}, 22)
	g := b213bGrant(t, v)
	p = b213bBindScope(t, p, m, g)
	for j, n := range m.Graph.Nodes {
		p = b213bClaim(t, p, n.TaskID, int64(26+j))
	}
	return p, m, r, g
}
func b253Proof(t *testing.T, p Task) GoalDAGParentNativeCohortBirthV1 {
	t.Helper()
	v := b190View(t, p)
	s := b213bView(t, p)
	m := p.GoalDAGParentAuthority.Mandate
	pin, e := GoalDAGNativeScopedPermissionPinDigestV1(*s.Pin, *s.Grant)
	if e != nil {
		t.Fatal(e)
	}
	b := GoalDAGParentNativeCohortBirthV1{Version: 1, PriorParentSequence: v.Sequence, PriorParentRevision: p.Revision, PriorParentHead: v.HeadDigest, RosterDigest: s.Selection.Roster.Digest, ScopeGrantDigest: s.Pin.GrantDigest, ScopePinDigest: pin}
	for i, member := range s.Selection.Roster.Members {
		var ce GoalDAGParentCapacityEventV1
		for _, x := range p.GoalDAGParentAuthority.Events {
			if x.Kind == GoalDAGParentCapacityClaimV1 && x.TaskID == ID(member.Subject.TaskID) {
				ce = x
			}
		}
		coord, e := member.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		a := GoalDAGNativeParentClaimAnchorV1{SelectedMode: GoalDAGNativeScopedOnlyV1, MandateDigest: m.MandateDigest, ObservedParentHead: v.HeadDigest, ClaimEventHash: ce.EventHash, RosterDigest: b.RosterDigest, NativeCoordinateDigest: coord, ScopedGrantDigest: b.ScopeGrantDigest}
		sel, e := a.selectionDigest(&GoalDAGClaimBindingV1{ClaimDigest: ce.ClaimDigest, GraphDigest: m.GraphDigest, NodeDigest: member.NodeDigest})
		if e != nil {
			t.Fatal(e)
		}
		d := func(j int) string { return b190Digest(9000 + i*100 + j) }
		b.Children = append(b.Children, GoalDAGNativeCohortChildBirthV1{TaskID: ID(member.Subject.TaskID), AttachedRevision: member.Subject.TaskRevision, AttachedTaskDigest: d(1), AttachedBindingDigest: d(2), ClaimSequence: ce.Sequence, ClaimEventHash: ce.EventHash, ClaimDigest: ce.ClaimDigest, SelectionDigest: sel, NativeCoordinateDigest: coord, PhysicalScopeDigest: member.PhysicalScopeDigest, WorkflowID: GoalDAGClaimWorkflowIDV1(ce.ClaimDigest), WorkflowCreatedHash: d(3), WorkflowStartedHash: d(4), RunID: member.Subject.RunID, CreationEventID: member.CreationEventID, SessionID: member.Subject.SessionID, RunCreatedHash: d(5), RunStartedHash: d(6), PermissionRouteDigest: d(7)})
	}
	b.Digest, e = b.ExpectedDigest()
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestNativeCohortBirthB253ExactOnce(t *testing.T) {
	p, _, _, g := b253Ready(t, true)
	v := b213bView(t, p)
	if v.OwedBirthSlots != 1 || v.Birth != nil {
		t.Fatal("missing reserve")
	}
	proof := b253Proof(t, p)
	next := b213bAdvance(t, p, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, 29)
	after := b213bView(t, next)
	if !reflect.DeepEqual(after.Birth, &proof) || after.OwedBirthSlots != 0 || after.CapacityFreeSlots != v.CapacityFreeSlots || !after.ReviewOnly {
		t.Fatal("birth not exact", after)
	}
	b213bReject(t, next, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, 30)
	ev := b213bLedgerEvidence(t, next, g, b213bConsumption(g.Review.Subjects[0], g.Review.PatchRoots[0].Path, 1), nil, 30)
	_ = b213bAdvance(t, next, GoalDAGParentScopedPermissionIntentV1, ev, 30)
	raw, _ := json.Marshal(next)
	var cold Task
	if json.Unmarshal(raw, &cold) != nil || !reflect.DeepEqual(b213bView(t, cold), after) {
		t.Fatal("cold replay mismatch")
	}
}
func TestNativeCohortBirthB253Strict(t *testing.T) {
	p, _, _, _ := b253Ready(t, true)
	cases := map[string]func(*GoalDAGParentNativeCohortBirthV1){
		"partial":      func(x *GoalDAGParentNativeCohortBirthV1) { x.Children = x.Children[:1] },
		"duplicate":    func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[1] = x.Children[0] },
		"unsorted":     func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[1], x.Children[0] = x.Children[0], x.Children[1] },
		"head":         func(x *GoalDAGParentNativeCohortBirthV1) { x.PriorParentHead = b190Digest(9999) },
		"revision":     func(x *GoalDAGParentNativeCohortBirthV1) { x.PriorParentRevision++ },
		"sequence":     func(x *GoalDAGParentNativeCohortBirthV1) { x.PriorParentSequence-- },
		"roster":       func(x *GoalDAGParentNativeCohortBirthV1) { x.RosterDigest = b190Digest(9999) },
		"grant":        func(x *GoalDAGParentNativeCohortBirthV1) { x.ScopeGrantDigest = b190Digest(9999) },
		"pin":          func(x *GoalDAGParentNativeCohortBirthV1) { x.ScopePinDigest = b190Digest(9999) },
		"claim_hash":   func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].ClaimEventHash = b190Digest(9999) },
		"claim_seq":    func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].ClaimSequence++ },
		"claim_digest": func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].ClaimDigest = b190Digest(9999) },
		"selection":    func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].SelectionDigest = b190Digest(9999) },
		"coordinate":   func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].NativeCoordinateDigest = b190Digest(9999) },
		"physical":     func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].PhysicalScopeDigest = b190Digest(9999) },
		"run":          func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].RunID = x.Children[1].RunID },
		"creation": func(x *GoalDAGParentNativeCohortBirthV1) {
			x.Children[0].CreationEventID = x.Children[1].CreationEventID
		},
		"session":      func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].SessionID = x.Children[1].SessionID },
		"workflow":     func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].WorkflowID = x.Children[1].WorkflowID },
		"attached_rev": func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].AttachedRevision-- },
		"duplicated_hash": func(x *GoalDAGParentNativeCohortBirthV1) {
			x.Children[0].RunStartedHash = x.Children[1].WorkflowCreatedHash
		},
		"empty_hash": func(x *GoalDAGParentNativeCohortBirthV1) { x.Children[0].RunCreatedHash = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			x := b253Proof(t, p)
			mutate(&x)
			x.Digest, _ = x.ExpectedDigest()
			b213bReject(t, p, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &x}, 29)
		})
	}
	x := b253Proof(t, p)
	x.Digest = b190Digest(9999)
	b213bReject(t, p, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &x}, 29)
}
func TestNativeCohortBirthB253LegacyUnchanged(t *testing.T) {
	p, _, _, g := b253Ready(t, false)
	v := b213bView(t, p)
	if v.OwedBirthSlots != 0 || v.Birth != nil {
		t.Fatal("legacy changed")
	}
	x := b253Proof(t, p)
	b213bReject(t, p, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &x}, 29)
	ev := b213bLedgerEvidence(t, p, g, b213bConsumption(g.Review.Subjects[0], g.Review.PatchRoots[0].Path, 1), nil, 30)
	_ = b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, ev, 30)
}

func TestNativeCohortBirthB253PendingRevokedPartialAndExpiry(t *testing.T) {
	p, m, r, g := b253Ready(t, true)
	proof := b253Proof(t, p)
	// Actual existing park facts with exact original coordinate still blocked before birth.
	id := m.Graph.Nodes[0].TaskID
	ask := b190Ask(t, p, id, 1)
	for _, member := range r.Members {
		if member.Subject.TaskID == string(id) {
			ask.RunID = member.Subject.RunID
			ask.CreationEventID = member.CreationEventID
		}
	}
	if _, e := AdvanceGoalDAGParentCapacityV1(p, b190View(t, p).HeadDigest, GoalDAGParentCapacityParkV1, id, &ask, b190At(29)); e == nil {
		t.Fatal("prebirth park accepted")
	}
	rev := &contract.ScopedPermissionRevocationV1{PrincipalDigest: g.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b190Digest(999)}
	// Revocation before birth preserves reserve until exact ledger publication.
	ev := b213bLedgerEvidence(t, p, g, nil, rev, 29)
	pending := b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, ev, 29)
	if b213bView(t, pending).OwedBirthSlots != 1 {
		t.Fatal("pending revoked released reserve")
	}
	b213bReject(t, pending, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, 30)
	revoked := b213bAdvance(t, pending, GoalDAGParentScopedPermissionPublishV1, ev, 30)
	if b213bView(t, revoked).OwedBirthSlots != 0 {
		t.Fatal("known revoke did not release reserve")
	}
	b213bReject(t, revoked, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, 31)
	b213bReject(t, p, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, 1000)
	// Remove final claim from the retained exact row (not an actual committed rollback).
	partial := cloneGoalDAGParentTaskV1(p)
	n := len(partial.GoalDAGParentAuthority.Events)
	partial.GoalDAGParentAuthority.Events = partial.GoalDAGParentAuthority.Events[:n-1]
	partial.Revision--
	partial.UpdatedAt = partial.GoalDAGParentAuthority.Events[n-2].At
	if _, e := ReadGoalDAGParentCapacityV1(partial); e != nil {
		t.Fatal(e)
	}
	b213bReject(t, partial, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, 29)
}
func TestNativeCohortBirthB253ProspectiveRevisionReserve(t *testing.T) {
	p, m, r, _ := b213Fixture(t, false)
	p.Revision = GoalDAGMaxRequestsV1 - 12
	digest, e := GoalDAGChildTaskDigestV1(p)
	if e != nil {
		t.Fatal(e)
	}
	graph := m.Graph
	graph.GoalRevision = p.Revision
	graph.ParentTaskDigest = digest
	m, e = NewGoalDAGParentCapacityMandateV1(graph, m.Principal, m.ApprovalReceiptDigest, m.ApprovedAt, m.ExpiresAt)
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
	old := b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: true}}, 22)
	if v := b213bView(t, old); v.CapacityFreeSlots != 0 || v.OwedBirthSlots != 0 {
		t.Fatal("legacy near-cap changed", v)
	}
	raw, _ := json.Marshal(old)
	if bytes.Contains(raw, []byte("cohort_birth_required")) || bytes.Contains(raw, []byte("\"birth\"")) {
		t.Fatal("legacy wire changed")
	}
	b213bReject(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: true, CohortBirthRequired: true}}, 22)
}
func TestNativeCohortBirthB253SelectionClosed(t *testing.T) {
	p, m, r, _ := b213Fixture(t, true)
	p, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []GoalDAGParentNativeSelectionV1{{Roster: r, SharedOutput: true, CohortBirthRequired: true}, {Roster: r, ScopedPermission: true, SharedOutput: true, CohortBirthRequired: true}, {Roster: r, ScopedPermission: true, CohortBirthRequired: true}} {
		b213bReject(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &s}, 22)
	}
}
