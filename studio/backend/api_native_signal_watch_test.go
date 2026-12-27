package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func TestNativeSignalWatchController(t *testing.T) {
	var c nativeSignalWatchControl
	id := "watch_" + strings.Repeat("a", 64)
	proof := "sha256:" + strings.Repeat("b", 64)
	ctx, run, e := c.begin(t.Context(), id, proof)
	if e != nil {
		t.Fatal(e)
	}
	if live, ok := c.live(id); !ok || live.Status != "running" || live.ReviewDigest != proof {
		t.Fatal(live, ok)
	}
	if _, _, e = c.begin(t.Context(), "watch_"+strings.Repeat("c", 64), proof); e == nil {
		t.Fatal("other concurrent start")
	}
	if _, e = c.stop(id, "sha256:"+strings.Repeat("d", 64)); e == nil || ctx.Err() != nil {
		t.Fatal("wrong proof cancelled")
	}
	if _, e = c.stop("watch_"+strings.Repeat("d", 64), proof); e == nil || ctx.Err() != nil {
		t.Fatal("wrong owner cancelled")
	}
	r, e := c.stop(id, proof)
	if e != nil || r.Status != "stopping" || r.WatchID != id || ctx.Err() == nil {
		t.Fatal(r, e)
	}
	if live, ok := c.live(id); !ok || live.Status != "stopping" {
		t.Fatal(live, ok)
	}
	if _, _, e = c.begin(t.Context(), id, proof); e == nil {
		t.Fatal("stop request is not finished")
	}
	c.finish(run)
	if _, ok := c.live(id); ok {
		t.Fatal("finished owner still live")
	}
	if e = waitNativeSignalWatch(run.done, time.Now()); e != nil {
		t.Fatal(e)
	}
	if _, e = c.stop(id, proof); e == nil {
		t.Fatal("stop after finish")
	}
	// Only the actual live owner can be cancelled by the host. No new owner after shutdown.
	ctx, run, e = c.begin(t.Context(), id, proof)
	if e != nil {
		t.Fatal(e)
	}
	done := c.cancelCurrent(true)
	if ctx.Err() == nil || done == nil {
		t.Fatal("shutdown did not cancel")
	}
	if _, _, e = c.begin(t.Context(), id, proof); e == nil {
		t.Fatal("begin while shutting down")
	}
	c.finish(run)
	if e = waitNativeSignalWatch(done, time.Now().Add(time.Second)); e != nil {
		t.Fatal(e)
	}
}

func TestNativeSignalWatchControllerConcurrent(t *testing.T) {
	var c nativeSignalWatchControl
	id := "watch_" + strings.Repeat("a", 64)
	proof := "sha256:" + strings.Repeat("b", 64)
	ready := make(chan struct{})
	winners := make(chan *nativeSignalWatchRun, 12)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready
			_, run, e := c.begin(t.Context(), id, proof)
			if e == nil {
				winners <- run
			}
		}()
	}
	close(ready)
	wg.Wait()
	close(winners)
	n := 0
	for run := range winners {
		n++
		c.finish(run)
	}
	if n != 1 {
		t.Fatal("winners", n)
	}
}

func TestNativeSignalWatchHostClose(t *testing.T) {
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	id := "watch_" + strings.Repeat("a", 64)
	proof := "sha256:" + strings.Repeat("b", 64)
	ctx, run, e := svc.api.nativeSignalWatch.begin(t.Context(), id, proof)
	if e != nil {
		t.Fatal(e)
	}
	svc.api.CancelNativeSignalWatch()
	if ctx.Err() == nil {
		t.Fatal("window close did not cancel")
	}
	svc.api.nativeSignalWatch.finish(run)
	ctx, run, e = svc.api.nativeSignalWatch.begin(t.Context(), id, proof)
	if e != nil {
		t.Fatal(e)
	}
	go func() { <-ctx.Done(); svc.api.nativeSignalWatch.finish(run) }()
	if e = svc.api.Shutdown(time.Second); e != nil {
		t.Fatal(e)
	}
	if _, _, e = svc.api.nativeSignalWatch.begin(t.Context(), id, proof); e == nil {
		t.Fatal("start after shutdown")
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected provider")
	}
}

func TestNativeSignalWatchServerBeforeDisk(t *testing.T) {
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
	id := "watch_" + strings.Repeat("a", 64)
	proof := "sha256:" + strings.Repeat("b", 64)
	q := app.NativeSignalWatchRequest{MandateID: "mandate_1_" + strings.Repeat("b", 22), Revision: 1, DurationMinutes: 60, MaxChecks: 2}
	p, e := svc.PreviewSignalWatchNative(t.Context(), q)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.NativeSignalWatchPreview{}) {
		t.Fatal(p, e)
	}
	start := app.NativeSignalWatchStartRequest{NativeSignalWatchRequest: q, WatchID: id, ReviewDigest: proof, AllowPublicRead: true}
	for _, fn := range []func() (app.NativeSignalWatchView, error){
		func() (app.NativeSignalWatchView, error) { return svc.StartSignalWatchNative(t.Context(), start) },
		func() (app.NativeSignalWatchView, error) {
			return svc.RequestSignalWatchStopNative(t.Context(), NativeSignalWatchStopRequest{WatchID: id, ReviewDigest: proof})
		},
		func() (app.NativeSignalWatchView, error) { return svc.ReadSignalWatchStatusNative(t.Context(), id) },
	} {
		r, e := fn()
		if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeSignalWatchView{}) {
			t.Fatal(r, e)
		}
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server touched state")
	}
}

func TestNativeSignalWatchLocalPreview(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := nativeSignalTree(t, home)
	q := app.NativeSignalWatchRequest{MandateID: "mandate_1_" + strings.Repeat("b", 22), Revision: 1, DurationMinutes: 60, MaxChecks: 2}
	if _, e := svc.PreviewSignalWatchNative(ctx, q); e == nil {
		t.Fatal("cancelled preview allowed")
	}
	for _, bad := range []app.NativeSignalWatchRequest{
		{MandateID: q.MandateID, Revision: 1, DurationMinutes: 0, MaxChecks: 2},
		{MandateID: q.MandateID, Revision: 1, DurationMinutes: 1441, MaxChecks: 2},
		{MandateID: q.MandateID, Revision: 1, DurationMinutes: 60, MaxChecks: 9},
		{MandateID: q.MandateID, Revision: 0, DurationMinutes: 60, MaxChecks: 2},
		q,
	} {
		if _, e := svc.PreviewSignalWatchNative(t.Context(), bad); e == nil {
			t.Fatal("unexpected accepted", bad)
		}
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("invalid preview wrote")
	}
	role, e := app.SelectAssistant("explorer", "")
	if e != nil {
		t.Fatal(e)
	}
	scope := app.PersonalScope{Agent: role, Category: contract.CapabilityMemory}
	sig, e := scope.Add(app.PersonalEntry{Kind: "signal", Source: "https://fixture.example.invalid/signal", Text: "已确定原信号 内容"}, 24*time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	m, e := (app.Service{}).TrackSignal(t.Context(), app.SignalRequest{RecordID: sig.ID, URL: sig.Source, Match: "已确定原信号", Title: "隔离值守", Every: time.Hour, Duration: 12 * time.Hour, Checks: 4})
	if e != nil {
		t.Fatal(e)
	}
	q.MandateID = m.ID
	q.Revision = m.Revision
	before = nativeSignalTree(t, home)
	v, e := svc.PreviewSignalWatchNative(t.Context(), q)
	if e != nil || v.Status != "reviewable" || !nativeSignalWatchID.MatchString(v.WatchID) || v.MandateID != q.MandateID || v.Revision != q.Revision || v.MaxChecks != 2 {
		t.Fatal(v, e)
	}
	v2, e := svc.PreviewSignalWatchNative(t.Context(), q)
	if e != nil || v2.WatchID != v.WatchID {
		t.Fatal(v2, e)
	}
	// Explicitly false permission and malformed proof are rejected before any actual reader call.
	bad := app.NativeSignalWatchStartRequest{NativeSignalWatchRequest: q, WatchID: v.WatchID, CreatedAt: v.CreatedAt, Until: v.Until, ValidUntil: v.ValidUntil, ReviewDigest: v.ReviewDigest}
	if _, e = svc.StartSignalWatchNative(t.Context(), bad); e == nil {
		t.Fatal("missing consent")
	}
	bad.AllowPublicRead = true
	bad.ReviewDigest = "invalid"
	if _, e = svc.StartSignalWatchNative(t.Context(), bad); e == nil {
		t.Fatal("invalid digest")
	}
	if _, e = svc.RequestSignalWatchStopNative(t.Context(), NativeSignalWatchStopRequest{WatchID: v.WatchID, ReviewDigest: v.ReviewDigest}); e == nil {
		t.Fatal("no live owner")
	}
	cold, e := svc.ReadSignalWatchStatusNative(t.Context(), v.WatchID)
	if e != nil || cold.Status != "not_found" || cold.WatchID != v.WatchID {
		t.Fatal(cold, e)
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("preview/cold read wrote or dispatched")
	}
}
