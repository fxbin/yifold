package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

// GoalDAGPersistedProgressItemV1 展示既有普通领取链及原子任务的冷观察。
// 未观察到领取不等于从未领取；不提供调度或容量释放依据。
type GoalDAGPersistedProgressItemV1 struct {
	TaskID           TaskID   `json:"task_id"`
	TaskRevision     uint64   `json:"task_revision"`
	GoalCriterionID  string   `json:"goal_criterion_id"`
	Status           string   `json:"status"`
	ClaimObservation string   `json:"claim_observation"`
	ClaimDigest      string   `json:"claim_digest,omitempty"`
	BlockedBy        []TaskID `json:"blocked_by"`
}

// GoalDAGPersistedProgressV1 是一次有界冷观察，不是跨库事务或调度许可。
type GoalDAGPersistedProgressV1 struct {
	GraphDigest         string                           `json:"graph_digest"`
	GrantDigest         string                           `json:"grant_digest"`
	ReviewOnly          bool                             `json:"review_only"`
	HistoryCompleteness string                           `json:"history_completeness"`
	Capacity            string                           `json:"capacity"`
	DispatchAuthorized  bool                             `json:"dispatch_authorized"`
	AllListedAccepted   bool                             `json:"all_listed_accepted"`
	Items               []GoalDAGPersistedProgressItemV1 `json:"items"`
}

type goalDAGPersistedProgressObservationV1 struct {
	item     GoalDAGPersistedProgressItemV1
	claimPin *goalSequenceFilePinV2
	root     *goalDAGRootPreparationV1
}

// ReadGoalDAGPersistedProgressV1 冷读原普通图及领取准备事实。expectedClaims 可
// 固定调用方已观察的领取摘要；缺失、漂移、未知后续阶段一律不给部分结果。
// 仅支持旧普通无绑定/未附着准备，不接入其他运行或授权路径。
func (service Service) ReadGoalDAGPersistedProgressV1(ctx context.Context, parentInput TaskScope, input GoalDAGPlanV1, graphDigest, grantDigest string, items []GoalDAGPreviewItemV1, expectedClaims map[TaskID]string) (GoalDAGPersistedProgressV1, error) {
	var zero GoalDAGPersistedProgressV1
	fail := func() (GoalDAGPersistedProgressV1, error) { return zero, ErrTaskConflict }
	if ctx == nil || ctx.Err() != nil || !validResidentDigest(graphDigest) || !validResidentDigest(grantDigest) {
		return fail()
	}
	plan, err := input.Normalize()
	if err != nil || len(items) != len(plan.Nodes) || len(expectedClaims) > len(plan.Nodes) {
		return fail()
	}
	if dg, e := plan.Digest(); e != nil || dg != graphDigest {
		return fail()
	}
	expectedClaims = maps.Clone(expectedClaims)
	byID := make(map[TaskID]GoalDAGPreviewItemV1, len(items))
	for _, item := range items {
		node, ok := goalDAGFindNodeV1(plan, item.TaskID)
		if !ok || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID {
			return fail()
		}
		if _, ok := byID[item.TaskID]; ok {
			return fail()
		}
		deps := slices.Clone(item.DependsOn)
		slices.Sort(deps)
		if !slices.Equal(deps, node.DependsOn) {
			return fail()
		}
		item.DependsOn = deps
		byID[item.TaskID] = item
	}
	for id, digest := range expectedClaims {
		node, ok := goalDAGFindNodeV1(plan, id)
		if !ok || len(node.DependsOn) != 0 || !validResidentDigest(digest) {
			return fail()
		}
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
	criteria := map[string]contract.AcceptanceCriterion{}
	for _, c := range acceptance.Criteria {
		if c.Required {
			criteria[c.ID] = c
		}
	}
	if len(criteria) != len(plan.Nodes) {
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
	grant, gpin, err := readGoalDAGGrantV1(base, plan, grantDigest)
	if err != nil {
		return fail()
	}
	parentCurrent := func() bool {
		if ctx.Err() != nil || !grant.active(time.Now().UTC()) || goalDAGControlBaseContainsV1(control, base, gpin) != nil || requireGoalDAGParentModeClearV1(ctx, parent, plan, base) != nil {
			return false
		}
		current, _, e := readGoalDAGGrantV1(base, plan, grantDigest)
		if _, e2 := service.recheckGoalDAGParentV1(ctx, parent, plan); e != nil || e2 != nil || current != grant {
			return false
		}
		return ctx.Err() == nil && grant.active(time.Now().UTC())
	}
	if !parentCurrent() {
		return fail()
	}
	scopes := make(map[TaskID]goalDAGObservedScopeV1, len(items))
	ordered := []goalDAGObservedScopeV1{parent}
	for _, node := range plan.Nodes {
		if criteria[node.GoalCriterionID].ID == "" {
			return fail()
		}
		child, e := goalDAGPreparationObserveChildV1(byID[node.TaskID].Scope, parent, node)
		if e != nil {
			return fail()
		}
		for _, prior := range ordered {
			if goalDAGDisjointV1(prior, child) != nil {
				return fail()
			}
		}
		ordered = append(ordered, child)
		scopes[node.TaskID] = child
	}
	observe := func(node GoalDAGNodeV1) (goalDAGPersistedProgressObservationV1, error) {
		var empty goalDAGPersistedProgressObservationV1
		child := scopes[node.TaskID]
		if ctx.Err() != nil || child.recheck() != nil {
			return empty, ErrTaskConflict
		}
		row := GoalDAGPersistedProgressItemV1{TaskID: node.TaskID, TaskRevision: node.Plan.TaskRevision, GoalCriterionID: node.GoalCriterionID, BlockedBy: append([]TaskID{}, node.DependsOn...)}
		name := goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, node.GoalCriterionID)
		_, e := base.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			if expectedClaims[node.TaskID] != "" || service.recheckGoalDAGClaimNodeV1(ctx, child, byID[node.TaskID], criteria[node.GoalCriterionID], node) != nil || goalDAGAbsentV1(base, name) != nil {
				return empty, ErrTaskConflict
			}
			row.Status = "admitted"
			row.ClaimObservation = "not_observed"
			return goalDAGPersistedProgressObservationV1{item: row}, nil
		}
		if e != nil || len(node.DependsOn) != 0 {
			return empty, ErrTaskConflict
		}
		claim, pin, e := readGoalDAGClaimV1(base, plan, grant, node)
		if e != nil || (expectedClaims[node.TaskID] != "" && expectedClaims[node.TaskID] != claim.ClaimDigest) || goalDAGControlBaseContainsV1(control, base, pin) != nil {
			return empty, ErrTaskConflict
		}
		current, e := service.readGoalDAGRootPreparationV1(ctx, parent.scope, plan, grantDigest, claim.ClaimDigest, byID[node.TaskID])
		if e != nil || !current.ClaimRecorded || !current.ParentCurrent || !current.ModeClear || !current.GrantActive ||
			current.ClaimDigest != claim.ClaimDigest || current.Task.ID != node.TaskID || current.Task.State != task.Active || current.Task.Completion != nil || child.recheck() != nil || goalDAGControlBaseContainsV1(control, base, pin) != nil {
			return empty, ErrTaskConflict
		}
		row.ClaimObservation = "recorded"
		row.ClaimDigest = claim.ClaimDigest
		row.TaskRevision = current.Task.Revision
		row.Status = "claimed_unknown"
		if current.Prepared {
			if current.Task.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || current.Task.WorkflowBinding == nil || current.Task.WorkflowBinding.Attached || row.TaskRevision != node.Plan.TaskRevision+1 {
				return empty, ErrTaskConflict
			}
			row.Status = "prepared_without_human_acceptance"
		} else if current.Task.SchemaVersion != task.SchemaVersion || current.Task.WorkflowBinding != nil || row.TaskRevision != node.Plan.TaskRevision {
			return empty, ErrTaskConflict
		}
		return goalDAGPersistedProgressObservationV1{item: row, claimPin: &pin, root: &current}, nil
	}
	first := make([]goalDAGPersistedProgressObservationV1, 0, len(items))
	for _, n := range plan.Nodes {
		o, e := observe(n)
		if e != nil {
			return fail()
		}
		first = append(first, o)
	}
	if !parentCurrent() {
		return fail()
	}
	out := GoalDAGPersistedProgressV1{GraphDigest: graphDigest, GrantDigest: grantDigest, ReviewOnly: true, HistoryCompleteness: "not_established", Capacity: "not_evaluated", Items: make([]GoalDAGPersistedProgressItemV1, 0, len(items))}
	for i, n := range plan.Nodes {
		a := first[i]
		b, e := observe(n)
		if e != nil || !reflect.DeepEqual(a.item, b.item) || !reflect.DeepEqual(a.root, b.root) || (a.claimPin == nil) != (b.claimPin == nil) {
			return fail()
		}
		if a.claimPin != nil && (!os.SameFile(a.claimPin.Info, b.claimPin.Info) || !bytes.Equal(a.claimPin.Raw, b.claimPin.Raw) || goalDAGControlBaseContainsV1(control, base, *a.claimPin) != nil) {
			return fail()
		}
		out.Items = append(out.Items, b.item)
	}
	for i, scope := range ordered {
		if scope.recheck() != nil {
			return fail()
		}
		for _, prior := range ordered[:i] {
			if goalDAGDisjointV1(prior, scope) != nil {
				return fail()
			}
		}
	}
	// 各记录都是冷观察；第二遍读取后仍重新确认原固定身份/存在性。
	for i, n := range plan.Nodes {
		if pin := first[i].claimPin; pin != nil {
			if goalDAGControlBaseContainsV1(control, base, *pin) != nil {
				return fail()
			}
		} else if goalDAGAbsentV1(base, goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, n.GoalCriterionID)) != nil {
			return fail()
		}
	}
	if !parentCurrent() {
		return fail()
	}
	return out, nil
}
