package sqlite

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b347Declare(t *testing.T, pin GoalDAGParentCapacityPinV1, parent task.Task, p task.GoalDAGNativeWindowPolicyV2, at time.Time) task.Task {
	t.Helper()
	n, e := task.DeclareGoalDAGNativeWindowV2(parent, b193View(t, parent).HeadDigest, p, at)
	if e != nil {
		t.Fatal(e)
	}
	out, e := CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, n)
	if e != nil || !out.Confirmed {
		t.Fatal("actual original declared row", e)
	}
	return out.Current
}

func b347FourOriginal(t *testing.T) (string, GoalDAGParentCapacityPinV1, task.Task, task.GoalDAGNativeWindowPolicyV2, []task.ID) {
	t.Helper()
	now := time.Now().UTC()
	criteria := []contract.AcceptanceCriterion{}
	for _, id := range []string{"a", "b", "c", "d"} {
		criteria = append(criteria, contract.AcceptanceCriterion{ID: id, Statement: "criterion " + id, Required: true, Checks: []string{"check"}})
	}
	original, e := task.New(b193Digest(2101), task.Definition{Goal: "synthetic four-node window", Criteria: criteria}, now.Add(-3*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	digest, e := task.GoalDAGChildTaskDigestV1(original)
	if e != nil {
		t.Fatal(e)
	}
	g := task.GoalDAGPlanV1{Version: 1, GoalID: original.ID, GoalRevision: original.Revision, ParentScopeDigest: b193Digest(2102), ParentTaskDigest: digest, AcceptanceDigest: original.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 16}
	var ids []task.ID
	for range criteria {
		ids = append(ids, task.ID(domain.NewID("task")))
	}
	for i, id := range ids {
		deps := []task.ID{}
		if i == 2 {
			deps = []task.ID{ids[0]}
		}
		if i == 3 {
			deps = []task.ID{ids[1]}
		}
		g.Nodes = append(g.Nodes, task.GoalDAGNodeV1{TaskID: id, GoalCriterionID: criteria[i].ID, ChildCriterionID: "child", Plan: task.ReviewAnchor{TaskRevision: 1, DefinitionRevision: 2, Digest: b193Digest(2200 + i)}, Definition: task.GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(id), Revision: 2, Artifact: contract.Ref{SHA256: b193Digest(2300 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: b193Digest(2400 + i), StateScopeHash: b193Digest(2500 + i), PhysicalScopeDigest: b193Digest(2600 + i), ConfigFingerprint: b193Digest(2700 + i), TaskDigest: b193Digest(2800 + i), MaxModelRequests: 4, DependsOn: deps})
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b193Digest(2900), now.Add(-2*time.Second), now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	parent, e := task.ActivateGoalDAGParentCapacityV1(original, m, now.Add(-time.Second))
	if e != nil {
		t.Fatal(e)
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	dir = filepath.Join(dir, "private")
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "tasks.db")
	store, e := Open(t.Context(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Create(t.Context(), original); e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := ObserveGoalDAGParentCapacityPinV1(path, info)
	if runtime.GOOS == "windows" {
		if e == nil {
			t.Fatal("unsupported native parent pin")
		}
		t.Skip("existing Windows unsupported")
	}
	if e != nil {
		t.Fatal(e)
	}
	parent = b193Commit(t, pin, original, parent)
	var members []task.GoalDAGParentNativeMemberV1
	for i, node := range m.Graph.Nodes {
		nd, e := node.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for j, role := range []string{"worker", "reviewer"} {
			var leaf *task.GoalDAGReviewedPatchLeafV1
			if j == 0 {
				leaf = &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			}
			members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: node.WorkspaceHash, TaskID: string(node.TaskID), TaskRevision: node.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: b193Digest(3000 + i*2 + j), ToolManifestDigest: b193Digest(3100 + i*2 + j)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: node.PhysicalScopeDigest, ReviewedPlanDigest: node.Plan.Digest, MaxModelRequests: 2, PatchLeaf: leaf})
		}
	}
	p, e := task.NewGoalDAGNativeWindowPolicyV2(m, b193Digest(3200), m.Principal, time.Now().UTC(), now.Add(20*time.Minute), 4, 30, members)
	if e != nil {
		t.Fatal(e)
	}
	return path, pin, parent, p, ids
}

func b347Candidate(t *testing.T, parent task.Task, at time.Time) (task.Task, task.GoalDAGNativeWindowInitialSelectionV2) {
	t.Helper()
	head := b193View(t, parent).HeadDigest
	selection, e := task.PreviewGoalDAGNativeWindowInitialSelectionV2(parent, head, at)
	if e != nil {
		t.Fatal(e)
	}
	next, e := task.SelectGoalDAGNativeWindowInitialV2(parent, head, selection, at)
	if e != nil {
		t.Fatal(e)
	}
	return next, selection
}

func TestB347ActualNativeFirstSelectionCAS(t *testing.T) {
	path, pin, parent, p, ids := b347FourOriginal(t)
	declared := b347Declare(t, pin, parent, p, time.Now().UTC())
	next, s := b347Candidate(t, declared, time.Now().UTC())
	roots := []task.ID{ids[0], ids[1]}
	slices.Sort(roots)
	if len(s.Nodes) != 2 || s.Nodes[0].TaskID != roots[0] || s.Nodes[1].TaskID != roots[1] || s.OwedEvents != 5 {
		t.Fatal("current deterministic native roots")
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, fn := range []func() error{
		func() error { _, e := CommitGoalDAGParentCapacityV1(t.Context(), pin, declared, next); return e },
		func() error {
			_, e := CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, declared, next)
			return e
		},
	} {
		if e = fn(); e == nil {
			t.Fatal("old CAS accepted selected mode")
		}
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("old denial changed row")
	}
	out, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, next)
	if e != nil || !out.Confirmed || !reflect.DeepEqual(out.Current, next) {
		t.Fatal("actual exact native ready selection CAS", e)
	}
	v := b193View(t, next)
	if v.Sequence != 2 || v.WindowSelectionV2 == nil || v.WindowSelectionV2.Digest != s.Digest || v.ActiveSlots != 0 || v.ClaimedModelRequests != 0 || len(v.Claims) != 0 || v.NativeScope != nil || v.SharedOutput != nil || !v.ReviewOnly || out.AttemptedHead != v.HeadDigest || out.AttemptedRevision != next.Revision {
		t.Fatal("selection charged physical work")
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("exact cold selected original", e)
	}
	persisted, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, next); e == nil {
		t.Fatal("duplicate replay")
	}
	if _, e = task.PreviewGoalDAGNativeWindowInitialSelectionV2(cold, v.HeadDigest, time.Now().UTC()); e == nil {
		t.Fatal("refill without claim")
	}
	if _, e = task.AdvanceGoalDAGParentCapacityV1(cold, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, ids[0], nil, time.Now().UTC()); e == nil {
		t.Fatal("old root claim")
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(after, persisted) {
		t.Fatal("denial mutated selected original")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + s); !os.IsNotExist(e) {
			t.Fatal("selection left sidecar")
		}
	}
	entries, e := os.ReadDir(filepath.Dir(path))
	if e != nil || len(entries) != 1 || entries[0].Name() != "tasks.db" {
		t.Fatal("new ledger/child file created")
	}
	t.Logf("real parent native seq2; two roots, owed %d, physical occupancy %d, charged model requests %d; C/D absent", s.OwedEvents, v.ActiveSlots, v.ClaimedModelRequests)
}

func TestB347OneSlotAndCommitUnknown(t *testing.T) {
	path, pin, parent, p, ids := b341Stored(t)
	declared := b347Declare(t, pin, parent, p, time.Now().UTC())
	next, s := b347Candidate(t, declared, time.Now().UTC())
	if len(s.Nodes) != 1 || s.Nodes[0].TaskID != ids[0] || s.OwedEvents != 3 {
		t.Fatal("cap1 original root")
	}
	out, e := commitGoalDAGNativeWindowInitialSelectionObservedV2(t.Context(), pin, declared, next, func() error { return errors.New("synthetic lost ack") })
	if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
		t.Fatal("actual lost acknowledgment", e)
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("actual committed selection unavailable", e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, next); e == nil {
		t.Fatal("unknown replay")
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("unknown replay changed bytes")
	}
}

func TestB347SelectionPolicyExpiryAndEventFreshness(t *testing.T) {
	for _, post := range []bool{false, true} {
		name := "expired before transaction"
		if post {
			name = "expired after commit"
		}
		t.Run(name, func(t *testing.T) {
			path, pin, parent, p, _ := b341Stored(t)
			p.ExpiresAt = time.Now().UTC().Add(6 * time.Second)
			p.Digest, _ = p.ExpectedDigest()
			declared := b347Declare(t, pin, parent, p, time.Now().UTC())
			next, _ := b347Candidate(t, declared, time.Now().UTC())
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			cross := func() {
				if d := time.Until(p.ExpiresAt); d > 0 {
					time.Sleep(d + 20*time.Millisecond)
				}
			}
			if !post {
				cross()
				out, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, next)
				after, re := os.ReadFile(path)
				if e == nil || out.Confirmed || out.AttemptedRevision != 0 || re != nil || !bytes.Equal(before, after) {
					t.Fatal("expired selection admitted")
				}
				return
			}
			called := false
			out, e := commitGoalDAGNativeWindowInitialSelectionObservedV2(t.Context(), pin, declared, next, func() error {
				called = true
				if !time.Now().Before(p.ExpiresAt) {
					return errors.New("fixture too late")
				}
				cross()
				return nil
			})
			if !called || time.Now().Before(p.ExpiresAt) || !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
				t.Fatal("expired postcommit selection confirmed", e)
			}
			cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
			if e != nil || !reflect.DeepEqual(cold, next) {
				t.Fatal("historical selection unavailable", e)
			}
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, next); e == nil {
				t.Fatal("expired replay")
			}
			if a, e := os.ReadFile(path); e != nil || !bytes.Equal(a, b) {
				t.Fatal("expired replay modified original")
			}
		})
	}
	t.Run("fresh selection after elapsed original review age", func(t *testing.T) {
		path, pin, parent, p, _ := b341StoredReviewAge(t, task.GoalDAGParentCapacityMaxActivationDelayV1-12*time.Second)
		declared := b347Declare(t, pin, parent, p, p.ApprovedAt.Add(time.Second))
		oldAt := p.ApprovedAt.Add(2 * time.Second)
		stale, _ := b347Candidate(t, declared, oldAt)
		before, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if d := time.Until(oldAt.Add(task.GoalDAGParentCapacityMaxActivationDelayV1)); d > 0 {
			time.Sleep(d + 20*time.Millisecond)
		}
		if !time.Now().Before(p.ExpiresAt) || time.Now().Sub(p.ApprovedAt) <= task.GoalDAGParentCapacityMaxActivationDelayV1 {
			t.Fatal("fixture did not cross original review age")
		}
		if out, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, stale); e == nil || out.Confirmed {
			t.Fatal("stale actual selection event accepted")
		}
		if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
			t.Fatal("stale selection changed original")
		}
		fresh, _ := b347Candidate(t, declared, time.Now().UTC())
		out, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, fresh)
		if e != nil || !out.Confirmed || !reflect.DeepEqual(out.Current, fresh) {
			t.Fatal("still-active persisted policy cannot select fresh root window", e)
		}
	})
}
