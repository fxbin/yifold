package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeTodoReminderBackgroundFixture() NativeTodoReminderBackgroundWaitStartRequest {
	at := time.Date(2030, 1, 1, 12, 0, 0, 123456789, time.UTC)
	return NativeTodoReminderBackgroundWaitStartRequest{
		NativeTodoReminderBackgroundWaitRequest: NativeTodoReminderBackgroundWaitRequest{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 1, DurationMinutes: 60},
		WaitID:                                  "wait_2_" + strings.Repeat("b", 22), CreatedAt: at, Until: at.Add(time.Hour),
		ValidUntil: at.Add(5 * time.Minute), ReviewDigest: "sha256:" + strings.Repeat("c", 64),
		Mode: "background", AllowBackgroundLocalReminder: true,
	}
}

func TestNativeTodoReminderBackgroundWaitJSONExact(t *testing.T) {
	q := nativeTodoReminderBackgroundFixture()
	pair := NativeTodoReminderBackgroundWaitStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WaitID: q.WaitID}
	type wireCase struct {
		value    any
		newValue func() any
		key      string
	}
	for _, tc := range []wireCase{
		{q.NativeTodoReminderBackgroundWaitRequest, func() any { return &NativeTodoReminderBackgroundWaitRequest{} }, "mandate_id"},
		{q, func() any { return &NativeTodoReminderBackgroundWaitStartRequest{} }, "allow_background_local_reminder"},
		{pair, func() any { return &NativeTodoReminderBackgroundWaitStatusRequest{} }, "wait_id"},
	} {
		raw, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		v := tc.newValue()
		if err = json.Unmarshal(raw, v); err != nil || !reflect.DeepEqual(reflect.ValueOf(v).Elem().Interface(), tc.value) {
			t.Fatal("exact roundtrip", string(raw), v, err)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		original := fields[tc.key]
		delete(fields, tc.key)
		missing, _ := json.Marshal(fields)
		fields[tc.key] = json.RawMessage("null")
		null, _ := json.Marshal(fields)
		fields[tc.key] = original
		duplicate := append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"`+tc.key+`":`+string(original)+`}`)...)
		cased := []byte(strings.Replace(string(raw), `"`+tc.key+`"`, `"`+strings.ToUpper(tc.key)+`"`, 1))
		for _, extra := range []string{`"path":"private"`, `"state_dir":"private"`, `"workspace":"private"`, `"command":"private"`, `"env":{}`, `"pid":1`, `"allow_model_send":true`, `"allow_local_reminder":true`} {
			bad := append(append([]byte{}, raw[:len(raw)-1]...), []byte(","+extra+"}")...)
			if json.Unmarshal(bad, tc.newValue()) == nil {
				t.Fatal("unexpected extra field accepted", extra)
			}
		}
		for _, bad := range [][]byte{missing, null, duplicate, cased, []byte("[]"), append(append([]byte{}, raw...), []byte("{}")...)} {
			if json.Unmarshal(bad, tc.newValue()) == nil {
				t.Fatal("invalid raw request accepted", string(bad))
			}
		}
	}
	raw, _ := json.Marshal(q)
	for _, patches := range [][2]string{
		{`"mode":"background"`, `"mode":"foreground"`},
		{`"allow_background_local_reminder":true`, `"allow_background_local_reminder":false`},
		{`"allow_background_local_reminder":true`, `"allow_background_local_reminder":"true"`},
		{`"revision":1`, `"revision":0`}, {`"revision":1`, `"revision":9007199254740990`},
		{`"duration_minutes":60`, `"duration_minutes":1441`},
		{q.WaitID, "wait_bad"}, {q.ReviewDigest, "sha256:" + strings.Repeat("0", 64)},
		{q.CreatedAt.Format(time.RFC3339Nano), "2030-01-01T12:00:00.123456789+00:00"},
		{q.Until.Format(time.RFC3339Nano), q.Until.Add(time.Nanosecond).Format(time.RFC3339Nano)},
		{q.ValidUntil.Format(time.RFC3339Nano), q.ValidUntil.Add(time.Nanosecond).Format(time.RFC3339Nano)},
	} {
		bad := strings.Replace(string(raw), patches[0], patches[1], 1)
		var v NativeTodoReminderBackgroundWaitStartRequest
		if bad == string(raw) || json.Unmarshal([]byte(bad), &v) == nil {
			t.Fatal("invalid start accepted", bad)
		}
	}
}

// 不创建原授权、配置或启动真实进程。服务端/不支持平台先闭锁，原生只读不存在原编号。
func TestNativeTodoReminderBackgroundWaitNativeBeforeDisk(t *testing.T) {
	home := temporarySignalHome(t)
	var calls atomic.Int32
	service := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeTodoReminderBackgroundFixture()
	pair := NativeTodoReminderBackgroundWaitStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WaitID: q.WaitID}
	wantNative := nativeAttentionEnabled && (runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	if !wantNative {
		bad := filepath.Join(home, "not-directory")
		if err := os.WriteFile(bad, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, key := range signalTestHomeKeys {
			t.Setenv(key, bad)
		}
	}
	before := nativeSignalTree(t, home)
	if service.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) != wantNative ||
		service.NativePersonalTodoReminderBackgroundWaitAvailable(nil) || (*Service)(nil).NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
		t.Fatal("background native capability mismatch")
	}
	if !wantNative {
		preview, err := service.PreviewPersonalTodoReminderBackgroundWaitNative(ctx, q.NativeTodoReminderBackgroundWaitRequest)
		if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(preview, app.NativeTodoReminderBackgroundWaitPreview{}) {
			t.Fatal(preview, err)
		}
		receipt, err := service.StartPersonalTodoReminderBackgroundWaitNative(ctx, q)
		if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(receipt, app.NativeTodoReminderBackgroundWaitReceipt{}) {
			t.Fatal(receipt, err)
		}
		view, err := service.ReadPersonalTodoReminderBackgroundWaitStatusNative(ctx, pair)
		if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(view, app.NativeTodoReminderBackgroundWaitView{}) {
			t.Fatal(view, err)
		}
	} else {
		if _, err := service.PreviewPersonalTodoReminderBackgroundWaitNative(ctx, NativeTodoReminderBackgroundWaitRequest{}); err == nil {
			t.Fatal("empty original accepted")
		}
		if _, err := service.PreviewPersonalTodoReminderBackgroundWaitNative(ctx, q.NativeTodoReminderBackgroundWaitRequest); err == nil {
			t.Fatal("nonexisting original accepted")
		}
		for _, change := range []func(*NativeTodoReminderBackgroundWaitStartRequest){
			func(v *NativeTodoReminderBackgroundWaitStartRequest) { v.Mode = "foreground" },
			func(v *NativeTodoReminderBackgroundWaitStartRequest) { v.AllowBackgroundLocalReminder = false },
			func(v *NativeTodoReminderBackgroundWaitStartRequest) { v.Revision = 0 },
			func(v *NativeTodoReminderBackgroundWaitStartRequest) { v.DurationMinutes = 1441 },
			func(v *NativeTodoReminderBackgroundWaitStartRequest) { v.WaitID = "wait_bad" },
		} {
			bad := q
			change(&bad)
			if _, err := service.StartPersonalTodoReminderBackgroundWaitNative(ctx, bad); err == nil {
				t.Fatal("invalid start accepted")
			}
		}
		if _, err := service.StartPersonalTodoReminderBackgroundWaitNative(ctx, q); err == nil {
			t.Fatal("nonexisting original started")
		}
		view, err := service.ReadPersonalTodoReminderBackgroundWaitStatusNative(ctx, pair)
		if err != nil || view.Status != "not_found" || view.MandateID != pair.MandateID || view.Revision != pair.Revision || view.WaitID != pair.WaitID {
			t.Fatal(view, err)
		}
		if !nativeTodoReminderBackgroundViewOK(view, app.NativeTodoReminderBackgroundWaitStatusRequest(pair)) {
			t.Fatal("nonexisting receipt not exact")
		}
		bad := pair
		bad.WaitID = "wait_bad"
		if _, err := service.ReadPersonalTodoReminderBackgroundWaitStatusNative(ctx, bad); err == nil {
			t.Fatal("invalid original triple accepted")
		}
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if service.NativePersonalTodoReminderBackgroundWaitAvailable(stopped) {
		t.Fatal("cancelled capability")
	}
	if _, err := service.StartPersonalTodoReminderBackgroundWaitNative(stopped, q); err == nil {
		t.Fatal("cancelled start accepted")
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("background no-state request touched private disk or model")
	}
}
