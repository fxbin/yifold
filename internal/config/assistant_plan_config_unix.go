//go:build darwin || linux

package config

import (
	"os"
	"syscall"
)

// Nonblocking 防止观察普通文件后被 FIFO 替换时挂起。
func openAssistantPlanConfig(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
