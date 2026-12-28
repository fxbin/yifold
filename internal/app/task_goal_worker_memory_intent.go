// [INPUT]: 原普通 Goal 首启的私有历史选择和真实工作流创建载荷。
// [OUTPUT]: 只允许原首派发使用匹配的不可变意图；已记录 Run 使用原制品冷读。
// [POS]: 不保存原材料、凭据、恢复令牌，不重复领取；旧无意图实例维持原行为。

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

// ErrGoalWorkerMemoryFirstDispatchUnconfirmed 表示明确历史首启已记录但原 Worker 尚无创建事实；
// 不能改用普通首启、复用旧选择或重发。允许用户检查现有记录并显式停止。
var ErrGoalWorkerMemoryFirstDispatchUnconfirmed = errors.New("historical goal Worker first start is unconfirmed; inspect the original workflow or explicitly cancel it; do not start without its reference")

// originalGoalWorkerMemoryIntent 只从已经重核的本次服务值及原准备参数构造创建意图。
func (request *goalWorkerMemoryRequest) originalGoalWorkerMemoryIntent(prepared *PreparedTaskFirstStartOptions, id TaskID, material string) (*workflow.GoalWorkerMemoryIntentV1, error) {
	if request == nil || prepared == nil || prepared.goal == nil || prepared.manualHost || prepared.fanoutRoots != nil ||
		prepared.continuationGuard != nil || prepared.hostLaunchDigest != "" || prepared.recurringClaim != nil ||
		request.taskID != id || request.workflowID != prepared.WorkflowID || request.intent.PreparedRevision != prepared.Revision ||
		request.intent.GoalSequenceDigest != prepared.goal.sequenceDigest || !goalWorkerMemoryMaterialMatches(&request.intent, material) {
		return nil, ErrTaskConflict
	}
	intent := request.intent
	return &intent, nil
}

func goalWorkerMemoryMaterialMatches(intent *workflow.GoalWorkerMemoryIntentV1, material string) bool {
	return intent != nil && len(material) > 0 && len(material) <= goalWorkerMemoryMaxBytes && intent.MaterialBytes == int64(len(material)) &&
		intent.MaterialSHA256 == fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(material)))
}

// requireGoalWorkerMemoryFirstDispatch 拒绝意图缺失或本次私有选择已丢失的首次派发。
// 以首 Worker 尚无尝试判断，不以当前链头单独判断，暂停再继续也不能跳开原约束。
func (service Service) requireGoalWorkerMemoryFirstDispatch(snapshot *workflow.Snapshot) error {
	intent := snapshot.GoalWorkerMemoryIntent
	if len(snapshot.Attempts[taskWorkerStepID]) != 0 {
		// 原尝试存在时，既有绑定未知/实际 Run 冷读门决定是否可恢复，不能重新派发。
		return nil
	}
	request := service.goalWorkerMemory
	if intent == nil {
		if request != nil {
			return fmt.Errorf("%w: %w", ErrTaskConflict, ErrGoalWorkerMemoryFirstDispatchUnconfirmed)
		}
		return nil
	}
	if request == nil || request.intent != *intent || request.taskID != TaskID(snapshot.TaskID) || request.workflowID != snapshot.WorkflowID ||
		snapshot.LastSeq != firstDispatchSequence || snapshot.ResumeIndex != 0 || snapshot.Paused || snapshot.Finished ||
		len(snapshot.Steps) == 0 || snapshot.Steps[0].ID != taskWorkerStepID || snapshot.Steps[0].State != workflow.StepPending {
		return fmt.Errorf("%w: %w", ErrTaskConflict, ErrGoalWorkerMemoryFirstDispatchUnconfirmed)
	}
	return nil
}

// verifyGoalWorkerMemoryCreationRef 先核对创建载荷实际引用，不能把调用参数或生成了文件当作原 Run 已创建。
func verifyGoalWorkerMemoryCreationRef(intent *workflow.GoalWorkerMemoryIntentV1, payload json.RawMessage) (contract.Ref, error) {
	var created struct {
		PriorRef *contract.Ref `json:"prior_context_ref"`
	}
	if intent == nil || json.Unmarshal(payload, &created) != nil || created.PriorRef == nil ||
		created.PriorRef.MediaType != "text/plain" || created.PriorRef.SHA256 != intent.MaterialSHA256 || created.PriorRef.Bytes != intent.MaterialBytes {
		return contract.Ref{}, ErrStateCorrupt
	}
	return *created.PriorRef, nil
}

// sameGoalWorkerMemoryIntent 精确比较可缺省的原意图，不将 nil 解释为空选择。
func sameGoalWorkerMemoryIntent(a, b *workflow.GoalWorkerMemoryIntentV1) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// verifyGoalWorkerMemoryCreationLink 对应新 marked Run 不可变归属制品的第二个意图锚点。
func verifyGoalWorkerMemoryCreationLink(store *artifact.Store, intent *workflow.GoalWorkerMemoryIntentV1, wid workflow.ID, payload json.RawMessage) error {
	var created struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	if intent == nil || json.Unmarshal(payload, &created) != nil || created.TaskRef == nil || created.TaskRef.MediaType != workflowRunLinkMediaType || created.TaskRef.TruncatedPreview != "" {
		return ErrStateCorrupt
	}
	raw, err := readGoalWorkerMemoryReceiptArtifact(store, *created.TaskRef, 16*1024)
	if err != nil {
		return err
	}
	var link workflowRunLink
	if json.Unmarshal(raw, &link) != nil || link.WorkflowID != string(wid) || link.StepID != taskWorkerStepID ||
		link.ManualSkillStartIntent != nil || link.ManualSkillReferenceStartIntent != nil || !sameGoalWorkerMemoryIntent(link.GoalWorkerMemoryIntent, intent) {
		return ErrStateCorrupt
	}
	canonical, err := contract.EncodeRedactedJSON(link)
	if err != nil || !bytes.Equal(canonical, raw) {
		return ErrStateCorrupt
	}
	return nil
}

// verifyGoalWorkerMemoryRecordedAttempt 仅核查已经存在的原首位尝试及创建制品；不重新打开现在的候选库。
func verifyGoalWorkerMemoryRecordedAttempt(stateDir, hash string, snapshot *workflow.Snapshot, stepID string, attempt workflow.Attempt, events []domain.Event) error {
	intent := snapshot.GoalWorkerMemoryIntent
	if intent == nil || stepID != taskWorkerStepID {
		return nil
	}
	if attempt.Number != 1 || len(events) == 0 || events[0].Type != domain.EventRunCreated || events[0].RunID != attempt.RunID {
		return ErrStateCorrupt
	}
	ref, err := verifyGoalWorkerMemoryCreationRef(intent, events[0].Payload)
	if err != nil {
		return err
	}
	store := &artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	if err := verifyGoalWorkerMemoryCreationLink(store, intent, snapshot.WorkflowID, events[0].Payload); err != nil {
		return err
	}
	raw, err := readGoalWorkerMemoryReceiptArtifact(store, ref, goalWorkerMemoryMaxBytes)
	if err != nil {
		return err
	}
	m, ok, err := decodeGoalWorkerMemoryReceiptMaterial(raw)
	if err != nil || !ok || m.Reference.Digest != intent.ReferenceDigest || m.Reference.Lineage.CurrentSequenceDigest != intent.GoalSequenceDigest ||
		m.Reference.TargetPreparedRevision != intent.PreparedRevision || m.Reference.TargetTaskID != TaskID(snapshot.TaskID) ||
		m.Reference.TargetWorkflowID != snapshot.WorkflowID {
		return ErrStateCorrupt
	}
	return nil
}

// verifyGoalWorkerMemoryResumeBinding 仅在有真实创建意图的当前原 Worker Run 中
// 复核双锚，既不刷新活性/资格，也不重新读取记忆候选。
func verifyGoalWorkerMemoryResumeBinding(stateDir, hash string, snapshot *workflow.Snapshot, first domain.Event, link workflowRunLink) error {
	if link.StepID != taskWorkerStepID {
		if link.GoalWorkerMemoryIntent != nil {
			return ErrStateCorrupt
		}
		return nil
	}
	if !sameGoalWorkerMemoryIntent(snapshot.GoalWorkerMemoryIntent, link.GoalWorkerMemoryIntent) {
		return ErrStateCorrupt
	}
	if link.GoalWorkerMemoryIntent == nil {
		return nil
	}
	attempts := snapshot.Attempts[taskWorkerStepID]
	if first.Type != domain.EventRunCreated || first.WorkspaceHash != hash || len(attempts) != 1 || attempts[0].RunID != first.RunID || attempts[0].CreationEventID != first.EventID ||
		attempts[0].Terminal != nil || snapshot.StepRuns[taskWorkerStepID] != string(first.RunID) {
		return ErrStateCorrupt
	}
	return verifyGoalWorkerMemoryRecordedAttempt(stateDir, hash, snapshot, taskWorkerStepID, attempts[0], []domain.Event{first})
}

// restoreUnboundedGoalWorkerMemoryRun 只处理新双锚明确标记的零额度上限 Run。
// 普通旧 nil link 不进入该读取路径，故历史 detached 的既有兼容性不变。
func restoreUnboundedGoalWorkerMemoryRun(ctx context.Context, stateDir string, boot *Boot, first domain.Event, link workflowRunLink) error {
	if link.GoalWorkerMemoryIntent == nil || link.ManualSkillStartIntent != nil || link.ManualSkillReferenceStartIntent != nil || link.StepID != taskWorkerStepID || link.MaxModelRequests != 0 {
		return ErrStateCorrupt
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
		return ErrStateCorrupt
	}
	definition, err := verificationBoundDefinition(stateDir, boot.WorkspaceHash, snapshot)
	if err != nil {
		return err
	}
	if definition.MaxModelRequests != 0 {
		return ErrStateCorrupt
	}
	execution.definition = &definition
	if err := execution.requireActiveTaskWorkflow(ctx, snapshot); err != nil {
		return err
	}
	return verifyGoalWorkerMemoryResumeBinding(stateDir, boot.WorkspaceHash, snapshot, first, link)
}
