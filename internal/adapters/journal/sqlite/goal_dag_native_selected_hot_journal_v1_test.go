//go:build darwin || linux

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type b339Fixture struct {
	path, lockPath string
	lease          *lock.Lock
	lockPin        os.FileInfo
	born           GoalDAGNativeSelectedBirthReceiptV1
	route          domain.GoalDAGPermissionRouteV1
	owner          *GoalDAGNativeSelectedHotJournalV1
}

func b339Pin(t *testing.T, path string) os.FileInfo {
	t.Helper()
	i, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	return i
}

func b339New(t *testing.T) *b339Fixture {
	t.Helper()
	dir, _ := b274Dir(t)
	lp := filepath.Join(dir, "workspace.lock")
	f, e := os.OpenFile(lp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	li := b339Pin(t, lp)
	lease, e := lock.AcquireExistingPinned(lp, li)
	if e != nil {
		t.Fatal(e)
	}
	x := &b339Fixture{path: filepath.Join(dir, "runs.db"), lockPath: lp, lease: lease, lockPin: li}
	t.Cleanup(func() {
		if x.owner != nil && !x.owner.closed {
			_ = x.owner.Close()
		}
		_ = lease.Release()
	})
	pin, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, b339Pin(t, dir))
	if e != nil {
		t.Fatal(e)
	}
	drafts, r := b263Drafts(t)
	x.route = r
	born, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), x.path, pin, drafts, r)
	if e != nil {
		t.Fatal(e)
	}
	x.born = born
	x.owner, e = OpenGoalDAGNativeSelectedHotJournalV1(t.Context(), x.path, born.Pin, born.Events, r, x.requireLease)
	if e != nil {
		t.Fatal("open original hot Journal", e)
	}
	if x.owner.connector.physicalConnects.Load() != 1 {
		t.Fatal("not one physical SQLite connection")
	}
	return x
}
func (x *b339Fixture) requireLease(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return x.lease.RequireExistingPinned(x.lockPath, x.lockPin)
}
func (x *b339Fixture) drafts(t *testing.T) []domain.EventDraft {
	t.Helper()
	turn, attempt, op := domain.TurnID(domain.NewID("turn")), domain.AttemptID(domain.NewID("attempt")), domain.OperationID(domain.NewID("op"))
	fp := "sha256:" + strings.Repeat("a", 64)
	args := map[string]any{"path": x.route.NativeSelectedScope.LiteralPath, "mode": "create", "expected_sha256": "absent", "content": "fixture-only"}
	call := map[string]any{"id": "patch1", "name": "apply_patch", "arguments": args}
	mk := func(typ domain.EventType, a *domain.AttemptID, o *domain.OperationID, p any) domain.EventDraft {
		return domain.EventDraft{EventID: domain.NewID("evt"), RunID: x.route.WorkerRunID, WorkspaceHash: x.route.WorkspaceHash, Type: typ, OccurredAt: time.Now().UTC(), TurnID: &turn, AttemptID: a, OperationID: o, Payload: b263Payload(t, p)}
	}
	return []domain.EventDraft{
		mk(domain.EventTurnOpened, nil, nil, map[string]any{"turn": 1}),
		mk(domain.EventModelRequestStarted, &attempt, nil, map[string]any{"provider": "fixture", "model": "synthetic"}),
		mk(domain.EventModelResponseFinished, &attempt, nil, map[string]any{"text": "", "tool_calls": []any{call}, "stop_reason": "tool_calls", "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7}}),
		mk(domain.EventToolCallProposed, nil, &op, map[string]any{"call_id": "patch1", "tool_name": "apply_patch", "arguments": args}),
		mk(domain.EventPolicyDecided, nil, &op, map[string]any{"effect": "ask", "rule": "workspace_write", "fingerprint": fp}),
		mk(domain.EventApprovalRequested, nil, &op, map[string]any{"fingerprint": fp, "summary": "synthetic ask", "rule": "workspace_write"}),
	}
}
func (x *b339Fixture) append(t *testing.T, d domain.EventDraft) domain.Event {
	t.Helper()
	events, e := x.owner.Load(t.Context(), x.route.WorkerRunID)
	if e != nil {
		t.Fatal(e)
	}
	last := events[len(events)-1]
	d.OccurredAt = time.Now().UTC()
	ev, e := x.owner.AppendExactHead(t.Context(), last.Seq, last.EventHash, d)
	if e != nil {
		t.Fatal("append original finite Ask phase", d.Type, e)
	}
	return ev
}
func b339ColdEvents(t *testing.T, path string, id domain.RunID) []domain.Event {
	t.Helper()
	j, e := OpenBuilderJoinColdV1(t.Context(), path, b339Pin(t, path))
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(t.Context(), id)
	ce := j.Close()
	if e != nil || ce != nil {
		t.Fatal(e, ce)
	}
	return events
}
func TestNativeSelectedHotJournalB339ActualAskCloseCold(t *testing.T) {
	x := b339New(t)
	events := append([]domain.Event(nil), x.born.Events[:]...)
	for _, d := range x.drafts(t) {
		ev := x.append(t, d)
		events = append(events, ev)
		actual, e := x.owner.Load(t.Context(), x.route.WorkerRunID)
		if e != nil || !reflect.DeepEqual(actual, events) {
			t.Fatal("rolling exact head", e)
		}
		// An escaped read result is not the wrapper's authoritative owned facts.
		actual[0].Payload[0] = '!'
		if e = x.owner.RequireCurrentV1(t.Context()); e != nil {
			t.Fatal("caller mutated private expected copy", e)
		}
	}
	if x.owner.connector.physicalConnects.Load() != 1 {
		t.Fatal("physical reconnect")
	}
	if conn, e := x.owner.connector.Connect(t.Context()); e == nil {
		_ = conn.Close()
		t.Fatal("second physical connector admitted")
	}
	if x.owner.connector.physicalConnects.Load() != 1 {
		t.Fatal("reconnected")
	}

	pin, e := x.owner.CloseAndObserveV1(t.Context())
	if e != nil || !nativeSelectedBirthSameV1(x.born.Pin, pin, false) {
		t.Fatal("confirmed close", e)
	}
	last := events[len(events)-1]
	cold, e := ReadColdGoalDAGNativeSelectedAskV1(t.Context(), x.path, x.born.Pin, pin, x.born.Events, x.route, GoalDAGNativeSelectedAskHeadV1{Sequence: last.Seq, EventHash: last.EventHash})
	if e != nil || cold.ModelRequests != 1 || !reflect.DeepEqual(cold.Events, events) || cold.Projection.PendingApproval == nil || cold.Projection.PendingOperation != nil {
		t.Fatal("exact cold original Ask", e)
	}
	if _, e = x.owner.Load(t.Context(), x.route.WorkerRunID); e == nil {
		t.Fatal("closed owner restored")
	}
}
func TestNativeSelectedHotJournalB339BirthOnlyClose(t *testing.T) {
	x := b339New(t)
	pin, e := x.owner.CloseAndObserveV1(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), x.path, pin, x.born.Events, x.route); e != nil {
		t.Fatal("birth-only close", e)
	}
}
func TestNativeSelectedHotJournalB339FailClosed(t *testing.T) {
	for _, kind := range []string{"generic_append", "wrong_hash", "wrong_sequence", "wrong_phase", "foreign_id", "wrong_load", "lease_lost", "sidecar_hardlink", "leaf_replaced", "copy"} {
		t.Run(kind, func(t *testing.T) {
			x := b339New(t)
			d := x.drafts(t)[0]
			seq, hash := uint64(2), x.born.Events[1].EventHash
			var e error
			switch kind {
			case "generic_append":
				_, e = x.owner.Append(t.Context(), seq, d)
			case "wrong_hash":
				hash = strings.Repeat("a", 64)
			case "wrong_sequence":
				seq = 1
			case "wrong_phase":
				d.Type = domain.EventOperationStarted
			case "foreign_id":
				d.RunID = domain.NewRunID()
			case "wrong_load":
				_, e = x.owner.Load(t.Context(), domain.NewRunID())
			case "lease_lost":
				if e = x.lease.Release(); e != nil {
					t.Fatal(e)
				}
				e = nil
			case "sidecar_hardlink":
				if e = os.Link(x.path+"-wal", x.path+".alias"); e != nil {
					t.Fatal(e)
				}
				e = nil
			case "leaf_replaced":
				raw := b263Disk(t, x.path)
				if e = os.Rename(x.path, x.path+".original"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(x.path, raw, 0600); e != nil {
					t.Fatal(e)
				}
				e = nil
			case "copy":
				copy := &GoalDAGNativeSelectedHotJournalV1{self: x.owner}
				_, e = copy.AppendExactHead(t.Context(), seq, hash, d)
				if e == nil {
					t.Fatal("copied owner append")
				}
				if _, e = x.owner.Load(t.Context(), x.route.WorkerRunID); e != nil {
					t.Fatal("copy mutated original", e)
				}
				return
			}
			if e == nil {
				_, e = x.owner.AppendExactHead(t.Context(), seq, hash, d)
			}
			if e == nil {
				t.Fatal("invalid scope or phase wrote event")
			}
			if _, e = x.owner.AppendExactHead(t.Context(), 2, x.born.Events[1].EventHash, x.drafts(t)[0]); e == nil {
				t.Fatal("unknown owner replayed")
			}
			if pin, e := x.owner.CloseAndObserveV1(t.Context()); e == nil || pin.File != nil {
				t.Fatal("unknown returned confirmed cold pin", e)
			}
			// The original target has no new event. Replacement bytes remain untouched.
			path := x.path
			if kind == "leaf_replaced" {
				path = x.path + ".original"
			}
			events := b339ColdEvents(t, path, x.route.WorkerRunID)
			if !reflect.DeepEqual(events, x.born.Events[:]) {
				t.Fatal("invalid action advanced original Run", kind, len(events))
			}
		})
	}
}
func TestNativeSelectedHotJournalB339SameSeqAndForeignRows(t *testing.T) {
	for _, kind := range []string{"same_seq", "foreign_run"} {
		t.Run(kind, func(t *testing.T) {
			x := b339New(t)
			old := x.born.Events[1]
			want := x.born.Events[:]
			if kind == "same_seq" {
				alt, e := domain.NewEvent(domain.EventDraft{EventID: domain.NewID("evt"), RunID: old.RunID, WorkspaceHash: old.WorkspaceHash, OccurredAt: old.OccurredAt, Type: old.Type, Payload: old.Payload}, old.Seq, old.PrevHash)
				if e != nil {
					t.Fatal(e)
				}
				db, e := sql.Open("sqlite", "file:"+x.path+"?mode=rw&_txlock=immediate")
				if e != nil {
					t.Fatal(e)
				}
				result, e := db.ExecContext(t.Context(), "UPDATE events SET event_id=?,event_hash=? WHERE run_id=? AND seq=2 AND event_hash=?", alt.EventID, alt.EventHash, old.RunID, old.EventHash)
				if e != nil {
					t.Fatal(e)
				}
				n, e := result.RowsAffected()
				if e != nil || n != 1 {
					t.Fatal("alternate seq2", e, n)
				}
				if e = db.Close(); e != nil {
					t.Fatal(e)
				}
				want = []domain.Event{x.born.Events[0], alt}
			} else {
				j, e := OpenExistingReadWriteContext(t.Context(), x.path, x.born.Pin.File)
				if e != nil {
					t.Fatal(e)
				}
				_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: x.route.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: b263Payload(t, domain.RunCreatedPayload{Task: "synthetic foreign", Workspace: "/fixture"})})
				ce := j.Close()
				if e != nil || ce != nil {
					t.Fatal(e, ce)
				}
			}
			if _, e := x.owner.AppendExactHead(t.Context(), 2, old.EventHash, x.drafts(t)[0]); e == nil {
				t.Fatal("changed chain or whole scope adopted")
			}
			if _, e := x.owner.CloseAndObserveV1(t.Context()); e == nil {
				t.Fatal("unconfirmed scope returned pin")
			}
			if got := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(got, want) {
				t.Fatal("changed original was appended", len(got))
			}
		})
	}
}
func TestNativeSelectedHotJournalB339LostAckAndPartial(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		kind := "partial"
		if unknown {
			kind = "lost_ack"
		}
		t.Run(kind, func(t *testing.T) {
			x := b339New(t)
			d := x.drafts(t)[0]
			var e error
			if unknown {
				_, e = x.owner.appendObservedV1(t.Context(), 2, x.born.Events[1].EventHash, d, func() error { return errors.New("synthetic lost postcommit acknowledgement") })
				if e == nil {
					t.Fatal("unknown not held")
				}
				if _, e = x.owner.AppendExactHead(t.Context(), 2, x.born.Events[1].EventHash, d); e == nil {
					t.Fatal("replayed unknown")
				}
			} else {
				x.append(t, d)
			}
			if pin, e := x.owner.CloseAndObserveV1(t.Context()); e == nil || pin.File != nil {
				t.Fatal("partial/unknown yielded confirmed pin", e)
			}
			got := b339ColdEvents(t, x.path, x.route.WorkerRunID)
			if len(got) != 3 || got[2].Type != domain.EventTurnOpened || got[2].PrevHash != x.born.Events[1].EventHash {
				t.Fatal("original committed row lost", len(got))
			}
		})
	}
}

func TestNativeSelectedHotJournalB339FinitePayload(t *testing.T) {
	for _, kind := range []string{"duplicate_turn", "wrong_literal", "multi_call", "bad_usage", "wrong_proposal", "allow_policy"} {
		t.Run(kind, func(t *testing.T) {
			x := b339New(t)
			ds := x.drafts(t)
			index := 2
			switch kind {
			case "duplicate_turn":
				index = 0
				ds[index].Payload = []byte(`{"turn":1,"turn":1}`)
			case "wrong_literal":
				ds[index].Payload = b263Payload(t, map[string]any{"text": "", "tool_calls": []any{map[string]any{"id": "patch1", "name": "apply_patch", "arguments": map[string]any{"path": "src/other.txt", "mode": "create", "expected_sha256": "absent", "content": "fixture"}}}, "stop_reason": "tool_calls", "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7}})
			case "multi_call":
				ds[index].Payload = b263Payload(t, map[string]any{"text": "", "tool_calls": []any{map[string]any{"id": "patch1", "name": "apply_patch", "arguments": map[string]any{"path": "src/a.txt", "mode": "create", "expected_sha256": "absent", "content": "fixture"}}, map[string]any{"id": "two", "name": "read_file", "arguments": map[string]any{"path": "src/a.txt"}}}, "stop_reason": "tool_calls", "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7}})
			case "bad_usage":
				ds[index].Payload = b263Payload(t, map[string]any{"text": "", "tool_calls": []any{map[string]any{"id": "patch1", "name": "apply_patch", "arguments": map[string]any{"path": "src/a.txt", "mode": "create", "expected_sha256": "absent", "content": "fixture"}}}, "stop_reason": "tool_calls", "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 8}})
			case "wrong_proposal":
				index = 3
				ds[index].Payload = b263Payload(t, map[string]any{"call_id": "patch1", "tool_name": "apply_patch", "arguments": map[string]any{"path": "src/a.txt", "mode": "create", "expected_sha256": "absent", "content": "changed"}})
			case "allow_policy":
				index = 4
				ds[index].Payload = b263Payload(t, map[string]any{"effect": "allow", "rule": "workspace_write", "fingerprint": "sha256:" + strings.Repeat("a", 64)})
			}
			want := append([]domain.Event(nil), x.born.Events[:]...)
			for j := 0; j < index; j++ {
				want = append(want, x.append(t, ds[j]))
			}
			last := want[len(want)-1]
			ds[index].OccurredAt = time.Now().UTC()
			if _, e := x.owner.AppendExactHead(t.Context(), last.Seq, last.EventHash, ds[index]); e == nil {
				t.Fatal("invalid finite payload committed")
			}
			if _, e := x.owner.CloseAndObserveV1(t.Context()); e == nil {
				t.Fatal("invalid finite payload confirmed")
			}
			if got := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(got, want) {
				t.Fatal("invalid finite payload advanced", len(got), len(want))
			}
		})
	}
}

// B345: old three-key response must not become a durable model result.
func TestNativeSelectedHotJournalB345PreimageRequired(t *testing.T) {
	for _, kind := range []string{"missing", "null", "wrong", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			x := b339New(t)
			ds := x.drafts(t)
			want := append([]domain.Event(nil), x.born.Events[:]...)
			want = append(want, x.append(t, ds[0]), x.append(t, ds[1]))
			args := map[string]any{"path": x.route.NativeSelectedScope.LiteralPath, "mode": "create", "content": "fixture-only"}
			switch kind {
			case "null":
				args["expected_sha256"] = nil
			case "wrong":
				args["expected_sha256"] = "sha256:" + strings.Repeat("a", 64)
			}
			ds[2].Payload = b263Payload(t, map[string]any{"text": "", "tool_calls": []any{map[string]any{"id": "patch1", "name": "apply_patch", "arguments": args}}, "stop_reason": "tool_calls", "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7}})
			if kind == "duplicate" {
				prior := string(ds[2].Payload)
				ds[2].Payload = []byte(strings.Replace(prior, `"content":"fixture-only"`, `"content":"fixture-only","expected_sha256":"absent","expected_sha256":"absent"`, 1))
				if string(ds[2].Payload) == prior {
					t.Fatal("duplicate fixture not installed")
				}
			}
			ds[2].OccurredAt = time.Now().UTC()
			last := want[len(want)-1]
			if ev, e := x.owner.AppendExactHead(t.Context(), last.Seq, last.EventHash, ds[2]); e == nil {
				t.Fatalf("required preimage missing/invalid, durable seq=%d", ev.Seq)
			}
			if _, e := x.owner.CloseAndObserveV1(t.Context()); e == nil {
				t.Fatal("invalid preimage confirmed")
			}
			if got := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(got, want) {
				t.Fatal("invalid preimage advanced", len(got))
			}
		})
	}
}

func TestNativeSelectedHotJournalB345ProposalPreimageRequired(t *testing.T) {
	for _, kind := range []string{"missing", "null", "wrong", "duplicate", "extra"} {
		t.Run(kind, func(t *testing.T) {
			x := b339New(t)
			ds := x.drafts(t)
			want := append([]domain.Event(nil), x.born.Events[:]...)
			for j := 0; j < 3; j++ {
				want = append(want, x.append(t, ds[j]))
			}
			args := map[string]any{"path": x.route.NativeSelectedScope.LiteralPath, "mode": "create", "content": "fixture-only"}
			switch kind {
			case "null":
				args["expected_sha256"] = nil
			case "wrong":
				args["expected_sha256"] = "sha256:" + strings.Repeat("a", 64)
			case "extra":
				args["expected_sha256"] = "absent"
				args["anything"] = "else"
			}
			ds[3].Payload = b263Payload(t, map[string]any{"call_id": "patch1", "tool_name": "apply_patch", "arguments": args})
			if kind == "duplicate" {
				prior := string(ds[3].Payload)
				ds[3].Payload = []byte(strings.Replace(prior, `"content":"fixture-only"`, `"content":"fixture-only","expected_sha256":"absent","expected_sha256":"absent"`, 1))
				if string(ds[3].Payload) == prior {
					t.Fatal("duplicate fixture not installed")
				}
			}
			ds[3].OccurredAt = time.Now().UTC()
			last := want[len(want)-1]
			if _, e := x.owner.AppendExactHead(t.Context(), last.Seq, last.EventHash, ds[3]); e == nil {
				t.Fatal("invalid proposal advanced")
			}
			if _, e := x.owner.CloseAndObserveV1(t.Context()); e == nil {
				t.Fatal("invalid proposal confirmed")
			}
			if got := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(got, want) {
				t.Fatal("invalid proposal advanced", len(got))
			}
		})
	}
}
