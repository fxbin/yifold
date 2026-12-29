//go:build darwin || linux

package lock

import (
	"errors"
	"os"
	"path/filepath"
)

// RequireExistingPinned verifies the exact descriptor already owned by this
// live lease, not merely the current path. It never acquires or releases a
// lock. As with Release, the lease is used by its owning invocation only.
func (lease *Lock) RequireExistingPinned(path string, expected os.FileInfo) error {
	invalid := errors.New("original held private workspace lock identity required")
	if lease == nil || lease.file == nil || expected == nil || !validExistingLock(expected) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return invalid
	}
	canonical, e := filepath.EvalSymlinks(path)
	if e != nil || canonical != path {
		return invalid
	}
	held, e := lease.file.Stat()
	if e != nil || !validExistingLock(held) || !os.SameFile(held, expected) {
		return invalid
	}
	current, e := os.Lstat(path)
	if e != nil || !validExistingLock(current) || !os.SameFile(current, expected) || !os.SameFile(current, held) {
		return invalid
	}
	again, e := lease.file.Stat()
	if e != nil || !validExistingLock(again) || !os.SameFile(again, current) {
		return invalid
	}
	return nil
}
