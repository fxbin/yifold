// [INPUT]: 读取任务修订、可选 Issue 来源、冻结验收条件、已确认进度、显式单次模型请求上限及 Studio 已观察的预算选择。
// [OUTPUT]: 生成只读计划，或显式保存经审阅的工作流定义。
// [POS]: 复用工作流定义验证和存储。不创建绑定、实例或 Run。

// 本文件提供离线任务计划及其审阅边界。
package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/fxbin/yifold/internal/app/delivery"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

// WorkerCapabilityProfileFileEditOnly 为显式计划入口公开只读文件探查与补丁的受限档位。
const WorkerCapabilityProfileFileEditOnly = workflow.CapabilityProfileFileEditOnly

// MaxApprovalWaitSeconds 是可显式审阅的单 Run 审批等待累计上限（秒）；仅 Worker 和固定 Program 分别使用。
const MaxApprovalWaitSeconds = workflow.MaxApprovalWaitSeconds

// TaskStageModelBudgetsV1 是显式审阅 Worker 与独立 Reviewer 的不可互借请求分区。
type TaskStageModelBudgetsV1 = workflow.TaskStageModelBudgetsV1

// TaskPlan 是供用户审阅的标准化模板。摘要绑定工作区、任务及模板版本。
type TaskPlan struct {
	TaskID                     TaskID             `json:"task_id"`
	TaskRevision               uint64             `json:"task_revision"`
	ExpectedDefinitionRevision uint64             `json:"expected_definition_revision"`
	IssueSource                *TaskIssueSource   `json:"issue_source,omitempty"`
	Acceptance                 []string           `json:"acceptance"`
	Definition                 WorkflowDefinition `json:"definition"`
	Digest                     string             `json:"digest"`
}

// PreviewTaskPlan 依据持久任务生成确定性建议。不会调用模型，不保存或启动执行。
func (service Service) PreviewTaskPlan(ctx context.Context, scope TaskScope, id TaskID, expected uint64) (TaskPlan, error) {
	return service.PreviewTaskPlanWithLimit(ctx, scope, id, expected, 0)
}

// PreviewTaskPlanWithLimit 将一次性请求上限纳入用户审阅的确切定义。零值保持旧计划字节不变。
func (service Service) PreviewTaskPlanWithLimit(ctx context.Context, scope TaskScope, id TaskID, expected, maxRequests uint64) (TaskPlan, error) {
	return service.PreviewTaskPlanWithWorkerProfile(ctx, scope, id, expected, maxRequests, "")
}

// PreviewTaskPlanWithWorkerProfile 冻结可选的 Worker 能力档位；空值沿用旧计划的字节合同。
func (service Service) PreviewTaskPlanWithWorkerProfile(ctx context.Context, scope TaskScope, id TaskID, expected, maxRequests uint64, profile string) (TaskPlan, error) {
	return service.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, id, expected, maxRequests, profile, 0)
}

// PreviewTaskPlanWithWorkerProfileAndApprovalWait 只生成绑定显式审批等待上限的有限任务提议。
func (service Service) PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx context.Context, scope TaskScope, id TaskID, expected, maxRequests uint64, profile string, approvalWaitSeconds uint64) (TaskPlan, error) {
	return service.previewTaskPlanWithStageModelBudgets(ctx, scope, id, expected, maxRequests, profile, approvalWaitSeconds, nil)
}

// PreviewTaskPlanWithStageModelBudgets 显式冻结普通四阶段任务不可互借的请求分区；只审阅不运行。
func (service Service) PreviewTaskPlanWithStageModelBudgets(ctx context.Context, scope TaskScope, id TaskID, expected, maxRequests uint64, profile string, approvalWaitSeconds uint64, budgets TaskStageModelBudgetsV1) (TaskPlan, error) {
	return service.previewTaskPlanWithStageModelBudgets(ctx, scope, id, expected, maxRequests, profile, approvalWaitSeconds, &budgets)
}

func (service Service) previewTaskPlanWithStageModelBudgets(ctx context.Context, scope TaskScope, id TaskID, expected, maxRequests uint64, profile string, approvalWaitSeconds uint64, budgets *TaskStageModelBudgetsV1) (TaskPlan, error) {
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return TaskPlan{}, err
	}
	if view.HasGoalDAGParentAuthorityV1() {
		return TaskPlan{}, ErrTaskTransition
	}
	if err := service.requirePreservedTaskPlanChoices(ctx, scope, id, expected, profile, approvalWaitSeconds, budgets); err != nil {
		return TaskPlan{}, err
	}
	return proposeTaskPlanWithStageModelBudgets(view, expected, maxRequests, profile, approvalWaitSeconds, budgets)
}

// SaveTaskPlan 保持旧 Studio 普通草案保存入口，但拒绝隐式覆盖已有本地有限预算。
func (service Service) SaveTaskPlan(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string) (WorkflowDefinition, error) {
	return service.SaveTaskPlanReview(ctx, scope, id, taskRevision, expected, digest, nil)
}

// SaveTaskPlanReview 在原工作区锁内重验 Studio 的原限额、选择及计划摘要，只保存新修订。
func (service Service) SaveTaskPlanReview(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, selection *TaskPlanBudgetSelection) (WorkflowDefinition, error) {
	return service.saveTaskPlanChecked(ctx, scope, id, taskRevision, expected, digest, 0, "", &taskPlanReviewSaveGuard{selection: selection}, nil)
}

// taskPlanReviewSaveGuard 区分 Studio 的预算审阅路径与既有 CLI 显式计划保存。
type taskPlanReviewSaveGuard struct {
	selection *TaskPlanBudgetSelection
}

// SaveTaskPlanWithLimit 在工作区锁内重建原计划，缺失或更改上限都会改变摘要并阻止保存。
func (service Service) SaveTaskPlanWithLimit(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64) (WorkflowDefinition, error) {
	return service.SaveTaskPlanWithWorkerProfile(ctx, scope, id, taskRevision, expected, digest, maxRequests, "")
}

// SaveTaskPlanWithWorkerProfile 要求保存方重述已审阅的 Worker 档位及请求上限。
func (service Service) SaveTaskPlanWithWorkerProfile(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64, profile string) (WorkflowDefinition, error) {
	return service.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, id, taskRevision, expected, digest, maxRequests, profile, 0)
}

// SaveTaskPlanWithWorkerProfileAndApprovalWait 保存前重述审阅中的独立审批等待上限，零值保留旧合同。
func (service Service) SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64, profile string, approvalWaitSeconds uint64) (WorkflowDefinition, error) {
	return service.saveTaskPlanCheckedWithStageModelBudgets(ctx, scope, id, taskRevision, expected, digest, maxRequests, "", profile, approvalWaitSeconds, nil, nil, nil)
}

// SaveTaskPlanWithStageModelBudgets 保存前重述已审阅的 Worker 与 Review 分区。
func (service Service) SaveTaskPlanWithStageModelBudgets(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64, profile string, approvalWaitSeconds uint64, budgets TaskStageModelBudgetsV1) (WorkflowDefinition, error) {
	return service.saveTaskPlanCheckedWithStageModelBudgets(ctx, scope, id, taskRevision, expected, digest, maxRequests, "", profile, approvalWaitSeconds, &budgets, nil, nil)
}

// saveTaskPlan 在同一工作区锁内重建审阅范围和计划，随后精确持久化。
func (service Service) saveTaskPlan(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64, base string) (WorkflowDefinition, error) {
	return service.saveTaskPlanChecked(ctx, scope, id, taskRevision, expected, digest, maxRequests, base, nil, nil)
}

// saveTaskPlanChecked 在同一锁内应用可选的 Studio 预算护栏，随后复用原摘要与定义追加校验。
func (service Service) saveTaskPlanChecked(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64, base string, guard *taskPlanReviewSaveGuard, check func(TaskScope, string) (TaskView, error)) (WorkflowDefinition, error) {
	return service.saveTaskPlanCheckedWithStageModelBudgets(ctx, scope, id, taskRevision, expected, digest, maxRequests, base, "", 0, nil, guard, check)
}

func (service Service) saveTaskPlanCheckedWithStageModelBudgets(ctx context.Context, scope TaskScope, id TaskID, taskRevision, expected uint64, digest string, maxRequests uint64, base, profile string, approvalWaitSeconds uint64, budgets *TaskStageModelBudgetsV1, guard *taskPlanReviewSaveGuard, check func(TaskScope, string) (TaskView, error)) (WorkflowDefinition, error) {
	if (profile != "" || approvalWaitSeconds != 0 || budgets != nil) && (base != "" || guard != nil || check != nil) {
		return WorkflowDefinition{}, fmt.Errorf("%w: worker capability profile requires the explicit ordinary task plan entry point", ErrTaskTransition)
	}
	if err := rejectResidentMiniMaxReservedMutationV1(scope.StateDir); err != nil {
		return WorkflowDefinition{}, err
	}
	if taskRevision == 0 || digest == "" {
		return WorkflowDefinition{}, errors.New("task plan save requires a reviewed task revision and plan digest")
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return WorkflowDefinition{}, err
	}
	lock, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	defer lock.Release()
	if err := rejectResidentMiniMaxReservedMutationV1(scope.StateDir); err != nil {
		return WorkflowDefinition{}, err
	}
	var view TaskView
	if check == nil {
		view, err = service.GetTask(ctx, scope, id)
	} else {
		view, err = check(scope, hash)
	}
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if view.HasGoalDAGParentAuthorityV1() {
		return WorkflowDefinition{}, ErrTaskTransition
	}
	if view.Revision != taskRevision {
		return WorkflowDefinition{}, fmt.Errorf("%w: preview the current task plan before saving", ErrTaskConflict)
	}
	// 检查与修订追加共用工作区锁，不允许旧保存入口遗漏已冻结的档位。
	if err := service.requirePreservedTaskPlanChoices(ctx, scope, id, expected, profile, approvalWaitSeconds, budgets); err != nil {
		return WorkflowDefinition{}, err
	}
	if guard != nil {
		budget, latest, err := service.taskPlanReviewBudget(ctx, scope, view, guard.selection)
		if err != nil {
			return WorkflowDefinition{}, err
		}
		if latest != expected || budget.Editable && guard.selection == nil {
			return WorkflowDefinition{}, fmt.Errorf("%w: review the current definition and explicitly preserve or change its frozen request limit", ErrTaskConflict)
		}
		// 非本地计划不接新增预算选择，保留原保存入口的合同。
		maxRequests = budget.ProposedMaxModelRequests
	}
	plan, err := observeTaskPlanWithStageModelBudgets(ctx, scope, view, expected, maxRequests, base, profile, approvalWaitSeconds, budgets)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if plan.Digest != digest {
		return WorkflowDefinition{}, fmt.Errorf("%w: plan digest does not match the reviewed plan", ErrTaskConflict)
	}
	d := plan.Definition
	if d.MaxModelRequests != 0 || d.IssueSourceDigest != "" || d.ProjectedBaseline != nil {
		return persistWorkflowDefinition(ctx, WorkflowScope(scope), d)
	}
	return service.saveWorkflowDefinition(ctx, WorkflowScope(scope), WorkflowDefinitionDraft{
		ID: d.ID, Name: d.Name, Nodes: d.Nodes, Verification: d.Verification,
	}, expected)
}

// requirePreservedTaskPlanChoices 避免遗漏已冻结的档位或独立审批等待上限，也在保存锁内阻止降级。
func (service Service) requirePreservedTaskPlanChoices(ctx context.Context, scope TaskScope, id TaskID, expected uint64, profile string, approvalWaitSeconds uint64, budgets *TaskStageModelBudgetsV1) error {
	// 首次保存的 expected=0 由存储 CAS 拒绝已存在定义。
	if expected == 0 {
		return nil
	}
	prior, _, err := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(id), 0)
	if errors.Is(err, ErrWorkflowDefinitionNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if priorProfile := workerCapabilityProfile(prior); priorProfile != "" && priorProfile != profile {
		return fmt.Errorf("%w: explicitly preserve the frozen worker capability profile", ErrTaskConflict)
	}
	if prior.ApprovalWaitSeconds != 0 && approvalWaitSeconds == 0 {
		return fmt.Errorf("%w: explicitly preserve or re-review the frozen approval wait limit", ErrTaskConflict)
	}
	if prior.StageModelBudgets != nil && budgets == nil {
		return fmt.Errorf("%w: explicitly preserve or re-review the frozen stage model budgets", ErrTaskConflict)
	}
	return nil
}

// taskPlanDefinitionPrefix 保留显式审阅计划的定义命名空间。
const taskPlanDefinitionPrefix = taskWorkflowDefinitionPrefix + "plan_"

// taskPlanDefinitionID 返回持久任务独占的计划定义标识。
func taskPlanDefinitionID(id TaskID) WorkflowDefinitionID {
	return WorkflowDefinitionID(taskPlanDefinitionPrefix + string(id))
}

// isTaskPlanDefinition 识别当前计划和早期草稿生成的精确 Task ID 形状。
func isTaskPlanDefinition(id WorkflowDefinitionID) bool {
	value := string(id)
	if strings.HasPrefix(value, taskPlanDefinitionPrefix) || workflow.IsTaskParallelPlanDefinition(id) {
		return true
	}
	legacy, ok := strings.CutPrefix(value, "plan-task_")
	if !ok {
		return false
	}
	stamp, nonce, ok := strings.Cut(legacy, "_")
	if !ok {
		return false
	}
	unixNano, stampErr := strconv.ParseInt(stamp, 10, 64)
	entropy, nonceErr := base64.RawURLEncoding.Strict().DecodeString(nonce)
	return stampErr == nil && unixNano > 0 && nonceErr == nil && len(entropy) == 16
}

// proposeTaskPlan 使用现有线性工作流合同构造可审阅的模板，没有外部副作用。
func proposeTaskPlan(view TaskView, expected uint64) (TaskPlan, error) {
	return proposeTaskPlanWithLimit(view, expected, 0)
}

// proposeTaskPlanWithLimit 仅允许带结构化验收的四阶段计划选择 Worker 与审查共用的上限。
func proposeTaskPlanWithLimit(view TaskView, expected, maxRequests uint64) (TaskPlan, error) {
	return proposeTaskPlanWithWorkerProfile(view, expected, maxRequests, "")
}

// workerCapabilityProfile 仅从已核验定义的首节点读取冻结档位。
func workerCapabilityProfile(definition WorkflowDefinition) string {
	if len(definition.Nodes) == 0 {
		return ""
	}
	return definition.Nodes[0].CapabilityProfile
}

func proposeTaskPlanWithWorkerProfile(view TaskView, expected, maxRequests uint64, profile string) (TaskPlan, error) {
	return proposeTaskPlanWithWorkerProfileAndApprovalWait(view, expected, maxRequests, profile, 0)
}

func proposeTaskPlanWithWorkerProfileAndApprovalWait(view TaskView, expected, maxRequests uint64, profile string, approvalWaitSeconds uint64) (TaskPlan, error) {
	return proposeTaskPlanWithStageModelBudgets(view, expected, maxRequests, profile, approvalWaitSeconds, nil)
}

func proposeTaskPlanWithStageModelBudgets(view TaskView, expected, maxRequests uint64, profile string, approvalWaitSeconds uint64, budgets *TaskStageModelBudgetsV1) (TaskPlan, error) {
	if view.HasGoalDAGParentAuthorityV1() {
		return TaskPlan{}, ErrTaskTransition
	}
	if budgets != nil {
		total, err := budgets.TotalModelRequests()
		if err != nil || total != maxRequests || profile != workflow.CapabilityProfileFileEditOnly {
			return TaskPlan{}, fmt.Errorf("%w: stage model budgets require a bounded file-edit-only task plan and exact positive Worker/Review sum", ErrTaskTransition)
		}
	}
	if approvalWaitSeconds > MaxApprovalWaitSeconds || (approvalWaitSeconds != 0 && profile != workflow.CapabilityProfileFileEditOnly) {
		return TaskPlan{}, fmt.Errorf("%w: approval wait requires a bounded file-edit-only task plan", ErrTaskTransition)
	}
	if profile != "" && (profile != workflow.CapabilityProfileFileEditOnly || maxRequests == 0 || view.Definition.IssueSource != nil) {
		return TaskPlan{}, fmt.Errorf("%w: worker capability profile requires a bounded ordinary local reviewed plan", ErrTaskTransition)
	}
	if view.State != task.Active || view.WorkflowBinding != nil || len(view.Assignments) != 0 {
		return TaskPlan{}, fmt.Errorf("%w: planning requires an active task without a run or workflow binding", ErrTaskTransition)
	}
	if expected >= math.MaxInt64 {
		return TaskPlan{}, errors.New("invalid expected workflow definition revision")
	}
	acceptance, structured, err := view.Definition.Contract()
	if err != nil {
		return TaskPlan{}, err
	}
	title := boundWorkflowOutput(strings.Join(strings.Fields(view.Definition.Goal), " "), taskWorkflowTitleBytes)
	draft := WorkflowDefinitionDraft{
		ID: taskPlanDefinitionID(view.ID), Name: title,
		Nodes: []WorkflowNode{{ID: taskWorkerStepID, Kind: workflow.StepKindExecute, Prompt: view.Prompt(), MaxAttempts: 1}},
	}
	if structured {
		draft.Verification = &acceptance
		draft.Nodes = append(draft.Nodes,
			WorkflowNode{ID: taskProgramStepID, Kind: workflow.StepKindVerify, Inputs: []string{taskWorkerStepID}, MaxAttempts: 1},
			WorkflowNode{ID: taskReviewStepID, Kind: workflow.StepKindReview, MaxAttempts: 1})
	}
	// 无结构化检查的旧任务仅提出人工验收，不能声称已绑定程序验证。
	draft.Nodes = append(draft.Nodes, WorkflowNode{ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1})
	definition, err := workflow.NewDefinition(view.WorkspaceHash, draft, expected+1)
	if err != nil {
		return TaskPlan{}, err
	}
	definition.IssueSourceDigest, err = taskPlanIssueDigest(view.Definition.IssueSource)
	if err != nil {
		return TaskPlan{}, err
	}
	if maxRequests != 0 {
		// 先沿用旧构造器规范化与复制，再绑定档位与上限，一并重验完整定义及任务合同。
		definition.MaxModelRequests = maxRequests
		definition.Nodes[0].CapabilityProfile = profile
		definition.ApprovalWaitSeconds = approvalWaitSeconds
		if budgets != nil {
			frozen := *budgets
			definition.StageModelBudgets = &frozen
		}
		if err := validateReviewedTaskExecutionDefinition(view.Task, definition); err != nil {
			return TaskPlan{}, err
		}
	}
	return reviewedTaskPlan(view.Task, view.Revision, definition)
}

// taskPlanIssueDigest 与交付复核使用同一冻结来源编码。
func taskPlanIssueDigest(source *TaskIssueSource) (string, error) {
	return delivery.IssueDigest(source)
}

// validateTaskPlanIssueSource 拒绝在旧定义上追认来源，也不允许丢弃已冻结的来源。
func validateTaskPlanIssueSource(current task.Task, definition WorkflowDefinition) error {
	digest, err := taskPlanIssueDigest(current.Definition.IssueSource)
	if err != nil || digest != definition.IssueSourceDigest {
		return fmt.Errorf("%w: reviewed task issue source mismatch", ErrTaskConflict)
	}
	return nil
}

// reviewedTaskPlan 使用冻结定义中的原始提示，不把后续的进度更新算进授权时的摘要。
func reviewedTaskPlan(current task.Task, revision uint64, definition WorkflowDefinition) (TaskPlan, error) {
	if current.HasGoalDAGParentAuthorityV1() {
		return TaskPlan{}, ErrTaskTransition
	}
	if err := validateTaskPlanIssueSource(current, definition); err != nil {
		return TaskPlan{}, err
	}
	plan := TaskPlan{
		IssueSource: current.Definition.IssueSource.Clone(),
		TaskID:      current.ID, TaskRevision: revision, ExpectedDefinitionRevision: definition.Revision - 1,
		Acceptance: slices.Clone(current.Definition.Acceptance), Definition: definition,
	}
	body, err := json.Marshal(plan)
	if err != nil {
		return TaskPlan{}, err
	}
	if definition.SchemaVersion == workflow.TaskParallelDefinitionSchemaVersion {
		if err := definition.ValidateTaskParallelV2(); err != nil {
			return TaskPlan{}, err
		}
		body = append([]byte("yifold-task-plan-parallel-v2\x00"), body...)
	}
	plan.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	return plan, nil
}
