package openaicompat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// These cases prove the actual wire and port boundary, not a real model's token
// consumption. Only numeric usage and closed completion facts are observed.
func TestCoordinatorExplicitOutputCapWireB108(t *testing.T) {
	ownerRejected := errors.New("synthetic caller output budget exceeded")
	for _, tc := range []struct {
		name                                    string
		generation, remaining, wire, completion int
		finish                                  string
		visible, ownerReject                    bool
	}{
		{"legacy-4000-unchanged", 16384, 4000, 4000, 4000, contract.StopReasonLength, false, false},
		{"reviewed-16384-normal-completion", 16384, 16384, 16384, 12000, contract.StopReasonStop, true, false},
		{"reviewed-16384-length", 16384, 16384, 16384, 16384, contract.StopReasonLength, false, false},
		{"smaller-generation-wins", 8192, 16384, 8192, 6000, contract.StopReasonStop, true, false},
		{"smaller-original-remaining-wins", 16384, 7000, 7000, 6000, contract.StopReasonStop, true, false},
		{"remaining-with-no-generation-cap", 0, 16384, 16384, 5000, contract.StopReasonStop, true, false},
		{"provider-over-cap-accounting-remains-observable", 16384, 16384, 16384, 16385, contract.StopReasonStop, true, false},
		{"actual-caller-budget-reject-no-retry", 16384, 16384, 16384, 16385, contract.StopReasonStop, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				var body struct {
					Model               string            `json:"model"`
					Stream              bool              `json:"stream"`
					MaxTokens           *int              `json:"max_tokens"`
					MaxCompletionTokens *int              `json:"max_completion_tokens"`
					Tools               []json.RawMessage `json:"tools"`
					Options             struct {
						IncludeUsage bool `json:"include_usage"`
					} `json:"stream_options"`
				}
				if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" ||
					json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "synthetic-b108" ||
					!body.Stream || !body.Options.IncludeUsage || len(body.Tools) != 0 ||
					body.MaxTokens == nil || *body.MaxTokens != tc.wire || body.MaxCompletionTokens != nil {
					t.Error("serialized Chat Completions request did not retain the exact min cap")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.visible {
					_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"synthetic\"}}]}\n\n")
				}
				_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":%d,\"total_tokens\":%d}}\n\ndata: [DONE]\n\n", tc.finish, tc.completion, tc.completion+7)
			}))
			defer server.Close()
			client := Client{BaseURL: server.URL, HTTPClient: server.Client(), DisableRetry: true,
				Requirements: Requirements{RequireUsage: true, AllowedStopReasons: []string{contract.StopReasonStop, contract.StopReasonLength}}}
			if tc.generation != 0 {
				client.Generation = &GenerationOptions{MaxOutputTokens: tc.generation}
			}
			ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{RemainingOutput: tc.remaining})
			var kinds []ports.ModelEventKind
			visible := false
			var usage *ports.Usage
			finish := ""
			err := client.Stream(ctx, ports.ModelRequest{Model: "synthetic-b108"}, func(ev ports.ModelEvent) error {
				kinds = append(kinds, ev.Kind)
				switch ev.Kind {
				case ports.TextDelta:
					visible = visible || ev.Text != ""
				case ports.UsageEvent:
					if ev.Usage == nil || usage != nil {
						t.Fatal("missing or duplicate usage")
					}
					copied := *ev.Usage
					usage = &copied
					// The adapter validates accounting, not the caller's authority.
					// An explicit application budget rejects a reported excess.
					if tc.ownerReject && usage.CompletionTokens > tc.remaining {
						return ownerRejected
					}
				case ports.Done:
					finish = ev.StopReason
				default:
					t.Error("unexpected semantic event")
				}
				if len(ev.ProtocolBlocks) != 0 || ev.ToolCall != nil {
					t.Error("unexpected protocol block or tool action in no-tool scenario")
				}
				return nil
			})
			wantUsage := &ports.Usage{PromptTokens: 7, CompletionTokens: tc.completion, TotalTokens: tc.completion + 7}
			wantKinds := []ports.ModelEventKind{}
			if tc.visible {
				wantKinds = append(wantKinds, ports.TextDelta)
			}
			wantKinds = append(wantKinds, ports.UsageEvent)
			if tc.ownerReject {
				if !errors.Is(err, ownerRejected) || finish != "" {
					t.Fatalf("caller refusal was lost or treated as completion: %T", err)
				}
			} else {
				wantKinds = append(wantKinds, ports.Done)
				if err != nil || finish != tc.finish {
					t.Fatalf("adapter accounting or stop mismatch: error type %T", err)
				}
			}
			if attempts.Load() != 1 || !reflect.DeepEqual(kinds, wantKinds) ||
				!reflect.DeepEqual(usage, wantUsage) || visible != tc.visible {
				t.Fatalf("unexpected event facts/physical calls: attempts=%d usage=%+v kinds=%v visible=%t", attempts.Load(), usage, kinds, visible)
			}
		})
	}
}
