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

	"github.com/fxbin/yifold/internal/contract"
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

func TestExistingJournalAtomicFinalResponseHeadV1(t *testing.T) {
	ctx := context.Background()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "runs.db")
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	rid, turn, attempt := domain.NewRunID(), domain.NewTurnID(), domain.NewAttemptID()
	mk := func(kind domain.EventType, tid *domain.TurnID, aid *domain.AttemptID, payload any) domain.EventDraft {
		return domain.EventDraft{RunID: rid, WorkspaceHash: "workspace", Type: kind, TurnID: tid, AttemptID: aid, Payload: contract.MustEncodeRedactedJSON(payload)}
	}
	var before []domain.Event
	for i, d := range []domain.EventDraft{
		mk(domain.EventRunCreated, nil, nil, domain.RunCreatedPayload{Task: "answer", Workspace: "/workspace"}),
		mk(domain.EventRunStarted, nil, nil, map[string]any{}),
		mk(domain.EventTurnOpened, &turn, nil, map[string]any{"turn": 1}),
		mk(domain.EventModelRequestStarted, &turn, &attempt, map[string]any{"provider": "fixture", "model": "fixture"}),
		mk(domain.EventModelResponseFinished, &turn, &attempt, map[string]any{"text": "actual final", "stop_reason": "stop"}),
	} {
		event, e := j.Append(ctx, uint64(i), d)
		if e != nil {
			t.Fatal(e)
		}
		before = append(before, event)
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
	defer j.Close()
	head := before[len(before)-1]
	fp, e := contract.FingerprintVerificationCommands(nil)
	if e != nil {
		t.Fatal(e)
	}
	fakeDigest := "sha256:" + strings.Repeat("a", 64) // adapter test: App owns actual artifact proof
	ref := contract.Ref{SHA256: fakeDigest, Bytes: 1, MediaType: "application/json"}
	drafts := [5]domain.EventDraft{
		mk(domain.EventAssistantMessageAppended, &turn, nil, domain.AssistantMessagePayload{Text: "actual final"}),
		mk(domain.EventVerificationStarted, &turn, nil, map[string]any{"verification_id": "verify_fixture", "last_mutation_seq": 0, "plan_ref": ref, "commands_fingerprint": fp, "workspace_observation": fakeDigest}),
		mk(domain.EventVerificationFinished, &turn, nil, domain.VerificationFinishedPayload{VerificationID: "verify_fixture", OK: false}),
		mk(domain.EventTurnClosed, &turn, nil, domain.TurnClosedPayload{Outcome: "final"}),
		mk(domain.EventRunCompleted, nil, nil, domain.RunCompletedPayload{FinalResponse: "actual final"}),
	}
	mustUnchanged := func() {
		t.Helper()
		actual, e := j.Load(ctx, rid)
		if e != nil || !reflect.DeepEqual(actual, before) {
			t.Fatal("partial prefix modified", actual, e)
		}
	}
	if _, e = j.AppendExactFinalResponseHead(ctx, head.Seq, strings.Repeat("b", 64), drafts); e == nil {
		t.Fatal("wrong hash")
	}
	mustUnchanged()
	if _, e = j.AppendExactFinalResponseHead(ctx, head.Seq-1, head.EventHash, drafts); e == nil {
		t.Fatal("wrong seq")
	}
	mustUnchanged()
	// The first two actual SQLite inserts would be valid; the third rejects false
	// verification, so the entire transaction must roll back, even earlier rows.
	invalid := drafts
	invalid[2] = mk(domain.EventVerificationFinished, &turn, nil, domain.VerificationFinishedPayload{VerificationID: "verify_fixture", OK: true})
	if _, e = j.AppendExactFinalResponseHead(ctx, head.Seq, head.EventHash, invalid); e == nil {
		t.Fatal("false verification accepted")
	}
	mustUnchanged()
	// A later domain/event ID failure also rolls back the first four inserts.
	invalid = drafts
	invalid[4].EventID = head.EventID
	if _, e = j.AppendExactFinalResponseHead(ctx, head.Seq, head.EventHash, invalid); e == nil {
		t.Fatal("duplicate event ID accepted")
	}
	mustUnchanged()
	added, e := j.AppendExactFinalResponseHead(ctx, head.Seq, head.EventHash, drafts)
	if e != nil {
		t.Fatal(e)
	}
	actual, e := j.Load(ctx, rid)
	if e != nil || len(actual) != len(before)+5 || !reflect.DeepEqual(actual[:len(before)], before) || !reflect.DeepEqual(actual[len(before):], added[:]) {
		t.Fatal("wrong exact atomic suffix", e)
	}
	projection, e := domain.Replay(actual)
	if e != nil || projection.State != domain.RunCompleted || projection.VerificationSucceeded || projection.LastAssistantMessage != "actual final" {
		t.Fatal("wrong projection", projection, e)
	}
	if _, e = j.AppendExactFinalResponseHead(ctx, head.Seq, head.EventHash, drafts); e == nil {
		t.Fatal("stale repeat")
	}
}
