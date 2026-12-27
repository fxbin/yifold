package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeSignalBaselineRequestOK(q app.NativeSignalBaselineRequest) bool {
	return nativeSignalControlTargetOK(q.MandateID, q.Revision) && q.Revision < maxNativeMandateRevision && nativePersonalRecordID.MatchString(q.SignalID) && contract.ValidEvidenceDigest(q.ChangeDigest)
}

// PreviewSignalBaselineNative 仅核对用户明确选择的本次变化证据，不读取网页、不更新基准。
func (service *Service) PreviewSignalBaselineNative(ctx context.Context, q app.NativeSignalBaselineRequest) (app.NativeSignalBaselinePreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalBaselinePreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalBaselinePreview{}, err
	}
	if !nativeSignalBaselineRequestOK(q) {
		return app.NativeSignalBaselinePreview{}, errInvalid("请核对原委托、修订、变化摘要及明确选择的本次新信号")
	}
	r, err := service.api.service.PreviewNativeSignalBaseline(ctx, "", q)
	if err != nil {
		return app.NativeSignalBaselinePreview{}, errInvalid("当前变化、所选新信号或资料版本无法核对")
	}
	return r, nil
}

// ConfirmSignalBaselineNative 仅改变本机比较基准及修订；没有发送、跟进或执行权限。
func (service *Service) ConfirmSignalBaselineNative(ctx context.Context, q app.NativeSignalBaselineConfirmRequest) (app.NativeSignalBaselineReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalBaselineReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalBaselineReceipt{}, err
	}
	if !nativeSignalBaselineRequestOK(q.NativeSignalBaselineRequest) || !contract.ValidEvidenceDigest(q.BaseDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.BaseDigest == q.ReviewDigest || q.BaseDigest == q.ChangeDigest || q.ReviewDigest == q.ChangeDigest {
		return app.NativeSignalBaselineReceipt{}, errInvalid("请确认原委托、所选新信号、当前资料版本和核对摘要")
	}
	r, err := service.api.service.ConfirmNativeSignalBaseline(ctx, "", q)
	if err != nil {
		return app.NativeSignalBaselineReceipt{}, errInvalid("比较基准确认结果需核对，请手动读取原委托编号，不要重复确认")
	}
	return r, nil
}
