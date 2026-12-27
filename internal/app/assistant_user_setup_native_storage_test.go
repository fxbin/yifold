//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var assistantSetupSyntheticBody = []byte("provider:\n  id: isolated-synthetic\n  model: offline-fixture\n  api_key_env: YIFOLD_TEST_NONEXISTENT\n")

func assistantSetupTestHome(t *testing.T) (home, dir, target string) {
	t.Helper()
	home, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	// The real home is not used, read, or changed.
	t.Setenv("HOME", home)
	t.Setenv("YIFOLD_HOME", filepath.Join(home, "ignored-nonexistent"))
	dir = filepath.Join(home, assistantUserSetupDir)
	target = filepath.Join(dir, assistantUserSetupName)
	return home, dir, target
}
func assistantSetupMissing(t *testing.T) string {
	t.Helper()
	v, e := observeAssistantUserSetup(t.Context())
	if e != nil || v.Status != "missing" || v.Identity == "" {
		t.Fatal(v, e)
	}
	return v.Identity
}
func assistantSetupVerify() error { return nil }
func assistantSetupNeed(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func assistantSetupCold(t *testing.T, digest, status string) {
	t.Helper()
	got, e := readAssistantUserSetupStatus(t.Context(), digest)
	if e != nil || got != status {
		t.Fatal(got, e)
	}
}

func TestAssistantUserSetupStorageFirstWriteAndCold(t *testing.T) {
	home, dir, target := assistantSetupTestHome(t)
	want := assistantUserSetupConfigDigest(assistantSetupSyntheticBody)
	before := todoReminderHistoryAcceptanceTree(t, home)
	identity := assistantSetupMissing(t)
	assistantSetupCold(t, want, "not_found")
	nativePersonalDayJourneyNoWrite(t, home, before)
	if _, e := os.Lstat(dir); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("preview created user dir", e)
	}
	got, e := createAssistantUserSetup(t.Context(), identity, assistantSetupSyntheticBody, assistantSetupVerify)
	if e != nil || got != want {
		t.Fatal(got, e)
	}
	info, e := os.Lstat(target)
	if e != nil || !assistantUserSetupFileInfo(info) {
		t.Fatal("actual config not private single link", e)
	}
	if info, e = os.Lstat(dir); e != nil || assistantUserSetupDirectoryIdentity(info, true) == "" {
		t.Fatal("actual dir not private", e)
	}
	raw, e := os.ReadFile(target)
	if e != nil || !bytes.Equal(raw, assistantSetupSyntheticBody) {
		t.Fatal("config bytes differ", e)
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 1 || entries[0].Name() != assistantUserSetupName {
		t.Fatal("stage or backup retained", e)
	}
	after := todoReminderHistoryAcceptanceTree(t, home)
	observe, e := observeAssistantUserSetup(t.Context())
	if e != nil || observe.Status != "exists" || observe.Identity != "" {
		t.Fatal(observe, e)
	}
	assistantSetupCold(t, want, "recorded")
	assistantSetupCold(t, assistantUserSetupConfigDigest([]byte("different")), "other")
	if got, e = createAssistantUserSetup(t.Context(), identity, []byte("different"), assistantSetupVerify); got != "" || e == nil {
		t.Fatal("stale review clobbered actual config", got, e)
	}
	nativePersonalDayJourneyNoWrite(t, home, after)
	t.Log("initial absent home config, explicit private exact write, no backup, cold same digest and old preview refused")
}

func TestAssistantUserSetupStorageExistingAndUnsafeNeverReadOnPreview(t *testing.T) {
	for _, mode := range []string{"existing", "root-symlink", "root-mode", "config-symlink", "config-directory", "config-fifo", "config-mode", "config-hardlink", "empty-config", "oversize-config", "root-case-alias", "config-case-alias"} {
		t.Run(mode, func(t *testing.T) {
			home, dir, target := assistantSetupTestHome(t)
			identity := assistantSetupMissing(t)
			outside, e := filepath.EvalSymlinks(t.TempDir())
			assistantSetupNeed(t, e)
			foreign := filepath.Join(outside, "foreign")
			assistantSetupNeed(t, os.WriteFile(foreign, []byte("SYNTHETIC_FOREIGN"), 0600))
			switch mode {
			case "root-symlink":
				assistantSetupNeed(t, os.Symlink(outside, dir))
			case "root-case-alias":
				assistantSetupNeed(t, os.Mkdir(filepath.Join(home, ".YiFold"), 0700))
				if _, e = os.Lstat(dir); errors.Is(e, os.ErrNotExist) {
					t.Skip("case-sensitive filesystem does not alias")
				}
			default:
				assistantSetupNeed(t, os.Mkdir(dir, 0700))
				switch mode {
				case "existing":
					assistantSetupNeed(t, os.WriteFile(target, []byte("SYNTHETIC_OTHER_CURRENT_CONFIG"), 0600))
				case "root-mode":
					assistantSetupNeed(t, os.Chmod(dir, 0755))
				case "config-symlink":
					assistantSetupNeed(t, os.Symlink(foreign, target))
				case "config-directory":
					assistantSetupNeed(t, os.Mkdir(target, 0700))
				case "config-fifo":
					assistantSetupNeed(t, syscall.Mkfifo(target, 0600))
				case "config-mode":
					assistantSetupNeed(t, os.WriteFile(target, []byte("not private"), 0644))
				case "config-hardlink":
					assistantSetupNeed(t, os.Link(foreign, target))
				case "empty-config":
					assistantSetupNeed(t, os.WriteFile(target, nil, 0600))
				case "oversize-config":
					assistantSetupNeed(t, os.WriteFile(target, []byte(strings.Repeat("x", assistantUserSetupConfigLimit+1)), 0600))
				case "config-case-alias":
					assistantSetupNeed(t, os.WriteFile(filepath.Join(dir, "Config.YAML"), assistantSetupSyntheticBody, 0600))
					if _, e = os.Lstat(target); errors.Is(e, os.ErrNotExist) {
						t.Skip("case-sensitive filesystem does not alias")
					}
				}
			}
			// Snapshot special FIFO via Lstat; no file body open (would block).
			if mode == "config-fifo" {
				v, e := observeAssistantUserSetup(t.Context())
				if e != nil || v.Status != "unavailable" || v.Identity != "" {
					t.Fatal(v, e)
				}
				assistantSetupCold(t, assistantUserSetupConfigDigest(assistantSetupSyntheticBody), "unconfirmed")
				if _, e = createAssistantUserSetup(t.Context(), identity, assistantSetupSyntheticBody, assistantSetupVerify); e == nil {
					t.Fatal("FIFO config overwritten")
				}
				a, e := os.Lstat(target)
				if e != nil || a.Mode()&os.ModeNamedPipe == 0 {
					t.Fatal("FIFO changed", e)
				}
				return
			}
			before := todoReminderHistoryAcceptanceTree(t, home)
			outsideBefore := todoReminderHistoryAcceptanceTree(t, outside)
			v, e := observeAssistantUserSetup(t.Context())
			want := "unavailable"
			if mode == "existing" {
				want = "exists"
			}
			if e != nil || v.Status != want || v.Identity != "" {
				t.Fatal(v, e, want)
			}
			cold := "unconfirmed"
			if mode == "existing" {
				cold = "other"
			}
			assistantSetupCold(t, assistantUserSetupConfigDigest(assistantSetupSyntheticBody), cold)
			if got, e := createAssistantUserSetup(t.Context(), identity, assistantSetupSyntheticBody, assistantSetupVerify); e == nil || got != "" {
				t.Fatal("unsafe existing target permitted", got, e)
			}
			nativePersonalDayJourneyNoWrite(t, home, before)
			nativePersonalDayJourneyNoWrite(t, outside, outsideBefore)
		})
	}
}

func TestAssistantUserSetupStorageDirectoryAndProofDrift(t *testing.T) {
	for _, mode := range []string{"changed-home", "changed-existing-child", "new-directory", "unsafe-home", "expired-proof", "root-replaced-before-link", "competing-target-before-link"} {
		t.Run(mode, func(t *testing.T) {
			home, dir, target := assistantSetupTestHome(t)
			if mode != "new-directory" && mode != "unsafe-home" {
				assistantSetupNeed(t, os.Mkdir(dir, 0700))
			}
			identity := assistantSetupMissing(t)
			var alternate string
			switch mode {
			case "changed-home":
				alternate, e := filepath.EvalSymlinks(t.TempDir())
				assistantSetupNeed(t, e)
				t.Setenv("HOME", alternate)
				home = alternate
			case "changed-existing-child":
				assistantSetupNeed(t, os.Rename(dir, filepath.Join(home, "retired-dir")))
				assistantSetupNeed(t, os.Mkdir(dir, 0700))
			case "new-directory":
				assistantSetupNeed(t, os.Mkdir(dir, 0700))
			case "unsafe-home":
				assistantSetupNeed(t, os.Chmod(home, 0777))
				t.Cleanup(func() { _ = os.Chmod(home, 0700) })
			}
			before := todoReminderHistoryAcceptanceTree(t, home)
			if mode == "root-replaced-before-link" {
				var e error
				alternate, e = filepath.EvalSymlinks(t.TempDir())
				assistantSetupNeed(t, e)
			}
			calls := 0
			verify := func() error {
				calls++
				if mode == "expired-proof" && calls >= 3 {
					return ErrTaskConflict
				}
				if calls == 4 {
					switch mode {
					case "root-replaced-before-link":
						assistantSetupNeed(t, os.Rename(dir, filepath.Join(home, "retired-dir")))
						assistantSetupNeed(t, os.Symlink(alternate, dir))
					case "competing-target-before-link":
						assistantSetupNeed(t, os.WriteFile(target, []byte("SYNTHETIC_COMPETING_CONFIG"), 0600))
					}
				}
				return nil
			}
			if got, e := createAssistantUserSetup(t.Context(), identity, assistantSetupSyntheticBody, verify); e == nil || got != "" {
				t.Fatal("stale identity/proof did not reject", got, e, calls)
			}
			switch mode {
			case "root-replaced-before-link":
				entries, e := os.ReadDir(alternate)
				if e != nil || len(entries) != 0 {
					t.Fatal("outside root changed", e)
				}
				entries, e = os.ReadDir(filepath.Join(home, "retired-dir"))
				if e != nil || len(entries) != 0 {
					t.Fatal("retired original stage orphaned", e)
				}
			case "competing-target-before-link":
				raw, e := os.ReadFile(target)
				if e != nil || !bytes.Equal(raw, []byte("SYNTHETIC_COMPETING_CONFIG")) {
					t.Fatal("competing target overwritten", e)
				}
				entries, e := os.ReadDir(dir)
				if e != nil || len(entries) != 1 {
					t.Fatal("unexpected stage/backup", e)
				}
			default:
				nativePersonalDayJourneyNoWrite(t, home, before)
			}
		})
	}
}

func TestAssistantUserSetupStorageOldMissingReviewAfterActualRemoval(t *testing.T) {
	home, dir, target := assistantSetupTestHome(t)
	assistantSetupNeed(t, os.Mkdir(dir, 0700))
	beforeTime := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	assistantSetupNeed(t, os.Chtimes(dir, beforeTime, beforeTime))
	identity := assistantSetupMissing(t)
	got, e := createAssistantUserSetup(t.Context(), identity, assistantSetupSyntheticBody, assistantSetupVerify)
	if e != nil || got != assistantUserSetupConfigDigest(assistantSetupSyntheticBody) {
		t.Fatal(got, e)
	}
	// An independent explicit local removal returns the name to absence,
	// but not the same directory modification observation.
	assistantSetupNeed(t, os.Remove(target))
	before := todoReminderHistoryAcceptanceTree(t, home)
	if fresh := assistantSetupMissing(t); fresh == identity {
		t.Fatal("old absence token recurred")
	}
	if got, e = createAssistantUserSetup(t.Context(), identity, assistantSetupSyntheticBody, assistantSetupVerify); e == nil || got != "" {
		t.Fatal("old review re-published after actual removal", got, e)
	}
	nativePersonalDayJourneyNoWrite(t, home, before)
}

func TestAssistantUserSetupStorageContendedOnce(t *testing.T) {
	home, dir, target := assistantSetupTestHome(t)
	// Existing empty private config directory allows each writer to compete
	// for the exact final no-replace path, not merely mkdir.
	assistantSetupNeed(t, os.Mkdir(dir, 0700))
	identity := assistantSetupMissing(t)
	type result struct {
		digest string
		err    error
		body   []byte
	}
	got := make(chan result, 12)
	ready := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := append(bytes.Clone(assistantSetupSyntheticBody), byte('A'+i))
			<-ready
			d, e := createAssistantUserSetup(t.Context(), identity, body, assistantSetupVerify)
			got <- result{d, e, body}
		}(i)
	}
	close(ready)
	wg.Wait()
	close(got)
	var winner []byte
	n := 0
	for r := range got {
		if r.err == nil {
			n++
			if r.digest != assistantUserSetupConfigDigest(r.body) {
				t.Fatal("winner reported wrong digest")
			}
			winner = r.body
		} else if r.digest != "" {
			t.Fatal("failure exposed success digest")
		}
	}
	raw, e := os.ReadFile(target)
	if e != nil || n != 1 || !bytes.Equal(raw, winner) {
		t.Fatal("actual exclusive publish incorrect", n, e)
	}
	before := todoReminderHistoryAcceptanceTree(t, home)
	assistantSetupCold(t, assistantUserSetupConfigDigest(winner), "recorded")
	nativePersonalDayJourneyNoWrite(t, home, before)
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 1 {
		t.Fatal("leftover competing stage", e)
	}
	t.Log("12 independently reviewed contenders, one exact durable winner, all other stages removed")
}

func TestAssistantUserSetupStorageChildDiscardedResponse(t *testing.T) {
	if os.Getenv("YIFOLD_SETUP_SYNTHETIC_CHILD") == "1" {
		identity := assistantSetupMissing(t)
		got, e := createAssistantUserSetup(t.Context(), identity, assistantSetupSyntheticBody, assistantSetupVerify)
		if e != nil || got != assistantUserSetupConfigDigest(assistantSetupSyntheticBody) {
			os.Exit(78)
		}
		// True child process dies after successful publication before a
		// caller receives a receipt. Not a claim of an earlier crash window.
		os.Exit(79)
	}
	// Child cannot use assistantSetupMissing's normal per-test HOME creation;
	// set its exact synthetic home explicitly and use this same actual path.
	home, dir, target := assistantSetupTestHome(t)
	exe, e := os.Executable()
	assistantSetupNeed(t, e)
	cmd := exec.Command(exe, "-test.run=^TestAssistantUserSetupStorageChildDiscardedResponse$")
	cmd.Env = []string{"HOME=" + home, "YIFOLD_SETUP_SYNTHETIC_CHILD=1", "PATH=/usr/bin:/bin"}
	if out, e := cmd.CombinedOutput(); e == nil {
		t.Fatal("child did not actually exit79", string(out))
	} else if x, ok := e.(*exec.ExitError); !ok || x.ExitCode() != 79 {
		t.Fatal("wrong child exit", e, string(out))
	}
	raw, e := os.ReadFile(target)
	if e != nil || !reflect.DeepEqual(raw, assistantSetupSyntheticBody) {
		t.Fatal("actual child config not found", e)
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 1 {
		t.Fatal("child cleanup not durable", e)
	}
	before := todoReminderHistoryAcceptanceTree(t, home)
	assistantSetupCold(t, assistantUserSetupConfigDigest(assistantSetupSyntheticBody), "recorded")
	nativePersonalDayJourneyNoWrite(t, home, before)
	t.Log("true child exit79 after publication; independent cold exact bytes only, no retry")
}

func TestAssistantUserSetupStorageCancelledAndInvalidProof(t *testing.T) {
	home, _, _ := assistantSetupTestHome(t)
	identity := assistantSetupMissing(t)
	before := todoReminderHistoryAcceptanceTree(t, home)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := observeAssistantUserSetup(ctx); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := readAssistantUserSetupStatus(ctx, assistantUserSetupConfigDigest(assistantSetupSyntheticBody)); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := createAssistantUserSetup(ctx, identity, assistantSetupSyntheticBody, assistantSetupVerify); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		proof string
		body  []byte
		v     func() error
	}{{"bad", assistantSetupSyntheticBody, assistantSetupVerify}, {identity, nil, assistantSetupVerify}, {identity, []byte(strings.Repeat("x", assistantUserSetupConfigLimit+1)), assistantSetupVerify}, {identity, assistantSetupSyntheticBody, nil}} {
		if got, e := createAssistantUserSetup(t.Context(), tc.proof, tc.body, tc.v); e == nil || got != "" {
			t.Fatal("invalid confirmed publication", got, e)
		}
	}
	nativePersonalDayJourneyNoWrite(t, home, before)
}
