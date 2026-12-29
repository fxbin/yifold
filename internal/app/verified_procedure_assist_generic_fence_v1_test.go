//go:build darwin || linux

package app

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func b220Reserved(t *testing.T) (Service, TaskScope, TaskView, TaskPlanReviewAnchor, task.Task, string, string) {
	t.Helper()
	ctx := t.Context()
	canonical := func(p string) string {
		v, e := filepath.EvalSymlinks(p)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	cfg := workflowExecConfig(nil)
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/true"}}}
	cfg.Policy.Write = "ask"
	cfg.Policy.Exec = "ask"
	scope := TaskScope{Workspace: canonical(t.TempDir()), StateDir: canonical(t.TempDir()), Config: cfg}
	if e := os.Chmod(scope.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("generic fence assembled Provider")
		return nil, nil
	}}
	criterion := contract.AcceptanceCriterion{ID: "build", Statement: "synthetic", Required: true, Checks: []string{"check"}}
	original, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "synthetic reserved original", Criteria: []contract.AcceptanceCriterion{criterion}})
	if e != nil {
		t.Fatal(e)
	}
	p, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, original.ID, 0, 6, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, original.ID, original.Revision, 0, p.Digest, 6, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: original.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}
	prepared, e := svc.prepareReviewedTaskWorkflowColdV1(ctx, scope, original.ID, anchor, scope.Config.Fingerprint())
	if e != nil {
		t.Fatal(e)
	}
	d, e := task.VerifiedProcedurePreparedTaskDigestV1(prepared.Task)
	if e != nil {
		t.Fatal(e)
	}
	b, e := task.VerifiedProcedurePreparedBindingDigestV1(*prepared.WorkflowBinding)
	if e != nil {
		t.Fatal(e)
	}
	r := task.VerifiedProcedurePreparedReviewV1{Version: 1, ReviewOnly: true, TaskID: prepared.ID, OriginalRevision: original.Revision, PreparedRevision: prepared.Revision, WorkflowID: prepared.WorkflowBinding.WorkflowID, PreparedTaskDigest: d, PreparedBindingDigest: b, PlanDigest: p.Digest, ReferenceDigest: projectTopicTestDigestV1("1"), ProcedureDigest: projectTopicTestDigestV1("2"), ChoiceArtifactDigest: projectTopicTestDigestV1("3"), MaterialSHA256: projectTopicTestDigestV1("4"), MaterialBytes: 512}
	r.Digest, e = task.VerifiedProcedurePreparedReviewDigestV1(r)
	if e != nil {
		t.Fatal(e)
	}
	c := prepared.Task
	if e = c.ReserveVerifiedProcedureAssistV1(task.VerifiedProcedureAssistIntentV1{Version: 1, Receipt: r, PreparedUpdatedAt: c.UpdatedAt, SelectedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour), ScopeDigest: projectTopicTestDigestV1("5")}); e != nil {
		t.Fatal(e)
	}
	tpath := scope.databasePath(prepared.WorkspaceHash)
	pin, e := os.Lstat(tpath)
	if e != nil {
		t.Fatal(e)
	}
	result, e := tasksqlite.CommitVerifiedProcedureAssistSelectionV1(ctx, tpath, pin, c)
	if e != nil || !result.Confirmed {
		t.Fatal("actual reserved row", e)
	}
	return svc, scope, prepared, anchor, result.Current, tpath, workspaceLockPath(scope.StateDir, prepared.WorkspaceHash)
}

func TestVerifiedProcedureAssistGenericFenceB220(t *testing.T) {
	for _, name := range []string{"start", "continue", "prepared_start", "prepare", "progress", "pause", "cancel"} {
		t.Run(name, func(t *testing.T) {
			svc, scope, _, a, reserved, tpath, lp := b220Reserved(t)
			ctx := t.Context()
			call := func(ctx context.Context) error {
				switch name {
				case "start":
					_, e := svc.StartTaskWorkflow(ctx, scope, reserved.ID, TaskWorkflowOptions{Revision: reserved.Revision})
					return e
				case "continue":
					_, e := svc.ContinueTaskWorkflow(ctx, scope, reserved.ID, nil)
					return e
				case "prepared_start":
					_, e := svc.StartPreparedTaskWorkflow(ctx, scope, reserved.ID, PreparedTaskFirstStartOptions{Revision: reserved.Revision, WorkflowID: workflow.ID(reserved.WorkflowBinding.WorkflowID), DefinitionRevision: a.DefinitionRevision})
					return e
				case "prepare":
					_, e := svc.PrepareReviewedTaskWorkflow(ctx, scope, reserved.ID, a, scope.Config.Fingerprint())
					return e
				case "progress":
					_, e := svc.UpdateTaskProgress(ctx, scope, reserved.ID, reserved.Revision, TaskProgress{Summary: "no"})
					return e
				case "pause":
					_, e := svc.PauseTask(ctx, scope, reserved.ID, reserved.Revision)
					return e
				default:
					_, e := svc.CancelTask(ctx, scope, reserved.ID, reserved.Revision)
					return e
				}
			}
			// Existing intact reserved row remained safely non-executable before this fence.
			before := experienceFilesB121(t, scope.StateDir)
			if e := call(ctx); e == nil {
				t.Fatal("generic reserved action admitted")
			}
			if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
				t.Fatal("intact reserved action mutated state")
			}
			// Exact original lock was lost; generic denied control must not recreate it.
			if e := os.Remove(lp); e != nil {
				t.Fatal(e)
			}
			before = experienceFilesB121(t, scope.StateDir)
			if e := call(ctx); e == nil {
				t.Fatal("generic reserved action admitted without lock")
			}
			if _, e := os.Lstat(lp); !os.IsNotExist(e) {
				t.Fatal("denied reserved action recreated lost lock")
			}
			if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
				t.Fatal("denied reserved action mutated state")
			}
			actual, as, e := tasksqlite.ReadColdTask(ctx, tpath, reserved.ID)
			if e != nil || len(as) != 0 || !reflect.DeepEqual(actual, reserved) {
				t.Fatal("reserved row changed", e)
			}
			if _, e = svc.GetTask(ctx, scope, reserved.ID); e == nil {
				t.Fatal("old generic factual HOLD changed")
			}
		})
	}
}

func TestVerifiedProcedureAssistGenericFenceB220LegacyOrdinary(t *testing.T) {
	for _, hot := range []bool{false, true} {
		t.Run(map[bool]string{false: "rollback", true: "wal"}[hot], func(t *testing.T) {
			ctx := t.Context()
			canon := func(p string) string {
				v, e := filepath.EvalSymlinks(p)
				if e != nil {
					t.Fatal(e)
				}
				return v
			}
			scope := TaskScope{Workspace: canon(t.TempDir()), StateDir: canon(t.TempDir()), Config: workflowExecConfig(nil)}
			svc := Service{}
			original, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "legacy ordinary update", Acceptance: []string{"keep ordinary semantics"}})
			if e != nil {
				t.Fatal(e)
			}
			path := scope.databasePath(original.WorkspaceHash)
			lp := workspaceLockPath(scope.StateDir, original.WorkspaceHash)
			if hot {
				db, e := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path}).String())
				if e != nil {
					t.Fatal(e)
				}
				defer db.Close()
				var mode string
				if e = db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); e != nil || mode != "wal" {
					t.Fatal("actual legacy WAL fixture", e)
				}
				if _, _, e = tasksqlite.ReadColdTask(ctx, path, original.ID); e == nil {
					t.Fatal("fixture not hot")
				}
			}
			if e = os.Remove(lp); e != nil {
				t.Fatal(e)
			}
			current, e := svc.UpdateTaskProgress(ctx, scope, original.ID, original.Revision, TaskProgress{Summary: "legacy progress"})
			if e != nil || current.SchemaVersion != task.SchemaVersion || current.Revision != original.Revision+1 || current.Progress.Summary != "legacy progress" {
				t.Fatal("ordinary legacy changed", e)
			}
			if _, e = os.Lstat(lp); e != nil {
				t.Fatal("old ordinary lock creation changed", e)
			}
		})
	}
}
