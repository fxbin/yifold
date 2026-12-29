//go:build darwin || linux

package lock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHeldWorkspacePinB176(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "run.lock")
	lease, e := Acquire(path)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = lease.RequireExistingPinned(path, pin); e != nil {
		t.Fatal(e)
	}
	foreign, e := Acquire(filepath.Join(filepath.Dir(path), "other.lock"))
	if e != nil {
		t.Fatal(e)
	}
	defer foreign.Release()
	current, e := os.Lstat(path)
	if e != nil || !os.SameFile(current, pin) {
		t.Fatal("old path observation not stable", e)
	}
	if e = foreign.RequireExistingPinned(path, pin); e == nil {
		t.Fatal("path-only identity let wrong lease pass")
	}
	if other, e := AcquireExisting(path); !errors.Is(e, ErrHeld) {
		if other != nil {
			other.Release()
		}
		t.Fatal("verification changed lock", e)
	}
	if e = os.Rename(path, path+".old"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if e = lease.RequireExistingPinned(path, pin); e == nil {
		t.Fatal("replacement accepted")
	}
	replacement, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = lease.RequireExistingPinned(path, replacement); e == nil {
		t.Fatal("held wrong physical object")
	}
	if e = lease.RequireExistingPinned(path+".old", pin); e != nil {
		t.Fatal("old original held path should still verify", e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	if e = lease.RequireExistingPinned(path+".old", pin); e == nil {
		t.Fatal("released lease accepted")
	}
	var nilLease *Lock
	if e = nilLease.RequireExistingPinned(path, replacement); e == nil {
		t.Fatal("nil lease accepted")
	}
}
