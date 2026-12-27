//go:build !server && (darwin || linux)

// 早于偏好、桌面服务及 Wails 初始化消费专用有限后台等待入口。
package main

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
)

func dispatchNativeTodoReminderBackgroundChild(args []string) (code int, handled bool) {
	if !app.HasNativeTodoReminderBackgroundChildMarker(args) {
		return 0, false
	}
	original, err := app.ParseNativeTodoReminderBackgroundChildArgs(args)
	if err != nil {
		return 2, true
	}
	state, err := app.NativeTodoReminderBackgroundWaitState()
	if err != nil {
		return 2, true
	}
	if err = (app.Service{}).ServeNativeTodoReminderBackgroundWait(context.Background(), state, original.MandateID, original.Revision, original.WaitID, original.ReviewDigest, original.LaunchDigest); err != nil {
		return 1, true
	}
	return 0, true
}
