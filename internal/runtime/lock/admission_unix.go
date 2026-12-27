//go:build darwin || linux

package lock

import (
	"errors"
	"os"
	"syscall"
)

// AcquirePrivate creates a private lock when missing and only locks the
// observed regular inode; unlike the historical run lock it rejects FIFO,
// symlinks, shared modes and path replacement.
func AcquirePrivate(path string) (*Lock, error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if e == nil {
		info, statErr := f.Stat()
		syncErr := f.Sync()
		closeErr := f.Close()
		if statErr != nil || syncErr != nil || closeErr != nil || !validExistingLock(info) {
			return nil, errors.New("private lock creation uncertain")
		}
		return AcquireExistingPinned(path, info)
	}
	if !errors.Is(e, os.ErrExist) {
		return nil, errors.New("private lock unavailable")
	}
	info, e := os.Lstat(path)
	if e != nil || !validExistingLock(info) {
		return nil, errors.New("private lock identity unavailable")
	}
	return AcquireExistingPinned(path, info)
}
