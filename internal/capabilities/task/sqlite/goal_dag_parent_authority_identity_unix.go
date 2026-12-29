//go:build darwin || linux

package sqlite

import (
	"os"
	"syscall"
)

// 原父状态目录必须私有且归当前用户所有，DB 不允许任何额外硬链接。
func goalDAGParentPrivateIdentityV1(file, dir os.FileInfo) bool {
	if file == nil || dir == nil || !file.Mode().IsRegular() || file.Mode().Perm() != 0600 || !dir.IsDir() || dir.Mode().Perm()&0o077 != 0 {
		return false
	}
	f, fok := file.Sys().(*syscall.Stat_t)
	d, dok := dir.Sys().(*syscall.Stat_t)
	uid := uint32(os.Geteuid())
	return fok && dok && uint32(f.Uid) == uid && uint32(d.Uid) == uid && f.Nlink == 1
}
