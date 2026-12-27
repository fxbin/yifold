//go:build server || (!darwin && !linux)

package desktop

// HTTP 服务和非受支持平台不触碰本机运行状态。
const nativeGoalWorkerMemoryReceiptEnabled = false
