//go:build darwin || linux

package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

type b314Fixture struct {
	path    string
	born    GoalDAGNativeSelectedBirthReceiptV1
	route   domain.GoalDAGPermissionRouteV1
	head    GoalDAGNativeSelectedAskHeadV1
	current GoalDAGNativeSelectedBirthPinV1
	events  []domain.Event
}

func b314Ask(t *testing.T, kind string) b314Fixture {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	di, e := os.Lstat(dir)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, di)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "runs.db")
	drafts, r := b263Drafts(t)
	born, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, drafts, r)
	if e != nil {
		t.Fatal(e)
	}
	j, e := OpenExistingReadWriteContext(t.Context(), path, born.Pin.File)
	if e != nil {
		t.Fatal(e)
	}
	events := append([]domain.Event(nil), born.Events[:]...)
	turn, attempt, op := domain.TurnID(domain.NewID("turn")), domain.AttemptID(domain.NewID("attempt")), domain.OperationID(domain.NewID("op"))
	fp := "sha256:" + strings.Repeat("a", 64)
	args := map[string]any{"path": "src/a.txt", "mode": "create", "content": "fixture-only"}
	call := map[string]any{"id": "patch1", "name": "apply_patch", "arguments": args}
	add := func(typ domain.EventType, a *domain.AttemptID, o *domain.OperationID, p any) {
		t.Helper()
		prev := events[len(events)-1]
		ev, e := j.AppendExactHead(t.Context(), prev.Seq, prev.EventHash, domain.EventDraft{RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, Type: typ, OccurredAt: time.Now().UTC(), TurnID: &turn, AttemptID: a, OperationID: o, Payload: b263Payload(t, p)})
		if e != nil {
			t.Fatal("fixture append", typ, e)
		}
		events = append(events, ev)
	}
	add(domain.EventTurnOpened, nil, nil, map[string]any{"turn": 1})
	add(domain.EventModelRequestStarted, &attempt, nil, map[string]any{"provider": "fixture", "model": "synthetic"})
	calls := []any{call}
	if kind == "multi-call" {
		calls = append(calls, map[string]any{"id": "second", "name": "read_file", "arguments": map[string]any{"path": "src/a.txt"}})
	}
	if kind != "open-attempt" {
		add(domain.EventModelResponseFinished, &attempt, nil, map[string]any{"text": "", "tool_calls": calls, "stop_reason": "tool_calls"})
	}
	tool := "apply_patch"
	if kind == "wrong-tool" {
		tool = "exec_command"
	}
	if kind == "wrong-args" {
		args = map[string]any{"path": "src/other.txt", "mode": "create", "content": "fixture-only"}
	}
	add(domain.EventToolCallProposed, nil, &op, map[string]any{"call_id": "patch1", "tool_name": tool, "arguments": args})
	add(domain.EventPolicyDecided, nil, &op, map[string]any{"effect": "ask", "rule": "workspace_write", "fingerprint": fp})
	add(domain.EventApprovalRequested, nil, &op, map[string]any{"fingerprint": fp, "summary": "synthetic ask", "rule": "workspace_write"})
	if kind == "denied" {
		add(domain.EventApprovalDenied, nil, &op, map[string]any{"actor": "fixture", "fingerprint": fp})
	}
	if kind == "overbounded" {
		for len(events) <= 512 {
			add(domain.EventTurnOpened, nil, nil, map[string]any{"turn": 2})
		}
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	last := events[len(events)-1]
	return b314Fixture{path: path, born: born, route: r, head: GoalDAGNativeSelectedAskHeadV1{Sequence: last.Seq, EventHash: last.EventHash}, current: b263Pin(t, path), events: events}
}
func (f b314Fixture) read(ctx context.Context) (GoalDAGNativeSelectedAskObservationV1, error) {
	return ReadColdGoalDAGNativeSelectedAskV1(ctx, f.path, f.born.Pin, f.current, f.born.Events, f.route, f.head)
}
func (f b314Fixture) unchanged(t *testing.T, want bool) {
	t.Helper()
	before := b263Disk(t, f.path)
	p := b263Pin(t, f.path)
	out, e := f.read(t.Context())
	if (e == nil) != want {
		t.Fatalf("selected Ask expected success=%v: %v", want, e)
	}
	if e != nil && (len(out.Events) != 0 || out.Ask.Seq != 0 || out.Projection.ID != "") {
		t.Fatal("failure leaked partial observation")
	}
	after := b263Pin(t, f.path)
	if !nativeSelectedBirthSameV1(p, after, true) || !reflect.DeepEqual(before, b263Disk(t, f.path)) {
		t.Fatal("cold read mutated Journal")
	}
	if want && (!reflect.DeepEqual(out.Events, f.events) || out.Ask.EventHash != f.head.EventHash || out.ModelRequests != 1 || out.Projection.PendingApproval == nil || out.Projection.PendingOperation != nil) {
		t.Fatal("not exact original Ask")
	}
}
func TestNativeSelectedAskObservationB314Actual(t *testing.T) {
	f := b314Ask(t, "")
	f.unchanged(t, true)
	f.unchanged(t, true)
	if _, e := ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), f.path, f.current, f.born.Events, f.route); e == nil {
		t.Fatal("old birth-only route must not adopt postbirth history")
	}
}
func TestNativeSelectedAskObservationB314WrongAnchors(t *testing.T) {
	f := b314Ask(t, "")
	foreign := b314Ask(t, "")
	for _, tc := range []struct {
		name   string
		mutate func(*b314Fixture)
	}{
		{"stale_birth_current_pin", func(x *b314Fixture) { x.current = x.born.Pin }},
		{"foreign_original_pin", func(x *b314Fixture) { x.born.Pin = foreign.born.Pin }},
		{"foreign_current_pin", func(x *b314Fixture) { x.current = foreign.current }},
		{"foreign_pair", func(x *b314Fixture) { x.born.Events = foreign.born.Events }},
		{"foreign_route", func(x *b314Fixture) { x.route = foreign.route }},
		{"wrong_head", func(x *b314Fixture) { x.head = foreign.head }},
		{"prefix_only", func(x *b314Fixture) { x.head.Sequence--; x.head.EventHash = x.events[len(x.events)-2].EventHash }},
		{"birth_head", func(x *b314Fixture) { x.head = GoalDAGNativeSelectedAskHeadV1{2, x.events[1].EventHash} }},
	} {
		t.Run(tc.name, func(t *testing.T) { x := f; tc.mutate(&x); x.unchanged(t, false) })
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := f.read(ctx); e == nil {
		t.Fatal("canceled accepted")
	}
	f.unchanged(t, true)
}
func TestNativeSelectedAskObservationB314UnknownOrAmbiguous(t *testing.T) {
	for _, kind := range []string{"open-attempt", "multi-call", "wrong-tool", "wrong-args", "denied", "overbounded"} {
		t.Run(kind, func(t *testing.T) { f := b314Ask(t, kind); f.unchanged(t, false) })
	}
}
func TestNativeSelectedAskObservationB314ForeignHistoryAndSidecar(t *testing.T) {
	t.Run("foreign-run", func(t *testing.T) {
		f := b314Ask(t, "")
		j, e := OpenExistingReadWriteContext(t.Context(), f.path, f.current.File)
		if e != nil {
			t.Fatal(e)
		}
		_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: f.route.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: b263Payload(t, domain.RunCreatedPayload{Task: "foreign", Workspace: "/fixture"})})
		if e != nil {
			t.Fatal(e)
		}
		if e = j.Close(); e != nil {
			t.Fatal(e)
		}
		f.current = b263Pin(t, f.path)
		f.unchanged(t, false)
	})
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		t.Run(suffix, func(t *testing.T) {
			f := b314Ask(t, "")
			before := b263Disk(t, f.path)
			if e := os.WriteFile(f.path+suffix, []byte("foreign"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e := f.read(t.Context()); e == nil {
				t.Fatal("foreign sidecar accepted")
			}
			if !reflect.DeepEqual(before, b263Disk(t, f.path)) {
				t.Fatal("cold read changed DB")
			}
			if s, e := os.ReadFile(f.path + suffix); e != nil || string(s) != "foreign" {
				t.Fatal("sidecar changed", e)
			}
		})
	}
}

func TestNativeSelectedAskObservationB314PhysicalTamper(t *testing.T) {
	for _, kind := range []string{"hardlink", "replacement", "schema"} {
		t.Run(kind, func(t *testing.T) {
			f := b314Ask(t, "")
			switch kind {
			case "hardlink":
				if e := os.Link(f.path, f.path+".alias"); e != nil {
					t.Fatal(e)
				}
			case "replacement":
				raw := b263Disk(t, f.path)
				if e := os.Rename(f.path, f.path+".prior"); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(f.path, raw, 0600); e != nil {
					t.Fatal(e)
				}
			case "schema":
				j, e := OpenExistingReadWriteContext(t.Context(), f.path, f.current.File)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = j.db.ExecContext(t.Context(), "CREATE TABLE foreign_fixture(value TEXT)"); e != nil {
					t.Fatal(e)
				}
				if e = j.Close(); e != nil {
					t.Fatal(e)
				}
				f.current = b263Pin(t, f.path)
			}
			before := b263Disk(t, f.path)
			if _, e := f.read(t.Context()); e == nil {
				t.Fatal("physical/schema tamper accepted")
			}
			if !reflect.DeepEqual(before, b263Disk(t, f.path)) {
				t.Fatal("mutated tampered original")
			}
		})
	}
}
