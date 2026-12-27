// [INPUT]: 独立选定的 Issue 五字段、任务和已保存计划审阅锚点。
// [OUTPUT]: 仅说明本地来源声明匹配、已过期或无法核实。
// [POS]: 不认证正文或历史，不存储、不执行，不授予审批或合并权限。

package app

import (
	"context"
	"errors"
	"math"

	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
)

// TaskIssuePlanAnchor 将操作者选定的来源与确切计划绑定，不能从本次观察回填。
type TaskIssuePlanAnchor struct {
	Plan   TaskPlanReviewAnchor `json:"plan"`
	Source TaskIssueSource      `json:"source"`
}

// TaskIssuePlanStatus 是只读观察的结论，不得作为执行条件。
type TaskIssuePlanStatus string

const (
	TaskIssuePlanMatched TaskIssuePlanStatus = "offline_source_matches_plan"
	TaskIssuePlanStale   TaskIssuePlanStatus = "stale"
	TaskIssuePlanBlocked TaskIssuePlanStatus = "blocked"
)

// CheckTaskIssuePlan 比对显式来源与本地任务和已审计划。计划摘要覆盖任务、
// 模板、声明来源及可选投影基线；匹配不证明 Issue 正文版本或审阅者身份。
func (Service) CheckTaskIssuePlan(ctx context.Context, scope TaskScope, id TaskID, anchor TaskIssuePlanAnchor) TaskIssuePlanStatus {
	plan, source := anchor.Plan, anchor.Source
	if ctx.Err() != nil || scope.Workspace == "" || scope.StateDir == "" || id == "" || !taskPlanDefinitionID(id).Valid() ||
		plan.TaskRevision == 0 || plan.TaskRevision > math.MaxInt64 || plan.DefinitionRevision == 0 || plan.DefinitionRevision > math.MaxInt64 ||
		!validIssueDigest(plan.Digest) || source.Validate() != nil {
		return TaskIssuePlanBlocked
	}
	digest, err := taskPlanIssueDigest(&source)
	if err != nil {
		return TaskIssuePlanBlocked
	}
	first, view, err := readIssuePlan(ctx, scope, id, plan)
	if err != nil {
		return issuePlanFailure(err)
	}
	if !validIssueDigest(first.IssueSourceDigest) || ctx.Err() != nil {
		return TaskIssuePlanBlocked
	}
	if !view.Definition.IssueSource.Equal(&source) || first.IssueSourceDigest != digest {
		return TaskIssuePlanStale
	}

	last, _, err := readIssuePlan(ctx, scope, id, plan)
	if err != nil {
		return issuePlanFailure(err)
	}
	if ctx.Err() != nil {
		return TaskIssuePlanBlocked
	}
	if last.Definition != first.Definition || last.IssueSourceDigest != digest {
		return TaskIssuePlanStale
	}
	return TaskIssuePlanMatched
}

// issuePlanFailure 仅将已确证的漂移区分为过期，不暴露内部错误或路径。
func issuePlanFailure(err error) TaskIssuePlanStatus {
	if errors.Is(err, ErrTaskConflict) || errors.Is(err, ErrConfigDrift) {
		return TaskIssuePlanStale
	}
	return TaskIssuePlanBlocked
}

// readIssuePlan 只读未分配任务和冷库中的最新模板。拒绝进入已绑定的 Workflow 或 Run 日志。
func readIssuePlan(ctx context.Context, scope TaskScope, id TaskID, plan TaskPlanReviewAnchor) (TaskPlanReadiness, TaskView, error) {
	var zero TaskPlanReadiness
	scope, hash, err := scope.resolve()
	if err != nil {
		return zero, TaskView{}, err
	}
	current, assignments, err := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), id)
	if err != nil {
		return zero, TaskView{}, err
	}
	if current.WorkspaceHash != hash {
		return zero, TaskView{}, ErrStateCorrupt
	}
	if current.Revision != plan.TaskRevision {
		return zero, TaskView{}, ErrTaskConflict
	}
	if current.Definition.IssueSource == nil || current.WorkflowBinding != nil || current.Completion != nil || len(assignments) != 0 {
		return zero, TaskView{}, ErrTaskTransition
	}
	ref, err := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(scope.StateDir, hash), hash, taskPlanDefinitionID(id))
	if err != nil {
		return zero, TaskView{}, err
	}
	saved, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
	if err != nil {
		return zero, TaskView{}, err
	}
	view := TaskView{Task: current}
	ready, err := compareSavedTaskPlan(ctx, scope, view, plan, saved, ref)
	if err != nil {
		return zero, TaskView{}, err
	}
	return ready, view, nil
}
