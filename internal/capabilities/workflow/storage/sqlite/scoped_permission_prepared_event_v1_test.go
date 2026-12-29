//go:build darwin || linux

package sqlite

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func preparedScopedDigestV1(i int) string { return fmt.Sprintf("sha256:%064x", i) }
func preparedScopedCandidateV1(t *testing.T, g contract.ScopedPermissionGrantV1, h contract.ScopedPermissionHeadV1, c *contract.ScopedPermissionConsumptionV1, r *contract.ScopedPermissionRevocationV1, at time.Time) contract.ScopedPermissionLedgerEventV1 {
	t.Helper()
	ev, e := contract.NewScopedPermissionLedgerEventV1(g, h, at, c, r)
	if e != nil {
		t.Fatal(e)
	}
	return ev
}
func preparedScopedParentStepV1(t *testing.T, p task.Task, k string, e task.GoalDAGParentScopedPermissionEvidenceV1) task.Task {
	t.Helper()
	v, err := task.ReadGoalDAGParentCapacityV1(p)
	if err != nil {
		t.Fatal(err)
	}
	q, err := task.AdvanceGoalDAGParentScopedPermissionV1(p, v.HeadDigest, k, e, time.Now().UTC())
	if err != nil || task.ValidateGoalDAGParentCapacityTransitionV1(p, q, false) != nil {
		t.Fatal(k, err)
	}
	return q
}

// Pure parent original candidate replay and actual native B169 SQLite; no
// claim dispatch, authenticated App owner or physical effect is inferred.
func preparedScopedParentV1(t *testing.T) (task.Task, string, contract.ScopedPermissionGrantV1, ScopedPermissionLedgerPinV1, contract.ScopedPermissionHeadV1, contract.ScopedPermissionConsumptionV1, contract.ScopedPermissionRevocationV1) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	p, e := task.New(preparedScopedDigestV1(1), task.Definition{Goal: "Synthetic prepared parent", Criteria: []contract.AcceptanceCriterion{{ID: "a", Statement: "A", Required: true, Checks: []string{"a-check"}}, {ID: "b", Statement: "B", Required: true, Checks: []string{"b-check"}}}}, now.Add(-time.Second))
	if e != nil {
		t.Fatal(e)
	}
	pd, e := task.GoalDAGChildTaskDigestV1(p)
	if e != nil {
		t.Fatal(e)
	}
	graph := task.GoalDAGPlanV1{Version: 1, GoalID: p.ID, GoalRevision: p.Revision, ParentScopeDigest: preparedScopedDigestV1(10), ParentTaskDigest: pd, AcceptanceDigest: p.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 8}
	for j, key := range []string{"a", "b"} {
		id := task.ID(domain.NewID("task"))
		graph.Nodes = append(graph.Nodes, task.GoalDAGNodeV1{TaskID: id, GoalCriterionID: key, ChildCriterionID: "child", Plan: task.ReviewAnchor{TaskRevision: 1, DefinitionRevision: 2, Digest: preparedScopedDigestV1(100 + j)}, Definition: task.GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(id), Revision: 2, Artifact: contract.Ref{SHA256: preparedScopedDigestV1(200 + j), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: preparedScopedDigestV1(300 + j), StateScopeHash: preparedScopedDigestV1(400 + j), PhysicalScopeDigest: preparedScopedDigestV1(500 + j), ConfigFingerprint: preparedScopedDigestV1(600 + j), TaskDigest: preparedScopedDigestV1(700 + j), MaxModelRequests: 4, DependsOn: []task.ID{}})
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(graph, "synthetic_operator", preparedScopedDigestV1(99), now, now.Add(time.Minute))
	if e != nil {
		t.Fatal(e)
	}
	p, e = task.ActivateGoalDAGParentCapacityV1(p, m, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	var members []task.GoalDAGParentNativeMemberV1
	for j, n := range m.Graph.Nodes {
		nd, _ := n.Digest()
		members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: "worker", ConfigFingerprint: preparedScopedDigestV1(800 + j), ToolManifestDigest: preparedScopedDigestV1(810 + j)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: 4, PatchLeaf: &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}})
	}
	roster, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	p = preparedScopedParentStepV1(t, p, task.GoalDAGParentNativeRosterDeclaredV1, task.GoalDAGParentScopedPermissionEvidenceV1{Selection: &task.GoalDAGParentNativeSelectionV1{Roster: roster, ScopedPermission: true}})
	anchor, e := roster.ScopeAnchorDigest(m)
	if e != nil {
		t.Fatal(e)
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: string(p.ID), ScopeRevision: m.Graph.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: now, ExpiresAt: now.Add(50 * time.Second), Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	for _, w := range roster.Members {
		review.Subjects = append(review.Subjects, w.Subject)
		review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: w.Subject.RunID, Path: w.PatchLeaf.Path})
	}
	d, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: preparedScopedDigestV1(900), PrincipalDigest: preparedScopedDigestV1(901), Review: review, ReviewDigest: d, ConsentID: domain.NewID("consent"), ConsentProofDigest: preparedScopedDigestV1(902), ApprovedAt: time.Now().UTC()}
	p = preparedScopedParentStepV1(t, p, task.GoalDAGParentScopedPermissionIssueV1, task.GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &g})
	name, e := ScopedPermissionLedgerFilenameV1(g)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, name)
	pin, h, e := CreateScopedPermissionLedgerV1(t.Context(), path, g)
	if e != nil {
		t.Fatal(e)
	}
	pp := task.GoalDAGParentScopedPermissionPinV1{Device: pin.Device, Inode: pin.Inode, DirectoryDevice: pin.DirectoryDevice, DirectoryInode: pin.DirectoryInode, ScopeKey: pin.ScopeKey, GrantDigest: pin.GrantDigest}
	p = preparedScopedParentStepV1(t, p, task.GoalDAGParentScopedPermissionBindV1, task.GoalDAGParentScopedPermissionEvidenceV1{Pin: &pp, Head: &h})
	for _, n := range m.Graph.Nodes {
		v, _ := task.ReadGoalDAGParentCapacityV1(p)
		q, e := task.AdvanceGoalDAGParentCapacityV1(p, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, n.TaskID, nil, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		p = q
	}
	c := contract.ScopedPermissionConsumptionV1{Subject: review.Subjects[0], TurnID: domain.NewID("turn"), OperationID: domain.NewID("op"), AskSequence: 6, AskEventHash: preparedScopedDigestV1(910), AttemptSequence: 7, AttemptEventHash: preparedScopedDigestV1(911), OperationFingerprint: preparedScopedDigestV1(912), ArgumentsDigest: preparedScopedDigestV1(913), SourceProofDigest: preparedScopedDigestV1(914), Tool: "apply_patch", PatchPaths: []string{"fixture.txt"}, PatchBytes: 8}
	r := contract.ScopedPermissionRevocationV1{PrincipalDigest: g.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: preparedScopedDigestV1(999)}
	return p, path, g, pin, h, c, r
}
func TestScopedPermissionPreparedEventV1ParentIntentExact(t *testing.T) {
	p, path, g, pin, h, c, r := preparedScopedParentV1(t)
	for _, v := range []struct {
		c *contract.ScopedPermissionConsumptionV1
		r *contract.ScopedPermissionRevocationV1
	}{{&c, nil}, {nil, &r}} {
		expected := preparedScopedCandidateV1(t, g, h, v.c, v.r, time.Now().UTC())
		want := contract.ScopedPermissionHeadV1{Sequence: expected.Sequence, Hash: expected.EventHash}
		evidence := task.GoalDAGParentScopedPermissionEvidenceV1{Head: &want, LedgerEvent: &expected}
		p = preparedScopedParentStepV1(t, p, task.GoalDAGParentScopedPermissionIntentV1, evidence)
		receipt, e := AppendScopedPermissionLedgerPreparedV1(t.Context(), path, pin, g, h, expected)
		if e != nil || !receipt.Confirmed || receipt.Head != want || !reflect.DeepEqual(receipt.Attempted, expected) {
			t.Fatal("exact prepared receipt", e, receipt)
		}
		p = preparedScopedParentStepV1(t, p, task.GoalDAGParentScopedPermissionPublishV1, task.GoalDAGParentScopedPermissionEvidenceV1{Head: &receipt.Head, LedgerEvent: &receipt.Attempted})
		cold, e := ReadScopedPermissionLedgerV1(t.Context(), path, pin, g, want)
		if e != nil || !reflect.DeepEqual(cold.Events[len(cold.Events)-1], expected) {
			t.Fatal("cold receipt drift", e)
		}
		pv, e := task.ReadGoalDAGParentScopedPermissionV1(p)
		if e != nil || pv.Pending != nil || !reflect.DeepEqual(*pv.Snapshot, cold.Snapshot) {
			t.Fatal("parent and ledger differ", e)
		}
		if _, e = AppendScopedPermissionLedgerPreparedV1(t.Context(), path, pin, g, h, expected); e == nil {
			t.Fatal("stale expected head replay")
		}
		h = want
	}
}
func TestScopedPermissionPreparedEventV1TamperAgeAndExpiry(t *testing.T) {
	for _, kind := range []string{"tampered hash", "wrong head", "future", "too old", "expired actual", "foreign pin"} {
		t.Run(kind, func(t *testing.T) {
			lifetime := time.Minute
			if kind == "expired actual" {
				lifetime = 2 * time.Second
			}
			path, g, c, _, _ := scopedGrantFixtureV1(t, lifetime)
			if kind == "too old" {
				g.ApprovedAt = g.ApprovedAt.Add(-time.Minute)
				g.Review.IssuedAt = g.Review.IssuedAt.Add(-time.Minute)
				g.ReviewDigest, _ = g.Review.ReviewDigest()
			}
			pin, h, e := CreateScopedPermissionLedgerV1(t.Context(), path, g)
			if e != nil {
				t.Fatal(e)
			}
			at := time.Now().UTC()
			if kind == "future" {
				at = at.Add(time.Second)
			} else if kind == "too old" {
				at = at.Add(-31 * time.Second)
			}
			expected := preparedScopedCandidateV1(t, g, h, &c, nil, at)
			offered := pin
			switch kind {
			case "tampered hash":
				expected.EventHash = preparedScopedDigestV1(8888)
			case "wrong head":
				h.Hash = preparedScopedDigestV1(8889)
			case "foreign pin":
				offered.Inode++
			case "expired actual":
				time.Sleep(time.Until(g.Review.ExpiresAt) + time.Millisecond)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if rc, e := AppendScopedPermissionLedgerPreparedV1(t.Context(), path, offered, g, h, expected); e == nil || rc.Confirmed {
				t.Fatal("invalid prepared event accepted", kind)
			}
			after, e := os.ReadFile(path)
			if e != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("rejected state mutated", e)
			}
			for _, s := range []string{"-wal", "-shm", "-journal"} {
				if _, e = os.Stat(path + s); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("rejected left sidecar", e)
				}
			}
		})
	}
}
func TestScopedPermissionPreparedEventV1CompetingAndUnknown(t *testing.T) {
	path, g, c, b, _ := scopedGrantFixtureV1(t, time.Minute)
	pin, h, e := CreateScopedPermissionLedgerV1(t.Context(), path, g)
	if e != nil {
		t.Fatal(e)
	}
	a := preparedScopedCandidateV1(t, g, h, &c, nil, time.Now().UTC())
	other := preparedScopedCandidateV1(t, g, h, &b, nil, time.Now().UTC())
	var wg sync.WaitGroup
	var wins atomic.Int32
	var confirmed atomic.Int32
	for _, v := range []contract.ScopedPermissionLedgerEventV1{a, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rc, e := appendScopedPermissionLedgerPreparedWithObservationV1(t.Context(), path, pin, g, h, v, func() error { return errors.New("lost exact commit acknowledgement") })
			if errors.Is(e, ErrScopedPermissionLedgerUnconfirmedV1) && rc.Attempted.EventHash == v.EventHash {
				wins.Add(1)
			}
			if rc.Confirmed {
				confirmed.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || confirmed.Load() != 0 {
		t.Fatal("unknown competing mutation", wins.Load(), confirmed.Load())
	}
	found := 0
	for _, v := range []contract.ScopedPermissionLedgerEventV1{a, other} {
		want := contract.ScopedPermissionHeadV1{Sequence: v.Sequence, Hash: v.EventHash}
		if cold, e := ReadScopedPermissionLedgerV1(t.Context(), path, pin, g, want); e == nil && len(cold.Events) == 1 && reflect.DeepEqual(cold.Events[0], v) {
			found++
		}
		if rc, e := AppendScopedPermissionLedgerPreparedV1(t.Context(), path, pin, g, h, v); e == nil || rc.Confirmed {
			t.Fatal("unknown retried")
		}
	}
	if found != 1 {
		t.Fatal("exact committed unknown receipt not preserved", found)
	}
}
