package app

import (
	"context"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type nativeDiscoveryWireFixture func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (f nativeDiscoveryWireFixture) Stream(c context.Context, r ports.ModelRequest, e func(ports.ModelEvent) error) error {
	return f(c, r, e)
}

func TestNativeDiscoveryStrictWireProvider(t *testing.T) {
	for _, name := range []string{"pass", "extra_input", "wrong_model", "wrong_system", "missing_usage", "duplicate_usage", "bad_total", "over_cap", "tool_event", "wrong_stop", "protocol_blocks", "over_cost", "second_stream"} {
		t.Run(name, func(t *testing.T) {
			stage := DiscoverySendStage{RoleID: "discovery-planner", MaxTurns: 1, InputTokenBudget: 1000, OutputTokenBudget: 120, EffectiveOutputCap: 100, Tools: 0}
			if name == "over_cost" {
				stage.MaxCostUSD = 0.00001
			}
			question := "synthetic exact JSON"
			w := newNativeDiscoveryWire(stage, config.ProtocolOpenAIChatCompletions, "synthetic", question)
			calls, emitted := 0, 0
			req := ports.ModelRequest{Model: "synthetic", Messages: []ports.Message{{Role: "system", Content: assistant.DiscoveryRole(false).Instructions}, {Role: "user", Content: question}}}
			switch name {
			case "extra_input":
				req.Messages = append(req.Messages, ports.Message{Role: "user", Content: "foreign synthetic private data"})
			case "wrong_model":
				req.Model = "other"
			case "wrong_system":
				req.Messages[0].Content = "foreign user system"
			}
			events := []ports.ModelEvent{{Kind: ports.TextDelta, Text: "{ }"}, {Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28}}, {Kind: ports.Done, StopReason: "stop"}}
			switch name {
			case "missing_usage":
				events = []ports.ModelEvent{events[0], events[2]}
			case "duplicate_usage":
				events = append(events[:2], events[1], events[2])
			case "bad_total":
				events[1].Usage.TotalTokens = 29
			case "over_cap":
				events[1].Usage.CompletionTokens = 101
				events[1].Usage.TotalTokens = 121
			case "tool_event":
				events[0] = ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{Name: "unexpected"}}
			case "wrong_stop":
				events[2].StopReason = "length"
			case "protocol_blocks":
				events[2].ProtocolBlocks = []ports.ProtocolBlock{{Type: "thinking", Thinking: "fixture"}}
			}
			p := nativeDiscoveryStrictProvider{wire: w, inputRate: 0.000001, outputRate: 0.000002, next: nativeDiscoveryWireFixture(func(c context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				calls++
				attempt, ok := ports.CurrentModelAttempt(c)
				if !ok || attempt.RemainingOutput != 100 {
					t.Fatal("wire cap not tightened")
				}
				for _, event := range events {
					if e := emit(event); e != nil {
						return e
					}
				}
				return nil
			})}
			ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: 120})
			err := p.Stream(ctx, req, func(ports.ModelEvent) error { emitted++; return nil })
			if name == "pass" || name == "second_stream" {
				if err != nil || calls != 1 || emitted != 3 {
					t.Fatal(err, calls, emitted)
				}
				if err = p.Stream(ctx, req, func(ports.ModelEvent) error { return nil }); err == nil || calls != 1 {
					t.Fatal("repeat stream accepted")
				}
			} else if err == nil || emitted != 0 {
				t.Fatal("unsafe response replayed", err, calls, emitted)
			}
			if (name == "extra_input" || name == "wrong_model" || name == "wrong_system") && calls != 0 {
				t.Fatal("unexpected input reached provider")
			}
		})
	}
}
