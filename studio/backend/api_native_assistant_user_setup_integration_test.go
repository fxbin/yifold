// [INPUT]: 独立原生用户首次连接配置；只有合成环境变量引用名、隔离HOME、模型与费用边界。
// [OUTPUT]: 实物私有初建、原摘要冷读、已有独立探测计划可预览。
// [POS]: 不读取或发送真实凭据、不联网catalog、不触发任何模型/准入/任务。
package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/fxbin/yifold/internal/ports"
)

func nativeUserSetupIntegrationRequest(url string) NativeAssistantUserSetupRequest {
	return NativeAssistantUserSetupRequest{BaseURL: url, Model: "synthetic-native-assistant-setup", Protocol: config.ProtocolOpenAIChatCompletions, APIKeyEnv: "B74_SYNTHETIC_API_KEY",
		MaxInputTokens: 8192, MaxOutputTokens: 16384, MaxWallSeconds: 120, MaxCostUSD: 0.10, InputUSDPerMillion: 1, OutputUSDPerMillion: 2}
}

func nativeUserSetupIntegrationConfirm(q NativeAssistantUserSetupRequest, p app.AssistantUserSetupPreview) NativeAssistantUserSetupConfirmRequest {
	return NativeAssistantUserSetupConfirmRequest{NativeAssistantUserSetupRequest: q, ConfigDigest: p.ConfigDigest, ReviewDigest: p.ReviewDigest, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, AllowLocalSetup: true}
}

func TestNativeAssistantUserSetupActualFirstConnection(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("physical first-time publication supported on Darwin/Linux")
	}
	for _, existingRoot := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing_private_root_%t", existingRoot), func(t *testing.T) {
			ctx := t.Context()
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			home, e := filepath.EvalSymlinks(t.TempDir())
			must(e)
			for _, key := range signalTestHomeKeys {
				t.Setenv(key, home)
			}
			for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
				t.Setenv(key, "")
			}
			t.Setenv("NO_PROXY", "127.0.0.1,localhost")
			cfgPath, e := config.UserConfigPath()
			must(e)
			if cfgPath != filepath.Join(home, ".yifold", "config.yaml") {
				t.Fatal("user config target escaped isolated HOME")
			}
			userRoot := filepath.Dir(cfgPath)
			// Real synthetic form credential reference exists, but cannot be
			// resolved or used by this action. A second subtest has malformed
			// credential-file decoys and *no* key variable, so the old general
			// credential resolver would fail if accidentally invoked.
			const synthetic = "B74_SYNTHETIC_ENV_VALUE_NEVER_USED"
			const keyName = "B74_SYNTHETIC_API_KEY"
			if existingRoot {
				t.Setenv(keyName, "")
				must(os.Mkdir(userRoot, 0700))
				must(os.WriteFile(filepath.Join(userRoot, "keys.env"), []byte("B74_SYNTHETIC_USER_BAIT NO_EQUALS\n"), 0600))
				must(os.WriteFile(filepath.Join(userRoot, "unrelated.txt"), []byte("unrelated synthetic user data\n"), 0600))
			} else {
				t.Setenv(keyName, synthetic)
			}
			bait, e := filepath.EvalSymlinks(t.TempDir())
			must(e)
			must(os.Mkdir(filepath.Join(bait, ".agent"), 0700))
			must(os.WriteFile(filepath.Join(bait, ".agent", "keys.env"), []byte("B74_SYNTHETIC_WORKSPACE_BAIT NO_EQUALS\n"), 0600))
			must(os.WriteFile(filepath.Join(bait, ".agent", "config.yaml"), []byte("not a user connector fixture\n"), 0600))
			// Even the *process* cwd is an isolated bait workspace; new
			// methods accept no workspace and must not read its configuration.
			t.Chdir(bait)
			beforeHome, beforeBait := nativeSignalTree(t, home), nativeSignalTree(t, bait)
			var calls, constructs atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(http.StatusTeapot) }))
			defer server.Close()
			newNative := func() (*API, *Service) {
				t.Helper()
				api := NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
					constructs.Add(1)
					return nil, errors.New("first setup must not construct model")
				}}, nil, nil)
				t.Cleanup(func() { api.controller.Shutdown(time.Second) })
				return api, NewService(api)
			}
			api, svc := newNative()
			if !svc.NativeAssistantUserSetupAvailable(ctx) {
				t.Fatal("actual native first setup unavailable")
			}
			untouched := func() {
				t.Helper()
				if calls.Load() != 0 || constructs.Load() != 0 || !reflect.DeepEqual(beforeBait, nativeSignalTree(t, bait)) {
					t.Fatal("first setup touched actual synthetic workspace or contacted model")
				}
			}
			noChange := func() {
				t.Helper()
				untouched()
				if !reflect.DeepEqual(beforeHome, nativeSignalTree(t, home)) {
					t.Fatal("read/invalid first setup wrote user state")
				}
			}
			q := nativeUserSetupIntegrationRequest(server.URL + "/v1")
			if q.APIKeyEnv != keyName {
				t.Fatal("fixture key reference mismatch")
			}
			// The older desktop setup endpoint must not be invoked to do
			// actual probe or create a user config from no workspace.
			old, e := api.RunProviderSetup(ctx, ProviderSetupRequest{UserScope: true, Workspace: "", BaseURL: q.BaseURL, Model: q.Model, APIKeyEnv: q.APIKeyEnv})
			if e == nil || !zeroNativeSignalResult(old) {
				t.Fatal("old no-workspace baseline absent", e)
			}
			noChange()
			oldProbe, e := svc.PreviewAssistantProbeNative(ctx)
			if e != nil || oldProbe.Status != "blocked" || oldProbe.Reason != "missing_connector" || oldProbe.PreviewDigest != "" {
				t.Fatal("original no-user-config block not reproduced", oldProbe, e)
			}
			noChange()
			p, e := svc.PreviewAssistantUserSetupNative(ctx, q)
			if e != nil || p.Status != "reviewable" || p.Reason != "" || !contract.ValidEvidenceDigest(p.ConfigDigest) || !contract.ValidEvidenceDigest(p.ReviewDigest) || p.ReviewDigest == p.ConfigDigest || p.EndpointOrigin != server.URL || p.ReviewedAt == nil || p.ValidUntil == nil || p.ValidUntil.Sub(*p.ReviewedAt) != 5*time.Minute {
				t.Fatal("actual offline first setup preview invalid", p, e)
			}
			noChange()
			if !existingRoot {
				if _, err := os.Lstat(userRoot); !os.IsNotExist(err) {
					t.Fatal("preview created user config root", err)
				}
			}
			rawQ, e := json.Marshal(q)
			must(e)
			var members map[string]json.RawMessage
			must(json.Unmarshal(rawQ, &members))
			if len(members) != 10 {
				t.Fatal("exact setup q10 widened")
			}
			for _, name := range []string{"base_url", "model", "protocol", "api_key_env", "max_input_tokens", "max_output_tokens", "max_wall_seconds", "max_cost_usd", "input_usd_per_million", "output_usd_per_million"} {
				if _, ok := members[name]; !ok {
					t.Fatal("missing exact user setup key", name)
				}
			}
			var decoded NativeAssistantUserSetupRequest
			must(json.Unmarshal(rawQ, &decoded))
			if !reflect.DeepEqual(decoded, q) {
				t.Fatal("exact setup q10 roundtrip differs")
			}
			assertWire := func(value any, keys ...string) {
				t.Helper()
				b, e := json.Marshal(value)
				must(e)
				var wire map[string]json.RawMessage
				must(json.Unmarshal(b, &wire))
				if len(wire) != len(keys) {
					t.Fatal("narrow setup result wire shape differs", string(b))
				}
				for _, key := range keys {
					if _, found := wire[key]; !found {
						t.Fatal("missing setup result field", key)
					}
				}
				for _, hidden := range []string{home, bait, synthetic, keyName, "B74_SYNTHETIC_USER_BAIT", "B74_SYNTHETIC_WORKSPACE_BAIT", "/v1"} {
					if strings.Contains(string(b), hidden) {
						t.Fatal("setup result leaked private/path or credential information")
					}
				}
			}
			assertWire(p, "status", "config_digest", "review_digest", "endpoint_origin", "reviewed_at", "valid_until")
			beforeReceipt, e := svc.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: p.ConfigDigest})
			if e != nil || beforeReceipt.Status != "absent" || beforeReceipt.ConfigDigest != p.ConfigDigest {
				t.Fatal("cold absent exact config not truthful", beforeReceipt, e)
			}
			assertWire(beforeReceipt, "status", "config_digest")
			noChange()
			request := nativeUserSetupIntegrationConfirm(q, p)
			rawConfirm, e := json.Marshal(request)
			must(e)
			must(json.Unmarshal(rawConfirm, &members))
			if len(members) != 15 {
				t.Fatal("exact setup confirm q15 widened", string(rawConfirm))
			}
			for _, key := range []string{"config_digest", "review_digest", "reviewed_at", "valid_until", "allow_local_setup"} {
				if _, ok := members[key]; !ok {
					t.Fatal("missing confirmation member", key)
				}
			}
			var actual NativeAssistantUserSetupConfirmRequest
			must(json.Unmarshal(rawConfirm, &actual))
			if actual.NativeAssistantUserSetupRequest != q || actual.ConfigDigest != request.ConfigDigest || actual.ReviewDigest != request.ReviewDigest || !actual.ReviewedAt.Equal(request.ReviewedAt) || !actual.ValidUntil.Equal(request.ValidUntil) || !actual.AllowLocalSetup {
				t.Fatal("exact confirm q15 roundtrip differs")
			}
			for _, bad := range []string{
				strings.TrimSuffix(string(rawQ), "}") + `,"workspace":"/unsafe"}`,
				strings.TrimSuffix(string(rawQ), "}") + `,"api_key":"synthetic-secret"}`,
				strings.TrimSuffix(string(rawQ), "}") + `,"model":"duplicate"}`,
				strings.Replace(string(rawQ), `"max_wall_seconds":120,`, "", 1),
				strings.Replace(string(rawQ), `"max_cost_usd":0.1`, `"max_cost_usd":null`, 1),
			} {
				if bad == string(rawQ) || json.Unmarshal([]byte(bad), &decoded) == nil {
					t.Fatal("actual native setup accepted malformed request")
				}
			}
			for _, bad := range []string{
				strings.TrimSuffix(string(rawConfirm), "}") + `,"overwrite":true}`,
				strings.TrimSuffix(string(rawConfirm), "}") + `,"allow_local_setup":true}`,
				strings.Replace(string(rawConfirm), `,"allow_local_setup":true`, "", 1),
			} {
				if bad == string(rawConfirm) || json.Unmarshal([]byte(bad), &actual) == nil {
					t.Fatal("actual native setup accepted malformed confirmation")
				}
			}
			for _, bad := range []string{`{}`, `{"config_digest":null}`, `{"config_digest":"sha256:bad"}`, `{"config_digest":"sha256:bad","state_dir":"/unsafe"}`} {
				var decoded NativeAssistantUserSetupStatusRequest
				if json.Unmarshal([]byte(bad), &decoded) == nil {
					t.Fatal("actual native setup accepted malformed cold q")
				}
			}
			denied := func(label string, bad NativeAssistantUserSetupConfirmRequest) {
				t.Helper()
				r, e := svc.ConfirmAssistantUserSetupNative(ctx, bad)
				if e == nil || !zeroNativeSignalResult(r) {
					t.Fatal("stale or wrong prepublication proof was not rejected with empty result", label, r, e)
				}
				noChange()
			}
			for _, x := range []struct {
				label  string
				mutate func(*NativeAssistantUserSetupConfirmRequest)
			}{
				{"consent absent", func(v *NativeAssistantUserSetupConfirmRequest) { v.AllowLocalSetup = false }},
				{"changed endpoint", func(v *NativeAssistantUserSetupConfirmRequest) { v.BaseURL = server.URL + "/v2" }},
				{"changed model", func(v *NativeAssistantUserSetupConfirmRequest) { v.Model = "different-synthetic" }},
				{"changed protocol", func(v *NativeAssistantUserSetupConfirmRequest) { v.Protocol = config.ProtocolOpenAIResponses }},
				{"changed key reference", func(v *NativeAssistantUserSetupConfirmRequest) { v.APIKeyEnv = "B74_OTHER_SYNTHETIC_KEY" }},
				{"changed budget", func(v *NativeAssistantUserSetupConfirmRequest) { v.MaxOutputTokens++ }},
				{"changed wall", func(v *NativeAssistantUserSetupConfirmRequest) { v.MaxWallSeconds++ }},
				{"changed cost", func(v *NativeAssistantUserSetupConfirmRequest) { v.MaxCostUSD += .01 }},
				{"changed price", func(v *NativeAssistantUserSetupConfirmRequest) { v.InputUSDPerMillion++ }},
				{"wrong config digest", func(v *NativeAssistantUserSetupConfirmRequest) { v.ConfigDigest = "sha256:" + strings.Repeat("d", 64) }},
				{"wrong review digest", func(v *NativeAssistantUserSetupConfirmRequest) { v.ReviewDigest = "sha256:" + strings.Repeat("e", 64) }},
				{"expired reviewed times", func(v *NativeAssistantUserSetupConfirmRequest) {
					v.ReviewedAt = v.ReviewedAt.Add(-time.Hour)
					v.ValidUntil = v.ValidUntil.Add(-time.Hour)
				}},
			} {
				bad := request
				x.mutate(&bad)
				denied(x.label, bad)
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			if svc.NativeAssistantUserSetupAvailable(canceled) {
				t.Fatal("canceled setup claimed available")
			}
			if got, e := svc.ConfirmAssistantUserSetupNative(canceled, request); e == nil || !zeroNativeSignalResult(got) {
				t.Fatal("canceled prepublication proof was not rejected")
			}
			noChange()
			// Independent exact explicit confirmation saves only first config.
			receipt, e := svc.ConfirmAssistantUserSetupNative(ctx, request)
			if e != nil || receipt.Status != "created" || receipt.ConfigDigest != p.ConfigDigest {
				t.Fatal("actual first setup did not create exact config", receipt, e)
			}
			assertWire(receipt, "status", "config_digest")
			untouched()
			info, e := os.Lstat(cfgPath)
			must(e)
			dirInfo, e := os.Lstat(userRoot)
			must(e)
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0700 {
				t.Fatal("first config private modes changed")
			}
			// Nlink check is physical on supported platform, not a read from
			// config/receipt JSON.
			stat := reflect.Indirect(reflect.ValueOf(info.Sys()))
			nlink := stat.FieldByName("Nlink")
			if !nlink.IsValid() || nlink.Uint() != 1 {
				t.Fatal("config not an original single-link private file")
			}
			content, e := os.ReadFile(cfgPath)
			must(e)
			if fmt.Sprintf("sha256:%x", sha256.Sum256(content)) != p.ConfigDigest {
				t.Fatal("actual config bytes do not match reviewed digest")
			}
			for _, hidden := range []string{synthetic, "B74_SYNTHETIC_USER_BAIT", "B74_SYNTHETIC_WORKSPACE_BAIT", bait} {
				if strings.Contains(string(content), hidden) {
					t.Fatal("first config retained credential value/workspace")
				}
			}
			afterHome := nativeSignalTree(t, home)
			delete(afterHome, filepath.Join(".yifold", "config.yaml"))
			if !existingRoot {
				delete(afterHome, ".yifold")
			}
			if !reflect.DeepEqual(afterHome, beforeHome) {
				t.Fatal("first setup created any extra backup/state/keys or rewrote unrelated files")
			}
			loaded, e := config.LoadAssistantBaseForReview()
			wall, wallErr := loaded.WallTime()
			if e != nil || wallErr != nil || loaded.Provider.BaseURL != q.BaseURL || loaded.Provider.Model != q.Model || loaded.Provider.Protocol != q.Protocol || loaded.Provider.APIKeyEnv != q.APIKeyEnv || loaded.Provider.Admission != config.ProviderAdmissionRequired || loaded.Provider.Capability == nil || !loaded.Provider.Capability.ToolCalls || !loaded.Provider.Capability.StreamingUsage || loaded.Budget.MaxInputTokens != q.MaxInputTokens || loaded.Budget.MaxOutputTokens != q.MaxOutputTokens || wall != time.Duration(q.MaxWallSeconds)*time.Second || loaded.Budget.MaxCostUSD != q.MaxCostUSD || loaded.Pricing.InputTokenUSD != q.InputUSDPerMillion/1e6 || loaded.Pricing.OutputTokenUSD != q.OutputUSDPerMillion/1e6 {
				t.Fatal("actual first config loaded values differ from explicit original request", e, wallErr)
			}
			// New separate controller, existing only current exact digest cold
			// and existing safe actual synthetic probe preview. No confirmation
			// of probe, no send/admission.
			_, cold := newNative()
			beforeHome = nativeSignalTree(t, home)
			matching, e := cold.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: receipt.ConfigDigest})
			if e != nil || matching.Status != "matching" || matching.ConfigDigest != receipt.ConfigDigest {
				t.Fatal("exact actual config cold not matching", matching, e)
			}
			assertWire(matching, "status", "config_digest")
			otherDigest := "sha256:" + strings.Repeat("f", 64)
			other, e := cold.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: otherDigest})
			if e != nil || other.Status != "other" || other.ConfigDigest != otherDigest {
				t.Fatal("wrong digest cold guessed current config", other, e)
			}
			assertWire(other, "status", "config_digest")
			plan, e := cold.PreviewAssistantProbeNative(ctx)
			if e != nil || plan.Status != "reviewable" || plan.Reason != "" || !contract.ValidEvidenceDigest(plan.PreviewDigest) || plan.Model != q.Model || plan.Protocol != q.Protocol || plan.EndpointOrigin != server.URL || plan.CredentialStatus != "not_checked" || plan.MaxRequests != 2 || plan.PerRequestMaxInputTokens != 4096 || plan.TotalMaxInputTokens != 8192 || plan.PerRequestMaxOutputTokens != 1024 || plan.TotalMaxOutputTokens != 2048 || plan.MaxWallSeconds != 120 || plan.TotalMaxCostUSD != .10 {
				t.Fatal("existing assistant probe cannot now preview exact user config and budget", plan, e)
			}
			noChange()
			// A new attempt or replay cannot silently overwrite an existing
			// config, even if synthetic credentials are present. Existing
			// receipt exposes no current text or digest.
			blocked, e := cold.PreviewAssistantUserSetupNative(ctx, q)
			if e != nil || blocked.Status != "blocked" || blocked.Reason != "existing" {
				t.Fatal("existing first-config preview did not block", blocked, e)
			}
			assertWire(blocked, "status", "reason")
			noChange()
			denied("old proof replay", request)
			changed := request
			changed.Model = "changed-synthetic"
			denied("different proof with existing config", changed)
			if after, e := os.Lstat(cfgPath); e != nil || !os.SameFile(info, after) {
				t.Fatal("existing-config rejection replaced original file", e)
			}
			// Real existing data can be unrelated/bad formatted; first setup
			// must not parse, copy, reveal or repair it. Only cold exact digest
			// may say it is a different safe physical file.
			const unrelatedExisting = "PRIVATE SYNTHETIC EXISTING CONFIG NOT YAML\n"
			must(os.WriteFile(cfgPath, []byte(unrelatedExisting), 0600))
			beforeHome = nativeSignalTree(t, home)
			blocked, e = cold.PreviewAssistantUserSetupNative(ctx, q)
			if e != nil || blocked.Status != "blocked" || blocked.Reason != "existing" {
				t.Fatal("first setup read or repaired unrelated existing config", blocked, e)
			}
			assertWire(blocked, "status", "reason")
			noChange()
			denied("old proof against unrelated existing file", request)
			other, e = cold.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: receipt.ConfigDigest})
			if e != nil || other.Status != "other" || other.ConfigDigest != receipt.ConfigDigest {
				t.Fatal("old digest after actual drift not truthful", other, e)
			}
			assertWire(other, "status", "config_digest")
			noChange()
			must(os.WriteFile(cfgPath, content, 0600))
			beforeHome = nativeSignalTree(t, home)
			matching, e = cold.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: receipt.ConfigDigest})
			if e != nil || matching.Status != "matching" {
				t.Fatal("exact fixture restored", matching, e)
			}
			noChange()
			t.Logf("actual no-workspace first setup from missing_connector to independent probe preview reviewable; exact private 0600 single-link config/%t prior root, q10/q15/q1 and digest %s, existing/stale denied, raw user/workspace bait retained, zero HTTP/model/provider/authorization", existingRoot, receipt.ConfigDigest)
		})
	}
}

func TestNativeAssistantUserSetupServerBeforeDiskIntegration(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server only")
	}
	home := temporarySignalHome(t)
	unusable := filepath.Join(home, "not-directory")
	if e := os.WriteFile(unusable, []byte("synthetic only"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, unusable)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := nativeUserSetupIntegrationRequest("https://fixture.invalid/v1")
	now := time.Now().UTC()
	digest := "sha256:" + strings.Repeat("a", 64)
	confirm := NativeAssistantUserSetupConfirmRequest{NativeAssistantUserSetupRequest: q, ConfigDigest: digest, ReviewDigest: "sha256:" + strings.Repeat("b", 64), ReviewedAt: now, ValidUntil: now.Add(5 * time.Minute), AllowLocalSetup: true}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, ctx := range []context.Context{t.Context(), canceled} {
		if svc.NativeAssistantUserSetupAvailable(ctx) {
			t.Fatal("server claims native setup")
		}
		p, e := svc.PreviewAssistantUserSetupNative(ctx, q)
		if e == nil || !zeroNativeSignalResult(p) {
			t.Fatal("server setup preview entered state", e)
		}
		r, e := svc.ConfirmAssistantUserSetupNative(ctx, confirm)
		if e == nil || !zeroNativeSignalResult(r) {
			t.Fatal("server setup confirm entered state", e)
		}
		r, e = svc.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: digest})
		if e == nil || !zeroNativeSignalResult(r) {
			t.Fatal("server setup cold entered state", e)
		}
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server setup touched isolated state")
	}
}
