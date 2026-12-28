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

func TestNativeSignalBackgroundWatchHistoryBeforeDisk(t *testing.T) {
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	if !nativeSignalBackgroundWatchEnabled {
		bad := filepath.Join(home, "not-directory")
		if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
		for _, key := range signalTestHomeKeys {
			t.Setenv(key, bad)
		}
	}
	before := nativeSignalTree(t, home)
	v, e := svc.ListSignalBackgroundWatchHistoryNative(ctx)
	if nativeSignalBackgroundWatchEnabled {
		if e != nil || v.Coverage != "complete" || len(v.Items) != 0 || !nativeSignalBackgroundHistoryOK(v) {
			t.Fatal(v, e)
		}
	} else if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeSignalBackgroundWatchHistory{}) {
		t.Fatal(v, e)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = svc.ListSignalBackgroundWatchHistoryNative(stopped); e == nil {
		t.Fatal("cancelled list accepted")
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("history wrote/check")
	}
}

func TestNativeSignalBackgroundWatchHistoryProjection(t *testing.T) {
	at := time.Date(2030, 1, 1, 12, 0, 0, 123456789, time.UTC)
	a := app.NativeSignalBackgroundWatchHistoryItem{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 2, WatchID: "watch_" + strings.Repeat("b", 64), Status: "launch_reserved", LaunchedAt: at, Until: at.Add(time.Hour)}
	b := a
	b.MandateID = "mandate_1_" + strings.Repeat("c", 22)
	b.WatchID = "watch_" + strings.Repeat("d", 64)
	good := app.NativeSignalBackgroundWatchHistory{Coverage: "complete", Items: []app.NativeSignalBackgroundWatchHistoryItem{a, b}, Gaps: []string{}}
	if !nativeSignalBackgroundHistoryOK(good) {
		t.Fatal("legal distinct mandates equal revision")
	}
	for _, mut := range []func(*app.NativeSignalBackgroundWatchHistory){
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Coverage = "partial" },
		func(v *app.NativeSignalBackgroundWatchHistory) {
			v.Coverage = "unavailable"
			v.Gaps = []string{"root_unavailable"}
		},
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Gaps = []string{"changed"} },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Coverage = "partial"; v.Gaps = []string{"unknown"} },
		func(v *app.NativeSignalBackgroundWatchHistory) {
			v.Coverage = "partial"
			v.Gaps = []string{"changed", "changed"}
		},
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items = nil },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Gaps = nil },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items[1].WatchID = v.Items[0].WatchID },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items[1].MandateID = v.Items[0].MandateID },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items[1].Status = "running" },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items[1].Revision = 0 },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items[1].Revision = 1<<53 - 1 },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items[1].LaunchedAt = at.Add(time.Nanosecond) },
		func(v *app.NativeSignalBackgroundWatchHistory) { v.Items[1].Until = at },
		func(v *app.NativeSignalBackgroundWatchHistory) {
			v.Items[1].Until = at.Add(24*time.Hour + time.Nanosecond)
		},
	} {
		bad := good
		bad.Items = append([]app.NativeSignalBackgroundWatchHistoryItem{}, good.Items...)
		mut(&bad)
		if nativeSignalBackgroundHistoryOK(bad) {
			t.Fatal("invalid history accepted", bad)
		}
	}
}
