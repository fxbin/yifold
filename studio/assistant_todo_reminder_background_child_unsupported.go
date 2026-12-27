//go:build server || (!darwin && !linux)

package main

import "github.com/fxbin/yifold/internal/app"

// 服务模式与不支持的平台禁止专用子入口，不能落回 GUI 或访问私有状态。
func dispatchNativeTodoReminderBackgroundChild(args []string) (code int, handled bool) {
	if app.HasNativeTodoReminderBackgroundChildMarker(args) {
		return 2, true
	}
	return 0, false
}
