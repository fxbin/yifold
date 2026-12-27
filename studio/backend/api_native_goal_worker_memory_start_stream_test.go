package desktop

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 真实桌面事件桥处理合成的原 Run 创建/完成事件；不启动 Provider。
// 选定历史参考首启不能顺带授权桌面偏好钩子，普通事件桥既有行为不变。
func TestNativeGoalMemoryStartStreamSuppressesOnlyCompletionHooks(t *testing.T) {
	reviewHome(t)
	workspace, state := t.TempDir(), t.TempDir()
	cfg := reviewConfig(t, workspace)
	prefsPath := filepath.Join(t.TempDir(), "prefs.json")
	prefs := NewPrefsStoreAt(prefsPath)
	if err := prefs.UpsertHook(HookRule{ID: "fixture-hook", Workspace: workspace, Event: "run_finished", Enabled: true,
		Actions: []HookAction{{Kind: "queue_followup", Content: "fixture followup"}}}); err != nil {
		t.Fatal(err)
	}
	if err := prefs.BumpHookFailure("fixture-hook"); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(prefsPath)
	if err != nil {
		t.Fatal(err)
	}
	models := 0
	svc := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		models++
		return nil, errors.New("stream fixture must not construct provider")
	}}
	events := make([]StreamEvent, 0, 8)
	controller := NewRunController(svc, prefs, func(event StreamEvent) { events = append(events, event) })
	t.Cleanup(func() { _ = controller.Shutdown(time.Second) })
	scope := runScope{Workspace: workspace, StateDir: state, Config: cfg}
	feed := func(stream *desktopRunStream, run domain.RunID) {
		t.Helper()
		stream.forward(domain.Event{RunID: run, Seq: 1, Type: domain.EventRunCreated, OccurredAt: time.Now().UTC(),
			Payload: contract.MustEncodeRedactedJSON(domain.RunCreatedPayload{Task: "synthetic exercise"})})
		stream.forward(domain.Event{RunID: run, Seq: 2, Type: domain.EventRunCompleted, OccurredAt: time.Now().UTC(),
			Payload: contract.MustEncodeRedactedJSON(domain.RunCompletedPayload{FinalResponse: "fixture done"})})
		stream.close()
		controller.mu.Lock()
		live := controller.running[string(run)]
		controller.mu.Unlock()
		found := false
		for _, event := range events {
			if event.Kind == "run.finished" && event.RunID == string(run) && event.Workspace == workspace && event.Status != nil && event.Status.State == string(domain.RunCompleted) {
				found = true
			}
		}
		if live || !found || models != 0 {
			t.Fatal("原完成事件、注销或无模型边界改变", live, found, models)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	scopeID := "wf_fixture"
	feed(newNativeGoalWorkerMemoryStartStream(controller, scope, cancel, scopeID), domain.NewRunID())
	queue, err := svc.ListQueue(ctx, workspace, state, cfg)
	after, readErr := os.ReadFile(prefsPath)
	if err != nil || readErr != nil || len(queue) != 0 || !bytes.Equal(after, original) || len(prefs.ListHooks(workspace)) != 1 || prefs.ListHooks(workspace)[0].FailStreak != 1 {
		t.Fatalf("专属首启完成产生未明示的桌面钩子副作用：queue=%d prefsChanged=%v errors=%v/%v", len(queue), !bytes.Equal(after, original), err, readErr)
	}
	// 独立普通事件桥的同一开启钩子仍必须实际入队并正常结算计数。
	feed(newDesktopRunStream(controller, scope, cancel, scopeID, ""), domain.NewRunID())
	queue, err = svc.ListQueue(ctx, workspace, state, cfg)
	after, readErr = os.ReadFile(prefsPath)
	if err != nil || readErr != nil || len(queue) != 1 || bytes.Equal(after, original) || prefs.ListHooks(workspace)[0].FailStreak != 0 || models != 0 {
		t.Fatalf("普通事件桥钩子行为回归：queue=%d prefsChanged=%v models=%d errors=%v/%v", len(queue), !bytes.Equal(after, original), models, err, readErr)
	}
}
