package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeSignalChangeSourceOK(q app.NativeSignalChangeSourceRequest) bool {
	return nativeSignalControlTargetOK(q.MandateID, q.Revision) && q.AllowPublicRead && contract.ValidEvidenceDigest(q.ChangeDigest)
}

// PreviewSignalChangeSourceNative 只核对明确的原委托、修订和变化；若已有新信号，直接返回该本机记录。
func (service *Service) PreviewSignalChangeSourceNative(ctx context.Context, q app.NativeSignalChangeSourceRequest) (app.NativeSignalChangeSourcePreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalChangeSourcePreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalChangeSourcePreview{}, err
	}
	if !nativeSignalChangeSourceOK(q) {
		return app.NativeSignalChangeSourcePreview{}, errInvalid("请核对原委托、当前修订、变化摘要并明确许可公开读取")
	}
	r, err := service.api.service.PreviewNativeSignalChangeSource(ctx, "", q)
	if err != nil {
		return app.NativeSignalChangeSourcePreview{}, errInvalid("当前变化或原绑定来源无法核对，请手动读取原编号，不自动重试")
	}
	return r, nil
}

// ConfirmSignalChangeSourceNative 原版本及取材预览摘要通过后才读取一次原地址并确认保存，不改变委托基准。
func (service *Service) ConfirmSignalChangeSourceNative(ctx context.Context, q app.NativeSignalChangeSourceConfirmRequest) (app.NativeSignalChangeSourceReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalChangeSourceReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalChangeSourceReceipt{}, err
	}
	if !nativeSignalChangeSourceOK(q.NativeSignalChangeSourceRequest) || !contract.ValidEvidenceDigest(q.BaseDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.BaseDigest == q.ReviewDigest || q.BaseDigest == q.ChangeDigest || q.ReviewDigest == q.ChangeDigest {
		return app.NativeSignalChangeSourceReceipt{}, errInvalid("请确认同一待审变化、资料版本及原取材预览摘要")
	}
	r, err := service.api.service.ConfirmNativeSignalChangeSource(ctx, "", q)
	if err != nil {
		return app.NativeSignalChangeSourceReceipt{}, errInvalid("取材保存结果需要核对，请手动读取原委托与候选，不自动重试")
	}
	return r, nil
}
