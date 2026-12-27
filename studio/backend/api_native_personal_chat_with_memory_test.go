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

func nativeChatWithMemoryFixture() app.NativePersonalChatWithMemoryConfirmRequest {
	now := time.Now().UTC()
	return app.NativePersonalChatWithMemoryConfirmRequest{NativePersonalChatWithMemoryRequest: app.NativePersonalChatWithMemoryRequest{NativePersonalChatRequest: app.NativePersonalChatRequest{Role: "organizer", Question: "合成计划"}, MemoryID: "item_1_" + strings.Repeat("a", 22), BaseDigest: "sha256:" + strings.Repeat("b", 64)}, ChatID: "chat_1_" + strings.Repeat("c", 22), RunID: "run_1_" + strings.Repeat("d", 22), CreatedAt: now, ValidUntil: now.Add(5 * time.Minute), ReviewDigest: "sha256:" + strings.Repeat("e", 64), MemoryDigest: "sha256:" + strings.Repeat("f", 64), AllowMemorySend: true, AllowModelSend: true}
}
func TestNativePersonalChatWithMemoryServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-directory")
	if err := os.WriteFile(bad, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := nativeChatWithMemoryFixture()
	p, err := svc.PreviewPersonalChatWithMemoryNative(t.Context(), q.NativePersonalChatWithMemoryRequest)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(p, app.NativePersonalChatWithMemoryPreview{}) {
		t.Fatal(p, err)
	}
	r, err := svc.ConfirmPersonalChatWithMemoryNative(t.Context(), q)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(r, app.NativePersonalChatView{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, err)
	}
}
func TestNativePersonalChatWithMemoryRejectsInvalidAndUnselected(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := nativeChatWithMemoryFixture()
	ctx := t.Context()
	for _, change := range []func(*app.NativePersonalChatWithMemoryConfirmRequest){func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.MemoryID = v.ChatID }, func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.BaseDigest = "invalid" }, func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.Role = "custom" }, func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.Question = "" }} {
		bad := q
		change(&bad)
		if _, err := svc.PreviewPersonalChatWithMemoryNative(ctx, bad.NativePersonalChatWithMemoryRequest); err == nil {
			t.Fatal("invalid preview accepted")
		}
		if _, err := svc.ConfirmPersonalChatWithMemoryNative(ctx, bad); err == nil {
			t.Fatal("invalid confirm accepted")
		}
	}
	for _, change := range []func(*app.NativePersonalChatWithMemoryConfirmRequest){func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.AllowModelSend = false }, func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.AllowMemorySend = false }, func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.MemoryDigest = "bad" }, func(v *app.NativePersonalChatWithMemoryConfirmRequest) { v.ReviewDigest = v.MemoryDigest }, func(v *app.NativePersonalChatWithMemoryConfirmRequest) {
		v.ValidUntil = v.CreatedAt.Add(6 * time.Minute)
	}} {
		bad := q
		change(&bad)
		if _, err := svc.ConfirmPersonalChatWithMemoryNative(ctx, bad); err == nil {
			t.Fatal("invalid consent accepted")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.PreviewPersonalChatWithMemoryNative(cancelled, q.NativePersonalChatWithMemoryRequest); err == nil {
		t.Fatal("cancelled preview accepted")
	}
	if _, err := svc.ConfirmPersonalChatWithMemoryNative(cancelled, q); err == nil {
		t.Fatal("cancelled confirm accepted")
	}
	if _, err := svc.ConfirmPersonalChatWithMemoryNative(ctx, q); err == nil {
		t.Fatal("missing memory was sent")
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("invalid selection touched private state")
	}
}
