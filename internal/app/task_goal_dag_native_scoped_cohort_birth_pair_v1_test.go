//go:build darwin || linux

package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b287OriginalJournal(t *testing.T, b b219Fixture, j int) string {
	t.Helper()
	_, c := b232Child(t, b, task.ID(b.roster.Members[j].Subject.TaskID))
	return goalDAGWorkerJournalPathV1(c)
}
func b287AssertBorn(t *testing.T, b b219Fixture, o *goalDAGParentScopedOwnerV1, out goalDAGScopedBirthPairResultV1, j int) {
	t.Helper()
	x := out.Children[j]
	m := b.roster.Members[j]
	f := out.Artifacts.Draft.Children[j]
	row, c := b232Child(t, b, x.TaskID)
	if !x.Initialized || !x.Confirmed || row.ID != task.ID(m.Subject.TaskID) || row.Revision != m.Subject.TaskRevision || x.RunID != domain.RunID(m.Subject.RunID) || row.WorkflowBinding == nil || !row.WorkflowBinding.Attached || x.Attempted[0].EventID != m.CreationEventID || x.Attempted[0].RunID != x.RunID || x.Attempted[0].OccurredAt.Before(f.Events[0].OccurredAt) {
		t.Fatal("original native facts")
	}
	path := goalDAGWorkerJournalPathV1(c)
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil {
		t.Fatal(e)
	}
	actual, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: pin, Directory: dir}, x.Attempted, f.Route)
	if e != nil || !reflect.DeepEqual(actual, x.Attempted) {
		t.Fatal("cold original pair", e)
	}
	proj, e := domain.Replay(actual[:])
	if e != nil || proj.LastSeq != 2 || proj.State != domain.RunRunning || proj.CurrentTurn != nil || proj.PendingOperation != nil || proj.PendingApproval != nil || contract.ValidateFrozenRunConfig(actual[:], f.ConfigJSON) != nil {
		t.Fatal("not exact no-model birth", e)
	}
	wf := workflowDBPath(c.scope.StateDir, c.hash)
	wfpin, e := os.Lstat(wf)
	if e != nil {
		t.Fatal(e)
	}
	binding := out.Artifacts.Draft.Binding.Children[j]
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), wf, wfpin, c.hash, workflow.ID(row.WorkflowBinding.WorkflowID), &workflowsqlite.ColdWorkflowHeadV1{Sequence: 2, EventHash: binding.AttemptedStartedEventHash})
	if e != nil || len(chain.Events) != 2 {
		t.Fatal("original bound only", e)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e != nil || v.Sequence != 5 || v.NativeScope == nil || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("unexpected parent birth or ledger", e)
	}
}
func TestGoalDAGNativeScopedBirthPairB287Actual(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("no model") }
	var beforePair map[string]string
	var beforeDirs [2]os.FileInfo
	out, e := b.f.svc.claimPrepareAttachBindBirthNativeScopedCohortObservedV1(t.Context(), o, func(stage string, _ task.ID) error {
		if stage == "before_all_pairs" {
			beforePair = b198SnapshotV1(t, b.f.scopes()...)
			for j := 0; j < 2; j++ {
				var e error
				beforeDirs[j], e = os.Lstat(filepath.Dir(b287OriginalJournal(t, b, j)))
				if e != nil {
					return e
				}
			}
		}
		return nil
	})
	if e != nil || !out.ReviewOnly || !out.AllPairsBorn || len(out.Children) != 2 || o.held.Load() || !out.Artifacts.Complete {
		t.Fatalf("original birth complete=%v count=%d: %v", out.AllPairsBorn, len(out.Children), e)
	}
	for j := 0; j < 2; j++ {
		b287AssertBorn(t, b, o, out, j)
	}
	afterPair := b198SnapshotV1(t, b.f.scopes()...)
	for j := 0; j < 2; j++ {
		delete(afterPair, b287OriginalJournal(t, b, j))
		// Exclusive creation necessarily changes metadata of the two original
		// containing directories. All other files/dirs, and these exact dir
		// identities and modes, must still be unchanged.
		dir := filepath.Dir(b287OriginalJournal(t, b, j))
		afterDir, e := os.Lstat(dir)
		if e != nil || beforeDirs[j] == nil || !os.SameFile(beforeDirs[j], afterDir) || beforeDirs[j].Mode() != afterDir.Mode() {
			t.Fatal("original directory changed", e)
		}
		delete(beforePair, dir)
		delete(afterPair, dir)

	}
	if beforePair == nil || !reflect.DeepEqual(beforePair, afterPair) {
		t.Fatal("non-Journal state changed during native birth")
	}
	before := b198SnapshotV1(t, b.f.scopes()...)
	if _, e = b.f.svc.claimPrepareAttachBindBirthNativeScopedCohortV1(t.Context(), o); e == nil || trap.Load() != 0 || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("replay or external call")
	}
}
func TestGoalDAGNativeScopedBirthPairB287UnknownRetained(t *testing.T) {
	for _, stage := range []string{"after_init", "after_pair"} {
		t.Run(stage, func(t *testing.T) {
			b := b219New(t)
			o, _ := b264BirthOwner(t, b)
			out, e := b.f.svc.claimPrepareAttachBindBirthNativeScopedCohortObservedV1(t.Context(), o, func(s string, id task.ID) error {
				if s == stage {
					return errors.New("synthetic stop")
				}
				return nil
			})
			if e == nil || !errors.Is(e, errGoalDAGScopedBirthPairHoldV1) || out.AllPairsBorn || !o.held.Load() || len(out.Children) != 1 || !out.Children[0].Initialized {
				t.Fatalf("unknown not retained: %+v %v", out.Children, e)
			}
			path := b287OriginalJournal(t, b, 0)
			pin, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			dir, e := os.Lstat(filepath.Dir(path))
			if e != nil {
				t.Fatal(e)
			}
			if stage == "after_init" {
				if out.Children[0].Confirmed || journalsqlite.RequireColdEmptyGoalDAGNativeSelectedBirthJournalV1(t.Context(), path, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: pin, Directory: dir}) != nil {
					t.Fatal("original empty Journal not retained")
				}
			} else {
				b287AssertBorn(t, b, o, out, 0)
			}
			if _, e = os.Lstat(b287OriginalJournal(t, b, 1)); !os.IsNotExist(e) {
				t.Fatal("unexpected sibling birth", e)
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.claimPrepareAttachBindBirthNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("unknown replay")
			}
		})
	}
}
func TestGoalDAGNativeScopedBirthPairB287AllAbsence(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	second := b287OriginalJournal(t, b, 1)
	out, e := b.f.svc.claimPrepareAttachBindBirthNativeScopedCohortObservedV1(t.Context(), o, func(stage string, _ task.ID) error {
		if stage == "before_all_pairs" {
			return os.WriteFile(second+"-journal", []byte("synthetic foreign"), 0600)
		}
		return nil
	})
	if e == nil || out.AllPairsBorn || !o.held.Load() || len(out.Children) != 0 || !out.Artifacts.Complete {
		t.Fatal("ambiguous sibling allowed", e)
	}
	if _, e = os.Lstat(b287OriginalJournal(t, b, 0)); !os.IsNotExist(e) {
		t.Fatal("first child started before whole absence")
	}
	if v, e := os.ReadFile(second + "-journal"); e != nil || string(v) != "synthetic foreign" {
		t.Fatal("foreign sidecar touched")
	}
}

func TestGoalDAGNativeScopedBirthPairB287SiblingDrift(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	sibling := b287OriginalJournal(t, b, 1)
	out, e := b.f.svc.claimPrepareAttachBindBirthNativeScopedCohortObservedV1(t.Context(), o, func(stage string, _ task.ID) error {
		if stage == "after_pair" {
			return os.WriteFile(sibling+"-wal", nil, 0600)
		}
		return nil
	})
	if e == nil || out.AllPairsBorn || !o.held.Load() || len(out.Children) != 1 || !out.Children[0].Confirmed {
		t.Fatal("foreign sibling after one committed pair", e)
	}
	b287AssertBorn(t, b, o, out, 0)
	if _, e = os.Lstat(sibling); !os.IsNotExist(e) {
		t.Fatal("unexpected second Journal")
	}
	if st, e := os.Lstat(sibling + "-wal"); e != nil || st.Size() != 0 {
		t.Fatal("foreign sibling sidecar touched", e)
	}
}
