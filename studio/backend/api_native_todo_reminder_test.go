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

func nativeTodoReminderFixture() app.NativeTodoReminderConfirmRequest {
	now := time.Now().UTC()
	suffix := "1_" + strings.Repeat("a", 22)
	return app.NativeTodoReminderConfirmRequest{NativeTodoReminderRequest: app.NativeTodoReminderRequest{BaseDigest: "sha256:" + strings.Repeat("b", 64), RecordID: "item_" + suffix, DurationHours: 24}, MandateID: "mandate_" + suffix, ReminderID: "item_2_" + strings.Repeat("c", 22), RecordDigest: "sha256:" + strings.Repeat("d", 64), ReviewDigest: "sha256:" + strings.Repeat("e", 64), CreatedAt: now, DueAt: now.Add(time.Hour), Until: now.Add(24 * time.Hour), ValidUntil: now.Add(5 * time.Minute), AllowLocalReminder: true}
}
func TestNativeTodoReminderServerBeforeDisk(t *testing.T) {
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
	q := nativeTodoReminderFixture()
	ctx := t.Context()
	p, err := svc.PreviewPersonalTodoReminderNative(ctx, q.NativeTodoReminderRequest)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(p, app.NativeTodoReminderPreview{}) {
		t.Fatal(p, err)
	}
	for _, fn := range []func() (app.NativeTodoReminderView, error){func() (app.NativeTodoReminderView, error) { return svc.ConfirmPersonalTodoReminderNative(ctx, q) }, func() (app.NativeTodoReminderView, error) {
		return svc.ReadPersonalTodoReminderStatusNative(ctx, q.MandateID)
	}, func() (app.NativeTodoReminderView, error) {
		return svc.CheckPersonalTodoReminderNative(ctx, app.NativeTodoReminderCheckRequest{MandateID: q.MandateID, Revision: 1, AllowLocalReminder: true})
	}, func() (app.NativeTodoReminderView, error) {
		return svc.ControlPersonalTodoReminderNative(ctx, app.NativeTodoReminderControlRequest{MandateID: q.MandateID, Revision: 1, Action: "revoke"})
	}} {
		r, err := fn()
		if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(r, app.NativeTodoReminderView{}) {
			t.Fatal(r, err)
		}
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server touched private state")
	}
}
func TestNativeTodoReminderInvalidOrAbsentNoWrite(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := nativeTodoReminderFixture()
	ctx := t.Context()
	for _, alter := range []func(*app.NativeTodoReminderConfirmRequest){func(v *app.NativeTodoReminderConfirmRequest) { v.RecordID = "../../outside" }, func(v *app.NativeTodoReminderConfirmRequest) { v.BaseDigest = "bad" }, func(v *app.NativeTodoReminderConfirmRequest) { v.DurationHours = 2161 }} {
		bad := q
		alter(&bad)
		if _, err := svc.PreviewPersonalTodoReminderNative(ctx, bad.NativeTodoReminderRequest); err == nil {
			t.Fatal("invalid preview passed")
		}
		if _, err := svc.ConfirmPersonalTodoReminderNative(ctx, bad); err == nil {
			t.Fatal("invalid registration passed")
		}
	}
	for _, alter := range []func(*app.NativeTodoReminderConfirmRequest){func(v *app.NativeTodoReminderConfirmRequest) { v.AllowLocalReminder = false }, func(v *app.NativeTodoReminderConfirmRequest) { v.MandateID = "mandate_3_" + strings.Repeat("z", 22) }, func(v *app.NativeTodoReminderConfirmRequest) { v.ReminderID = v.RecordID }, func(v *app.NativeTodoReminderConfirmRequest) { v.ValidUntil = v.CreatedAt.Add(6 * time.Minute) }, func(v *app.NativeTodoReminderConfirmRequest) { v.DueAt = v.Until }, func(v *app.NativeTodoReminderConfirmRequest) { v.RecordDigest = v.ReviewDigest }} {
		bad := q
		alter(&bad)
		if _, err := svc.ConfirmPersonalTodoReminderNative(ctx, bad); err == nil {
			t.Fatal("invalid consent passed")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.ReadPersonalTodoReminderStatusNative(cancelled, q.MandateID); err == nil {
		t.Fatal("cancelled status passed")
	}
	if _, err := svc.ConfirmPersonalTodoReminderNative(ctx, q); err == nil {
		t.Fatal("absent todo authorized")
	}
	if _, err := svc.CheckPersonalTodoReminderNative(ctx, app.NativeTodoReminderCheckRequest{MandateID: q.MandateID, Revision: 1, AllowLocalReminder: false}); err == nil {
		t.Fatal("no consent")
	}
	if _, err := svc.ControlPersonalTodoReminderNative(ctx, app.NativeTodoReminderControlRequest{MandateID: q.MandateID, Revision: 1, Action: "tick"}); err == nil {
		t.Fatal("bad control")
	}
	v, err := svc.ReadPersonalTodoReminderStatusNative(ctx, q.MandateID)
	if err != nil || v.Status != "not_found" || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, err)
	}
}
