package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// Only the closed event scalars are inspected: no text, tool arguments or protocol
// reasoning blocks are stored in the diagnostic observation.
type coordinatorDiagnosticFactsB106 struct {
	Events   []ports.ModelEventKind
	TextSeen bool
	Usage    *ports.Usage
	Finish   string
}

func (f *coordinatorDiagnosticFactsB106) observe(e ports.ModelEvent) {
	f.Events = append(f.Events, e.Kind)
	switch e.Kind {
	case ports.TextDelta:
		f.TextSeen = f.TextSeen || e.Text != ""
	case ports.UsageEvent:
		if e.Usage != nil {
			copied := *e.Usage
			f.Usage = &copied
		}
	case ports.Done:
		f.Finish = e.StopReason
	}
}

func checkCoordinatorDiagnosticWireB106(t *testing.T, r *http.Request) {
	t.Helper()
	var body struct {
		Model         string `json:"model"`
		MaxTokens     int    `json:"max_tokens"`
		Stream        bool   `json:"stream"`
		StreamOptions struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
		Tools []json.RawMessage `json:"tools"`
	}
	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" ||
		json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "synthetic-b106" ||
		body.MaxTokens != 4000 || !body.Stream || !body.StreamOptions.IncludeUsage || len(body.Tools) != 0 {
		t.Error("unexpected synthetic no-tool request or physical output cap")
	}
}

func coordinatorDiagnosticContextB106(ctx context.Context) context.Context {
	return ports.WithModelAttempt(ctx, ports.ModelAttempt{RemainingOutput: 4000})
}

func TestCoordinatorSSEDiagnosticFactsB106(t *testing.T) {
	const done = "data: [DONE]\n\n"
	const length = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":4000,\"total_tokens\":4007}}\n\n"
	// Synthetic field marker only; no real model thinking text is read or retained.
	const reasoningOnly = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"fixture-private-field-marker\"}}]}\n\n"
	const validStop = "data: {\"choices\":[{\"delta\":{\"content\":\"synthetic\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":5,\"total_tokens\":12}}\n\n"
	const noUsage = "data: {\"choices\":[{\"delta\":{\"content\":\"synthetic\"},\"finish_reason\":\"stop\"}]}\n\n"
	const visible = "data: {\"choices\":[{\"delta\":{\"content\":\"synthetic\"}}]}\n\n"
	const invalidUsage = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":5,\"total_tokens\":99}}\n\n"
	usageLength := &ports.Usage{PromptTokens: 7, CompletionTokens: 4000, TotalTokens: 4007}
	usageStop := &ports.Usage{PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12}
	for _, tc := range []struct {
		name, stream string
		allowed      []string
		facts        coordinatorDiagnosticFactsB106
		invalid      bool
	}{
		{"length-complete-valid-usage", length + done, []string{contract.StopReasonStop, contract.StopReasonLength}, coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.UsageEvent, ports.Done}, Usage: usageLength, Finish: contract.StopReasonLength}, false},
		{"reasoning-only-length-no-visible-answer", reasoningOnly + length + done, []string{contract.StopReasonStop, contract.StopReasonLength}, coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.UsageEvent, ports.Done}, Usage: usageLength, Finish: contract.StopReasonLength}, false},
		{"length-done-but-disallowed", length + done, []string{contract.StopReasonStop}, coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.UsageEvent, ports.Done}, Usage: usageLength, Finish: contract.StopReasonLength}, true},
		{"normal-complete", validStop + done, []string{contract.StopReasonStop}, coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.UsageEvent, ports.TextDelta, ports.Done}, TextSeen: true, Usage: usageStop, Finish: contract.StopReasonStop}, false},
		{"finish-and-usage-but-eof-before-done", validStop, []string{contract.StopReasonStop}, coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.UsageEvent, ports.TextDelta}, TextSeen: true, Usage: usageStop}, true},
		{"done-without-required-usage", noUsage + done, []string{contract.StopReasonStop}, coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.TextDelta, ports.Done}, TextSeen: true, Finish: contract.StopReasonStop}, true},
		{"malformed-after-visible-text", visible + "data: {\n\n", []string{contract.StopReasonStop}, coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.TextDelta}, TextSeen: true}, true},
		{"invalid-usage-rejected-before-callback", invalidUsage + done, []string{contract.StopReasonStop}, coordinatorDiagnosticFactsB106{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				checkCoordinatorDiagnosticWireB106(t, r)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.stream)
			}))
			defer server.Close()
			client := Client{BaseURL: server.URL, HTTPClient: server.Client(), DisableRetry: true,
				Requirements: Requirements{RequireUsage: true, AllowedStopReasons: tc.allowed}}
			var facts coordinatorDiagnosticFactsB106
			err := client.Stream(coordinatorDiagnosticContextB106(t.Context()), ports.ModelRequest{Model: "synthetic-b106"}, func(e ports.ModelEvent) error {
				if tc.name == "reasoning-only-length-no-visible-answer" && (e.Text != "" || len(e.ProtocolBlocks) != 0 || e.ToolCall != nil) {
					t.Error("non-answer field escaped into adapter semantic events")
				}
				facts.observe(e)
				return nil
			})
			if attempts.Load() != 1 || !reflect.DeepEqual(facts, tc.facts) {
				t.Fatalf("physical attempts=%d; event facts differ: got %+v, expected %+v", attempts.Load(), facts, tc.facts)
			}
			if tc.invalid {
				var classified ports.ClassifiedError
				var typed *ProviderError
				if !errors.As(err, &classified) || !errors.As(err, &typed) ||
					classified.ErrorClass() != "invalid_response" || classified.IsRetryable() || typed.StatusCode != 0 {
					t.Fatalf("expected typed nonretryable invalid_response, got type %T", err)
				}
			} else if err != nil {
				t.Fatalf("expected adapter success, got type %T", err)
			}
		})
	}
}

func TestCoordinatorSSEInterruptFactsB106(t *testing.T) {
	for _, mode := range []string{"context-cancel", "context-deadline", "http-client-timeout"} {
		t.Run(mode, func(t *testing.T) {
			var attempts atomic.Int32
			seen := make(chan struct{})
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				checkCoordinatorDiagnosticWireB106(t, r)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"synthetic\"}}]}\n\n")
				w.(http.Flusher).Flush()
				// Keep the body open until the client returns. A competing server EOF
				// on request cancellation can otherwise surface invalid_response before
				// the decoder observes the parent cancellation.
				<-seen
			}))
			defer func() { close(seen); server.Close() }()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			httpClient := server.Client()
			httpClient.Timeout = 5 * time.Second
			if mode == "context-deadline" {
				var deadlineCancel context.CancelFunc
				ctx, deadlineCancel = context.WithTimeout(ctx, 2*time.Second)
				defer deadlineCancel()
			} else if mode == "http-client-timeout" {
				httpClient.Timeout = 2 * time.Second
			}
			client := Client{BaseURL: server.URL, HTTPClient: httpClient, DisableRetry: true,
				Requirements: Requirements{RequireUsage: true, AllowedStopReasons: []string{contract.StopReasonStop}}}
			var facts coordinatorDiagnosticFactsB106
			err := client.Stream(coordinatorDiagnosticContextB106(ctx), ports.ModelRequest{Model: "synthetic-b106"}, func(e ports.ModelEvent) error {
				facts.observe(e)
				if mode == "context-cancel" && e.Kind == ports.TextDelta {
					cancel()
				}
				return nil
			})
			want := coordinatorDiagnosticFactsB106{Events: []ports.ModelEventKind{ports.TextDelta}, TextSeen: true}
			if attempts.Load() != 1 || !reflect.DeepEqual(facts, want) {
				t.Fatalf("attempts=%d facts=%+v", attempts.Load(), facts)
			}
			switch mode {
			case "context-cancel":
				if !errors.Is(err, context.Canceled) || ctx.Err() != context.Canceled {
					t.Fatalf("expected actual parent cancellation, got type %T", err)
				}
			case "context-deadline":
				if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != context.DeadlineExceeded {
					t.Fatalf("expected actual parent deadline, got type %T", err)
				}
			case "http-client-timeout":
				var typed *ProviderError
				var timeout net.Error
				if ctx.Err() != nil || !errors.As(err, &typed) || typed.ErrorClass() != "transport" ||
					!typed.IsRetryable() || !errors.As(err, &timeout) || !timeout.Timeout() {
					t.Fatalf("expected transport timeout while parent context is live, got type %T", err)
				}
			}
		})
	}
}
