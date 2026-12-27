package desktop

import (
	"context"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeTodoReminderRequestOK(q app.NativeTodoReminderRequest) bool {
	return nativePersonalRecordID.MatchString(q.RecordID) && contract.ValidEvidenceDigest(q.BaseDigest) && q.DurationHours >= 1 && q.DurationHours <= 2160
}
func nativeTodoReminderRevisionOK(id string, revision uint64) bool {
	return nativeSignalMandateID.MatchString(id) && revision > 0 && revision <= 1<<53-1
}

// PreviewPersonalTodoReminderNative 只审阅用户指定的一条本机待办的有限提醒权限。
func (service *Service) PreviewPersonalTodoReminderNative(ctx context.Context, q app.NativeTodoReminderRequest) (app.NativeTodoReminderPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderPreview{}, err
	}
	if !nativeTodoReminderRequestOK(q) {
		return app.NativeTodoReminderPreview{}, errInvalid("请核对原待办编号、资料版本和有限提醒期限")
	}
	r, err := service.api.service.PreviewNativeTodoReminder(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderPreview{}, errInvalid("原待办或一次本机提醒委托暂无法核对")
	}
	return r, nil
}

// ConfirmPersonalTodoReminderNative 只登记授权，不执行检查或创建提醒。
func (service *Service) ConfirmPersonalTodoReminderNative(ctx context.Context, q app.NativeTodoReminderConfirmRequest) (app.NativeTodoReminderView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if !nativeTodoReminderRequestOK(q.NativeTodoReminderRequest) || !nativeSignalMandateID.MatchString(q.MandateID) || q.MandateID != "mandate_"+strings.TrimPrefix(q.RecordID, "item_") || !nativePersonalRecordID.MatchString(q.ReminderID) || q.ReminderID == q.RecordID || !contract.ValidEvidenceDigest(q.RecordDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.BaseDigest == q.ReviewDigest || q.RecordDigest == q.BaseDigest || q.RecordDigest == q.ReviewDigest || q.CreatedAt.IsZero() || q.DueAt.IsZero() || !q.ValidUntil.Equal(q.CreatedAt.Add(5*time.Minute)) || !q.Until.Equal(q.CreatedAt.Add(time.Duration(q.DurationHours)*time.Hour)) || !q.DueAt.Before(q.Until) || !q.AllowLocalReminder {
		return app.NativeTodoReminderView{}, errInvalid("请明确确认原待办、拟委托及提醒编号、摘要、截止与一次本机提醒许可")
	}
	r, err := service.api.service.ConfirmNativeTodoReminder(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderView{}, errInvalid("原提醒委托登记结果暂无法核对，请手动读取原编号，不要重复登记")
	}
	return r, nil
}
func (service *Service) ReadPersonalTodoReminderStatusNative(ctx context.Context, id string) (app.NativeTodoReminderView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if !nativeSignalMandateID.MatchString(id) {
		return app.NativeTodoReminderView{}, errInvalid("原待办提醒委托编号无效")
	}
	r, err := service.api.service.ReadNativeTodoReminderStatus(ctx, "", id)
	if err != nil {
		return app.NativeTodoReminderView{}, errInvalid("本机原提醒委托暂无法核对")
	}
	return r, nil
}

// CheckPersonalTodoReminderNative 是显式的单次本机检查，不安装后台进程或外部通知。
func (service *Service) CheckPersonalTodoReminderNative(ctx context.Context, q app.NativeTodoReminderCheckRequest) (app.NativeTodoReminderView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if !nativeTodoReminderRevisionOK(q.MandateID, q.Revision) || !q.AllowLocalReminder {
		return app.NativeTodoReminderView{}, errInvalid("请明确核对原委托及当前修订，并同意一次本机检查")
	}
	r, err := service.api.service.CheckNativeTodoReminder(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderView{}, errInvalid("原提醒检查结果暂无法核对，请按原委托及提醒编号冷读，不要重复执行")
	}
	return r, nil
}
func (service *Service) ControlPersonalTodoReminderNative(ctx context.Context, q app.NativeTodoReminderControlRequest) (app.NativeTodoReminderView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderView{}, err
	}
	if !nativeTodoReminderRevisionOK(q.MandateID, q.Revision) || (q.Action != "pause" && q.Action != "resume" && q.Action != "revoke") {
		return app.NativeTodoReminderView{}, errInvalid("请核对原委托当前修订及明确控制动作")
	}
	r, err := service.api.service.ControlNativeTodoReminder(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderView{}, errInvalid("原提醒委托控制结果需要冷读核对")
	}
	return r, nil
}
