package sqlite

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
)

func TestTaskCoordinatorSourceV1ExactCold(t *testing.T) {
	f := newAggregateSQLiteFixtureV1(t)
	ctx := t.Context()
	ordinary, e := task.New(f.parent.WorkspaceHash, task.Definition{Goal: "Original ordinary unassigned task", Acceptance: []string{"Original check"}}, time.Unix(10, 0).UTC())
	if e != nil {
		t.Fatal(e)
	}
	if e = f.store.Create(ctx, ordinary); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	got, e := ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, ordinary.ID, ordinary.WorkspaceHash, ordinary.Revision)
	if e != nil || !reflect.DeepEqual(ordinary, got) {
		t.Fatal(got, e)
	}
	after, e := os.ReadFile(f.path)
	if e != nil || !bytes.Equal(raw, after) {
		t.Fatal("cold changed task DB")
	}
	if _, e = ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, ordinary.ID, ordinary.WorkspaceHash, ordinary.Revision+1); !errors.Is(e, task.ErrConflict) {
		t.Fatal("wrong revision", e)
	}
	if _, e = ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, ordinary.ID, decisionTaskSHA("foreign workspace"), ordinary.Revision); !errors.Is(e, task.ErrConflict) {
		t.Fatal("wrong scope", e)
	}
	ordinaryRaw := f.raw(t, ordinary.ID)
	// Assignment existence alone must refuse, without interpreting even malformed
	// or oversized assignment bytes.
	if _, e = f.store.db.ExecContext(ctx, "INSERT INTO assignments(task_id,id,run_id,task_revision,body) VALUES(?,?,?,?,?)", ordinary.ID, domain.NewID("assignment"), domain.NewRunID(), ordinary.Revision, bytes.Repeat([]byte("x"), taskCoordinatorSourceMaxBytesV1+1)); e != nil {
		t.Fatal(e)
	}
	if _, e = ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, ordinary.ID, ordinary.WorkspaceHash, ordinary.Revision); !errors.Is(e, task.ErrConflict) {
		t.Fatal("assignment presence accepted", e)
	}
	if _, e = f.store.db.ExecContext(ctx, "DELETE FROM assignments WHERE task_id=?", ordinary.ID); e != nil {
		t.Fatal(e)
	}
	for _, bad := range [][]byte{[]byte(`{}`), bytes.Repeat([]byte("x"), taskCoordinatorSourceMaxBytesV1+1), append(append([]byte(nil), ordinaryRaw[:len(ordinaryRaw)-1]...), []byte(`,"unknown":"opaque"}`)...)} {
		if _, e = f.store.db.ExecContext(ctx, "UPDATE tasks SET body=? WHERE id=?", bad, ordinary.ID); e != nil {
			t.Fatal(e)
		}
		if _, e = ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, ordinary.ID, ordinary.WorkspaceHash, ordinary.Revision); !errors.Is(e, task.ErrConflict) {
			t.Fatal("bounded canonical row accepted", e)
		}
	}
	if _, e = f.store.db.ExecContext(ctx, "UPDATE tasks SET body=? WHERE id=?", ordinaryRaw, ordinary.ID); e != nil {
		t.Fatal(e)
	}
	// The old actual aggregate cold reader proves child pins and therefore changes
	// outcome if a child is missing. The new ordinary-only reader rejects the
	// same selected schema8 parent before reading child facts, in both cases.
	completed, e := f.commit(t)
	if e != nil {
		t.Fatal(e)
	}
	old, _, e := ReadColdTask(ctx, f.path, completed.ID)
	if e != nil || old.SchemaVersion != task.GoalAggregateAcceptedSchemaVersionV1 {
		t.Fatal("old healthy child-proof cold read", e)
	}
	if _, e = ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, completed.ID, completed.WorkspaceHash, completed.Revision); !errors.Is(e, task.ErrConflict) {
		t.Fatal("special aggregate accepted", e)
	}
	if _, e = f.store.db.ExecContext(ctx, "DELETE FROM tasks WHERE id=?", f.children[0].ID); e != nil {
		t.Fatal(e)
	}
	if _, _, e = ReadColdTask(ctx, f.path, completed.ID); e == nil {
		t.Fatal("old cold did not inspect child pins")
	}
	if _, e = ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, completed.ID, completed.WorkspaceHash, completed.Revision); !errors.Is(e, task.ErrConflict) {
		t.Fatal("special parent depended on child status", e)
	}
	got, e = ReadColdOrdinaryUnassignedTaskV1(ctx, f.path, ordinary.ID, ordinary.WorkspaceHash, ordinary.Revision)
	if e != nil || !reflect.DeepEqual(ordinary, got) {
		t.Fatal("unrelated aggregate corruption affected exact ordinary source", got, e)
	}
}
