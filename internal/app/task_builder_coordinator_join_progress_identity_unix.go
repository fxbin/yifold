//go:build darwin || linux

package app

import (
	"os"
	"syscall"
)

// 原通用日志/工作流数据库可能是0644；它们仅在已核私有0700目录内只读。
// 可写的Task、候选库和锁仍要求旧严格0600。
func builderJoinProgressHistoricalInfoV1(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || (info.Mode().Perm() != 0600 && info.Mode().Perm() != 0644) {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint32(st.Uid) == uint32(os.Geteuid()) && st.Nlink == 1
}
