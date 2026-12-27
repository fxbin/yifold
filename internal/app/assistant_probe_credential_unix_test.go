//go:build unix

package app

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAssistantProbeCredentialFIFOReplacement(t *testing.T) {
	dir := t.TempDir()
	name := "keys.env"
	path := filepath.Join(dir, name)
	if e := os.WriteFile(path, []byte("SYNTHETIC=fixture\n"), 0600); e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	before, e := root.Lstat(name)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".old"); e != nil {
		t.Fatal(e)
	}
	if e = syscall.Mkfifo(path, 0600); e != nil {
		t.Fatal(e)
	}
	result := make(chan error, 1)
	go func() { _, err := readAssistantProbeCredential(root, name, before); result <- err }()
	select {
	case e := <-result:
		if e == nil {
			t.Fatal("FIFO accepted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("FIFO blocked")
	}
}
