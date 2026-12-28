package sqlite

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

func TestCoordinatorJoinProgressExactCASV1(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tasks.db")
	store, e := Open(ctx, path, false)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	workspace := "sha256:" + strings.Repeat("a", 64)
	prior, e := task.New(workspace, task.Definition{Goal: "Original task", Acceptance: []string{"Actual fixed criterion"}}, now)
	if e != nil {
		t.Fatal(e)
	}
	if e = prior.RecordProgress(task.Progress{Summary: "Original user progress", Remaining: []string{"Actual fixed criterion"}}); e != nil {
		t.Fatal(e)
	}
	other, e := task.New(workspace, task.Definition{Goal: "Unrelated task", Acceptance: []string{"Independent fact"}}, now)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Create(ctx, prior); e != nil {
		t.Fatal(e)
	}
	if e = store.Create(ctx, other); e != nil {
		t.Fatal(e)
	}
	if _, e = store.db.ExecContext(ctx, guardIssueSource); e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	store, e = OpenExistingPinned(ctx, path, pin)
	if e != nil {
		t.Fatal(e)
	}
	summary := prior.Progress.Summary + "\n\nExact reviewed historical input"
	guardCalls := 0
	guard := func() error {
		guardCalls++
		if guardCalls == 2 {
			return errors.New("real precommit proof refused")
		}
		return nil
	}
	if _, e = store.CommitCoordinatorJoinProgressV1(ctx, prior, summary, time.Now().UTC(), guard); e == nil || guardCalls != 2 {
		t.Fatal("rollback guard not effective", e, guardCalls)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(raw, before) {
		t.Fatal("failed guard changed DB", e)
	}
	store, e = OpenExistingPinned(ctx, path, pin)
	if e != nil {
		t.Fatal(e)
	}
	okGuard := func() error { return nil }
	if _, e = store.CommitCoordinatorJoinProgressV1(ctx, prior, "Replacement, not append", time.Now().UTC(), okGuard); e == nil {
		t.Fatal("replacement accepted")
	}
	next, e := store.CommitCoordinatorJoinProgressV1(ctx, prior, summary, time.Now().UTC(), okGuard)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.CommitCoordinatorJoinProgressV1(ctx, prior, summary, time.Now().UTC(), okGuard); e == nil {
		t.Fatal("stale same revision accepted")
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	current, assigned, e := ReadColdCoordinatorJoinProgressV1(ctx, path, pin, prior.ID, workspace)
	want := prior
	want.UpdatedAt = next.UpdatedAt
	want.Revision++
	want.Progress.Summary = summary
	if e != nil || assigned || !reflect.DeepEqual(current, want) || !reflect.DeepEqual(next, want) {
		t.Fatal(current, e)
	}
	unchanged, _, e := ReadColdTask(ctx, path, other.ID)
	if e != nil || !reflect.DeepEqual(unchanged, other) {
		t.Fatal("other row changed", unchanged, e)
	}
	store, e = Open(ctx, path, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.db.ExecContext(ctx, `CREATE TRIGGER unexpected AFTER UPDATE ON tasks BEGIN UPDATE tasks SET revision=revision+1 WHERE id<>NEW.id; END`); e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	before, e = os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if store, e = OpenExistingPinned(ctx, path, pin); e == nil {
		store.Close()
		t.Fatal("unexpected actual update trigger enabled")
	}
	if _, _, e = ReadColdCoordinatorJoinProgressV1(ctx, path, pin, prior.ID, workspace); e == nil {
		t.Fatal("unknown schema cold accepted")
	}
	raw, e = os.ReadFile(path)
	if e != nil || !bytes.Equal(raw, before) {
		t.Fatal("schema rejection changed DB")
	}
}
