//go:build server || (!darwin && !linux)

package desktop

// HTTP 服务及非受支持平台不触碰工作区或本机任务状态。
const nativeTaskDeliveryEnabled = false
