//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

// goalDAGDependencySelectionV1 只选择原直接前继根及其已记录的精确领取。
// 不接收调用方指定的“通过”状态或任意旧验收证明。
type goalDAGDependencySelectionV1 struct {
	Item        GoalDAGPreviewItemV1
	ClaimDigest string
}

type goalDAGDependencyBlockV1 struct {
	TaskID       TaskID `json:"task_id"`
	TaskRevision uint64 `json:"task_revision"`
	CriterionID  string `json:"criterion_id"`
	ClaimDigest  string `json:"claim_digest"`
	Status       string `json:"status"`
}

// goalDAGDependencyGateV1 是原图的只读阻断观察，不是领取、运行或容量释放。
// schema9 当前只有 prepared；没有完成/人工验收路径，故没有可签发的依赖证明。
type goalDAGDependencyGateV1 struct {
	GraphDigest string                     `json:"graph_digest"`
	GrantDigest string                     `json:"grant_digest"`
	Target      TaskID                     `json:"target"`
	ReviewOnly  bool                       `json:"review_only"`
	Ready       bool                       `json:"ready"`
	Blocked     []goalDAGDependencyBlockV1 `json:"blocked"`
}

// readGoalDAGDependencyGateV1 重新观察原父、授权、目标原审阅计划及直接前继。
// B132 只支持已记录原根的 prepared/claimed-unknown，其他未核验状态失败关闭：
// 旧普通 Task 的历史验收绝不能被套到专属 schema9 图上，即使标准或任务名称相同。
func (service Service) readGoalDAGDependencyGateV1(ctx context.Context, parentInput TaskScope, input GoalDAGPlanV1, grantDigest string, targetItem GoalDAGPreviewItemV1, selections []goalDAGDependencySelectionV1) (goalDAGDependencyGateV1, error) {
	var zero goalDAGDependencyGateV1
	fail := func() (goalDAGDependencyGateV1, error) { return zero, ErrTaskConflict }
	if ctx == nil || ctx.Err() != nil || !validResidentDigest(grantDigest) {
		return fail()
	}
	plan, err := input.Normalize()
	if err != nil {
		return fail()
	}
	target, ok := goalDAGFindNodeV1(plan, targetItem.TaskID)
	if !ok || len(target.DependsOn) == 0 || len(selections) != len(target.DependsOn) {
		return fail()
	}
	gd, err := plan.Digest()
	if err != nil {
		return fail()
	}
	parent, err := observeGoalDAGScopeV1(parentInput)
	if err != nil || parent.pinDatabases(false) != nil {
		return fail()
	}
	parentView, err := service.recheckGoalDAGParentV1(ctx, parent, plan)
	if err != nil {
		return fail()
	}
	acceptance, structured, err := parentView.Definition.Contract()
	if err != nil || !structured {
		return fail()
	}
	var criterion contract.AcceptanceCriterion
	for _, c := range acceptance.Criteria {
		if c.ID == target.GoalCriterionID && c.Required {
			criterion = c
		}
	}
	if criterion.ID == "" {
		return fail()
	}
	child, err := goalDAGPreparationObserveChildV1(targetItem.Scope, parent, target)
	if err != nil || service.recheckGoalDAGClaimNodeV1(ctx, child, targetItem, criterion, target) != nil {
		return fail()
	}
	_, control, physical, err := goalContinuationScopeV1(parent.scope)
	if err != nil || physical != parent.physical {
		return fail()
	}
	base, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return fail()
	}
	defer base.Close()
	grant, grantPin, err := readGoalDAGGrantV1(base, plan, grantDigest)
	if err != nil || !grant.active(time.Now().UTC()) || goalDAGControlBaseContainsV1(control, base, grantPin) != nil {
		return fail()
	}
	targetClaim := goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, target.GoalCriterionID)
	if goalDAGAbsentV1(base, targetClaim) != nil {
		return fail()
	}
	// 选择必须与原直接依赖集合一一对应。不能用其他分支的已验收或任意根充数。
	byID := map[TaskID]goalDAGDependencySelectionV1{}
	for _, selection := range selections {
		if selection.Item.TaskID == "" || !validResidentDigest(selection.ClaimDigest) {
			return fail()
		}
		if _, ok := byID[selection.Item.TaskID]; ok {
			return fail()
		}
		byID[selection.Item.TaskID] = selection
	}
	type observed struct {
		selection goalDAGDependencySelectionV1
		result    goalDAGRootPreparationV1
		scope     goalDAGObservedScopeV1
	}
	var original []observed
	out := goalDAGDependencyGateV1{GraphDigest: gd, GrantDigest: grantDigest, Target: target.TaskID, ReviewOnly: true, Ready: false, Blocked: []goalDAGDependencyBlockV1{}}
	for _, id := range target.DependsOn {
		selection, found := byID[id]
		predecessor, exists := goalDAGFindNodeV1(plan, id)
		if !found || !exists || len(predecessor.DependsOn) != 0 {
			return fail()
		}
		scope, err := goalDAGPreparationObserveChildV1(selection.Item.Scope, parent, predecessor)
		if err != nil || goalDAGDisjointV1(child, scope) != nil {
			return fail()
		}
		for _, p := range original {
			if goalDAGDisjointV1(p.scope, scope) != nil {
				return fail()
			}
		}
		prior, err := service.readGoalDAGRootPreparationV1(ctx, parent.scope, plan, grantDigest, selection.ClaimDigest, selection.Item)
		if err != nil || !prior.ClaimRecorded || !prior.ParentCurrent || !prior.GrantActive || prior.ClaimDigest != selection.ClaimDigest || prior.Task.ID != id || prior.Task.State != task.Active || prior.Task.Completion != nil {
			return fail()
		}
		status := "claimed_unknown"
		if prior.Prepared {
			if prior.Task.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || prior.Task.WorkflowBinding == nil || prior.Task.WorkflowBinding.Attached || prior.Task.Revision != predecessor.Plan.TaskRevision+1 {
				return fail()
			}
			status = "prepared_without_human_acceptance"
		}
		out.Blocked = append(out.Blocked, goalDAGDependencyBlockV1{TaskID: id, TaskRevision: prior.Task.Revision, CriterionID: predecessor.ChildCriterionID, ClaimDigest: selection.ClaimDigest, Status: status})
		original = append(original, observed{selection, prior, scope})
	}
	// 第二次冷读保证同一父/子当前观察。没有跨库事务或执行权的声明。
	for _, p := range original {
		again, err := service.readGoalDAGRootPreparationV1(ctx, parent.scope, plan, grantDigest, p.selection.ClaimDigest, p.selection.Item)
		if err != nil || !reflect.DeepEqual(again, p.result) || p.scope.recheck() != nil {
			return fail()
		}
	}
	if _, err := service.recheckGoalDAGParentV1(ctx, parent, plan); err != nil {
		return fail()
	}
	if err := service.recheckGoalDAGClaimNodeV1(ctx, child, targetItem, criterion, target); err != nil {
		return fail()
	}
	current, pin, err := readGoalDAGGrantV1(base, plan, grantDigest)
	if err != nil || current != grant || !current.active(time.Now().UTC()) || !os.SameFile(pin.Info, grantPin.Info) || !bytes.Equal(pin.Raw, grantPin.Raw) || goalDAGControlBaseContainsV1(control, base, grantPin) != nil || goalDAGAbsentV1(base, targetClaim) != nil || ctx.Err() != nil {
		return fail()
	}
	return out, nil
}
