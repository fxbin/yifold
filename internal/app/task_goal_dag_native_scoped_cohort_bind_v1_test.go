//go:build darwin || linux

package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalDAGNativeScopedCohortBindB272ExistingLockNotRecreated(t *testing.T) {
	for _, mode := range []string{"same", "missing", "replaced", "directory replaced"} {
		t.Run(mode, func(t *testing.T) {
			b, c, id, pins := b259OriginalSelectedChild(t)
			lease, e := acquireGoalDAGNativeSelectedWorkflowLockV1(t.Context(), c, id, pins)
			if e != nil {
				t.Fatal(e)
			}
			knowDir, knowFile, path := lease.dirInfo, lease.fileInfo, lease.path
			if e = lease.Release(); e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "missing":
				if e = os.Remove(path); e != nil {
					t.Fatal(e)
				}
			case "replaced":
				if e = os.Rename(path, path+".old"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, nil, 0600); e != nil {
					t.Fatal(e)
				}
			case "directory replaced":
				d := filepath.Dir(path)
				if e = os.Rename(d, d+".old"); e != nil {
					t.Fatal(e)
				}
				if e = os.Mkdir(d, 0700); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, nil, 0600); e != nil {
					t.Fatal(e)
				}
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			again, e := reacquireGoalDAGNativeSelectedWorkflowLockV1(t.Context(), c, id, pins, knowDir, knowFile)
			if mode == "same" {
				if e != nil || again == nil || again.Require(t.Context()) != nil || !os.SameFile(again.fileInfo, knowFile) {
					t.Fatal("exact original existing lease", e)
				}
				if e = again.Release(); e != nil {
					t.Fatal(e)
				}
			} else {
				if again != nil {
					again.Release()
				}
				if e == nil {
					t.Fatal("lost original inode adopted")
				}
			}
			if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("existing-only lock changed source state")
			}
		})
	}
}
func b272Chain(t *testing.T, b b219Fixture, out goalDAGScopedNativeBindingV1, wantBound int) {
	t.Helper()
	v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e != nil || v.Sequence != 5 || len(v.Claims) != 2 || v.NativeScope == nil || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 {
		t.Fatal("original parent not exact or unexpected birth", e)
	}
	if !out.Attachment.AllAttached || len(out.Attachment.Children) != 2 {
		t.Fatal("all original attached proof")
	}
	for j, m := range b.roster.Members {
		row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		if row.WorkflowBinding == nil || !row.WorkflowBinding.Attached || row.Revision != m.Subject.TaskRevision || goalDAGAttachmentNoJournalV1(c) != nil {
			t.Fatal("original attachment or Journal unexpected")
		}
		id := workflow.ID(row.WorkflowBinding.WorkflowID)
		path := workflowDBPath(c.scope.StateDir, c.hash)
		info, e := os.Lstat(path)
		if e != nil {
			t.Fatal(e)
		}
		head := workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: out.Attachment.Children[j].AttemptedCreatedEventHash}
		if j < wantBound {
			if len(out.Children) <= j || !out.Children[j].BindingConfirmed || out.Children[j].TaskID != row.ID || out.Children[j].WorkflowID != id || out.Children[j].AttemptedStartedEventHash == "" {
				t.Fatal("missing exact bound receipt")
			}
			head = workflowsqlite.ColdWorkflowHeadV1{Sequence: 2, EventHash: out.Children[j].AttemptedStartedEventHash}
		}
		chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, c.hash, id, &head)
		if e != nil || uint64(len(chain.Events)) != head.Sequence || chain.Snapshot == nil || chain.Snapshot.LastSeq != head.Sequence || chain.Snapshot.GoalDAGClaimIntent == nil || !chain.Snapshot.GoalDAGClaimIntent.HasNativeSelectedClaimV1() || chain.Snapshot.GoalDAGClaimIntent.WorkerRunID != m.Subject.RunID || chain.Snapshot.GoalDAGClaimIntent.WorkerCreationEventID != m.CreationEventID {
			t.Fatal("cold original bound/remainder exact", e)
		}
	}
}
func TestGoalDAGNativeScopedCohortBindB272TwoOriginalBound(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("provider forbidden") }
	var beforeBinding map[string]string
	out, e := b.f.svc.claimPrepareAttachBindNativeScopedCohortObservedV1(t.Context(), o, func() error {
		beforeBinding = b198SnapshotV1(t, b.f.scopes()...)
		return nil
	}, nil)
	if e != nil || !out.ReviewOnly || !out.AllBound || len(out.Children) != 2 || o.held.Load() {
		t.Fatalf("actual two bound %+v %v", out, e)
	}
	b272Chain(t, b, out, 2)
	afterBinding := b198SnapshotV1(t, b.f.scopes()...)
	for _, m := range b.roster.Members {
		_, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		wp := workflowDBPath(c.scope.StateDir, c.hash)
		for _, path := range []string{wp, filepath.Dir(wp)} {
			delete(beforeBinding, path)
			delete(afterBinding, path)
		}
	}
	if !reflect.DeepEqual(beforeBinding, afterBinding) {
		t.Fatal("binding changed original Task/parent/lock or other files")
	}
	if trap.Load() != 0 || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("unexpected provider or ledger change")
	}
	frozen := b198SnapshotV1(t, b.f.scopes()...)
	if _, e = b.f.svc.claimPrepareAttachBindNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(frozen, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("bound owner replay")
	}
}
func TestGoalDAGNativeScopedCohortBindB272PartialHold(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	hold := errors.New("synthetic original seq2 unknown")
	out, e := b.f.svc.claimPrepareAttachBindNativeScopedCohortObservedV1(t.Context(), o, nil, func(id task.ID, j int) error {
		if j != 1 || id != task.ID(b.roster.Members[0].Subject.TaskID) {
			t.Fatal("incorrect original binding")
		}
		return hold
	})
	if e == nil || !errors.Is(e, hold) || !o.held.Load() || out.AllBound || len(out.Children) != 1 {
		t.Fatalf("exact durable prefix not held %+v %v", out, e)
	}
	b272Chain(t, b, out, 1)
	frozen := b198SnapshotV1(t, b.f.scopes()...)
	if _, e = b.f.svc.claimPrepareAttachBindNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(frozen, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("partial owner replay")
	}
}
func TestGoalDAGNativeScopedCohortBindB272RemovedSiblingLock(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	path := ""
	out, e := b.f.svc.claimPrepareAttachBindNativeScopedCohortObservedV1(t.Context(), o, func() error {
		row, c := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
		path = workflowInstanceLockPath(c.scope.StateDir, c.hash, workflow.ID(row.WorkflowBinding.WorkflowID))
		return os.Remove(path)
	}, nil)
	_, missing := os.Lstat(path)
	if e == nil || !o.held.Load() || out.AllBound || len(out.Children) != 0 || !errors.Is(missing, os.ErrNotExist) {
		t.Fatal("missing sibling lock was recreated or spent seq2", e)
	}
	b272Chain(t, b, out, 0)
}
