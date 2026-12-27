package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativePersonalChatServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-directory")
	if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := app.NativePersonalChatRequest{Role: "organizer", Question: "fixture"}
	id := "chat_1_" + strings.Repeat("a", 22)
	proof := "sha256:" + strings.Repeat("b", 64)
	p, e := svc.PreviewPersonalChatNative(t.Context(), q)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.NativePersonalChatPreview{}) {
		t.Fatal(p, e)
	}
	start := app.NativePersonalChatConfirmRequest{NativePersonalChatRequest: q, ChatID: id, RunID: "run_1_" + strings.Repeat("b", 22), ReviewDigest: proof, AllowModelSend: true}
	for _, fn := range []func() (app.NativePersonalChatView, error){
		func() (app.NativePersonalChatView, error) { return svc.ConfirmPersonalChatNative(t.Context(), start) },
		func() (app.NativePersonalChatView, error) {
			return svc.RequestPersonalChatStopNative(t.Context(), NativePersonalChatStopRequest{ChatID: id, ReviewDigest: proof})
		},
		func() (app.NativePersonalChatView, error) { return svc.ReadPersonalChatStatusNative(t.Context(), id) },
	} {
		r, e := fn()
		if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativePersonalChatView{}) {
			t.Fatal(r, e)
		}
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server accessed private state")
	}
}

func TestNativePersonalChatBlockedAndSharedOwner(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	// The isolated user root has no model configuration. Do not load actual credentials.
	for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "MINIMAX_API_KEY", "YIFOLD_API_KEY"} {
		t.Setenv(key, "")
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := app.NativePersonalChatRequest{Role: "organizer", Question: "隔离问题\n第二行\t示例"}
	for _, bad := range []app.NativePersonalChatRequest{
		{Role: "custom", Question: "fixture"},
		{Role: "organizer", Question: " "},
		{Role: "organizer", Question: "bad\x00fixture"},
		{Role: "organizer", Question: "bad\u202efixture"},
		{Role: "organizer", Question: strings.Repeat("x", 8193)},
	} {
		if _, e := svc.PreviewPersonalChatNative(ctx, bad); e == nil {
			t.Fatal("invalid request allowed", bad.Role)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := svc.PreviewPersonalChatNative(cancelled, q); e == nil {
		t.Fatal("cancelled preview")
	}
	p, e := svc.PreviewPersonalChatNative(ctx, q)
	if e != nil || p.Status != "blocked" || p.ReviewDigest != "" || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(p, e)
	}
	id := "chat_1_" + strings.Repeat("a", 22)
	proof := "sha256:" + strings.Repeat("b", 64)
	now := time.Now().UTC()
	confirm := app.NativePersonalChatConfirmRequest{NativePersonalChatRequest: q, ChatID: id, RunID: "run_1_" + strings.Repeat("b", 22), ReviewDigest: proof, CreatedAt: now, ValidUntil: now.Add(5 * time.Minute)}
	if _, e = svc.ConfirmPersonalChatNative(ctx, confirm); e == nil {
		t.Fatal("missing consent")
	}
	confirm.AllowModelSend = true
	invalid := confirm
	invalid.RunID = "bad-run"
	if _, e = svc.ConfirmPersonalChatNative(ctx, invalid); e == nil {
		t.Fatal("malformed original run")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("invalid request wrote")
	}
	// Existing foreground signal owner prevents a concurrent chat owner from being started.
	_, watch, e := svc.api.nativeSignalWatch.begin(ctx, "watch_"+strings.Repeat("c", 64), proof)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.ConfirmPersonalChatNative(ctx, confirm); e == nil {
		t.Fatal("parallel foreground operation accepted")
	}
	svc.api.nativeSignalWatch.finish(watch)
	runCtx, run, e := svc.api.nativeSignalWatch.begin(ctx, id, proof)
	if e != nil {
		t.Fatal(e)
	}
	v, e := svc.ReadPersonalChatStatusNative(ctx, id)
	if e != nil || v.Status != "running" || v.ChatID != id || v.ReviewDigest != proof {
		t.Fatal(v, e)
	}
	if _, e = svc.RequestPersonalChatStopNative(ctx, NativePersonalChatStopRequest{ChatID: id, ReviewDigest: "sha256:" + strings.Repeat("c", 64)}); e == nil || runCtx.Err() != nil {
		t.Fatal("wrong proof cancelled")
	}
	v, e = svc.RequestPersonalChatStopNative(ctx, NativePersonalChatStopRequest{ChatID: id, ReviewDigest: proof})
	if e != nil || v.Status != "stopping" || runCtx.Err() == nil {
		t.Fatal(v, e)
	}
	svc.api.nativeSignalWatch.finish(run)
	v, e = svc.ReadPersonalChatStatusNative(ctx, id)
	if e != nil || v.ChatID != id || v.Status != "not_found" || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
}
