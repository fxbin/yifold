//go:build darwin || linux

package sqlite

import (
	"context"
	"errors"
	"github.com/fxbin/yifold/internal/domain"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func b274Dir(t *testing.T) (string, os.FileInfo) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(dir)
	if e != nil {
		t.Fatal(e)
	}
	return dir, pin
}
func TestNativeSelectedJournalInitB274ActualThenPair(t *testing.T) {
	dir, pin := b274Dir(t)
	initialized, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, pin)
	if e != nil || initialized.File == nil || !os.SameFile(pin, initialized.Directory) {
		t.Fatal("actual exclusive initialize", e)
	}
	path := filepath.Join(dir, "runs.db")
	before := b263Disk(t, path)
	if _, e = InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, pin); e == nil {
		t.Fatal("adopted initialized slot")
	}
	if !reflect.DeepEqual(before, b263Disk(t, path)) {
		t.Fatal("repeat changed initialized bytes")
	}
	drafts, r := b263Drafts(t)
	born, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, initialized, drafts, r)
	if e != nil || born.Events[0].Seq != 1 || born.Events[1].Seq != 2 {
		t.Fatal("actual pair using initializer", e)
	}
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairV1(t.Context(), path, born.Pin, born.Events, r); e != nil {
		t.Fatal(e)
	}
}
func TestNativeSelectedJournalInitB274Drift(t *testing.T) {
	for _, kind := range []string{"existing", "case_alias", "wal", "shm", "journal", "symlink", "foreign_pin", "directory_alias", "wrong_mode", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			dir, pin := b274Dir(t)
			path := filepath.Join(dir, "runs.db")
			var protected string
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch kind {
			case "existing":
				protected = path
			case "case_alias":
				protected = filepath.Join(dir, "RUNS.DB")
			case "wal":
				protected = path + "-wal"
			case "shm":
				protected = path + "-shm"
			case "journal":
				protected = path + "-journal"
			case "symlink":
				other, _ := b274Dir(t)
				protected = filepath.Join(other, "sentinel")
				if e := os.Symlink(protected, path); e != nil {
					t.Fatal(e)
				}
			case "foreign_pin":
				_, pin = b274Dir(t)
			case "directory_alias":
				other, _ := b274Dir(t)
				alias := filepath.Join(other, "link")
				if e := os.Symlink(dir, alias); e != nil {
					t.Fatal(e)
				}
				dir = alias
			case "wrong_mode":
				if e := os.Chmod(dir, 0755); e != nil {
					t.Fatal(e)
				}
			case "canceled":
				cancel()
			}
			if protected != "" {
				if e := os.WriteFile(protected, []byte("protected"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			result, e := InitializeGoalDAGNativeSelectedBirthJournalV1(ctx, dir, pin)
			if e == nil || result.File != nil {
				t.Fatal("drift accepted", e)
			}
			if protected != "" {
				if got, e := os.ReadFile(protected); e != nil || string(got) != "protected" {
					t.Fatal("original overwritten", e)
				}
			}
			if kind != "existing" && kind != "case_alias" && kind != "symlink" {
				if _, e := os.Lstat(path); !os.IsNotExist(e) {
					t.Fatal("unexpected runs.db", e)
				}
			}
		})
	}
}
func TestNativeSelectedJournalInitB274UnknownNoRetry(t *testing.T) {
	for _, phase := range []string{"after_exclusive", "after_schema", "after_cold", "cancel_after_exclusive"} {
		t.Run(phase, func(t *testing.T) {
			dir, pin := b274Dir(t)
			path := filepath.Join(dir, "runs.db")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out, e := initializeGoalDAGNativeSelectedBirthJournalObservedV1(ctx, dir, pin, func(p string) error {
				if phase == "cancel_after_exclusive" && p == "after_exclusive" {
					cancel()
					return nil
				}
				if p == phase {
					return errors.New("unknown")
				}
				return nil
			})
			if !errors.Is(e, ErrGoalDAGNativeSelectedInitUnconfirmedV1) || out.File != nil {
				t.Fatal("unknown promoted", e)
			}
			file, e := os.Lstat(path)
			if e != nil || file.Mode() != 0600 {
				t.Fatal("original removed", e)
			}
			before := b263Disk(t, path)
			if _, e = InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, pin); e == nil {
				t.Fatal("unknown adopted")
			}
			after, e := os.Lstat(path)
			if e != nil || !os.SameFile(file, after) || !reflect.DeepEqual(before, b263Disk(t, path)) {
				t.Fatal("retry mutated original")
			}
		})
	}
}
func TestNativeSelectedJournalInitB274Concurrent(t *testing.T) {
	dir, pin := b274Dir(t)
	var wg sync.WaitGroup
	type result struct {
		pin GoalDAGNativeSelectedBirthPinV1
		err error
	}
	ch := make(chan result, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, pin)
			ch <- result{p, e}
		}()
	}
	wg.Wait()
	close(ch)
	success := 0
	for r := range ch {
		if r.err == nil && r.pin.File != nil {
			success++
		} else if r.err == nil || r.pin.File != nil {
			t.Fatal("bad concurrent receipt", r.err)
		}
	}
	if success != 1 {
		t.Fatal("exclusive winner count", success)
	}
}

func TestNativeSelectedJournalInitB274BoundaryDrift(t *testing.T) {
	for _, kind := range []string{"sidecar_after_exclusive", "foreign_run_after_cold"} {
		t.Run(kind, func(t *testing.T) {
			dir, pin := b274Dir(t)
			path := filepath.Join(dir, "runs.db")
			out, e := initializeGoalDAGNativeSelectedBirthJournalObservedV1(t.Context(), dir, pin, func(phase string) error {
				if kind == "sidecar_after_exclusive" && phase == "after_exclusive" {
					return os.WriteFile(path+"-wal", nil, 0600)
				}
				if kind == "foreign_run_after_cold" && phase == "after_cold" {
					j, e := Open(path)
					if e != nil {
						return e
					}
					_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: "synthetic", Type: domain.EventRunCreated, Payload: b263Payload(t, map[string]any{"task": "unrelated", "workspace": "/fixture"})})
					return errors.Join(e, j.Close())
				}
				return nil
			})
			if !errors.Is(e, ErrGoalDAGNativeSelectedInitUnconfirmedV1) || out.File != nil {
				t.Fatal("changed original promoted", e)
			}
			before := b263Disk(t, path)
			if _, e = InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, pin); e == nil {
				t.Fatal("changed original adopted")
			}
			if !reflect.DeepEqual(before, b263Disk(t, path)) {
				t.Fatal("retry modified original")
			}
		})
	}
}
