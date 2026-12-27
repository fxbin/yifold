package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

func nativeChatHistoryClaimFixture(t *testing.T, state string, c nativePersonalChatClaim) nativePersonalChatClaim {
	t.Helper()
	h, e := claimNativePersonalChat(t.Context(), state, c)
	if e != nil {
		t.Fatal(e)
	}
	got := h.claim
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	return got
}

func TestNativePersonalChatHistoryStorageReadOnly(t *testing.T) {
	state, c, _ := nativeChatStorageFixture(t)
	got := nativeChatHistoryClaimFixture(t, state, c)
	path, _ := assistantRoot(state)
	second := c
	second.ChatID = domain.NewID("chat")
	second.RunID = domain.NewRunID()
	second.CreatedAt = second.CreatedAt.Add(-time.Second)
	second.ValidUntil = second.CreatedAt.Add(5 * time.Minute)
	second.Synthetic = false
	earlier := nativeChatHistoryClaimFixture(t, state, second)
	// A native claim without a valid Journal is still only claim metadata.
	// A legacy CLI directory without this claim is ignored even if its Journal
	// path is not a valid directory. Non-chat names are never opened.
	for _, id := range []string{got.ChatID, domain.NewID("chat")} {
		dir := filepath.Join(path, id)
		if id != got.ChatID {
			if e := os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
		}
		// A malformed path would fail AssistantHistory, but the list must not consult it.
		if e := os.WriteFile(filepath.Join(dir, "workspaces"), []byte("synthetic not a journal"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Mkdir(filepath.Join(path, "chat_invalid-name"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(path, "fixture-ignore"), []byte("other metadata"), 0600); e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	rows, coverage, gaps, e := listNativePersonalChatHistoryClaims(t.Context(), state)
	if e != nil || coverage != "complete" || len(gaps) != 0 || !reflect.DeepEqual(rows, []nativePersonalChatClaim{got, earlier}) {
		t.Fatal("claims not recovered", coverage, gaps, len(rows), e)
	}
	if after := followupStateSnapshot(t, state); !reflect.DeepEqual(before, after) {
		t.Fatal("history scan wrote state")
	}
}

func TestNativePersonalChatHistoryStorageUnsafeCandidates(t *testing.T) {
	state, c, _ := nativeChatStorageFixture(t)
	good := nativeChatHistoryClaimFixture(t, state, c)
	path, _ := assistantRoot(state)
	goodRaw, e := os.ReadFile(filepath.Join(path, good.ChatID, nativePersonalChatClaimName))
	if e != nil {
		t.Fatal(e)
	}
	mk := func() string {
		t.Helper()
		dir := filepath.Join(path, domain.NewID("chat"))
		if e := os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		return dir
	}
	bad := mk()
	if e = os.WriteFile(filepath.Join(bad, nativePersonalChatClaimName), []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	copied := mk()
	if e = os.WriteFile(filepath.Join(copied, nativePersonalChatClaimName), goodRaw, 0600); e != nil {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" {
		shared := mk()
		if e = os.Chmod(shared, 0755); e != nil {
			t.Fatal(e)
		}
		link := filepath.Join(path, domain.NewID("chat"))
		if e = os.Symlink(mk(), link); e != nil {
			t.Fatal(e)
		}
		p := filepath.Join(mk(), nativePersonalChatClaimName)
		if e = os.WriteFile(p, goodRaw, 0644); e != nil {
			t.Fatal(e)
		}
		fifo := filepath.Join(mk(), nativePersonalChatClaimName)
		if output, e := exec.Command("mkfifo", "-m", "600", fifo).CombinedOutput(); e != nil {
			t.Fatalf("create local FIFO: %v %s", e, output)
		}
	}
	rows, coverage, gaps, e := listNativePersonalChatHistoryClaims(t.Context(), state)
	if e != nil || coverage != "partial" || !slices.Contains(gaps, nativePersonalChatHistoryGapCandidate) || !reflect.DeepEqual(rows, []nativePersonalChatClaim{good}) {
		t.Fatal("unsafe candidate leaked or accepted", len(rows), coverage, gaps, e)
	}
	for _, g := range gaps {
		if strings.Contains(g, path) || strings.Contains(g, bad) {
			t.Fatal("leaked path")
		}
	}
}

func TestNativePersonalChatHistoryStorageLimits(t *testing.T) {
	t.Run("absent-root", func(t *testing.T) {
		state := filepath.Join(t.TempDir(), "absent")
		rows, c, g, e := listNativePersonalChatHistoryClaims(t.Context(), state)
		if e != nil || c != "complete" || len(rows) != 0 || len(g) != 0 {
			t.Fatal(rows, c, g, e)
		}
		if _, e = os.Lstat(state); !os.IsNotExist(e) {
			t.Fatal("preview created root", e)
		}
	})
	t.Run("root-limit", func(t *testing.T) {
		state := t.TempDir()
		path, _ := assistantRoot(state)
		if e := os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
		for i := 0; i <= nativePersonalChatHistoryRootLimit; i++ {
			if e := os.WriteFile(filepath.Join(path, fmt.Sprintf("fixture-%04d", i)), nil, 0600); e != nil {
				t.Fatal(e)
			}
		}
		rows, c, g, e := listNativePersonalChatHistoryClaims(t.Context(), state)
		if e != nil || c != "unavailable" || len(rows) != 0 || !reflect.DeepEqual(g, []string{nativePersonalChatHistoryGapRootLimit}) {
			t.Fatal(len(rows), c, g, e)
		}
	})
	t.Run("candidate-limit", func(t *testing.T) {
		state, c, _ := nativeChatStorageFixture(t)
		old := nativeChatHistoryClaimFixture(t, state, c)
		c.ChatID = domain.NewID("chat")
		c.RunID = domain.NewRunID()
		recent := nativeChatHistoryClaimFixture(t, state, c)
		path, _ := assistantRoot(state)
		now := time.Now().Add(-time.Hour)
		oldDir := filepath.Join(path, old.ChatID)
		recentDir := filepath.Join(path, recent.ChatID)
		if e := os.Chtimes(oldDir, now, now); e != nil {
			t.Fatal(e)
		}
		for i := 1; i <= nativePersonalChatHistoryCandidateLimit; i++ {
			p := filepath.Join(path, domain.NewID("chat"))
			if e := os.Mkdir(p, 0700); e != nil {
				t.Fatal(e)
			}
			at := now.Add(time.Duration(i) * time.Second)
			if e := os.Chtimes(p, at, at); e != nil {
				t.Fatal(e)
			}
		}
		if e := os.Chtimes(recentDir, time.Now(), time.Now()); e != nil {
			t.Fatal(e)
		}
		rows, coverage, gaps, e := listNativePersonalChatHistoryClaims(t.Context(), state)
		if e != nil || coverage != "partial" || !slices.Contains(gaps, nativePersonalChatHistoryGapCandidateLimit) || !reflect.DeepEqual(rows, []nativePersonalChatClaim{recent}) {
			t.Fatal(len(rows), coverage, gaps, e)
		}
	})
	t.Run("root-symlink", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			return
		}
		state := t.TempDir()
		path, _ := assistantRoot(state)
		if e := os.Symlink(t.TempDir(), path); e != nil {
			t.Fatal(e)
		}
		rows, c, g, e := listNativePersonalChatHistoryClaims(t.Context(), state)
		if e != nil || c != "unavailable" || len(rows) != 0 || !reflect.DeepEqual(g, []string{nativePersonalChatHistoryGapRoot}) {
			t.Fatal(rows, c, g, e)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		state := filepath.Join(t.TempDir(), "absent")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, _, _, e := listNativePersonalChatHistoryClaims(ctx, state); e != context.Canceled {
			t.Fatal(e)
		}
		if _, e := os.Lstat(state); !os.IsNotExist(e) {
			t.Fatal("canceled scan wrote state")
		}
	})
}

func TestNativePersonalChatHistoryStorageIdentityReplacement(t *testing.T) {
	state, c, _ := nativeChatStorageFixture(t)
	got := nativeChatHistoryClaimFixture(t, state, c)
	path, _ := assistantRoot(state)
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	dir := filepath.Join(path, got.ChatID)
	claimPath := filepath.Join(dir, nativePersonalChatClaimName)
	initial, e := root.Lstat(got.ChatID)
	if e != nil {
		t.Fatal(e)
	}
	candidate := nativePersonalChatHistoryCandidate{got.ChatID, initial}
	ob, gap := observeNativePersonalChatHistoryCandidate(root, path, canonical, info, candidate)
	if gap != "" || !verifyNativePersonalChatHistoryObservation(root, path, canonical, info, ob) {
		t.Fatal("baseline", gap)
	}
	raw, e := os.ReadFile(claimPath)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(claimPath+".fixture", raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(claimPath+".fixture", claimPath); e != nil {
		t.Fatal(e)
	}
	if verifyNativePersonalChatHistoryObservation(root, path, canonical, info, ob) {
		t.Fatal("claim same bytes different inode accepted")
	}
	fresh, e := root.Lstat(got.ChatID)
	if e != nil {
		t.Fatal(e)
	}
	candidate = nativePersonalChatHistoryCandidate{got.ChatID, fresh}
	ob, gap = observeNativePersonalChatHistoryCandidate(root, path, canonical, info, candidate)
	if gap != "" {
		t.Fatal(gap)
	}
	if e = os.Rename(dir, dir+"-fixture"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(claimPath, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if verifyNativePersonalChatHistoryObservation(root, path, canonical, info, ob) {
		t.Fatal("same bytes different child accepted")
	}
	if _, gap = observeNativePersonalChatHistoryCandidate(root, path, canonical, info, candidate); gap != nativePersonalChatHistoryGapChanged {
		t.Fatal("identity change was not detected", gap)
	}
	// Initially empty CLI candidate must not be reported as verified absence
	// when a claim appears after its initial observation.
	cliID := domain.NewID("chat")
	cli := filepath.Join(path, cliID)
	if e = os.Mkdir(cli, 0700); e != nil {
		t.Fatal(e)
	}
	ci, e := root.Lstat(cliID)
	if e != nil {
		t.Fatal(e)
	}
	missing, mg := observeNativePersonalChatHistoryCandidate(root, path, canonical, info, nativePersonalChatHistoryCandidate{cliID, ci})
	if mg != "" || !missing.absent {
		t.Fatal("CLI true absence", mg)
	}
	if e = os.WriteFile(filepath.Join(cli, nativePersonalChatClaimName), []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	if verifyNativePersonalChatHistoryObservation(root, path, canonical, info, missing) {
		t.Fatal("new claim hidden by stale absence")
	}
	if e = os.Rename(path, path+"-fixture"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	if verifyNativePersonalChatHistoryObservation(root, path, canonical, info, ob) {
		t.Fatal("different root accepted")
	}
}
