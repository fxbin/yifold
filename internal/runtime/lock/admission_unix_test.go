//go:build darwin || linux

package lock

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAcquirePrivateAdmissionLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.lock")
	a, e := AcquirePrivate(path)
	if e != nil {
		t.Fatal(e)
	}
	if b, e := AcquirePrivate(path); e == nil {
		_ = b.Release()
		t.Fatal("duplicate lock acquired")
	}
	if e = a.Release(); e != nil {
		t.Fatal(e)
	}
	b, e := AcquirePrivate(path)
	if e != nil {
		t.Fatal(e)
	}
	_ = b.Release()
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e = syscall.Mkfifo(path, 0600); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() {
		l, e := AcquirePrivate(path)
		if l != nil {
			_ = l.Release()
		}
		done <- e
	}()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("fifo lock accepted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fifo lock blocked")
	}
}
