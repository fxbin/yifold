//go:build darwin || linux

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAssistantPlanPinnedConfigRefusesFIFOReplacement(t *testing.T) {
	dir := t.TempDir()
	name := "config.yaml"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("version: 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err = syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, e := readAssistantPlanConfigPinned(root, name, info); done <- e }()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("FIFO replacement accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("pinned config read blocked on FIFO")
	}
}
