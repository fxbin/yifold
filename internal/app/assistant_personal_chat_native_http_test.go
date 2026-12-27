package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func personalChatPhysicalAdmissionFixture(t *testing.T, state string, base config.Config, role string) config.Config {
	t.Helper()
	stage, e := nativePersonalChatExecution(base, role)
	if e != nil {
		t.Fatal(e)
	}
	profile, fp, e := admissionProfile(stage)
	if e != nil {
		t.Fatal(e)
	}
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		t.Fatal(e)
	}
	hash, e := WorkspaceHash(root, stage)
	if e != nil {
		t.Fatal(e)
	}
	es, e := provider.OpenEvidenceStore(root, hash)
	if e != nil {
		t.Fatal(e)
	}
	ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
		Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{strictAssistantProbeStops(base.Provider.Protocol, 2)}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved}, Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
	evidence, e := es.Append(&ev)
	if e != nil {
		t.Fatal(e)
	}
	decision := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evidence, Binding: provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: stage.Fingerprint()}, Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic isolated native chat fixture"}
	if _, e = RecordMaintainerProviderAdmission(t.Context(), root, hash, decision, profile.Selection); e != nil {
		t.Fatal(e)
	}
	return stage
}

// Independently inspect parsed protocol bytes rather than using the implementation's body checker.
func assertPersonalChatPhysicalBody(t *testing.T, r *http.Request, raw []byte, protocol, model, system, question string, cap int) {
	t.Helper()
	if r.Method != "POST" || !strictAssistantProbeWireCap(protocol, raw, cap) || strings.Contains(string(raw), "PRIVATE_READ_SCOPE_DECOY") || strings.Contains(string(raw), "synthetic-test-only") {
		t.Error("wrong request, budget or material")
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		t.Error("invalid JSON payload")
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
	switch protocol {
	case config.ProtocolOpenAIChatCompletions:
		if !reflect.DeepEqual(payload["messages"], []any{msg("system", system), msg("user", question)}) {
			t.Error("chat messages not exact")
		}
	case config.ProtocolOpenAIResponses:
		expect := []any{map[string]any{"type": "message", "role": "system", "content": system}, map[string]any{"type": "message", "role": "user", "content": question}}
		if _, exists := payload["instructions"]; exists || !reflect.DeepEqual(payload["input"], expect) {
			t.Error("responses messages not exact")
		}
	case config.ProtocolAnthropicMessages:
		expect := []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": question}}}}
		if payload["system"] != system || !reflect.DeepEqual(payload["messages"], expect) {
			t.Error("anthropic messages not exact")
		}
	case config.ProtocolGeminiGenerate:
		expect := []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": question}}}}
		sys := map[string]any{"role": "system", "parts": []any{map[string]any{"text": system}}}
		if !strings.Contains(r.URL.Path, "/models/"+model+":streamGenerateContent") || !reflect.DeepEqual(payload["systemInstruction"], sys) || !reflect.DeepEqual(payload["contents"], expect) {
			t.Error("gemini messages or model not exact")
		}
	default:
		t.Error("unknown protocol")
	}
}

func TestNativePersonalChatActualLoopbackSinglePhysical(t *testing.T) {
	cases := []struct {
		protocol, variant string
		pass              bool
	}{
		{config.ProtocolOpenAIChatCompletions, "", true},
		{config.ProtocolAnthropicMessages, "", true},
		{config.ProtocolOpenAIResponses, "", true},
		{config.ProtocolGeminiGenerate, "", true},
		{config.ProtocolOpenAIChatCompletions, "rate_limit", false},
		{config.ProtocolOpenAIChatCompletions, "redirect", false},
		{config.ProtocolOpenAIChatCompletions, "second_missing_usage", false},
	}
	for _, tc := range cases {
		t.Run(tc.protocol+"/"+tc.variant, func(t *testing.T) {
			var hits atomic.Int32
			var expected atomic.Value
			type requestExpectation struct {
				System, Model string
				Cap           int
			}
			state := filepath.Join(t.TempDir(), "state")
			role := "organizer"
			question := "隔离首轮问题\n第二行\t只处理我明确输入的内容"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := hits.Add(1)
				raw, e := io.ReadAll(io.LimitReader(r.Body, 65537))
				if e != nil || n != 1 {
					t.Error("repeated or unreadable physical request")
					w.WriteHeader(400)
					return
				}
				expect, ok := expected.Load().(requestExpectation)
				if !ok {
					t.Error("dispatch before confirmed fixture plan")
					w.WriteHeader(400)
					return
				}
				assertPersonalChatPhysicalBody(t, r, raw, tc.protocol, expect.Model, expect.System, question, expect.Cap)
				switch tc.variant {
				case "rate_limit":
					w.WriteHeader(429)
					return
				case "redirect":
					http.Redirect(w, r, "/redirected", 307)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, assistantProbeSyntheticFrames(tc.protocol, 2, tc.variant))
			}))
			defer srv.Close()
			base := assistantProbeLoopbackConfig(t, srv.URL+"/v1", tc.protocol)
			base.Provider.Admission = config.ProviderAdmissionOptional
			stage := personalChatPhysicalAdmissionFixture(t, state, base, role)
			org, e := SelectAssistant("organizer", "")
			if e != nil {
				t.Fatal(e)
			}
			// Deliberately place unrelated local synthetic data where a broad tool registry would find it.
			scope := PersonalScope{StateDir: state, Agent: org, Category: contract.CapabilityTodo}
			if _, e = scope.Add(PersonalEntry{Text: "PRIVATE_READ_SCOPE_DECOY"}, 0); e != nil {
				t.Fatal(e)
			}
			svc := Service{}
			loader := func() (*config.Config, string) { return &base, "configured" }
			q := NativePersonalChatRequest{Role: role, Question: question}
			plan, e := svc.previewNativePersonalChat(t.Context(), state, q, loader)
			if e != nil || plan.Status != "reviewable" || plan.MaxRequests != 1 || plan.MaxOutputTokens <= 0 || plan.MaxOutputTokens > 4000 || plan.CreatedAt == nil || plan.ValidUntil == nil || hits.Load() != 0 {
				t.Fatal(plan, e, hits.Load())
			}
			expected.Store(requestExpectation{System: stage.Agent.Instructions, Model: stage.Provider.Model, Cap: plan.MaxOutputTokens})
			confirm := NativePersonalChatConfirmRequest{NativePersonalChatRequest: q, ChatID: plan.ChatID, RunID: plan.RunID, ReviewDigest: plan.ReviewDigest, CreatedAt: *plan.CreatedAt, ValidUntil: *plan.ValidUntil, AllowModelSend: true}
			bad := confirm
			bad.Question += " changed"
			if _, e = svc.confirmNativePersonalChat(t.Context(), state, bad, loader); e == nil || hits.Load() != 0 {
				t.Fatal("changed reviewed question dispatched", e, hits.Load())
			}
			view, e := svc.confirmNativePersonalChat(t.Context(), state, confirm, loader)
			if e != nil || hits.Load() != 1 || view.ChatID != plan.ChatID {
				t.Fatal(view, e, hits.Load())
			}
			if tc.pass {
				if view.Status != "completed" || view.Verification != "physical" || view.Answer != "ok" || view.Usage == nil || view.Usage.PromptTokens <= 0 || view.Usage.CompletionTokens <= 0 || view.Usage.TotalTokens != view.Usage.PromptTokens+view.Usage.CompletionTokens {
					t.Fatal(view)
				}
			} else if view.Status != "unconfirmed" || view.Answer != "" || view.Usage != nil {
				t.Fatal("unknown became known", view)
			}
			if _, e = svc.confirmNativePersonalChat(t.Context(), state, confirm, loader); e == nil || hits.Load() != 1 {
				t.Fatal("repeat physical send", e, hits.Load())
			}
			cold, e := svc.ReadNativePersonalChatStatus(t.Context(), state, plan.ChatID)
			if e != nil || !reflect.DeepEqual(cold, view) || hits.Load() != 1 {
				t.Fatal("cold changed result or resent", cold, e, hits.Load())
			}
		})
	}
}
