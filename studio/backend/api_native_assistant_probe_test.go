package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeAssistantProbeSignature(t *testing.T) {
	ty := reflect.TypeOf(NativeAssistantProbeConfirmRequest{})
	if ty.NumField() != 2 || ty.Field(0).Tag.Get("json") != "probe_id" || ty.Field(1).Tag.Get("json") != "preview_digest" {
		t.Fatal("widened probe confirm")
	}
	methods := reflect.TypeOf((*Service)(nil))
	for name, n := range map[string]int{"PreviewAssistantProbeNative": 2, "ConfirmAssistantProbeNative": 3, "ReadAssistantProbeStatusNative": 3} {
		m, ok := methods.MethodByName(name)
		if !ok || m.Type.NumIn() != n || m.Type.NumOut() != 2 {
			t.Fatal("unexpected native probe method", name)
		}
	}
}
func TestNativeAssistantProbeBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-a-directory")
	if err := os.WriteFile(bad, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	p, e := svc.PreviewAssistantProbeNative(t.Context())
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.AssistantProbePlan{}) {
		t.Fatal(p, e)
	}
	id := "probe_" + strings.Repeat("a", 32)
	r, e := svc.ConfirmAssistantProbeNative(t.Context(), NativeAssistantProbeConfirmRequest{ProbeID: id, PreviewDigest: "sha256:" + strings.Repeat("1", 64)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.AssistantProbeReceipt{}) {
		t.Fatal(r, e)
	}
	r, e = svc.ReadAssistantProbeStatusNative(t.Context(), id)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.AssistantProbeReceipt{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, e)
	}
}

func TestNativeAssistantProbeNoConfig(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	before := nativeSignalTree(t, home)
	plan, e := svc.PreviewAssistantProbeNative(t.Context())
	if e != nil || plan.Status != "blocked" || plan.Reason != "missing_connector" || plan.PreviewDigest != "" || !nativeAssistantProbeID.MatchString(plan.ProbeID) {
		t.Fatal(plan, e)
	}
	if _, e = svc.ConfirmAssistantProbeNative(t.Context(), NativeAssistantProbeConfirmRequest{ProbeID: plan.ProbeID, PreviewDigest: "sha256:" + strings.Repeat("1", 64)}); e == nil {
		t.Fatal("blocked confirm allowed")
	}
	after, e := svc.ReadAssistantProbeStatusNative(t.Context(), plan.ProbeID)
	if e != nil || after.State != "not_started" || after.ProbeID != plan.ProbeID {
		t.Fatal(after, e)
	}
	if _, e = svc.ReadAssistantProbeStatusNative(t.Context(), "../secret"); e == nil {
		t.Fatal("arbitrary ID")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = svc.PreviewAssistantProbeNative(ctx); e == nil {
		t.Fatal("cancelled preview")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) || calls.Load() != 0 {
		t.Fatal("blocked/readonly native probe wrote state or constructed provider")
	}
}
