// [INPUT]: 同一现存工作区及状态目录、原有序目标交接。
// [OUTPUT]: 已经明确批准原工作流、仍待独立任务验收的当前精确任务位置。
// [POS]: 只读定位；不创建锁、授权、任务或运行，不替操作者执行验收。
package app

import (
	"context"
	"fmt"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// GoalTaskAcceptanceLocation 是当前原任务的只读定位，不是验收凭证。
// 操作者仍须调用原 CompleteGoalTask，持锁复查全部证据并独立决定是否验收。
type GoalTaskAcceptanceLocation struct {
	TaskID         TaskID       `json:"task_id"`
	TaskRevision   uint64       `json:"task_revision"`
	WorkflowID     string       `json:"workflow_id"`
	WorkflowSeq    uint64       `json:"workflow_sequence"`
	ReviewRunID    domain.RunID `json:"review_run_id"`
	SequenceDigest string       `json:"sequence_digest"`
}

// LocateGoalTaskAcceptance 不将先前进度或已通过报告当成当前可验收证据。
// 与原验收相同，复查原计划、独立审查制品和当前工作区版本；两次只读
// 核查也拒绝观测到的漂移，但不声称原子快照、不创建可能阻塞写入的锁。
func (service Service) LocateGoalTaskAcceptance(ctx context.Context, scope TaskScope, handoff []byte) (GoalTaskAcceptanceLocation, error) {
	var zero GoalTaskAcceptanceLocation
	if scope.Workspace == "" || scope.StateDir == "" {
		return zero, fmt.Errorf("%w: explicit workspace and state directory required", ErrTaskConflict)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return zero, err
	}
	read := func() (goalSequenceScan, TaskView, GoalTaskAcceptanceLocation, error) {
		scan, err := service.scanGoalHandoff(ctx, scope, handoff)
		if err != nil {
			return goalSequenceScan{}, TaskView{}, zero, err
		}
		next := scan.preview
		if next.Status != goalNextBlocked || next.AcceptedPrefix >= len(scan.candidates) || scan.blocker == nil ||
			scan.blocker.Reason != "workflow_requires_follow_up" || scan.blocker.NextReview == nil ||
			scan.blocker.NextReview.Kind != "inspect_task_acceptance" {
			return goalSequenceScan{}, TaskView{}, zero, fmt.Errorf("%w: current goal item is not awaiting separate task acceptance", ErrTaskConflict)
		}
		current, err := service.GetTask(ctx, scope, next.TaskID)
		if err != nil {
			return goalSequenceScan{}, TaskView{}, zero, err
		}
		b, w := current.WorkflowBinding, current.Workflow
		if current.ID != next.TaskID || current.Revision == 0 || current.WorkspaceHash != hash || current.SchemaVersion != task.SchemaVersion ||
			current.State != task.Active || current.Completion != nil || current.Definition.IssueSource != nil ||
			b == nil || !b.Attached || !goalBindingModeMatches(b, false) || b.RecurringSeriesID != "" ||
			b.DefinitionID != string(taskPlanDefinitionID(current.ID)) || b.GoalSequenceDigest != next.SequenceDigest ||
			w == nil || w.PlanMode != "" || w.WorkflowID != b.WorkflowID || w.WorkflowID != scan.blocker.WorkflowID ||
			w.WorkspaceHash != hash || w.TaskID != string(current.ID) || w.TaskState != string(task.Active) || w.Authorization != workflow.TaskWorkflowAuthorization ||
			w.Definition == nil || *w.Definition != taskWorkflowDefinitionRef(*b) || w.ConfigFingerprint != b.ConfigFingerprint ||
			w.Sequence == 0 || !w.Finished || w.FinishState != workflow.RunStateCompleted || w.Paused || w.PendingApproval != nil ||
			w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || w.OperationLiveness != "" ||
			len(w.Steps) != 4 || w.Steps[3].ID != "accept" || w.Steps[3].Kind != workflow.StepKindAccept ||
			w.Steps[3].State != string(workflow.StepSucceeded) || w.Steps[3].RunID != "" {
			return goalSequenceScan{}, TaskView{}, zero, fmt.Errorf("%w: no exact approved ordinary goal workflow", ErrTaskConflict)
		}
		matched, err := checkGoalCandidatePlan(current, scan.candidates[next.AcceptedPrefix].Plan, scope.StateDir, hash)
		if err != nil {
			return goalSequenceScan{}, TaskView{}, zero, err
		}
		if !matched {
			return goalSequenceScan{}, TaskView{}, zero, ErrTaskConflict
		}
		if err := current.requireSettledAssignments(); err != nil {
			return goalSequenceScan{}, TaskView{}, zero, err
		}
		evidence, err := taskWorkflowCompletion(current, scope.StateDir)
		if err != nil {
			return goalSequenceScan{}, TaskView{}, zero, err
		}
		report := w.Verification
		if report == nil || evidence.RunID != scan.blocker.NextReview.RunID || evidence.RunID != report.ReviewRunID ||
			report.WorkerRunID == "" || report.ProgramRunID == "" || evidence.RunID == report.WorkerRunID ||
			evidence.RunID == report.ProgramRunID || report.WorkerRunID == report.ProgramRunID {
			return goalSequenceScan{}, TaskView{}, zero, ErrTaskUnverified
		}
		if scope.Config.Fingerprint() != b.ConfigFingerprint {
			return goalSequenceScan{}, TaskView{}, zero, ErrConfigDrift
		}
		if err := requireCurrentWorkflowVerification(scope.Workspace, scope.Config, report); err != nil {
			return goalSequenceScan{}, TaskView{}, zero, err
		}
		// 原验收不会擅自完成未被原报告证实的其它待办；只读定位同样拒绝。
		if len(remainingAfterWorkflowAcceptance(current.Definition, current.Progress.Remaining, report.Evaluation)) != 0 {
			return goalSequenceScan{}, TaskView{}, zero, ErrTaskUnverified
		}
		return scan, current, GoalTaskAcceptanceLocation{TaskID: current.ID, TaskRevision: current.Revision, WorkflowID: w.WorkflowID,
			WorkflowSeq: w.Sequence, ReviewRunID: evidence.RunID, SequenceDigest: next.SequenceDigest}, ctx.Err()
	}
	scan, current, loc, err := read()
	if err != nil {
		return zero, err
	}
	latest, latestTask, latestLoc, err := read()
	if err != nil {
		return zero, err
	}
	if !reflect.DeepEqual(scan.preview, latest.preview) || !reflect.DeepEqual(scan.blocker, latest.blocker) ||
		!reflect.DeepEqual(current, latestTask) || loc != latestLoc {
		return zero, fmt.Errorf("%w: goal acceptance location changed during read", ErrTaskConflict)
	}
	return loc, ctx.Err()
}
