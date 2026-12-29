//go:build darwin || linux

package sqlite

import (
	"os"
	"syscall"
)

// Same strict native private owner/single-link pattern as the Task parent CAS.
// Permission mode must be private from the outset; this is never a chmod API.
func windowCreatedPrivateIdentityV2(file, dir os.FileInfo) bool {
	if file == nil || dir == nil || !file.Mode().IsRegular() || file.Mode().Perm() != 0600 || file.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || !dir.IsDir() || dir.Mode().Perm() != 0700 || dir.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	f, fok := file.Sys().(*syscall.Stat_t)
	d, dok := dir.Sys().(*syscall.Stat_t)
	uid := uint32(os.Geteuid())
	return fok && dok && uint32(f.Uid) == uid && uint32(d.Uid) == uid && f.Nlink == 1 && f.Dev != 0 && f.Ino != 0 && d.Dev != 0 && d.Ino != 0
}
