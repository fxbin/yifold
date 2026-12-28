//go:build !server && (darwin || linux)

package desktop

// 仅原生 Unix 宿主能明确申请一次有限后台公开信号检查。
const nativeSignalBackgroundWatchEnabled = true
