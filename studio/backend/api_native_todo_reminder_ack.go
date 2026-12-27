package desktop

import (
	"context"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeTodoReminderAckRequestOK(q app.NativeTodoReminderAckRequest) bool {
	return nativeSignalMandateID.MatchString(q.MandateID) && nativePersonalRecordID.MatchString(q.ReminderID) &&
		q.MandateID != "mandate_"+strings.TrimPrefix(q.ReminderID, "item_")
}
func nativeTodoReminderAckPreviewOK(q app.NativeTodoReminderAckPreviewRequest) bool {
	return nativeTodoReminderAckRequestOK(q.NativeTodoReminderAckRequest) && contract.ValidEvidenceDigest(q.BaseDigest)
}

// ReadPersonalTodoReminderAckStatusNative 只核对已创建的精确本机提醒，不读取个人正文。
func (service *Service) ReadPersonalTodoReminderAckStatusNative(ctx context.Context, q app.NativeTodoReminderAckRequest) (app.NativeTodoReminderAckView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderAckView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderAckView{}, err
	}
	if !nativeTodoReminderAckRequestOK(q) {
		return app.NativeTodoReminderAckView{}, errInvalid("请核对原提醒授权和原本机提醒编号")
	}
	r, err := service.api.service.ReadNativeTodoReminderAckStatus(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderAckView{}, errInvalid("本机原提醒已阅状态暂无法核对")
	}
	return r, nil
}

// PreviewPersonalTodoReminderAckNative 仅预览关闭该条历史提醒，不改原待办或委托。
func (service *Service) PreviewPersonalTodoReminderAckNative(ctx context.Context, q app.NativeTodoReminderAckPreviewRequest) (app.NativeTodoReminderAckPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderAckPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderAckPreview{}, err
	}
	if !nativeTodoReminderAckPreviewOK(q) {
		return app.NativeTodoReminderAckPreview{}, errInvalid("请核对原提醒编号和本机提醒资料版本")
	}
	r, err := service.api.service.PreviewNativeTodoReminderAck(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderAckPreview{}, errInvalid("原提醒或资料版本暂无法核对")
	}
	return r, nil
}

// ConfirmPersonalTodoReminderAckNative 只保存原本机提醒的已阅关闭时间。
func (service *Service) ConfirmPersonalTodoReminderAckNative(ctx context.Context, q app.NativeTodoReminderAckConfirmRequest) (app.NativeTodoReminderAckReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderAckReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderAckReceipt{}, err
	}
	if !nativeTodoReminderAckPreviewOK(q.NativeTodoReminderAckPreviewRequest) || !contract.ValidEvidenceDigest(q.ReviewDigest) ||
		q.ReviewDigest == q.BaseDigest || q.ReviewedAt.IsZero() || !q.ValidUntil.Equal(q.ReviewedAt.Add(5*time.Minute)) || !q.AllowLocalAcknowledge {
		return app.NativeTodoReminderAckReceipt{}, errInvalid("请明确核对原提醒、原版本和有效确认窗口，再同意本机已阅")
	}
	r, err := service.api.service.ConfirmNativeTodoReminderAck(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderAckReceipt{}, errInvalid("原本机提醒已阅结果暂无法核对，请手动读取原编号，不要重复确认")
	}
	return r, nil
}
