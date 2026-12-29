package sqlite

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

func dagParentWorkflowSHA(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
func TestGoalDAGParentWorkflowHistoryColdV1(t *testing.T) {
	for _, mode := range []string{"absent", "absent_sidecar", "saved_plan", "saved_plan_empty_sidecars", "nonempty_wal", "orphan_event", "unknown_schema", "foreign_definition", "cap", "identity"} {
		t.Run(mode, func(t *testing.T) {
			dir, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(dir, "workflows.db")
			hash := dagParentWorkflowSHA("workspace")
			if mode == "absent" || mode == "absent_sidecar" {
				if mode == "absent_sidecar" {
					if e = os.WriteFile(path+"-wal", nil, 0600); e != nil {
						t.Fatal(e)
					}
				}
				e = RequireColdGoalDAGParentWorkflowHistoryClearV1(t.Context(), path, nil, hash)
				if (mode == "absent") != (e == nil) {
					t.Fatal("unexpected absent decision", e)
				}
				if _, e = os.Lstat(path); !os.IsNotExist(e) {
					t.Fatal("cold helper created DB", e)
				}
				return
			}
			store, e := Open(path)
			if e != nil {
				t.Fatal(e)
			}
			count := 1
			if mode == "cap" {
				count = goalDAGParentMaxDefinitionsV1 + 1
			}
			for i := 0; i < count; i++ {
				scope := hash
				if mode == "foreign_definition" {
					scope = dagParentWorkflowSHA("different workspace")
				}
				ref := workflow.DefinitionRef{ID: workflow.DefinitionID(fmt.Sprintf("fixture_%d", i)), Revision: 1, Artifact: contract.Ref{SHA256: dagParentWorkflowSHA("definition"), Bytes: 10, MediaType: "application/json"}}
				if e = store.SaveDefinition(t.Context(), scope, ref, 0); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "orphan_event" {
				appendCreated(t, store, workflow.NewID(), hash)
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			if mode == "unknown_schema" {
				db, e := sql.Open("sqlite", sqliteDSN(path, "mode=rw"))
				if e != nil {
					t.Fatal(e)
				}
				if _, e = db.ExecContext(t.Context(), `CREATE TABLE unknown_parent_workflow(body BLOB)`); e != nil {
					_ = db.Close()
					t.Fatal(e)
				}
				if e = db.Close(); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "saved_plan_empty_sidecars" || mode == "nonempty_wal" {
				wal := []byte(nil)
				if mode == "nonempty_wal" {
					wal = []byte("pending synthetic redo")
				}
				if e = os.WriteFile(path+"-wal", wal, 0600); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path+"-shm", make([]byte, 32768), 0600); e != nil {
					t.Fatal(e)
				}
			}
			pin, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "identity" {
				if e = os.Rename(path, path+".synthetic-original"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, before, pin.Mode().Perm()); e != nil {
					t.Fatal(e)
				}
			}
			e = RequireColdGoalDAGParentWorkflowHistoryClearV1(t.Context(), path, pin, hash)
			if (mode == "saved_plan" || mode == "saved_plan_empty_sidecars") != (e == nil) {
				t.Fatal("unexpected Workflow history decision", e)
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("cold helper changed Workflow DB", e)
			}
			if mode != "identity" {
				info, e := os.Lstat(path)
				if e != nil || !os.SameFile(pin, info) || !pin.ModTime().Equal(info.ModTime()) {
					t.Fatal("cold helper changed identity", e)
				}
			}
		})
	}
}
