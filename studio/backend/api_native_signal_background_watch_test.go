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
	"github.com/fxbin/yifold/internal/contract"
)

func nativeSignalBackgroundFixture() NativeSignalBackgroundWatchStartRequest {
	at := time.Date(2030, 1, 1, 12, 0, 0, 123456789, time.UTC)
	return NativeSignalBackgroundWatchStartRequest{
		NativeSignalBackgroundWatchRequest: NativeSignalBackgroundWatchRequest{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 1, DurationMinutes: 60, MaxChecks: 1},
		WatchID:                            "watch_" + strings.Repeat("b", 64), CreatedAt: at, Until: at.Add(time.Hour), ValidUntil: at.Add(5 * time.Minute),
		ReviewDigest: "sha256:" + strings.Repeat("c", 64), Mode: "background", AllowBackgroundPublicRead: true,
	}
}

func TestNativeSignalBackgroundWatchJSONExact(t *testing.T) {
	q := nativeSignalBackgroundFixture()
	pair := NativeSignalBackgroundWatchStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID}
	for _, tc := range []struct {
		value    any
		newValue func() any
		key      string
	}{
		{q.NativeSignalBackgroundWatchRequest, func() any { return &NativeSignalBackgroundWatchRequest{} }, "max_checks"},
		{q, func() any { return &NativeSignalBackgroundWatchStartRequest{} }, "allow_background_public_read"},
		{pair, func() any { return &NativeSignalBackgroundWatchStatusRequest{} }, "watch_id"},
	} {
		raw, e := json.Marshal(tc.value)
		if e != nil {
			t.Fatal(e)
		}
		v := tc.newValue()
		if e = json.Unmarshal(raw, v); e != nil || !reflect.DeepEqual(reflect.ValueOf(v).Elem().Interface(), tc.value) {
			t.Fatal("exact raw roundtrip", string(raw), v, e)
		}
		var fields map[string]json.RawMessage
		if e = json.Unmarshal(raw, &fields); e != nil {
			t.Fatal(e)
		}
		original := fields[tc.key]
		delete(fields, tc.key)
		missing, _ := json.Marshal(fields)
		fields[tc.key] = json.RawMessage("null")
		nul, _ := json.Marshal(fields)
		duplicate := append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"`+tc.key+`":`+string(original)+`}`)...)
		cased := []byte(strings.Replace(string(raw), `"`+tc.key+`"`, `"`+strings.ToUpper(tc.key)+`"`, 1))
		for _, extra := range []string{`"path":"fixture"`, `"state_dir":"fixture"`, `"workspace":"fixture"`, `"source_url":"https://fixture.invalid/"`, `"match":"fixture"`, `"env":{}`, `"pid":1`, `"allow_model_send":true`, `"allow_public_read":true`} {
			bad := append(append([]byte{}, raw[:len(raw)-1]...), []byte(","+extra+"}")...)
			if json.Unmarshal(bad, tc.newValue()) == nil {
				t.Fatal("extra", extra)
			}
		}
		for _, bad := range [][]byte{missing, nul, duplicate, cased, []byte("[]"), append(append([]byte{}, raw...), []byte("{}")...)} {
			if json.Unmarshal(bad, tc.newValue()) == nil {
				t.Fatal("invalid raw accepted", string(bad))
			}
		}
	}
	raw, _ := json.Marshal(q)
	for _, p := range [][2]string{
		{`"mode":"background"`, `"mode":"foreground"`},
		{`"allow_background_public_read":true`, `"allow_background_public_read":false`},
		{`"allow_background_public_read":true`, `"allow_background_public_read":"true"`},
		{`"revision":1`, `"revision":0`}, {`"revision":1`, `"revision":9007199254740991`},
		{`"max_checks":1`, `"max_checks":0`}, {`"max_checks":1`, `"max_checks":2`}, {`"duration_minutes":60`, `"duration_minutes":1441`},
		{q.WatchID, "watch_bad"}, {q.ReviewDigest, "sha256:" + strings.Repeat("0", 64)},
		{q.CreatedAt.Format(time.RFC3339Nano), "2030-01-01T12:00:00.123456789+00:00"},
		{q.Until.Format(time.RFC3339Nano), q.Until.Add(time.Nanosecond).Format(time.RFC3339Nano)},
		{q.ValidUntil.Format(time.RFC3339Nano), q.ValidUntil.Add(time.Nanosecond).Format(time.RFC3339Nano)},
	} {
		bad := strings.Replace(string(raw), p[0], p[1], 1)
		if bad == string(raw) || json.Unmarshal([]byte(bad), &NativeSignalBackgroundWatchStartRequest{}) == nil {
			t.Fatal("invalid start accepted", bad)
		}
	}
}

func TestNativeSignalBackgroundWatchNativeBeforeDisk(t *testing.T) {
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeSignalBackgroundFixture()
	pair := NativeSignalBackgroundWatchStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID}
	wantNative := nativeAttentionEnabled && (runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	if !wantNative {
		bad := filepath.Join(home, "not-directory")
		if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
		for _, key := range signalTestHomeKeys {
			t.Setenv(key, bad)
		}
	}
	before := nativeSignalTree(t, home)
	if svc.NativeSignalBackgroundWatchAvailable(ctx) != wantNative ||
		svc.NativeSignalBackgroundWatchAvailable(nil) || (*Service)(nil).NativeSignalBackgroundWatchAvailable(ctx) {
		t.Fatal("capability mismatch")
	}
	if !wantNative {
		if v, e := svc.PreviewSignalBackgroundWatchNative(ctx, q.NativeSignalBackgroundWatchRequest); e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeSignalBackgroundWatchPreview{}) {
			t.Fatal(v, e)
		}
		if v, e := svc.StartSignalBackgroundWatchNative(ctx, q); e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeSignalBackgroundWatchReceipt{}) {
			t.Fatal(v, e)
		}
		if v, e := svc.ReadSignalBackgroundWatchStatusNative(ctx, pair); e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeSignalBackgroundWatchView{}) {
			t.Fatal(v, e)
		}
	} else {
		if _, e := svc.PreviewSignalBackgroundWatchNative(ctx, q.NativeSignalBackgroundWatchRequest); e == nil {
			t.Fatal("missing original")
		}
		for _, modify := range []func(*NativeSignalBackgroundWatchStartRequest){
			func(v *NativeSignalBackgroundWatchStartRequest) { v.Mode = "foreground" },
			func(v *NativeSignalBackgroundWatchStartRequest) { v.AllowBackgroundPublicRead = false },
			func(v *NativeSignalBackgroundWatchStartRequest) { v.MaxChecks = 2 },
			func(v *NativeSignalBackgroundWatchStartRequest) { v.DurationMinutes = 1441 },
			func(v *NativeSignalBackgroundWatchStartRequest) { v.WatchID = "watch_bad" },
		} {
			bad := q
			modify(&bad)
			if _, e := svc.StartSignalBackgroundWatchNative(ctx, bad); e == nil {
				t.Fatal("invalid start")
			}
		}
		if _, e := svc.StartSignalBackgroundWatchNative(ctx, q); e == nil {
			t.Fatal("missing original started")
		}
		view, e := svc.ReadSignalBackgroundWatchStatusNative(ctx, pair)
		if e != nil || view.Status != "not_found" || !nativeSignalBackgroundViewOK(view, app.NativeSignalBackgroundWatchStatusRequest(pair)) {
			t.Fatal(view, e)
		}
		bad := pair
		bad.WatchID = "watch_bad"
		if _, e := svc.ReadSignalBackgroundWatchStatusNative(ctx, bad); e == nil {
			t.Fatal("invalid original")
		}
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if svc.NativeSignalBackgroundWatchAvailable(stopped) {
		t.Fatal("cancelled capability")
	}
	if _, e := svc.StartSignalBackgroundWatchNative(stopped, q); e == nil {
		t.Fatal("cancelled start")
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("unexpected disk or model")
	}
}

// 合成原记录，不读取该域名；真实 App 预览只读，活动前台 owner 和关闭中宿主阻止本次启动。
func TestNativeSignalBackgroundWatchNativePreviewAndOwner(t *testing.T) {
	if !nativeSignalBackgroundWatchEnabled {
		t.Skip("native platform only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	role, e := app.SelectAssistant("explorer", "")
	if e != nil {
		t.Fatal(e)
	}
	scope := app.PersonalScope{Agent: role, Category: contract.CapabilityMemory}
	sig, e := scope.Add(app.PersonalEntry{Kind: "signal", Source: "https://fixture.example.invalid/signal", Text: "原信号 内容"}, 24*time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	m, e := (app.Service{}).TrackSignal(ctx, app.SignalRequest{RecordID: sig.ID, URL: sig.Source, Match: "原信号", Title: "隔离后台公开值守", Every: time.Hour, Duration: 12 * time.Hour, Checks: 4})
	if e != nil {
		t.Fatal(e)
	}
	q := NativeSignalBackgroundWatchRequest{MandateID: m.ID, Revision: m.Revision, DurationMinutes: 120, MaxChecks: 1}
	before := nativeSignalTree(t, home)
	p, e := svc.PreviewSignalBackgroundWatchNative(ctx, q)
	if e != nil || p.Mode != "background" || p.RecordID != sig.ID || p.SourceURL != sig.Source || p.Match != "原信号" || !nativeSignalBackgroundPreviewOK(p, app.NativeSignalWatchRequest(q)) {
		t.Fatal(p, e)
	}
	// 相同 App 公开地址验证只作本地纯判断，不对这些隔离地址发请求。
	for _, source := range []string{"http://fixture.example.invalid/", "https://127.0.0.1/", "https://192.0.2.1/", "https://fixture.example.invalid:443/", "https://fixture.example.invalid/?token=fixture", "https://user@fixture.example.invalid/"} {
		bad := p
		bad.SourceURL = source
		if nativeSignalBackgroundPreviewOK(bad, app.NativeSignalWatchRequest(q)) {
			t.Fatal("unsafe public source projected")
		}
	}
	old, e := svc.PreviewSignalWatchNative(ctx, app.NativeSignalWatchRequest(q))
	if e != nil || old.WatchID != p.WatchID || old.ReviewDigest == p.ReviewDigest {
		t.Fatal("foreground proof confusion", old, e)
	}
	start := NativeSignalBackgroundWatchStartRequest{NativeSignalBackgroundWatchRequest: q, WatchID: p.WatchID, CreatedAt: p.CreatedAt, Until: p.Until, ValidUntil: p.ValidUntil, ReviewDigest: p.ReviewDigest, Mode: p.Mode, AllowBackgroundPublicRead: true}
	owner := &svc.api.nativeSignalWatch
	_, active, e := owner.begin(ctx, "watch_"+strings.Repeat("e", 64), old.ReviewDigest)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.StartSignalBackgroundWatchNative(ctx, start); e == nil || !strings.Contains(e.Error(), "前台") {
		t.Fatal("active foreground launched", e)
	}
	owner.finish(active)
	owner.cancelCurrent(true)
	if _, e = svc.StartSignalBackgroundWatchNative(ctx, start); e == nil || !strings.Contains(e.Error(), "退出") {
		t.Fatal("closing host launched", e)
	}
	pair := NativeSignalBackgroundWatchStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WatchID: p.WatchID}
	cold, e := svc.ReadSignalBackgroundWatchStatusNative(ctx, pair)
	if e != nil || cold.Status != "not_found" {
		t.Fatal(cold, e)
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("preview or denied start wrote/queried")
	}
}

func TestNativeSignalBackgroundWatchFactShapes(t *testing.T) {
	q := nativeSignalBackgroundFixture().appRequest()
	pair := app.NativeSignalBackgroundWatchStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID}
	receipt := app.NativeSignalBackgroundWatchReceipt{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID, Mode: "background", ReviewDigest: q.ReviewDigest, Status: "launch_requested"}
	if !nativeSignalBackgroundReceiptOK(receipt, q) {
		t.Fatal("receipt")
	}
	receipt.Status = "running"
	if nativeSignalBackgroundReceiptOK(receipt, q) {
		t.Fatal("liveness inferred")
	}
	count := 1
	zero := 0
	v := app.NativeSignalBackgroundWatchView{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID, Status: "not_found"}
	if !nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("missing")
	}
	v.Status = "unconfirmed"
	v.ReviewDigest = q.ReviewDigest
	if nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("unknown metadata")
	}
	v.Status = "launch_reserved"
	v.Mode = "background"
	v.LaunchedAt = &q.CreatedAt
	v.Until = &q.Until
	v.MaxChecks = &count
	if !nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("reserved")
	}
	v.Status = "child_claimed"
	if !nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("child claimed")
	}
	v.Status = "watch_claimed"
	v.StartedAt = &q.CreatedAt
	v.LastRevision = q.Revision
	v.ChecksAttempted = &count
	v.ChecksConfirmed = &zero
	v.Reason = "pending"
	if !nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("pending actual attempt")
	}
	v.Status = "ended"
	if nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("pending inferred final")
	}
	v.ChecksConfirmed = &count
	v.LastRevision = q.Revision + 1
	v.LastResult = "same"
	v.Reason = "budget"
	if !nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("verified one check")
	}
	double := 2
	v.ChecksAttempted = &double
	v.ChecksConfirmed = &double
	v.LastRevision = q.Revision + 2
	if nativeSignalBackgroundViewOK(v, pair) {
		t.Fatal("double check")
	}
}

func TestNativeSignalBackgroundWatchLaunchOwner(t *testing.T) {
	var c nativeSignalWatchControl
	q := nativeSignalBackgroundFixture()
	launch := func() (app.NativeSignalBackgroundWatchReceipt, error) {
		// 不可让后台在前台控制器中伪装成正在运行的 caller。
		if c.active != nil {
			t.Fatal("fake foreground owner")
		}
		return app.NativeSignalBackgroundWatchReceipt{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID, Mode: q.Mode, ReviewDigest: q.ReviewDigest, Status: "launch_requested"}, nil
	}
	v, e := c.launchBackgroundSignal(t.Context(), launch)
	if e != nil || v.Status != "launch_requested" {
		t.Fatal(v, e)
	}
	if _, ok := c.live(q.WatchID); ok {
		t.Fatal("receipt treated as live")
	}
	if _, e = c.stop(q.WatchID, q.ReviewDigest); e == nil {
		t.Fatal("foreground stop accepted background receipt")
	}
	_, active, e := c.begin(t.Context(), q.WatchID, q.ReviewDigest)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.launchBackgroundSignal(t.Context(), func() (app.NativeSignalBackgroundWatchReceipt, error) {
		t.Fatal("active owner launch")
		return app.NativeSignalBackgroundWatchReceipt{}, nil
	}); e == nil {
		t.Fatal("active owner accepted")
	}
	c.finish(active)
	c.cancelCurrent(true)
	if _, e = c.launchBackgroundSignal(t.Context(), func() (app.NativeSignalBackgroundWatchReceipt, error) {
		t.Fatal("closing owner launch")
		return app.NativeSignalBackgroundWatchReceipt{}, nil
	}); e == nil {
		t.Fatal("closing owner accepted")
	}
}
