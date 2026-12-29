//go:build darwin || linux

package sqlite

import (
	"os"
	"syscall"
)

func verifiedProcedureMarkerOwnerV1(f *os.File, info os.FileInfo) bool {
	if f == nil || info == nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Uid == uint32(os.Geteuid()) && s.Nlink == 1
}

func verifiedProcedureMarkerModeV1(info os.FileInfo, _ bool) bool {
	return info != nil && info.Mode().Perm()&0022 == 0
}
