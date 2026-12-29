package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

var coldWorkflowWorkspaceV1 = "sha256:" + strings.Repeat("a", 64)

type coldWorkflowFixtureV1 struct {
	path          string
	id, unrelated workflow.ID
	events        []workflow.Event
}

func newColdWorkflowFixtureV1(t *testing.T) coldWorkflowFixtureV1 {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := coldWorkflowFixtureV1{path: filepath.Join(dir, "workflow.db"), id: workflow.NewID(), unrelated: workflow.NewID()}
	store, err := Open(f.path)
	if err != nil {
		t.Fatal(err)
	}
	f.events = appendCreated(t, store, f.id, coldWorkflowWorkspaceV1)
	event, err := store.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: f.id, WorkspaceHash: coldWorkflowWorkspaceV1, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "prepare"})})
	if err != nil {
		t.Fatal(err)
	}
	f.events = append(f.events, event)
	appendCreated(t, store, f.unrelated, coldWorkflowWorkspaceV1)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}

func coldWorkflowSnapshotV1(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		s := fmt.Sprintf("%v|%v", i.Mode(), i.ModTime())
		if i.Mode().IsRegular() {
			payload, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			s += fmt.Sprintf("|%x", sha256.Sum256(payload))
		}
		if i.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			s += "|" + target
		}
		out[path] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func coldWorkflowInfoV1(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}
func coldWorkflowEditV1(t *testing.T, f coldWorkflowFixtureV1, sqlText string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteDSN(f.path, "mode=rw"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(sqlText, args...)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestColdWorkflowChainV1SelectedOriginal(t *testing.T) {
	f := newColdWorkflowFixtureV1(t)
	// 另一个工作流被篡改；只读选定链不能检查/读取其他工作流作为授权。
	coldWorkflowEditV1(t, f, "UPDATE workflow_events SET payload_json=? WHERE workflow_id=?", []byte(`{"malformed":true}`), f.unrelated)
	expected := coldWorkflowInfoV1(t, f.path)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	current, err := ReadColdWorkflowChainV1(t.Context(), f.path, expected, coldWorkflowWorkspaceV1, f.id, nil)
	if err != nil || current.Snapshot == nil || current.Snapshot.WorkflowID != f.id || current.Snapshot.WorkspaceHash != coldWorkflowWorkspaceV1 || current.Head.Sequence != 2 || current.Head.EventHash != f.events[1].EventHash || len(current.Events) != 2 {
		t.Fatal(current, err)
	}
	for i, event := range current.Events {
		if event.EventID != f.events[i].EventID || event.EventHash != f.events[i].EventHash || !event.OccurredAt.Equal(f.events[i].OccurredAt) {
			t.Fatal("original identity lost")
		}
	}
	again, err := ReadColdWorkflowChainV1(t.Context(), f.path, expected, coldWorkflowWorkspaceV1, f.id, &current.Head)
	if err != nil || !reflect.DeepEqual(current, again) {
		t.Fatal("exact pinned read drift", err)
	}
	if _, err := ReadColdWorkflowChainV1(t.Context(), f.path, expected, coldWorkflowWorkspaceV1, f.unrelated, nil); err == nil {
		t.Fatal("tampered selected chain accepted")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("cold read changed filesystem")
	}
}

func TestColdWorkflowChainV1RejectsScopeHeadAndAbsence(t *testing.T) {
	f := newColdWorkflowFixtureV1(t)
	info := coldWorkflowInfoV1(t, f.path)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	for _, r := range []struct {
		name, scope string
		id          workflow.ID
		head        *ColdWorkflowHeadV1
		want        error
	}{
		{"wrong scope", "sha256:" + strings.Repeat("b", 64), f.id, nil, workflow.ErrConflict},
		{"missing chain", coldWorkflowWorkspaceV1, workflow.NewID(), nil, sql.ErrNoRows},
		{"old prefix", coldWorkflowWorkspaceV1, f.id, &ColdWorkflowHeadV1{1, f.events[0].EventHash}, workflow.ErrConflict},
		{"wrong head", coldWorkflowWorkspaceV1, f.id, &ColdWorkflowHeadV1{2, strings.Repeat("b", 64)}, workflow.ErrConflict},
		{"partial head", coldWorkflowWorkspaceV1, f.id, &ColdWorkflowHeadV1{Sequence: 2}, workflow.ErrConflict},
		{"bad id", coldWorkflowWorkspaceV1, "../bad", nil, workflow.ErrConflict},
	} {
		t.Run(r.name, func(t *testing.T) {
			got, err := ReadColdWorkflowChainV1(t.Context(), f.path, info, r.scope, r.id, r.head)
			if !errors.Is(err, r.want) || !reflect.DeepEqual(got, ColdWorkflowChainV1{}) {
				t.Fatal(got, err)
			}
		})
	}
	absent := filepath.Join(filepath.Dir(f.path), "absent.db")
	if got, err := ReadColdWorkflowChainV1(t.Context(), absent, info, coldWorkflowWorkspaceV1, f.id, nil); err == nil || !reflect.DeepEqual(got, ColdWorkflowChainV1{}) {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadColdWorkflowChainV1(ctx, f.path, info, coldWorkflowWorkspaceV1, f.id, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("failed cold read changed filesystem")
	}
}

func TestColdWorkflowChainV1RejectsDamagedStorage(t *testing.T) {
	for _, r := range []struct {
		name, sql string
		args      func(coldWorkflowFixtureV1) []any
	}{
		{"corrupt hash", `UPDATE workflow_events SET event_hash=? WHERE workflow_id=? AND seq=2`, func(f coldWorkflowFixtureV1) []any { return []any{strings.Repeat("b", 64), f.id} }},
		{"corrupt row", `UPDATE workflow_events SET occurred_at='broken' WHERE workflow_id=? AND seq=2`, func(f coldWorkflowFixtureV1) []any { return []any{f.id} }},
		{"wrong schema", `PRAGMA user_version=99`, func(coldWorkflowFixtureV1) []any { return nil }},
		{"missing migration", `DELETE FROM schema_migrations WHERE version=2`, func(coldWorkflowFixtureV1) []any { return nil }},
		{"wrong migration", `UPDATE schema_migrations SET sha256='wrong' WHERE version=1`, func(coldWorkflowFixtureV1) []any { return nil }},
		{"oversized payload", `UPDATE workflow_events SET payload_json=zeroblob(?) WHERE workflow_id=? AND seq=2`, func(f coldWorkflowFixtureV1) []any { return []any{coldWorkflowMaxEventBytesV1 + 1, f.id} }},
	} {
		t.Run(r.name, func(t *testing.T) {
			f := newColdWorkflowFixtureV1(t)
			coldWorkflowEditV1(t, f, r.sql, r.args(f)...)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
			got, err := ReadColdWorkflowChainV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, f.id, nil)
			if err == nil || !reflect.DeepEqual(got, ColdWorkflowChainV1{}) {
				t.Fatal("corruption accepted", got, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
				t.Fatal("corrupt store changed")
			}
		})
	}
}

func TestColdWorkflowChainV1SidecarAndPhysicalPin(t *testing.T) {
	for _, name := range []string{"nonempty WAL", "rollback journal", "orphan SHM", "symlink WAL", "symlink db", "replaced db", "old file metadata", "empty pinned WAL and SHM"} {
		t.Run(name, func(t *testing.T) {
			f := newColdWorkflowFixtureV1(t)
			expected := coldWorkflowInfoV1(t, f.path)
			path := f.path
			accept := false
			switch name {
			case "nonempty WAL":
				if err := os.WriteFile(path+"-wal", []byte("hot pending fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "rollback journal":
				if err := os.WriteFile(path+"-journal", nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "orphan SHM":
				if err := os.WriteFile(path+"-shm", []byte("stale sidecar"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink WAL":
				if err := os.Symlink(path, path+"-wal"); err != nil {
					t.Fatal(err)
				}
			case "symlink db":
				path = filepath.Join(filepath.Dir(path), "alias.db")
				if err := os.Symlink(f.path, path); err != nil {
					t.Fatal(err)
				}
			case "replaced db":
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "old file metadata":
				if err := os.Chmod(path, expected.Mode().Perm()^0200); err != nil {
					t.Fatal(err)
				}
			case "empty pinned WAL and SHM":
				accept = true
				if err := os.WriteFile(path+"-wal", nil, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path+"-shm", []byte("synthetic stale shm"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
			got, err := ReadColdWorkflowChainV1(t.Context(), path, expected, coldWorkflowWorkspaceV1, f.id, nil)
			if accept {
				if err != nil || got.Head.Sequence != 2 {
					t.Fatal(got, err)
				}
			} else if err == nil || !reflect.DeepEqual(got, ColdWorkflowChainV1{}) {
				t.Fatal("unsafe pin accepted", got, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
				t.Fatal("cold sidecar or filesystem changed")
			}
		})
	}
}

func TestColdWorkflowChainV1RealWALAndLegacySchema(t *testing.T) {
	t.Run("real committed WAL rejected until original owner closes", func(t *testing.T) {
		f := newColdWorkflowFixtureV1(t)
		store, err := Open(f.path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		appendCreated(t, store, workflow.NewID(), coldWorkflowWorkspaceV1)
		wal := coldWorkflowInfoV1(t, f.path+"-wal")
		if wal.Size() == 0 {
			t.Fatal("fixture did not create actual nonempty SQLite WAL")
		}
		before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
		if got, err := ReadColdWorkflowChainV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, f.id, nil); err == nil || !reflect.DeepEqual(got, ColdWorkflowChainV1{}) {
			t.Fatal("real hot WAL read accepted", got, err)
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
			t.Fatal("cold reader altered real hot sidecars")
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		before = coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
		got, err := ReadColdWorkflowChainV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, f.id, nil)
		if err != nil || got.Head.EventHash != f.events[1].EventHash {
			t.Fatal("original checkpointed read", got, err)
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
			t.Fatal("cold reader changed settled store")
		}
	})
	t.Run("legacy event-only schema no migration", func(t *testing.T) {
		f := newColdWorkflowFixtureV1(t)
		coldWorkflowEditV1(t, f, `DROP TABLE workflow_definitions; DELETE FROM schema_migrations WHERE version=2; PRAGMA user_version=1`)
		before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
		got, err := ReadColdWorkflowChainV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, f.id, nil)
		if err != nil || got.Head.Sequence != 2 {
			t.Fatal(got, err)
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
			t.Fatal("legacy schema migrated")
		}
	})
	t.Run("valid hashes invalid transition", func(t *testing.T) {
		f := newColdWorkflowFixtureV1(t)
		bad := f.events[1]
		bad.Payload = mustPayload(t, workflow.StepStartedPayload{StepID: "not-declared"})
		var err error
		bad.EventHash, err = workflow.ComputeEventHash(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := workflow.VerifyChain([]workflow.Event{f.events[0], bad}); err != nil {
			t.Fatal("fixture hash should be valid", err)
		}
		coldWorkflowEditV1(t, f, `UPDATE workflow_events SET payload_json=?,event_hash=? WHERE workflow_id=? AND seq=2`, []byte(bad.Payload), bad.EventHash, f.id)
		before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
		got, err := ReadColdWorkflowChainV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, f.id, nil)
		if !errors.Is(err, ErrPersistedContent) || !reflect.DeepEqual(got, ColdWorkflowChainV1{}) {
			t.Fatal("hash-valid invalid transition accepted", got, err)
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
			t.Fatal("invalid replay mutated state")
		}
	})
}
