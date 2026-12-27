package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
)

// ListSignalWatchHistoryNative 仅列出固定本机范围内的有界回执摘要；
// 不返回用于Stop的确认摘要，不读取来源或恢复任何旧值守。
func (service *Service) ListSignalWatchHistoryNative(ctx context.Context) (app.NativeSignalWatchHistory, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalWatchHistory{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalWatchHistory{}, err
	}
	r, err := service.api.service.ListNativeSignalWatchHistory(ctx, "")
	if err != nil {
		return app.NativeSignalWatchHistory{}, errInvalid("本机值守回执暂无法核对；不要据此判断没有待核对记录")
	}
	return r, nil
}
