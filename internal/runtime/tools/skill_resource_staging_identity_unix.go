//go:build darwin || linux

package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"syscall"
)

func stageTargetIdentityDigest(infos []os.FileInfo) string {
	h := sha256.New()
	_, _ = h.Write([]byte("yifold-skill-stage-target-identity-v1\x00"))
	for _, info := range infos {
		s, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return ""
		}
		_, _ = fmt.Fprintf(h, "%d:%d;", uint64(s.Dev), uint64(s.Ino))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func stageTargetSingleLink(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Nlink == 1
}

func stageObservationFileSafe(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1 && uint32(stat.Uid) == uint32(os.Geteuid())
}
func openStageObservationRegular(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
