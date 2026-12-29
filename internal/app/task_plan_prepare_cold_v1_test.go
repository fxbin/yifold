//go:build darwin || linux

package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestColdPreparedTaskAdmissionB209(t *testing.T) {
	type fixture struct {
		scope      TaskScope
		id         TaskID
		anchor     TaskPlanReviewAnchor
		hash, path string
	}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { t.Fatal("prepare assembled Provider"); return nil, nil }}
	ctx := t.Context()
	canonical := func(s string) string {
		r, e := filepath.EvalSymlinks(s)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	makeFixture := func() fixture {
		cfg := workflowExecConfig(nil)
		cfg.Policy.Write = "ask"
		cfg.Policy.Exec = "ask"
		cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/true"}}}
		scope := TaskScope{Workspace: canonical(t.TempDir()), StateDir: canonical(t.TempDir()), Config: cfg}
		if e := os.Chmod(scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
		task, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "synthetic reviewed plan", Criteria: []contract.AcceptanceCriterion{{ID: "build", Statement: "fixed offline check", Required: true, Checks: []string{"check"}}}})
		if e != nil {
			t.Fatal(e)
		}
		p, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 0, 6, WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		saved, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 0, p.Digest, 6, WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		h, e := ResolveRunExperienceProjectScopeV1(scope)
		if e != nil {
			t.Fatal(e)
		}
		return fixture{scope, task.ID, TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}, h.WorkspaceHash, workflowDBPath(scope.StateDir, h.WorkspaceHash)}
	}
	assertPrepared := func(f fixture, v TaskView) {
		t.Helper()
		if v.WorkflowBinding == nil || v.WorkflowBinding.Attached || v.Revision != f.anchor.TaskRevision+1 || v.WorkflowBinding.ReviewedPlanDigest != f.anchor.Digest || v.WorkflowBinding.DefinitionRevision != f.anchor.DefinitionRevision || v.WorkflowBinding.ConfigFingerprint != f.scope.Config.Fingerprint() || v.WorkflowBinding.MaxModelRequests != 6 || v.Workflow != nil {
			t.Fatal("incorrect native prepare", v.Revision)
		}
	}
	t.Run("actual_legacy_creates_empty_sidecars", func(t *testing.T) {
		f := makeFixture()
		before, e := observeColdPrepareWorkflowV1(f.path)
		if e != nil || before.wal != nil || before.shm != nil {
			t.Fatal("fixture not cold", e)
		}
		v, e := svc.PrepareReviewedTaskWorkflow(ctx, f.scope, f.id, f.anchor, f.scope.Config.Fingerprint())
		if e != nil {
			t.Fatal(e)
		}
		assertPrepared(f, v)
		after, e := observeColdPrepareWorkflowV1(f.path)
		if e != nil || after.wal == nil || after.wal.Size() != 0 || after.shm == nil || after.shm.Size() != 32768 {
			t.Fatal("legacy actual empty pair not observed", e)
		}
		t.Log("ordinary generic prepare observed workflow WAL=0, SHM=32768; unchanged legacy route")
	})
	t.Run("selected_cold_no_sidecars", func(t *testing.T) {
		f := makeFixture()
		before, e := observeColdPrepareWorkflowV1(f.path)
		if e != nil || before.wal != nil {
			t.Fatal(e)
		}
		v, e := svc.prepareReviewedTaskWorkflowColdV1(ctx, f.scope, f.id, f.anchor, f.scope.Config.Fingerprint())
		if e != nil {
			t.Fatal(e)
		}
		assertPrepared(f, v)
		if !before.unchanged(f.path) {
			t.Fatal("cold prepare modified Workflow files")
		}
		if !requireColdPreparedWorkflowAbsentV1(ctx, f.path, before.db, f.hash, workflow.ID(v.WorkflowBinding.WorkflowID)) {
			t.Fatal("created Workflow")
		}
		row, a, e := tasksqlite.ReadColdTask(ctx, f.scope.databasePath(f.hash), f.id)
		if e != nil || len(a) != 0 || !reflect.DeepEqual(row, v.Task) {
			t.Fatal("actual Task CAS missing", e)
		}
	})
	t.Run("stable_existing_empty_pair_preserved", func(t *testing.T) {
		f := makeFixture()
		if _, e := svc.CheckSingleTaskPlanAdmission(ctx, f.scope, f.id, f.anchor); e != nil {
			t.Fatal(e)
		}
		before, e := observeColdPrepareWorkflowV1(f.path)
		if e != nil || before.wal == nil || before.shm == nil {
			t.Fatal("generic read did not leave existing empty pair", e)
		}
		v, e := svc.prepareReviewedTaskWorkflowColdV1(ctx, f.scope, f.id, f.anchor, f.scope.Config.Fingerprint())
		if e != nil {
			t.Fatal(e)
		}
		assertPrepared(f, v)
		if !before.unchanged(f.path) {
			t.Fatal("stable existing empty pair changed")
		}
	})
	t.Run("nonempty_or_orphan_sidecars_no_CAS", func(t *testing.T) {
		for _, suffix := range []string{"-wal", "-shm"} {
			f := makeFixture()
			if e := os.WriteFile(f.path+suffix, []byte("synthetic unknown"), 0600); e != nil {
				t.Fatal(e)
			}
			before := experienceFilesB121(t, f.scope.StateDir)
			if _, e := svc.prepareReviewedTaskWorkflowColdV1(ctx, f.scope, f.id, f.anchor, f.scope.Config.Fingerprint()); e == nil {
				t.Fatal("unknown cold Workflow admitted")
			}
			if !reflect.DeepEqual(before, experienceFilesB121(t, f.scope.StateDir)) {
				t.Fatal("unknown cold failure changed state")
			}
			row, a, e := tasksqlite.ReadColdTask(ctx, f.scope.databasePath(f.hash), f.id)
			if e != nil || len(a) != 0 || row.WorkflowBinding != nil || row.Revision != f.anchor.TaskRevision {
				t.Fatal("unexpected prepare CAS", e)
			}
		}
	})
}
