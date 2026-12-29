//go:build !darwin && !linux

package app

import (
	"context"
)

func goalDAGWorkerColdPinV1(goalDAGObservedScopeV1) (goalDAGWorkerJournalPinsV1, error) {
	return goalDAGWorkerJournalPinsV1{}, ErrTaskConflict
}
func (service Service) dispatchAndSettleGoalDAGWorkerV1(ctx context.Context, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, token *goalDAGAttachTokenV1, onEvent EventSink) (goalDAGWorkerSettlementOutcomeV1, error) {
	return goalDAGWorkerSettlementOutcomeV1{}, ErrTaskConflict
}

func (service Service) dispatchAndSettleGoalDAGWorkerForProgramV1(ctx context.Context, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, token *goalDAGAttachTokenV1, onEvent EventSink) (goalDAGWorkerSettlementOutcomeV1, error) {
	return goalDAGWorkerSettlementOutcomeV1{}, ErrTaskConflict
}
