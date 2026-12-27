// [INPUT]: 当前已准备的普通 Goal 交接、明确选择的旧完整交接及一条历史标准。
// [OUTPUT]: 原首启不可变范围、可见的原标准及实际本机配置预算；确认后复用原首启。
// [POS]: 只读预览不产生领取或模型请求；确认不改变旧 Goal/Worker 审批、恢复、验收语义。

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

// GoalWorkerMemoryStartReview 只投影明确选择的一条历史标准和原冻结首启合同。
// MaxModelRequests 是跨原 Worker/独立审查的逻辑请求计数上限，而非物理 HTTP 数或实际费用。
type GoalWorkerMemoryStartReview struct {
	ReviewDigest            string                    `json:"review_digest"`
	ReviewOnly              bool                      `json:"review_only"`
	WorkspaceHash           string                    `json:"workspace_hash"`
	Reference               GoalWorkerMemoryReference `json:"reference"`
	MaterialSHA256          string                    `json:"material_sha256"`
	MaterialBytes           int64                     `json:"material_bytes"`
	Guidance                GoalMemoryGuidance        `json:"guidance"`
	MaxModelRequests        uint64                    `json:"max_model_requests"`
	ProviderOrigin          string                    `json:"provider_origin"`
	ProviderModel           string                    `json:"provider_model"`
	ProviderProtocol        string                    `json:"provider_protocol"`
	ProviderAdmission       string                    `json:"provider_admission"`
	ProviderAdmissionStatus string                    `json:"provider_admission_status"`
	MaxInputTokens          int                       `json:"max_input_tokens"`
	MaxOutputTokens         int                       `json:"max_output_tokens"`
	MaxWallTime             string                    `json:"max_wall_time"`
}

const goalWorkerMemoryStartMaxExactInteger uint64 = 1<<53 - 1

// ReviewPreparedGoalWorkerMemoryStart 只接受经过核验且尚未创建实例的普通有限额续批子任务。
// 不使用普通 StartPreparedTask，也不自动挑选其它候选或读取原模型消息。
func (service Service) ReviewPreparedGoalWorkerMemoryStart(ctx context.Context, input TaskScope, current, previous []byte, criterion string) (GoalWorkerMemoryStartReview, error) {
	return service.reviewPreparedGoalWorkerMemoryStart(ctx, input, current, previous, criterion, nil)
}

// capture 仅供同一次原生确认，把本机准入封印带入原首启的持锁重核。
func (service Service) reviewPreparedGoalWorkerMemoryStart(ctx context.Context, input TaskScope, current, previous []byte, criterion string, capture *goalWorkerMemoryStartAdmissionGuard) (GoalWorkerMemoryStartReview, error) {
	var zero GoalWorkerMemoryStartReview
	if ctx == nil || !contract.ValidAcceptanceIdentifier(criterion) || len(current) == 0 || len(previous) == 0 ||
		len(current) > GoalHandoffMaxBytes || len(previous) > GoalHandoffMaxBytes {
		return zero, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	current, previous = bytes.Clone(current), bytes.Clone(previous)
	if input.Config.Preset != config.PresetCoding || input.Config.Tools.DelegateAsync || len(input.Config.Hooks) != 0 {
		return zero, ErrTaskTransition
	}
	if err := config.Validate(input.Config); err != nil {
		return zero, err
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return zero, err
	}
	review, material, err := service.reviewPreparedGoalWorkerMemory(ctx, scope, current, previous, criterion, false, false)
	if err != nil {
		return zero, err
	}
	r := review.Reference
	m, ok, err := decodeGoalWorkerMemoryReceiptMaterial([]byte(material))
	if err != nil || !ok || m.Reference != r || m.Guidance.CriterionID != criterion ||
		review.MaterialSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(material))) ||
		len(material) == 0 || len(material) > goalWorkerMemoryMaxBytes {
		return zero, ErrStateCorrupt
	}
	anchor := PreparedTaskBindingAnchor{TaskID: r.TargetTaskID, TaskRevision: r.TargetPreparedRevision, WorkflowID: r.TargetWorkflowID, DefinitionRevision: r.TargetPlan.DefinitionRevision}
	binding, err := service.ReadPreparedTaskBinding(ctx, scope, anchor)
	if err != nil {
		return zero, err
	}
	if err := matchGoalWorkerMemoryPreparedBinding(binding, r); err != nil {
		return zero, err
	}
	target, err := service.GetTask(ctx, scope, r.TargetTaskID)
	if err != nil {
		return zero, err
	}
	b := target.WorkflowBinding
	if target.ID != r.TargetTaskID || target.Revision != r.TargetPreparedRevision || target.WorkspaceHash != hash ||
		b == nil || b.Attached || b.WorkflowID != string(r.TargetWorkflowID) || b.ConfigFingerprint != r.TargetConfigFingerprint ||
		b.DefinitionRevision != r.TargetPlan.DefinitionRevision || b.ReviewedPlanDigest != r.TargetPlan.Digest || b.DefinitionArtifact.SHA256 != r.TargetDefinitionSHA256 ||
		b.MaxModelRequests != binding.Facts.MaxModelRequests || target.Definition.AcceptanceDigest != r.TargetAcceptanceDigest {
		return zero, ErrTaskConflict
	}
	definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return zero, err
	}
	if definition.MaxModelRequests != binding.Facts.MaxModelRequests || validateDeliveryPlan(target.Task, &definition) != nil {
		return zero, ErrStateCorrupt
	}
	result := GoalWorkerMemoryStartReview{ReviewOnly: true, WorkspaceHash: hash, Reference: r, MaterialSHA256: review.MaterialSHA256,
		MaterialBytes: int64(len(material)), Guidance: m.Guidance, MaxModelRequests: binding.Facts.MaxModelRequests}
	// 原配置可导出单一明确 Provider 和本机准入事实；若 Worker 和独审实际配置异构，初版不猜测。
	seal, err := reviewGoalWorkerMemoryStartProvider(scope, hash, definition, &result)
	if err != nil {
		return zero, err
	}
	// 只读读取之间的任务/孤立创建漂移失败关闭；确认仍将再次完整重核。
	fresh, err := service.ReadPreparedTaskBinding(ctx, scope, anchor)
	if err != nil {
		return zero, err
	}
	if err := matchGoalWorkerMemoryPreparedBinding(fresh, r); err != nil {
		return zero, err
	}
	if fresh.Facts.MaxModelRequests != result.MaxModelRequests {
		return zero, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	result.ReviewDigest, err = goalWorkerMemoryStartReviewDigest(scope.StateDir, current, previous, result, seal)
	if err != nil {
		return zero, err
	}
	if capture != nil {
		*capture = goalWorkerMemoryStartAdmissionGuard{seal: seal, mode: result.ProviderAdmission, status: result.ProviderAdmissionStatus}
	}
	return result, nil
}

// matchGoalWorkerMemoryPreparedBinding 复用冻结计划核验，明确剔除已创建未挂接的未知窗口。
func matchGoalWorkerMemoryPreparedBinding(binding PreparedTaskBindingReview, r GoalWorkerMemoryReference) error {
	f := binding.Facts
	if binding.Status != "verified" || f == nil || f.InstanceObservation != "not_observed" || !f.ConfigMatches ||
		f.TaskID != r.TargetTaskID || f.TaskRevision != r.TargetPreparedRevision || f.WorkflowID != r.TargetWorkflowID ||
		f.DefinitionRevision != r.TargetPlan.DefinitionRevision || f.ReviewedTaskRevision != r.TargetPlan.TaskRevision ||
		f.ReviewedPlanDigest != r.TargetPlan.Digest || f.FrozenArtifactDigest != r.TargetDefinitionSHA256 ||
		f.MaxModelRequests == 0 || f.MaxModelRequests > goalWorkerMemoryStartMaxExactInteger {
		return ErrTaskConflict
	}
	return nil
}

// reviewGoalWorkerMemoryStartProvider 只读取当前已存模型配置及在档准入状态。
// 不读取密钥内容，不创建 Provider 客户端、网络请求或探测。
func reviewGoalWorkerMemoryStartProvider(scope TaskScope, hash string, definition WorkflowDefinition, out *GoalWorkerMemoryStartReview) (admissionCheckSeal, error) {
	var zero admissionCheckSeal
	if len(definition.Nodes) != 4 || definition.Nodes[0].ID != taskWorkerStepID || definition.Nodes[0].Kind != workflow.StepKindExecute ||
		definition.Nodes[2].ID != taskReviewStepID || definition.Nodes[2].Kind != workflow.StepKindReview || len(scope.Config.Hooks) != 0 || scope.Config.Tools.DelegateAsync {
		return zero, ErrTaskTransition
	}
	worker, err := workflowConfiguredNode(scope.Config, &definition, definition.Nodes[0])
	if err != nil {
		return zero, err
	}
	review, err := workflowConfiguredNode(scope.Config, &definition, definition.Nodes[2])
	if err != nil {
		return zero, err
	}
	_, workerProfile, err := admissionProfile(worker)
	if err != nil {
		return zero, err
	}
	_, reviewProfile, err := admissionProfile(review)
	if err != nil {
		return zero, err
	}
	if workerProfile != reviewProfile || worker.Provider.Model != review.Provider.Model || worker.Provider.Protocol != review.Provider.Protocol ||
		worker.Provider.BaseURL != review.Provider.BaseURL || worker.Provider.Admission != review.Provider.Admission ||
		worker.Budget.MaxInputTokens != review.Budget.MaxInputTokens || worker.Budget.MaxOutputTokens != review.Budget.MaxOutputTokens ||
		worker.Budget.MaxWallTime != review.Budget.MaxWallTime || worker.Budget.MaxInputTokens <= 0 || worker.Budget.MaxOutputTokens <= 0 ||
		uint64(worker.Budget.MaxInputTokens) > goalWorkerMemoryStartMaxExactInteger || uint64(worker.Budget.MaxOutputTokens) > goalWorkerMemoryStartMaxExactInteger {
		return zero, ErrTaskConflict
	}
	origin, err := assistantProbeOrigin(worker.Provider.BaseURL)
	if err != nil || !safeDiscoveryPlanLabel(worker.Provider.Model) || !safeDiscoveryPlanLabel(worker.Provider.Protocol) {
		return zero, ErrTaskConflict
	}
	wall, err := worker.WallTime()
	if err != nil || wall <= 0 {
		return zero, ErrTaskConflict
	}
	if worker.Provider.Admission != config.ProviderAdmissionOptional && worker.Provider.Admission != config.ProviderAdmissionRequired {
		return zero, ErrTaskConflict
	}
	status, seal, err := checkAdmissionGateSnapshot(scope.StateDir, hash, worker)
	admissionStatus := "admitted"
	if err != nil {
		if worker.Provider.Admission != config.ProviderAdmissionOptional || !errors.Is(err, provider.ErrNoAdmissionDecision) {
			return zero, err
		}
		admissionStatus = "not_admitted"
	} else if !status.Admitted {
		return zero, ErrTaskConflict
	}
	if seal.ProfileFingerprint != workerProfile {
		return zero, ErrStateCorrupt
	}
	out.ProviderOrigin, out.ProviderModel, out.ProviderProtocol = origin, worker.Provider.Model, worker.Provider.Protocol
	out.ProviderAdmission, out.ProviderAdmissionStatus = worker.Provider.Admission, admissionStatus
	out.MaxInputTokens, out.MaxOutputTokens, out.MaxWallTime = worker.Budget.MaxInputTokens, worker.Budget.MaxOutputTokens, wall.String()
	return seal, nil
}

// goalWorkerMemoryStartAdmissionGuard 只存在于本次确认的 Service 请求副本；
// 不保存凭据、启停令牌或在原任务之外投射新的 Provider 权限。
type goalWorkerMemoryStartAdmissionGuard struct {
	seal         admissionCheckSeal
	mode, status string
}

// verify 由原历史材料二次重核路径调用，覆盖挂接及 RunCreated 前既有工作区锁。
// 即便原optional没决定，后来另一个进程追加决定也不能静默采用不同的审阅事实。
func (guard *goalWorkerMemoryStartAdmissionGuard) verify(scope TaskScope, hash string, definition WorkflowDefinition) error {
	if guard == nil {
		return nil
	}
	var observed GoalWorkerMemoryStartReview
	seal, err := reviewGoalWorkerMemoryStartProvider(scope, hash, definition, &observed)
	if err != nil || seal != guard.seal || observed.ProviderAdmission != guard.mode || observed.ProviderAdmissionStatus != guard.status {
		return fmt.Errorf("%w: locally reviewed model admission changed", ErrTaskConflict)
	}
	return nil
}

// goalWorkerMemoryStartReviewDigest 绑定两份实际文件字节、规范状态根和完整可见审阅；
// 仅原材料的语义摘要不足以证明操作者仍选的是这两份原文件。
func goalWorkerMemoryStartReviewDigest(stateDir string, current, previous []byte, review GoalWorkerMemoryStartReview, seal admissionCheckSeal) (string, error) {
	review.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.task.goal-worker-memory-start-review.v1", struct {
		StateDir       string                      `json:"state_dir"`
		CurrentSHA256  string                      `json:"current_sha256"`
		PreviousSHA256 string                      `json:"previous_sha256"`
		Review         GoalWorkerMemoryStartReview `json:"review"`
		Admission      admissionCheckSeal          `json:"admission"`
	}{stateDir, fmt.Sprintf("sha256:%x", sha256.Sum256(current)), fmt.Sprintf("sha256:%x", sha256.Sum256(previous)), review, seal})
}

// StartPreparedGoalWorkerMemory 只在操作者确认同一审阅后委派既有 Goal 专用首启。
// 旧 App 会在真实挂接及首 Run 创建锁内再次核原历史选择，并持久冻结选择；不回退普通首启。
func (service Service) StartPreparedGoalWorkerMemory(ctx context.Context, input TaskScope, current, previous []byte, criterion, expectedReviewDigest string, onEvent EventSink) (TaskView, error) {
	if ctx == nil || !validIssueDigest(expectedReviewDigest) || !contract.ValidAcceptanceIdentifier(criterion) ||
		len(current) == 0 || len(previous) == 0 || len(current) > GoalHandoffMaxBytes || len(previous) > GoalHandoffMaxBytes {
		return TaskView{}, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return TaskView{}, err
	}
	current, previous = bytes.Clone(current), bytes.Clone(previous)
	scope, _, err := taskMemoryScope(input)
	if err != nil {
		return TaskView{}, err
	}
	var guard goalWorkerMemoryStartAdmissionGuard
	review, err := service.reviewPreparedGoalWorkerMemoryStart(ctx, scope, current, previous, criterion, &guard)
	if err != nil {
		return TaskView{}, err
	}
	if review.ReviewDigest != expectedReviewDigest {
		return TaskView{}, ErrTaskConflict
	}
	r := review.Reference
	// 与原公开 Goal memory首启共用同一实现；仅此显式原生审阅附有本机准入封印。
	return service.startGoalWorkerWithReference(ctx, scope, r.TargetTaskID, PreparedTaskFirstStartOptions{
		Revision: r.TargetPreparedRevision, WorkflowID: r.TargetWorkflowID, DefinitionRevision: r.TargetPlan.DefinitionRevision, OnEvent: onEvent,
	}, current, previous, r.Lineage.CurrentSequenceDigest, criterion, r.Digest, false, &guard)
}
