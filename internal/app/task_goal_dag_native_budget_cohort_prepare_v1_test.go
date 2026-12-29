//go:build darwin || linux

package app

import (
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
)

func b250Child(t *testing.T, b *b243Fixture, id task.ID) (task.Task, goalDAGObservedScopeV1) {
	t.Helper()
	for j, it := range b.a.items {
		if it.TaskID == id {
			c := b.a.children[j]
			row, a, e := tasksqlite.ReadColdTask(t.Context(), c.scope.databasePath(c.hash), id)
			if e != nil || len(a) != 0 {
				t.Fatal("actual original child", e)
			}
			return row, c
		}
	}
	t.Fatal("missing child", id)
	return task.Task{}, goalDAGObservedScopeV1{}
}
func b250NoRuns(t *testing.T, b *b243Fixture) {
	t.Helper()
	for _, c := range b.a.children {
		if e := goalDAGAttachmentChildHistoryClearV1(t.Context(), c); e != nil {
			t.Fatal("Workflow history changed", e)
		}
		if e := goalDAGAttachmentNoJournalV1(c); e != nil {
			t.Fatal("native Journal created", e)
		}
	}
	sources, e := b.owner.budget.sources(t.Context())
	if b.owner.budget.held.Load() {
		if e == nil {
			t.Fatal("held owner exposed live sources")
		}
		// The original child files were independently checked above; the
		// caller also compares the actual unchanged genesis ledger bytes.
		return
	}
	if e != nil || len(sources) != 4 {
		t.Fatal("original participants", e)
	}
	for _, src := range sources {
		if src.State != workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1 || len(src.Events) != 0 {
			t.Fatal("unexpected original participant Run")
		}
	}
}
func TestNativeBudgetChildPrepareB250ActualTwo(t *testing.T) {
	b := b243New(t, "", 30*time.Minute)
	original := map[task.ID]task.Task{}
	for _, it := range b.f.items {
		original[it.TaskID], _ = b250Child(t, b, it.TaskID)
	}
	snap := b.children(t)
	pins := map[string]os.FileInfo{}
	for _, child := range b.a.children {
		path := child.scope.databasePath(child.hash)
		for _, p := range []string{path, filepath.Dir(path)} {
			info, e := os.Lstat(p)
			if e != nil {
				t.Fatal(e)
			}
			pins[p] = info
		}
	}
	ledger := b225Read(t, b.owner.budget.identity.LedgerPath)
	var parentAfterClaims task.Task
	out, e := b.f.svc.claimAndPrepareGoalDAGParentNativeBudgetCohortObservedV1(t.Context(), b.owner, func() error {
		row, v := b.parent(t)
		if v.Sequence != 5 || v.ActiveSlots != 2 || v.SharedOutput.Head.Sequence != 0 {
			t.Fatal("complete original claims before preparation", v)
		}
		parentAfterClaims = row
		for id, old := range original {
			now, _ := b250Child(t, b, id)
			if !reflect.DeepEqual(now, old) {
				t.Fatal("child changed before complete claims")
			}
		}
		return nil
	}, func(id task.ID, j int) error {
		row, v := b.parent(t)
		child, _ := b250Child(t, b, id)
		if v.Sequence != 5 || !reflect.DeepEqual(row, parentAfterClaims) || child.WorkflowBinding == nil || child.WorkflowBinding.Attached {
			t.Fatal("parent moved or child not actually prepared", j)
		}
		return nil
	})
	row, v := b.parent(t)
	if e != nil || !out.ReviewOnly || !out.ClaimsConfirmed || !out.Prepared || len(out.Children) != 2 || out.ParentHead != v.HeadDigest || out.ParentRevision != row.Revision || !reflect.DeepEqual(row, parentAfterClaims) || !reflect.DeepEqual(ledger, b225Read(t, b.owner.budget.identity.LedgerPath)) {
		t.Fatal("complete actual preparation", out, e)
	}
	for _, r := range out.Children {
		current, child := b250Child(t, b, r.TaskID)
		old := original[r.TaskID]
		binding := current.WorkflowBinding
		if !r.StorageConfirmed || binding == nil || binding.Attached || binding.PlanMode != task.GoalDAGNativeSelectedClaimBindingModeV1 || current.Revision != old.Revision+1 || r.AttemptedRevision != current.Revision || current.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 {
			t.Fatal("selected schema9 receipt", r, current)
		}
		a := binding.GoalDAGClaim.NativeParent
		var worker, reviewer task.GoalDAGParentNativeMemberV1
		for _, m := range b.roster.Members {
			if m.Subject.TaskID == string(r.TaskID) {
				if m.Subject.Role == contract.SharedModelOutputWorkerV1 {
					worker = m
				} else {
					reviewer = m
				}
			}
		}
		if a == nil || a.SelectedMode != task.GoalDAGNativeSharedOutputOnlyV1 || a.SharedOutputMandateDigest != b.owner.budget.mandate.Digest || a.ScopedGrantDigest != "" || a.RosterDigest != b.roster.Digest || a.Worker.RunID != worker.Subject.RunID || a.Worker.CreationEventID != worker.CreationEventID || a.Worker.SessionID != worker.Subject.SessionID || a.Worker.ConfigFingerprint != worker.Subject.ConfigFingerprint || a.Worker.ToolManifestDigest != worker.Subject.ToolManifestDigest || a.Worker.MaxModelRequests != worker.MaxModelRequests || reviewer.Subject.RunID == a.Worker.RunID || reviewer.MaxModelRequests == 0 {
			t.Fatal("original exact selected coordinates", a)
		}
		expected, e := task.NewGoalDAGNativeClaimBindingV1(row, v.HeadDigest, old, a.Worker, &b.roster, a.PreparedAt)
		td, te := task.GoalDAGPreparedTaskDigestV1(current)
		bd, be := task.GoalDAGPreparedBindingDigestV1(*binding)
		if e != nil || te != nil || be != nil || !reflect.DeepEqual(expected, *binding) || td != r.PreparedTaskDigest || bd != r.PreparedBindingDigest {
			t.Fatal("actual exact cold binding", e, te, be)
		}
		delete(snap, child.scope.databasePath(child.hash))
		delete(snap, filepath.Dir(child.scope.databasePath(child.hash)))
	}
	after := b.children(t)
	for _, child := range b.a.children {
		delete(after, child.scope.databasePath(child.hash))
		delete(after, filepath.Dir(child.scope.databasePath(child.hash)))
	}
	for p, before := range pins {
		now, e := os.Lstat(p)
		if e != nil || !os.SameFile(before, now) || before.Mode() != now.Mode() {
			t.Fatal("original Task DB/directory physical identity changed", e)
		}
	}
	if !reflect.DeepEqual(snap, after) {
		for p, x := range after {
			if old, ok := snap[p]; !ok || old != x {
				t.Errorf("other original state changed: %s", filepath.Base(p))
			}
		}
		for p := range snap {
			if _, ok := after[p]; !ok {
				t.Errorf("other original state removed: %s", filepath.Base(p))
			}
		}
		t.Fatal("only original Task DB bytes and its containing directory timestamp may change")
	}
	b250NoRuns(t, b)
	if _, e = b.f.svc.claimAndPrepareGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner); e == nil {
		t.Fatal("original preparation repeated")
	}
}
func TestNativeBudgetChildPrepareB250PartialUnknown(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(string(rune('0'+n)), func(t *testing.T) {
			b := b243New(t, "", 30*time.Minute)
			ledger := b225Read(t, b.owner.budget.identity.LedgerPath)
			out, e := b.f.svc.claimAndPrepareGoalDAGParentNativeBudgetCohortObservedV1(t.Context(), b.owner, nil, func(_ task.ID, j int) error {
				if j == n {
					return errors.New("synthetic lost child acknowledgment")
				}
				return nil
			})
			row, v := b.parent(t)
			if e == nil || out.Prepared || !out.ClaimsConfirmed || len(out.Children) != n || !b.owner.budget.held.Load() || v.Sequence != 5 || !reflect.DeepEqual(ledger, b225Read(t, b.owner.budget.identity.LedgerPath)) {
				t.Fatal("partial known prefix lost or duplicated", out, e)
			}
			actual := 0
			for _, it := range b.f.items {
				c, _ := b250Child(t, b, it.TaskID)
				if c.WorkflowBinding != nil {
					actual++
					if c.WorkflowBinding.Attached {
						t.Fatal("unknown prepared child attached")
					}
				}
			}
			if actual != n {
				t.Fatal("wrong actual prepared prefix", actual)
			}
			b250NoRuns(t, b)
			before := b.children(t)
			if _, e = b.f.svc.claimAndPrepareGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner); e == nil {
				t.Fatal("unknown retry")
			}
			got, _ := b.parent(t)
			if !reflect.DeepEqual(row, got) || !reflect.DeepEqual(before, b.children(t)) {
				t.Fatal("unknown retry mutated original state")
			}
		})
	}
}
func TestNativeBudgetChildPrepareB250AfterClaimsDrift(t *testing.T) {
	for _, name := range []string{"missing_ledger", "opposite_scope", "child_lock"} {
		t.Run(name, func(t *testing.T) {
			b := b243New(t, "", 30*time.Minute)
			original := map[task.ID]task.Task{}
			for _, it := range b.f.items {
				original[it.TaskID], _ = b250Child(t, b, it.TaskID)
			}
			out, e := b.f.svc.claimAndPrepareGoalDAGParentNativeBudgetCohortObservedV1(t.Context(), b.owner, func() error {
				switch name {
				case "missing_ledger":
					return os.Remove(b.owner.budget.identity.LedgerPath)
				case "opposite_scope":
					_ = b225CreateOppositeScope(t, &b217Fixture{a: b.a, genesis: b.genesis, roster: b.roster})
				case "child_lock":
					c := b.a.children[0]
					p := workspaceLockPath(c.scope.StateDir, c.hash)
					if e := os.Rename(p, p+".old-fixture"); e != nil {
						return e
					}
					return os.WriteFile(p, nil, 0600)
				}
				return nil
			}, nil)
			row, v := b.parent(t)
			if e == nil || out.Prepared || !out.ClaimsConfirmed || len(out.Children) != 0 || !b.owner.budget.held.Load() || v.Sequence != 5 {
				t.Fatal("drift allowed child CAS", out, e)
			}
			for id, old := range original {
				got, _ := b250Child(t, b, id)
				if !reflect.DeepEqual(got, old) {
					t.Fatal("drift changed original child")
				}
			}
			if _, e = b.f.svc.claimAndPrepareGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner); e == nil {
				t.Fatal("drift retry")
			}
			got, _ := b.parent(t)
			if !reflect.DeepEqual(row, got) {
				t.Fatal("drift retry changed parent")
			}
		})
	}
}
