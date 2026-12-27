// [INPUT]: 用户独立连接初建、原探测编号及明确准入授权；完全合成隔离 HOME。
// [OUTPUT]: 真实环回严格探测→独立原号准入→本机个人对话只读计划，未触发真的个人模型。
// [POS]: 实际 HTTP 替身协议验收，不声称真实 LLM、远端能力或支出。
package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// Existing App strict loopback and native injected provider tests independently
// prove transport and admission semantics. This adds only the formerly
// disconnected native first-user setup through real production transport,
// then a distinct admission and first personal chat *preview*, never a send.
func TestNativeAssistantOnboardingActualFirstAdmission(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("physical first-time publication supported on Darwin/Linux")
	}
	for _, tc := range []struct {
		name, wantProbe string
		physical        int32
	}{
		{"pass", "completed", 2},
		{"invalid_credential", "failed", 0},
		{"rate_limited", "unconfirmed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			home, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			for _, key := range signalTestHomeKeys {
				t.Setenv(key, home)
			}
			for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
				t.Setenv(key, "")
			}
			const syntheticKey = "B75_LOCAL_SYNTHETIC_ONLY_NO_REAL_CREDENTIAL"
			const syntheticModel = "synthetic-native-onboarding"
			const syntheticEnv = "B75_LOCAL_SYNTHETIC_KEY"
			const question = "Please plan a fictional community book collection."
			const system = "This is a protocol conformance check. First response: emit only the contract_probe tool call with value 7, no visible text. After the tool result, output exactly ok (lowercase, no punctuation or whitespace)."
			const prompt = "Call the contract_probe tool once with value set to 7, then reply with the single word: ok."
			const callID = "call_b75_fixture"
			const arguments = `{"value":7}`
			if tc.name == "invalid_credential" {
				t.Setenv(syntheticEnv, "")
			} else {
				t.Setenv(syntheticEnv, syntheticKey)
			}
			bait, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			must(os.Mkdir(filepath.Join(bait, ".agent"), 0700))
			must(os.WriteFile(filepath.Join(bait, ".agent", "keys.env"), []byte("B75_BAD_WORKSPACE_BAIT NO_EQUALS\n"), 0600))
			must(os.WriteFile(filepath.Join(bait, ".agent", "config.yaml"), []byte("not this user's connector\n"), 0600))
			t.Chdir(bait)
			baitBefore := nativeSignalTree(t, bait)
			path, err := config.UserConfigPath()
			must(err)
			if path != filepath.Join(home, ".yifold", "config.yaml") || !strings.HasPrefix(app.DefaultStateDir(), home+string(filepath.Separator)) {
				t.Fatal("isolated user state escaped HOME")
			}

			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				leg := count.Add(1)
				body, err := io.ReadAll(io.LimitReader(r.Body, 16385))
				var req struct {
					Model         string
					MaxTokens     int `json:"max_tokens"`
					Stream        bool
					StreamOptions struct {
						IncludeUsage bool `json:"include_usage"`
					} `json:"stream_options"`
					Messages []struct {
						Role, Content string
						ToolCallID    string `json:"tool_call_id"`
						ToolCalls     []struct {
							ID, Type string
							Function struct{ Name, Arguments string }
						} `json:"tool_calls"`
					}
					Tools []struct {
						Type     string
						Function struct {
							Name       string
							Parameters json.RawMessage
						}
					}
				}
				valid := err == nil && len(body) < 16385 && json.Unmarshal(body, &req) == nil &&
					r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions" && r.URL.RawQuery == "" &&
					r.Header.Get("Authorization") == "Bearer "+syntheticKey && req.Model == syntheticModel &&
					req.MaxTokens == 1024 && req.Stream && req.StreamOptions.IncludeUsage &&
					len(req.Tools) == 1 && req.Tools[0].Type == "function" && req.Tools[0].Function.Name == "contract_probe" &&
					len(req.Messages) == int(leg)*2 && leg >= 1 && leg <= tc.physical &&
					!strings.Contains(string(body), syntheticKey) && !strings.Contains(string(body), question) &&
					!strings.Contains(string(body), home) && !strings.Contains(string(body), bait)
				if valid {
					m, u := req.Messages[0], req.Messages[1]
					valid = m.Role == "system" && m.Content == system && m.ToolCallID == "" && len(m.ToolCalls) == 0 &&
						u.Role == "user" && u.Content == prompt && u.ToolCallID == "" && len(u.ToolCalls) == 0
				}
				if valid && leg == 2 {
					a, result := req.Messages[2], req.Messages[3]
					valid = a.Role == "assistant" && a.Content == "" && a.ToolCallID == "" && len(a.ToolCalls) == 1 &&
						a.ToolCalls[0].ID == callID && a.ToolCalls[0].Type == "function" &&
						a.ToolCalls[0].Function.Name == "contract_probe" && a.ToolCalls[0].Function.Arguments == arguments &&
						result.Role == "tool" && result.ToolCallID == callID && result.Content == arguments && len(result.ToolCalls) == 0
				}
				if !valid {
					t.Error("unexpected physical onboarding request, denied (no raw request logged)")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if tc.name == "rate_limited" {
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if leg == 1 {
					_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_b75_fixture","function":{"name":"contract_probe","arguments":"{\"value\":7}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":51,"completion_tokens":7,"total_tokens":58}}`+"\n\ndata: [DONE]\n\n")
				} else {
					_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":52,"completion_tokens":8,"total_tokens":60}}`+"\n\ndata: [DONE]\n\n")
				}
			}))
			defer server.Close()
			newNative := func() *Service {
				t.Helper()
				// Deliberately use the actual provider factory, not injected
				// in-process fake. Only this literal loopback fixture is set.
				api := NewAPI(app.Service{}, nil, nil)
				t.Cleanup(func() { api.controller.Shutdown(time.Second) })
				return NewService(api)
			}
			svc := newNative()
			q := nativeUserSetupIntegrationRequest(server.URL + "/v1")
			q.Model, q.APIKeyEnv = syntheticModel, syntheticEnv
			before := nativeSignalTree(t, home)
			p, err := svc.PreviewAssistantUserSetupNative(ctx, q)
			if err != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || !reflect.DeepEqual(before, nativeSignalTree(t, home)) || count.Load() != 0 {
				t.Fatal("offline initial setup preview did not stay pure", p, err)
			}
			saved, err := svc.ConfirmAssistantUserSetupNative(ctx, nativeUserSetupIntegrationConfirm(q, p))
			if err != nil || saved.Status != "created" || saved.ConfigDigest != p.ConfigDigest || count.Load() != 0 {
				t.Fatal("exact first config not saved", saved, err)
			}
			raw, err := os.ReadFile(path)
			must(err)
			cfgInfo, err := os.Lstat(path)
			must(err)
			if !cfgInfo.Mode().IsRegular() || cfgInfo.Mode().Perm() != 0600 {
				t.Fatal("not original private config")
			}
			// A missing key alone is valid for some local providers. To exercise
			// a genuine pre-transport failure, the referenced slot is unset
			// and the isolated private credential file is malformed. The
			// strict resolver must fail, not fall back or send anonymously.
			if tc.name == "invalid_credential" {
				must(os.WriteFile(filepath.Join(filepath.Dir(path), "keys.env"), []byte("B75_PRIVATE_SYNTHETIC_MALFORMED NO_EQUALS\n"), 0600))
			}
			beforeProbe := nativeSignalTree(t, home)
			unchanged := func(want map[string]nativeSignalTestFile, requests int32) {
				t.Helper()
				if count.Load() != requests || !reflect.DeepEqual(want, nativeSignalTree(t, home)) || !reflect.DeepEqual(baitBefore, nativeSignalTree(t, bait)) {
					t.Fatal("unexpected transmission or state mutation")
				}
			}
			chatQ := app.NativePersonalChatRequest{Role: "organizer", Question: question}
			blockedChat := func() {
				t.Helper()
				c, e := svc.PreviewPersonalChatNative(ctx, chatQ)
				if e != nil || c.Status != "blocked" || c.Reason != "admission_required" || c.ChatID != "" || c.RunID != "" {
					t.Fatal("no independent admission but personal send plan not blocked", c, e)
				}
			}
			blockedChat()
			missingID := "probe_" + strings.Repeat("a", 32)
			missing, err := svc.PreviewAssistantAdmissionNative(ctx, missingID)
			if err != nil || missing.Status != "blocked" || missing.Reason != "probe_not_completed" || missing.ReviewDigest != "" {
				t.Fatal("missing probe invented an admission", missing, err)
			}
			plan, err := svc.PreviewAssistantProbeNative(ctx)
			if err != nil || plan.Status != "reviewable" || !contract.ValidEvidenceDigest(plan.PreviewDigest) || plan.ProbeID == missingID ||
				plan.Model != syntheticModel || plan.Protocol != q.Protocol || plan.EndpointOrigin != server.URL || plan.CredentialStatus != "not_checked" ||
				plan.MaxRequests != 2 || plan.PerRequestMaxOutputTokens != 1024 || plan.TotalMaxOutputTokens != 2048 {
				t.Fatal("actual strict native plan invalid", plan, err)
			}
			beforeAdmission, err := svc.PreviewAssistantAdmissionNative(ctx, plan.ProbeID)
			if err != nil || beforeAdmission.Status != "blocked" || beforeAdmission.ReviewDigest != "" {
				t.Fatal("unexecuted plan incorrectly authorized admission", beforeAdmission, err)
			}
			badProbe := NativeAssistantProbeConfirmRequest{ProbeID: plan.ProbeID, PreviewDigest: "sha256:" + strings.Repeat("f", 64)}
			if _, err = svc.ConfirmAssistantProbeNative(ctx, badProbe); err == nil {
				t.Fatal("wrong probe digest accepted")
			}
			unchanged(beforeProbe, 0)

			// Separate explicit confirmation for this one original probe.
			qProbe := NativeAssistantProbeConfirmRequest{ProbeID: plan.ProbeID, PreviewDigest: plan.PreviewDigest}
			probe, err := svc.ConfirmAssistantProbeNative(ctx, qProbe)
			if err != nil || probe.ProbeID != plan.ProbeID || probe.PreviewDigest != plan.PreviewDigest ||
				probe.State != tc.wantProbe || probe.ReservedLegs != int(tc.physical) || count.Load() != tc.physical {
				t.Fatal("strict actual physical probe differs", probe, err, count.Load())
			}
			afterProbe := nativeSignalTree(t, home)
			svc = newNative() // fresh Runtime receives only the original ID
			probeCold, err := svc.ReadAssistantProbeStatusNative(ctx, plan.ProbeID)
			if err != nil || !reflect.DeepEqual(probe, probeCold) {
				t.Fatal("original physical probe not recoverable", probeCold, err)
			}
			if _, err = svc.ConfirmAssistantProbeNative(ctx, qProbe); err == nil {
				t.Fatal("original probe repeated")
			}
			blockedChat() // even strict pass never implicitly admits.
			review, err := svc.PreviewAssistantAdmissionNative(ctx, plan.ProbeID)
			if err != nil || review.ProbeID != plan.ProbeID {
				t.Fatal("admission not bound to original ID", review, err)
			}
			if tc.name != "pass" {
				if review.Status != "blocked" || review.Reason != "probe_not_completed" || review.ReviewDigest != "" {
					t.Fatal("failed/unconfirmed strict probe admitted", review)
				}
				if _, err = svc.ConfirmAssistantAdmissionNative(ctx, NativeAssistantAdmissionConfirmRequest{ProbeID: plan.ProbeID, ReviewDigest: plan.PreviewDigest}); err == nil {
					t.Fatal("failed/unconfirmed probe confirmation admitted")
				}
				cold, err := svc.ReadAssistantAdmissionStatusNative(ctx, plan.ProbeID)
				if err != nil || cold.State != "unconfirmed" || cold.ProbeID != plan.ProbeID || cold.DecisionFingerprint != "" {
					t.Fatal("failed probe cold guessed admission", cold, err)
				}
				unchanged(afterProbe, tc.physical)
			} else {
				wantLegs := []app.AssistantProbeLeg{{Request: 1, InputTokens: 51, OutputTokens: 7, TotalTokens: 58, UsageKnown: true}, {Request: 2, InputTokens: 52, OutputTokens: 8, TotalTokens: 60, UsageKnown: true}}
				if probe.Observation == nil || probe.Observation.Result != app.ProviderProbePass || probe.Observation.RequestCount != 2 ||
					!reflect.DeepEqual(probe.Observation.Legs, wantLegs) || !contract.ValidEvidenceDigest(probe.Observation.EvidenceFingerprint) ||
					review.Status != "reviewable" || review.CurrentDecision != "none" || review.ProbePreviewDigest != plan.PreviewDigest ||
					review.EvidenceFingerprint != probe.Observation.EvidenceFingerprint || !contract.ValidEvidenceDigest(review.ReviewDigest) || review.ReviewDigest == plan.PreviewDigest ||
					review.Model != syntheticModel || review.EndpointOrigin != server.URL || review.AdmissionMode != "required" {
					t.Fatal("strict original per-leg physical usage/evidence and distinct admission proof not verified", probe, review)
				}
				initial, err := svc.ReadAssistantAdmissionStatusNative(ctx, plan.ProbeID)
				if err != nil || initial.State != "not_applied" || initial.HeadDecision != "none" || initial.DecisionFingerprint != "" {
					t.Fatal("success implicitly applied admission", initial, err)
				}
				unchanged(afterProbe, 2)
				for _, bad := range []NativeAssistantAdmissionConfirmRequest{
					{ProbeID: missingID, ReviewDigest: review.ReviewDigest},
					{ProbeID: plan.ProbeID, ReviewDigest: plan.PreviewDigest},
					{ProbeID: plan.ProbeID, ReviewDigest: "sha256:" + strings.Repeat("b", 64)},
				} {
					if _, err = svc.ConfirmAssistantAdmissionNative(ctx, bad); err == nil {
						t.Fatal("wrong admission owner/proof accepted")
					}
					unchanged(afterProbe, 2)
				}
				qAdmission := NativeAssistantAdmissionConfirmRequest{ProbeID: plan.ProbeID, ReviewDigest: review.ReviewDigest}
				// Change only the actual isolated connector's selected model.
				// Retain exact bytes and inode on restoration; historical probe
				// evidence must not authorize changed current profile.
				drift := strings.Replace(string(raw), syntheticModel, "synthetic-native-different", 1)
				if drift == string(raw) {
					t.Fatal("fixture drift absent")
				}
				must(os.WriteFile(path, []byte(drift), 0600))
				driftTree := nativeSignalTree(t, home)
				changed, err := svc.PreviewAssistantAdmissionNative(ctx, plan.ProbeID)
				if err != nil || changed.Status != "blocked" || changed.Reason != "probe_changed" || changed.ReviewDigest != "" {
					t.Fatal("changed connector reused original proof", changed, err)
				}
				if _, err = svc.ConfirmAssistantAdmissionNative(ctx, qAdmission); err == nil {
					t.Fatal("old admission proof survived changed current connector")
				}
				blockedChat()
				unchanged(driftTree, 2)
				must(os.WriteFile(path, raw, 0600))
				unchanged(afterProbe, 2)
				restored, err := svc.PreviewAssistantAdmissionNative(ctx, plan.ProbeID)
				if err != nil || restored != review {
					t.Fatal("exact original evidence/config not recovered", restored, err)
				}
				// Distinct explicit admission; no extra physical model request.
				applied, err := svc.ConfirmAssistantAdmissionNative(ctx, qAdmission)
				if err != nil || applied.State != "admitted" || applied.ProbeID != plan.ProbeID || applied.ReviewDigest != review.ReviewDigest ||
					!contract.ValidEvidenceDigest(applied.DecisionFingerprint) || applied.HeadFingerprint != applied.DecisionFingerprint || applied.HeadDecision != "admitted" || count.Load() != 2 {
					t.Fatal("independent explicit admission not applied", applied, err)
				}
				afterAdmission := nativeSignalTree(t, home)
				for name, entry := range afterProbe {
					if afterAdmission[name] != entry {
						t.Fatal("admission rewrote original probe/config bytes", name)
					}
				}
				svc = newNative()
				cold, err := svc.ReadAssistantAdmissionStatusNative(ctx, plan.ProbeID)
				if err != nil || cold != applied {
					t.Fatal("independent cold admission differs", cold, err)
				}
				oldProbe, err := svc.ReadAssistantProbeStatusNative(ctx, plan.ProbeID)
				if err != nil || !reflect.DeepEqual(oldProbe, probe) {
					t.Fatal("admission changed probe receipt", oldProbe, err)
				}
				already, err := svc.PreviewAssistantAdmissionNative(ctx, plan.ProbeID)
				if err != nil || already.Status != "already_admitted" || already.ReviewDigest != "" {
					t.Fatal("duplicate state not recognized", already, err)
				}
				if _, err = svc.ConfirmAssistantAdmissionNative(ctx, qAdmission); err == nil {
					t.Fatal("duplicate admission accepted")
				}
				// The user has not asked a model question yet. Only preview
				// a synthetic question and prove the newly admitted actual
				// profile is consumable without any extra model request/Run.
				chat, err := svc.PreviewPersonalChatNative(ctx, chatQ)
				if err != nil || chat.Status != "reviewable" || chat.AdmissionState != "admitted" || chat.Model != syntheticModel ||
					chat.EndpointOrigin != server.URL || chat.MaxRequests != 1 || !contract.ValidEvidenceDigest(chat.ReviewDigest) ||
					chat.ChatID == "" || chat.RunID == "" {
					t.Fatal("actual admission did not unlock independent personal chat preview", chat, err)
				}
				untouchedChat, err := svc.ReadPersonalChatStatusNative(ctx, chat.ChatID)
				if err != nil || untouchedChat.Status != "not_found" || untouchedChat.ChatID != chat.ChatID {
					t.Fatal("preview automatically created a conversation", untouchedChat, err)
				}
				unchanged(afterAdmission, 2)
			}
			end := nativeSignalTree(t, home)
			original, err := svc.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: p.ConfigDigest})
			if err != nil || original.Status != "matching" || original.ConfigDigest != saved.ConfigDigest {
				t.Fatal("original setup evidence no longer matches", original, err)
			}
			finalRaw, err := os.ReadFile(path)
			must(err)
			finalInfo, err := os.Lstat(path)
			must(err)
			if !reflect.DeepEqual(finalRaw, raw) || !os.SameFile(cfgInfo, finalInfo) || finalInfo.Mode() != cfgInfo.Mode() {
				t.Fatal("probe/admission replaced original private config")
			}
			unchanged(end, tc.physical)
			t.Logf("actual isolated onboarding: %s probe=%s physical=%d, explicit admission only after exact successful original probe, zero personal sends; original setup and decoy workspace unchanged", tc.name, probe.State, count.Load())
		})
	}
}
