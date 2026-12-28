package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	"github.com/fxbin/yifold/internal/contract"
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

func TestRecoverableOpenReadonlyFinalUsageV1(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*modelResponsePayload, *ReadOnlyFinalResponseBudget)
		extra  domain.EventType
		good   bool
	}{
		{"within", nil, "", true},
		{"missing", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { r.Usage = nil }, "", false},
		{"estimated", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { r.UsageEstimated = true }, "", false},
		{"input-over", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { b.MaxInputTokens = 1 }, "", false},
		{"output-over", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { b.MaxOutputTokens = 2 }, "", false},
		{"cost-over", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { b.MaxCostUSD = 4 }, "", false},
		{"cost-nonfinite", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { b.MaxCostUSD = math.NaN() }, "", false},
		{"missing-pricing", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { b.InputTokenUSD = 0 }, "", false},
		{"sum-overflow", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) {
			r.Usage.PromptTokens = math.MaxInt
			r.Usage.TotalTokens = 0
		}, "", false},
		{"bad-total", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { r.Usage.TotalTokens = 3 }, "", false},
		{"negative", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { r.Usage.PromptTokens = -1 }, "", false},
		{"no-requests", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { b.ModelRequests = 0 }, "", false},
		{"truncated", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) { r.StopReason = "length" }, "", false},
		{"tool-continuation", func(r *modelResponsePayload, b *ReadOnlyFinalResponseBudget) {
			r.StopReason = "tool_calls"
			r.ToolCalls = []ports.ToolCall{{ID: "read", Name: "read_file", Arguments: []byte("{\"path\":\"x\"}")}}
		}, "", false},
		{"half-assistant", nil, domain.EventAssistantMessageAppended, false},
		{"half-verification", nil, domain.EventVerificationStarted, false},
		{"unknown", nil, domain.EventModelRequestStarted, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := memory.New()
			ctx := context.Background()
			r, turn, a := domain.NewRunID(), domain.NewTurnID(), domain.NewAttemptID()
			appendInitialRunningEvents(t, j, r, "paid response")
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
			b := ReadOnlyFinalResponseBudget{ModelRequests: 1, MaxTurns: 1, MaxToolCalls: 1, MaxInputTokens: 2, MaxOutputTokens: 3, MaxCostUSD: 5, InputTokenUSD: 1, OutputTokenUSD: 1}
			res := modelResponsePayload{Text: "paid final", Usage: &ports.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5}, StopReason: "stop"}
			if tc.mutate != nil {
				tc.mutate(&res, &b)
			}
			if tc.extra != domain.EventModelRequestStarted {
				add(domain.EventModelResponseFinished, &a, res)
			}
			switch tc.extra {
			case domain.EventAssistantMessageAppended:
				add(tc.extra, nil, domain.AssistantMessagePayload{Text: res.Text})
			case domain.EventVerificationStarted:
				add(tc.extra, nil, map[string]any{"verification_id": "verify_fixture", "last_mutation_seq": 0})
			}
			ev, e := j.Load(ctx, r)
			if e != nil {
				t.Fatal(e)
			}
			got, e := RecoverableOpenReadOnlyFinalResponse(ev, b)
			if tc.good {
				if e != nil || got != res.Text {
					t.Fatal(got, e)
				}
			} else if e == nil || got != "" {
				t.Fatal("unsafe response", got, e)
			}
			if _, e := RecoverableClosedReadOnlyFinalResponse(ev); e == nil {
				t.Fatal("old mode accepted open cut")
			}
		})
	}
}

func TestRecoverableOpenReadonlyFinalCumulativeV1(t *testing.T) {
	for _, mode := range []string{"exact", "input", "output", "cost", "prior-cap", "count", "turns", "wrong-result-ref", "wrong-attempt", "prior-estimated", "cumulative-overflow"} {
		t.Run(mode, func(t *testing.T) {
			j := memory.New()
			ctx := context.Background()
			r := domain.NewRunID()
			appendInitialRunningEvents(t, j, r, "two responses")
			t1, t2 := domain.NewTurnID(), domain.NewTurnID()
			a1, a2 := domain.NewAttemptID(), domain.NewAttemptID()
			op := domain.NewOperationID()
			seq := uint64(2)
			add := func(kind domain.EventType, turn domain.TurnID, attempt *domain.AttemptID, operation *domain.OperationID, payload any) {
				t.Helper()
				if _, e := j.Append(ctx, seq, domain.EventDraft{RunID: r, WorkspaceHash: "workspace", Type: kind, TurnID: &turn, AttemptID: attempt, OperationID: operation, Payload: mustJSON(payload)}); e != nil {
					t.Fatal(e)
				}
				seq++
			}
			b := ReadOnlyFinalResponseBudget{ModelRequests: 2, MaxTurns: 2, MaxToolCalls: 1, MaxInputTokens: 4, MaxOutputTokens: 4, MaxCostUSD: 8, InputTokenUSD: 1, OutputTokenUSD: 1}
			usage1 := &ports.Usage{PromptTokens: 2, CompletionTokens: 2, TotalTokens: 4}
			usage2 := &ports.Usage{PromptTokens: 2, CompletionTokens: 2, TotalTokens: 4}
			switch mode {
			case "input":
				b.MaxInputTokens = 3
			case "output":
				b.MaxOutputTokens = 3
			case "cost":
				b.MaxCostUSD = 7
			case "prior-cap":
				b.MaxOutputTokens = 2
				usage2.CompletionTokens = 0
				usage2.TotalTokens = 2
			case "count":
				b.ModelRequests = 1
			case "turns":
				b.MaxTurns = 1
			case "cumulative-overflow":
				b.MaxInputTokens = 0
				b.MaxOutputTokens = 0
				b.MaxCostUSD = 0
				usage1.PromptTokens = math.MaxInt - 2
				usage1.TotalTokens = 0
				usage2.PromptTokens = 3
				usage2.TotalTokens = 0
			}
			request := map[string]any{"provider": "synthetic", "model": "synthetic"}
			call := ports.ToolCall{ID: "original", Name: "read_file", Arguments: []byte("{\"path\":\"x\"}")}
			add(domain.EventTurnOpened, t1, nil, nil, map[string]any{"turn": 1})
			add(domain.EventModelRequestStarted, t1, &a1, nil, request)
			add(domain.EventModelResponseFinished, t1, &a1, nil, modelResponsePayload{ToolCalls: []ports.ToolCall{call}, Usage: usage1, UsageEstimated: mode == "prior-estimated", StopReason: "tool_calls"})
			add(domain.EventToolCallProposed, t1, nil, &op, toolCallPayload{CallID: call.ID, ToolName: call.Name, Arguments: call.Arguments})
			add(domain.EventPolicyDecided, t1, nil, &op, policyDecisionPayload{Effect: "allow", Rule: "readonly", Fingerprint: "sha256:" + strings.Repeat("b", 64)})
			add(domain.EventOperationStarted, t1, nil, &op, operationPayload{ToolName: call.Name, SideEffectClass: "none"})
			result := contract.ToolResult{OK: true, Code: "ok", Preview: "data"}
			raw, e := contract.EncodeRedactedJSON(result)
			if e != nil {
				t.Fatal(e)
			}
			hash := sha256.Sum256(raw)
			ref := &contract.Ref{SHA256: "sha256:" + hex.EncodeToString(hash[:]), Bytes: int64(len(raw)), MediaType: "application/json"}
			if mode == "wrong-result-ref" {
				ref.SHA256 = "sha256:" + strings.Repeat("a", 64)
			}
			add(domain.EventOperationSucceeded, t1, nil, &op, operationPayload{ToolName: call.Name, Result: result, ResultRef: ref})
			add(domain.EventToolResultAppended, t1, nil, &op, result)
			add(domain.EventTurnClosed, t1, nil, nil, domain.TurnClosedPayload{Outcome: "continue"})
			add(domain.EventTurnOpened, t2, nil, nil, map[string]any{"turn": 2})
			add(domain.EventModelRequestStarted, t2, &a2, nil, request)
			responseAttempt := a2
			if mode == "wrong-attempt" {
				responseAttempt = domain.NewAttemptID()
			}
			add(domain.EventModelResponseFinished, t2, &responseAttempt, nil, modelResponsePayload{Text: "paid final", Usage: usage2, StopReason: "stop"})
			ev, e := j.Load(ctx, r)
			if e != nil {
				t.Fatal(e)
			}
			if _, re := domain.Replay(ev); re != nil {
				t.Fatal("fixture must replay before exact recovery decision", re)
			}
			got, e := RecoverableOpenReadOnlyFinalResponse(ev, b)
			if mode == "exact" {
				if e != nil || got != "paid final" {
					p, re := domain.Replay(ev)
					t.Logf("projection=%+v replay=%v", p, re)
					for _, x := range ev {
						t.Logf("%s %s", x.Type, x.Payload)
					}
					t.Fatal(got, e)
				}
			} else if e == nil || got != "" {
				t.Fatal("invalid cumulative response admitted", got, e)
			}
		})
	}
}
