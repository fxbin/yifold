//go:build server || (!darwin && !linux)

package desktop

// HTTP 服务及其他平台不得进入后台提醒状态或启动宿主。
const nativeTodoReminderBackgroundWaitEnabled = false
