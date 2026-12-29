// [INPUT]: 依赖任务授权、可选周期绑定、冻结定义、工作流重放与各尝试的 Run Journal。
// [OUTPUT]: 在工作区排他锁内为前台 Worker 和独立审查装配统一请求准入限制。
// [POS]: App 核验跨 Run 历史，Core 在每次新请求前核验本 Run 已准入次数。

// 本文件限制逻辑模型请求，不推算费用、Token 或底层 HTTP 重试。
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// restoreWorkflowRequestLimit 恢复及对账都从 Run 创建制品回查归属，直接 resume 也不能重置额度。
func restoreWorkflowRequestLimit(ctx context.Context, stateDir string, boot *Boot, first domain.Event, link workflowRunLink) error {
	if err := rejectResidentMiniMaxControlV1(stateDir); err != nil {
		return err
	}
	store, err := openWorkflowStoreReadOnly(stateDir, boot.WorkspaceHash)
	if err != nil {
		return err
	}
	defer store.Close()
	execution := workflowExecution{store: store, stateDir: stateDir, workspaceHash: boot.WorkspaceHash}
	snapshot, err := execution.reload(ctx, workflow.ID(link.WorkflowID))
	if err != nil {
		return err
	}
	if snapshot.Paused || snapshot.Finished {
		return ErrWorkflowRunControlled
	}
	if snapshot.Definition == nil || snapshot.TaskID == "" {
		return fmt.Errorf("%w: inactive task workflow for request limit", ErrStateCorrupt)
	}
	definition, err := verificationBoundDefinition(stateDir, boot.WorkspaceHash, snapshot)
	if err != nil {
		return err
	}
	if definition.MaxModelRequests != link.MaxModelRequests {
		return fmt.Errorf("%w: workflow request limit changed", ErrStateCorrupt)
	}
	execution.definition = &definition
	if err := execution.requireActiveTaskWorkflow(ctx, snapshot); err != nil {
		return err
	}
	if err := verifyGoalWorkerMemoryResumeBinding(stateDir, boot.WorkspaceHash, snapshot, first, link); err != nil {
		return err
	}
	if err := restoreManualSkillResumeBinding(stateDir, boot, snapshot, first, link); err != nil {
		return err
	}

	if strings.HasPrefix(link.WorkflowID, limitedRecurringPrefix) {
		owner, err := execution.taskWorkflowOwner(ctx, snapshot, &definition)
		if err != nil {
			return err
		}
		if err := verifyLimitedRecurringBinding(ctx, stateDir, owner, &TaskScope{StateDir: stateDir, Workspace: boot.Workspace.Root, Config: boot.Config}); err != nil {
			return err
		}
	}
	return bindWorkflowRequestLimit(ctx, boot, snapshot, definition, link, &first)
}

// bindWorkflowRequestLimit 在绑定新尝试或恢复既有尝试时重算已结算 Run，不使用内存计数器跨进程传递。
// 当前 Run 的既有用量由 Core 读取；达到上限仍可处理已准入响应、审批与终态。
func bindWorkflowRequestLimit(ctx context.Context, boot *Boot, snapshot *workflow.Snapshot, definition WorkflowDefinition, link workflowRunLink, current *domain.Event) error {
	kind := snapshot.Kinds[link.StepID]
	if snapshot.TaskID == "" || workflow.IsScheduleDispatchWorkflowID(snapshot.WorkflowID) || boot.Loop.AsyncDelegateEnabled ||
		(kind != workflow.StepKindExecute && kind != workflow.StepKindReview) {
		return fmt.Errorf("%w: unsupported task workflow request scope", ErrStateCorrupt)
	}
	if definition.StageModelBudgets != nil {
		return bindPartitionedStageRequestLimitV1(ctx, boot, snapshot, definition, link, current)
	}
	remaining := link.MaxModelRequests
	matched := current == nil
	for _, step := range snapshot.Steps {
		session := workflowAttemptSession(snapshot.SessionID, snapshot.Kinds[step.ID])
		for _, attempt := range snapshot.Attempts[step.ID] {
			_, events, err := readWorkflowAttempt(ctx, boot.Journal, boot.WorkspaceHash, session, attempt)
			if err != nil {
				return err
			}
			if current != nil && attempt.RunID == current.RunID {
				if step.ID != link.StepID || attempt.CreationEventID != current.EventID || attempt.Terminal != nil ||
					snapshot.StepRuns[step.ID] != string(current.RunID) {
					return fmt.Errorf("%w: workflow request attempt mismatch", ErrStateCorrupt)
				}
				matched = true
				continue
			}
			if attempt.Terminal == nil {
				return fmt.Errorf("%w: unconfirmed historical workflow request usage", ErrStateCorrupt)
			}
			for _, event := range events {
				if event.Type == domain.EventModelRequestStarted && remaining > 0 {
					remaining--
				}
			}
		}
	}
	if !matched {
		return fmt.Errorf("%w: missing workflow request attempt", ErrStateCorrupt)
	}
	// 委派会启动独立子 Run，当前限额只支持线性的 Worker、固定验证和独立审查。
	boot.Loop.Delegator = nil
	boot.Loop.WorkflowModelRequestAllowance = &remaining
	return nil
}

// 仅新审阅分区使用独立阶段扣减；旧 shared 路由的跨 Run 算术完全保持。
func bindPartitionedStageRequestLimitV1(ctx context.Context, boot *Boot, snapshot *workflow.Snapshot, definition WorkflowDefinition, link workflowRunLink, current *domain.Event) error {
	if boot.Artifacts == nil || snapshot.Definition == nil || snapshot.Definition.Validate() != nil ||
		snapshot.WorkflowID != workflow.ID(link.WorkflowID) || definition.WorkspaceHash != boot.WorkspaceHash || definition.WorkspaceHash != snapshot.WorkspaceHash ||
		definition.ID != snapshot.Definition.ID || definition.Revision != snapshot.Definition.Revision || definition.MaxModelRequests != link.MaxModelRequests || definition.Validate() != nil {
		return fmt.Errorf("%w: stage model budget definition identity mismatch", ErrStateCorrupt)
	}
	raw, err := boot.Artifacts.OpenBounded(snapshot.Definition.Artifact, workflow.MaxDefinitionArtifactBytes)
	if err != nil || int64(len(raw)) != snapshot.Definition.Artifact.Bytes || validateStageBudgetDefinitionArtifactV1(raw, definition) != nil {
		return fmt.Errorf("%w: stage model budget original definition unavailable", ErrStateCorrupt)
	}
	limit, partitioned, err := definition.StageModelRequestLimitV1(link.StepID)
	if err != nil || !partitioned || limit == 0 {
		return fmt.Errorf("%w: unsupported model request partition stage", ErrStateCorrupt)
	}
	usedByStage := make(map[string]uint64)
	seenRuns := make(map[domain.RunID]bool)
	var priorUsed uint64
	matched := current == nil
	for _, step := range snapshot.Steps {
		cap, _, e := definition.StageModelRequestLimitV1(step.ID)
		if e != nil {
			return fmt.Errorf("%w: unknown partition stage", ErrStateCorrupt)
		}
		session := workflowAttemptSession(snapshot.SessionID, snapshot.Kinds[step.ID])
		for _, attempt := range snapshot.Attempts[step.ID] {
			if seenRuns[attempt.RunID] {
				return fmt.Errorf("%w: duplicate partition Run", ErrStateCorrupt)
			}
			seenRuns[attempt.RunID] = true
			_, events, e := readWorkflowAttempt(ctx, boot.Journal, boot.WorkspaceHash, session, attempt)
			if e != nil {
				return e
			}
			isCurrent := current != nil && attempt.RunID == current.RunID
			if isCurrent {
				if matched || step.ID != link.StepID || attempt.CreationEventID != current.EventID || attempt.Terminal != nil || snapshot.StepRuns[step.ID] != string(current.RunID) {
					return fmt.Errorf("%w: stage request attempt mismatch", ErrStateCorrupt)
				}
				matched = true
			} else if attempt.Terminal == nil {
				return fmt.Errorf("%w: unconfirmed historical stage usage", ErrStateCorrupt)
			}
			for _, event := range events {
				if event.Type != domain.EventModelRequestStarted {
					continue
				}
				// 即使响应、usage 或传输结果未知，原 started 事实也占一个逻辑请求。
				// Program/Accept cap=0，不容许从它们的历史借入模型请求。
				if usedByStage[step.ID] >= cap {
					return fmt.Errorf("%w: stage model request partition exceeded", ErrStateCorrupt)
				}
				usedByStage[step.ID]++
				if !isCurrent && step.ID == link.StepID {
					priorUsed++
				}
			}
		}
	}
	if !matched || priorUsed > limit {
		return fmt.Errorf("%w: missing or exhausted historical stage identity", ErrStateCorrupt)
	}
	remaining := limit - priorUsed
	boot.Loop.Delegator = nil
	// Core 会根据 current Run 的原 Journal 恢复剩余请求；不重复扣除或退款。
	boot.Loop.WorkflowModelRequestAllowance = &remaining
	return nil
}
