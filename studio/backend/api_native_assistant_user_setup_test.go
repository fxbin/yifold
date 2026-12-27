package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

func nativeAssistantUserSetupTestRequest() NativeAssistantUserSetupRequest {
	return NativeAssistantUserSetupRequest{BaseURL: "https://PROVIDER.example:443/v1", Model: "synthetic-model",
		Protocol: config.ProtocolOpenAIChatCompletions, APIKeyEnv: "SYNTHETIC_PROVIDER_API_KEY",
		MaxInputTokens: 8192, MaxOutputTokens: 16384, MaxWallSeconds: 120,
		MaxCostUSD: 0, InputUSDPerMillion: 0, OutputUSDPerMillion: 0}
}

func TestNativeAssistantUserSetupStrictJSON(t *testing.T) {
	q := nativeAssistantUserSetupTestRequest()
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 10 {
		t.Fatal("preview request not exact 10", string(raw))
	}
	var decoded NativeAssistantUserSetupRequest
	if json.Unmarshal(raw, &decoded) != nil || q != decoded {
		t.Fatal(decoded)
	}
	for _, bad := range []string{
		`{}`, `[]`, `null`, string(raw[:len(raw)-1]) + `,"workspace":"synthetic"}`,
		string(raw[:len(raw)-1]) + `,"model":"duplicate"}`,
		string(raw[:len(raw)-1]) + `,"api_key":"SYNTHETIC_NEVER_ACCEPT"}`,
		string(raw[:len(raw)-1]) + `,"state_dir":"synthetic"}`,
		strings.Replace(string(raw), `"max_input_tokens":8192`, `"max_input_tokens":null`, 1),
		strings.Replace(string(raw), `"max_input_tokens":8192`, `"max_input_tokens":"8192"`, 1),
		strings.Replace(string(raw), `"base_url"`, `"Base_URL"`, 1),
		string(raw) + ` {}`,
	} {
		var v NativeAssistantUserSetupRequest
		if json.Unmarshal([]byte(bad), &v) == nil {
			t.Fatal("non-exact preview JSON accepted", bad)
		}
	}
	at := time.Date(2026, 12, 28, 1, 2, 3, 123456789, time.UTC)
	confirm := NativeAssistantUserSetupConfirmRequest{
		NativeAssistantUserSetupRequest: q, ConfigDigest: "sha256:" + strings.Repeat("a", 64),
		ReviewDigest: "sha256:" + strings.Repeat("b", 64), ReviewedAt: at, ValidUntil: at.Add(5 * time.Minute), AllowLocalSetup: true,
	}
	raw, err = json.Marshal(confirm)
	if err != nil {
		t.Fatal(err)
	}
	fields = nil
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 15 {
		t.Fatal("confirm raw not exact 15", string(raw))
	}
	var round NativeAssistantUserSetupConfirmRequest
	if json.Unmarshal(raw, &round) != nil || !reflect.DeepEqual(round, confirm) {
		t.Fatal("confirm roundtrip", round)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"allow_local_setup":true`, `"allow_local_setup":false`, 1),
		strings.Replace(string(raw), `"allow_local_setup":true`, `"allow_local_setup":null`, 1),
		strings.Replace(string(raw), at.Format(time.RFC3339Nano), "2026-12-28T02:02:03.123456789+01:00", 1),
		strings.Replace(string(raw), at.Add(5*time.Minute).Format(time.RFC3339Nano), at.Add(5*time.Minute+time.Nanosecond).Format(time.RFC3339Nano), 1),
		string(raw[:len(raw)-1]) + `,"review_digest":"sha256:` + strings.Repeat("c", 64) + `"}`,
		string(raw[:len(raw)-1]) + `,"allow_model_send":true}`,
	} {
		var v NativeAssistantUserSetupConfirmRequest
		if json.Unmarshal([]byte(bad), &v) == nil {
			t.Fatal("non-exact confirm JSON accepted")
		}
	}
	digest := confirm.ConfigDigest
	statusRaw, _ := json.Marshal(NativeAssistantUserSetupStatusRequest{ConfigDigest: digest})
	var status NativeAssistantUserSetupStatusRequest
	if json.Unmarshal(statusRaw, &status) != nil || status.ConfigDigest != digest {
		t.Fatal(status)
	}
	for _, bad := range []string{`{}`, `{"config_digest":null}`, `{"config_digest":"other"}`,
		string(statusRaw[:len(statusRaw)-1]) + `,"workspace":"synthetic"}`,
		string(statusRaw[:len(statusRaw)-1]) + `,"config_digest":"` + digest + `"}`} {
		var v NativeAssistantUserSetupStatusRequest
		if json.Unmarshal([]byte(bad), &v) == nil {
			t.Fatal("non-exact cold read JSON accepted")
		}
	}
}

func TestNativeAssistantUserSetupHostPreviewAndNoWrites(t *testing.T) {
	home, err := filepath.EvalSymlinks(temporarySignalHome(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, home)
	}
	var builds atomic.Int32
	svc := nativeSignalTestBridge(t, &builds)
	ctx := t.Context()
	q := nativeAssistantUserSetupTestRequest()
	before := nativeSignalTree(t, home)
	if svc.NativeAssistantUserSetupAvailable(ctx) != nativeAttentionEnabled || (*Service)(nil).NativeAssistantUserSetupAvailable(ctx) {
		t.Fatal("wrong native availability")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if svc.NativeAssistantUserSetupAvailable(cancelled) {
		t.Fatal("cancelled native availability")
	}
	digest := "sha256:" + strings.Repeat("d", 64)
	p, err := svc.PreviewAssistantUserSetupNative(ctx, q)
	if !nativeAttentionEnabled {
		if err == nil || p != (app.AssistantUserSetupPreview{}) {
			t.Fatal("server exposed setup preview", p, err)
		}
		if v, err := svc.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: digest}); err == nil || v != (app.AssistantUserSetupReceipt{}) {
			t.Fatal("server exposed setup status", v, err)
		}
	} else {
		if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
			if err != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil ||
				p.EndpointOrigin != "https://PROVIDER.example:443" || p.ConfigDigest == "" || p.ReviewDigest == "" {
				t.Fatal(p, err)
			}
			raw, _ := json.Marshal(p)
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) != nil || len(fields) != 6 {
				t.Fatal("reviewable preview wire is not exact six", string(raw))
			}
			digest = p.ConfigDigest
		} else if err != nil || p != (app.AssistantUserSetupPreview{Status: "blocked", Reason: "unsupported"}) {
			t.Fatal("unsupported setup must not be reviewed", p, err)
		}
		bad := q
		bad.BaseURL = "http://localhost/v1"
		if v, err := svc.PreviewAssistantUserSetupNative(ctx, bad); err != nil || v != (app.AssistantUserSetupPreview{Status: "blocked", Reason: "invalid"}) {
			t.Fatal("unsafe typed preview should block without exposing q", v, err)
		}
		cold, err := svc.ReadAssistantUserSetupStatusNative(ctx, NativeAssistantUserSetupStatusRequest{ConfigDigest: digest})
		want := "absent"
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			want = "unconfirmed"
		}
		if err != nil || cold != (app.AssistantUserSetupReceipt{Status: want, ConfigDigest: digest}) {
			t.Fatal("cold status not exact", cold, err)
		}
	}
	qc := NativeAssistantUserSetupConfirmRequest{NativeAssistantUserSetupRequest: q, ConfigDigest: digest, ReviewDigest: "sha256:" + strings.Repeat("e", 64)}
	if v, err := svc.ConfirmAssistantUserSetupNative(ctx, qc); err == nil || v != (app.AssistantUserSetupReceipt{}) {
		t.Fatal("explicit confirmation absent", v, err)
	}
	if v, err := svc.PreviewAssistantUserSetupNative(cancelled, q); err == nil || v != (app.AssistantUserSetupPreview{}) {
		t.Fatal("cancelled setup not rejected", v, err)
	}
	if builds.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("native setup preview/status/rejections touched state or provider", builds.Load())
	}
}
