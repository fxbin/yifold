//go:build darwin || linux

package sqlite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

func b329Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func b329Pin(t *testing.T, path string) os.FileInfo {
	t.Helper()
	i, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	return i
}

func b329Ordinary(t *testing.T, second bool) (string, string, domain.RunID) {
	t.Helper()
	path := b263Path(t)
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := j.Close(); e != nil {
			t.Fatal(e)
		}
	}()
	hash := b329Digest("a")
	id := domain.NewRunID()
	at := time.Now().UTC().Add(-time.Minute)
	_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: id, WorkspaceHash: hash, OccurredAt: at, Type: domain.EventRunCreated, Payload: json.RawMessage(`{"task":"ordinary","workspace":"/synthetic"}`)})
	if e != nil {
		t.Fatal(e)
	}
	if second {
		_, e = j.Append(t.Context(), 1, domain.EventDraft{RunID: id, WorkspaceHash: hash, OccurredAt: at.Add(time.Second), Type: domain.EventRunStarted, Payload: json.RawMessage(`{"invocation":"run"}`)})
		if e != nil {
			t.Fatal(e)
		}
	}
	return path, hash, id
}

func b329Selected(t *testing.T) (string, domain.GoalDAGPermissionRouteV1, [2]domain.Event) {
	t.Helper()
	dir, dp := b274Dir(t)
	pin, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, dp)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "runs.db")
	drafts, r := b263Drafts(t)
	out, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, drafts, r)
	if e != nil {
		t.Fatal(e)
	}
	return path, r, out.Events
}

func b329Corrupt(t *testing.T, path, statement string, args ...any) {
	t.Helper()
	db, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.db.ExecContext(t.Context(), statement, args...)
	ce := db.Close()
	if e != nil || ce != nil {
		t.Fatal(e, ce)
	}
}

func b329Observe(t *testing.T, path string, pin os.FileInfo, hash string, id domain.RunID, wantFound, wantMarked, wantErr bool) {
	t.Helper()
	b329ObserveWith(t, path, pin, hash, id, wantFound, wantMarked, wantErr, ObserveColdGoalDAGNativeSelectedRunMarkerV1)
}

func b329ObserveWith(t *testing.T, path string, pin os.FileInfo, hash string, id domain.RunID, wantFound, wantMarked, wantErr bool, observe func(context.Context, string, os.FileInfo, string, domain.RunID) (bool, bool, error)) {
	t.Helper()
	raw := b263Disk(t, path)
	before := b329Pin(t, path)
	type side struct {
		info os.FileInfo
		raw  []byte
	}
	sides := map[string]side{}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		p := path + suffix
		i, e := os.Lstat(p)
		if e == nil {
			data, e := os.ReadFile(p)
			if e != nil {
				t.Fatal(e)
			}
			sides[suffix] = side{i, data}
		} else if !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
	}
	found, marked, e := observe(t.Context(), path, pin, hash, id)
	if found != wantFound || marked != wantMarked || (e != nil) != wantErr {
		t.Fatalf("observation found=%v marked=%v err=%v want %v/%v/%v", found, marked, e, wantFound, wantMarked, wantErr)
	}
	if !bytes.Equal(raw, b263Disk(t, path)) || !sameNativeSelectedMarkerFileV1(before, b329Pin(t, path)) {
		t.Fatal("observation changed original")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		p := path + suffix
		i, e := os.Lstat(p)
		s, ok := sides[suffix]
		if !ok {
			if !errors.Is(e, os.ErrNotExist) {
				t.Fatal("created sidecar", suffix, e)
			}
			continue
		}
		if e != nil || !sameNativeSelectedMarkerFileV1(s.info, i) {
			t.Fatal("changed sidecar identity", suffix, e)
		}
		data, e := os.ReadFile(p)
		if e != nil || !bytes.Equal(data, s.raw) {
			t.Fatal("changed sidecar bytes", suffix, e)
		}
	}
}

func TestNativeSelectedMarkerB329ActualPairAndBoundedFuture(t *testing.T) {
	path, r, pair := b329Selected(t)
	pin := b329Pin(t, path)
	// The existing immutable reader can observe the exact original pair;
	// selected ownership recognition is a separate negative-only operation.
	j, e := OpenBuilderJoinColdV1(t.Context(), path, pin)
	if e != nil {
		t.Fatal(e)
	}
	rows, e := j.Load(t.Context(), r.WorkerRunID)
	ce := j.Close()
	if e != nil || ce != nil || !reflect.DeepEqual(rows, pair[:]) {
		t.Fatal("original factual pair", e, ce)
	}
	b329Observe(t, path, pin, r.WorkspaceHash, r.WorkerRunID, true, true, false)
	// The selected adapter intentionally reads neither the later payload nor
	// another Run body. The malformed future row is only a synthetic fixture.
	b329Corrupt(t, path, `INSERT INTO events(run_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, r.WorkerRunID, r.WorkspaceHash, 3, domain.NewID("evt"), 1, "invalid time", domain.EventRunStarted, []byte(strings.Repeat("x", 1<<20)), pair[1].EventHash, strings.Repeat("a", 64))
	b329Observe(t, path, b329Pin(t, path), r.WorkspaceHash, r.WorkerRunID, true, true, false)
	b329Observe(t, path, b329Pin(t, path), r.WorkspaceHash, domain.NewRunID(), false, false, false)
}

func TestNativeSelectedMarkerB329OrdinaryPrefixes(t *testing.T) {
	for _, second := range []bool{false, true} {
		name := "first"
		if second {
			name = "pair"
		}
		t.Run(name, func(t *testing.T) {
			path, hash, id := b329Ordinary(t, second)
			b329Observe(t, path, b329Pin(t, path), hash, id, true, false, false)
			b329Observe(t, path, b329Pin(t, path), hash, domain.NewRunID(), false, false, false)
		})
	}
}

func TestNativeSelectedMarkerB329RawBeforeReplay(t *testing.T) {
	for _, c := range []struct {
		name string
		seq  int
		raw  string
	}{
		{"null", 1, `{"goal_dag_permission_route_v1":{"native_selected_scope":null}}`},
		{"alias_second", 2, `{"GoalDagPermissionAdmissionV1":{"NativeSelectedScope":null}}`},
		{"duplicate", 2, `{"goal_dag_permission_admission_v1":{"native_selected_scope":null,"native_selected_scope":{}}}`},
		{"duplicate_outer", 1, `{"goal_dag_permission_route_v1":{"native_selected_scope":null},"goal_dag_permission_route_v1":{}}`},
		{"misplaced", 2, `{"goal_dag_permission_route_v1":{"native_selected_scope":false}}`},
		{"truncated", 2, `{"goal_dag_permission_admission_v1":{"native_selected_scope":`},
	} {
		t.Run(c.name, func(t *testing.T) {
			path, hash, id := b329Ordinary(t, true)
			b329Corrupt(t, path, "UPDATE events SET payload_json=? WHERE run_id=? AND seq=?", []byte(c.raw), id, c.seq)
			b329Observe(t, path, b329Pin(t, path), hash, id, true, true, true)
		})
	}
}

func TestNativeSelectedMarkerB329Unavailable(t *testing.T) {
	for _, kind := range []string{"orphan", "gap", "negative_seq", "payload_text", "oversized", "metadata", "hash", "foreign", "schema", "wal", "empty_pair", "hardlink", "symlink", "writable_mode", "stale_pin", "replace"} {
		t.Run(kind, func(t *testing.T) {
			path, hash, id := b329Ordinary(t, true)
			pin := b329Pin(t, path)
			found := true
			switch kind {
			case "orphan":
				b329Corrupt(t, path, "DELETE FROM events WHERE run_id=? AND seq=1", id)
				pin = b329Pin(t, path)
			case "gap":
				b329Corrupt(t, path, "UPDATE events SET seq=3 WHERE run_id=? AND seq=2", id)
				pin = b329Pin(t, path)
			case "negative_seq":
				b329Corrupt(t, path, "UPDATE events SET seq=-1 WHERE run_id=? AND seq=1", id)
				pin = b329Pin(t, path)
			case "payload_text":
				b329Corrupt(t, path, "UPDATE events SET payload_json=CAST(payload_json AS TEXT) WHERE run_id=? AND seq=2", id)
				pin = b329Pin(t, path)
			case "oversized":
				b329Corrupt(t, path, "UPDATE events SET payload_json=? WHERE run_id=? AND seq=2", []byte(strings.Repeat("x", nativeSelectedRawMarkerPayloadMaxV1+1)), id)
				pin = b329Pin(t, path)
			case "metadata":
				b329Corrupt(t, path, "UPDATE events SET event_id=? WHERE run_id=? AND seq=2", strings.Repeat("x", 4096), id)
				pin = b329Pin(t, path)
			case "hash":
				b329Corrupt(t, path, "UPDATE events SET event_hash=? WHERE run_id=? AND seq=2", strings.Repeat("b", 64), id)
				pin = b329Pin(t, path)
			case "foreign":
				hash = b329Digest("b")
			case "schema":
				b329Corrupt(t, path, "CREATE TRIGGER rogue AFTER UPDATE ON events BEGIN SELECT 1; END")
				pin = b329Pin(t, path)
				found = false
			case "wal":
				if e := os.WriteFile(path+"-wal", nil, 0600); e != nil {
					t.Fatal(e)
				}
				found = false
			case "empty_pair":
				if e := os.WriteFile(path+"-wal", nil, 0600); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(path+"-shm", make([]byte, 32768), 0600); e != nil {
					t.Fatal(e)
				}
				found = false
			case "hardlink":
				if e := os.Link(path, path+".alias"); e != nil {
					t.Fatal(e)
				}
				found = false
			case "symlink":
				alias := path + ".symlink"
				if e := os.Symlink(path, alias); e != nil {
					t.Fatal(e)
				}
				path = alias
				pin = b329Pin(t, path)
				found = false
			case "writable_mode":
				if e := os.Chmod(path, 0666); e != nil {
					t.Fatal(e)
				}
				pin = b329Pin(t, path)
				found = false
			case "stale_pin":
				now := time.Now().Add(time.Second)
				if e := os.Chtimes(path, now, now); e != nil {
					t.Fatal(e)
				}
				found = false
			case "replace":
				raw := b263Disk(t, path)
				if e := os.Rename(path, path+".original"); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
				found = false
			}
			b329Observe(t, path, pin, hash, id, found, false, true)
		})
	}
}

func b335Inspect(t *testing.T, path string, id domain.RunID) {
	t.Helper()
	j, e := OpenReadOnlyContext(t.Context(), path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = j.Load(t.Context(), id)
	ce := j.Close()
	if e != nil || ce != nil {
		t.Fatal(e, ce)
	}
	wal, shm := b329Pin(t, path+"-wal"), b329Pin(t, path+"-shm")
	if wal.Size() != 0 || shm.Size() != 32768 {
		t.Fatal("inspection did not leave exact checkpointed pair", wal.Size(), shm.Size())
	}
	t.Logf("actual original RO checkpointed WAL=%d SHM=%d", wal.Size(), shm.Size())
}

func TestNativeSelectedMarkerB335ActualStableEmpty(t *testing.T) {
	for _, selected := range []bool{false, true} {
		kind := "ordinary"
		if selected {
			kind = "selected"
		}
		t.Run(kind, func(t *testing.T) {
			var path, hash string
			var id domain.RunID
			if selected {
				var r domain.GoalDAGPermissionRouteV1
				path, r, _ = b329Selected(t)
				hash, id = r.WorkspaceHash, r.WorkerRunID
			} else {
				path, hash, id = b329Ordinary(t, true)
			}
			b335Inspect(t, path, id)
			pin := b329Pin(t, path)
			// The original strict observer stays denied; only the new explicit
			// checkpointed option admits this exact native RO artifact.
			b329Observe(t, path, pin, hash, id, false, false, true)
			b329ObserveWith(t, path, pin, hash, id, true, selected, false, ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1)
			b329ObserveWith(t, path, pin, hash, domain.NewRunID(), false, false, false, ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1)
			if e := os.WriteFile(path+"-wal", []byte("unknown uncheckpointed WAL"), 0600); e != nil {
				t.Fatal(e)
			}
			b329ObserveWith(t, path, pin, hash, id, false, false, true, ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1)
		})
	}
}

func TestNativeSelectedMarkerB335MalformedSidecars(t *testing.T) {
	for _, kind := range []string{"partial", "wrong_size", "hardlink", "symlink", "mode", "rollback"} {
		t.Run(kind, func(t *testing.T) {
			path, r, _ := b329Selected(t)
			b335Inspect(t, path, r.WorkerRunID)
			pin := b329Pin(t, path)
			switch kind {
			case "partial":
				if e := os.Remove(path + "-shm"); e != nil {
					t.Fatal(e)
				}
			case "wrong_size":
				if e := os.Truncate(path+"-shm", 32767); e != nil {
					t.Fatal(e)
				}
			case "hardlink":
				if e := os.Link(path+"-wal", path+".alias"); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				if e := os.Rename(path+"-shm", path+".original"); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(path+".original", path+"-shm"); e != nil {
					t.Fatal(e)
				}
			case "mode":
				if e := os.Chmod(path+"-shm", 0666); e != nil {
					t.Fatal(e)
				}
			case "rollback":
				if e := os.WriteFile(path+"-journal", nil, 0600); e != nil {
					t.Fatal(e)
				}
			}
			b329ObserveWith(t, path, pin, r.WorkspaceHash, r.WorkerRunID, false, false, true, ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1)
		})
	}
}

func TestNativeSelectedMarkerB335ActualHotWAL(t *testing.T) {
	path, hash, id := b329Ordinary(t, true)
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: hash, Type: domain.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: json.RawMessage(`{"task":"synthetic unrelated","workspace":"/synthetic"}`)})
	if e != nil {
		t.Fatal(e)
	}
	wal := b329Pin(t, path+"-wal")
	if wal.Size() <= 0 {
		t.Fatal("fixture lacks actual hot write WAL")
	}
	b329ObserveWith(t, path, b329Pin(t, path), hash, id, false, false, true, ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1)
}

// Exact historical optional recovery-fence schema is factual only; no recovery
// operation is run. Unknown schema still fails before reading the Run marker.
func TestNativeSelectedMarkerB382KnownRecoverySchema(t *testing.T) {
	path, hash, id := b329Ordinary(t, true)
	b329Corrupt(t, path, `CREATE TABLE IF NOT EXISTS host_recovery_fences (
 workspace_hash TEXT NOT NULL, run_id TEXT NOT NULL, operation_id TEXT NOT NULL,
 started_hash TEXT NOT NULL, actor TEXT NOT NULL, generation INTEGER NOT NULL,
 reconciled_hash TEXT NOT NULL, PRIMARY KEY (run_id, operation_id),
 CHECK ((generation = 1 AND reconciled_hash = '') OR (generation = 2 AND length(reconciled_hash) = 64)))`)
	b329Observe(t, path, b329Pin(t, path), hash, id, true, false, false)
	b329Corrupt(t, path, `CREATE INDEX rogue_recovery_index ON host_recovery_fences(actor)`)
	b329Observe(t, path, b329Pin(t, path), hash, id, false, false, true)
}
