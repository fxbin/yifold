//go:build !darwin && !linux

package config

import "os"

// 通用平台仍检查实际句柄与规范目录；不声明 Unix FIFO 防护适用于其他系统。
func openAssistantPlanConfig(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
