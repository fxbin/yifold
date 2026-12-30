package sqlite

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

var b269Workspace = "sha256:" + strings.Repeat("a", 64)

func b269Fixture(t *testing.T) (string, domain.Event, domain.Event) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "runs.db")
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	run := domain.NewRunID()
	first, e := j.Append(t.Context(), 0, domain.EventDraft{RunID: run, WorkspaceHash: b269Workspace, Type: domain.EventRunCreated, Payload: []byte(`{"task":"synthetic","workspace":"."}`)})
	if e != nil {
		t.Fatal(e)
	}
	second, e := j.Append(t.Context(), 1, domain.EventDraft{RunID: run, WorkspaceHash: b269Workspace, Type: domain.EventRunStarted})
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	return path, first, second
}
func b269Pin(t *testing.T, path string) os.FileInfo {
	t.Helper()
	i, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	return i
}
func b269Snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		i, e := d.Info()
		if e != nil {
			return e
		}
		value := i.Mode().String() + i.ModTime().UTC().String()
		if i.Mode()&os.ModeSymlink != 0 {
			target, e := os.Readlink(path)
			if e != nil {
				return e
			}
			value += target
		} else if i.Mode().IsRegular() {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			value += fmt.Sprintf("%x", sha256.Sum256(b))
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		out[rel] = value
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func TestVerifiedProcedureBirthColdGlobalAbsenceB269(t *testing.T) {
	path, first, second := b269Fixture(t)
	pin := b269Pin(t, path)
	stable := b269Snapshot(t, filepath.Dir(path))
	if e := RequireColdVerifiedProcedureBirthAbsenceV1(t.Context(), path, pin, b269Workspace, domain.NewRunID(), domain.NewID("evt")); e != nil {
		t.Fatal("exact absent coordinates unavailable", e)
	}
	for _, q := range []struct {
		r domain.RunID
		e string
	}{{first.RunID, domain.NewID("evt")}, {domain.NewRunID(), first.EventID}, {domain.NewRunID(), second.EventID}} {
		if e := RequireColdVerifiedProcedureBirthAbsenceV1(t.Context(), path, pin, b269Workspace, q.r, q.e); !errors.Is(e, ErrConflict) {
			t.Fatal("occupied independent coordinate accepted", e)
		}
	}
	if !reflect.DeepEqual(stable, b269Snapshot(t, filepath.Dir(path))) || !os.SameFile(pin, b269Pin(t, path)) {
		t.Fatal("cold absence mutated original DB or sidecars")
	}
}
func TestVerifiedProcedureBirthColdAbsenceDriftB269(t *testing.T) {
	for _, name := range []string{"wrong scope", "invalid Run ID", "invalid event ID", "canceled", "missing", "same bytes replacement", "alias", "WAL", "empty WAL", "SHM", "rollback", "wrong schema", "missing index", "trigger", "unknown table", "writable mode", "foreign workspace", "empty journal"} {
		t.Run(name, func(t *testing.T) {
			path, _, _ := b269Fixture(t)
			root := filepath.Dir(path)
			pin := b269Pin(t, path)
			workspace, run, event := b269Workspace, domain.NewRunID(), domain.NewID("evt")
			ctx := t.Context()
			switch name {
			case "wrong scope":
				workspace = "sha256:" + strings.Repeat("b", 64)
			case "invalid Run ID":
				run = "queue"
			case "invalid event ID":
				event = "not-a-native-id"
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "missing":
				path = filepath.Join(root, "absent.db")
			case "same bytes replacement":
				body, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path+".new", body, pin.Mode().Perm()); e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path+".new", path); e != nil {
					t.Fatal(e)
				}
			case "alias":
				if runtime.GOOS == "windows" {
					t.Skip("symlink fixture requires native permissions")
				}
				alias := filepath.Join(root, "alias.db")
				if e := os.Symlink(path, alias); e != nil {
					t.Fatal(e)
				}
				path = alias
			case "WAL":
				if e := os.WriteFile(path+"-wal", []byte("occupied"), 0600); e != nil {
					t.Fatal(e)
				}
			case "empty WAL":
				if e := os.WriteFile(path+"-wal", nil, 0600); e != nil {
					t.Fatal(e)
				}
			case "writable mode":
				if runtime.GOOS == "windows" {
					t.Skip("native file mode fixture")
				}
				if e := os.Chmod(path, 0666); e != nil {
					t.Fatal(e)
				}
				pin = b269Pin(t, path)
			case "SHM":
				if e := os.WriteFile(path+"-shm", []byte{}, 0600); e != nil {
					t.Fatal(e)
				}
			case "rollback":
				if e := os.WriteFile(path+"-journal", []byte{}, 0600); e != nil {
					t.Fatal(e)
				}
			default:
				j, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				var q string
				switch name {
				case "wrong schema":
					q = "PRAGMA user_version=2"
				case "missing index":
					q = "DROP INDEX events_by_workspace_run"
				case "trigger":
					q = "CREATE TRIGGER foreign_trigger AFTER INSERT ON events BEGIN SELECT 1; END"
				case "unknown table":
					q = "CREATE TABLE unknown_records(x TEXT)"
				case "empty journal":
					q = "DELETE FROM events"
				case "foreign workspace":
					_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: "sha256:" + strings.Repeat("b", 64), Type: domain.EventRunCreated, Payload: []byte(`{"task":"synthetic foreign","workspace":"."}`)})
				}
				if q != "" {
					_, e = j.db.Exec(q)
				}
				if e != nil {
					t.Fatal(e)
				}
				if e = j.Close(); e != nil {
					t.Fatal(e)
				}
				pin = b269Pin(t, path)
			}
			stable := b269Snapshot(t, root)
			if e := RequireColdVerifiedProcedureBirthAbsenceV1(ctx, path, pin, workspace, run, event); e == nil {
				t.Fatal("unknown/occupied cold proof admitted")
			}
			if !reflect.DeepEqual(stable, b269Snapshot(t, root)) {
				t.Fatal("failed cold probe changed state")
			}
		})
	}
}

func TestVerifiedProcedureBirthColdKnownRecoveryTableB269(t *testing.T) {
	path, _, _ := b269Fixture(t)
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	// Same optional native recovery-fence shape, no simulated operation or
	// authority in this test.
	_, e = j.db.Exec(`CREATE TABLE IF NOT EXISTS host_recovery_fences (
		workspace_hash TEXT NOT NULL, run_id TEXT NOT NULL, operation_id TEXT NOT NULL,
		started_hash TEXT NOT NULL, actor TEXT NOT NULL, generation INTEGER NOT NULL,
		reconciled_hash TEXT NOT NULL,
		PRIMARY KEY (run_id, operation_id),
		CHECK ((generation = 1 AND reconciled_hash = '') OR
		       (generation = 2 AND length(reconciled_hash) = 64))
	)`)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	stable := b269Snapshot(t, filepath.Dir(path))
	if e = RequireColdVerifiedProcedureBirthAbsenceV1(t.Context(), path, b269Pin(t, path), b269Workspace, domain.NewRunID(), domain.NewID("evt")); e != nil {
		t.Fatal("known exact optional recovery table denied", e)
	}
	if !reflect.DeepEqual(stable, b269Snapshot(t, filepath.Dir(path))) {
		t.Fatal("optional schema cold read changed files")
	}
}
