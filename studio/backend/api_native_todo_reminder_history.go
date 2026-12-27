package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
)

// ListPersonalTodoReminderHistoryNative 仅核对已保存的原提醒授权元数据；列表不表示可执行或已创建提醒。
func (service *Service) ListPersonalTodoReminderHistoryNative(ctx context.Context) (app.NativeTodoReminderHistory, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderHistory{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderHistory{}, err
	}
	r, err := service.api.service.ListNativeTodoReminderHistory(ctx, "")
	if err != nil {
		return app.NativeTodoReminderHistory{}, errInvalid("本机原提醒授权索引暂无法核对；不要据此判断没有原授权")
	}
	return r, nil
}

// ListPersonalTodoReminderWaitHistoryNative 仅返回指定原授权下已核对的等待领取元数据，不判断实际执行或现场所有者。
func (service *Service) ListPersonalTodoReminderWaitHistoryNative(ctx context.Context, mandateID string) (app.NativeTodoReminderWaitHistory, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderWaitHistory{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderWaitHistory{}, err
	}
	if !nativeSignalMandateID.MatchString(mandateID) {
		return app.NativeTodoReminderWaitHistory{}, errInvalid("原待办提醒委托编号无效")
	}
	r, err := service.api.service.ListNativeTodoReminderWaitHistory(ctx, "", mandateID)
	if err != nil {
		return app.NativeTodoReminderWaitHistory{}, errInvalid("此原授权的等待编号索引暂无法核对；不要据此判断没有等待记录")
	}
	return r, nil
}
