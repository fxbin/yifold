//go:build darwin || linux

package sqlite

import (
	"bufio"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// A killed original writer leaves actual nonempty WAL in an isolated temp DB.
// No opening of a user's DB, no provider and no Workflow authority fixture.
func TestB395LegacyWorkflowOriginalWriterChild(t *testing.T) {
	path := os.Getenv("YIFOLD_B395_TEST_DB")
	if path == "" {
		return
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = j.db.ExecContext(t.Context(), "PRAGMA wal_autocheckpoint=0"); e != nil {
		t.Fatal(e)
	}
	id := domain.NewRunID()
	hash := b329Digest("a")
	at := time.Now().UTC()
	drafts := [2]domain.EventDraft{
		{RunID: id, WorkspaceHash: hash, OccurredAt: at, Type: domain.EventRunCreated, Payload: json.RawMessage(`{"task":"ordinary","workspace":"/synthetic"}`)},
		{RunID: id, WorkspaceHash: hash, OccurredAt: at.Add(time.Millisecond), Type: domain.EventRunStarted, Payload: json.RawMessage(`{"invocation":"run"}`)},
	}
	if os.Getenv("YIFOLD_B395_TEST_SELECTED") == "1" {
		drafts, _ = b263Drafts(t)
		id = drafts[0].RunID
	}
	for i, d := range drafts {
		if _, e = j.Append(t.Context(), uint64(i), d); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = fmt.Fprintln(os.Stdout, "B395_READY "+string(id)); e != nil {
		t.Fatal(e)
	}
	for {
		time.Sleep(time.Second)
	}
}

type b395Fixture struct {
	path, workspace, lockPath string
	events                    []domain.Event
	pin                       LegacyWorkflowOriginalJournalPinV1
	lease                     *lock.Lock
	leasePin                  os.FileInfo
}

func b395Killed(t *testing.T, selected bool) b395Fixture {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "runs.db")
	cmd := exec.Command(os.Args[0], "-test.run=^TestB395LegacyWorkflowOriginalWriterChild$")
	opt := "0"
	if selected {
		opt = "1"
	}
	cmd.Env = append(os.Environ(), "YIFOLD_B395_TEST_DB="+path, "YIFOLD_B395_TEST_SELECTED="+opt)
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	line := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(stdout)
		for s.Scan() {
			if strings.HasPrefix(s.Text(), "B395_READY ") {
				line <- s.Text()
				return
			}
		}
		line <- ""
	}()
	var ready string
	select {
	case ready = <-line:
	case <-time.After(45 * time.Second):
		t.Fatal("child never became ready")
	}
	if !strings.HasPrefix(ready, "B395_READY ") {
		t.Fatal("child did not write original pair")
	}
	id := domain.RunID(strings.TrimPrefix(ready, "B395_READY "))
	if e = cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	if e = cmd.Wait(); e == nil {
		t.Fatal("expected killed/reaped original")
	}
	// This is the pre-existing original Workflow RO read, not a new generic
	// route. Its exact observed evidence is the proposed adapter input.
	j, e := OpenReadOnlyContext(t.Context(), path)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(t.Context(), id)
	ce := j.Close()
	if e != nil || ce != nil || len(events) != 2 {
		t.Fatal("original replay", len(events), e, ce)
	}
	workspace := events[0].WorkspaceHash
	lp := filepath.Join(dir, "workspace.lock")
	lease, e := lock.Acquire(lp)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = lease.Release() })
	lpin, e := os.Lstat(lp)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := ObserveLegacyWorkflowOriginalJournalPinV1(path)
	if e != nil || pin.WAL.Size() <= 0 {
		t.Fatal("killed original nonempty WAL not retained", e)
	}
	t.Logf("actual killed original db=%d WAL=%d SHM=%d seq=%d", pin.File.Size(), pin.WAL.Size(), pin.SHM.Size(), events[len(events)-1].Seq)
	return b395Fixture{path, workspace, lp, events, pin, lease, lpin}
}
func (f b395Fixture) require() error { return f.lease.RequireExistingPinned(f.lockPath, f.leasePin) }
func (f b395Fixture) open(t *testing.T) (*LegacyWorkflowOriginalPinnedJournalV1, error) {
	t.Helper()
	return OpenLegacyWorkflowOriginalPinnedJournalV1(t.Context(), f.path, f.pin, f.workspace, f.events, f.require)
}

func TestB395LegacyWorkflowOriginalKilledWAL(t *testing.T) {
	f := b395Killed(t, false)
	// Actual strict old observer remains unavailable; no generic fallback.
	found, marked, e := ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1(t.Context(), f.path, f.pin.File, f.workspace, f.events[0].RunID)
	if e == nil || found || marked {
		t.Fatal("old hot cold observer became permissive", found, marked, e)
	}
	o, e := f.open(t)
	if e != nil {
		t.Fatal("same original pinned recovery observation", e)
	}
	defer o.Close()
	j := o.JournalV1()
	if j == nil || o.RequireExactOriginalRunV1(t.Context(), f.workspace, f.events) != nil || o.connector.physicalConnects.Load() != 1 {
		t.Fatal("original proof not retained")
	}
	c, e := j.db.Conn(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Raw(func(any) error { return driver.ErrBadConn }); e == nil {
		t.Fatal("expected lost original physical connection")
	}
	_ = c.Close()
	if e = o.RequireExactOriginalRunV1(t.Context(), f.workspace, f.events); e == nil || o.connector.physicalConnects.Load() != 1 || o.JournalV1() != nil {
		t.Fatal("lost connection reopened", e)
	}
}

func TestB395LegacyWorkflowOriginalRejectsDrift(t *testing.T) {
	t.Run("known_selected", func(t *testing.T) {
		f := b395Killed(t, true)
		if !domain.HasRawGoalDAGNativeSelectedScopeMarkerV1(f.events) {
			t.Fatal("selected fixture missing")
		}
		if o, e := f.open(t); e == nil || o != nil {
			t.Fatal("selected obtained legacy observation", e)
		}
	})
	t.Run("wrong_valid_head", func(t *testing.T) {
		f := b395Killed(t, false)
		prior := f.events[1]
		ev, e := domain.NewEvent(domain.EventDraft{EventID: prior.EventID, RunID: prior.RunID, WorkspaceHash: prior.WorkspaceHash, OccurredAt: prior.OccurredAt, Type: prior.Type, Payload: json.RawMessage(`{"invocation":"different-original"}`)}, 2, f.events[0].EventHash)
		if e != nil {
			t.Fatal(e)
		}
		f.events[1] = ev
		if _, e = domain.Replay(f.events); e != nil {
			t.Fatal("test alternate head invalid", e)
		}
		if o, e := f.open(t); e == nil || o != nil {
			t.Fatal("wrong head accepted", e)
		}
	})
	t.Run("malformed_raw_after_open", func(t *testing.T) {
		f := b395Killed(t, false)
		o, e := f.open(t)
		if e != nil {
			t.Fatal(e)
		}
		defer o.Close()
		if _, e = o.journal.db.ExecContext(t.Context(), "UPDATE events SET payload_json=? WHERE run_id=? AND seq=1", []byte(`{"payload_version":1,"goal_dag_permission_route_v1":{"native_selected_scope":null}}`), f.events[0].RunID); e != nil {
			t.Fatal(e)
		}
		raw, e := o.journal.Load(t.Context(), f.events[0].RunID)
		if e != nil || !domain.HasRawGoalDAGNativeSelectedScopeMarkerV1(raw) {
			t.Fatal("fixture must retain the malformed raw nested marker", e)
		}
		if e = o.RequireExactOriginalRunV1(t.Context(), f.workspace, f.events); e == nil || o.JournalV1() != nil {
			t.Fatal("malformed raw marker not held", e)
		}
	})
	t.Run("lease_lost", func(t *testing.T) {
		f := b395Killed(t, false)
		if e := f.lease.Release(); e != nil {
			t.Fatal(e)
		}
		if o, e := f.open(t); e == nil || o != nil {
			t.Fatal("lost lease accepted", e)
		}
	})
	t.Run("sidecar_replaced", func(t *testing.T) {
		f := b395Killed(t, false)
		old := f.path + "-wal"
		b, e := os.ReadFile(old)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(old, old+".old"); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(old, b, 0600); e != nil {
			t.Fatal(e)
		}
		if o, e := f.open(t); e == nil || o != nil {
			t.Fatal("replaced WAL accepted", e)
		}
	})
	t.Run("same_bytes_main_replaced", func(t *testing.T) {
		f := b395Killed(t, false)
		b, e := os.ReadFile(f.path)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(f.path, f.path+".old"); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(f.path, b, 0600); e != nil {
			t.Fatal(e)
		}
		if o, e := f.open(t); e == nil || o != nil {
			t.Fatal("replaced original main accepted", e)
		}
	})
	t.Run("aliased_sidecar", func(t *testing.T) {
		f := b395Killed(t, false)
		if e := os.Link(f.path+"-shm", f.path+"-shm.alias"); e != nil {
			t.Fatal(e)
		}
		if o, e := f.open(t); e == nil || o != nil {
			t.Fatal("hardlinked SHM accepted", e)
		}
	})
	t.Run("cancelled_before_open", func(t *testing.T) {
		f := b395Killed(t, false)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		o, e := OpenLegacyWorkflowOriginalPinnedJournalV1(ctx, f.path, f.pin, f.workspace, f.events, func() error { return errors.New("must not run") })
		if e == nil || o != nil {
			t.Fatal("cancelled proof accepted", e)
		}
	})
}
