package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
)

// ListPersonalChatHistoryNative 只核对本机原生对话首次领取元数据，不读取问答或推断结算。
func (service *Service) ListPersonalChatHistoryNative(ctx context.Context) (app.NativePersonalChatHistory, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatHistory{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatHistory{}, err
	}
	r, err := service.api.service.ListNativePersonalChatHistory(ctx, "")
	if err != nil {
		return app.NativePersonalChatHistory{}, errInvalid("本机个人对话记录暂无法核对；不要据此判断没有原对话")
	}
	return r, nil
}
