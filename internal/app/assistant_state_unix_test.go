//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// 真实 FIFO 不接写端。子进程硬超时保证回归失败不会挂住整个测试套件。
func TestAssistantStateFIFOReadPin(t *testing.T) {
	const marker = "--assistant-state-fifo-fixture"
	const ready = "assistant-state-fifo-ready"
	if i := slices.Index(os.Args, marker); i != -1 {
		dir := os.Args[i+1]
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		info, err := root.Lstat("state.json")
		if err != nil || !info.Mode().IsRegular() {
			t.Fatal("missing initial regular fixture", err)
		}
		if err = root.Rename("state.json", "original.json"); err != nil {
			t.Fatal(err)
		}
		if err = syscall.Mkfifo(filepath.Join(dir, "state.json"), 0600); err != nil {
			t.Fatal(err)
		}
		fmt.Println(ready)
		if raw, err := readAssistantData(root, "state.json"); raw != nil || !errors.Is(err, ErrStateCorrupt) {
			t.Fatal("existing FIFO not rejected", err)
		}
		if raw, err := readAssistantDataPinned(root, "state.json", info); raw != nil || !errors.Is(err, ErrStateCorrupt) {
			t.Fatal("replacement FIFO not rejected", err)
		}
		return
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("synthetic fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestAssistantStateFIFOReadPin$", "--", marker, dir)
	output, err := cmd.CombinedOutput()
	if !bytes.Contains(output, []byte(ready)) {
		t.Fatalf("fixture never reached replacement path: %v, %s", err, output)
	}
	if err != nil || ctx.Err() != nil {
		t.Fatalf("FIFO read did not fail closed within deadline: %v, %v, %s", err, ctx.Err(), output)
	}
}
