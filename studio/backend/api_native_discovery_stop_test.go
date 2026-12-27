package desktop

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeDiscoveryStopOwnership(t *testing.T) {
	var c nativeDiscoveryRunControl
	a, b := "study_"+strings.Repeat("a", 64), "study_"+strings.Repeat("b", 64)
	x, y := "sha256:"+strings.Repeat("1", 64), "sha256:"+strings.Repeat("2", 64)
	ac, at, e := c.begin(t.Context(), a, x)
	if e != nil {
		t.Fatal(e)
	}
	bc, bt, e := c.begin(t.Context(), b, y)
	if e != nil {
		t.Fatal(e)
	}
	defer c.end(bt)
	if _, _, e = c.begin(t.Context(), a, x); e == nil {
		t.Fatal("duplicate study registration")
	}
	if c.stop(a, y) || ac.Err() != nil || bc.Err() != nil {
		t.Fatal("wrong proof cancelled active call")
	}
	if !c.stop(a, x) || ac.Err() == nil || bc.Err() != nil {
		t.Fatal("not exact stop")
	}
	if !c.stop(a, x) {
		t.Fatal("same stop acknowledgement lost while active")
	}
	c.end(at)
	if c.stop(a, x) {
		t.Fatal("completed registration not removed")
	}
	next, nt, e := c.begin(t.Context(), a, y)
	if e != nil {
		t.Fatal(e)
	}
	defer c.end(nt)
	c.end(at) // stale release cannot remove/cancel newer ticket
	if next.Err() != nil || !c.stop(a, y) || next.Err() == nil {
		t.Fatal("stale ticket released new owner")
	}
}

func TestNativeDiscoveryStopServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-directory")
	if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	v, e := svc.RequestSelectedDiscoveryRunStopNative(t.Context(), NativeSelectedDiscoveryStopRequest{StudyID: "study_" + strings.Repeat("a", 64), PlanReviewDigest: "sha256:" + strings.Repeat("1", 64)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, DiscoveryNativeStopView{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
}

func TestNativeDiscoveryStopActualLoopback(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	f, q := seedNativeDiscoverySendPlan(t)
	entered, remoteCancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, e := io.ReadAll(r.Body)
		if e != nil {
			t.Error(e)
			return
		}
		if calls.Add(1) != 1 {
			t.Error("second physical request after stop")
			return
		}
		close(entered)
		select {
		case <-r.Context().Done():
			close(remoteCancelled)
		case <-release:
		case <-time.After(12 * time.Second):
			t.Error("fixture did not terminate on deadline")
		}
	}))
	defer srv.Close()
	defer close(release)
	path := nativeDiscoverySendPlanConfig(t, f, "required", srv.URL+"/v1", "synthetic-stop-model", 1024, 2, 10000)
	t.Setenv(fixtureSendPlanRef, "synthetic-fixture-key")
	_, _, _ = admitNativeDiscoverySendPlan(t, f, path)
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	plan, e := svc.ReviewSelectedDiscoverySendPlanNative(ctx, q)
	if e != nil || plan.Status != "reviewable" {
		t.Fatal(plan, e)
	}
	req := NativeSelectedDiscoveryRunRequest{NativeDiscoverySendPlanRequest: q, PlanReviewDigest: plan.PlanReviewDigest, AllowSelectedMemory: true}
	done := make(chan error, 1)
	go func() { _, e := svc.ConfirmSelectedDiscoveryRunNative(ctx, req); done <- e }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first request did not physically reach loopback")
	}
	wrong := NativeSelectedDiscoveryStopRequest{StudyID: plan.ID, PlanReviewDigest: q.InputDigest}
	stopped, e := svc.RequestSelectedDiscoveryRunStopNative(t.Context(), wrong)
	if e != nil || stopped.State != "not_running" || stopped.PlanReviewDigest != wrong.PlanReviewDigest {
		t.Fatal(stopped, e)
	}
	select {
	case <-remoteCancelled:
		t.Fatal("wrong proof canceled first request")
	case <-done:
		t.Fatal("wrong proof ended run")
	case <-time.After(50 * time.Millisecond):
	}
	correct := NativeSelectedDiscoveryStopRequest{StudyID: plan.ID, PlanReviewDigest: plan.PlanReviewDigest}
	stopped, e = svc.RequestSelectedDiscoveryRunStopNative(t.Context(), correct)
	if e != nil || stopped.State != "stop_requested" || stopped.StudyID != plan.ID || stopped.PlanReviewDigest != plan.PlanReviewDigest {
		t.Fatal(stopped, e)
	}
	select {
	case <-remoteCancelled:
	case <-time.After(4 * time.Second):
		t.Fatal("actual local server request did not see context cancellation")
	}
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("confirm did not finish")
	}
	stopped, e = svc.RequestSelectedDiscoveryRunStopNative(t.Context(), correct)
	if e != nil || stopped.State != "not_running" {
		t.Fatal(stopped, e)
	}
	receipt, e := svc.ReadSelectedDiscoveryRunStatusNative(t.Context(), plan.ID)
	if e != nil || receipt.StudyID != plan.ID || (receipt.State != "stopped" && receipt.State != "unconfirmed") || calls.Load() != 1 {
		t.Fatal(receipt, e)
	}
	if resources := receipt.Resources; resources != nil {
		if resources.VerifiedStageCount != 0 || resources.TotalInputTokens != nil || resources.TotalOutputTokens != nil || resources.TotalTokens != nil || resources.CostStatus != "unknown" {
			t.Fatal("unobserved cancellation usage falsely known")
		}
		for _, stage := range resources.Stages {
			if stage.UsageStatus != "unknown" || stage.ActualInputTokens != nil || stage.ActualOutputTokens != nil || stage.ActualTotalTokens != nil {
				t.Fatal("cancelled first-stage unknown use falsely known")
			}
		}
	}
	if _, e = svc.ConfirmSelectedDiscoveryRunNative(t.Context(), req); e == nil {
		t.Fatal("stopped run repeated")
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected additional physical request")
	}
}
