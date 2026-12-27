//go:build windows

package lock

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// AcquireExistingPinned acquires the same byte-range lock as Acquire, without
// creating a missing lock or parent. Both sides of locking must match the
// previously observed regular file identity.
func AcquireExistingPinned(path string, expected os.FileInfo) (*Lock, error) {
	bad := errors.New("existing private workspace lock identity required")
	if expected == nil || !expected.Mode().IsRegular() {
		return nil, bad
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || !os.SameFile(before, expected) {
		return nil, bad
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*Lock, error) { return nil, errors.Join(e, f.Close()) }
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(opened, expected) {
		return fail(bad)
	}
	var o windows.Overlapped
	if err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &o); err != nil {
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return fail(ErrHeld)
		}
		return fail(err)
	}
	lease := &Lock{file: f}
	locked, le := f.Stat()
	named, ne := os.Lstat(path)
	if le != nil || ne != nil || !locked.Mode().IsRegular() || !named.Mode().IsRegular() || !os.SameFile(expected, locked) || !os.SameFile(expected, named) {
		return nil, errors.Join(bad, lease.Release())
	}
	return lease, nil
}
