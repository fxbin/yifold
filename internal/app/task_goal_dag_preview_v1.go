package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	goalplan "github.com/fxbin/yifold/internal/app/internal/goal"
	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

// GoalDAGPlanV1 是只读审阅所固定的完整原任务图。
type GoalDAGPlanV1 = goalplan.GoalDAGPlanV1

// GoalDAGNodeV1 是原子任务、现行计划及验收依赖的不可替代引用。
type GoalDAGNodeV1 = goalplan.GoalDAGNodeV1

// GoalDAGPreviewItemV1 仅在本次调用选择原子任务；实际目录不进入计划。
type GoalDAGPreviewItemV1 struct {
	Scope           TaskScope
	TaskID          TaskID
	GoalCriterionID string
	Plan            TaskPlanReviewAnchor
	DependsOn       []TaskID
}

// GoalDAGPreviewV1 仅用于审阅，不是授权、领取或完成证据。
type GoalDAGPreviewV1 struct {
	Plan       GoalDAGPlanV1 `json:"plan"`
	Digest     string        `json:"digest"`
	ReviewOnly bool          `json:"review_only"`
}

// GoalDAGPreviewResourceErrorV1 只报告本次预览的清单序号及固定诊断。
// 原错误仍可用于既有错误分类，但不会进入面向操作者的文本。
type GoalDAGPreviewResourceErrorV1 struct {
	item, other int // 0 是父目标；other=-1 表示单范围检查。
	cause       error
}

func (e *GoalDAGPreviewResourceErrorV1) Error() string {
	label := func(index int) string {
		if index == 0 {
			return "parent"
		}
		return fmt.Sprintf("child %d", index)
	}
	if e.other >= 0 {
		return fmt.Sprintf("%s and %s resource scopes cannot be confirmed disjoint", label(e.other), label(e.item))
	}
	return label(e.item) + " resource scope unavailable or inconsistent"
}

func (e *GoalDAGPreviewResourceErrorV1) Unwrap() error { return e.cause }

func goalDAGPreviewResourceErrorV1(item, other int, cause error) error {
	return &GoalDAGPreviewResourceErrorV1{item: item, other: other, cause: cause}
}

type goalDAGObservedScopeV1 struct {
	scope                                        TaskScope
	roots                                        goalFanoutRoots
	hash, physical, stateHash, configFingerprint string
	databases                                    []string
	databaseFiles                                []os.FileInfo
}

func observeGoalDAGScopeV1(input TaskScope) (goalDAGObservedScopeV1, error) {
	scope, control, physical, err := goalContinuationScopeV1(input)
	if err != nil {
		return goalDAGObservedScopeV1{}, err
	}
	// 目录对象固定真实身份，额外逐级检查别名和交叠。
	roots := goalFanoutRoots{paths: [2]string{scope.Workspace, scope.StateDir}, files: [2]os.FileInfo{hostctrl.WorkspaceIdentity(control), hostctrl.StateIdentity(control)}}
	w := goalFanoutRoots{paths: [2]string{roots.paths[0], roots.paths[0]}, files: [2]os.FileInfo{roots.files[0], roots.files[0]}}
	s := goalFanoutRoots{paths: [2]string{roots.paths[1], roots.paths[1]}, files: [2]os.FileInfo{roots.files[1], roots.files[1]}}
	overlap, err := goalFanoutScopesConflict(w, s)
	if err != nil || overlap {
		return goalDAGObservedScopeV1{}, errors.Join(ErrTaskConflict, err)
	}
	_, hash, err := scope.resolve()
	if err != nil {
		return goalDAGObservedScopeV1{}, err
	}
	stateHash, err := canonicaljson.Fingerprint("yifold.goal-dag.state-root.v1", scope.StateDir)
	if err != nil {
		return goalDAGObservedScopeV1{}, err
	}
	return goalDAGObservedScopeV1{scope: scope, roots: roots, hash: hash, physical: physical, stateHash: stateHash, configFingerprint: scope.Config.Fingerprint()}, nil
}

// 固定已存在的原数据库文件；拒绝状态根下的链接别名或跨任务库复用。
func (observed *goalDAGObservedScopeV1) pinDatabases(child bool) error {
	paths := []string{observed.scope.databasePath(observed.hash)}
	if child {
		paths = append(paths, workflowDBPath(observed.scope.StateDir, observed.hash))
	}
	for _, path := range paths {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || resolved != path {
			return errors.Join(ErrTaskConflict, err)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return errors.Join(ErrTaskConflict, err)
		}
		for _, prior := range observed.databaseFiles {
			if os.SameFile(prior, info) {
				return ErrTaskConflict
			}
		}
		observed.databases = append(observed.databases, path)
		observed.databaseFiles = append(observed.databaseFiles, info)
	}
	if child {
		root := manifestArtifactRoot(observed.scope.StateDir, observed.hash)
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil || resolved != root {
			return errors.Join(ErrTaskConflict, err)
		}
	}
	return nil
}

func (observed goalDAGObservedScopeV1) recheck() error {
	if err := observed.roots.verified(observed.scope.Workspace, observed.scope.StateDir); err != nil {
		return err
	}
	now, err := observeGoalDAGScopeV1(observed.scope)
	if err != nil {
		return err
	}
	if err := now.pinDatabases(len(observed.databases) == 2); err != nil {
		return err
	}
	for i, info := range now.databaseFiles {
		if !os.SameFile(info, observed.databaseFiles[i]) {
			return ErrTaskConflict
		}
	}
	if now.hash != observed.hash || now.physical != observed.physical || now.stateHash != observed.stateHash || now.configFingerprint != observed.configFingerprint {
		return ErrTaskConflict
	}
	return nil
}

func goalDAGDisjointV1(left, right goalDAGObservedScopeV1) error {
	for _, a := range left.databaseFiles {
		for _, b := range right.databaseFiles {
			if os.SameFile(a, b) {
				return ErrTaskConflict
			}
		}
	}
	overlap, err := goalFanoutScopesConflict(left.roots, right.roots)
	if err != nil || overlap || left.hash == right.hash || left.stateHash == right.stateHash || left.physical == right.physical {
		return errors.Join(ErrTaskConflict, err)
	}
	return nil
}

func (service Service) goalDAGUnboundTaskV1(ctx context.Context, observed goalDAGObservedScopeV1, id TaskID, revision uint64) (TaskView, string, error) {
	if revision == 0 || !taskDeliverySelectionTaskID.MatchString(string(id)) {
		return TaskView{}, "", ErrTaskConflict
	}
	current, assignments, err := tasksqlite.ReadColdTask(ctx, observed.scope.databasePath(observed.hash), id)
	if err != nil {
		return TaskView{}, "", err
	}
	if len(assignments) != 0 {
		return TaskView{}, "", ErrTaskConflict
	}
	view := TaskView{Task: current}
	if view.SchemaVersion != task.SchemaVersion || view.Revision != revision || view.WorkspaceHash != observed.hash || view.State != task.Active || view.Definition.IssueSource != nil || view.WorkflowBinding != nil || view.Completion != nil || len(view.Assignments) != 0 || view.GoalAggregateAcceptance != nil || view.WorkerDecisionThroughReviewAcceptance != nil {
		return TaskView{}, "", ErrTaskConflict
	}
	digest, err := canonicaljson.Fingerprint("yifold.goal-dag.task.v1", view.Task)
	return view, digest, err
}

func (service Service) observeGoalDAGNodeV1(ctx context.Context, scope goalDAGObservedScopeV1, item GoalDAGPreviewItemV1, criterion contract.AcceptanceCriterion) (GoalDAGNodeV1, error) {
	view, digest, err := service.goalDAGUnboundTaskV1(ctx, scope, item.TaskID, item.Plan.TaskRevision)
	if err != nil {
		return GoalDAGNodeV1{}, err
	}
	childCriterion, err := goalDeferredChildCriterion(view, criterion)
	if err != nil {
		return GoalDAGNodeV1{}, err
	}
	// 通用运行准入使用 SQLite WAL 只读连接，仍可能产生边车。
	// 这里严格冷读相同原定义和原 Task，并复用同一组准入验证器；未来派发须在原锁内重新走正式准入。
	ref, err := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(scope.scope.StateDir, scope.hash), scope.hash, taskPlanDefinitionID(item.TaskID))
	if err != nil {
		return GoalDAGNodeV1{}, err
	}
	if err := ref.Validate(); err != nil {
		return GoalDAGNodeV1{}, err
	}
	digestHex := strings.TrimPrefix(ref.Artifact.SHA256, "sha256:")
	if !contract.ValidEvidenceDigest(ref.Artifact.SHA256) || len(digestHex) != 64 {
		return GoalDAGNodeV1{}, ErrTaskConflict
	}
	artifactPath := filepath.Join(manifestArtifactRoot(scope.scope.StateDir, scope.hash), "sha256", digestHex[:2], digestHex)
	resolved, err := filepath.EvalSymlinks(artifactPath)
	if err != nil || resolved != artifactPath {
		return GoalDAGNodeV1{}, errors.Join(ErrTaskConflict, err)
	}
	exact, err := readWorkflowDefinitionArtifact(scope.scope.StateDir, scope.hash, ref)
	if err != nil {
		return GoalDAGNodeV1{}, err
	}
	if exact.ProjectedBaseline != nil || exact.IssueSourceDigest != "" || exact.MaxModelRequests == 0 {
		return GoalDAGNodeV1{}, ErrTaskConflict
	}
	admission, err := compareSavedTaskPlan(ctx, scope.scope, view, item.Plan, exact, ref)
	if err != nil {
		return GoalDAGNodeV1{}, err
	}
	if err := validateReviewedTaskExecutionDefinition(view.Task, exact); err != nil {
		return GoalDAGNodeV1{}, err
	}
	if scope.scope.Config.Tools.DelegateAsync {
		return GoalDAGNodeV1{}, errTaskBudgetAsyncDelegation
	}
	if err := validateHookConfiguration(scope.scope.Config); err != nil {
		return GoalDAGNodeV1{}, err
	}
	if err := requireIsolatedVerificationState(scope.scope.Workspace, scope.scope.StateDir); err != nil {
		return GoalDAGNodeV1{}, err
	}
	if err := validateWorkflowRuntime(exact, scope.scope.Config); err != nil {
		return GoalDAGNodeV1{}, err
	}
	definition := goalplan.GoalDAGDefinitionRefV1{ID: string(ref.ID), Revision: ref.Revision, Artifact: ref.Artifact}
	return GoalDAGNodeV1{TaskID: item.TaskID, GoalCriterionID: criterion.ID, ChildCriterionID: childCriterion, Plan: item.Plan, Definition: definition, WorkspaceHash: scope.hash, PhysicalScopeDigest: scope.physical, StateScopeHash: scope.stateHash, ConfigFingerprint: scope.configFingerprint, TaskDigest: digest, MaxModelRequests: admission.MaxModelRequests, DependsOn: slices.Clone(item.DependsOn)}, nil
}

// PreviewGoalDAGV1 仅从显式原任务的当前计划构图；不发现、创建、绑定、调度或授予任何任务。
// 各节点只表达已验收的控制依赖，不代表代码、文件或制品已传递。
func (service Service) PreviewGoalDAGV1(ctx context.Context, parentScope TaskScope, goalID TaskID, revision uint64, items []GoalDAGPreviewItemV1, maxParallel int) (GoalDAGPreviewV1, error) {
	var zero GoalDAGPreviewV1
	if len(items) < 2 || len(items) > goalplan.GoalDAGMaxNodesV1 || maxParallel < 1 || maxParallel > goalplan.GoalDAGMaxParallelV1 || maxParallel > len(items) {
		return zero, ErrTaskConflict
	}
	// 捕获本次输入列表，依赖切片随后不再读调用者的原切片。
	items = slices.Clone(items)
	for i := range items {
		items[i].DependsOn = slices.Clone(items[i].DependsOn)
	}
	parent, err := observeGoalDAGScopeV1(parentScope)
	if err != nil {
		return zero, goalDAGPreviewResourceErrorV1(0, -1, err)
	}
	if err := parent.pinDatabases(false); err != nil {
		return zero, goalDAGPreviewResourceErrorV1(0, -1, err)
	}
	goal, goalDigest, err := service.goalDAGUnboundTaskV1(ctx, parent, goalID, revision)
	if err != nil {
		return zero, err
	}
	acceptance, structured, err := goal.Definition.Contract()
	if err != nil || !structured {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	criteria := make(map[string]contract.AcceptanceCriterion, len(acceptance.Criteria))
	for _, c := range acceptance.Criteria {
		if c.Required {
			criteria[c.ID] = c
		}
	}
	if len(criteria) != len(items) {
		return zero, ErrTaskConflict
	}
	plan := GoalDAGPlanV1{Version: 1, GoalID: goalID, GoalRevision: revision, ParentScopeDigest: parent.physical, ParentTaskDigest: goalDigest, AcceptanceDigest: acceptance.Digest, MaxParallel: maxParallel, Nodes: make([]GoalDAGNodeV1, 0, len(items))}
	scopes := []goalDAGObservedScopeV1{parent}
	selected := map[TaskID]bool{goalID: true}
	seenCriteria := make(map[string]bool, len(items))
	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		criterion, found := criteria[item.GoalCriterionID]
		if !found || seenCriteria[criterion.ID] || selected[item.TaskID] {
			return zero, ErrTaskConflict
		}
		childScope, err := observeGoalDAGScopeV1(item.Scope)
		if err != nil {
			return zero, goalDAGPreviewResourceErrorV1(i+1, -1, err)
		}
		if err := childScope.pinDatabases(true); err != nil {
			return zero, goalDAGPreviewResourceErrorV1(i+1, -1, err)
		}
		for j, prior := range scopes {
			if err := goalDAGDisjointV1(prior, childScope); err != nil {
				return zero, goalDAGPreviewResourceErrorV1(i+1, j, err)
			}
		}
		node, err := service.observeGoalDAGNodeV1(ctx, childScope, item, criterion)
		if err != nil {
			return zero, fmt.Errorf("goal DAG child %s: %w", item.TaskID, err)
		}
		if node.MaxModelRequests > taskDeliverySelectionMaxJSInteger-plan.TotalMaxModelRequests {
			return zero, ErrTaskConflict
		}
		plan.TotalMaxModelRequests += node.MaxModelRequests
		scopes = append(scopes, childScope)
		plan.Nodes = append(plan.Nodes, node)
		seenCriteria[criterion.ID], selected[item.TaskID] = true, true
	}
	normalized, err := plan.Normalize()
	if err != nil {
		return zero, err
	}
	// 冷读重验全部原任务、计划、配置和物理身份；仍是只读快照而非跨库事务或启动锁。
	for i, item := range items {
		observed := scopes[i+1]
		if err := observed.recheck(); err != nil {
			return zero, goalDAGPreviewResourceErrorV1(i+1, -1, err)
		}
		current, err := service.observeGoalDAGNodeV1(ctx, observed, item, criteria[item.GoalCriterionID])
		if err != nil {
			return zero, err
		}
		a, err := plan.Nodes[i].Digest()
		if err != nil {
			return zero, err
		}
		b, err := current.Digest()
		if err != nil || a != b {
			return zero, errors.Join(ErrTaskConflict, err)
		}
	}
	_, currentGoalDigest, err := service.goalDAGUnboundTaskV1(ctx, parent, goalID, revision)
	if err != nil || currentGoalDigest != goalDigest {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	for i, scope := range scopes {
		if err := scope.recheck(); err != nil {
			return zero, goalDAGPreviewResourceErrorV1(i, -1, err)
		}
		for j, prior := range scopes[:i] {
			if err := goalDAGDisjointV1(prior, scope); err != nil {
				return zero, goalDAGPreviewResourceErrorV1(i, j, err)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	digest, err := normalized.Digest()
	if err != nil {
		return zero, err
	}
	return GoalDAGPreviewV1{Plan: normalized, Digest: digest, ReviewOnly: true}, nil
}
