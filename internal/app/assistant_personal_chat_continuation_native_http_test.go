package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
)

func assertPersonalChatContinuationPhysicalBody(t *testing.T, r *http.Request, raw []byte, protocol, model, system, history, question string, cap int) {
	t.Helper()
	if r.Method != "POST" || !strictAssistantProbeWireCap(protocol, raw, cap) || strings.Contains(string(raw), "UNSELECTED_OTHER_CHAT_DECOY") || strings.Contains(string(raw), "synthetic-test-only") {
		t.Error("unexpected continuation body or cap")
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		t.Error("invalid JSON")
		return
	}
	if tools, ok := payload["tools"]; ok && !reflect.DeepEqual(tools, []any{}) {
		t.Error("unexpected tools")
	}
	if _, ok := payload["tool_choice"]; ok {
		t.Error("unexpected tool choice")
	}
	if protocol != config.ProtocolGeminiGenerate && payload["model"] != model {
		t.Error("wrong model")
	}
	msg := func(role, content string) map[string]any { return map[string]any{"role": role, "content": content} }
	responseMsg := func(role, content string) map[string]any {
		return map[string]any{"type": "message", "role": role, "content": content}
	}
	anthMsg := func(content string) map[string]any {
		return map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": content}}}
	}
	gemMsg := func(role, text string) map[string]any {
		return map[string]any{"role": role, "parts": []any{map[string]any{"text": text}}}
	}
	switch protocol {
	case config.ProtocolOpenAIChatCompletions:
		if !reflect.DeepEqual(payload["messages"], []any{msg("system", system), msg("user", history), msg("user", question)}) {
			t.Error("chat continuation messages not exact")
		}
	case config.ProtocolOpenAIResponses:
		if _, exists := payload["instructions"]; exists || !reflect.DeepEqual(payload["input"], []any{responseMsg("system", system), responseMsg("user", history), responseMsg("user", question)}) {
			t.Error("responses continuation messages not exact")
		}
	case config.ProtocolAnthropicMessages:
		if payload["system"] != system || !reflect.DeepEqual(payload["messages"], []any{anthMsg(history), anthMsg(question)}) {
			t.Error("anthropic continuation messages not exact")
		}
	case config.ProtocolGeminiGenerate:
		if !strings.Contains(r.URL.Path, "/models/"+model+":streamGenerateContent") || !reflect.DeepEqual(payload["systemInstruction"], gemMsg("system", system)) || !reflect.DeepEqual(payload["contents"], []any{gemMsg("user", history), gemMsg("user", question)}) {
			t.Error("gemini continuation messages not exact")
		}
	default:
		t.Error("protocol not supported")
	}
}

// independently execute both first turn and explicit continuation with the real local HTTP adapter.
func TestNativePersonalChatContinuationActualLoopback(t *testing.T) {
	cases := []struct {
		protocol, variant string
		pass              bool
	}{
		{config.ProtocolOpenAIChatCompletions, "", true},
		{config.ProtocolAnthropicMessages, "", true},
		{config.ProtocolOpenAIResponses, "", true},
		{config.ProtocolGeminiGenerate, "", true},
		{config.ProtocolOpenAIChatCompletions, "rate_limit", false},
	}
	for _, tc := range cases {
		t.Run(tc.protocol+"/"+tc.variant, func(t *testing.T) {
			type expectation struct {
				System, Model, History, Question string
				Cap                              int
			}
			var hits atomic.Int32
			var firstExpected, nextExpected atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := hits.Add(1)
				raw, e := io.ReadAll(io.LimitReader(r.Body, 65537))
				if e != nil || n > 2 {
					t.Error("unexpected repeated physical send")
					w.WriteHeader(400)
					return
				}
				if n == 1 {
					ex, ok := firstExpected.Load().(expectation)
					if !ok {
						t.Error("first dispatch before consent")
						w.WriteHeader(400)
						return
					}
					assertPersonalChatPhysicalBody(t, r, raw, tc.protocol, ex.Model, ex.System, ex.Question, ex.Cap)
				} else {
					ex, ok := nextExpected.Load().(expectation)
					if !ok {
						t.Error("next dispatch before explicit consent")
						w.WriteHeader(400)
						return
					}
					assertPersonalChatContinuationPhysicalBody(t, r, raw, tc.protocol, ex.Model, ex.System, ex.History, ex.Question, ex.Cap)
					if tc.variant == "rate_limit" {
						w.WriteHeader(429)
						return
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, assistantProbeSyntheticFrames(tc.protocol, 2, ""))
			}))
			defer srv.Close()
			base := assistantProbeLoopbackConfig(t, srv.URL+"/v1", tc.protocol)
			base.Provider.Admission = config.ProviderAdmissionOptional
			state := filepath.Join(t.TempDir(), "state")
			stage := personalChatPhysicalAdmissionFixture(t, state, base, "organizer")
			loader := func() (*config.Config, string) { return &base, "configured" }
			svc := Service{}
			ctx := t.Context()
			q1 := NativePersonalChatRequest{Role: "organizer", Question: "隔离首轮原问题"}
			p1, e := svc.previewNativePersonalChat(ctx, state, q1, loader)
			if e != nil || p1.Status != "reviewable" || p1.CreatedAt == nil || p1.ValidUntil == nil || hits.Load() != 0 {
				t.Fatal(p1, e, hits.Load())
			}
			firstExpected.Store(expectation{System: stage.Agent.Instructions, Model: stage.Provider.Model, Question: q1.Question, Cap: p1.MaxOutputTokens})
			first, e := svc.confirmNativePersonalChat(ctx, state, NativePersonalChatConfirmRequest{NativePersonalChatRequest: q1, ChatID: p1.ChatID, RunID: p1.RunID, ReviewDigest: p1.ReviewDigest, CreatedAt: *p1.CreatedAt, ValidUntil: *p1.ValidUntil, AllowModelSend: true}, loader)
			if e != nil || first.Status != "completed" || first.Verification != "physical" || first.Answer != "ok" || hits.Load() != 1 {
				t.Fatal(first, e, hits.Load())
			}
			conv, e := svc.ReadNativePersonalChatConversation(ctx, state, p1.ChatID)
			if e != nil || conv.Status != "verified" || conv.TailRunID != p1.RunID || len(conv.Turns) != 1 || conv.Turns[0].Question != q1.Question || hits.Load() != 1 {
				t.Fatal(conv, e, hits.Load())
			}
			q2 := NativePersonalChatContinuationRequest{ChatID: p1.ChatID, TailRunID: p1.RunID, Question: "隔离明确续问\n不带其它资料"}
			p2, e := svc.previewNativePersonalChatContinuation(ctx, state, q2, loader)
			if e != nil || p2.Status != "reviewable" || p2.ChatID != p1.ChatID || p2.RunID == p1.RunID || p2.HistoryTurns != 1 || !strings.Contains(p2.HistoryText, q1.Question) || !strings.Contains(p2.HistoryText, first.Answer) || p2.HistoryDigest != conv.HistoryDigest || p2.CreatedAt == nil || p2.ValidUntil == nil || hits.Load() != 1 {
				t.Fatal(p2, e, hits.Load())
			}
			nextExpected.Store(expectation{System: stage.Agent.Instructions, Model: stage.Provider.Model, History: p2.HistoryText, Question: q2.Question, Cap: p2.MaxOutputTokens})
			confirm := NativePersonalChatContinuationConfirmRequest{NativePersonalChatContinuationRequest: q2, RunID: p2.RunID, HistoryDigest: p2.HistoryDigest, ReviewDigest: p2.ReviewDigest, CreatedAt: *p2.CreatedAt, ValidUntil: *p2.ValidUntil, AllowModelSend: true}
			if _, e = svc.confirmNativePersonalChatContinuation(ctx, state, confirm, loader); e == nil || hits.Load() != 1 {
				t.Fatal("missing history consent dispatched", e, hits.Load())
			}
			confirm.AllowHistorySend = true
			bad := confirm
			bad.HistoryDigest = p2.ReviewDigest
			if _, e = svc.confirmNativePersonalChatContinuation(ctx, state, bad, loader); e == nil || hits.Load() != 1 {
				t.Fatal("tampered prior digest dispatched", e, hits.Load())
			}
			next, e := svc.confirmNativePersonalChatContinuation(ctx, state, confirm, loader)
			if e != nil || hits.Load() != 2 || next.ChatID != p1.ChatID || next.RunID != p2.RunID {
				t.Fatal(next, e, hits.Load())
			}
			if tc.pass {
				if next.Status != "completed" || next.Verification != "physical" || next.Usage == nil || next.Answer != "ok" || next.PreviousRunID != p1.RunID {
					t.Fatal(next)
				}
			} else if next.Status != "unconfirmed" || next.Answer != "" || next.Usage != nil {
				t.Fatal("unknown became complete", next)
			}
			if _, e = svc.confirmNativePersonalChatContinuation(ctx, state, confirm, loader); e == nil || hits.Load() != 2 {
				t.Fatal("repeated tail accepted", e, hits.Load())
			}
			cold, e := svc.ReadNativePersonalChatTurnStatus(ctx, state, p1.ChatID, p2.RunID)
			if e != nil || !reflect.DeepEqual(cold, next) || hits.Load() != 2 {
				t.Fatal(cold, e, hits.Load())
			}
			firstCold, e := svc.ReadNativePersonalChatStatus(ctx, state, p1.ChatID)
			if e != nil || firstCold.RunID != p1.RunID || firstCold.Answer != first.Answer || firstCold.Status != "completed" {
				t.Fatal("original first turn lost", firstCold, e)
			}
			if tc.pass {
				after, e := svc.ReadNativePersonalChatConversation(ctx, state, p1.ChatID)
				if e != nil || after.Status != "verified" || after.TailRunID != p2.RunID || len(after.Turns) != 2 || after.Turns[0].Question != q1.Question || after.Turns[1].Question != q2.Question {
					t.Fatal(after, e)
				}
			}
		})
	}
}
