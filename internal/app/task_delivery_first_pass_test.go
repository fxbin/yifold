// [INPUT]: 合成自主任务与已审计划的只读工作流状态及尝试次数。
// [OUTPUT]: 验证首轮通过时零返工计数及错误历史、人工门拒绝。
// [POS]: 窄单元回归；真实程序检查、独立审查和 Git 候选仍由交付入口另行重验。

package app

import (
	"errors"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// 仅构造单元投影，不把通过的形状当做真实验收。
func firstPassDeliveryStatusForTest() *WorkflowStatusView {
	steps := []WorkflowStepView{
		{ID: taskWorkerStepID, Kind: workflow.StepKindExecute},
		{ID: taskProgramStepID, Kind: workflow.StepKindVerify},
		{ID: taskReviewStepID, Kind: workflow.StepKindReview},
	}
	for i := range steps {
		id := domain.RunID("run_first_pass_" + steps[i].ID)
		steps[i].RunID = id
		steps[i].State = string(workflow.StepSucceeded)
		steps[i].Attempts = []workflow.Attempt{{
			Number: 1, StartedSeq: uint64(2 + 4*i), RunID: id, State: workflow.StepSucceeded,
			Terminal: &workflow.RunAnchor{Sequence: 12, EventHash: "synthetic-terminal"},
			Output:   workflow.StepIO{Ref: "synthetic-output-" + steps[i].ID},
		}}
	}
	return &WorkflowStatusView{
		Finished: true, FinishState: workflow.RunStateCompleted, Phase: workflow.RunStateCompleted,
		ResumeIndex: -1, Steps: steps,
	}
}

func TestDeliveryAutonomousFirstPassGateAndReworkCount(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
	}{
		{"zero_budget", 0},
		{"unused_positive_budget", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := firstPassDeliveryStatusForTest()
			before := firstPassDeliveryStatusForTest()
			binding := &task.WorkflowBinding{ReworkAttempts: tc.limit}
			if !deliveryAcceptanceGate(binding, w) {
				t.Error("three completed autonomous steps rejected solely for unused rework budget")
			}
			got, err := (workflowExecution{}).checkDeliveryRework(w, tc.limit)
			if err != nil || got != 0 {
				t.Errorf("successful first pass must use 0 rework attempts: got %d, %v", got, err)
			}
			if !reflect.DeepEqual(w, before) || binding.ReworkAttempts != tc.limit {
				t.Fatal("read-only delivery gate rewrote pre-acceptance state")
			}
		})
	}
}

func TestDeliveryFirstPassRejectsInconsistentAttempts(t *testing.T) {
	// 各分支必须在读取历史制品前拒绝。首过的每步仅一次尝试，无 LastRetry。
	failedCheck := func(w *WorkflowStatusView) {
		w.LastRetry = &workflow.RetryPayload{FromStepID: taskWorkerStepID, FailedStepID: taskProgramStepID, FailedAttempt: 1}
		w.Steps[0].Attempts = append(w.Steps[0].Attempts, workflow.Attempt{Number: 2, StartedSeq: 10})
		w.Steps[1].Attempts = append(w.Steps[1].Attempts, workflow.Attempt{Number: 2, StartedSeq: 14})
	}
	for _, tc := range []struct {
		name   string
		limit  int
		change func(*WorkflowStatusView)
	}{
		{"negative_budget", -1, func(w *WorkflowStatusView) {}},
		{"empty_worker", 1, func(w *WorkflowStatusView) { w.Steps[0].Attempts = nil }},
		{"missing_program", 1, func(w *WorkflowStatusView) { w.Steps[1].Attempts = nil }},
		{"extra_program", 1, func(w *WorkflowStatusView) { w.Steps[1].Attempts = append(w.Steps[1].Attempts, w.Steps[1].Attempts[0]) }},
		{"missing_review", 1, func(w *WorkflowStatusView) { w.Steps[2].Attempts = nil }},
		{"extra_review", 1, func(w *WorkflowStatusView) { w.Steps[2].Attempts = append(w.Steps[2].Attempts, w.Steps[2].Attempts[0]) }},
		{"spurious_retry", 1, func(w *WorkflowStatusView) {
			w.LastRetry = &workflow.RetryPayload{FromStepID: taskWorkerStepID, FailedStepID: taskProgramStepID, FailedAttempt: 1}
		}},
		{"spurious_retry_with_zero_budget", 0, func(w *WorkflowStatusView) { w.LastRetry = &workflow.RetryPayload{} }},
		{"over_budget", 0, failedCheck},
		{"missing_retry_for_history", 1, func(w *WorkflowStatusView) { failedCheck(w); w.LastRetry = nil }},
		{"wrong_retry_origin", 1, func(w *WorkflowStatusView) { failedCheck(w); w.LastRetry.FromStepID = taskProgramStepID }},
		{"wrong_retry_failure", 1, func(w *WorkflowStatusView) { failedCheck(w); w.LastRetry.FailedStepID = taskReviewStepID }},
		{"wrong_retry_attempt", 1, func(w *WorkflowStatusView) { failedCheck(w); w.LastRetry.FailedAttempt = 2 }},
		{"no_failed_program", 1, failedCheck},
		{"mismatched_attempt_number", 1, func(w *WorkflowStatusView) {
			failedCheck(w)
			w.Steps[1].Attempts[0].State = workflow.StepFailed
			w.Steps[0].Attempts[0].Number = 2
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := firstPassDeliveryStatusForTest()
			tc.change(w)
			got, err := (workflowExecution{}).checkDeliveryRework(w, tc.limit)
			if got != 0 || !errors.Is(err, ErrTaskUnverified) {
				t.Fatalf("malformed rework history accepted: got %d, %v", got, err)
			}
		})
	}
}

func TestDeliveryFirstPassKeepsReviewedHumanGateAndRejectsWrongPhase(t *testing.T) {
	newReviewed := func() *WorkflowStatusView {
		w := firstPassDeliveryStatusForTest()
		w.Finished, w.FinishState, w.Phase, w.ResumeIndex = false, "", "waiting_human", 3
		w.Steps = append(w.Steps, WorkflowStepView{ID: "accept", State: "pending"})
		return w
	}
	reviewed := &task.WorkflowBinding{ReviewedPlanDigest: "frozen-reviewed-plan"}
	auto := &task.WorkflowBinding{ReworkAttempts: 1}
	if deliveryAcceptanceGate(&task.WorkflowBinding{ReworkAttempts: -1}, firstPassDeliveryStatusForTest()) {
		t.Fatal("negative autonomous budget accepted")
	}
	if !deliveryAcceptanceGate(reviewed, newReviewed()) {
		t.Fatal("existing reviewed-plan human gate rejected")
	}
	if deliveryAcceptanceGate(reviewed, firstPassDeliveryStatusForTest()) || deliveryAcceptanceGate(auto, newReviewed()) {
		t.Fatal("reviewed and autonomous acceptance modes were mixed")
	}
	wrongLimit := *reviewed
	wrongLimit.ReworkAttempts = 1
	if deliveryAcceptanceGate(&wrongLimit, newReviewed()) {
		t.Fatal("reviewed human gate silently allowed rework")
	}
	for _, tc := range []struct {
		name   string
		change func(*WorkflowStatusView)
	}{
		{"phase_ready", func(w *WorkflowStatusView) { w.Phase = "ready" }},
		{"finished", func(w *WorkflowStatusView) { w.Finished = true }},
		{"wrong_resume_index", func(w *WorkflowStatusView) { w.ResumeIndex = 2 }},
		{"wrong_step", func(w *WorkflowStatusView) { w.Steps[3].ID = "other" }},
		{"accepted_step", func(w *WorkflowStatusView) { w.Steps[3].State = "succeeded" }},
		{"previous_gate_attempt", func(w *WorkflowStatusView) { w.Steps[3].Attempts = []workflow.Attempt{{Number: 1}} }},
	} {
		t.Run("reviewed_"+tc.name, func(t *testing.T) {
			w := newReviewed()
			tc.change(w)
			if deliveryAcceptanceGate(reviewed, w) {
				t.Fatal("wrong reviewed-plan human gate")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		change func(*WorkflowStatusView)
	}{
		{"not_finished", func(w *WorkflowStatusView) { w.Finished = false }},
		{"failed_finish", func(w *WorkflowStatusView) { w.FinishState = "failed" }},
		{"wrong_phase", func(w *WorkflowStatusView) { w.Phase = "waiting_human" }},
		{"wrong_resume_index", func(w *WorkflowStatusView) { w.ResumeIndex = 0 }},
		{"missing_step", func(w *WorkflowStatusView) { w.Steps = w.Steps[:2] }},
	} {
		t.Run("autonomous_"+tc.name, func(t *testing.T) {
			w := firstPassDeliveryStatusForTest()
			tc.change(w)
			if deliveryAcceptanceGate(auto, w) {
				t.Fatal("wrong autonomous completion gate")
			}
		})
	}
}
