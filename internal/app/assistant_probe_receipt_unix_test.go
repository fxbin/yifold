//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAssistantProbeReceiptFIFOReplacementChild(t *testing.T) {
	path := os.Getenv("YIFOLD_PROBE_RECEIPT_FIFO_CHILD")
	if path == "" {
		return
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := "claim.json"
	if err = os.WriteFile(filepath.Join(path, name), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := root.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err = syscall.Mkfifo(filepath.Join(path, name), 0600); err != nil {
		t.Fatal(err)
	}
	// No writer exists. The same production pin helper must reject rather than block in Open.
	if _, err = readAssistantProbeBytesPinned(root, name, info); err == nil {
		t.Fatal("FIFO replacement accepted")
	}
	os.Exit(74)
}

func TestAssistantProbeReceiptFIFOReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAssistantProbeReceiptFIFOReplacementChild$")
	cmd.Env = append(os.Environ(), "YIFOLD_PROBE_RECEIPT_FIFO_CHILD="+t.TempDir())
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 74 {
		t.Fatalf("pinned reader blocked/accepted replaced FIFO: %v %s", err, out)
	}
}
