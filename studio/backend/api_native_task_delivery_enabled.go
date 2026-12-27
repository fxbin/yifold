//go:build !server && (darwin || linux)

package desktop

// 只读本地 Git 验证依赖原生受限 Unix 实现，不向 HTTP 服务开放。
const nativeTaskDeliveryEnabled = true
