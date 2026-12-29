//go:build darwin || linux

package app

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

func dagPrepareFixtureV1(t *testing.T) (goalDAGPreviewFixtureV1, GoalDAGPreviewV1, goalDAGGrantRecordV1) {
	t.Helper()
	f := goalDAGPreviewFixture(t, 2)
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	d := goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
	g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d)
	if e != nil {
		t.Fatal(e)
	}
	return f, p, g
}

func dagPrepareColdTaskV1(t *testing.T, item GoalDAGPreviewItemV1) task.Task {
	t.Helper()
	sc, hash, e := item.Scope.resolve()
	if e != nil {
		t.Fatal(e)
	}
	got, a, e := tasksqlite.ReadColdTask(t.Context(), sc.databasePath(hash), item.TaskID)
	if e != nil || len(a) != 0 {
		t.Fatal("original task cold", e)
	}
	return got
}

func TestGoalDAGRootPreparationV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	parentBefore := goalDAGSnapshotV1(t, f.parent)
	// Claim and prepare both original children, never create a Workflow or Run.
	for _, item := range f.items {
		sc, hash, e := item.Scope.resolve()
		if e != nil {
			t.Fatal(e)
		}
		db := workflowDBPath(sc.StateDir, hash)
		runDB := filepath.Join(sc.StateDir, "workspaces", safeWorkspaceDir(hash), "runs.db")
		if _, e = os.Lstat(runDB); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("fixture unexpectedly has Run DB", e)
		}
		before, e := os.ReadFile(db)
		if e != nil {
			t.Fatal(e)
		}
		got, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
		if e != nil {
			t.Fatal(e)
		}
		if !got.Prepared || got.Task.ID != item.TaskID || got.Task.Revision != item.Plan.TaskRevision+1 || got.Task.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || got.Task.WorkflowBinding.Attached {
			t.Fatal("wrong original preparation")
		}
		actual := dagPrepareColdTaskV1(t, item)
		if actual.WorkflowBinding.GoalDAGClaim.ClaimDigest != got.ClaimDigest || actual.WorkflowBinding.WorkflowID != task.GoalDAGClaimWorkflowIDV1(got.ClaimDigest) {
			t.Fatal("binding not exact")
		}
		after, e := os.ReadFile(db)
		if e != nil || !bytes.Equal(before, after) {
			t.Fatal("Workflow database changed", e)
		}
		if _, e = os.Lstat(runDB); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("preparation created Run DB", e)
		}
		if _, e = f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
			t.Fatal("duplicate prepared again")
		}
		cold, e := f.svc.readGoalDAGRootPreparationV1(t.Context(), f.parent, p.Plan, g.GrantDigest, got.ClaimDigest, item)
		if e != nil || !cold.Prepared || cold.ClaimDigest != got.ClaimDigest {
			t.Fatal("cold exact original", e)
		}
	}
	// Parent task remains same exact row although its private ledger now contains claims.
	parent, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	path := parent.databasePath(hash)
	before, ok := parentBefore[path]
	after := goalDAGSnapshotV1(t, f.parent)[path]
	if !ok || before != after {
		t.Fatal("parent task database changed")
	}
}

func TestGoalDAGRootPreparationHoldV1(t *testing.T) {
	for _, mode := range []string{"already_claimed", "bad_grant", "parent_drift", "child_drift", "legacy", "expired"} {
		t.Run(mode, func(t *testing.T) {
			f, p, g := dagPrepareFixtureV1(t)
			item := f.items[0]
			digest := g.GrantDigest
			switch mode {
			case "already_claimed":
				claim, e := f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
				if e != nil {
					t.Fatal(e)
				}
				cold, e := f.svc.readGoalDAGRootPreparationV1(t.Context(), f.parent, p.Plan, g.GrantDigest, claim.ClaimDigest, item)
				if e != nil || cold.Prepared || !cold.ClaimRecorded {
					t.Fatal("crash status did not preserve HOLD", e)
				}
			case "bad_grant":
				digest = "sha256:" + strings.Repeat("8", 64)
			case "parent_drift":
				if _, e := f.svc.PauseTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision); e != nil {
					t.Fatal(e)
				}
			case "child_drift":
				if _, e := f.svc.PauseTask(t.Context(), item.Scope, item.TaskID, item.Plan.TaskRevision); e != nil {
					t.Fatal(e)
				}
			case "legacy":
				_, control, _, e := goalContinuationScopeV1(f.parent)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				defer base.Close()
				name := goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, item.GoalCriterionID)
				if e = writeResidentReceipt(base, name, []byte("legacy unknown")); e != nil {
					t.Fatal(e)
				}
			case "expired":
				// Replace only the synthetic grant with a valid but historically expired record.
				// The wrapper must not infer fresh authorization from its canonical shape.
				d := g.Decision
				d.AcceptedAt = d.AcceptedAt.Add(-2 * time.Hour)
				d.ExpiresAt = d.AcceptedAt.Add(time.Hour)
				expired, e := newGoalDAGGrantV1(p.Plan, d)
				if e != nil {
					t.Fatal(e)
				}
				_, control, _, e := goalContinuationScopeV1(f.parent)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				defer base.Close()
				name, _ := goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
				if e = base.Remove(name); e != nil {
					t.Fatal(e)
				}
				raw, e := canonicaljson.Marshal(expired)
				if e != nil {
					t.Fatal(e)
				}
				if e = writeResidentReceipt(base, name, raw); e != nil {
					t.Fatal(e)
				}
				digest = expired.GrantDigest
			}
			if _, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, digest, item); e == nil {
				t.Fatal("HOLD launched preparation")
			}
			if got := dagPrepareColdTaskV1(t, item); got.WorkflowBinding != nil {
				t.Fatal("HOLD mutated original child")
			}
		})
	}
}

func TestGoalDAGRootPreparationConcurrentV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for e := range results {
		if e == nil {
			success++
		}
	}
	if success > 1 {
		t.Fatal("two prepare winners")
	}
	actual := dagPrepareColdTaskV1(t, item)
	if success == 1 && (actual.WorkflowBinding == nil || actual.Revision != item.Plan.TaskRevision+1) {
		t.Fatal("winner missing exact original row")
	}
	if success == 0 && actual.WorkflowBinding != nil {
		t.Fatal("uncertain duplicate result unexpectedly prepared")
	}
	if _, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
		t.Fatal("claim replayed")
	}
	_, control, _, e := goalContinuationScopeV1(f.parent)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	name := goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, item.GoalCriterionID)
	if _, e = base.Lstat(name); errors.Is(e, os.ErrNotExist) {
		t.Fatal("claim not retained")
	}
}

func TestGoalDAGRootPreparationColdStatusV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	got, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	before := goalDAGSnapshotV1(t, f.parent, item.Scope)
	cold, e := f.svc.readGoalDAGRootPreparationV1(t.Context(), f.parent, p.Plan, g.GrantDigest, got.ClaimDigest, item)
	if e != nil || !cold.Prepared || !cold.ParentCurrent || !cold.GrantActive {
		t.Fatal("current original preparation not observable", e)
	}
	if _, e = f.svc.readGoalDAGRootPreparationV1(t.Context(), f.parent, p.Plan, g.GrantDigest, "sha256:"+strings.Repeat("7", 64), item); e == nil {
		t.Fatal("foreign claim status accepted")
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, item.Scope)) {
		t.Fatal("read-only status modified scope")
	}
	if _, e = f.svc.PauseTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision); e != nil {
		t.Fatal(e)
	}
	before = goalDAGSnapshotV1(t, f.parent, item.Scope)
	cold, e = f.svc.readGoalDAGRootPreparationV1(t.Context(), f.parent, p.Plan, g.GrantDigest, got.ClaimDigest, item)
	if e != nil || !cold.Prepared || cold.ParentCurrent || cold.Task.Revision != got.Task.Revision {
		t.Fatal("historical preparation not separated from parent current", e)
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, item.Scope)) {
		t.Fatal("historical cold status modified scope")
	}
}

func TestGoalDAGRootPreparationExpiredColdV1(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	d := goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(4 * time.Second)}
	g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d)
	if e != nil {
		t.Fatal(e)
	}
	item := f.items[0]
	got, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	time.Sleep(time.Until(d.ExpiresAt) + 20*time.Millisecond)
	before := goalDAGSnapshotV1(t, f.parent, item.Scope)
	cold, e := f.svc.readGoalDAGRootPreparationV1(t.Context(), f.parent, p.Plan, g.GrantDigest, got.ClaimDigest, item)
	if e != nil || !cold.Prepared || cold.GrantActive || !cold.ParentCurrent {
		t.Fatal("expired grant erroneously current", e)
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, item.Scope)) {
		t.Fatal("expired cold status modified scope")
	}
	if _, e = f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[1]); e == nil {
		t.Fatal("expired grant prepared another original task")
	}
	if other := dagPrepareColdTaskV1(t, f.items[1]); other.WorkflowBinding != nil {
		t.Fatal("expired grant changed other task")
	}
}

func TestGoalDAGRootPreparationUnknownSchemaV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	sc, hash, e := item.Scope.resolve()
	if e != nil {
		t.Fatal(e)
	}
	path := sc.databasePath(hash)
	unrelated, e := f.svc.CreateTask(t.Context(), item.Scope, TaskDefinition{Goal: "Unrelated synthetic task", Criteria: []contract.AcceptanceCriterion{{ID: "other", Statement: "Other fixture", Required: true, Checks: []string{"check"}}}})
	if e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", "file:"+path+"?mode=rw")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.ExecContext(t.Context(), `CREATE TRIGGER unexpected_dag_trigger AFTER UPDATE ON tasks BEGIN UPDATE tasks SET body=CAST('tainted' AS BLOB) WHERE id<>NEW.id; END`); e != nil {
		_ = db.Close()
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	result, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e == nil || !result.ClaimRecorded {
		t.Fatal("unknown schema was not blocked after consuming claim", e)
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("unknown trigger mutated original DB", e)
	}
	original := dagPrepareColdTaskV1(t, item)
	if original.WorkflowBinding != nil {
		t.Fatal("claim-only failure bound child")
	}
	other, a, e := tasksqlite.ReadColdTask(t.Context(), path, unrelated.ID)
	if e != nil || len(a) != 0 || other.Revision != unrelated.Revision || other.Definition.Goal != unrelated.Definition.Goal {
		t.Fatal("unrelated row affected", e)
	}
	// Repeating the wrapper cannot redeem the consumed receipt.
	if _, e = f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
		t.Fatal("unknown schema claim replay")
	}
}

func TestGoalDAGRootPreparationPinnedMissingReplacementV1(t *testing.T) {
	for _, mode := range []string{"missing", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			f, p, _ := dagPrepareFixtureV1(t)
			item := f.items[0]
			parent, e := observeGoalDAGScopeV1(f.parent)
			if e != nil {
				t.Fatal(e)
			}
			if e = parent.pinDatabases(false); e != nil {
				t.Fatal(e)
			}
			node, ok := goalDAGFindNodeV1(p.Plan, item.TaskID)
			if !ok {
				t.Fatal("node absent")
			}
			child, e := goalDAGPreparationObserveChildV1(item.Scope, parent, node)
			if e != nil {
				t.Fatal(e)
			}
			lock, e := acquireWorkspaceLock(child.scope.StateDir, child.hash)
			if e != nil {
				t.Fatal(e)
			}
			defer lock.Release()
			path := child.scope.databasePath(child.hash)
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			backup := path + ".synthetic-original"
			if e = os.Rename(path, backup); e != nil {
				t.Fatal(e)
			}
			if mode == "replacement" {
				if e = os.WriteFile(path, before, 0600); e != nil {
					t.Fatal(e)
				}
			}
			db, e := openGoalDAGPreparationChildV1(t.Context(), child)
			if e == nil {
				_ = db.Close()
				t.Fatal("missing/replaced pinned database accepted")
			}
			after, e := os.ReadFile(backup)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("original database changed", e)
			}
			if mode == "missing" {
				if _, e = os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("missing database recreated", e)
				}
			} else {
				after, e = os.ReadFile(path)
				if e != nil || !bytes.Equal(before, after) {
					t.Fatal("replacement database changed", e)
				}
			}
		})
	}
}

func TestGoalDAGLiveWitnessIdenticalReplacementV1(t *testing.T) {
	for _, mode := range []string{"claim", "grant", "child_db", "parent_db"} {
		t.Run(mode, func(t *testing.T) {
			f, p, g := dagPrepareFixtureV1(t)
			item := f.items[0]
			attempt, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
			if e != nil {
				t.Fatal(e)
			}
			if attempt.Witness == nil || attempt.Record.ClaimDigest != attempt.Witness.record.ClaimDigest {
				t.Fatal("missing live witness")
			}
			if mode == "claim" || mode == "grant" {
				_, control, _, err := goalContinuationScopeV1(f.parent)
				if err != nil {
					t.Fatal(err)
				}
				base, err := control.OpenRuntimeHostControlBase(false)
				if err != nil {
					t.Fatal(err)
				}
				defer base.Close()
				name := goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, item.GoalCriterionID)
				pin := attempt.Witness.claimPin
				if mode == "grant" {
					name, _ = goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
					pin = attempt.Witness.grantPin
				}
				backup := name + ".synthetic-original"
				if e = base.Rename(name, backup); e != nil {
					t.Fatal(e)
				}
				if e = writeResidentReceipt(base, name, pin.Raw); e != nil {
					t.Fatal(e)
				}
				fresh, e := base.Lstat(name)
				if e != nil || os.SameFile(pin.Info, fresh) {
					t.Fatal("fixture did not replace inode", e)
				}
				if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, attempt.Witness); e == nil {
					t.Fatal("identical-byte receipt replacement accepted")
				}
				// Restoring original inode never revives consumed in-memory witness.
				if e = base.Remove(name); e != nil {
					t.Fatal(e)
				}
				if e = base.Rename(backup, name); e != nil {
					t.Fatal(e)
				}
			} else {
				scope := attempt.Witness.child
				if mode == "parent_db" {
					scope = attempt.Witness.parent
				}
				path := scope.scope.databasePath(scope.hash)
				backup := path + ".synthetic-original"
				raw, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path, backup); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
				fresh, e := os.Lstat(path)
				if e != nil || os.SameFile(scope.databaseFiles[0], fresh) {
					t.Fatal("fixture did not replace DB inode", e)
				}
				if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, attempt.Witness); e == nil {
					t.Fatal("identical-byte DB replacement accepted")
				}
				if e = os.Remove(path); e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(backup, path); e != nil {
					t.Fatal(e)
				}
			}
			if attempt.Witness.phase.Load() != goalDAGLiveFailedV1 {
				t.Fatal("failed witness not consumed")
			}
			if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, attempt.Witness); e == nil {
				t.Fatal("failed witness revived after restoration")
			}
			if current := dagPrepareColdTaskV1(t, item); current.WorkflowBinding != nil {
				t.Fatal("replacement changed original child")
			}
		})
	}
}

func TestGoalDAGLiveWitnessSingleUseV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	attempt, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	w := attempt.Witness
	// An independently constructed/copy-shaped pointer has no self identity.
	fake := &goalDAGLiveWitnessV1{self: w, parent: w.parent, child: w.child, record: w.record, grant: w.grant, baseInfo: w.baseInfo, grantPin: w.grantPin, claimPin: w.claimPin}
	fake.phase.Store(goalDAGLiveReservedV1)
	if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, fake); e == nil {
		t.Fatal("copied witness authorized")
	}
	if w.phase.Load() != goalDAGLiveReservedV1 {
		t.Fatal("fake consumed actual witness")
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, w)
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	wins := 0
	for e := range results {
		if e == nil {
			wins++
		}
	}
	if wins != 1 || w.phase.Load() != goalDAGLivePreparedV1 {
		t.Fatal("live preparation was not exactly once", wins, w.phase.Load())
	}
	got := dagPrepareColdTaskV1(t, item)
	td, e := canonicaljson.Fingerprint("yifold.goal-dag.prepared-task.v1", got)
	if e != nil {
		t.Fatal(e)
	}
	bd, e := canonicaljson.Fingerprint("yifold.goal-dag.claim-binding.v1", got.WorkflowBinding)
	if e != nil {
		t.Fatal(e)
	}
	if w.preparedTaskDigest != td || w.preparedBindingDigest != bd || w.preparedRevision != got.Revision || w.preparedWorkflowID != got.WorkflowBinding.WorkflowID {
		t.Fatal("wrong prepared live anchors")
	}
	if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, w); e == nil {
		t.Fatal("prepared witness reused")
	}
	if _, e = f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
		t.Fatal("new witness after consumed receipt")
	}
}

func TestGoalDAGLiveWitnessWrongSelectionV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	attempt, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, f.items[1], attempt.Witness); e == nil {
		t.Fatal("foreign node consumed wrong claim")
	}
	if attempt.Witness.phase.Load() != goalDAGLiveFailedV1 {
		t.Fatal("wrong selection did not consume witness")
	}
	if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, attempt.Witness); e == nil {
		t.Fatal("failed witness reused with corrected selection")
	}
	for _, n := range f.items {
		if current := dagPrepareColdTaskV1(t, n); current.WorkflowBinding != nil {
			t.Fatal("wrong selection changed task")
		}
	}
}
