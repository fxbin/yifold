//go:build darwin

package app

import (
	"os"
	"syscall"
)

func goalWatchPlatformV1() bool                         { return true }
func goalWatchObjectIdentityV1(info os.FileInfo) string { return residentObjectIdentity(info) }

func goalWatchOwnDirV1(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}
