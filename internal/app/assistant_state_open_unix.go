//go:build darwin || linux

package app

import (
	"os"
	"syscall"
)

// Lstat 后路径可能被替换成没有写端的 FIFO。非阻塞打开后再检查实际句柄，避免持锁挂起。
func openAssistantData(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
