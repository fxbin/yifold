package agent

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const cueTestSystem = "Host base instruction, fixed."
const cueTestTask = "Read the precise named file and state findings."
const cueTestPrefix = "\n[Host read-only budget]"

func cueTestText() []ports.ModelEvent {
	return []ports.ModelEvent{{Kind: ports.TextDelta, Text: "Observed evidence only."}, {Kind: ports.Done}}
}

func checkCueTestRequest(t *testing.T, request ports.ModelRequest, numbers string) {
	t.Helper()
	if len(request.Messages) < 2 || request.Messages[0].Role != "system" ||
		!strings.HasPrefix(request.Messages[0].Content, cueTestSystem+cueTestPrefix) ||
		strings.Count(request.Messages[0].Content, cueTestPrefix) != 1 ||
		!strings.Contains(request.Messages[0].Content, numbers) ||
		request.Messages[1].Role != "user" || request.Messages[1].Content != cueTestTask {
		t.Fatalf("unexpected request cue: %+v", request.Messages)
	}
	for _, m := range request.Messages[1:] {
		if strings.Contains(m.Content, cueTestPrefix) {
			t.Fatal("host cue leaked into mutable conversation history")
		}
	}
}

func TestExplicitReadOnlyBudgetCueActualRequests(t *testing.T) {
	var oldRequests []ports.ModelRequest
	var sharedTools ToolRegistry
	var sharedGate Authorizer
	for _, enabled := range []bool{false, true} {
		scripts := [][]ports.ModelEvent{
			checkpointReadScript("missing", `{"path":"missing.txt"}`),
			checkpointReadScript("found", `{"path":"target.txt"}`),
			checkpointReadScript("last-read", `{"path":"target.txt","offset":6,"limit":1}`),
			cueTestText(),
		}
		loop, input, journal, provider, _ := checkpointFixture(t, scripts, false, cueTestTask)
		// 两个独立日志只读同一合成工作区；失败回执中的绝对路径也必须相同。
		if enabled {
			loop.Tools, loop.Gate = sharedTools, sharedGate
		} else {
			sharedTools, sharedGate = loop.Tools, loop.Gate
		}
		loop.ExplicitReadOnlyBudgetCue = enabled
		loop.SystemPrompt = cueTestSystem
		loop.MaxToolCalls = 3
		allowance := uint64(4)
		loop.WorkflowModelRequestAllowance = &allowance
		result, err := loop.Run(t.Context(), input)
		if err != nil || result.Response != "Observed evidence only." || len(provider.requests) != 4 {
			t.Fatalf("enabled=%t requests=%d result=%+v err=%v", enabled, len(provider.requests), result, err)
		}
		events, err := journal.Load(t.Context(), input.RunID)
		if err != nil || countEvent(events, domain.EventOperationStarted) != 3 ||
			countEvent(events, domain.EventOperationFailed) != 1 ||
			countEvent(events, domain.EventOperationSucceeded) != 2 ||
			countEvent(events, domain.EventModelRequestStarted) != 4 {
			t.Fatalf("physical durable evidence mismatch: %v", err)
		}
		for _, event := range events {
			if bytes.Contains(event.Payload, []byte(cueTestPrefix[1:])) {
				t.Fatalf("cue became persisted history: %s", event.Type)
			}
		}
		if loop.SystemPrompt != cueTestSystem {
			t.Fatal("changed host base prompt")
		}
		if !enabled {
			oldRequests = provider.requests
			for _, req := range oldRequests {
				if req.Messages[0].Content != cueTestSystem {
					t.Fatal("default mode changed original system prompt")
				}
			}
			continue
		}
		wants := []string{
			"remaining model turns=4; remaining model requests=4; remaining tool starts=3",
			"remaining model turns=3; remaining model requests=3; remaining tool starts=2",
			"remaining model turns=2; remaining model requests=2; remaining tool starts=1",
			"remaining model turns=1; remaining model requests=1; remaining tool starts=0",
		}
		for i, req := range provider.requests {
			checkCueTestRequest(t, req, wants[i])
			if !strings.Contains(req.Messages[0].Content, "Reserve the final request for your answer") ||
				!strings.Contains(req.Messages[0].Content, "do not guess") {
				t.Fatal("missing evidence and final-answer constraints")
			}
			// The only message change is the host's request-only system suffix.
			if !reflect.DeepEqual(req.Tools, oldRequests[i].Tools) ||
				req.Messages[0].Role != oldRequests[i].Messages[0].Role ||
				!reflect.DeepEqual(req.Messages[1:], oldRequests[i].Messages[1:]) {
				t.Fatalf("request %d changed the tool surface or user/history bytes: old=%+v new=%+v", i, oldRequests[i].Messages[1:], req.Messages[1:])
			}
		}
	}
}

func TestExplicitReadOnlyBudgetCueColdCountsFailedStartsAndAttempts(t *testing.T) {
	loop, input, journal, provider, _ := checkpointFixture(t, [][]ports.ModelEvent{
		checkpointReadScript("missing", `{"path":"missing.txt"}`), nil,
	}, false, cueTestTask)
	loop.SystemPrompt, loop.ExplicitReadOnlyBudgetCue = cueTestSystem, true
	loop.MaxTurns, loop.MaxToolCalls = 4, 2
	allowance := uint64(3)
	loop.WorkflowModelRequestAllowance = &allowance
	provider.errors = []error{nil, retryableProviderError{}}
	if _, err := loop.Run(t.Context(), input); err == nil || len(provider.requests) != 2 {
		t.Fatalf("original known retryable failed round missing: %v", err)
	}
	before, err := journal.Load(t.Context(), input.RunID)
	if err != nil || countEvent(before, domain.EventOperationStarted) != 1 ||
		countEvent(before, domain.EventOperationFailed) != 1 ||
		countEvent(before, domain.EventModelRequestStarted) != 2 {
		t.Fatalf("original counters wrong: %v", err)
	}
	// A new host instance receives the same finite allowance, not old RAM counters.
	coldProvider := &scriptedProvider{scripts: [][]ports.ModelEvent{cueTestText()}}
	cold := &Loop{Journal: journal, Provider: coldProvider, Tools: loop.Tools, Gate: loop.Gate, Model: loop.Model,
		SystemPrompt: cueTestSystem, ExplicitReadOnlyBudgetCue: true, MaxTurns: 4, MaxToolCalls: 2,
		WorkflowModelRequestAllowance: &allowance}
	if _, err := cold.Run(t.Context(), input); err != nil || len(coldProvider.requests) != 1 {
		t.Fatalf("cold continuation did not consume exactly the last original request: %v", err)
	}
	checkCueTestRequest(t, coldProvider.requests[0], "remaining model turns=2; remaining model requests=1; remaining tool starts=1")
	after, err := journal.Load(t.Context(), input.RunID)
	if err != nil || countEvent(after, domain.EventModelRequestStarted) != 3 ||
		countEvent(after, domain.EventOperationStarted) != 1 ||
		!reflect.DeepEqual(after[:len(before)], before) {
		t.Fatalf("original evidence was changed: %v", err)
	}
}

func TestExplicitReadOnlyBudgetCueFitsContextAndRetainsHardCap(t *testing.T) {
	t.Run("cue-counted-without-pins", func(t *testing.T) {
		loop, input, journal, provider, _ := checkpointFixture(t, [][]ports.ModelEvent{cueTestText()}, false, cueTestTask)
		loop.SystemPrompt, loop.ExplicitReadOnlyBudgetCue = cueTestSystem, true
		loop.MaxToolCalls = 1
		// Exact old request fits, while its additional host cue cannot fit.
		loop.ContextMaxPromptTokens = loop.estimatePromptTokens(loop.contextMessages(cueTestTask, "", ""))
		if _, err := loop.Run(t.Context(), input); err == nil || len(provider.requests) != 0 {
			t.Fatalf("unexpected send or missing context failure: %v", err)
		}
		events, err := journal.Load(t.Context(), input.RunID)
		if err != nil || countEvent(events, domain.EventModelRequestStarted) != 0 ||
			countEvent(events, domain.EventRunFailed) != 1 {
			t.Fatalf("context denial was not durable: %v", err)
		}
	})
	t.Run("tool-over-cap", func(t *testing.T) {
		loop, input, journal, provider, _ := checkpointFixture(t, [][]ports.ModelEvent{
			checkpointReadScript("first", `{"path":"target.txt"}`),
			checkpointReadScript("unallowed", `{"path":"target.txt"}`),
		}, false, cueTestTask)
		loop.SystemPrompt, loop.ExplicitReadOnlyBudgetCue = cueTestSystem, true
		loop.MaxToolCalls = 1
		if _, err := loop.Run(t.Context(), input); err == nil || len(provider.requests) != 2 {
			t.Fatalf("model ignored zero-tool cue and should stop under original cap: %v", err)
		}
		checkCueTestRequest(t, provider.requests[1], "remaining model turns=1; remaining model requests=1; remaining tool starts=0")
		events, err := journal.Load(t.Context(), input.RunID)
		if err != nil || countEvent(events, domain.EventOperationStarted) != 1 ||
			countEvent(events, domain.EventRunFailed) != 1 {
			t.Fatalf("hard tool budget changed: %v", err)
		}
	})
	t.Run("copy-only-first-system", func(t *testing.T) {
		loop := &Loop{ExplicitReadOnlyBudgetCue: true, MaxTurns: 2, MaxToolCalls: 1}
		loop.restoreStartedOperationCount(nil)
		messages := []ports.Message{{Role: "system", Content: cueTestSystem}, {Role: "user", Content: cueTestTask},
			{Role: "assistant", ToolCalls: []ports.ToolCall{{ID: "r", Name: "read_file", Arguments: json.RawMessage(`{"path":"a"}`)}}}}
		original, _ := json.Marshal(messages)
		got, err := loop.readOnlyBudgetCue(messages, 0, 0)
		if err != nil || got[0].Content == messages[0].Content {
			t.Fatalf("missing cue: %v", err)
		}
		now, _ := json.Marshal(messages)
		if !bytes.Equal(original, now) || !reflect.DeepEqual(got[1:], messages[1:]) {
			t.Fatal("source messages modified")
		}
	})
}
