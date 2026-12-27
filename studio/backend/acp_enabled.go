//go:build !server && (darwin || linux)

package desktop

// nativeACPEnabled 仅用于具有原生沙箱的桌面构建。
const nativeACPEnabled = true
