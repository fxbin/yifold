//go:build linux

package tools

import (
	"errors"
	"fmt"
	"os"

	"github.com/fxbin/yifold/internal/runtime/lock"
	"golang.org/x/sys/unix"
)

func scopedPatchPlatformSupportedV1() bool { return true }

// Linux POSIX ACLs are xattrs on the filesystems supported by this primitive.
// Refuse unknown attributes and filesystem errors rather than lose metadata.
func scopedPatchPlainMetadataV1(f *os.File, regular bool) (scopedPatchFileIdentityV1, bool) {
	var s unix.Stat_t
	if f == nil || unix.Fstat(int(f.Fd()), &s) != nil || s.Uid != uint32(os.Geteuid()) || regular && s.Nlink != 1 {
		return scopedPatchFileIdentityV1{}, false
	}
	n, e := unix.Flistxattr(int(f.Fd()), nil)
	// Linux UAPI fs.h: FS_EXTENT_FL is ordinary extent mapping, FS_INDEX_FL
	// is a directory htree index. No other flags (immutable, append-only,
	// encryption, compression, casefold, etc.) enter this primitive. A filesystem
	// unable to report flags is unsupported rather than silently downgraded.
	flags, flagErr := unix.IoctlGetInt(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	allowed := 0x00080000
	if !regular {
		allowed |= 0x00001000
	}
	if e != nil || n != 0 || flagErr != nil || flags < 0 || flags & ^allowed != 0 {
		return scopedPatchFileIdentityV1{}, false
	}
	return scopedPatchFileIdentityV1{UID: s.Uid, GID: s.Gid, AuxDigest: sha256Reference([]byte(fmt.Sprintf("no-xattrs-linux-flags:%08x", flags)))}, true
}
func scopedPatchExchangeV1(root *os.Root, left, right string) (bool, error) {
	dir, e := root.Open(".")
	if e != nil {
		return false, e
	}
	e = unix.Renameat2(int(dir.Fd()), left, int(dir.Fd()), right, unix.RENAME_EXCHANGE)
	return e == nil, errors.Join(e, dir.Close())
}

func scopedPatchLeaseCurrentV1(lease *lock.Lock, path string, pin os.FileInfo) bool {
	return lease != nil && lease.RequireExistingPinned(path, pin) == nil
}
