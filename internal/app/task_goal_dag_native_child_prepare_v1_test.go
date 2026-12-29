//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestGoalDAGNativeChildPrepareB216StaticOriginal(t *testing.T) {
	for _, partition := range []bool{false, true} {
		name := "legacy stage cap"
		if partition {
			name = "reviewed partition"
		}
		t.Run(name, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			if partition {
				item := &f.items[0]
				caps := TaskStageModelBudgetsV1{Worker: 2, Review: 2}
				p, e := f.svc.PreviewTaskPlanWithStageModelBudgets(t.Context(), item.Scope, item.TaskID, item.Plan.DefinitionRevision, 4, WorkerCapabilityProfileFileEditOnly, 0, caps)
				if e != nil {
					t.Fatal(e)
				}
				saved, e := f.svc.SaveTaskPlanWithStageModelBudgets(t.Context(), item.Scope, item.TaskID, item.Plan.TaskRevision, item.Plan.DefinitionRevision, p.Digest, 4, WorkerCapabilityProfileFileEditOnly, 0, caps)
				if e != nil {
					t.Fatal(e)
				}
				item.Plan = TaskPlanReviewAnchor{TaskRevision: item.Plan.TaskRevision, DefinitionRevision: saved.Revision, Digest: p.Digest}
			}
			a, g := b211Activate(t, f, 2)
			trap := atomic.Int32{}
			f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("provider forbidden") }
			calls := 0
			i, r := b211Intent(t, f, a, g, g.Current, f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
			original, assign, e := tasksqlite.ReadColdTask(t.Context(), i.child.scope.databasePath(i.child.hash), i.item.TaskID)
			if e != nil || len(assign) != 0 {
				t.Fatal(e)
			}
			fp, cap, e := goalDAGNativeChildWorkerFactsV1(t.Context(), i.child, i.review.Node, original)
			if e != nil {
				t.Fatal(e)
			}
			if partition && cap != 2 || !partition && cap != 4 {
				t.Fatal("wrong stage cap", cap)
			}
			before := b198SnapshotV1(t, f.scopes()...)
			out, e := f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
			if e != nil || !out.ReviewOnly || !out.ClaimRecorded || !out.Prepared || out.Task.ID != original.ID || out.Task.Revision != original.Revision+1 || out.ChildAttemptedRevision != out.Task.Revision || calls != 1 {
				t.Fatal("actual native prepared", e, calls)
			}
			current, assign, e := tasksqlite.ReadColdTask(t.Context(), i.child.scope.databasePath(i.child.hash), original.ID)
			if e != nil || len(assign) != 0 || !reflect.DeepEqual(current, out.Task) {
				t.Fatal("native factual child", e)
			}
			b := current.WorkflowBinding
			anchor := b.GoalDAGClaim.NativeParent
			if current.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || b.PlanMode != task.GoalDAGNativeClaimBindingModeV1 || b.Attached || anchor == nil || anchor.Worker.ConfigFingerprint != fp || anchor.Worker.MaxModelRequests != cap || anchor.ClaimEventHash != out.ParentAttemptedHead || anchor.ObservedParentHead != out.ParentAttemptedHead || anchor.ObservedParentRevision != out.ParentAttemptedRevision || b.GoalDAGClaim.ClaimDigest != out.ClaimDigest || b.WorkflowID != task.GoalDAGClaimWorkflowIDV1(out.ClaimDigest) {
				t.Fatal("prepared coordinates not exact", anchor)
			}
			d, be := task.GoalDAGPreparedTaskDigestV1(current)
			bd, be2 := task.GoalDAGPreparedBindingDigestV1(*b)
			if be != nil || be2 != nil || d != out.PreparedTaskDigest || bd != out.PreparedBindingDigest {
				t.Fatal("prepared receipt", be, be2)
			}
			parent := b206Current(t, f)
			view, e := task.ReadGoalDAGParentCapacityV1(parent.Task)
			if e != nil || view.HeadDigest != out.ParentAttemptedHead || len(view.Claims) != 1 || view.ActiveSlots != 1 {
				t.Fatal("parent actual claim", e)
			}
			after := b198SnapshotV1(t, f.scopes()...)
			for _, path := range []string{a.parent.scope.databasePath(a.parent.hash), i.child.scope.databasePath(i.child.hash)} {
				delete(before, path)
				delete(after, path)
				delete(before, filepath.Dir(path))
				delete(after, filepath.Dir(path))
			}
			if !reflect.DeepEqual(before, after) || trap.Load() != 0 {
				t.Fatal("non-original effects")
			}
			before = b198SnapshotV1(t, f.scopes()...)
			if _, e = f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead); e == nil {
				t.Fatal("same live operation replay")
			}
			if _, e = f.svc.StartTaskWorkflow(t.Context(), i.item.Scope, current.ID, TaskWorkflowOptions{Revision: current.Revision}); e == nil {
				t.Fatal("generic workflow started native prepared child")
			}
			b206Unchanged(t, f, before)
		})
	}
}
func TestGoalDAGNativeChildPrepareB216PriorLockAndOptIn(t *testing.T) {
	t.Run("child lock held before claim", func(t *testing.T) {
		f := goalDAGPreviewFixture(t, 2)
		a, g := b211Activate(t, f, 2)
		calls := 0
		i, r := b211Intent(t, f, a, g, g.Current, f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
		lp := workspaceLockPath(i.child.scope.StateDir, i.child.hash)
		lease, e := lock.AcquireExisting(lp)
		if e != nil {
			t.Fatal(e)
		}
		defer lease.Release()
		before := b198SnapshotV1(t, f.scopes()...)
		out, e := f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
		if e == nil || out.ClaimRecorded || out.ParentAttemptedRevision != 0 || calls != 0 {
			t.Fatal("spent claim before child lock readiness", e, calls)
		}
		b206Unchanged(t, f, before)
	})
	t.Run("historical shared bound still requires dedicated owner", func(t *testing.T) {
		f := goalDAGPreviewFixture(t, 2)
		a, g := b211Activate(t, f, 2)
		current, _ := b211Shared(t, f, a, g, true, 30*time.Minute)
		calls := 0
		i, r := b211Intent(t, f, a, g, current, f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
		before := b198SnapshotV1(t, f.scopes()...)
		out, e := f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
		if e == nil || out.ClaimRecorded || out.ParentAttemptedRevision != 0 || calls != 0 {
			t.Fatal("shared owner downgraded to static", e)
		}
		b206Unchanged(t, f, before)
	})
	t.Run("native scope declared while older static intent pending", func(t *testing.T) {
		b := b219New(t)
		calls := 0
		i, r := b211Intent(t, b.f, b.a, b.g, b.g.Current, b.f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
		scoped, p := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error { return nil })
		o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), scoped, p.ChallengeID, p.ReviewDigest, nil)
		if e != nil || o == nil {
			t.Fatal(e)
		}
		before := b198SnapshotV1(t, b.f.scopes()...)
		out, e := b.f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
		if e == nil || out.ClaimRecorded || out.ParentAttemptedRevision != 0 || calls != 0 {
			t.Fatal("selected scope bypass", e)
		}
		b206Unchanged(t, b.f, before)
	})
}
func TestGoalDAGNativeChildPrepareB216ConsumedClaimHolds(t *testing.T) {
	for _, mode := range []string{"child lock replaced", "child plan changed", "parent head advanced", "orphan Run", "lost claim acknowledgement"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			a, g := b211Activate(t, f, 2)
			calls := 0
			i, r := b211Intent(t, f, a, g, g.Current, f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
			var afterInjection map[string]string
			out, e := f.svc.claimAndPrepareGoalDAGNativeRootObservedV1(t.Context(), i, r.ChallengeID, r.ParentHead, func() error {
				switch mode {
				case "child lock replaced":
					lp := workspaceLockPath(i.child.scope.StateDir, i.child.hash)
					if e := os.Rename(lp, lp+".synthetic-old"); e != nil {
						return e
					}
					if e := os.WriteFile(lp, nil, 0600); e != nil {
						return e
					}
				case "child plan changed":
					item := i.item
					p, e := f.svc.PreviewTaskPlanWithWorkerProfile(t.Context(), item.Scope, item.TaskID, item.Plan.DefinitionRevision, 5, WorkerCapabilityProfileFileEditOnly)
					if e != nil {
						return e
					}
					if _, e = f.svc.SaveTaskPlanWithWorkerProfile(t.Context(), item.Scope, item.TaskID, item.Plan.TaskRevision, item.Plan.DefinitionRevision, p.Digest, 5, WorkerCapabilityProfileFileEditOnly); e != nil {
						return e
					}
				case "parent head advanced":
					current := b206Current(t, f).Task
					v, e := task.ReadGoalDAGParentCapacityV1(current)
					if e != nil {
						return e
					}
					next, e := task.AdvanceGoalDAGParentCapacityV1(current, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, f.items[1].TaskID, nil, time.Now().UTC())
					if e != nil {
						return e
					}
					b211Commit(t, a, current, next)
				case "orphan Run":
					if e := os.WriteFile(goalDAGWorkerJournalPathV1(i.child)+"-wal", []byte("synthetic orphan"), 0600); e != nil {
						return e
					}
				case "lost claim acknowledgement":
					afterInjection = b198SnapshotV1(t, f.scopes()...)
					return errors.New("synthetic checkpoint lost")
				}
				afterInjection = b198SnapshotV1(t, f.scopes()...)
				return nil
			}, nil)
			if !errors.Is(e, errGoalDAGNativeChildPreparationHoldV1) || !out.ClaimRecorded || out.Prepared || out.ClaimDigest == "" || out.ChildAttemptedRevision != 0 || calls != 1 || afterInjection == nil {
				t.Fatal("consumed claim not HOLD", e, calls)
			}
			b206Unchanged(t, f, afterInjection)
			child, assign, e := tasksqlite.ReadColdTask(t.Context(), i.child.scope.databasePath(i.child.hash), i.item.TaskID)
			if e != nil || len(assign) != 0 || child.SchemaVersion != task.SchemaVersion || child.WorkflowBinding != nil {
				t.Fatal("child unexpectedly prepared", e)
			}
			if _, e = f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead); e == nil {
				t.Fatal("consumed claim replay")
			}
			b206Unchanged(t, f, afterInjection)
		})
	}
}
func TestGoalDAGNativeChildPrepareB216PostCASUnknown(t *testing.T) {
	for _, mode := range []string{"orphan after native child CAS", "lost child acknowledgement"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			a, g := b211Activate(t, f, 2)
			calls := 0
			i, r := b211Intent(t, f, a, g, g.Current, f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
			var before map[string]string
			out, e := f.svc.claimAndPrepareGoalDAGNativeRootObservedV1(t.Context(), i, r.ChallengeID, r.ParentHead, nil, func() error {
				if mode == "orphan after native child CAS" {
					if e := os.WriteFile(goalDAGWorkerJournalPathV1(i.child)+"-wal", []byte("synthetic post-CAS orphan"), 0600); e != nil {
						return e
					}
				}
				before = b198SnapshotV1(t, f.scopes()...)
				if mode == "lost child acknowledgement" {
					return errors.New("synthetic post-CAS acknowledgement lost")
				}
				return nil
			})
			if !errors.Is(e, errGoalDAGNativeChildPreparationHoldV1) || !out.ClaimRecorded || out.Prepared || out.ChildAttemptedRevision != i.item.Plan.TaskRevision+1 || out.PreparedTaskDigest == "" || out.PreparedBindingDigest == "" || out.Task.ID != "" || calls != 1 || before == nil {
				t.Fatal("unknown child preparation falsely confirmed", e, calls)
			}
			child, assign, e := tasksqlite.ReadColdTask(t.Context(), i.child.scope.databasePath(i.child.hash), i.item.TaskID)
			if e != nil || len(assign) != 0 || child.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || child.WorkflowBinding.Attached || child.Revision != out.ChildAttemptedRevision {
				t.Fatal("actual native prepared consumed row not retained", e)
			}
			if _, e = f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead); e == nil {
				t.Fatal("unknown prepared row retried")
			}
			b206Unchanged(t, f, before)
		})
	}
}

// An ordinary finite reviewed plan is admissible to the generic native parent
// claim contract, but the B216 static preparation only implements the exact
// file-edit-only Worker. Do not spend a claim on an unsupported Worker shape.
func TestGoalDAGNativeChildPrepareB216UnsupportedWorkerPreflight(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	item := &f.items[0]
	// Separate ordinary original Task, never downgrade the existing restricted
	// reviewed plan. The originally saved definition remains historical only.
	criterion := f.goal.Definition.Criteria[0]
	criterion.ID = "ordinary-child"
	original, e := f.svc.CreateTask(t.Context(), item.Scope, TaskDefinition{Goal: "synthetic ordinary sibling", Criteria: []contract.AcceptanceCriterion{criterion}})
	if e != nil {
		t.Fatal(e)
	}
	item.TaskID = original.ID
	item.Plan = TaskPlanReviewAnchor{TaskRevision: original.Revision}
	preview, e := f.svc.PreviewTaskPlanWithLimit(t.Context(), item.Scope, item.TaskID, item.Plan.DefinitionRevision, 4)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := f.svc.SaveTaskPlanWithLimit(t.Context(), item.Scope, item.TaskID, item.Plan.TaskRevision, item.Plan.DefinitionRevision, preview.Digest, 4)
	if e != nil {
		t.Fatal(e)
	}
	item.Plan = TaskPlanReviewAnchor{TaskRevision: item.Plan.TaskRevision, DefinitionRevision: saved.Revision, Digest: preview.Digest}
	a, g := b211Activate(t, f, 2)
	calls := 0
	i, r := b211Intent(t, f, a, g, g.Current, *item, func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
	before := b198SnapshotV1(t, f.scopes()...)
	out, e := f.svc.claimAndPrepareGoalDAGNativeRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
	if e == nil || out.ClaimRecorded || out.ParentAttemptedRevision != 0 || calls != 0 {
		t.Errorf("unsupported static Worker spent native claim: calls=%d claim=%v err=%v", calls, out.ClaimRecorded, e)
	}
	b206Unchanged(t, f, before)
}
