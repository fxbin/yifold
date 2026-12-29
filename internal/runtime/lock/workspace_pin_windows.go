//go:build windows

package lock

import (
	"errors"
	"os"
	"path/filepath"
)

// RequireExistingPinned verifies the already held original Windows file
// descriptor against the original canonical named file. No lock acquisition,
// release, reopen or create takes place; a released lease cannot qualify.
func (lease *Lock) RequireExistingPinned(path string, expected os.FileInfo) error {
	invalid := errors.New("original held private workspace lock identity required")
	if lease == nil || lease.file == nil || expected == nil || !expected.Mode().IsRegular() || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return invalid
	}
	canonical, e := filepath.EvalSymlinks(path)
	if e != nil || canonical != path {
		return invalid
	}
	held, e := lease.file.Stat()
	if e != nil || !held.Mode().IsRegular() || !os.SameFile(held, expected) || held.Mode() != expected.Mode() {
		return invalid
	}
	current, e := os.Lstat(path)
	if e != nil || !current.Mode().IsRegular() || !os.SameFile(current, expected) || !os.SameFile(current, held) || current.Mode() != expected.Mode() {
		return invalid
	}
	again, e := lease.file.Stat()
	if e != nil || !again.Mode().IsRegular() || !os.SameFile(again, current) || again.Mode() != expected.Mode() {
		return invalid
	}
	return nil
}
