//go:build darwin || linux

package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func b198ReservedFixture(t *testing.T, saved bool) (goalDAGPreviewFixtureV1, TaskView, *atomic.Int32, WorkflowDefinition) {
	t.Helper()
	f := goalDAGPreviewFixture(t, 2)
	var historical WorkflowDefinition
	if saved {
		plan, e := f.svc.PreviewTaskPlan(t.Context(), f.parent, f.goal.ID, 0)
		if e != nil {
			t.Fatal(e)
		}
		historical, e = f.svc.SaveTaskPlan(t.Context(), f.parent, f.goal.ID, f.goal.Revision, 0, plan.Digest)
		if e != nil {
			t.Fatal(e)
		}
		caps := workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}
		parallel, e := f.svc.PreviewTaskParallelPlanV2(t.Context(), f.parent, f.goal.ID, 0, caps)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.svc.SaveTaskParallelPlanV2(t.Context(), f.parent, f.goal.ID, f.goal.Revision, 0, parallel.Digest, caps); e != nil {
			t.Fatal(e)
		}

	}
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 1)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	m, e := task.NewGoalDAGParentCapacityMandateV1(p.Plan, "synthetic_operator", "sha256:"+strings.Repeat("9", 64), at, at.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	next, e := task.ActivateGoalDAGParentCapacityV1(f.goal, m, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	scope, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		t.Fatal(e)
	}
	path := scope.databasePath(hash)
	info, e := os.Lstat(path)
	if e != nil {
		lease.Release()
		t.Fatal(e)
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(path, info)
	if e != nil {
		lease.Release()
		t.Fatal(e)
	}
	r, e := tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), pin, f.goal, next)
	le := lease.Release()
	if e != nil || le != nil || !r.Confirmed {
		t.Fatal("synthetic reserved parent", e, le)
	}
	view, e := f.svc.GetTask(t.Context(), f.parent, f.goal.ID)
	if e != nil || !view.HasGoalDAGParentAuthorityV1() || !reflect.DeepEqual(view.Task, next) {
		t.Fatal("reserved factual visibility", e)
	}
	var factories atomic.Int32
	f.svc.NewProvider = func(config.Config) (ports.Provider, error) {
		factories.Add(1)
		return nil, errors.New("forbidden synthetic provider construction")
	}
	return f, view, &factories, historical
}
func b198Shadow(v TaskView) TaskView {
	// Only pure test fixture: derive exact legacy would-be plan at current reserved
	// revision without altering or persisting the original Task row.
	v.SchemaVersion = task.SchemaVersion
	v.GoalDAGParentAuthority = nil
	return v
}
func b198SnapshotV1(t *testing.T, scopes ...TaskScope) map[string]string {
	t.Helper()
	out := goalDAGSnapshotV1(t, scopes...)
	for path, val := range out {
		info, e := os.Lstat(path)
		if e != nil {
			t.Fatal(e)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("missing native inode")
		}
		out[path] = fmt.Sprintf("%s|dev=%d|ino=%d", val, st.Dev, st.Ino)
	}
	return out
}
func b198Unchanged(t *testing.T, before map[string]string, f goalDAGPreviewFixtureV1, factories *atomic.Int32) {
	t.Helper()
	after := b198SnapshotV1(t, f.scopes()...)
	if !reflect.DeepEqual(before, after) {
		var added, changed []string
		for k, v := range after {
			if old, ok := before[k]; !ok {
				added = append(added, filepath.Base(k))
			} else if old != v {
				changed = append(changed, filepath.Base(k))
			}
		}
		t.Errorf("generic reserved path changed native files: added=%v changed=%v", added, changed)
	}
	if factories.Load() != 0 {
		t.Errorf("provider constructed %d times", factories.Load())
	}
}
func TestGoalDAGParentGenericFenceB198LegacySaveAndStart(t *testing.T) {
	for _, mode := range []string{"ordinary plan", "parallel plan", "auto workflow"} {
		t.Run(mode, func(t *testing.T) {
			f, v, c, _ := b198ReservedFixture(t, false)
			s := f.svc
			before := b198SnapshotV1(t, f.scopes()...)
			switch mode {
			case "ordinary plan":
				want, e := proposeTaskPlan(b198Shadow(v), 0)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.PreviewTaskPlan(t.Context(), f.parent, v.ID, 0); !errors.Is(e, ErrTaskTransition) {
					t.Errorf("%s: %v", "reserved ordinary preview admitted", e)
				}
				if _, e = s.SaveTaskPlan(t.Context(), f.parent, v.ID, v.Revision, 0, want.Digest); !errors.Is(e, ErrTaskTransition) {
					t.Errorf("%s: %v", "reserved ordinary save admitted", e)
				}
			case "parallel plan":
				caps := workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}
				want, e := proposeTaskParallelPlanV2(b198Shadow(v), 0, caps)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.PreviewTaskParallelPlanV2(t.Context(), f.parent, v.ID, 0, caps); !errors.Is(e, ErrTaskTransition) {
					t.Errorf("%s: %v", "reserved parallel preview admitted", e)
				}
				if _, e = s.SaveTaskParallelPlanV2(t.Context(), f.parent, v.ID, v.Revision, 0, want.Digest, caps); !errors.Is(e, ErrTaskTransition) {
					t.Errorf("%s: %v", "reserved parallel save admitted", e)
				}
			case "auto workflow":
				if _, e := s.StartTaskWorkflow(t.Context(), f.parent, v.ID, TaskWorkflowOptions{Revision: v.Revision}); !errors.Is(e, ErrTaskTransition) {
					t.Errorf("%s: %v", "reserved workflow start admitted", e)
				}
			}
			b198Unchanged(t, before, f, c)
		})
	}
}
func TestGoalDAGParentGenericFenceB198HistoricalPreview(t *testing.T) {
	f, v, c, saved := b198ReservedFixture(t, true)
	s := f.svc
	want, e := proposeTaskPlan(b198Shadow(v), saved.Revision-1)
	if e != nil {
		t.Fatal(e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: v.Revision, DefinitionRevision: saved.Revision, Digest: want.Digest}
	before := b198SnapshotV1(t, f.scopes()...)
	if _, e = s.ReadSavedTaskPlanReview(t.Context(), f.parent, v.ID, v.Revision, saved.Revision); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("%s: %v", "reserved saved-plan review admitted", e)
	}
	if _, e = s.PreviewTaskPlanReview(t.Context(), f.parent, v.ID, v.Revision); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("%s: %v", "reserved revision preview admitted", e)
	}
	if _, e = s.CheckTaskPlanReadiness(t.Context(), f.parent, v.ID, anchor); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("%s: %v", "reserved readiness admitted", e)
	}
	if _, e = s.CheckSingleTaskPlanAdmission(t.Context(), f.parent, v.ID, anchor); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("%s: %v", "reserved admission admitted", e)
	}
	if _, e = s.PrepareReviewedTaskWorkflow(t.Context(), f.parent, v.ID, anchor, f.parent.Config.Fingerprint()); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("%s: %v", "reserved reviewed prepare admitted", e)
	}
	caps := workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}
	pp, e := proposeTaskParallelPlanV2(b198Shadow(v), 0, caps)
	if e != nil {
		t.Fatal(e)
	}
	parallelAnchor := TaskPlanReviewAnchor{TaskRevision: v.Revision, DefinitionRevision: 1, Digest: pp.Digest}
	if _, e = s.ReadSavedTaskParallelPlanV2(t.Context(), f.parent, v.ID, v.Revision, 1); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("reserved parallel saved read: %v", e)
	}
	if _, e = s.CheckTaskParallelPlanReadinessV2(t.Context(), f.parent, v.ID, parallelAnchor); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("reserved parallel readiness: %v", e)
	}

	b198Unchanged(t, before, f, c)
}
func TestGoalDAGParentGenericFenceB198OldDAGPreview(t *testing.T) {
	f, v, c, _ := b198ReservedFixture(t, false)
	before := b198SnapshotV1(t, f.scopes()...)
	if _, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, v.ID, v.Revision, f.items, 1); !errors.Is(e, ErrTaskConflict) {
		t.Errorf("%s: %v", "reserved parent reclassified as legacy DAG preview", e)
	}
	b198Unchanged(t, before, f, c)
}

func TestGoalDAGParentGenericFenceB198AssignmentAndVisibility(t *testing.T) {
	f, v, c, _ := b198ReservedFixture(t, false)
	s := f.svc
	before := b198SnapshotV1(t, f.scopes()...)
	if _, e := s.RunTask(t.Context(), f.parent, v.ID, TaskRunOptions{AssignmentID: "synthetic", SessionID: "synthetic_session", Revision: v.Revision}); !errors.Is(e, ErrTaskTransition) {
		t.Fatal("reserved RunTask must deny before bootstrap", e)
	}
	if _, e := s.ContinueTaskWorkflow(t.Context(), f.parent, v.ID, nil); !errors.Is(e, ErrTaskTransition) {
		t.Fatal("reserved continue must deny", e)
	}
	view, e := s.GetTask(t.Context(), f.parent, v.ID)
	if e != nil || !reflect.DeepEqual(view.Task, v.Task) || view.Workflow != nil || len(view.Assignments) != 0 {
		t.Fatal("factual GetTask changed", e)
	}
	b198Unchanged(t, before, f, c)
}
func TestGoalDAGParentGenericFenceB198OrdinaryPositive(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	s := f.svc
	view, e := s.GetTask(t.Context(), f.parent, f.goal.ID)
	if e != nil || view.HasGoalDAGParentAuthorityV1() {
		t.Fatal(e)
	}
	p, e := s.PreviewTaskPlan(t.Context(), f.parent, view.ID, 0)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := s.SaveTaskPlan(t.Context(), f.parent, view.ID, view.Revision, 0, p.Digest)
	if e != nil || saved.Revision != 1 {
		t.Fatal("ordinary plan no longer saves", e)
	}
	caps := workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}
	pp, e := s.PreviewTaskParallelPlanV2(t.Context(), f.parent, view.ID, 0, caps)
	if e != nil {
		t.Fatal(e)
	}
	ps, e := s.SaveTaskParallelPlanV2(t.Context(), f.parent, view.ID, view.Revision, 0, pp.Digest, caps)
	if e != nil || ps.Revision != 1 {
		t.Fatal("ordinary parallel plan no longer saves", e)
	}
}
