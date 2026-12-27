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

func nativePersonalChatMemoryFixture() app.NativePersonalChatMemoryConfirmRequest {
	now := time.Now().UTC()
	return app.NativePersonalChatMemoryConfirmRequest{
		NativePersonalChatMemoryRequest: app.NativePersonalChatMemoryRequest{
			ChatID: "chat_1_" + strings.Repeat("a", 22), RunID: "run_1_" + strings.Repeat("b", 22), Role: "organizer", HistoryDigest: "sha256:" + strings.Repeat("c", 64),
		},
		RecordID: "item_1_" + strings.Repeat("d", 22), BaseDigest: "sha256:" + strings.Repeat("e", 64), ReviewDigest: "sha256:" + strings.Repeat("f", 64), ReviewedAt: now, ValidUntil: now.Add(5 * time.Minute), AllowMemorySave: true,
	}
}

func TestNativePersonalChatMemoryServerBeforeDisk(t *testing.T) {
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
	q := nativePersonalChatMemoryFixture()
	p, err := svc.PreviewPersonalChatMemoryNative(t.Context(), q.NativePersonalChatMemoryRequest)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(p, app.NativePersonalChatMemoryPreview{}) {
		t.Fatal(p, err)
	}
	r, err := svc.ConfirmPersonalChatMemoryNative(t.Context(), q)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(r, app.NativePersonalChatMemoryReceipt{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, err)
	}
}

func TestNativePersonalChatMemoryInvalidOrAbsentNoWrite(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := nativePersonalChatMemoryFixture()
	for _, alter := range []func(*app.NativePersonalChatMemoryConfirmRequest){
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.ChatID = "../outside" },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.RunID = "other" },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.Role = "custom" },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.HistoryDigest = "not-a-proof" },
	} {
		bad := q
		alter(&bad)
		if _, err := svc.PreviewPersonalChatMemoryNative(t.Context(), bad.NativePersonalChatMemoryRequest); err == nil {
			t.Fatal("invalid preview accepted")
		}
		if _, err := svc.ConfirmPersonalChatMemoryNative(t.Context(), bad); err == nil {
			t.Fatal("invalid confirm accepted")
		}
	}
	for _, alter := range []func(*app.NativePersonalChatMemoryConfirmRequest){
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.RecordID = v.RunID },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.ReviewDigest = v.BaseDigest },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.ReviewDigest = v.HistoryDigest },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.ValidUntil = v.ReviewedAt.Add(6 * time.Minute) },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.ReviewedAt = time.Time{} },
		func(v *app.NativePersonalChatMemoryConfirmRequest) { v.AllowMemorySave = false },
	} {
		bad := q
		alter(&bad)
		if _, err := svc.ConfirmPersonalChatMemoryNative(t.Context(), bad); err == nil {
			t.Fatal("invalid consent accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := svc.PreviewPersonalChatMemoryNative(ctx, q.NativePersonalChatMemoryRequest); err == nil {
		t.Fatal("cancelled preview accepted")
	}
	if _, err := svc.ConfirmPersonalChatMemoryNative(ctx, q); err == nil {
		t.Fatal("cancelled confirm accepted")
	}
	p, err := svc.PreviewPersonalChatMemoryNative(t.Context(), q.NativePersonalChatMemoryRequest)
	if err != nil || p.Status != "blocked" || p.Reason != "history_invalid" || p.ReviewDigest != "" || p.Candidate != nil {
		t.Fatal(p, err)
	}
	if _, err := svc.ConfirmPersonalChatMemoryNative(t.Context(), q); err == nil {
		t.Fatal("unverified history confirmed")
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("unapproved save accessed state")
	}
}
