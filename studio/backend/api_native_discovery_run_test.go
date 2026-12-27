package desktop

import (
	"encoding/json"
	"fmt"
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

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
)

func TestNativeSelectedDiscoveryRunLoopback(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	for _, test := range []struct {
		variant string
		want    int
		pass    bool
	}{
		{"success", 2, true}, {"anthropic_success", 2, true}, {"responses_success", 2, true}, {"gemini_success", 2, true}, {"missing_first_usage", 1, false}, {"missing_second_usage", 2, false}, {"invalid_first_proposal", 1, false}, {"rate_limit", 1, false}, {"redirect", 1, false}, {"config_drift", 1, false},
	} {
		t.Run(test.variant, func(t *testing.T) {
			f, q := seedNativeDiscoverySendPlan(t)
			protocol := "openai-chat-completions"
			switch test.variant {
			case "anthropic_success":
				protocol = "anthropic-messages"
			case "responses_success":
				protocol = "openai-responses"
			case "gemini_success":
				protocol = "gemini-generate-content"
			}

			var count atomic.Int32
			var path string
			var hypotheses assistant.Proposals
			var challenges assistant.Challenges
			for i, title := range []string{"合成访谈", "合成样品"} {
				hypotheses.Options = append(hypotheses.Options, assistant.Hypothesis{Title: title, Customer: "合成客户", Claim: "假设" + title, Experiment: "低成本执行" + title, Success: "愿意付费", Stop: "无人付费", CaseID: q.CaseID, SignalID: q.SignalID})
				challenges.Reviews = append(challenges.Reviews, assistant.Challenge{Title: title, Verdict: []string{"test", "hold"}[i], Objection: "合成反例", Gap: "合成证据待核对", CounterexampleID: q.CounterexampleID})
			}
			rawP, _ := json.Marshal(hypotheses)
			rawC, _ := json.Marshal(challenges)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				leg := int(count.Add(1))
				raw, e := io.ReadAll(r.Body)
				var payload struct {
					MaxTokens        int `json:"max_tokens"`
					MaxOutputTokens  int `json:"max_output_tokens"`
					GenerationConfig struct {
						MaxOutputTokens int `json:"maxOutputTokens"`
					} `json:"generationConfig"`
					Messages, Input, Contents, Tools []json.RawMessage
				}
				validWire := json.Unmarshal(raw, &payload) == nil && len(payload.Tools) == 0
				switch protocol {
				case "openai-chat-completions":
					validWire = validWire && payload.MaxTokens == 1024 && len(payload.Messages) == 2
				case "anthropic-messages":
					validWire = validWire && payload.MaxTokens == 1024 && len(payload.Messages) == 1
				case "openai-responses":
					validWire = validWire && payload.MaxOutputTokens == 1024 && len(payload.Input) == 2
				case "gemini-generate-content":
					validWire = validWire && payload.GenerationConfig.MaxOutputTokens == 1024 && len(payload.Contents) == 1
				}
				if e != nil || !validWire {
					t.Error("actual wire is not exact bounded text request")
				}

				if strings.Contains(string(raw), f.foreignCase.Text) || strings.Contains(string(raw), f.newCase.Text) || strings.Contains(string(raw), f.foreignCounter.Text) {
					t.Error("sent unrelated material")
				}
				if leg > 2 {
					t.Error("third physical request")
				}
				if test.variant == "rate_limit" {
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				if test.variant == "redirect" {
					http.Redirect(w, r, "/redirected", 307)
					return
				}
				if test.variant == "config_drift" && leg == 1 {
					data, e := os.ReadFile(path)
					if e != nil {
						t.Error(e)
					} else if e = os.WriteFile(path, []byte(strings.Replace(string(data), "synthetic-native-model", "synthetic-drift-model", 1)), 0600); e != nil {
						t.Error(e)
					}
				}
				answer := string(rawP)
				if leg == 2 {
					answer = string(rawC)
				}
				if test.variant == "invalid_first_proposal" && leg == 1 {
					answer = `{"options":[]}`
				}
				jsonAnswer, _ := json.Marshal(answer)
				usage := `,"usage":{"prompt_tokens":120,"completion_tokens":70,"total_tokens":190}`
				if test.variant == "missing_first_usage" && leg == 1 || test.variant == "missing_second_usage" && leg == 2 {
					usage = ""
				}
				w.Header().Set("Content-Type", "text/event-stream")
				switch protocol {
				case "anthropic-messages":
					_, _ = fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":120,\"output_tokens\":0}}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%s}}\n\nevent: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":120,\"output_tokens\":70}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", jsonAnswer)
				case "openai-responses":
					_, _ = fmt.Fprintf(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_1\",\"delta\":%s}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":120,\"output_tokens\":70,\"total_tokens\":190}}}\n\n", jsonAnswer)
				case "gemini-generate-content":
					_, _ = fmt.Fprintf(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":%s}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":120,\"candidatesTokenCount\":70,\"totalTokenCount\":190}}\n\n", jsonAnswer)
				default:
					_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s},\"finish_reason\":\"stop\"}]%s}\n\ndata: [DONE]\n\n", jsonAnswer, usage)
				}
			}))
			defer srv.Close()
			path = nativeDiscoverySendPlanConfig(t, f, "required", srv.URL+"/v1", "synthetic-native-model", 1024, 2, 10000)
			data, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			// Make the isolated fixture's full conservative two-stage bound affordable.
			if e = os.WriteFile(path, []byte(strings.Replace(strings.Replace(string(data), "max_cost_usd: 0.02", "max_cost_usd: 0.2", 1), "protocol: openai-chat-completions", "protocol: "+protocol, 1)), 0600); e != nil {
				t.Fatal(e)
			}
			t.Setenv(fixtureSendPlanRef, "synthetic-private-test")
			_, _, _ = admitNativeDiscoverySendPlan(t, f, path)
			api := NewAPI(app.Service{}, nil, nil)
			t.Cleanup(func() { api.controller.Shutdown(time.Second) })
			svc := NewService(api)
			plan, e := svc.ReviewSelectedDiscoverySendPlanNative(t.Context(), q)
			if e != nil || plan.Status != "reviewable" || plan.PlanReviewDigest == "" {
				t.Fatal(plan, e)
			}
			before := nativeSignalTree(t, f.home)
			request := NativeSelectedDiscoveryRunRequest{NativeDiscoverySendPlanRequest: q, PlanReviewDigest: plan.PlanReviewDigest}
			if _, e = svc.ConfirmSelectedDiscoveryRunNative(t.Context(), request); e == nil {
				t.Fatal("no consent accepted")
			}
			request.AllowSelectedMemory = true
			bad := request
			bad.PlanReviewDigest = q.InputDigest
			if _, e = svc.ConfirmSelectedDiscoveryRunNative(t.Context(), bad); e == nil {
				t.Fatal("offline digest accepted")
			}
			if count.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
				t.Fatal("invalid consent wrote/ran")
			}
			result, e := svc.ConfirmSelectedDiscoveryRunNative(t.Context(), request)
			if e != nil {
				result, e = svc.ReadSelectedDiscoveryRunStatusNative(t.Context(), plan.ID)
			}
			if e != nil || int(count.Load()) != test.want {
				t.Fatalf("calls=%d expected %d view=%+v err=%v", count.Load(), test.want, result, e)
			}
			if test.pass {
				if result.State != "awaiting_choice" || result.ReportDigest == "" || result.StudyID != plan.ID || result.PlanReviewDigest != plan.PlanReviewDigest {
					t.Fatal(result)
				}
				r, e := svc.ReadDiscoveryReportNative(t.Context(), plan.ID)
				if e != nil || r.ReportDigest != result.ReportDigest || r.Phase != "awaiting_choice" {
					t.Fatal(r, e)
				}
			} else if result.State != "stopped" && result.State != "unconfirmed" {
				t.Fatal("failed run presented as success", result)
			}
			if _, e = svc.ConfirmSelectedDiscoveryRunNative(t.Context(), request); e == nil {
				t.Fatal("repeated send accepted")
			}
			read, e := svc.ReadSelectedDiscoveryRunStatusNative(t.Context(), plan.ID)
			if e != nil || read.StudyID != plan.ID || read.State != result.State || int(count.Load()) != test.want {
				t.Fatal(read, e)
			}
		})
	}
}

func TestNativeSelectedDiscoveryRunServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-a-directory")
	if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	request := NativeSelectedDiscoveryRunRequest{}
	request.AllowSelectedMemory = true
	v, e := svc.ConfirmSelectedDiscoveryRunNative(t.Context(), request)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.DiscoveryNativeRunView{}) {
		t.Fatal(v, e)
	}
	v, e = svc.ReadSelectedDiscoveryRunStatusNative(t.Context(), "study_"+strings.Repeat("a", 64))
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.DiscoveryNativeRunView{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
}
