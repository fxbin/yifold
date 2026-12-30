//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b268MaterialPath(scope TaskScope, hash, digest string) string {
	name := strings.TrimPrefix(digest, "sha256:")
	return filepath.Join(manifestArtifactRoot(scope.StateDir, hash), "sha256", name[:2], name)
}
func TestVerifiedProcedureAssistCreateLegacySelectionOnlyB268(t *testing.T) {
	svc, scope, c, _ := b254Prepare(t)
	var digest string
	out, e := svc.reserveVerifiedProcedureAssistV1(t.Context(), c, func(_ context.Context, r verifiedProcedurePreparedReceiptV1, m string) (string, error) {
		digest = r.MaterialSHA256
		return r.Digest, nil
	})
	if e != nil || !out.Reserved {
		t.Fatal("ordinary reservation failed", e)
	}
	h := c.source.Scope.WorkspaceHash
	p := workflowDBPath(scope.StateDir, h)
	pin, e := experienceColdFileV1(p)
	if e != nil {
		t.Fatal(e)
	}
	if !requireColdPreparedWorkflowAbsentV1(t.Context(), p, pin, h, workflow.ID(out.Task.WorkflowBinding.WorkflowID)) {
		t.Fatal("old nil selection now creates a Workflow")
	}
	if _, e = os.Lstat(b268MaterialPath(scope, h, digest)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("old nil selection now creates material", e)
	}
}
func TestVerifiedProcedureAssistCreateOriginalSelectedWorkflowB268(t *testing.T) {
	svc, scope, c, prepared := b254Prepare(t)
	h := c.source.Scope.WorkspaceHash
	wpath := workflowDBPath(scope.StateDir, h)
	jpath := filepath.Join(filepath.Dir(scope.databasePath(h)), "runs.db")
	originalJournal, e := os.ReadFile(jpath)
	if e != nil {
		t.Fatal(e)
	}
	originalJPin, e := experienceColdFileV1(jpath)
	if e != nil {
		t.Fatal(e)
	}
	originalWPin, e := experienceColdFileV1(wpath)
	if e != nil {
		t.Fatal(e)
	}
	sourceHead := workflowsqlite.ColdWorkflowHeadV1{Sequence: c.source.Workflow.Sequence, EventHash: strings.TrimPrefix(c.source.Workflow.EventHash, "sha256:")}
	sourceBefore, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), wpath, originalWPin, h, workflow.ID(c.source.Workflow.WorkflowID), &sourceHead)
	if e != nil {
		t.Fatal(e)
	}
	lp := workspaceLockPath(scope.StateDir, h)
	wfLockPath := workflowInstanceLockPath(scope.StateDir, h, workflow.ID(prepared.WorkflowBinding.WorkflowID))
	calls := 0
	var reviewed verifiedProcedurePreparedReceiptV1
	var material string
	choose := func(ctx context.Context, r verifiedProcedurePreparedReceiptV1, m string) (string, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded selection")
		}
		held, e := lock.AcquireExistingPinned(lp, c.lockPin)
		if e != nil {
			t.Fatal("user callback held workspace lease", e)
		}
		_ = held.Release()
		if _, e = os.Lstat(wfLockPath); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("prospective workflow lock created before review", e)
		}
		reviewed = r
		material = m
		return r.Digest, nil
	}
	out, e := svc.reserveAndCreateVerifiedProcedureAssistV1(t.Context(), c, choose)
	if e != nil || calls != 1 || !out.Selection.Reserved || !out.Selection.Attempted || !out.WorkflowLockAcquired || !out.WorkflowLockCreated || !out.MaterialAttempted || !out.MaterialConfirmed || !out.WorkflowAttempted || !out.WorkflowCreated || !out.SourceReadbackConfirmed {
		t.Fatal("native selected creation not confirmed", out, e)
	}
	if out.Selection.Task.ID != prepared.ID || out.Selection.Task.Revision != prepared.Revision+1 || out.Selection.Task.SchemaVersion != task.VerifiedProcedureAssistSchemaVersionV1 || out.Selection.Task.WorkflowBinding.Attached {
		t.Fatal("unexpected original Task transition")
	}
	current, assignments, e := tasksqlite.ReadColdTask(t.Context(), scope.databasePath(h), prepared.ID)
	if e != nil || len(assignments) != 0 || !reflect.DeepEqual(current, out.Selection.Task) {
		t.Fatal("same original reserved Task unavailable", e)
	}
	afterWPin, e := experienceColdFileV1(wpath)
	if e != nil || !os.SameFile(afterWPin, originalWPin) {
		t.Fatal("original Workflow DB changed identity", e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), wpath, afterWPin, h, reviewed.WorkflowID, &workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: out.Created.EventHash})
	if e != nil || len(chain.Events) != 1 || chain.Events[0].EventID != out.Created.EventID || chain.Snapshot.VerifiedProcedureAssistIntent == nil || len(chain.Snapshot.Attempts) != 0 {
		t.Fatal("exact selected Created absent", e)
	}
	m := chain.Snapshot.VerifiedProcedureAssistIntent
	if m.SourcePinDigest != out.Selection.SourcePinDigest || m.PreparedReviewDigest != reviewed.Digest || m.SelectionIntentDigest != out.Selection.IntentDigest || m.MaterialRef != out.MaterialRef || m.TaskID != string(prepared.ID) {
		t.Fatal("marker does not bind actual original selection")
	}
	content, e := os.ReadFile(b268MaterialPath(scope, h, out.MaterialRef.SHA256))
	if e != nil || string(content) != material {
		t.Fatal("actual exact material artifact unavailable", e)
	}
	sourceAfter, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), wpath, afterWPin, h, workflow.ID(c.source.Workflow.WorkflowID), &sourceHead)
	if e != nil || !reflect.DeepEqual(sourceBefore.Events, sourceAfter.Events) {
		t.Fatal("original historical source changed", e)
	}
	jbody, e := os.ReadFile(jpath)
	jp, pe := experienceColdFileV1(jpath)
	if e != nil || pe != nil || !bytes.Equal(originalJournal, jbody) || !os.SameFile(originalJPin, jp) {
		t.Fatal("target Run journal changed", e, pe)
	}
	if e = journalsqlite.RequireColdVerifiedProcedureBirthAbsenceV1(t.Context(), jpath, jp, h, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); e != nil {
		t.Fatal("target Run and event must be absent", e)
	}
	if _, e = readAcceptedRunCriterionColdV1(t.Context(), scope, c.source); e == nil {
		t.Fatal("old historical blanket widened")
	}
	stable := b262Files(t, scope.StateDir)
	if _, e = svc.WorkflowStatus(t.Context(), scope.Workspace, scope.StateDir, scope.Config, reviewed.WorkflowID); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("generic status projected selected marker", e)
	}
	if _, e = svc.reserveAndCreateVerifiedProcedureAssistV1(t.Context(), c, choose); e == nil || calls != 1 {
		t.Fatal("same selection replay admitted", e)
	}
	if !reflect.DeepEqual(stable, b262Files(t, scope.StateDir)) {
		t.Fatal("generic/repeated selected inspection wrote state")
	}
}
func TestVerifiedProcedureAssistCreateDenialAndOriginalLocksB268(t *testing.T) {
	for _, name := range []string{"denied review", "source replacement", "workflow contention", "workflow alias", "workflow directory replacement", "workspace contention", "material conflict"} {
		t.Run(name, func(t *testing.T) {
			svc, scope, c, prepared := b254Prepare(t)
			h := c.source.Scope.WorkspaceHash
			wpath := workflowDBPath(scope.StateDir, h)
			before, e := os.ReadFile(wpath)
			if e != nil {
				t.Fatal(e)
			}
			lp := workspaceLockPath(scope.StateDir, h)
			wfPath := workflowInstanceLockPath(scope.StateDir, h, workflow.ID(prepared.WorkflowBinding.WorkflowID))
			var retained *lock.Lock
			var badMaterialPath, foreignLock string
			var reviewed verifiedProcedurePreparedReceiptV1
			choose := func(_ context.Context, r verifiedProcedurePreparedReceiptV1, m string) (string, error) {
				reviewed = r
				switch name {
				case "denied review":
					return "", errors.New("not selected")
				case "source replacement":
					path := memoryDBPath(scope.StateDir, h)
					pin, e := os.Lstat(path)
					if e != nil {
						t.Fatal(e)
					}
					b, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path+".replacement", b, pin.Mode().Perm()); e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(path+".replacement", path); e != nil {
						t.Fatal(e)
					}
				case "workflow contention":
					var e error
					retained, e = lockWorkflowInstance(scope.StateDir, h, r.WorkflowID)
					if e != nil {
						t.Fatal(e)
					}
				case "workflow alias":
					foreignLock = filepath.Join(t.TempDir(), "foreign.lock")
					if e := os.WriteFile(foreignLock, []byte("foreign"), 0600); e != nil {
						t.Fatal(e)
					}
					if e := os.Symlink(foreignLock, wfPath); e != nil {
						t.Fatal(e)
					}
				case "workflow directory replacement":
					dir := filepath.Dir(wfPath)
					if e := os.Rename(dir, dir+".original"); e != nil {
						t.Fatal(e)
					}
					if e := os.Mkdir(dir, 0700); e != nil {
						t.Fatal(e)
					}
				case "workspace contention":
					var e error
					retained, e = lock.AcquireExistingPinned(lp, c.lockPin)
					if e != nil {
						t.Fatal(e)
					}
				case "material conflict":
					badMaterialPath = b268MaterialPath(scope, h, r.MaterialSHA256)
					if e := os.Mkdir(filepath.Dir(badMaterialPath), 0700); e != nil && !errors.Is(e, os.ErrExist) {
						t.Fatal(e)
					}
					if e := os.WriteFile(badMaterialPath, []byte("foreign material"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				return r.Digest, nil
			}
			out, e := svc.reserveAndCreateVerifiedProcedureAssistV1(t.Context(), c, choose)
			if retained != nil {
				_ = retained.Release()
			}
			if e == nil || out.WorkflowAttempted || out.WorkflowCreated || out.SourceReadbackConfirmed || out.MaterialConfirmed {
				t.Fatal("failed source/lock/material path admitted", out, e)
			}
			row, aa, re := tasksqlite.ReadColdTask(t.Context(), scope.databasePath(h), prepared.ID)
			if re != nil || len(aa) != 0 {
				t.Fatal(re)
			}
			if name == "material conflict" {
				if !out.Selection.Reserved || !out.MaterialAttempted || !out.WorkflowLockAcquired || row.SchemaVersion != task.VerifiedProcedureAssistSchemaVersionV1 || row.Revision != prepared.Revision+1 {
					t.Fatal("material conflict lost truthful original reservation", out)
				}
				body, e := os.ReadFile(badMaterialPath)
				if e != nil || string(body) != "foreign material" {
					t.Fatal("foreign material replaced", e)
				}
			} else {
				if out.Selection.Attempted || out.Selection.Reserved || out.MaterialAttempted || !reflect.DeepEqual(row, prepared.Task) {
					t.Fatal("failed preflight mutated original Task", out)
				}
				if _, e = os.Lstat(wfPath); name != "workflow contention" && name != "workflow alias" && !errors.Is(e, os.ErrNotExist) {
					t.Fatal("failed preflight created workflow lock", e)
				}
				if foreignLock != "" {
					body, e := os.ReadFile(foreignLock)
					if e != nil || string(body) != "foreign" {
						t.Fatal("foreign lock changed", e)
					}
				}
				if _, e = os.Lstat(b268MaterialPath(scope, h, reviewed.MaterialSHA256)); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("failed preflight created material", e)
				}
			}
			after, e := os.ReadFile(wpath)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("failed route wrote Workflow", e)
			}
			stable := b262Files(t, scope.StateDir)
			if _, e = svc.reserveAndCreateVerifiedProcedureAssistV1(t.Context(), c, choose); e == nil {
				t.Fatal("consumed selection retried")
			}
			if !reflect.DeepEqual(stable, b262Files(t, scope.StateDir)) {
				t.Fatal("retry wrote state")
			}
		})
	}
}

func TestVerifiedProcedureAssistCreateExistingExactWorkflowLockB268(t *testing.T) {
	svc, scope, c, prepared := b254Prepare(t)
	h := c.source.Scope.WorkspaceHash
	id := workflow.ID(prepared.WorkflowBinding.WorkflowID)
	path := workflowInstanceLockPath(scope.StateDir, h, id)
	lease, e := lockWorkflowInstance(scope.StateDir, h, id)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	out, e := svc.reserveAndCreateVerifiedProcedureAssistV1(t.Context(), c, func(_ context.Context, r verifiedProcedurePreparedReceiptV1, _ string) (string, error) {
		return r.Digest, nil
	})
	if e != nil || !out.WorkflowLockAcquired || out.WorkflowLockCreated || out.WorkflowLockAttempted || !out.SourceReadbackConfirmed {
		t.Fatal("exact existing original workflow lock not reused", out, e)
	}
	after, e := os.Lstat(path)
	if e != nil || !os.SameFile(pin, after) || pin.Mode() != after.Mode() || !pin.ModTime().Equal(after.ModTime()) {
		t.Fatal("existing original workflow lock altered", e)
	}
}
