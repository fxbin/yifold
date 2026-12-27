//go:build darwin || linux

package tools

import (
	"os"
	"syscall"
)

func reviewedManualGitPlatformAvailable() bool { return true }

// 管理祖先归原用户，且组/其他用户不可修改其内容；允许已有私有或0755普通目录。
func reviewedManualGitManagedDirSafe(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode().Perm()&022 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint32(stat.Uid) == uint32(os.Geteuid())
}

func reviewedManualGitFileSafe(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint32(stat.Uid) == uint32(os.Geteuid()) && stat.Nlink == 1
}

func openReviewedManualGitRegular(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
