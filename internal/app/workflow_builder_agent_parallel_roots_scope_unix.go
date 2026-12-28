//go:build darwin || linux

package app

import (
	"fmt"
	"os"
	"syscall"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

func builderParallelPhysicalIdentityV1(info os.FileInfo) (string, error) {
	if info == nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return "", workflow.ErrConflict
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint32(st.Uid) != uint32(os.Geteuid()) {
		return "", workflow.ErrConflict
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}
