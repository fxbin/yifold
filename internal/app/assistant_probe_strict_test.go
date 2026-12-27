package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
)

func assistantProbeSyntheticFrames(protocol string, leg int, variant string) string {
	switch protocol {
	case config.ProtocolOpenAIChatCompletions:
		if leg == 1 {
			arguments := `{\"value\":7}`
			if variant == "wrong_tool_args" {
				arguments = `{\"value\":8}`
			}
			usage := `,"usage":{"prompt_tokens":51,"completion_tokens":7,"total_tokens":58}`
			if variant == "missing_usage" {
				usage = ""
			}
			if variant == "over_output" {
				usage = `,"usage":{"prompt_tokens":51,"completion_tokens":1025,"total_tokens":1076}`
			}
			return "data: " + fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"contract_probe","arguments":"%s"}}]},"finish_reason":"tool_calls"}]%s}`, arguments, usage) + "\n\ndata: [DONE]\n\n"
		}
		usage := `,"usage":{"prompt_tokens":52,"completion_tokens":8,"total_tokens":60}`
		if variant == "second_missing_usage" {
			usage = ""
		}
		return "data: " + fmt.Sprintf(`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]%s}`, usage) + "\n\ndata: [DONE]\n\n"
	case config.ProtocolAnthropicMessages:
		frames := []string{"event: message_start", `data: {"type":"message_start","message":{"usage":{"input_tokens":51,"output_tokens":0}}}`, ""}
		stop := "tool_use"
		if leg == 1 {
			frames = append(frames, "event: content_block_start", `data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_1","name":"contract_probe","input":{}}}`, "", "event: content_block_delta", `data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"value\":7}"}}`, "")
		} else {
			stop = "end_turn"
			frames = append(frames, "event: content_block_start", `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`, "", "event: content_block_delta", `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`, "")
		}
		frames = append(frames, "event: content_block_stop", `data: {"type":"content_block_stop","index":0}`, "", "event: message_delta", fmt.Sprintf(`data: {"type":"message_delta","delta":{"stop_reason":"%s"},"usage":{"input_tokens":51,"output_tokens":7}}`, stop), "", "event: message_stop", `data: {"type":"message_stop"}`, "", "")
		return strings.Join(frames, "\n")
	case config.ProtocolOpenAIResponses:
		frames := []string{}
		if leg == 1 {
			frames = append(frames, "event: response.output_item.added", `data: {"type":"response.output_item.added","item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"contract_probe"}}`, "", "event: response.function_call_arguments.delta", `data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"value\":7}"}`, "")
		} else {
			frames = append(frames, "event: response.output_text.delta", `data: {"type":"response.output_text.delta","item_id":"msg_1","delta":"ok"}`, "")
		}
		frames = append(frames, "event: response.completed", `data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":51,"output_tokens":7,"total_tokens":58}}}`, "", "")
		return strings.Join(frames, "\n")
	case config.ProtocolGeminiGenerate:
		part := `{"functionCall":{"name":"contract_probe","args":{"value":7}}}`
		if leg == 2 {
			part = `{"text":"ok"}`
		}
		return fmt.Sprintf(`data: {"candidates":[{"content":{"role":"model","parts":[%s]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":51,"candidatesTokenCount":7,"totalTokenCount":58}}`, part) + "\n\n"
	}
	return ""
}
func assistantProbeLoopbackConfig(t *testing.T, url, protocol string) config.Config {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("YIFOLD_PROBE_FIXTURE_KEY", "synthetic-test-only")
	for _, name := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD"} {
		t.Setenv(name, "")
	}
	path := filepath.Join(home, "probe-config.yaml")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("version: 2\nprovider:\n  base_url: %s\n  model: synthetic-probe\n  protocol: %s\n  api_key_env: YIFOLD_PROBE_FIXTURE_KEY\n  capability:\n    tool_calls: true\n    streaming_usage: true\nbudget:\n  max_turns: 4\n  max_tool_calls: 2\n  max_input_tokens: 8192\n  max_output_tokens: 4096\n  max_wall_time: 30s\n", url, protocol)), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAssistantBase(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestStrictAssistantProbeRealLoopback(t *testing.T) {
	tests := []struct {
		protocol, variant string
		want              int
		pass              bool
	}{
		{config.ProtocolOpenAIChatCompletions, "", 2, true},
		{config.ProtocolAnthropicMessages, "", 2, true},
		{config.ProtocolOpenAIResponses, "", 2, true},
		{config.ProtocolGeminiGenerate, "", 2, true},
		{config.ProtocolOpenAIChatCompletions, "wrong_tool_args", 1, false},
		{config.ProtocolOpenAIChatCompletions, "missing_usage", 1, false},
		{config.ProtocolOpenAIChatCompletions, "over_output", 1, false},
		{config.ProtocolOpenAIChatCompletions, "second_missing_usage", 2, false},
		{config.ProtocolOpenAIChatCompletions, "rate_limit", 1, false},
		{config.ProtocolOpenAIChatCompletions, "redirect", 1, false},
	}
	for _, tc := range tests {
		t.Run(tc.protocol+"/"+tc.variant, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				leg := int(count.Add(1))
				raw, e := io.ReadAll(r.Body)
				if e != nil || !strictAssistantProbeWireCap(tc.protocol, raw, 1024) || !strings.Contains(string(raw), "contract_probe") || strings.Contains(string(raw), "synthetic-test-only") {
					t.Error("unexpected wire cap or body")
				}
				if leg > 2 {
					t.Error("third physical request")
				}
				if tc.variant == "rate_limit" {
					w.WriteHeader(429)
					return
				}
				if tc.variant == "redirect" {
					http.Redirect(w, r, "/redirected", 307)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, assistantProbeSyntheticFrames(tc.protocol, leg, tc.variant))
			}))
			defer server.Close()
			cfg := assistantProbeLoopbackConfig(t, server.URL+"/v1", tc.protocol)
			state := filepath.Join(t.TempDir(), "state")
			svc := Service{}
			plan, e := svc.ReviewAssistantProbe(t.Context(), state, "", &cfg, "configured")
			if e != nil || plan.Status != "reviewable" || plan.PerRequestMaxOutputTokens != 1024 {
				t.Fatal(plan, e)
			}
			if count.Load() != 0 {
				t.Fatal("preview network")
			}
			receipt, e := svc.ConfirmAssistantProbe(t.Context(), state, plan.ProbeID, plan.PreviewDigest, &cfg, "configured")
			if e != nil {
				t.Fatal(receipt, e)
			}
			if int(count.Load()) != tc.want || receipt.ReservedLegs != tc.want {
				t.Fatalf("actual requests=%d receipt=%+v", count.Load(), receipt)
			}
			if tc.pass {
				if receipt.State != "completed" || receipt.Observation == nil || receipt.Observation.Result != ProviderProbePass || receipt.Observation.RequestCount != 2 || len(receipt.Observation.Legs) != 2 || receipt.Observation.EvidenceFingerprint == "" {
					t.Fatalf("not verified: %+v", receipt)
				}
			} else if receipt.State != "unconfirmed" {
				t.Fatal("failed response inferred fact", receipt)
			}
			if _, e = svc.ConfirmAssistantProbe(t.Context(), state, plan.ProbeID, plan.PreviewDigest, &cfg, "configured"); e == nil {
				t.Fatal("repeat accepted")
			}
			after, e := svc.ReadAssistantProbeStatus(t.Context(), state, plan.ProbeID)
			if e != nil || after.State != receipt.State || after.ReservedLegs != receipt.ReservedLegs || int(count.Load()) != tc.want {
				t.Fatal("cold read repeated or diverged", after, e)
			}
		})
	}
}
