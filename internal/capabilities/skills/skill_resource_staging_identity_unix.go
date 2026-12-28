//go:build darwin || linux

package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"syscall"
)

// Stable host identity across the approval process boundary, not a public path.
func stageSourceIdentityDigest(infos []os.FileInfo) string {
	h := sha256.New()
	_, _ = h.Write([]byte("yifold-skill-stage-source-identity-v1\x00"))
	for _, info := range infos {
		s, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return ""
		}
		_, _ = fmt.Fprintf(h, "%d:%d;", uint64(s.Dev), uint64(s.Ino))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
