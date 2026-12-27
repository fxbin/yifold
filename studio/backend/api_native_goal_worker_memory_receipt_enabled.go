//go:build !server && (darwin || linux)

package desktop

// 历史参考只从受支持的本机原生绑定读取。
const nativeGoalWorkerMemoryReceiptEnabled = true
