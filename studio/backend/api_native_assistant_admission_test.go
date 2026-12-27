package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeAssistantAdmissionSignature(t *testing.T) {
	ty := reflect.TypeOf(NativeAssistantAdmissionConfirmRequest{})
	if ty.NumField() != 2 || ty.Field(0).Tag.Get("json") != "probe_id" || ty.Field(1).Tag.Get("json") != "review_digest" {
		t.Fatal("widened admission payload")
	}
	for name, n := range map[string]int{"PreviewAssistantAdmissionNative": 3, "ConfirmAssistantAdmissionNative": 3, "ReadAssistantAdmissionStatusNative": 3} {
		m, ok := reflect.TypeOf((*Service)(nil)).MethodByName(name)
		if !ok || m.Type.NumIn() != n || m.Type.NumOut() != 2 {
			t.Fatal(name)
		}
	}
}
func TestNativeAssistantAdmissionBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-a-directory")
	if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	id := "probe_" + strings.Repeat("a", 32)
	p, e := svc.PreviewAssistantAdmissionNative(t.Context(), id)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.AssistantAdmissionPreview{}) {
		t.Fatal(p, e)
	}
	r, e := svc.ConfirmAssistantAdmissionNative(t.Context(), NativeAssistantAdmissionConfirmRequest{ProbeID: id, ReviewDigest: "sha256:" + strings.Repeat("1", 64)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.AssistantAdmissionView{}) {
		t.Fatal(r, e)
	}
	r, e = svc.ReadAssistantAdmissionStatusNative(t.Context(), id)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.AssistantAdmissionView{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, e)
	}
}

type nativeAssistantAdmissionFixtureProvider struct{ calls *atomic.Int32 }

func (p nativeAssistantAdmissionFixtureProvider) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	leg := int(p.calls.Add(1))
	if leg > 2 || ctx.Err() != nil || len(req.Tools) != 1 || req.Tools[0].Name != "contract_probe" {
		return errors.New("unexpected synthetic call")
	}
	if leg == 1 {
		if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "call_fixture", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}}); e != nil {
			return e
		}
	} else if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "ok"}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 55, CompletionTokens: 10, TotalTokens: 65}}); e != nil {
		return e
	}
	stop := "tool_calls"
	if leg == 2 {
		stop = "stop"
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
}
func TestNativeAssistantAdmissionStrictFixture(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	home := temporarySignalHome(t)
	for _, k := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD", "YIFOLD_NATIVE_ADMISSION_FIXTURE"} {
		t.Setenv(k, "")
	}
	var constructs, calls atomic.Int32
	api := NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		constructs.Add(1)
		return nativeAssistantAdmissionFixtureProvider{&calls}, nil
	}}, nil, nil)
	t.Cleanup(func() { api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	id := "probe_" + strings.Repeat("a", 32)
	missing, err := svc.PreviewAssistantAdmissionNative(t.Context(), id)
	if err != nil || missing.Status != "blocked" || missing.Reason != "missing_connector" || constructs.Load() != 0 {
		t.Fatal(missing, err)
	}
	path, err := config.UserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("version: 2\nprovider:\n  base_url: https://fixture.invalid/v1\n  model: synthetic-model\n  api_key_env: YIFOLD_NATIVE_ADMISSION_FIXTURE\n  capability:\n    tool_calls: true\n    streaming_usage: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := svc.PreviewAssistantProbeNative(t.Context())
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	strict, err := svc.ConfirmAssistantProbeNative(t.Context(), NativeAssistantProbeConfirmRequest{ProbeID: p.ProbeID, PreviewDigest: p.PreviewDigest})
	if err != nil || strict.State != "completed" || strict.Observation == nil || constructs.Load() != 1 || calls.Load() != 2 {
		t.Fatal(strict, err)
	}
	before := nativeSignalTree(t, home)
	review, err := svc.PreviewAssistantAdmissionNative(t.Context(), p.ProbeID)
	if err != nil || review.Status != "reviewable" || review.CurrentDecision != "none" || review.ProbePreviewDigest != p.PreviewDigest || review.ReviewDigest == p.PreviewDigest || review.EvidenceFingerprint != strict.Observation.EvidenceFingerprint {
		t.Fatal(review, err)
	}
	if _, err = svc.ConfirmAssistantAdmissionNative(t.Context(), NativeAssistantAdmissionConfirmRequest{ProbeID: p.ProbeID, ReviewDigest: p.PreviewDigest}); err == nil {
		t.Fatal("probe digest authorized admission")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("review or wrong digest wrote state")
	}
	receipt, err := svc.ConfirmAssistantAdmissionNative(t.Context(), NativeAssistantAdmissionConfirmRequest{ProbeID: p.ProbeID, ReviewDigest: review.ReviewDigest})
	if err != nil || receipt.State != "admitted" || receipt.DecisionFingerprint == "" || receipt.DecisionFingerprint != receipt.HeadFingerprint || constructs.Load() != 1 || calls.Load() != 2 {
		t.Fatal(receipt, err)
	}
	if _, err = svc.ConfirmAssistantAdmissionNative(t.Context(), NativeAssistantAdmissionConfirmRequest{ProbeID: p.ProbeID, ReviewDigest: review.ReviewDigest}); err == nil {
		t.Fatal("duplicate acceptance")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	after := nativeSignalTree(t, home)
	read, err := svc.ReadAssistantAdmissionStatusNative(t.Context(), p.ProbeID)
	if err != nil || !reflect.DeepEqual(receipt, read) || !reflect.DeepEqual(after, nativeSignalTree(t, home)) || constructs.Load() != 1 || calls.Load() != 2 {
		t.Fatal(read, err)
	}
}
