package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

func TestExistingJournalRWExactHeadV1(t *testing.T) {
	ctx := context.Background()
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(parent, "runs.db")
	if j, e := OpenExistingReadWriteContext(ctx, path, nil); e == nil || j != nil {
		t.Fatal("missing DB opened")
	}
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("missing DB created", e)
	}
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	r := domain.NewRunID()
	first, e := j.Append(ctx, 0, domain.EventDraft{RunID: r, WorkspaceHash: "workspace", Type: domain.EventRunCreated, Payload: []byte("{\"task\":\"answer\",\"workspace\":\"/workspace\"}")})
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	j, e = OpenExistingReadWriteContext(ctx, path, info)
	if e != nil {
		t.Fatal(e)
	}
	draft := domain.EventDraft{RunID: r, WorkspaceHash: "workspace", Type: domain.EventRunStarted}
	if _, e = j.AppendExactHead(ctx, first.Seq, strings.Repeat("a", 64), draft); !errors.Is(e, ErrConflict) {
		t.Fatal("wrong head accepted", e)
	}
	ev, e := j.Load(ctx, r)
	if e != nil || !reflect.DeepEqual(ev, []domain.Event{first}) {
		t.Fatal("wrong head mutated")
	}
	added, e := j.AppendExactHead(ctx, first.Seq, first.EventHash, draft)
	if e != nil || added.PrevHash != first.EventHash || added.Seq != 2 {
		t.Fatal(added, e)
	}
	if _, e = j.AppendExactHead(ctx, first.Seq, first.EventHash, draft); !errors.Is(e, ErrConflict) {
		t.Fatal("stale replay admitted", e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	now, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, now) {
		t.Fatal("DB rebound")
	}
	// 原真实DB移动后，旧原inode证明不能创建缺失路径或跟随符号链接。
	moved := filepath.Join(parent, "moved.db")
	if e = os.Rename(path, moved); e != nil {
		t.Fatal(e)
	}
	if j, e := OpenExistingReadWriteContext(ctx, path, info); e == nil || j != nil {
		t.Fatal("removed original path opened")
	}
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("original path unexpectedly recreated", e)
	}
	if runtime.GOOS != "windows" {
		if e = os.Symlink(moved, path); e != nil {
			t.Fatal(e)
		}
		if j, e := OpenExistingReadWriteContext(ctx, path, info); e == nil || j != nil {
			t.Fatal("alias opened")
		}
		if e = os.Remove(path); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.Rename(moved, path); e != nil {
		t.Fatal(e)
	}
	// Actual fixture-only schema mutation before invocation, not by new opener.
	for _, tc := range []struct {
		change  string
		version int
		hash    string
	}{
		{"PRAGMA user_version=0", 0, "yifold-schema-v1-event-journal"},
		{"UPDATE schema_migrations SET sha256='incorrect'", 1, "incorrect"},
	} {
		change := tc.change
		d, e := sql.Open("sqlite", path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = d.Exec(change); e != nil {
			t.Fatal(e)
		}
		d.Close()
		if j, e := OpenExistingReadWriteContext(ctx, path, info); e == nil || j != nil {
			t.Fatal("drifted DB admitted", change)
		}
		// Restore only test-owned DB to independently exercise next negative.
		d, e = sql.Open("sqlite", path)
		if e != nil {
			t.Fatal(e)
		}
		var version int
		var hash string
		if e = d.QueryRow("PRAGMA user_version").Scan(&version); e != nil || version != tc.version {
			t.Fatal("opener migrated version after rejected schema", version, e)
		}
		if e = d.QueryRow("SELECT sha256 FROM schema_migrations WHERE version=1").Scan(&hash); e != nil || hash != tc.hash {
			t.Fatal("opener repaired migration after rejection", hash, e)
		}
		if _, e = d.Exec("PRAGMA user_version=1; UPDATE schema_migrations SET sha256='yifold-schema-v1-event-journal'"); e != nil {
			t.Fatal(e)
		}
		d.Close()
	}
}
