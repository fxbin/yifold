package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"reflect"
	"sort"
	"testing"
)

func b213bGrant(t *testing.T, r contract.ScopedPermissionReviewV1) contract.ScopedPermissionGrantV1 {
	t.Helper()
	d, e := r.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	return contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: b190Digest(801), PrincipalDigest: b190Digest(802), Review: r, ReviewDigest: d, ConsentID: domain.NewID("consent"), ConsentProofDigest: b190Digest(803), ApprovedAt: b190At(23)}
}
func b213bConsumption(s contract.ScopedPermissionSubjectV1, path string, i int) *contract.ScopedPermissionConsumptionV1 {
	return &contract.ScopedPermissionConsumptionV1{Subject: s, TurnID: domain.NewID("turn"), OperationID: domain.NewID("op"), AskSequence: 7, AskEventHash: b190Digest(810 + i), AttemptSequence: 8, AttemptEventHash: b190Digest(820 + i), OperationFingerprint: b190Digest(830 + i), ArgumentsDigest: b190Digest(840 + i), SourceProofDigest: b190Digest(850 + i), Tool: "apply_patch", PatchPaths: []string{path}, PatchBytes: 8}
}

func b213bView(t *testing.T, p Task) GoalDAGParentScopedPermissionViewV1 {
	t.Helper()
	v, e := ReadGoalDAGParentScopedPermissionV1(p)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func b213bAdvance(t *testing.T, p Task, k string, e GoalDAGParentScopedPermissionEvidenceV1, at int64) Task {
	t.Helper()
	q, err := AdvanceGoalDAGParentScopedPermissionV1(p, b190View(t, p).HeadDigest, k, e, b190At(at))
	if err != nil || ValidateGoalDAGParentCapacityTransitionV1(p, q, false) != nil {
		t.Fatal(k, err)
	}
	return q
}
func b213bDeclared(t *testing.T, scope, budget bool) (Task, GoalDAGParentCapacityMandateV1, GoalDAGParentNativeRosterV1, contract.ScopedPermissionGrantV1) {
	t.Helper()
	p, m, r, v := b213Fixture(t, budget)
	p, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: scope, SharedOutput: budget}}, 22)
	return p, m, r, b213bGrant(t, v)
}
func b213bBindScope(t *testing.T, p Task, m GoalDAGParentCapacityMandateV1, g contract.ScopedPermissionGrantV1) Task {
	t.Helper()
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionIssueV1, GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &g}, 24)
	h, e := contract.ScopedPermissionGenesisHeadV1(g)
	if e != nil {
		t.Fatal(e)
	}
	k, e := g.ScopeKey()
	if e != nil {
		t.Fatal(e)
	}
	pin := GoalDAGParentScopedPermissionPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ScopeKey: k, GrantDigest: h.Hash}
	return b213bAdvance(t, p, GoalDAGParentScopedPermissionBindV1, GoalDAGParentScopedPermissionEvidenceV1{Pin: &pin, Head: &h}, 25)
}
func b213bClaim(t *testing.T, p Task, id ID, at int64) Task {
	t.Helper()
	q, e := AdvanceGoalDAGParentCapacityV1(p, b190View(t, p).HeadDigest, GoalDAGParentCapacityClaimV1, id, nil, b190At(at))
	if e != nil || ValidateGoalDAGParentCapacityTransitionV1(p, q, false) != nil {
		t.Fatal("claim", e)
	}
	return q
}
func b213bLedgerEvidence(t *testing.T, p Task, g contract.ScopedPermissionGrantV1, c *contract.ScopedPermissionConsumptionV1, r *contract.ScopedPermissionRevocationV1, at int64) GoalDAGParentScopedPermissionEvidenceV1 {
	t.Helper()
	v := b213bView(t, p)
	ev, e := contract.NewScopedPermissionLedgerEventV1(g, v.Snapshot.Head, b190At(at), c, r)
	if e != nil {
		t.Fatal(e)
	}
	h := contract.ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
	return GoalDAGParentScopedPermissionEvidenceV1{Head: &h, LedgerEvent: &ev}
}
func b213bReject(t *testing.T, p Task, k string, e GoalDAGParentScopedPermissionEvidenceV1, at int64) {
	t.Helper()
	if _, err := AdvanceGoalDAGParentScopedPermissionV1(p, b190View(t, p).HeadDigest, k, e, b190At(at)); err == nil {
		t.Fatal("unexpected " + k)
	}
}
func TestGoalDAGNativeScopeB213bIntentAndExactOnce(t *testing.T) {
	p, m, r, g := b213bDeclared(t, true, false)
	first := m.Graph.Nodes[0].TaskID
	if _, e := AdvanceGoalDAGParentCapacityV1(p, b190View(t, p).HeadDigest, GoalDAGParentCapacityClaimV1, first, nil, b190At(23)); e == nil {
		t.Fatal("unissued scope claimed")
	}
	p = b213bBindScope(t, p, m, g)
	p = b213bClaim(t, p, first, 26)
	c := b213bConsumption(g.Review.Subjects[0], g.Review.PatchRoots[0].Path, 1)
	a := b213bLedgerEvidence(t, p, g, c, nil, 30)
	b213bReject(t, p, GoalDAGParentScopedPermissionIntentV1, a, 30) // all original participants first
	p = b213bClaim(t, p, m.Graph.Nodes[1].TaskID, 27)
	a = b213bLedgerEvidence(t, p, g, c, nil, 30)
	b213bReject(t, p, GoalDAGParentScopedPermissionPublishV1, a, 30)
	probe := GoalDAGParentCapacityEventV1{Sequence: b190View(t, p).Sequence + 1, PreviousHash: b190View(t, p).HeadDigest, Kind: GoalDAGParentScopedPermissionIntentV1, TaskID: m.Graph.GoalID, NodeDigest: m.GraphDigest, At: b190At(30), NativeScope: &a, EventHash: b190Digest(12345)}
	probeRaw, _ := json.Marshal(probe)
	t.Logf("native intent event bytes=%d", len(probeRaw))
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, a, 30)
	v := b213bView(t, p)
	if v.Pending == nil || v.Snapshot.Usage.ConsumedActions != 0 || v.OwedScopeSlots != 5 || !v.ReviewOnly {
		t.Fatal("pending receipt/new counters", v)
	}
	b213bReject(t, p, GoalDAGParentScopedPermissionIntentV1, a, 31)
	wrong := cloneGoalDAGParentScopedPermissionEvidenceV1(&a)
	wrong.Head.Hash = b190Digest(777)
	b213bReject(t, p, GoalDAGParentScopedPermissionPublishV1, *wrong, 31)
	// Cold replay retains pending, and exact only candidate is a fact, not permission.
	raw, _ := json.Marshal(p)
	var cold Task
	if json.Unmarshal(raw, &cold) != nil || !reflect.DeepEqual(b213bView(t, cold), v) {
		t.Fatal("cold pending mismatch")
	}
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionPublishV1, a, 31)
	v = b213bView(t, p)
	if v.Pending != nil || v.Snapshot.Usage.ConsumedActions != 1 || v.OwedScopeSlots != 4 {
		t.Fatal("receipt", v)
	}
	// Same original leaf is one-time, despite generic B169 budget allowing a second operation.
	twice := b213bLedgerEvidence(t, p, g, b213bConsumption(c.Subject, c.PatchPaths[0], 2), nil, 32)
	b213bReject(t, p, GoalDAGParentScopedPermissionIntentV1, twice, 32)
	nested := b213bLedgerEvidence(t, p, g, b213bConsumption(g.Review.Subjects[1], g.Review.PatchRoots[1].Path+"/child", 3), nil, 32)
	b213bReject(t, p, GoalDAGParentScopedPermissionIntentV1, nested, 32)
	b := b213bLedgerEvidence(t, p, g, b213bConsumption(g.Review.Subjects[1], g.Review.PatchRoots[1].Path, 4), nil, 33)
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, b, 33)
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionPublishV1, b, 34)
	if v = b213bView(t, p); v.Snapshot.Usage.ConsumedActions != 2 || v.Snapshot.Usage.ConsumedPatchBytes != 16 || v.OwedScopeSlots != 2 || v.Selection.Roster.Digest != r.Digest {
		t.Fatal(v)
	}
	rev := &contract.ScopedPermissionRevocationV1{PrincipalDigest: g.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b190Digest(999)}
	x := b213bLedgerEvidence(t, p, g, nil, rev, 35)
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, x, 35)
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionPublishV1, x, 36)
	if v = b213bView(t, p); !v.Snapshot.Usage.Revoked || v.OwedScopeSlots != 0 {
		t.Fatal("revocation", v)
	}
	b213bReject(t, p, GoalDAGParentScopedPermissionIntentV1, x, 37)
}

func b213bBudget(t *testing.T, m GoalDAGParentCapacityMandateV1, r GoalDAGParentNativeRosterV1, receipt string) GoalDAGParentSharedOutputMandateV1 {
	t.Helper()
	v := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 262144, ReviewerReserve: 65536, AllowDownsize: true}
	var members []GoalDAGParentSharedOutputMemberV1
	for i, n := range r.Members {
		id := b190Digest(1200 + i)
		d, e := n.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		s := n.Subject
		v.Participants = append(v.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: s.Role, RunID: domain.RunID(s.RunID), CreationEventID: n.CreationEventID, WorkspaceHash: s.WorkspaceHash, PhysicalScopeDigest: n.PhysicalScopeDigest, ConfigFingerprint: s.ConfigFingerprint, MaxRequestOutput: 32768, MinRequestOutput: 1})
		members = append(members, GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: ID(s.TaskID), NodeDigest: n.NodeDigest, NativeCoordinateDigest: d, MaxModelRequests: n.MaxModelRequests})
	}
	sort.Slice(v.Participants, func(i, j int) bool { return v.Participants[i].ID < v.Participants[j].ID })
	sort.Slice(members, func(i, j int) bool { return members[i].ParticipantID < members[j].ParticipantID })
	b, e := NewGoalDAGParentSharedOutputMandateV1(m, v, members, m.Principal, receipt, b190At(23), b190At(900))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestGoalDAGNativeScopeB213bCombinedAndDistinctConsent(t *testing.T) {
	p, m, r, g := b213bDeclared(t, true, true)
	bad := b213bBudget(t, m, r, g.ConsentProofDigest)
	if _, e := AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &bad}, b190At(24)); e == nil {
		t.Fatal("budget before scope bind")
	}
	p = b213bBindScope(t, p, m, g)
	if _, e := AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &bad}, b190At(26)); e == nil {
		t.Fatal("one scope receipt reused")
	}
	b := b213bBudget(t, m, r, b190Digest(9999))
	h, _ := contract.SharedModelOutputGenesisHeadV1(b.Review)
	p = b207Advance(t, p, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, 26)
	if _, e := AdvanceGoalDAGParentCapacityV1(p, b190View(t, p).HeadDigest, GoalDAGParentCapacityClaimV1, m.Graph.Nodes[0].TaskID, nil, b190At(27)); e == nil {
		t.Fatal("unbound budget claim")
	}
	pin := b207Pin(t, p, b)
	p = b207Advance(t, p, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &h}, 27)
	v := b213bView(t, p)
	bv, e := ReadGoalDAGParentSharedOutputV1(p)
	if e != nil || v.OwedScopeSlots != 6 || v.OwedBudgetSlots != 2*m.Graph.TotalMaxModelRequests || v.OwedClaimSlots != 2 || v.CapacityFreeSlots != bv.CapacityFreeSlots || v.CapacityFreeSlots+v.OwedScopeSlots+v.OwedBudgetSlots+v.OwedClaimSlots+b190View(t, p).Sequence != 256 {
		t.Fatal("combined slot mismatch", v, bv, e)
	}
	for i, n := range m.Graph.Nodes {
		p = b213bClaim(t, p, n.TaskID, int64(28+i))
	}
	var participant contract.SharedModelOutputParticipantV1
	for _, p := range b.Review.Participants {
		if string(p.RunID) == g.Review.Subjects[0].RunID {
			participant = p
		}
	}
	source := b207Source(t, participant)
	receipt, err := contract.ReserveSharedModelOutputV1(b.Review, nil, h, []contract.SharedModelOutputRunSourceV1{source}, participant.ID, 32768)
	if err != nil {
		t.Fatal(err)
	}
	p = b207Advance(t, p, GoalDAGParentSharedOutputPublishV1, GoalDAGParentSharedOutputEvidenceV1{Head: b207Head(receipt), Publication: &receipt}, 30)
	consume := b213bLedgerEvidence(t, p, g, b213bConsumption(g.Review.Subjects[0], g.Review.PatchRoots[0].Path, 1), nil, 32)
	b213bReject(t, p, GoalDAGParentScopedPermissionIntentV1, consume, 32)
	source = b207Finish(t, participant, source, `{"text":"synthetic","usage":{"prompt_tokens":1,"completion_tokens":15000,"total_tokens":15001}}`)
	settled, err := contract.SettleSharedModelOutputV1(b.Review, []contract.SharedModelOutputBudgetEventV1{receipt}, *b207Head(receipt), []contract.SharedModelOutputRunSourceV1{source}, receipt.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	settlement := GoalDAGParentSharedOutputEvidenceV1{Head: b207Head(settled), Publication: &settled}
	rev := &contract.ScopedPermissionRevocationV1{PrincipalDigest: g.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b190Digest(999)}
	x := b213bLedgerEvidence(t, p, g, nil, rev, 35)
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionIntentV1, x, 35)
	// Unresolved ledger intent denies even independent budget changes.
	ev := settlement
	if _, e := AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, GoalDAGParentSharedOutputPublishV1, ev, b190At(36)); e == nil {
		t.Fatal("pending scope permits budget publication")
	}
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionPublishV1, x, 36)
	if !b213bView(t, p).Snapshot.Usage.Revoked {
		t.Fatal("not revoked")
	}
	p = b207Advance(t, p, GoalDAGParentSharedOutputPublishV1, settlement, 37)
	after, err := ReadGoalDAGParentSharedOutputV1(p)
	if err != nil || after.PendingRequests != 0 || after.Head.Hash != settled.EventHash {
		t.Fatal("already admitted settlement denied", err, after)
	}
	var other contract.SharedModelOutputParticipantV1
	for _, q := range b.Review.Participants {
		if string(q.RunID) == g.Review.Subjects[1].RunID {
			other = q
		}
	}
	otherSource := b207Source(t, other)
	next, err := contract.ReserveSharedModelOutputV1(b.Review, []contract.SharedModelOutputBudgetEventV1{receipt, settled}, *b207Head(settled), []contract.SharedModelOutputRunSourceV1{source, otherSource}, other.ID, 32768)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, GoalDAGParentSharedOutputPublishV1, GoalDAGParentSharedOutputEvidenceV1{Head: b207Head(next), Publication: &next}, b190At(38)); err == nil {
		t.Fatal("new reserve after scope revoked")
	}

}

func TestGoalDAGNativeScopeB213bLegacyAndMismatch(t *testing.T) {
	p, m, r, g := b213bDeclared(t, true, false)
	for _, x := range []struct {
		name   string
		mutate func(*contract.ScopedPermissionGrantV1)
	}{
		{"graph receipt", func(g *contract.ScopedPermissionGrantV1) { g.ConsentProofDigest = m.ApprovalReceiptDigest }},
		{"wrong owner slot", func(g *contract.ScopedPermissionGrantV1) {
			g.Review.ScopeID = "other"
			g.ReviewDigest, _ = g.Review.ReviewDigest()
		}},
	} {
		t.Run(x.name, func(t *testing.T) {
			bad := g
			x.mutate(&bad)
			b213bReject(t, p, GoalDAGParentScopedPermissionIssueV1, GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &bad}, 24)
		})
	}
	b213bReject(t, p, GoalDAGParentScopedPermissionIssueV1, GoalDAGParentScopedPermissionEvidenceV1{Principal: "other", Grant: &g}, 24)
	p = b213bAdvance(t, p, GoalDAGParentScopedPermissionIssueV1, GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &g}, 24)
	h, _ := contract.ScopedPermissionGenesisHeadV1(g)
	k, _ := g.ScopeKey()
	pin := GoalDAGParentScopedPermissionPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ScopeKey: k, GrantDigest: h.Hash}
	wrong := pin
	wrong.ScopeKey = b190Digest(3)
	b213bReject(t, p, GoalDAGParentScopedPermissionBindV1, GoalDAGParentScopedPermissionEvidenceV1{Pin: &wrong, Head: &h}, 25)
	wrong = pin
	wrong.DirectoryInode = wrong.Inode
	b213bReject(t, p, GoalDAGParentScopedPermissionBindV1, GoalDAGParentScopedPermissionEvidenceV1{Pin: &wrong, Head: &h}, 25)
	// Unselected B207 cannot be retroactively opted in.
	b213bReject(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: true}}, 25)
	old, om, ids := b190Fixture(t, 2)
	old, e := ActivateGoalDAGParentCapacityV1(old, om, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	old = b213bClaim(t, old, ids[0], 25)
	raw, _ := json.Marshal(old)
	if bytes.Contains(raw, []byte(`"native_scope"`)) || b190View(t, old).NativeScope != nil {
		t.Fatal("old arm changed")
	}
	if _, e := ReadGoalDAGParentScopedPermissionV1(old); e == nil {
		t.Fatal("inferred scope on old route")
	}
}

func TestGoalDAGNativeScopeB213bProspectiveCapacity(t *testing.T) {
	for _, tc := range []struct {
		total uint64
		ok    bool
	}{{121, true}, {122, false}, {126, false}, {1 << 52, false}} {
		t.Run(fmt.Sprint(tc.total), func(t *testing.T) {
			p, m, r, _ := b213Fixture(t, true)
			graph := m.Graph
			graph.TotalMaxModelRequests = tc.total
			graph.Nodes[0].MaxModelRequests = tc.total / 2
			graph.Nodes[1].MaxModelRequests = tc.total - tc.total/2
			m, e := NewGoalDAGParentCapacityMandateV1(graph, m.Principal, m.ApprovalReceiptDigest, m.ApprovedAt, m.ExpiresAt)
			if e != nil {
				t.Fatal(e)
			}
			members := b213Clone(r).Members
			for i := range members {
				for _, n := range m.Graph.Nodes {
					if members[i].Subject.TaskID == string(n.TaskID) {
						members[i].NodeDigest, _ = n.Digest()
						if members[i].Subject.Role == "worker" {
							members[i].MaxModelRequests = n.MaxModelRequests - 1
						} else {
							members[i].MaxModelRequests = 1
						}
					}
				}
			}
			r, e = NewGoalDAGParentNativeRosterV1(m, members)
			if e != nil {
				t.Fatal(e)
			}
			p, e = ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
			if e != nil {
				t.Fatal(e)
			}
			q, e := AdvanceGoalDAGParentScopedPermissionV1(p, b190View(t, p).HeadDigest, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: true, SharedOutput: true}}, b190At(22))
			if (e == nil) != tc.ok {
				t.Fatal(tc, e)
			}
			if tc.ok {
				v := b213bView(t, q)
				if v.CapacityFreeSlots != 1 {
					t.Fatal("expected one unreserved slot", v)
				}
			}
		})
	}
}

func TestGoalDAGNativeScopeB213bBudgetOnlyAndOldView(t *testing.T) {
	p, m, r, g := b213bDeclared(t, false, true)
	b213bReject(t, p, GoalDAGParentScopedPermissionIssueV1, GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &g}, 24)
	b := b213bBudget(t, m, r, b190Digest(9999))
	h, _ := contract.SharedModelOutputGenesisHeadV1(b.Review)
	p = b207Advance(t, p, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, 24)
	pin := b207Pin(t, p, b)
	p = b207Advance(t, p, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &h}, 25)
	for i, n := range m.Graph.Nodes {
		p = b213bClaim(t, p, n.TaskID, int64(26+i))
	}
	v := b213bView(t, p)
	if v.Grant != nil || v.Snapshot != nil || v.OwedScopeSlots != 0 {
		t.Fatal("budget-only minted scope")
	}
	b213bReject(t, p, GoalDAGParentScopedPermissionIssueV1, GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &g}, 30)
	old, om, _ := b190Fixture(t, 2)
	old, e := ActivateGoalDAGParentCapacityV1(old, om, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(b190View(t, old))
	if bytes.Contains(raw, []byte(`"NativeScope"`)) {
		t.Fatal("unmarked old view changed")
	}
}
