package sqlite

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Actual original parent Task SQLite CAS; child hashes are explicitly
// synthetic typed factual claims. This test does not establish physical child
// existence, a live auth owner, model dispatch or an App birth barrier.
func b279Stored(t *testing.T, required, allClaims bool) (string, GoalDAGParentCapacityPinV1, task.Task) {
	t.Helper()
	path, pin, old, activated, _ := b193Stored(t)
	m := activated.GoalDAGParentAuthority.Mandate
	graph := m.Graph
	graph.MaxParallel = 2
	m, e := task.NewGoalDAGParentCapacityMandateV1(graph, m.Principal, m.ApprovalReceiptDigest, m.ApprovedAt, m.ExpiresAt)
	if e != nil {
		t.Fatal(e)
	}
	proto, e := task.ActivateGoalDAGParentCapacityV1(old, m, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	p := b193Commit(t, pin, old, proto)
	var members []task.GoalDAGParentNativeMemberV1
	for i, n := range m.Graph.Nodes {
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: "worker", ConfigFingerprint: b193Digest(2500 + i), ToolManifestDigest: b193Digest(2600 + i)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: n.MaxModelRequests, PatchLeaf: &task.GoalDAGReviewedPatchLeafV1{Path: "synthetic.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}})
	}
	roster, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	anchor, e := roster.ScopeAnchorDigest(m)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: string(m.Graph.GoalID), ScopeRevision: m.Graph.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: now, ExpiresAt: now.Add(time.Minute), Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	for _, member := range roster.Members {
		review.Subjects = append(review.Subjects, member.Subject)
		review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: member.Subject.RunID, Path: member.PatchLeaf.Path})
	}
	rd, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	grant := contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: m.Graph.ParentScopeDigest, PrincipalDigest: b193Digest(2900), Review: review, ReviewDigest: rd, ConsentID: domain.NewID("consent"), ConsentProofDigest: b193Digest(2901), ApprovedAt: now}
	head, e := contract.ScopedPermissionGenesisHeadV1(grant)
	if e != nil {
		t.Fatal(e)
	}
	key, e := grant.ScopeKey()
	if e != nil {
		t.Fatal(e)
	}
	// Synthetic ledger physical pin facts only; this storage lane does not
	// create, read or authenticate an actual scoped permission ledger.
	ledgerPin := task.GoalDAGParentScopedPermissionPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ScopeKey: key, GrantDigest: head.Hash}
	for _, step := range []struct {
		k  string
		ev task.GoalDAGParentScopedPermissionEvidenceV1
	}{
		{task.GoalDAGParentNativeRosterDeclaredV1, task.GoalDAGParentScopedPermissionEvidenceV1{Selection: &task.GoalDAGParentNativeSelectionV1{Roster: roster, ScopedPermission: true, CohortBirthRequired: required}}},
		{task.GoalDAGParentScopedPermissionIssueV1, task.GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &grant}},
		{task.GoalDAGParentScopedPermissionBindV1, task.GoalDAGParentScopedPermissionEvidenceV1{Pin: &ledgerPin, Head: &head}},
	} {
		q, e := task.AdvanceGoalDAGParentScopedPermissionV1(p, b193View(t, p).HeadDigest, step.k, step.ev, time.Now().UTC())
		if e != nil {
			t.Fatal(step.k, e)
		}
		p = b193Commit(t, pin, p, q)
	}
	for i, n := range m.Graph.Nodes {
		if i > 0 && !allClaims {
			break
		}
		p = b193Commit(t, pin, p, b193Candidate(t, p, task.GoalDAGParentCapacityClaimV1, n.TaskID, nil))
	}
	return path, pin, p
}
func b279Proof(t *testing.T, p task.Task) task.GoalDAGParentNativeCohortBirthV1 {
	t.Helper()
	v := b193View(t, p)
	s := v.NativeScope
	m := p.GoalDAGParentAuthority.Mandate
	pin, e := task.GoalDAGNativeScopedPermissionPinDigestV1(*s.Pin, *s.Grant)
	if e != nil {
		t.Fatal(e)
	}
	b := task.GoalDAGParentNativeCohortBirthV1{Version: 1, PriorParentSequence: v.Sequence, PriorParentRevision: p.Revision, PriorParentHead: v.HeadDigest, RosterDigest: s.Selection.Roster.Digest, ScopeGrantDigest: s.Pin.GrantDigest, ScopePinDigest: pin}
	for i, member := range s.Selection.Roster.Members {
		var claim task.GoalDAGParentCapacityEventV1
		for _, ce := range p.GoalDAGParentAuthority.Events {
			if ce.Kind == task.GoalDAGParentCapacityClaimV1 && ce.TaskID == task.ID(member.Subject.TaskID) {
				claim = ce
				break
			}
		}
		if claim.Sequence == 0 {
			continue
		}
		coord, e := member.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		sel, e := canonicaljson.Fingerprint("yifold.goal-dag.native-selected-claim.v1", struct {
			Mode                                                                                                     task.GoalDAGNativeSelectedModeV1
			ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
		}{task.GoalDAGNativeScopedOnlyV1, m.MandateDigest, v.HeadDigest, claim.ClaimDigest, claim.EventHash, m.GraphDigest, claim.NodeDigest, b.RosterDigest, coord, b.ScopeGrantDigest, ""})
		if e != nil {
			t.Fatal(e)
		}
		d := func(j int) string { return b193Digest(9300 + i*100 + j) }
		b.Children = append(b.Children, task.GoalDAGNativeCohortChildBirthV1{TaskID: claim.TaskID, AttachedRevision: member.Subject.TaskRevision, AttachedTaskDigest: d(1), AttachedBindingDigest: d(2), ClaimSequence: claim.Sequence, ClaimEventHash: claim.EventHash, ClaimDigest: claim.ClaimDigest, SelectionDigest: sel, NativeCoordinateDigest: coord, PhysicalScopeDigest: member.PhysicalScopeDigest, WorkflowID: task.GoalDAGClaimWorkflowIDV1(claim.ClaimDigest), WorkflowCreatedHash: d(3), WorkflowStartedHash: d(4), RunID: member.Subject.RunID, CreationEventID: member.CreationEventID, SessionID: member.Subject.SessionID, RunCreatedHash: d(5), RunStartedHash: d(6), PermissionRouteDigest: d(7)})
	}
	b.Digest, e = b.ExpectedDigest()
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func b279Read(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func b279Candidate(t *testing.T, p task.Task, proof task.GoalDAGParentNativeCohortBirthV1) task.Task {
	t.Helper()
	q, e := task.AdvanceGoalDAGParentScopedPermissionV1(p, b193View(t, p).HeadDigest, task.GoalDAGParentNativeCohortBirthConfirmedV1, task.GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	return q
}
func TestNativeCohortBirthStorageB279ExactOnce(t *testing.T) {
	path, pin, p := b279Stored(t, true, true)
	prior := b193View(t, p)
	if prior.NativeScope == nil || prior.NativeScope.OwedBirthSlots != 1 || prior.NativeScope.Birth != nil || prior.Sequence != 5 {
		t.Fatal("original flags and claims", prior)
	}
	proof := b279Proof(t, p)
	next := b279Candidate(t, p, proof)
	committed := b193Commit(t, pin, p, next)
	v := b193View(t, committed)
	if v.Sequence != prior.Sequence+1 || committed.Revision != p.Revision+1 || !reflect.DeepEqual(v.NativeScope.Birth, &proof) || v.NativeScope.OwedBirthSlots != 0 || v.NativeScope.CapacityFreeSlots != prior.NativeScope.CapacityFreeSlots || !reflect.DeepEqual(v.Claims, prior.Claims) || !reflect.DeepEqual(v.NativeScope.Snapshot, prior.NativeScope.Snapshot) {
		t.Fatal("birth persisted beyond exact factual event")
	}
	before := b279Read(t, path)
	got, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, committed.ID, committed.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(got, committed) {
		t.Fatal("exact cold row", e)
	}
	if _, e = CommitGoalDAGParentCapacityV1(t.Context(), pin, p, next); e == nil {
		t.Fatal("repeated original birth CAS")
	}
	if _, e = task.AdvanceGoalDAGParentScopedPermissionV1(committed, v.HeadDigest, task.GoalDAGParentNativeCohortBirthConfirmedV1, task.GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, time.Now().UTC()); e == nil {
		t.Fatal("second birth")
	}
	if !bytes.Equal(before, b279Read(t, path)) {
		t.Fatal("retry or cold read changed DB")
	}
}
func TestNativeCohortBirthStorageB279LostAck(t *testing.T) {
	path, pin, p := b279Stored(t, true, true)
	next := b279Candidate(t, p, b279Proof(t, p))
	lost := errors.New("synthetic lost parent birth acknowledgment")
	r, e := commitGoalDAGParentCapacityObservedV1(t.Context(), pin, p, next, func() error { return lost })
	if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || !errors.Is(e, lost) || r.Confirmed || r.Current.ID != "" || r.AttemptedRevision != next.Revision || r.AttemptedHead != b193View(t, next).HeadDigest {
		t.Fatal("lost birth receipt promoted", e)
	}
	before := b279Read(t, path)
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, r.AttemptedHead)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("unknown birth facts absent", e)
	}
	if _, e = CommitGoalDAGParentCapacityV1(t.Context(), pin, p, next); e == nil {
		t.Fatal("unknown birth replay")
	}
	if !bytes.Equal(before, b279Read(t, path)) {
		t.Fatal("unknown retry changed physical row")
	}
}
func TestNativeCohortBirthStorageB279NoRetrofitOrPartial(t *testing.T) {
	for _, tc := range []struct {
		name      string
		flag, all bool
	}{{"legacy_no_flag", false, true}, {"explicit_partial", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			path, pin, p := b279Stored(t, tc.flag, tc.all)
			v := b193View(t, p)
			if v.NativeScope.Selection.CohortBirthRequired != tc.flag || v.NativeScope.Birth != nil {
				t.Fatal("unexpected original selection")
			}
			proof := b279Proof(t, p)
			before := b279Read(t, path)
			if _, e := task.AdvanceGoalDAGParentScopedPermissionV1(p, v.HeadDigest, task.GoalDAGParentNativeCohortBirthConfirmedV1, task.GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}, time.Now().UTC()); e == nil {
				t.Fatal("invalid factual birth allowed")
			}
			// Bypass candidate constructor in test only; actual storage must still
			// reject a rehashed invalid row; no raw DB write or caller permit.
			next := p
			authority := *p.GoalDAGParentAuthority
			next.GoalDAGParentAuthority = &authority
			authority.Events = append([]task.GoalDAGParentCapacityEventV1(nil), authority.Events...)
			at := time.Now().UTC()
			tail := task.GoalDAGParentCapacityEventV1{Sequence: v.Sequence + 1, PreviousHash: v.HeadDigest, Kind: task.GoalDAGParentNativeCohortBirthConfirmedV1, TaskID: p.ID, NodeDigest: authority.Mandate.GraphDigest, At: at, NativeScope: &task.GoalDAGParentScopedPermissionEvidenceV1{Birth: &proof}}
			var e error
			tail.EventHash, e = canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", tail)
			if e != nil {
				t.Fatal(e)
			}
			authority.Events = append(authority.Events, tail)
			next.Revision++
			next.UpdatedAt = at
			if _, e = CommitGoalDAGParentCapacityV1(t.Context(), pin, p, next); e == nil {
				t.Fatal("storage accepted invalid rehashed birth")
			}
			if !bytes.Equal(before, b279Read(t, path)) {
				t.Fatal("invalid birth mutated parent")
			}
		})
	}
}
