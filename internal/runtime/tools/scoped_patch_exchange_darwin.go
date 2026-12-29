//go:build darwin

package tools

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"unsafe"

	"github.com/fxbin/yifold/internal/runtime/lock"
	"golang.org/x/sys/unix"
)

func scopedPatchPlatformSupportedV1() bool { return true }

// Darwin extended security is independent of the ordinary xattr list. Refuse
// any nonempty security description (including an explicit empty ACL), or an
// unreadable description. The SDK sys/attr.h layout is fixed for this attr.
func scopedPatchNoDarwinACLV1(f *os.File) bool {
	attr := struct {
		Count, Reserved                 uint16
		Common, Volume, Dir, File, Fork uint32
	}{Count: 5, Common: unix.ATTR_CMN_EXTENDED_SECURITY}
	var buf [4096]byte
	_, _, errno := unix.Syscall6(unix.SYS_FGETATTRLIST, f.Fd(), uintptr(unsafe.Pointer(&attr)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	runtime.KeepAlive(f)
	runtime.KeepAlive(&attr)
	runtime.KeepAlive(&buf)
	if errno != 0 {
		return false
	}
	size := int(binary.NativeEndian.Uint32(buf[:4]))
	return size >= 12 && size <= len(buf) && binary.NativeEndian.Uint32(buf[8:12]) == 0
}

// macOS creates a protected provenance attribute even on fresh application
// files. Never copy/remove it. A replaceable regular file may have only this
// attribute (or none); new and original bytes must match independently.
func scopedPatchPlainMetadataV1(f *os.File, regular bool) (scopedPatchFileIdentityV1, bool) {
	var s unix.Stat_t
	if f == nil || unix.Fstat(int(f.Fd()), &s) != nil || s.Uid != uint32(os.Geteuid()) || s.Flags != 0 || regular && s.Nlink != 1 || !scopedPatchNoDarwinACLV1(f) {
		return scopedPatchFileIdentityV1{}, false
	}
	n, e := unix.Flistxattr(int(f.Fd()), nil)
	if e != nil || n < 0 || n > 256 {
		return scopedPatchFileIdentityV1{}, false
	}
	id := scopedPatchFileIdentityV1{UID: s.Uid, GID: s.Gid, AuxDigest: sha256Reference([]byte("no-xattrs"))}
	if n == 0 {
		return id, true
	}
	names := make([]byte, n)
	actual, e := unix.Flistxattr(int(f.Fd()), names)
	if e != nil || actual != n || !bytes.Equal(names, []byte("com.apple.provenance\x00")) {
		return scopedPatchFileIdentityV1{}, false
	}
	size, e := unix.Fgetxattr(int(f.Fd()), "com.apple.provenance", nil)
	if e != nil || size < 0 || size > 256 {
		return scopedPatchFileIdentityV1{}, false
	}
	value := make([]byte, size)
	actual, e = unix.Fgetxattr(int(f.Fd()), "com.apple.provenance", value)
	if e != nil || actual != size {
		return scopedPatchFileIdentityV1{}, false
	}
	id.AuxDigest = sha256Reference(append([]byte("com.apple.provenance\x00"), value...))
	return id, true
}
func scopedPatchExchangeV1(root *os.Root, left, right string) (bool, error) {
	dir, e := root.Open(".")
	if e != nil {
		return false, e
	}
	e = unix.RenameatxNp(int(dir.Fd()), left, int(dir.Fd()), right, unix.RENAME_SWAP)
	return e == nil, errors.Join(e, dir.Close())
}

func scopedPatchLeaseCurrentV1(lease *lock.Lock, path string, pin os.FileInfo) bool {
	return lease != nil && lease.RequireExistingPinned(path, pin) == nil
}
