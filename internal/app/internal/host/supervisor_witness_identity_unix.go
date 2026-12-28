//go:build darwin || linux

package host

import (
	"fmt"
	"os"
	"syscall"
)

// 只对实际同账号的实体取摘要；不输出路径、uid、设备号或 inode。
func supervisorWitnessObjectIdentity(info os.FileInfo) string {
	if info == nil || !info.IsDir() && !info.Mode().IsRegular() {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || st.Ino == 0 || info.Mode().IsRegular() && st.Nlink != 1 {
		return ""
	}
	return supervisorWitnessDigest([]byte(fmt.Sprintf("yifold-supervisor-witness-object-v1\x00%d:%d:%d:%d", uint64(st.Dev), uint64(st.Ino), uint32(st.Uid), uint32(info.Mode()))))
}
