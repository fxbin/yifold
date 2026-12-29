package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const b283RawMarker = "PRIVATE_SYNTHETIC_STREAM_MARKER"

type b283ProviderFunc func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (f b283ProviderFunc) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return f(ctx, r, emit)
}
func b283Loop(t *testing.T, provider ports.Provider) Loop {
	t.Helper()
	reg, e := tools.NewRegistry()
	if e != nil {
		t.Fatal(e)
	}
	workspace, e := tools.NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if e != nil {
		t.Fatal(e)
	}
	gate, e := policy.New("deny", "deny", nil, tools.ApplyPatch{Workspace: workspace})
	if e != nil {
		t.Fatal(e)
	}
	return Loop{Provider: provider, Tools: reg, Gate: gate, Model: "synthetic", MaxTurns: 2}
}
func b283AssertSafe(t *testing.T, e error, class string) {
	t.Helper()
	var c ports.ClassifiedError
	if e == nil || !errors.As(e, &c) || c.ErrorClass() != class || c.IsRetryable() || strings.Contains(e.Error(), b283RawMarker) {
		t.Fatalf("expected safe nonretryable %s, got typed=%v raw_leak=%v nil=%v", class, errors.As(e, &c), e != nil && strings.Contains(e.Error(), b283RawMarker), e == nil)
	}
}

func TestModelCallbackOriginB283(t *testing.T) {
	for _, mode := range []string{"return", "replace", "swallow"} {
		t.Run(mode, func(t *testing.T) {
			l := b283Loop(t, b283ProviderFunc(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				e := emit(ports.ModelEvent{Kind: ports.ModelEventKind(b283RawMarker)})
				if mode == "return" {
					return e
				}
				if mode == "replace" {
					return errors.New(b283RawMarker)
				}
				_ = emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "must not survive"})
				_ = emit(ports.ModelEvent{Kind: ports.Done})
				return nil
			}))
			r, e := l.callModel(t.Context(), nil)
			b283AssertSafe(t, e, "model_callback_event_invalid")
			if r.Text != "" || len(r.ToolCalls) != 0 || r.Usage != nil {
				t.Fatal("partial response escaped")
			}
		})
	}
}
func TestModelCallbackSentinelsB283(t *testing.T) {
	for _, c := range []struct {
		name     string
		args     string
		sentinel error
	}{
		{"malformed", `[`, ports.ErrMalformedToolCallArguments}, {"nonobject", `[]`, ports.ErrMalformedToolCallArguments}, {"sensitive", `{"api_key":"synthetic-private-value"}`, errSensitiveToolArguments},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := b283Loop(t, b283ProviderFunc(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				_ = emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "synthetic-call", Name: "synthetic-tool", Arguments: json.RawMessage(c.args)}})
				_ = emit(ports.ModelEvent{Kind: ports.Done})
				return errors.New(b283RawMarker)
			}))
			r, e := l.callModel(t.Context(), nil)
			if !errors.Is(e, c.sentinel) || strings.Contains(e.Error(), b283RawMarker) || r.Text != "" || len(r.ToolCalls) != 0 {
				t.Fatal("exact sentinel not preserved or raw callback error leaked")
			}
		})
	}
}
func TestModelFinishReasonSanitizedB283(t *testing.T) {
	l := b283Loop(t, &scriptedProvider{scripts: [][]ports.ModelEvent{{{Kind: ports.Done, StopReason: b283RawMarker}}}})
	l.AllowedProviderStopReasons = []string{"stop"}
	_, e := l.callModel(t.Context(), nil)
	var mismatch *ports.ProviderCapabilityMismatchError
	if !errors.As(e, &mismatch) || strings.Contains(e.Error(), b283RawMarker) {
		t.Fatal("declared capability sentinel missing or raw stop leaked")
	}
}
func TestModelCallbackNativeJournalB283(t *testing.T) {
	l := b283Loop(t, b283ProviderFunc(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
		return emit(ports.ModelEvent{Kind: ports.ModelEventKind(b283RawMarker)})
	}))
	j := memory.New()
	id := domain.NewRunID()
	appendInitialRunningEvents(t, j, id, "synthetic callback evidence")
	l.Journal = j
	_, e := l.Run(t.Context(), RunInput{RunID: id, Task: "synthetic callback evidence", WorkspaceHash: "workspace"})
	b283AssertSafe(t, e, "model_callback_event_invalid")
	es, e := j.Load(t.Context(), id)
	if e != nil {
		t.Fatal(e)
	}
	if countEvent(es, domain.EventModelRequestFailed) != 1 || countEvent(es, domain.EventRunFailed) != 1 || countEvent(es, domain.EventModelResponseFinished) != 0 || countEvent(es, domain.EventToolCallProposed) != 0 || countEvent(es, domain.EventOperationStarted) != 0 {
		t.Fatal("native failed attempt shape mismatch")
	}
	for _, ev := range es {
		if strings.Contains(string(ev.Payload), b283RawMarker) {
			t.Fatal("raw stream marker persisted")
		}
	}
	if !containsEventPayload(es, domain.EventModelRequestFailed, `"error_class":"model_callback_event_invalid"`) {
		t.Fatal("callback origin unavailable")
	}
}

func TestModelCallbackKindsB283(t *testing.T) {
	call := ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "same", Name: "read_file", Arguments: json.RawMessage(`{"path":"synthetic.txt"}`)}}
	usage := ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}
	for _, c := range []struct {
		name         string
		events       []ports.ModelEvent
		kind         ports.ModelFailureKindV1
		requireUsage bool
		stops        []string
	}{
		{"after_done", []ports.ModelEvent{{Kind: ports.Done}, {Kind: ports.TextDelta, Text: b283RawMarker}}, ports.ModelFailureCallbackAfterDoneV1, false, nil},
		{"nil_tool", []ports.ModelEvent{{Kind: ports.ToolCallEvent}}, ports.ModelFailureCallbackToolV1, false, nil},
		{"duplicate_tool", []ports.ModelEvent{call, call}, ports.ModelFailureCallbackDuplicateToolV1, false, nil},
		{"nil_usage", []ports.ModelEvent{{Kind: ports.UsageEvent}}, ports.ModelFailureCallbackUsageV1, false, nil},
		{"duplicate_usage", []ports.ModelEvent{usage, usage}, ports.ModelFailureCallbackUsageV1, false, nil},
		{"invalid_usage", []ports.ModelEvent{{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: -1}}}, ports.ModelFailureCallbackUsageNegativeV1, false, nil},
		{"mismatched_usage", []ports.ModelEvent{{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 7}}}, ports.ModelFailureCallbackUsageTotalMismatchV1, false, nil},
		{"incomplete", []ports.ModelEvent{{Kind: ports.TextDelta, Text: b283RawMarker}}, ports.ModelFailureStreamIncompleteV1, false, nil},
		{"usage_missing", []ports.ModelEvent{{Kind: ports.Done}}, ports.ModelFailureStreamUsageMissingV1, true, nil},
		{"stop_missing", []ports.ModelEvent{{Kind: ports.Done}}, ports.ModelFailureStreamStopMissingV1, false, []string{"stop"}},
		{"stop_undeclared", []ports.ModelEvent{{Kind: ports.Done, StopReason: b283RawMarker}}, ports.ModelFailureStreamStopUndeclaredV1, false, []string{"stop"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := b283Loop(t, &scriptedProvider{scripts: [][]ports.ModelEvent{c.events}})
			l.RequireProviderUsage = c.requireUsage
			l.AllowedProviderStopReasons = c.stops
			r, e := l.callModel(t.Context(), nil)
			var d *ports.ModelFailureDiagnosticV1
			if !errors.As(e, &d) || d.Kind() != c.kind || d.IsRetryable() || strings.Contains(e.Error(), b283RawMarker) || r.Text != "" || len(r.ToolCalls) != 0 || r.Usage != nil {
				t.Fatal("unsafe callback kind or partial response escaped", c.name)
			}
		})
	}
	l := b283Loop(t, &scriptedProvider{scripts: [][]ports.ModelEvent{{{Kind: ports.TextDelta, Text: "normal"}, usage, {Kind: ports.Done, StopReason: "stop"}}}})
	l.RequireProviderUsage = true
	l.AllowedProviderStopReasons = []string{"stop"}
	r, e := l.callModel(t.Context(), nil)
	if e != nil || r.Text != "normal" || r.Usage == nil || r.StopReason != "stop" {
		t.Fatal("valid response changed")
	}
}

func TestModelCallbackCancellationAndUpstreamB283(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	l := b283Loop(t, b283ProviderFunc(func(ctx context.Context, _ ports.ModelRequest, _ func(ports.ModelEvent) error) error {
		cancel()
		return ctx.Err()
	}))
	if _, e := l.callModel(ctx, nil); !errors.Is(e, context.Canceled) {
		t.Fatal("direct cancellation identity changed")
	}
	// P0a owns callback and post-stream validation only; an upstream error without
	// a callback is still original. P0b sanitizes that distinct boundary later.
	upstream := errors.New(b283RawMarker)
	l = b283Loop(t, b283ProviderFunc(func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error { return upstream }))
	if _, e := l.callModel(t.Context(), nil); !errors.Is(e, upstream) {
		t.Fatal("upstream handling changed before its separate implementation")
	}
}
