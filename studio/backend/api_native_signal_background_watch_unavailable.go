//go:build server || (!darwin && !linux)

package desktop

// HTTP 服务及不支持平台不得进入后台值守或启动宿主。
const nativeSignalBackgroundWatchEnabled = false
