package sqlite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

func TestGoalDAGParentTaskHistoryColdV1(t *testing.T) {
	for _, mode := range []string{"clean", "bound", "assigned", "foreign", "unknown", "bad_row", "cap"} {
		t.Run(mode, func(t *testing.T) {
			store, path, parent, _ := dagChildFixtureV1(t)
			ctx := t.Context()
			digest, e := task.GoalDAGChildTaskDigestV1(parent)
			if e != nil {
				t.Fatal(e)
			}
			workspace := parent.WorkspaceHash
			if mode == "foreign" {
				workspace = dagChildSHA("foreign workspace")
			}
			other, e := task.New(workspace, task.Definition{Goal: "Unrelated synthetic local candidate", Criteria: []contract.AcceptanceCriterion{{ID: "other", Statement: "Check fixture", Required: true, Checks: []string{"check"}}}}, time.Unix(1, 0).UTC())
			if e != nil {
				t.Fatal(e)
			}
			if e = store.Create(ctx, other); e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "bound":
				b := task.WorkflowBinding{WorkflowID: "wf_legacy_fixture", DefinitionID: "wfl_task_plan_" + string(other.ID), DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: dagChildSHA("legacy plan"), Bytes: 1, MediaType: "application/json"}, ConfigFingerprint: dagChildSHA("cfg"), AuthorizedRevision: other.Revision, MaxModelRequests: 1, ReviewedPlanDigest: dagChildSHA("review")}
				if e = other.PrepareWorkflow(b); e != nil {
					t.Fatal(e)
				}
				if e = store.Commit(ctx, other, nil); e != nil {
					t.Fatal(e)
				}
			case "assigned":
				a := task.Assignment{ID: "test", Revision: other.Revision, RunID: "test-run", SessionID: "test-session", CreationEventID: "test-created", ConfigFingerprint: dagChildSHA("cfg"), CreatedAt: other.UpdatedAt}
				if e = store.Commit(ctx, other, &a); e != nil {
					t.Fatal(e)
				}
			case "unknown":
				if _, e = store.db.ExecContext(ctx, `CREATE TABLE unknown_dag_parent(body BLOB)`); e != nil {
					t.Fatal(e)
				}
			case "bad_row":
				other.Definition.Goal = ""
				corrupt, e := json.Marshal(other)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = store.db.ExecContext(ctx, `UPDATE tasks SET body=? WHERE id=?`, corrupt, other.ID); e != nil {
					t.Fatal(e)
				}

			case "cap":
				tx, e := store.db.BeginTx(ctx, nil)
				if e != nil {
					t.Fatal(e)
				}
				for i := 0; i < goalDAGParentMaxTaskRowsV1; i++ {
					next, e := task.New(workspace, task.Definition{Goal: fmt.Sprintf("Synthetic fixture %d", i), Acceptance: []string{"Check fixture"}}, time.Unix(1, 0).UTC())
					if e != nil {
						t.Fatal(e)
					}
					raw, e := json.Marshal(next)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = tx.ExecContext(ctx, `INSERT INTO tasks(id,revision,body) VALUES(?,?,?)`, next.ID, next.Revision, raw); e != nil {
						t.Fatal(e)
					}
				}
				if e = tx.Commit(); e != nil {
					t.Fatal(e)
				}
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			pin, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			e = RequireColdGoalDAGParentTaskHistoryClearV1(ctx, path, pin, parent.WorkspaceHash, parent.ID, parent.Revision, digest)
			if (mode == "clean") != (e == nil) {
				t.Fatal("unexpected history decision", e)
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("history scan changed DB", e)
			}
			info, e := os.Lstat(path)
			if e != nil || !os.SameFile(pin, info) || !pin.ModTime().Equal(info.ModTime()) {
				t.Fatal("history scan changed database identity", e)
			}
		})
	}
}
