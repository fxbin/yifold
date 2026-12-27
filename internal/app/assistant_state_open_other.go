//go:build !darwin && !linux

package app

import "os"

// 保留 Windows 本地资料读取；通用入口仍检查实际句柄身份。
func openAssistantData(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
