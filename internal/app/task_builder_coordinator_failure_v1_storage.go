// 原 Coordinator 消耗后、候选发布前的本机观察；不授权恢复或重派。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const taskCoordinatorFailureSuffixV1 = "task-builder-failure-observation"

type taskCoordinatorFailureReceiptV1 struct {
	Claim       taskCoordinatorClaimV1                     `json:"claim"`
	Observation TaskBuilderCoordinatorFailureObservationV1 `json:"observation"`
}

// 核查历史原审阅的身份，不依赖当前模型配置、任务版本或当前时刻。
func taskCoordinatorFailureClaimV1(ctx context.Context, h *taskCoordinatorSendRootV1, v TaskBuilderCoordinatorReviewV1) (taskCoordinatorSavePinnedRecordV1, error) {
	var zero taskCoordinatorSavePinnedRecordV1
	if ctx == nil || ctx.Err() != nil || h == nil || !h.anchored() ||
		v.Mode != taskCoordinatorModeV1 || v.Workspace != h.scope.scope.Workspace ||
		v.WorkspaceHash != h.scope.hash || v.ScopeDigest != h.scope.digest ||
		!taskCoordinatorAttemptIDV1.MatchString(string(v.AttemptID)) ||
		!acceptedJoinTaskIDV1.MatchString(string(v.TaskID)) || v.TaskRevision < 1 || v.TaskRevision > 1<<53-1 ||
		!contract.ValidEvidenceDigest(v.ReviewDigest) || !contract.ValidEvidenceDigest(v.TaskDigest) ||
		!taskCoordinatorHistoricalOutputValidV1(v.RequestedMaxOutputTokens, v.Budget.MaxOutputTokens) {
		return zero, ErrTaskConflict
	}
	at, err := time.Parse(time.RFC3339Nano, v.ReviewedAt)
	digest, derr := taskCoordinatorReviewDigestV1(v)
	if err != nil || !taskCoordinatorTimeV1(v, at) || derr != nil || digest != v.ReviewDigest {
		return zero, ErrTaskConflict
	}
	expected, err := canonicaljson.Marshal(taskCoordinatorClaimOfV1(v))
	if err != nil {
		return zero, ErrTaskConflict
	}
	record, err := taskCoordinatorSaveReadRecordV1(h.sends, taskCoordinatorRecordNameV1(v.AttemptID, taskCoordinatorClaimSuffixV1))
	if err != nil || !bytes.Equal(expected, record.raw) || ctx.Err() != nil || !h.anchored() {
		return zero, ErrTaskConflict
	}
	return record, nil
}

// 仅在持有原工作区 lease 且已证明原 claim、未尝试发表候选的调用中使用。
// 失败回执不能补造、覆盖或撤销原 claim；缺失仍然是不明。
func (h *taskCoordinatorSendRootV1) recordFailure(ctx context.Context, review TaskBuilderCoordinatorReviewV1, obs TaskBuilderCoordinatorFailureObservationV1) error {
	if h == nil || !validTaskCoordinatorFailureObservationV1(obs, review) ||
		h.verifyClaim(ctx) != nil || h.claim != taskCoordinatorClaimOfV1(review) {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	claim, err := taskCoordinatorFailureClaimV1(ctx, h, review)
	if err != nil {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	name := taskCoordinatorRecordNameV1(review.AttemptID, taskCoordinatorFailureSuffixV1)
	candidate := taskCoordinatorRecordNameV1(review.AttemptID, taskCoordinatorResultSuffixV1)
	raw, err := canonicaljson.Marshal(taskCoordinatorFailureReceiptV1{Claim: h.claim, Observation: obs})
	if err != nil || len(raw) > 8192 || !taskCoordinatorSaveAbsentV1(h.sends, name) ||
		!taskCoordinatorSaveAbsentV1(h.sends, candidate) || !claim.same(h.sends) || h.verifyClaim(ctx) != nil {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	if err = writeResidentReceipt(h.sends, name, raw); err != nil {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	stored, err := taskCoordinatorSaveReadRecordV1(h.sends, name)
	if err != nil || !bytes.Equal(raw, stored.raw) || !taskCoordinatorSaveAbsentV1(h.sends, candidate) ||
		!claim.same(h.sends) || !stored.same(h.sends) || h.verifyClaim(ctx) != nil {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	return nil
}

// 只能读取原物理目录的精确回执。nil 表示原 claim 已核验、候选和观察均未见；
// 不代表未尝试调用、未计费或可重派。矛盾、损坏和读取失败均不返回观察事实。
func readTaskBuilderCoordinatorFailureV1(ctx context.Context, h *taskCoordinatorSendRootV1, review TaskBuilderCoordinatorReviewV1) (*TaskBuilderCoordinatorFailureObservationV1, error) {
	claim, err := taskCoordinatorFailureClaimV1(ctx, h, review)
	if err != nil {
		return nil, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	name := taskCoordinatorRecordNameV1(review.AttemptID, taskCoordinatorFailureSuffixV1)
	candidate := taskCoordinatorRecordNameV1(review.AttemptID, taskCoordinatorResultSuffixV1)
	if !taskCoordinatorSaveAbsentV1(h.sends, candidate) {
		return nil, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	stable := func() bool {
		return ctx.Err() == nil && h.anchored() && claim.same(h.sends) && taskCoordinatorSaveAbsentV1(h.sends, candidate) && h.anchored()
	}
	if taskCoordinatorSaveAbsentV1(h.sends, name) {
		if !stable() || !taskCoordinatorSaveAbsentV1(h.sends, name) || !h.anchored() {
			return nil, ErrTaskBuilderCoordinatorUnconfirmedV1
		}
		return nil, nil
	}
	record, err := taskCoordinatorSaveReadRecordV1(h.sends, name)
	var receipt taskCoordinatorFailureReceiptV1
	if err != nil || json.Unmarshal(record.raw, &receipt) != nil || receipt.Claim != taskCoordinatorClaimOfV1(review) ||
		!validTaskCoordinatorFailureObservationV1(receipt.Observation, review) {
		return nil, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	raw, err := canonicaljson.Marshal(receipt)
	if err != nil || !bytes.Equal(raw, record.raw) || !stable() || !record.same(h.sends) || !h.anchored() {
		return nil, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	return &receipt.Observation, nil
}
