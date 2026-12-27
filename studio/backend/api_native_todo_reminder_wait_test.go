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

func nativeTodoReminderWaitFixture() app.NativeTodoReminderWaitStartRequest {
	now := time.Now().UTC()
	return app.NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: app.NativeTodoReminderWaitRequest{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 1, DurationMinutes: 60}, WaitID: "wait_2_" + strings.Repeat("b", 22), CreatedAt: now, Until: now.Add(time.Hour), ValidUntil: now.Add(5 * time.Minute), ReviewDigest: "sha256:" + strings.Repeat("c", 64), AllowLocalReminder: true}
}
func TestNativeTodoReminderWaitServerBeforeDisk(t *testing.T) {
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
	q := nativeTodoReminderWaitFixture()
	ctx := t.Context()
	p, err := svc.PreviewPersonalTodoReminderWaitNative(ctx, q.NativeTodoReminderWaitRequest)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(p, app.NativeTodoReminderWaitPreview{}) {
		t.Fatal(p, err)
	}
	for _, fn := range []func() (app.NativeTodoReminderWaitView, error){func() (app.NativeTodoReminderWaitView, error) { return svc.StartPersonalTodoReminderWaitNative(ctx, q) }, func() (app.NativeTodoReminderWaitView, error) {
		return svc.ReadPersonalTodoReminderWaitStatusNative(ctx, q.WaitID)
	}, func() (app.NativeTodoReminderWaitView, error) {
		return svc.RequestPersonalTodoReminderWaitStopNative(ctx, NativeTodoReminderWaitStopRequest{WaitID: q.WaitID, ReviewDigest: q.ReviewDigest})
	}} {
		r, err := fn()
		if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(r, app.NativeTodoReminderWaitView{}) {
			t.Fatal(r, err)
		}
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server touched state")
	}
}
func TestNativeTodoReminderWaitOwnerAndAbsentIsolation(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	q := nativeTodoReminderWaitFixture()
	ctx := t.Context()
	for _, change := range []func(*app.NativeTodoReminderWaitStartRequest){func(v *app.NativeTodoReminderWaitStartRequest) { v.MandateID = "../../outside" }, func(v *app.NativeTodoReminderWaitStartRequest) { v.Revision = 0 }, func(v *app.NativeTodoReminderWaitStartRequest) { v.DurationMinutes = 1441 }} {
		bad := q
		change(&bad)
		if _, e := svc.PreviewPersonalTodoReminderWaitNative(ctx, bad.NativeTodoReminderWaitRequest); e == nil {
			t.Fatal("invalid preview")
		}
		if _, e := svc.StartPersonalTodoReminderWaitNative(ctx, bad); e == nil {
			t.Fatal("invalid start")
		}
	}
	for _, change := range []func(*app.NativeTodoReminderWaitStartRequest){func(v *app.NativeTodoReminderWaitStartRequest) { v.WaitID = v.MandateID }, func(v *app.NativeTodoReminderWaitStartRequest) { v.AllowLocalReminder = false }, func(v *app.NativeTodoReminderWaitStartRequest) { v.ReviewDigest = "bad" }, func(v *app.NativeTodoReminderWaitStartRequest) { v.Until = v.CreatedAt.Add(61 * time.Minute) }, func(v *app.NativeTodoReminderWaitStartRequest) { v.ValidUntil = v.CreatedAt.Add(6 * time.Minute) }} {
		bad := q
		change(&bad)
		if _, e := svc.StartPersonalTodoReminderWaitNative(ctx, bad); e == nil {
			t.Fatal("invalid consent")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := svc.ReadPersonalTodoReminderWaitStatusNative(cancelled, q.WaitID); e == nil {
		t.Fatal("cancelled read")
	}
	if _, e := svc.StartPersonalTodoReminderWaitNative(ctx, q); e == nil {
		t.Fatal("missing mandate started")
	}
	cold, e := svc.ReadPersonalTodoReminderWaitStatusNative(ctx, q.WaitID)
	if e != nil || cold.Status != "not_found" {
		t.Fatal(cold, e)
	}
	controller := &svc.api.nativeSignalWatch
	run, owner, e := controller.begin(ctx, q.WaitID, q.ReviewDigest)
	if e != nil {
		t.Fatal(e)
	}
	defer controller.finish(owner)
	live, e := svc.ReadPersonalTodoReminderWaitStatusNative(ctx, q.WaitID)
	if e != nil || live.Status != "running" || live.ReviewDigest != q.ReviewDigest {
		t.Fatal(live, e)
	}
	if _, e = svc.RequestPersonalTodoReminderWaitStopNative(ctx, NativePersonalTodoReminderWaitStopRequestForTest(q.WaitID, "sha256:"+strings.Repeat("d", 64))); e == nil || run.Err() != nil {
		t.Fatal("wrong proof affected owner")
	}
	stop, e := svc.RequestPersonalTodoReminderWaitStopNative(ctx, NativePersonalTodoReminderWaitStopRequestForTest(q.WaitID, q.ReviewDigest))
	if e != nil || stop.Status != "stopping" || run.Err() == nil {
		t.Fatal(stop, e)
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("owner touched persistent state")
	}
}
func NativePersonalTodoReminderWaitStopRequestForTest(id, proof string) NativeTodoReminderWaitStopRequest {
	return NativeTodoReminderWaitStopRequest{WaitID: id, ReviewDigest: proof}
}
