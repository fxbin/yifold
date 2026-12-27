//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestNativeTodoStorageUnsafePaths(t *testing.T) {
	const key = "YIFOLD_NATIVE_TODO_UNSAFE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var fx nativeTodoStorageFixture
		if json.Unmarshal([]byte(raw), &fx) != nil {
			os.Exit(85)
		}
		_, _, _, readErr := readNativeTodoFile(fx.State, fx.Seed)
		if (readErr == nil) != (fx.Action == "lock-fifo") {
			os.Exit(86)
		}
		fx.Action = "add"
		if _, _, _, e := nativeTodoStorageApply(context.Background(), fx); e == nil {
			os.Exit(87)
		}
		os.Exit(79)
	}
	for _, mode := range []string{"partition-fifo", "lock-fifo", "root-symlink"} {
		t.Run(mode, func(t *testing.T) {
			fx := nativeTodoStorageSetup(t)
			if e := os.Mkdir(fx.State, 0700); e != nil {
				t.Fatal(e)
			}
			path, e := assistantRoot(fx.State)
			if e != nil {
				t.Fatal(e)
			}
			var target string
			if mode == "root-symlink" {
				target = path
				if e = os.Symlink(t.TempDir(), target); e != nil {
					t.Fatal(e)
				}
			} else {
				if e = os.Mkdir(path, 0700); e != nil {
					t.Fatal(e)
				}
				target = filepath.Join(path, fx.Seed.name())
				if mode == "lock-fifo" {
					target += ".lock"
				}
				if e = syscall.Mkfifo(target, 0600); e != nil {
					t.Fatal(e)
				}
			}
			before, e := os.Lstat(target)
			if e != nil {
				t.Fatal(e)
			}
			fx.Action = mode
			raw, e := json.Marshal(fx)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeTodoStorageUnsafePaths$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			output, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("failed to reject unsafe path without blocking: %v %s", e, output)
			}
			after, e := os.Lstat(target)
			if e != nil || !os.SameFile(before, after) {
				t.Fatal("unsafe object changed", e)
			}
		})
	}
}
