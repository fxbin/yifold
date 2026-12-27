package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
)

// JS Number 的正安全整数上限；拒绝无法精确表示的修订。
const maxNativeMandateRevision uint64 = 1<<53 - 1

func nativeSignalControlTargetOK(id string, revision uint64) bool {
	return nativeSignalMandateID.MatchString(id) && revision > 0 && revision <= maxNativeMandateRevision
}

// TickSignalMandateNative 只用原委托的已核对绑定读取一次公开来源，不启动常驻任务。
func (service *Service) TickSignalMandateNative(ctx context.Context, q app.NativeSignalTrackCheckRequest) (app.NativeSignalTrackActionReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalTrackActionReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalTrackActionReceipt{}, err
	}
	if !nativeSignalControlTargetOK(q.MandateID, q.Revision) || !q.AllowPublicRead {
		return app.NativeSignalTrackActionReceipt{}, errInvalid("请核对原跟踪委托编号、修订和本次公开读取许可")
	}
	r, err := service.api.service.CheckNativeSignalTrack(ctx, "", q)
	if err != nil {
		return app.NativeSignalTrackActionReceipt{}, errInvalid("检查结果需核对，请手动冷读原编号，不要重复检查")
	}
	return r, nil
}

// ControlSignalMandateNative 仅在原修订上执行一个明确的本地控制操作。
func (service *Service) ControlSignalMandateNative(ctx context.Context, q app.NativeSignalTrackControlRequest) (app.NativeSignalTrackActionReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalTrackActionReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalTrackActionReceipt{}, err
	}
	if !nativeSignalControlTargetOK(q.MandateID, q.Revision) {
		return app.NativeSignalTrackActionReceipt{}, errInvalid("请核对原跟踪委托编号及修订")
	}
	switch q.Action {
	case "pause", "resume", "revoke":
	default:
		return app.NativeSignalTrackActionReceipt{}, errInvalid("只接受明确的暂停、恢复或撤销")
	}
	r, err := service.api.service.ControlNativeSignalTrack(ctx, "", q)
	if err != nil {
		return app.NativeSignalTrackActionReceipt{}, errInvalid("控制结果需核对，请手动冷读原编号，不要重复操作")
	}
	return r, nil
}
