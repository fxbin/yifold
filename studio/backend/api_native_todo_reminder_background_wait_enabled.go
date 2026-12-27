//go:build !server && (darwin || linux)

package desktop

// 有限后台等候仅支持原生 Unix 宿主；不是通用后台运行器。
const nativeTodoReminderBackgroundWaitEnabled = true
