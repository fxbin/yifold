//go:build windows

package lock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsRequireOriginalHeldPinB317(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "run.lock")
	lease, e := Acquire(path)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	path, e = filepath.EvalSymlinks(path)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = lease.RequireExistingPinned(path, pin); e != nil {
		t.Fatal("original held descriptor", e)
	}
	// The observer cannot release or acquire a second lock.
	if second, e := Acquire(path); !errors.Is(e, ErrHeld) {
		if second != nil {
			_ = second.Release()
		}
		t.Fatal("held lock lost", e)
	}
	otherPath := filepath.Join(dir, "other.lock")
	if e = os.WriteFile(otherPath, []byte{}, 0600); e != nil {
		t.Fatal(e)
	}
	otherPin, e := os.Lstat(otherPath)
	if e != nil {
		t.Fatal(e)
	}
	if lease.RequireExistingPinned(path, otherPin) == nil || lease.RequireExistingPinned(otherPath, otherPin) == nil || lease.RequireExistingPinned(path, nil) == nil || lease.RequireExistingPinned(filepath.Join(dir, "missing"), pin) == nil {
		t.Fatal("foreign/missing pin accepted")
	}
	if _, e = os.Lstat(filepath.Join(dir, "missing")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("observation created path", e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	if lease.RequireExistingPinned(path, pin) == nil {
		t.Fatal("released lease accepted")
	}
}
