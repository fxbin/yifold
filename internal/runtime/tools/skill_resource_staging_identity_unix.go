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
