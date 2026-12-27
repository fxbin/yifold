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

func nativeTodoReminderAckBridgeFixture() app.NativeTodoReminderAckConfirmRequest {
	now := time.Now().UTC()
	return app.NativeTodoReminderAckConfirmRequest{
		NativeTodoReminderAckPreviewRequest: app.NativeTodoReminderAckPreviewRequest{
			NativeTodoReminderAckRequest: app.NativeTodoReminderAckRequest{MandateID: "mandate_1_" + strings.Repeat("a", 22), ReminderID: "item_2_" + strings.Repeat("b", 22)},
			BaseDigest:                   "sha256:" + strings.Repeat("c", 64),
		},
		ReviewedAt: now, ValidUntil: now.Add(5 * time.Minute), ReviewDigest: "sha256:" + strings.Repeat("d", 64), AllowLocalAcknowledge: true,
	}
}
func TestNativeTodoReminderAckServerBeforeDisk(t *testing.T) {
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
	q := nativeTodoReminderAckBridgeFixture()
	ctx := t.Context()
	r, e := svc.ReadPersonalTodoReminderAckStatusNative(ctx, q.NativeTodoReminderAckRequest)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeTodoReminderAckView{}) {
		t.Fatal(r, e)
	}
	p, e := svc.PreviewPersonalTodoReminderAckNative(ctx, q.NativeTodoReminderAckPreviewRequest)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.NativeTodoReminderAckPreview{}) {
		t.Fatal(p, e)
	}
	c, e := svc.ConfirmPersonalTodoReminderAckNative(ctx, q)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(c, app.NativeTodoReminderAckReceipt{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(c, e)
	}
}

func TestNativeTodoReminderAckInvalidAbsentNoMutation(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := nativeTodoReminderAckBridgeFixture()
	ctx := t.Context()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := svc.ReadPersonalTodoReminderAckStatusNative(cancelled, q.NativeTodoReminderAckRequest); e == nil {
		t.Fatal("cancelled read")
	}
	if _, e := svc.PreviewPersonalTodoReminderAckNative(cancelled, q.NativeTodoReminderAckPreviewRequest); e == nil {
		t.Fatal("cancelled preview")
	}
	if _, e := svc.ConfirmPersonalTodoReminderAckNative(cancelled, q); e == nil {
		t.Fatal("cancelled confirm")
	}
	for _, change := range []func(*app.NativeTodoReminderAckConfirmRequest){
		func(v *app.NativeTodoReminderAckConfirmRequest) { v.MandateID = "../outside" },
		func(v *app.NativeTodoReminderAckConfirmRequest) { v.ReminderID = "item_1_" + strings.Repeat("a", 22) },
		func(v *app.NativeTodoReminderAckConfirmRequest) { v.BaseDigest = "bad" },
		func(v *app.NativeTodoReminderAckConfirmRequest) { v.ReviewDigest = v.BaseDigest },
		func(v *app.NativeTodoReminderAckConfirmRequest) { v.ValidUntil = v.ReviewedAt.Add(6 * time.Minute) },
		func(v *app.NativeTodoReminderAckConfirmRequest) { v.AllowLocalAcknowledge = false },
	} {
		bad := q
		change(&bad)
		if _, e := svc.ConfirmPersonalTodoReminderAckNative(ctx, bad); e == nil {
			t.Fatal("invalid request accepted")
		}
	}
	r, e := svc.ReadPersonalTodoReminderAckStatusNative(ctx, q.NativeTodoReminderAckRequest)
	if e != nil || r.Status != "not_found" || r.MandateID != q.MandateID || r.ReminderID != q.ReminderID {
		t.Fatal(r, e)
	}
	if _, e := svc.PreviewPersonalTodoReminderAckNative(ctx, q.NativeTodoReminderAckPreviewRequest); e == nil {
		t.Fatal("missing reminder previewed")
	}
	c, e := svc.ConfirmPersonalTodoReminderAckNative(ctx, q)
	if e == nil && c.Status != "unconfirmed" {
		t.Fatal("missing grant mutation", c)
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("state modified")
	}
}
