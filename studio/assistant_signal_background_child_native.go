//go:build !server && (darwin || linux)

package main

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
)

// dispatchNativeSignalBackgroundChild 早于任何 GUI、偏好或服务初始化消费专用入口。
func dispatchNativeSignalBackgroundChild(args []string) (code int, handled bool) {
	if !app.HasNativeSignalBackgroundChildMarker(args) {
		return 0, false
	}
	original, err := app.ParseNativeSignalBackgroundChildArgs(args)
	if err != nil {
		return 2, true
	}
	state, err := app.NativeSignalBackgroundWatchState()
	if err != nil {
		return 2, true
	}
	if err = (app.Service{}).ServeNativeSignalBackgroundWatch(context.Background(), state, original.MandateID, original.Revision, original.WatchID, original.ReviewDigest, original.LaunchDigest); err != nil {
		return 1, true
	}
	return 0, true
}
