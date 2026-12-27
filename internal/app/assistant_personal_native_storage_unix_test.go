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

type nativePersonalBadPathFixture struct {
	State, Digest, Mode string
	Seed                personalFile
}

func TestNativePersonalStorageBadPathsFailClosed(t *testing.T) {
	if raw := os.Getenv("YIFOLD_NATIVE_PERSONAL_BAD_PATH"); raw != "" {
		var f nativePersonalBadPathFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(91)
		}
		seed := f.Seed
		_, _, readErr := readNativePersonalFile(f.State, seed)
		if (readErr == nil) != (f.Mode == "lock-fifo") {
			os.Exit(92)
		}
		if _, _, _, e := withNativePersonalMutation(f.State, seed, f.Digest, nativePersonalStorageAdd("must not write")); e == nil {
			os.Exit(93)
		}
		os.Exit(80)
	}
	for _, mode := range []string{"memory-fifo", "lock-fifo", "corrupt", "root-symlink"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			_, seed := nativePersonalStorageSeed(t, state, "explorer")
			_, digest, e := readNativePersonalFile(state, seed)
			if e != nil {
				t.Fatal(e)
			}
			root, e := assistantRoot(state)
			if e != nil {
				t.Fatal(e)
			}
			target := root
			var original []byte
			if mode == "root-symlink" {
				if e = os.Symlink(t.TempDir(), root); e != nil {
					t.Fatal(e)
				}
			} else {
				if e = os.Mkdir(root, 0700); e != nil {
					t.Fatal(e)
				}
				target = filepath.Join(root, seed.name())
				switch mode {
				case "memory-fifo":
					if e = syscall.Mkfifo(target, 0600); e != nil {
						t.Fatal(e)
					}
				case "lock-fifo":
					target += ".lock"
					if e = syscall.Mkfifo(target, 0600); e != nil {
						t.Fatal(e)
					}
				case "corrupt":
					original = []byte("corrupt isolated fixture")
					if e = os.WriteFile(target, original, 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			before, e := os.Lstat(target)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := json.Marshal(nativePersonalBadPathFixture{State: state, Digest: digest, Mode: mode, Seed: seed})
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativePersonalStorageBadPathsFailClosed$")
			cmd.Env = append(os.Environ(), "YIFOLD_NATIVE_PERSONAL_BAD_PATH="+string(raw))
			out, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 80 || ctx.Err() != nil {
				t.Fatalf("invalid state did not fail closed in bounded child: %v %s", e, out)
			}
			after, e := os.Lstat(target)
			if e != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatal("invalid object modified", e)
			}
			if mode == "lock-fifo" {
				if _, e = os.Lstat(filepath.Join(root, seed.name())); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("invalid lock allowed memory write", e)
				}
			} else if mode == "corrupt" {
				raw, e = os.ReadFile(target)
				if e != nil || string(raw) != string(original) {
					t.Fatal("corrupt data overwritten", e)
				}
			} else if mode == "root-symlink" {
				entries, e := os.ReadDir(root)
				if e != nil || len(entries) != 0 {
					t.Fatal("invalid root wrote through symlink", e)
				}
			}
		})
	}
}
