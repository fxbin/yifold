// [INPUT]: 原 Goal DAG、已持久批准 grant、原未启动子 Task 与已审阅计划。
// [OUTPUT]: 本次原领取→准备→附着→首 Worker 的实际观察，非工作流结算或任务验收。
// [POS]: 私有单次控制器；不公开/保存 live token，不恢复或重试任何历史意图。
package app

import (
	"context"
	"errors"
)

// A failed phase is HOLD: an absent observation is not proof that its write
// did not occur. In particular the durable claim can survive an error in its
// post-write checks. No phase or receipt here is a retry permit.
type goalDAGRootWorkerOutcomeV1 struct {
	Phase         string
	ClaimRecorded bool
	ClaimDigest   string
	Preparation   goalDAGRootPreparationV1
	Attachment    goalDAGRootAttachmentV1
	Worker        goalDAGFirstWorkerOutcomeV1
}

// Serial admission can be completed before independent attached workers
// execute concurrently. Only this invocation owns the returned live token.
func (service Service) admitGoalDAGRootFirstWorkerV1(ctx context.Context, parent TaskScope, plan GoalDAGPlanV1, grantDigest string, item GoalDAGPreviewItemV1) (out goalDAGRootWorkerOutcomeV1, live *goalDAGAttachTokenV1, err error) {
	out.Phase = "preflight_hold"
	if ctx == nil || ctx.Err() != nil || !validResidentDigest(grantDigest) {
		return out, nil, ErrTaskConflict
	}
	plan, err = plan.Normalize()
	if err != nil {
		return out, nil, err
	}
	node, found := goalDAGFindNodeV1(plan, item.TaskID)
	if !found || len(node.DependsOn) != 0 || len(item.DependsOn) != 0 || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID {
		return out, nil, ErrTaskConflict
	}
	out.Phase = "claim_hold"
	attempt, err := service.reserveGoalDAGRootWithWitnessV1(ctx, parent, plan, grantDigest, item)
	if err != nil {
		return out, nil, err
	}
	out.ClaimRecorded, out.ClaimDigest = true, attempt.Record.ClaimDigest
	out.Phase = "preparation_hold"
	out.Preparation, err = service.prepareGoalDAGRootFromLiveWitnessV1(ctx, parent, plan, item, attempt.Witness)
	if err != nil || !out.Preparation.Prepared {
		return out, nil, errors.Join(ErrTaskConflict, err)
	}
	out.Phase = "attachment_hold"
	token, err := newGoalDAGAttachTokenV1(out.Preparation.Task, attempt.Witness)
	if err != nil {
		return out, nil, err
	}
	out.Attachment, err = service.attachGoalDAGRootFromLiveTokenV1(ctx, parent, plan, item, token)
	if err != nil || !out.Attachment.Attached {
		return out, nil, errors.Join(ErrTaskConflict, err)
	}
	out.Phase = "attached"
	return out, token, nil
}

func (service Service) runGoalDAGRootFirstWorkerV1(ctx context.Context, parent TaskScope, plan GoalDAGPlanV1, grantDigest string, item GoalDAGPreviewItemV1, onEvent EventSink) (out goalDAGRootWorkerOutcomeV1, err error) {
	out, token, err := service.admitGoalDAGRootFirstWorkerV1(ctx, parent, plan, grantDigest, item)
	if err != nil {
		return out, err
	}
	out.Phase = "worker_hold"
	out.Worker, err = service.dispatchGoalDAGFirstWorkerV1(ctx, plan, item, token, onEvent)
	if err != nil || !out.Worker.RunObserved || !out.Worker.AttemptRecorded {
		return out, errors.Join(ErrTaskConflict, err)
	}
	// This is an observed Run phase, never the acceptance/settlement of the
	// Workflow or Task. A pending user Ask stays pending, as does any other
	// nonterminal status. Do not advance to Program, Review, or another node.
	out.Phase = "worker_observed"
	return out, nil
}
