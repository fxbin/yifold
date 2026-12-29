package sqlite

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

func TestBuilderTeamEvidenceSelectedRunBoundsB112(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "runs.db")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Write synthetic, hash-valid chains directly to exercise reader bounds,
	// not run-state semantics (the App separately performs exact Replay).
	write := func(n int, payloadBytes int) domain.RunID {
		t.Helper()
		id := domain.NewRunID()
		tx, e := j.db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		prev := domain.GenesisHash
		for i := 1; i <= n; i++ {
			draft := domain.EventDraft{RunID: id, WorkspaceHash: "isolated", Type: domain.EventRunStarted}
			if i == 1 {
				draft.Type = domain.EventRunCreated
				draft.Payload = []byte(`{"task":"fixture","workspace":"."}`)
			}
			if payloadBytes > 0 && i > 1 {
				draft.Payload = []byte(fmt.Sprintf(`{"invocation":"%s"}`, strings.Repeat("x", payloadBytes)))
			}
			ev, e := domain.NewEvent(draft, uint64(i), prev)
			if e != nil {
				t.Fatal(e)
			}
			if e = insertJournalEvent(ctx, tx, ev); e != nil {
				t.Fatal(e)
			}
			prev = ev.EventHash
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
		return id
	}
	selected := write(2, 0)
	atLimit := write(512, 0)
	tooMany := write(513, 0)
	tooBig := write(2, 1<<20)
	tooTotal := write(10, (1<<20)-128)
	wrongType := write(2, 0)
	wrongHash := write(2, 0)
	if _, err = j.db.ExecContext(ctx, "UPDATE events SET payload_json=CAST(payload_json AS TEXT) WHERE run_id=? AND seq=2", wrongType); err != nil {
		t.Fatal(err)
	}
	if _, err = j.db.ExecContext(ctx, "UPDATE events SET event_hash=? WHERE run_id=? AND seq=2", strings.Repeat("0", 64), wrongHash); err != nil {
		t.Fatal(err)
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cold, err := OpenBuilderJoinColdV1(ctx, path, info)
	if err != nil {
		t.Fatal(err)
	}
	err = cold.WithRunReadSnapshot(ctx, func(s *RunReadSnapshot) error {
		for _, tc := range []struct {
			id domain.RunID
			n  int
		}{{selected, 2}, {atLimit, 512}} {
			got, e := s.LoadBuilderParallelTeamEvidenceV1(ctx, tc.id)
			if e != nil || len(got) != tc.n {
				t.Fatal("valid bounded chain", len(got), e)
			}
		}
		for _, tc := range []struct {
			name string
			id   domain.RunID
		}{{"rows", tooMany}, {"single payload", tooBig}, {"aggregate", tooTotal}, {"wrong SQLite type", wrongType}, {"bad hash", wrongHash}, {"missing", domain.NewRunID()}, {"queue", domain.QueueRunID}} {
			t.Run(tc.name, func(t *testing.T) {
				got, e := s.LoadBuilderParallelTeamEvidenceV1(ctx, tc.id)
				if e == nil || got != nil {
					t.Fatal("invalid chain accepted")
				}
			})
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if got, e := s.LoadBuilderParallelTeamEvidenceV1(cancelled, selected); e == nil || got != nil {
			t.Fatal("cancelled read")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = cold.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		t.Fatal("database changed", err)
	}
	body, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, body) {
		t.Fatal("database bytes changed", err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err = os.Lstat(path + suffix); !os.IsNotExist(err) {
			t.Fatal("unexpected cold sidecar", suffix, err)
		}
	}
}
