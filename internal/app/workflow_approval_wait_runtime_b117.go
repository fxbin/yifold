package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 只有工作流装配层才拥有私有冻结节点绑定；普通 Run 不可自带派生等待预算。
func approvalWaitRunStartAllowed(options RunOptions, bound bool) bool {
	link := options.workflowLink
	if !bound || link == nil || link.MaxModelRequests == 0 || link.WorkflowID == "" || options.ParentRunID != "" ||
		options.taskParallelV2 != nil || options.builderParallelRoot != nil {
		return false
	}
	switch link.StepID {
	case taskWorkerStepID:
		return options.Config.Tools.FileEditOnly && options.workflowScript == nil
	case taskProgramStepID:
		p := options.workflowScript
		return p != nil && p.WorkflowID == link.WorkflowID && p.StepID == link.StepID &&
			p.Kind == workflowVerifyPlanKind && p.Acceptance != nil
	default:
		return false
	}
}

// 冷恢复核验原四阶段定义、任务归属、当前尝试及该 Run 的实际派生配置。
func requireApprovalWaitRunOwner(ctx context.Context, stateDir string, boot *Boot, first domain.Event, workflowID, stepID string) error {
	if first.Type != domain.EventRunCreated || (stepID != taskWorkerStepID && stepID != taskProgramStepID) {
		return ErrWorkflowRunControlled
	}
	store, err := openWorkflowStoreReadOnly(stateDir, boot.WorkspaceHash)
	if err != nil {
		return err
	}
	defer store.Close()
	execution := workflowExecution{store: store, stateDir: stateDir, workspaceHash: boot.WorkspaceHash}
	snap, err := execution.reload(ctx, workflow.ID(workflowID))
	if err != nil {
		return err
	}
	if snap.Paused || snap.Finished || snap.TaskID == "" || snap.Definition == nil || snap.ResumeIndex < 0 {
		return ErrWorkflowRunControlled
	}
	def, err := verificationBoundDefinition(stateDir, boot.WorkspaceHash, snap)
	if err != nil {
		return err
	}
	if def.ApprovalWaitSeconds != boot.Config.Budget.MaxApprovalWaitSeconds || def.ApprovalWaitSeconds == 0 ||
		def.Validate() != nil || snap.ResumeIndex >= len(def.Nodes) || def.Nodes[snap.ResumeIndex].ID != stepID {
		return domain.ErrApprovalWaitInvalid
	}
	attempts := snap.Attempts[stepID]
	if len(attempts) != 1 || attempts[0].RunID != first.RunID || attempts[0].CreationEventID != first.EventID ||
		attempts[0].ConfigFingerprint != boot.Config.Fingerprint() || attempts[0].Terminal != nil ||
		snap.StepRuns[stepID] != string(first.RunID) {
		return domain.ErrApprovalWaitInvalid
	}
	execution.definition = &def
	return execution.requireActiveTaskWorkflow(ctx, snap)
}

// approvalWaitBudgetContext 将可信宿主采样送给纯事件账本。缺省路径逐位复用既有墙钟截止。
func approvalWaitBudgetContext(ctx context.Context, events []domain.Event, configuration config.Config, options ResumeOptions) (context.Context, context.CancelFunc, *domain.ApprovalWaitGrantV1, error) {
	if len(events) == 0 {
		return nil, nil, nil, domain.ErrApprovalWaitInvalid
	}
	if configuration.Budget.MaxApprovalWaitSeconds == 0 || (!options.Approval.Approve && options.Approval.Fingerprint != "") {
		// 拒绝是收尾操作，不消费或授予等待额度，保留旧到期拒绝路径。
		run, cancel, err := runBudgetContext(ctx, events[0].OccurredAt, configuration)
		return run, cancel, nil, err
	}
	if configuration.Budget.MaxApprovalWaitSeconds > 86400 {
		return nil, nil, nil, domain.ErrApprovalWaitInvalid
	}
	active, err := configuration.WallTime()
	if err != nil {
		return nil, nil, nil, err
	}
	at := options.approvalWaitAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	var decision *domain.ApprovalWaitDecisionV1
	if options.Approval.Approve {
		if options.approvalWaitAt.IsZero() || options.ExpectedApprovalOperationID == "" || options.Approval.Fingerprint == "" || options.RunID != events[0].RunID {
			return nil, nil, nil, domain.ErrApprovalWaitInvalid
		}
		decision = &domain.ApprovalWaitDecisionV1{RunID: options.RunID, OperationID: options.ExpectedApprovalOperationID, Fingerprint: options.Approval.Fingerprint}
	}
	deadline, credit, err := domain.ApprovalWaitDeadlineV1(events, configuration.Fingerprint(), active, time.Duration(configuration.Budget.MaxApprovalWaitSeconds)*time.Second, at, decision)
	if err != nil {
		return nil, nil, nil, err
	}
	if !time.Now().Before(deadline) {
		return nil, nil, nil, fmt.Errorf("%w: run budget expired during approval preflight", domain.ErrApprovalWaitExpired)
	}
	run, cancel := context.WithDeadline(ctx, deadline)
	return run, cancel, credit, nil
}

// 若在原活跃截止前已安全落盘 Ask，即使事件回调返回较晚，也不应把
// 正常 parked 状态误收尾。只读核对原链尾，不生成或预支等待回执。
func approvalWaitParkedBeforeDeadline(runContext context.Context, boot *Boot, runID domain.RunID, configuration config.Config, runErr error) bool {
	if configuration.Budget.MaxApprovalWaitSeconds == 0 {
		return false
	}
	var ask *ports.WaitingApprovalError
	deadline, ok := runContext.Deadline()
	if !ok || !errors.As(runErr, &ask) || ask.RunID != runID {
		return false
	}
	events, err := boot.Journal.Load(context.WithoutCancel(runContext), runID)
	if err != nil || len(events) == 0 {
		return false
	}
	projection, err := domain.Replay(events)
	last := events[len(events)-1]
	return err == nil && projection.State == domain.RunRunning && projection.PendingOperation == nil &&
		projection.PendingApproval != nil && projection.PendingApproval.OperationID == ask.OperationID &&
		projection.PendingApproval.Fingerprint == ask.Fingerprint && last.Type == domain.EventApprovalRequested &&
		last.OperationID != nil && *last.OperationID == ask.OperationID && last.OccurredAt.Before(deadline)
}
