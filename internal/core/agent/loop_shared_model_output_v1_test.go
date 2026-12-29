package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

type b199Host struct {
	t                   *testing.T
	journal             ports.Journal
	dir                 string
	cap                 int
	prepareErr, postErr error
	before, after       int
	cancel              context.CancelFunc
}

func (h *b199Host) check(ctx context.Context, a ports.ModelAttempt, e domain.Event, kind domain.EventType) {
	h.t.Helper()
	current, ok := ports.CurrentModelAttempt(ctx)
	ev, err := h.journal.Load(ctx, a.RunID)
	if !ok || current != a || err != nil || len(ev) == 0 || !reflect.DeepEqual(ev[len(ev)-1], e) || e.Type != kind || e.AttemptID == nil || *e.AttemptID != a.ID || e.TurnID == nil {
		h.t.Fatalf("hook missing exact committed attempt %v %v", ok, err)
	}
}
func (h *b199Host) PrepareOriginalModelAttemptV1(ctx context.Context, a ports.ModelAttempt, e domain.Event) (int, error) {
	h.before++
	h.check(ctx, a, e, domain.EventModelRequestStarted)
	if h.cancel != nil {
		h.cancel()
	}
	if h.prepareErr != nil {
		return 0, h.prepareErr
	}
	p := filepath.Join(h.dir, string(a.ID)+".reserve")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		h.t.Fatal(err)
	}
	if err = json.NewEncoder(f).Encode(struct {
		Hash string
		Cap  int
	}{e.EventHash, h.cap}); err != nil {
		h.t.Fatal(err)
	}
	if err = errors.Join(f.Sync(), f.Close()); err != nil {
		h.t.Fatal(err)
	}
	return h.cap, nil
}
func (h *b199Host) ObserveCommittedModelResponseV1(ctx context.Context, a ports.ModelAttempt, e domain.Event) error {
	h.after++
	h.check(ctx, a, e, domain.EventModelResponseFinished)
	if h.postErr != nil {
		return h.postErr
	}
	p := filepath.Join(h.dir, string(a.ID)+".settled")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		h.t.Fatal(err)
	}
	if err = json.NewEncoder(f).Encode(e.EventHash); err != nil {
		h.t.Fatal(err)
	}
	return errors.Join(f.Sync(), f.Close())
}

type b199Provider struct {
	t      *testing.T
	host   *b199Host
	next   ports.Provider
	calls  int
	cancel context.CancelFunc
}

func (p *b199Provider) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a.RemainingOutput != p.host.cap {
		p.t.Errorf("physical fake provider not clamped: %v", a)
	}
	b, e := os.ReadFile(filepath.Join(p.host.dir, string(a.ID)+".reserve"))
	if e != nil || len(b) == 0 {
		p.t.Errorf("physical fake send before durable synthetic reservation: %v", e)
	}
	if p.cancel != nil {
		p.cancel()
		return context.Canceled
	}
	return p.next.Stream(ctx, r, emit)
}
func b199Fixture(t *testing.T, scripts [][]ports.ModelEvent) (*Loop, RunInput, *b199Host, *b199Provider, string) {
	t.Helper()
	loop, input, old, client, target := checkpointFixture(t, scripts, false, "synthetic shared output test")
	path := filepath.Join(t.TempDir(), "journal.db")
	j, e := sqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = j.Close() })
	events, e := old.Load(t.Context(), input.RunID)
	if e != nil {
		t.Fatal(e)
	}
	for i, ev := range events {
		if _, e = j.Append(t.Context(), uint64(i), domain.EventDraft{EventID: ev.EventID, RunID: ev.RunID, WorkspaceHash: ev.WorkspaceHash, OccurredAt: ev.OccurredAt, Type: ev.Type, Payload: ev.Payload}); e != nil {
			t.Fatal(e)
		}
	}
	host := &b199Host{t: t, journal: j, dir: t.TempDir(), cap: 8}
	provider := &b199Provider{t: t, host: host, next: client}
	loop.Journal = j
	loop.SharedModelOutputHostV1 = host
	loop.Provider = provider
	loop.MaxOutputTokens = 16
	loop.MaxTurns = 2
	return loop, input, host, provider, target
}
func b199FinalEvents() []ports.ModelEvent {
	return []ports.ModelEvent{{Kind: ports.TextDelta, Text: "done"}, {Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3}}, {Kind: ports.Done, StopReason: "stop"}}
}
func b199PatchEvents() []ports.ModelEvent {
	return []ports.ModelEvent{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "patch", Name: "apply_patch", Arguments: mustJSON(tools.PatchArguments{Path: "target.txt", Mode: "update", ExpectedSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("line1\nline2\nline3\nline4\nline5\nline6\nbefore\n"))), Replacements: []tools.Replacement{{Old: "before\n", New: "after\n"}}})}}, {Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3}}, {Kind: ports.Done}}
}
func TestSharedModelOutputB199CommitOrder(t *testing.T) {
	loop, input, h, p, _ := b199Fixture(t, [][]ports.ModelEvent{b199FinalEvents()})
	if _, e := loop.Run(t.Context(), input); e != nil {
		t.Fatal(e)
	}
	if h.before != 1 || h.after != 1 || p.calls != 1 {
		t.Fatalf("reserve/physical/settle %d/%d/%d", h.before, p.calls, h.after)
	}
	ev, e := loop.Journal.Load(t.Context(), input.RunID)
	if e != nil || countEvent(ev, domain.EventModelRequestStarted) != 1 || countEvent(ev, domain.EventModelResponseFinished) != 1 || ev[len(ev)-1].Type != domain.EventRunCompleted {
		t.Fatal("native journal failed", e)
	}
}
func TestSharedModelOutputB199HoldOriginal(t *testing.T) {
	for _, kind := range []string{"reserve-error", "zero-cap", "over-cap", "cancel-reserve", "stream-unknown", "malformed-stream", "cancel-stream", "settle-error"} {
		t.Run(kind, func(t *testing.T) {
			scripts := [][]ports.ModelEvent{b199PatchEvents(), b199FinalEvents()}
			if kind == "malformed-stream" {
				scripts[0] = []ports.ModelEvent{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "bad", Name: "apply_patch", Arguments: json.RawMessage(`[]`)}}, {Kind: ports.Done}}
			}
			if kind == "stream-unknown" {
				scripts[0] = []ports.ModelEvent{{Kind: ports.TextDelta, Text: "unfinished"}}
			}
			loop, input, h, p, target := b199Fixture(t, scripts)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch kind {
			case "reserve-error":
				h.prepareErr = errors.New("synthetic failure")
			case "zero-cap":
				h.cap = 0
			case "over-cap":
				h.cap = 17
			case "cancel-reserve":
				h.cancel = cancel
				h.prepareErr = context.Canceled
			case "cancel-stream":
				p.cancel = cancel
			case "settle-error":
				h.postErr = errors.New("synthetic failure")
			}
			_, e := loop.Run(ctx, input)
			if !errors.Is(e, ErrSharedModelOutputHoldV1) || errors.Is(e, context.Canceled) {
				t.Errorf("not dedicated hold: %v", e)
			}
			ev, e := loop.Journal.Load(t.Context(), input.RunID)
			if e != nil {
				t.Fatal(e)
			}
			physical := 0
			tail := domain.EventModelRequestStarted
			if kind == "stream-unknown" || kind == "malformed-stream" || kind == "cancel-stream" || kind == "settle-error" {
				physical = 1
			}
			post := 0
			if kind == "settle-error" {
				post = 1
				tail = domain.EventModelResponseFinished
			}
			if h.before != 1 || p.calls != physical || h.after != post || countEvent(ev, domain.EventModelRequestStarted) != 1 || ev[len(ev)-1].Type != tail || countEvent(ev, domain.EventOperationStarted) != 0 {
				t.Errorf("attempt escaped hold: reserve=%d physical=%d settle=%d tail=%s", h.before, p.calls, h.after, ev[len(ev)-1].Type)
			}
			b, e := os.ReadFile(target)
			if e != nil || string(b) != "line1\nline2\nline3\nline4\nline5\nline6\nbefore\n" {
				t.Fatal("effect escaped hold", e)
			}
			if _, e = loop.Resume(t.Context(), input, ports.Approval{}); !errors.Is(e, ErrSharedModelOutputHoldV1) {
				t.Errorf("generic resume not held: %v", e)
			}
			if _, e = loop.Run(t.Context(), input); !errors.Is(e, ErrSharedModelOutputHoldV1) {
				t.Errorf("historical model Run not held: %v", e)
			}
			after, e := loop.Journal.Load(t.Context(), input.RunID)
			if e != nil || !reflect.DeepEqual(ev, after) {
				t.Error("held replay mutated history", e)
			}
		})
	}
}

// Real synthetic patch only after committed settled usage; a second model
// request has its own reservation/response and cannot borrow prior receipt.
func TestSharedModelOutputB199TwoOriginalAttempts(t *testing.T) {
	loop, input, h, p, target := b199Fixture(t, [][]ports.ModelEvent{b199PatchEvents(), b199FinalEvents()})
	// Check actual post is observed before native patch proposal and second start.
	loop.OnEvent = func(e domain.Event) {
		switch e.Type {
		case domain.EventToolCallProposed:
			if h.after != 1 {
				t.Error("tool before post receipt")
			}
		case domain.EventModelRequestStarted:
			if h.before == 1 && h.after != 1 {
				t.Error("second start before first post")
			}
		}
	}
	limit := uint64(2)
	loop.WorkflowModelRequestAllowance = &limit
	if _, e := loop.Run(t.Context(), input); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(target)
	if e != nil || string(b) != "line1\nline2\nline3\nline4\nline5\nline6\nafter\n" || h.before != 2 || p.calls != 2 || h.after != 2 {
		t.Fatalf("patch/second attempt failed %d/%d/%d %v", h.before, p.calls, h.after, e)
	}
	events, e := loop.Journal.Load(t.Context(), input.RunID)
	if e != nil || countEvent(events, domain.EventModelRequestStarted) != 2 || countEvent(events, domain.EventModelResponseFinished) != 2 || countEvent(events, domain.EventOperationSucceeded) != 1 {
		t.Fatal("unexpected native facts", e)
	}
	ids := map[domain.AttemptID]bool{}
	for _, ev := range events {
		if ev.Type == domain.EventModelRequestStarted {
			if ev.AttemptID == nil || ids[*ev.AttemptID] {
				t.Fatal("attempt duplicate")
			}
			ids[*ev.AttemptID] = true
		}
		if ev.Type == domain.EventModelResponseFinished {
			if ev.AttemptID == nil || !ids[*ev.AttemptID] {
				t.Fatal("response not original")
			}
		}
	}
}

// No production shared ledger is imitated by this deliberately incorrect Host;
// verify Core itself refuses unknown or exceeding response even on false nil.
type b199FalseSuccessHost struct{ *b199Host }

func (h b199FalseSuccessHost) ObserveCommittedModelResponseV1(ctx context.Context, a ports.ModelAttempt, e domain.Event) error {
	h.after++
	h.check(ctx, a, e, domain.EventModelResponseFinished)
	return nil
}
func TestSharedModelOutputB199InvalidUsageFalseSuccess(t *testing.T) {
	for _, usage := range []*ports.Usage{nil, {PromptTokens: 1, CompletionTokens: 0, TotalTokens: 1}, {PromptTokens: 1, CompletionTokens: 2, TotalTokens: 0}, {PromptTokens: 1, CompletionTokens: 9, TotalTokens: 10}} {
		t.Run(fmt.Sprint(usage), func(t *testing.T) {
			script := b199PatchEvents()
			if usage == nil {
				script = append(script[:1], script[2:]...)
			} else {
				script[1].Usage = usage
			}
			loop, input, h, p, _ := b199Fixture(t, [][]ports.ModelEvent{script, b199FinalEvents()})
			loop.SharedModelOutputHostV1 = b199FalseSuccessHost{h}
			if _, e := loop.Run(t.Context(), input); !errors.Is(e, ErrSharedModelOutputHoldV1) {
				t.Fatal("invalid usage not held", e)
			}
			events, e := loop.Journal.Load(t.Context(), input.RunID)
			if e != nil || h.after != 1 || p.calls != 1 || events[len(events)-1].Type != domain.EventModelResponseFinished || countEvent(events, domain.EventOperationStarted) != 0 {
				t.Fatal("false success consumed", e)
			}
			files, e := os.ReadDir(h.dir)
			if e != nil || len(files) != 1 {
				t.Fatal("false success recorded any extra receipt", e)
			}
		})
	}
}
func TestSharedModelOutputB199OtherEntryFencesAndLegacy(t *testing.T) {
	loop, input, h, p, target := b199Fixture(t, [][]ports.ModelEvent{b199FinalEvents()})
	before, e := loop.Journal.Load(t.Context(), input.RunID)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	begin := func(context.Context, ports.BoundedApprovalPendingV1, func(domain.BoundedApprovalGrantedPayloadV1, time.Time) error) error {
		calls++
		return errors.New("must not invoke")
	}
	for _, f := range []func() (Result, error){func() (Result, error) { return loop.ResumeBoundedApprovalV1(t.Context(), input, begin) }, func() (Result, error) { return loop.ResumeScriptedBoundedApprovalV1(t.Context(), input, begin) }, func() (Result, error) {
		return loop.RunScriptedToolPlan(t.Context(), input, ports.Approval{}, []ports.ToolCall{*b199PatchEvents()[0].ToolCall})
	}} {
		if _, e = f(); !errors.Is(e, ErrSharedModelOutputHoldV1) {
			t.Fatal("other route not held", e)
		}
	}
	loop.MaxOutputTokens = 0
	if _, e = loop.Run(t.Context(), input); !errors.Is(e, ErrSharedModelOutputHoldV1) {
		t.Fatal("unbounded entered", e)
	}
	after, e := loop.Journal.Load(t.Context(), input.RunID)
	if e != nil || !reflect.DeepEqual(before, after) || calls != 0 || h.before != 0 || h.after != 0 || p.calls != 0 {
		t.Fatal("other route changed original", e)
	}
	b, e := os.ReadFile(target)
	if e != nil || string(b) != "line1\nline2\nline3\nline4\nline5\nline6\nbefore\n" {
		t.Fatal("other route effect", e)
	}
	// Same ordinary fixture with opt-out, existing local provider unchanged.
	loop.SharedModelOutputHostV1 = nil
	loop.Provider = p.next
	loop.MaxOutputTokens = 16
	if _, e = loop.Run(t.Context(), input); e != nil {
		t.Fatal("legacy opt-out changed", e)
	}
	if h.before != 0 || h.after != 0 || p.calls != 0 {
		t.Fatal("opt-out invoked hook")
	}
}
