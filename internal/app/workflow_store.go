/*
 * [INPUT]: 依赖workflow SQLite 叶子、制品与状态根。
 * [OUTPUT]: 提供工作流存储打开、追加及事件链读取。
 * [POS]: 应用存储连接；不更改事件编码、迁移或链头 CAS。
 */
// Package app 连接工作流能力与既有运行入口。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

// isGoalDAGGenericExcludedSnapshotV1 excludes a dedicated identity or marker even
// if an in-memory snapshot has been substituted. Dedicated routes must use the
// original typed claim and must not bypass generic execution via a flag.
func isGoalDAGGenericExcludedSnapshotV1(s *workflow.Snapshot) bool {
	return s != nil && (workflow.IsGoalDAGClaimWorkflowIDV1(s.WorkflowID) || s.GoalDAGClaimIntent != nil || s.VerifiedProcedureAssistIntent != nil)
}

// reload 重放工作流链并返回唯一权威投影；存储缺失与链损坏分别失败关闭。
func (execution workflowExecution) reload(ctx context.Context, id workflow.ID) (*workflow.Snapshot, error) {
	snapshot, _, err := execution.reloadHistory(ctx, id)
	return snapshot, err
}

// reloadHistory 用同一批事件核对身份并生成投影，供原始锚点的只读接口复用。
func (execution workflowExecution) reloadHistory(ctx context.Context, id workflow.ID) (*workflow.Snapshot, []workflow.Event, error) {
	if workflow.IsGoalDAGClaimWorkflowIDV1(id) {
		return nil, nil, ErrWorkflowRunControlled
	}
	events, err := execution.store.Load(ctx, id)
	if err != nil {
		if workflowsqlite.IsStateCorruptError(err) {
			return nil, nil, fmt.Errorf("%w: %v", ErrStateCorrupt, err)
		}
		return nil, nil, err
	}
	if len(events) == 0 {
		return nil, nil, fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
	}
	if events[0].SchemaVersion == workflow.GoalDAGClaimIntentEventSchemaV1 || events[0].SchemaVersion == workflow.VerifiedProcedureAssistIntentEventSchemaV1 {
		return nil, nil, ErrWorkflowRunControlled
	}
	snapshot, err := workflow.Project(events)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrStateCorrupt, err)
	}
	if isGoalDAGGenericExcludedSnapshotV1(snapshot) {
		return nil, nil, ErrWorkflowRunControlled
	}
	if snapshot.WorkflowID != id || snapshot.WorkspaceHash != execution.workspaceHash {
		return nil, nil, fmt.Errorf("%w: workflow instance identity mismatch", ErrStateCorrupt)
	}
	return snapshot, events, nil
}

// appendDraft 以链头 CAS 追加一个工作流事件；本执行器是链的唯一写入方，
// 冲突即失败关闭，不重试以免掩盖并发写入。
func (execution workflowExecution) appendDraft(ctx context.Context, id workflow.ID, eventType workflow.EventType, payload any) (workflow.Event, error) {
	return execution.appendDraftAt(ctx, id, 0, eventType, payload)
}

// appendDraftAt 以已验证的链头和候选重放保护版本化实例的追加。
func (execution workflowExecution) appendDraftAt(ctx context.Context, id workflow.ID, expectedSeq uint64, eventType workflow.EventType, payload any) (workflow.Event, error) {
	if workflow.IsGoalDAGClaimWorkflowIDV1(id) {
		return workflow.Event{}, ErrWorkflowRunControlled
	}
	events, err := execution.store.Load(ctx, id)
	if err != nil {
		return workflow.Event{}, err
	}
	if len(events) == 0 {
		return workflow.Event{}, fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
	}
	if events[0].SchemaVersion == workflow.GoalDAGClaimIntentEventSchemaV1 || events[0].SchemaVersion == workflow.VerifiedProcedureAssistIntentEventSchemaV1 {
		return workflow.Event{}, ErrWorkflowRunControlled
	}
	raw := contract.MustEncodeRedactedJSON(payload)
	if eventType == workflow.EventStepStarted {
		// This is the typed original machine binding, not a request to bypass
		// the shared credential redactor. Reject drift before any append; never
		// restore unsafe strings or write a partially redacted identity.
		original, ok := payload.(workflow.StepStartedPayload)
		var stored workflow.StepStartedPayload
		if !ok || json.Unmarshal(raw, &stored) != nil || stored.RunID != original.RunID || stored.CreationEventID != original.CreationEventID || stored.ConfigFingerprint != original.ConfigFingerprint || stored.StepID != original.StepID || stored.Attempt != original.Attempt {
			return workflow.Event{}, fmt.Errorf("%w: workflow step binding changed during redaction", ErrStateCorrupt)
		}
	}
	draft := workflow.EventDraft{
		WorkflowID: id, WorkspaceHash: execution.workspaceHash, Type: eventType, Payload: raw, OccurredAt: time.Now().UTC(),
	}
	last := events[len(events)-1]
	if expectedSeq != 0 && expectedSeq != last.Seq {
		return workflow.Event{}, workflow.ErrConflict
	}
	if execution.definition != nil {
		candidate, err := workflow.NewEvent(draft, last.Seq+1, last.EventHash)
		if err != nil {
			return workflow.Event{}, err
		}
		if _, err := workflow.Project(append(events, candidate)); err != nil {
			return workflow.Event{}, err
		}
	}
	return execution.store.Append(ctx, last.Seq, draft)
}

// appendRunFinished 收束工作流终态；resumeIndex 记录首个未成功步骤下标，
// 全部成功时为 -1。
func (execution workflowExecution) appendRunFinished(ctx context.Context, id workflow.ID, state string, resumeIndex int) error {
	_, err := execution.appendDraft(ctx, id, workflow.EventRunFinished, workflow.RunFinishedPayload{State: state, ResumeIndex: resumeIndex})
	return err
}

// stateRoot 解析状态目录的统一根；空值回退平台默认，与装配路径一致。
func (execution workflowExecution) stateRoot() string {
	if execution.stateDir == "" {
		return DefaultStateDir()
	}
	return execution.stateDir
}

// openWorkflowStoreExisting 打开既有工作流存储供追加；库文件不存在时以未
// 找到失败关闭，不隐式建库。
func openWorkflowStoreExisting(stateDir, workspaceHash string) (*workflowsqlite.Store, error) {
	path := workflowDBPath(stateDir, workspaceHash)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: no workflow store in this workspace", ErrWorkflowNotFound)
		}
		return nil, err
	}
	return workflowsqlite.Open(path)
}

// readWorkflowTask 从制品库读回创建事件绑定的任务文本；缺少绑定或制品不
// 可读时失败关闭，不猜测任务正文。
func readWorkflowTask(artifacts *artifact.Store, binding workflow.StepIO) (string, error) {
	if binding.Ref == "" {
		return "", errors.New("workflow created event has no task artifact binding; chains created before the execution slice cannot be resumed")
	}
	content, err := artifacts.Open(contract.Ref{SHA256: binding.Ref})
	if err != nil {
		return "", fmt.Errorf("open workflow task artifact: %w", err)
	}
	return string(content), nil
}

// workflowDBPath 返回工作区专属工作流存储路径，与 runs.db、memory.db 同目录。
func workflowDBPath(stateDir, workspaceHash string) string {
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	return filepath.Join(stateDir, "workspaces", safeWorkspaceDir(workspaceHash), "workflow.db")
}

// openWorkflowStoreReadOnly 打开既有的工作流存储；尚未创建任何工作流时
// 以未找到错误失败关闭，不做隐式建库。
func openWorkflowStoreReadOnly(stateDir, workspaceHash string) (*workflowsqlite.Store, error) {
	path := workflowDBPath(stateDir, workspaceHash)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: no workflow store in this workspace", ErrWorkflowNotFound)
		}
		return nil, err
	}
	return workflowsqlite.OpenReadOnly(path)
}
