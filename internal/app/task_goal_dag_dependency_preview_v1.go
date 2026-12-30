package app

import (
	"context"
	"slices"

	goalplan "github.com/fxbin/yifold/internal/app/internal/goal"
)

// GoalDAGDependencyPreviewV1 只展示初始复核图的控制依赖，不是当前容量、运行或验收证明。
type GoalDAGDependencyPreviewV1 struct {
	ReviewOnly         bool                       `json:"review_only"`
	Basis              string                     `json:"basis"`
	ReadinessScope     string                     `json:"readiness_scope"`
	Capacity           string                     `json:"capacity"`
	DispatchAuthorized bool                       `json:"dispatch_authorized"`
	Preview            GoalDAGPreviewV1           `json:"preview"`
	Progress           goalplan.GoalDAGProgressV1 `json:"progress"`
}

// PreviewGoalDAGDependencyProgressV1 仅从本次成功的原始冷审阅派生初始依赖视图。
// 不接收调用者声明的状态、验收证明或已序列化的旧预览来代替当前任务证据。
func (service Service) PreviewGoalDAGDependencyProgressV1(ctx context.Context, parentScope TaskScope, goalID TaskID, revision uint64, items []GoalDAGPreviewItemV1, maxParallel int) (GoalDAGDependencyPreviewV1, error) {
	var zero GoalDAGDependencyPreviewV1
	if ctx == nil {
		return zero, ErrTaskConflict
	}
	review, err := service.PreviewGoalDAGV1(ctx, parentScope, goalID, revision, items, maxParallel)
	if err != nil {
		return zero, err
	}
	plan, err := review.Plan.Normalize()
	if err != nil {
		return zero, err
	}
	digest, err := plan.Digest()
	if err != nil || !review.ReviewOnly || digest != review.Digest || len(plan.Nodes) != len(items) {
		return zero, ErrTaskConflict
	}
	observations := make([]goalplan.GoalDAGObservationV1, 0, len(plan.Nodes))
	for _, node := range plan.Nodes {
		nd, e := node.Digest()
		if e != nil {
			return zero, e
		}
		// 原冷审阅已确认未绑定 Task、计划锚点、配置和物理范围；admitted 只表达这种静态审阅。
		observations = append(observations, goalplan.GoalDAGObservationV1{
			TaskID: node.TaskID, GraphDigest: digest, NodeDigest: nd, Status: goalplan.GoalDAGObservedAdmitted,
		})
	}
	progress, err := goalplan.ProjectGoalDAGV1(plan, observations)
	if err != nil {
		return zero, err
	}
	if !progress.ReviewOnly || progress.GraphDigest != digest || progress.MaxParallel != plan.MaxParallel ||
		progress.AllListedAccepted || len(progress.Items) != len(plan.Nodes) {
		return zero, ErrTaskConflict
	}
	for i, item := range progress.Items {
		node := plan.Nodes[i]
		expected := goalplan.GoalDAGReady
		if len(node.DependsOn) != 0 {
			expected = goalplan.GoalDAGDependencyBlocked
		}
		if item.TaskID != node.TaskID || item.GoalCriterionID != node.GoalCriterionID ||
			item.ObservedStatus != goalplan.GoalDAGObservedAdmitted || item.Status != expected ||
			!slices.Equal(item.BlockedBy, node.DependsOn) {
			return zero, ErrTaskConflict
		}
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	return GoalDAGDependencyPreviewV1{
		ReviewOnly: true, Basis: "initial_verified_unbound_graph", ReadinessScope: "dependency_only",
		Capacity: "not_evaluated", DispatchAuthorized: false, Preview: review, Progress: progress,
	}, nil
}
