//go:build !server && (darwin || linux)

package desktop

import (
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
)

// The shared fixture creates a real ordinary local Git candidate with original
// worker/program/review journals. The cases below do not repeat a successful
// delivery callback; only try mismatched coordinates against that same original.
func TestNativeTaskDeliveryCheckRejectsForeignOrStaleCoordinates(t *testing.T) {
	f := newNativeTaskDeliveryIntegrationFixture(t)
	wrongWorkspace := t.TempDir()
	sourceBefore, stateBefore := f.sourceSnapshot(t), f.stateSnapshot(t)
	workerBefore, reviewBefore := f.providerCalls[0].Load(), f.providerCalls[1].Load()
	constructsBefore := f.constructs.Load()
	changes := []struct {
		name   string
		mutate func(*NativeTaskDeliveryCheckRequest)
	}{
		{"different real workspace", func(q *NativeTaskDeliveryCheckRequest) { q.Workspace = wrongWorkspace }},
		{"wrong workspace hash", func(q *NativeTaskDeliveryCheckRequest) { q.WorkspaceHash = "sha256:" + strings.Repeat("c", 64) }},
		{"foreign task", func(q *NativeTaskDeliveryCheckRequest) { q.TaskID = domain.NewID("task") }},
		{"wrong revision", func(q *NativeTaskDeliveryCheckRequest) { q.TaskRevision++ }},
		{"wrong workflow", func(q *NativeTaskDeliveryCheckRequest) { q.WorkflowID = domain.NewID("wf") }},
		{"wrong sequence", func(q *NativeTaskDeliveryCheckRequest) { q.Sequence++ }},
		{"old parent instead of candidate HEAD", func(q *NativeTaskDeliveryCheckRequest) { q.Head = f.parent }},
	}
	for _, tc := range changes {
		t.Run(tc.name, func(t *testing.T) {
			q := f.request
			tc.mutate(&q)
			result, err := f.native.CheckTaskDeliveryNative(t.Context(), q)
			if err == nil || result != (app.TaskDeliveryCheck{}) || strings.Contains(err.Error(), f.workspace) || strings.Contains(err.Error(), f.home) || strings.Contains(err.Error(), wrongWorkspace) || strings.Contains(err.Error(), f.view.Definition.Goal) {
				t.Fatalf("foreign/stale request produced result or non-generic failure: %v", err)
			}
		})
	}
	if f.constructs.Load() != constructsBefore || f.providerCalls[0].Load() != workerBefore || f.providerCalls[1].Load() != reviewBefore || !reflect.DeepEqual(sourceBefore, f.sourceSnapshot(t)) || !reflect.DeepEqual(stateBefore, f.stateSnapshot(t)) {
		t.Fatal("mismatched native read constructed provider, dispatched, or modified Git/state")
	}
	actual, err := (app.Service{}).GetTask(t.Context(), f.scope, f.view.ID)
	if err != nil || !reflect.DeepEqual(actual, f.view) {
		t.Fatalf("mismatched native reads changed original Task facts: %v", err)
	}
	t.Run("nonordinary mode gate", func(t *testing.T) { assertNativeTaskDeliverySelectionRejectsNonordinaryModes(t, f) })
}

// Pure preflight contract: start from a genuine ordinary view, copy its binding
// and Workflow structs, and modify only the selected mode facts. No fabricated
// persistent rows, provider calls or external workflow authorization are used.
func assertNativeTaskDeliverySelectionRejectsNonordinaryModes(t *testing.T, f *nativeTaskDeliveryIntegrationFixture) {
	t.Helper()
	fingerprint := f.scope.Config.Fingerprint()
	if !app.MatchesTaskDeliverySelection(f.request.selection(), f.view, fingerprint) {
		t.Fatal("actual ordinary positive view should be eligible")
	}
	cases := []struct {
		name   string
		mutate func(*NativeTaskDeliveryCheckRequest, *app.TaskView)
	}{
		{"Issue-bound", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.Definition.IssueSource = &task.IssueSource{}
		}},
		{"recurring series", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.WorkflowBinding.RecurringSeriesID = "fixture-series"
			v.WorkflowBinding.RecurringSlotIndex = 1
		}},
		{"recurring slot alone", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) { v.WorkflowBinding.RecurringSlotIndex = 1 }},
		{"parallel plan binding", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.WorkflowBinding.PlanMode = "task-parallel-v2"
		}},
		{"parallel plan projection", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) { v.Workflow.PlanMode = "task-parallel-v2" }},
		{"parallel V2 projection", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.Workflow.ParallelV2 = &app.TaskParallelStatusV2{}
		}},
		{"parallel batch second projection", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.Workflow.ParallelBatchSecondV2 = &app.TaskParallelBatchSecondStatusV2{}
		}},
		{"parallel batch authority", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.WorkflowBinding.GoalParallelBatch = &task.GoalParallelBatchBindingV1{}
		}},
		{"decision delivery authority", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.WorkflowBinding.DecisionDelivery = &task.WorkerDecisionDeliveryBindingV1{}
		}},
		{"decision through review authority", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.WorkflowBinding.DecisionThroughReview = &task.WorkerDecisionDeliveryBindingV2{}
		}},
		{"bounded decision authority", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			v.WorkflowBinding.DecisionThroughReviewBounded = &task.WorkerDecisionDeliveryBoundedBindingV3{}
		}},
		{"scheduled workflow", func(q *NativeTaskDeliveryCheckRequest, v *app.TaskView) {
			q.WorkflowID = "wf_schedule_" + strings.Repeat("a", 64)
			v.WorkflowBinding.WorkflowID = q.WorkflowID
			v.Workflow.WorkflowID = q.WorkflowID
		}},
		{"completed task", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) { v.State = task.Completed }},
		{"paused workflow", func(_ *NativeTaskDeliveryCheckRequest, v *app.TaskView) { v.Workflow.Paused = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, v := f.request, f.view
			binding, workflow := *v.WorkflowBinding, *v.Workflow
			v.WorkflowBinding, v.Workflow = &binding, &workflow
			tc.mutate(&q, &v)
			if app.MatchesTaskDeliverySelection(q.selection(), v, fingerprint) {
				t.Fatal("special or unavailable workflow accepted by ordinary local delivery preflight")
			}
		})
	}
}
