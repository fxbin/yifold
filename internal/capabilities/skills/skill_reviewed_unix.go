//go:build !windows

package skills

import (
	"os"
	"syscall"
)

// 源包可以位于其它本地目录；不读取链接文件或在 FIFO 替换时阻塞。
func openReviewedSkillRegular(root *os.Root, path string) (*os.File, error) {
	return root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func reviewedSkillSingleLink(_ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

func reviewedSkillPublishedMode(info os.FileInfo, executable bool) bool {
	mode := os.FileMode(0600)
	if executable {
		mode = 0700
	}
	return info.Mode().Perm() == mode
}
