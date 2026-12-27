package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/ports"
)

// 原历史参考首派发保护不等同于普通修订冲突，不能建议重新提交。
func TestMapGoalWorkerMemoryFirstDispatchUnconfirmed(t *testing.T) {
	want := ErrorBody{
		Code:    "goal_worker_memory_first_dispatch_unconfirmed",
		Message: "原已选历史参考的首个 Worker 创建尚未核实，已停止普通继续。请核对原任务和历史参考；不要重试、重新准备或验收，如需结束请明确取消原工作流。",
	}
	for _, err := range []error{
		app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed,
		fmt.Errorf("fixture private path and raw material: %w", app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed),
		errors.Join(app.ErrTaskConflict, app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed),
	} {
		got := MapError(err)
		if got != want {
			t.Fatalf("原历史参考保护须有独立固定提示，不降级为普通冲突或重试: %+v", got)
		}
		raw, marshalErr := json.Marshal(got)
		var fields map[string]string
		if marshalErr != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 2 ||
			fields["code"] != want.Code || fields["message"] != want.Message {
			t.Fatalf("新错误不得泄漏原始文本、证据、运行或审批编号: %s (%v)", raw, marshalErr)
		}
	}
	// 普通冲突、真实待审批、实际需人证或取消都保留原控制语义。
	conflict := MapError(app.ErrTaskConflict)
	if conflict != (ErrorBody{Code: CodeConflict, Message: "状态已更新，请重新加载后提交"}) {
		t.Fatal("普通冲突错误改变", conflict)
	}
	approval := MapError(&ports.WaitingApprovalError{RunID: "run-original", OperationID: "op-original", Fingerprint: "fixture"})
	if approval.Code != CodeWaitingApproval || approval.RunID != "run-original" || approval.OperationID != "op-original" || approval.Fingerprint != "fixture" {
		t.Fatal("原审批身份没有保留", approval)
	}
	reconcile := MapError(&ports.WaitingReconcileError{RunID: "run-original", OperationID: "op-original"})
	if reconcile.Code != CodeWaitingReconcile || reconcile.RunID != "run-original" || reconcile.OperationID != "op-original" {
		t.Fatal("原人工对账身份没有保留", reconcile)
	}
}
