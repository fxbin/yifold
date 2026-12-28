package agent

import (
	"context"
	"testing"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestRecoverableClosedReadonlyFinalV1(t *testing.T) {
	for _, mode := range []string{"valid", "open", "unknown", "different", "truncated", "tool", "verified"} {
		t.Run(mode, func(t *testing.T) {
			j := memory.New()
			ctx := context.Background()
			r, turn, a := domain.NewRunID(), domain.NewTurnID(), domain.NewAttemptID()
			appendInitialRunningEvents(t, j, r, "pure final")
			seq := uint64(2)
			add := func(kind domain.EventType, attempt *domain.AttemptID, payload any) {
				t.Helper()
				if _, e := j.Append(ctx, seq, domain.EventDraft{RunID: r, WorkspaceHash: "workspace", Type: kind, TurnID: &turn, AttemptID: attempt, Payload: mustJSON(payload)}); e != nil {
					t.Fatal(e)
				}
				seq++
			}
			add(domain.EventTurnOpened, nil, map[string]any{"turn": 1})
			add(domain.EventModelRequestStarted, &a, map[string]any{"provider": "synthetic", "model": "synthetic"})
			if mode != "unknown" {
				response := modelResponsePayload{Text: "original final fact", Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}, StopReason: "stop"}
				if mode == "truncated" {
					response.StopReason = "length"
					response.Text = ""
				}
				if mode == "tool" {
					response.ToolCalls = []ports.ToolCall{{ID: "unexpected", Name: "read_file", Arguments: []byte("{\"path\":\"x\"}")}}
				}
				add(domain.EventModelResponseFinished, &a, response)
				if mode != "open" {
					text := "original final fact"
					if mode == "different" {
						text = "changed"
					}
					add(domain.EventAssistantMessageAppended, nil, domain.AssistantMessagePayload{Text: text})
					add(domain.EventVerificationStarted, nil, map[string]any{"verification_id": "verify_fixture", "last_mutation_seq": 0})
					add(domain.EventVerificationFinished, nil, domain.VerificationFinishedPayload{VerificationID: "verify_fixture", OK: mode == "verified"})
					add(domain.EventTurnClosed, nil, domain.TurnClosedPayload{Outcome: "final"})
				}
			}
			ev, e := j.Load(ctx, r)
			if e != nil {
				t.Fatal(e)
			}
			got, e := RecoverableClosedReadOnlyFinalResponse(ev)
			if mode == "valid" {
				if e != nil || got != "original final fact" {
					t.Fatal(got, e)
				}
			} else if e == nil || got != "" {
				t.Fatal("unsafe or incomplete final fact accepted", got, e)
			}
		})
	}
}
