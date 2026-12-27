//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestProviderAdmissionPinnedFIFOChild(t *testing.T) {
	state := os.Getenv("YIFOLD_ADMISSION_PINNED_FIFO_CHILD")
	if state == "" {
		return
	}
	hash := "sha256:" + strings.Repeat("a", 64)
	profile := "sha256:" + strings.Repeat("b", 64)
	record := "sha256:" + strings.Repeat("c", 64)
	for _, kind := range []string{"admission", "evidence"} {
		root := filepath.Join(state, "workspaces", safeWorkspaceDir(hash), "provider", kind)
		if e := os.MkdirAll(root, 0700); e != nil {
			t.Fatal(e)
		}
		if e := syscall.Mkfifo(filepath.Join(root, safeWorkspaceDir(record)+".json"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := readProviderAdmissionPartitionPinned(state, hash, profile); e == nil {
		t.Fatal("FIFO decision accepted")
	}
	if _, e := readProviderAdmissionEvidencePinned(state, hash, record); e == nil {
		t.Fatal("FIFO evidence accepted")
	}
	os.Exit(76)
}
func TestProviderAdmissionPinnedFIFO(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProviderAdmissionPinnedFIFOChild$")
	cmd.Env = append(os.Environ(), "YIFOLD_ADMISSION_PINNED_FIFO_CHILD="+t.TempDir())
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 76 {
		t.Fatalf("pinned store blocked/accepted FIFO: %v %s", err, out)
	}
}
