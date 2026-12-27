//go:build server || (!darwin && !linux)

package desktop

// nativeACPEnabled 在服务模式和缺少原生沙箱的平台关闭。
const nativeACPEnabled = false
