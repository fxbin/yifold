//go:build !server && (darwin || linux)

package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 真正的默认本机状态/Run Journal 读取；两实际普通Run无Goal参考，
// 其他原ID或创建事件不匹配必须拒绝。真实历史正文不进入回执。
func TestNativeGoalWorkerMemoryReceiptColdOwnerAndScope(t *testing.T) {
	home := temporarySignalHome(t)
	t.Setenv("YIFOLD_HOME", filepath.Join(home, "empty-yifold"))
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(key, "AGENT_") || strings.Contains(strings.ToUpper(key), "PROXY") {
			t.Setenv(key, "")
		}
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := app.DefaultStateDir()
	if !filepath.IsAbs(state) || !strings.HasPrefix(state, home+string(filepath.Separator)) {
		t.Fatal("fixture must use independent default native state")
	}
	path := config.DefaultPath(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const cfgText = `version: 2
provider:
  id: custom
  admission: optional
  base_url: http://127.0.0.1:1/v1
  model: fixture-memory-receipt
  api_key_env: YIFOLD_FIXTURE_GOAL_MEMORY_RECEIPT_KEY
  capability:
    tool_calls: true
    streaming_usage: true
`
	t.Setenv("YIFOLD_FIXTURE_GOAL_MEMORY_RECEIPT_KEY", "")
	if err := os.WriteFile(path, []byte(cfgText), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfiguration(workspace, state)
	if err != nil || cfg.Provider.BaseURL != "http://127.0.0.1:1/v1" || cfg.Provider.Model != "fixture-memory-receipt" {
		t.Fatalf("isolated configuration mismatch: %v", err)
	}
	var warmCalls atomic.Int32
	warm := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		return reviewProvider(func(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			warmCalls.Add(1)
			return reviewComplete(ctx, request, emit)
		}), nil
	}}
	newRequest := func(prior string) NativeGoalWorkerMemoryReceiptRequest {
		t.Helper()
		r, err := warm.Run(t.Context(), app.RunOptions{Task: nativeGoalMemoryReceiptPrivate, Workspace: workspace,
			StateDir: state, Config: cfg, PriorContext: prior, DisableUserInstructions: true})
		if err != nil {
			t.Fatal(err)
		}
		got, err := (app.Service{}).Inspect(t.Context(), workspace, state, cfg, r.ID, true)
		if err != nil || len(got.Events) == 0 || got.Events[0].Seq != 1 || got.Events[0].Type != domain.EventRunCreated ||
			got.Events[0].RunID != r.ID || got.Projection.State != domain.RunCompleted {
			t.Fatalf("fixture original run journal unavailable: %v", err)
		}
		event := got.Events[0]
		return NativeGoalWorkerMemoryReceiptRequest{Workspace: workspace, WorkspaceHash: event.WorkspaceHash,
			RunID: string(r.ID), CreationSeq: event.Seq, CreationEventHash: event.EventHash}
	}
	withoutPrior := newRequest("")
	otherPrior := newRequest(nativeGoalMemoryReceiptPrivate + ": ordinary session background")
	if warmCalls.Load() != 2 {
		t.Fatalf("ordinary warm runs expected two synthetic calls; got %d", warmCalls.Load())
	}
	var coldCalls atomic.Int32
	service := nativeSignalTestBridge(t, &coldCalls)
	before := nativeSignalTree(t, home)
	workspaceBefore := nativeSignalTree(t, workspace)
	foreignBefore := nativeSignalTree(t, foreign)
	for _, q := range []NativeGoalWorkerMemoryReceiptRequest{withoutPrior, otherPrior} {
		got, err := service.ReadGoalWorkerMemoryReceiptNative(t.Context(), q)
		if err != nil || got.Status != "not_applicable" || got.Reference != nil || !nativeGoalWorkerMemoryReceiptResultOK(q, got) {
			t.Fatalf("actual ordinary historical Run did not return exact not-applicable: %v", err)
		}
		raw, err := json.Marshal(got)
		if err != nil || strings.Contains(string(raw), nativeGoalMemoryReceiptPrivate) ||
			strings.Contains(string(raw), home) || strings.Contains(string(raw), workspace) ||
			strings.Contains(string(raw), "reference") {
			t.Fatal("ordinary receipt returned body/path or reference")
		}
	}
	for i, mutate := range []func(*NativeGoalWorkerMemoryReceiptRequest){
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.Workspace = foreign },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.WorkspaceHash = "sha256:" + strings.Repeat("a", 64) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.RunID = string(domain.NewRunID()) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.RunID = otherPrior.RunID },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationEventHash = otherPrior.CreationEventHash },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationEventHash = strings.Repeat("c", 64) },
	} {
		q := withoutPrior
		mutate(&q)
		got, err := service.ReadGoalWorkerMemoryReceiptNative(t.Context(), q)
		if err == nil || !reflect.DeepEqual(got, app.GoalWorkerMemoryReceipt{}) ||
			strings.Contains(err.Error(), nativeGoalMemoryReceiptPrivate) || strings.Contains(err.Error(), home) ||
			strings.Contains(err.Error(), workspace) || strings.Contains(err.Error(), foreign) {
			t.Fatalf("foreign/mismatched creation scope returned data or leaked context (case %d): %v", i, err)
		}
	}
	if coldCalls.Load() != 0 || warmCalls.Load() != 2 ||
		!reflect.DeepEqual(before, nativeSignalTree(t, home)) ||
		!reflect.DeepEqual(workspaceBefore, nativeSignalTree(t, workspace)) ||
		!reflect.DeepEqual(foreignBefore, nativeSignalTree(t, foreign)) {
		t.Fatal("cold receipt route dispatched or wrote/created native files")
	}
}
