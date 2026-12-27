//go:build windows

package skills

import (
	"os"
	"syscall"
)

func openReviewedSkillRegular(root *os.Root, path string) (*os.File, error) {
	return root.Open(path)
}

func reviewedSkillSingleLink(file *os.File, _ os.FileInfo) bool {
	var info syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &info) == nil && info.NumberOfLinks == 1
}

// Windows 文件权限由 ACL 决定，Go FileMode 不表示 Unix 私有模式。
func reviewedSkillPublishedMode(info os.FileInfo, executable bool) bool {
	return info.Mode().IsRegular() && (info.Mode().Perm()&0111 != 0) == executable
}
