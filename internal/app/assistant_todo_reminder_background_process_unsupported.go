//go:build server || (!darwin && !linux)

package app

import "context"

// 非原生 Unix 宿主不得领取原等待或读取任何状态。
func NativeTodoReminderBackgroundWaitState() (string, error) {
	return "", errNativeTodoReminderBackgroundProcess
}
func (Service) StartNativeTodoReminderBackgroundWait(_ context.Context, _ string, _ NativeTodoReminderBackgroundWaitStartRequest) (NativeTodoReminderBackgroundWaitReceipt, error) {
	return NativeTodoReminderBackgroundWaitReceipt{}, errNativeTodoReminderBackgroundProcess
}
