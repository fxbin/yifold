//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type b381Fixture struct {
	f       goalDAGPreviewFixtureV1
	a       *goalDAGParentActivationV1
	genesis goalDAGParentActivationResultV1
	current task.Task
}

func b381New(t *testing.T, kind string) b381Fixture {
	t.Helper()
	f := goalDAGWorkerPreviewFixtureV1(t, 4)
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID}
	f.items[3].DependsOn = []TaskID{f.items[1].TaskID}
	for j := range f.items {
		i := &f.items[j]
		if e := os.Chmod(i.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
		total := uint64(j + 4)
		split := TaskStageModelBudgetsV1{Worker: total - 1, Review: 1}
		p, e := f.svc.PreviewTaskPlanWithStageModelBudgets(t.Context(), i.Scope, i.TaskID, i.Plan.DefinitionRevision, total, WorkerCapabilityProfileFileEditOnly, 0, split)
		if e != nil {
			t.Fatal("partition preview", e)
		}
		saved, e := f.svc.SaveTaskPlanWithStageModelBudgets(t.Context(), i.Scope, i.TaskID, i.Plan.TaskRevision, i.Plan.DefinitionRevision, p.Digest, total, WorkerCapabilityProfileFileEditOnly, 0, split)
		if e != nil {
			t.Fatal("partition save", e)
		}
		i.Plan.DefinitionRevision, i.Plan.Digest = saved.Revision, p.Digest
	}
	a, g := b211Activate(t, f, 2)
	m := g.Current.GoalDAGParentAuthority.Mandate
	var members []task.GoalDAGParentNativeMemberV1
	for _, n := range m.Graph.Nodes {
		var child goalDAGObservedScopeV1
		found := false
		for k, it := range a.items {
			if it.TaskID == n.TaskID {
				child = a.children[k]
				found = true
				break
			}
		}
		if !found {
			t.Fatal("original child")
		}
		facts, e := goalDAGNativeBudgetRoleCoordinatesV1(t.Context(), child, n)
		if e != nil {
			t.Fatal("original exact roles", e)
		}
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for _, role := range []string{"worker", "reviewer"} {
			fp, manifest, cap := facts.workerConfig, facts.workerManifest, facts.workerCap
			var leaf *task.GoalDAGReviewedPatchLeafV1
			if role == "worker" {
				leaf = &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			} else {
				fp, manifest, cap = facts.reviewConfig, facts.reviewManifest, facts.reviewCap
			}
			if kind == "wrong_role" && role == "reviewer" && len(n.DependsOn) == 0 {
				fp = b211Digest(38101)
			}
			members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: fp, ToolManifestDigest: manifest}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: cap, PatchLeaf: leaf})
		}
	}
	// Explicit synthetic policy review fixture on the actual original graph;
	// no production policy-authentication route is claimed.
	now := time.Now().UTC()
	policy, e := task.NewGoalDAGNativeWindowPolicyV2(m, b211Digest(38102), m.Principal, now, now.Add(20*time.Minute), 4, 64, members)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		t.Fatal(e)
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := lease.Release(); e != nil {
			t.Fatal(e)
		}
	}()
	old := g.Current
	check := func() {
		if lease.RequireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) != nil {
			t.Fatal("original lease")
		}
	}
	check()
	next, e := task.DeclareGoalDAGNativeWindowV2(old, m.MandateDigest, policy, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	out, e := tasksqlite.CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, old, next)
	if e != nil || !out.Confirmed {
		t.Fatal("actual declaration", e)
	}
	old = out.Current
	v, e := task.ReadGoalDAGParentCapacityV1(old)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	sel, e := task.PreviewGoalDAGNativeWindowInitialSelectionV2(old, v.HeadDigest, at)
	if e != nil || len(sel.Nodes) != 2 {
		t.Fatal("actual roots selected", e)
	}
	next, e = task.SelectGoalDAGNativeWindowInitialV2(old, v.HeadDigest, sel, at)
	if e != nil {
		t.Fatal(e)
	}
	check()
	out, e = tasksqlite.CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, old, next)
	if e != nil || !out.Confirmed {
		t.Fatal("actual selected", e)
	}
	old = out.Current
	for _, n := range sel.Nodes {
		v, e = task.ReadGoalDAGParentCapacityV1(old)
		if e != nil {
			t.Fatal(e)
		}
		at = time.Now().UTC()
		c, e := task.PreviewGoalDAGNativeWindowClaimV2(old, v.HeadDigest, n.TaskID, at)
		if e != nil {
			t.Fatal(e)
		}
		next, e = task.ClaimGoalDAGNativeWindowMemberV2(old, v.HeadDigest, c, at)
		if e != nil {
			t.Fatal(e)
		}
		check()
		out, e = tasksqlite.CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, old, next)
		if e != nil || !out.Confirmed {
			t.Fatal("actual claim", e)
		}
		old = out.Current
	}
	check()
	v, e = task.ReadGoalDAGParentCapacityV1(old)
	if e != nil || v.Sequence != 4 || len(v.WindowClaimsV2) != 2 || v.ActiveSlots != 2 || v.WindowScopeIssueV2 != nil || v.NativeScope != nil {
		t.Fatal("actual original current window claims", e)
	}
	return b381Fixture{f, a, g, old}
}
func b381Budget() contract.ScopedPermissionBudgetV1 {
	return contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}
}
func (b b381Fixture) childSnapshot(t *testing.T) map[string]string {
	t.Helper()
	var scopes []TaskScope
	for _, x := range b.f.items {
		scopes = append(scopes, x.Scope)
	}
	return b198SnapshotV1(t, scopes...)
}
func (b b381Fixture) coldCurrent(t *testing.T, row task.Task) {
	t.Helper()
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(b.a.parent.scope.databasePath(b.a.parent.hash), b.a.parent.databaseFiles[0])
	if e != nil {
		t.Fatal(e)
	}
	got, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), pin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(got, row) {
		t.Fatal("exact original cold parent", e)
	}
}

func TestB381ActualOriginalWindowScopeOwner(t *testing.T) {
	b := b381New(t, "")
	children := b.childSnapshot(t)
	before := b198SnapshotV1(t, b.f.scopes()...)
	calls := 0
	var presented goalDAGNativeWindowScopeReviewV2
	i, e := b.f.svc.newGoalDAGNativeWindowScopeIntentV2(t.Context(), b.a, b.genesis, b.current, b381Budget(), 2*time.Minute, func(_ context.Context, r goalDAGNativeWindowScopeReviewV2) error {
		calls++
		if !reflect.DeepEqual(r, presented) || len(r.Roster.Members) != 4 || len(r.Review.Subjects) != 2 || r.ParentRevision != b.current.Revision {
			t.Fatal("wrong exact reviewed scope")
		}
		for _, s := range r.Review.Subjects {
			if s.Role != "worker" || s.TaskID == string(b.f.items[2].TaskID) || s.TaskID == string(b.f.items[3].TaskID) {
				t.Fatal("dependent or Reviewer permission")
			}
		}
		r.Review.PatchRoots[0].Path = "mutated"
		for j := range r.Roster.Members {
			if r.Roster.Members[j].Member.PatchLeaf != nil {
				r.Roster.Members[j].Member.PatchLeaf.Path = "mutated"
				break
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal("new original scope intent", e)
	}
	presented, e = i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	out, e := b.f.svc.issueGoalDAGNativeWindowScopeV2(t.Context(), i, presented.ChallengeID, presented.PresentationDigest, nil)
	if e != nil || !out.Complete || !out.ReviewOnly || !out.IssueConfirmed || !out.GenesisConfirmed || !out.BindConfirmed || calls != 1 {
		t.Fatal("actual original scope issue/genesis/bind", e, calls, out.Phase)
	}
	b.coldCurrent(t, out.Current)
	v, e := task.ReadGoalDAGParentCapacityV1(out.Current)
	if e != nil || v.Sequence != 6 || v.WindowScopeIssueV2 == nil || v.WindowScopeBindV2 == nil || v.NativeScope != nil || v.SharedOutput != nil || v.ActiveSlots != 2 || len(v.WindowClaimsV2) != 2 {
		t.Fatal("native factual bound view", e)
	}
	g := v.WindowScopeIssueV2.Issue.Grant
	key, e := g.ScopeKey()
	if e != nil || key != i.key || out.LedgerPin.ScopeKey != key || out.LedgerHead.Sequence != 0 {
		t.Fatal("original scope key")
	}
	read, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), i.path, out.LedgerPin, g, out.LedgerHead)
	if e != nil || len(read.Events) != 0 || read.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || !reflect.DeepEqual(read.Grant, g) {
		t.Fatal("actual zero original ledger", e)
	}
	st, e := os.Lstat(i.path)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("actual ledger physical pin")
	}
	if !reflect.DeepEqual(children, b.childSnapshot(t)) {
		t.Fatal("child source changed")
	}
	after := b198SnapshotV1(t, b.f.scopes()...)
	db := b.a.parent.scope.databasePath(b.a.parent.hash)
	dir := filepath.Dir(db)
	for _, k := range []string{db, dir, i.path} {
		delete(before, k)
		delete(after, k)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("unreviewed non-parent effect")
	}
	if _, e = b.f.svc.issueGoalDAGNativeWindowScopeV2(t.Context(), i, presented.ChallengeID, presented.PresentationDigest, nil); e == nil || calls != 1 {
		t.Fatal("original scope replay")
	}
	t.Log("actual original B206 activated parent with A/B roots and C/D dependent; exact synthetic scope callback once, original B169 zero ledger, native seq6; no child or provider")
}

func TestB381NativeWindowScopeDenialsNoMutation(t *testing.T) {
	for _, kind := range []string{"wrong_challenge", "wrong_digest", "copy", "denied", "callback_internal_mutation", "wrong_role", "leaf_drift", "preexisting_scope", "preexisting_shared"} {
		t.Run(kind, func(t *testing.T) {
			b := b381New(t, kind)
			calls := 0
			var i *goalDAGNativeWindowScopeIntentV2
			var e error
			if kind == "preexisting_scope" || kind == "preexisting_shared" {
				name, e := goalDAGParentSelectionSlotV1(b.a, kind == "preexisting_scope")
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(filepath.Join(filepath.Dir(b.a.parent.scope.databasePath(b.a.parent.hash)), name), []byte("synthetic prior slot"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			i, e = b.f.svc.newGoalDAGNativeWindowScopeIntentV2(t.Context(), b.a, b.genesis, b.current, b381Budget(), 2*time.Minute, func(_ context.Context, r goalDAGNativeWindowScopeReviewV2) error {
				calls++
				if kind == "denied" {
					return errors.New("synthetic denied")
				}
				if kind == "callback_internal_mutation" {
					i.review.Principal = "tampered"
					i.review.PresentationDigest, _ = i.review.digestV2()
				}
				return nil
			})
			if kind == "wrong_role" || kind == "preexisting_scope" || kind == "preexisting_shared" {
				if e == nil || i != nil || calls != 0 || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
					t.Fatal("preflight fail open", e)
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			r, e := i.presentation()
			if e != nil {
				t.Fatal(e)
			}
			if kind == "leaf_drift" {
				if e = os.WriteFile(filepath.Join(b.f.items[0].Scope.Workspace, "fixture.txt"), []byte("synthetic drift"), 0600); e != nil {
					t.Fatal(e)
				}
				before = b198SnapshotV1(t, b.f.scopes()...)
			}
			use := i
			challenge, digest := r.ChallengeID, r.PresentationDigest
			if kind == "wrong_challenge" {
				challenge = "wrong"
			}
			if kind == "wrong_digest" {
				digest = "wrong"
			}
			if kind == "copy" {
				// A detached value has the same reviewed fields but not the
				// original self identity. Do not copy atomic.Bool's noCopy field.
				use = &goalDAGNativeWindowScopeIntentV2{self: i.self, activation: i.activation, genesis: i.genesis, prior: i.prior, parentPin: i.parentPin, review: i.review, auth: i.auth, deadline: i.deadline, path: i.path, sharedName: i.sharedName, key: i.key, leaves: i.leaves}
			}
			out, e := b.f.svc.issueGoalDAGNativeWindowScopeV2(t.Context(), use, challenge, digest, nil)
			want := 0
			if kind == "denied" || kind == "callback_internal_mutation" {
				want = 1
			}
			if e == nil || out.Complete || out.IssueConfirmed || out.GenesisConfirmed || out.BindConfirmed || calls != want || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("denial changed original", kind, e, calls)
			}
			if want == 1 {
				if _, e = b.f.svc.issueGoalDAGNativeWindowScopeV2(t.Context(), i, r.ChallengeID, r.PresentationDigest, nil); e == nil || calls != 1 {
					t.Fatal("denied scope replay")
				}
			}
		})
	}
}
func TestB381NativeWindowScopeCheckpointStopNoAdoption(t *testing.T) {
	for _, stop := range []string{goalDAGWindowAfterIssueV2, goalDAGWindowAfterGenesisV2, goalDAGWindowAfterBindV2} {
		t.Run(stop, func(t *testing.T) {
			b := b381New(t, "")
			children := b.childSnapshot(t)
			calls := 0
			i, e := b.f.svc.newGoalDAGNativeWindowScopeIntentV2(t.Context(), b.a, b.genesis, b.current, b381Budget(), 2*time.Minute, func(context.Context, goalDAGNativeWindowScopeReviewV2) error { calls++; return nil })
			if e != nil {
				t.Fatal(e)
			}
			r, e := i.presentation()
			if e != nil {
				t.Fatal(e)
			}
			out, e := b.f.svc.issueGoalDAGNativeWindowScopeV2(t.Context(), i, r.ChallengeID, r.PresentationDigest, func(phase string) error {
				if phase == stop {
					return errors.New("synthetic stop after confirmed stage")
				}
				return nil
			})
			if e == nil || out.Complete || !out.IssueConfirmed || calls != 1 || out.Phase != stop {
				t.Fatal("stop not held", e, out.Phase)
			}
			b.coldCurrent(t, out.Current)
			v, e := task.ReadGoalDAGParentCapacityV1(out.Current)
			if e != nil {
				t.Fatal(e)
			}
			if stop == goalDAGWindowAfterIssueV2 {
				if v.Sequence != 5 || out.GenesisConfirmed || out.BindConfirmed {
					t.Fatal("issue stop advanced")
				}
				if _, e = os.Lstat(i.path); !os.IsNotExist(e) {
					t.Fatal("unexpected ledger after issue stop")
				}
			} else {
				if !out.GenesisConfirmed || v.Sequence != 5 && stop == goalDAGWindowAfterGenesisV2 || v.Sequence != 6 && stop == goalDAGWindowAfterBindV2 || out.BindConfirmed != (stop == goalDAGWindowAfterBindV2) {
					t.Fatal("wrong retained stage")
				}
				g := v.WindowScopeIssueV2.Issue.Grant
				read, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), i.path, out.LedgerPin, g, out.LedgerHead)
				if e != nil || len(read.Events) != 0 || read.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) {
					t.Fatal("original ledger0 not retained", e)
				}
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.issueGoalDAGNativeWindowScopeV2(t.Context(), i, r.ChallengeID, r.PresentationDigest, nil); e == nil || calls != 1 {
				t.Fatal("stop replay")
			}
			if fresh, e := b.f.svc.newGoalDAGNativeWindowScopeIntentV2(t.Context(), b.a, b.genesis, out.Current, b381Budget(), 2*time.Minute, func(context.Context, goalDAGNativeWindowScopeReviewV2) error { calls++; return nil }); e == nil || fresh != nil || calls != 1 {
				t.Fatal("cold/partial adoption")
			}
			if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) || !reflect.DeepEqual(children, b.childSnapshot(t)) {
				t.Fatal("stop/replay mutated original/children")
			}
		})
	}
}
