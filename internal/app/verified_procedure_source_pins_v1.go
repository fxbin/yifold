//go:build darwin || linux

package app

import (
	"fmt"
	"os"
	"syscall"
)

func verifiedProcedureSourceIdentityV1(info os.FileInfo) string {
	if info == nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 || uint32(st.Uid) != uint32(os.Geteuid()) || (info.Mode().IsRegular() && st.Nlink != 1) {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d", uint64(st.Dev), uint64(st.Ino), uint32(st.Uid), uint32(info.Mode()))
}
func verifiedProcedureSourceSameV1(a, b os.FileInfo, stable bool) bool {
	identity := verifiedProcedureSourceIdentityV1(a)
	return identity != "" && identity == verifiedProcedureSourceIdentityV1(b) && os.SameFile(a, b) && a.Mode() == b.Mode() && (!stable || (a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())))
}
