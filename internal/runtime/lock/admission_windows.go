//go:build windows

package lock

import (
	"errors"
	"os"
)

// Windows uses file identity and existing exclusive nonblocking LockFileEx.
func AcquirePrivate(path string) (*Lock, error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e == nil {
		info, se := f.Stat()
		ce := errors.Join(f.Sync(), f.Close())
		if se != nil || ce != nil || !info.Mode().IsRegular() {
			return nil, errors.New("private lock creation uncertain")
		}
	} else if !errors.Is(e, os.ErrExist) {
		return nil, errors.New("private lock unavailable")
	}
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() {
		return nil, errors.New("private lock identity unavailable")
	}
	lease, e := Acquire(path)
	if e != nil {
		return nil, e
	}
	locked, le := lease.file.Stat()
	after, ae := os.Lstat(path)
	if le != nil || ae != nil || !locked.Mode().IsRegular() || !after.Mode().IsRegular() || !os.SameFile(before, locked) || !os.SameFile(before, after) {
		_ = lease.Release()
		return nil, errors.New("private lock changed")
	}
	return lease, nil
}
