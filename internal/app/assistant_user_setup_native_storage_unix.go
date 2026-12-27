//go:build darwin || linux

package app

import (
	"fmt"
	"os"
	"syscall"
)

// A stable physical directory identity across separate preview/confirm
// requests. Home need not be 0700 but must have the current owner and no
// write permission for group/other; the YiFold child must be private 0700.
func assistantUserSetupDirectoryIdentity(info os.FileInfo, private bool) string {
	if info == nil || !info.IsDir() || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.Mode().Perm()&0022 != 0 ||
		(private && info.Mode().Perm() != 0700) {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint32(st.Uid) != uint32(os.Geteuid()) {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%o", st.Dev, st.Ino, st.Uid, info.Mode().Perm())
}
