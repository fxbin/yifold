package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNativeWatchHistoryStorageReadOnly(t *testing.T) {
	fx, _ := nativeWatchStoragePlan(t)
	// One complete claim/terminal, one genuine unfinished claim, and an
	// unconfirmed directory-only tombstone in the same root.
	h, e := claimNativeSignalWatch(t.Context(), fx.State, fx.Plan)
	if e != nil {
		t.Fatal(e)
	}
	ended, e := h.Finish("cancelled")
	if e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	// New revision, same bound source. Previewing another plan changes no old receipts.
	pause, e := (Service{}).ControlNativeSignalTrack(t.Context(), fx.State, NativeSignalTrackControlRequest{MandateID: fx.Plan.MandateID, Revision: fx.Plan.Revision, Action: "pause"})
	if e != nil {
		t.Fatal(e)
	}
	resume, e := (Service{}).ControlNativeSignalTrack(t.Context(), fx.State, NativeSignalTrackControlRequest{MandateID: fx.Plan.MandateID, Revision: pause.NewRevision, Action: "resume"})
	if e != nil {
		t.Fatal(e)
	}
	p, e := (Service{}).PreviewNativeSignalWatch(t.Context(), fx.State, NativeSignalWatchRequest{MandateID: fx.Plan.MandateID, Revision: resume.NewRevision, DurationMinutes: 45, MaxChecks: 2})
	if e != nil {
		t.Fatal(e)
	}
	h2, e := claimNativeSignalWatch(t.Context(), fx.State, p)
	if e != nil {
		t.Fatal(e)
	}
	if e = h2.Close(); e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(fx.State)
	if e != nil {
		t.Fatal(e)
	}
	dangling := "watch_" + strings.Repeat("a", 64)
	if e = os.Mkdir(filepath.Join(path, dangling), 0700); e != nil {
		t.Fatal(e)
	}
	// Non-watch files must not be read or alter coverage. A watch-like malformed
	// name is recognized only as a coverage gap, never echoed as a row.
	if e = os.WriteFile(filepath.Join(path, "watch_invalid-name"), []byte("unrelated fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, fx.State)
	rows, observed, coverage, gaps, e := listNativeSignalWatchHistory(t.Context(), fx.State)
	if e != nil || observed == nil || *observed != 3 || len(rows) != 3 || coverage != "partial" || len(gaps) == 0 {
		t.Fatal(rows, observed, coverage, gaps, e)
	}
	seen := map[string]NativeSignalWatchView{}
	for _, r := range rows {
		seen[r.WatchID] = r
	}
	if !reflect.DeepEqual(seen[ended.WatchID], ended) {
		t.Fatal("ended receipt changed", seen[ended.WatchID])
	}
	if seen[p.WatchID].Status != "unconfirmed" || seen[p.WatchID].ChecksAttempted == nil || *seen[p.WatchID].ChecksAttempted != 0 {
		t.Fatal(seen[p.WatchID])
	}
	if seen[dangling].Status != "unconfirmed" || seen[dangling].StartedAt != nil {
		t.Fatal(seen[dangling])
	}
	for _, g := range gaps {
		if strings.Contains(g, path) || strings.Contains(g, "invalid-name") {
			t.Fatal("private name echoed")
		}
	}
	after := followupStateSnapshot(t, fx.State)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("read wrote state")
	}
}
func TestNativeWatchHistoryStorageBounds(t *testing.T) {
	t.Run("empty-absent", func(t *testing.T) {
		state := filepath.Join(t.TempDir(), "absent")
		rows, n, c, g, e := listNativeSignalWatchHistory(t.Context(), state)
		if e != nil || n == nil || *n != 0 || c != "complete" || len(rows) != 0 || len(g) != 0 {
			t.Fatal(rows, n, c, g, e)
		}
		if _, e = os.Lstat(state); !os.IsNotExist(e) {
			t.Fatal("read created root", e)
		}
	})
	t.Run("directory-overflow", func(t *testing.T) {
		state := t.TempDir()
		path, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
		for i := 0; i <= nativeWatchHistoryRootLimit; i++ {
			if e = os.WriteFile(filepath.Join(path, fmt.Sprintf("fixture-%04d", i)), nil, 0600); e != nil {
				t.Fatal(e)
			}
		}
		rows, n, c, g, e := listNativeSignalWatchHistory(t.Context(), state)
		if e != nil || n != nil || c != "unavailable" || len(rows) != 0 || !reflect.DeepEqual(g, []string{nativeWatchHistoryGapRootLimit}) {
			t.Fatal(rows, n, c, g, e)
		}
	})
	t.Run("candidate-overflow-recent-hint", func(t *testing.T) {
		state := t.TempDir()
		path, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
		now := time.Now().Add(-time.Hour)
		for i := 1; i <= nativeWatchHistoryCandidateLimit+2; i++ {
			n := fmt.Sprintf("watch_%064x", i)
			p := filepath.Join(path, n)
			if e = os.Mkdir(p, 0700); e != nil {
				t.Fatal(e)
			}
			at := now.Add(time.Duration(i) * time.Second)
			if e = os.Chtimes(p, at, at); e != nil {
				t.Fatal(e)
			}
		}
		rows, n, c, g, e := listNativeSignalWatchHistory(t.Context(), state)
		if e != nil || n == nil || *n != 130 || c != "partial" || len(rows) != 128 || len(g) < 2 {
			t.Fatal(len(rows), n, c, g, e)
		}
		if rows[0].WatchID != fmt.Sprintf("watch_%064x", 130) || rows[len(rows)-1].WatchID != fmt.Sprintf("watch_%064x", 3) {
			t.Fatal("mtime not deterministic", rows[0], rows[len(rows)-1])
		}
	})
	t.Run("root-symlink", func(t *testing.T) {
		state := t.TempDir()
		path, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Symlink(t.TempDir(), path); e != nil {
			t.Skip("symlinks unavailable")
		}
		rows, n, c, g, e := listNativeSignalWatchHistory(t.Context(), state)
		if e != nil || n != nil || c != "unavailable" || len(rows) != 0 || len(g) != 1 {
			t.Fatal(rows, n, c, g, e)
		}
	})
}
func TestNativeWatchHistoryPinnedChildReplacement(t *testing.T) {
	fx, _ := nativeWatchStoragePlan(t)
	h, e := claimNativeSignalWatch(t.Context(), fx.State, fx.Plan)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = h.Finish("cancelled"); e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	path, _ := assistantRoot(fx.State)
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	id := fx.Plan.WatchID
	observed, e := root.Lstat(id)
	if e != nil {
		t.Fatal(e)
	}
	// Replace an observed directory with an identical valid receipt. It must
	// not be read using the observation's old identity.
	old := filepath.Join(path, id)
	moved := filepath.Join(path, "fixture-old")
	if e = os.Rename(old, moved); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(old, 0700); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"start.json", "final.json"} {
		b, e := os.ReadFile(filepath.Join(moved, name))
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(old, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	v, e := readNativeSignalWatchPinned(t.Context(), root, path, canonical, info, id, observed)
	if e != nil || v.Status != "unconfirmed" || v.StartedAt != nil {
		t.Fatal(v, e)
	}
	// Without the old observation, the current valid cold receipt is readable.
	cold, e := readNativeSignalWatch(context.Background(), fx.State, id)
	if e != nil || cold.Status != "ended" {
		t.Fatal(cold, e)
	}
	if e = os.Rename(old, filepath.Join(path, "fixture-new")); e != nil {
		t.Fatal(e)
	}
	absent, e := readNativeSignalWatchPinned(t.Context(), root, path, canonical, info, id, observed)
	if e != nil || absent.Status != "unconfirmed" {
		t.Fatal(absent, e)
	}
	single, e := readNativeSignalWatch(t.Context(), fx.State, id)
	if e != nil || single.Status != "not_found" {
		t.Fatal(single, e)
	}
	// The original descriptor still exists, but no longer identifies the
	// current state root. Do not read the old path as the current history.
	oldRoot := path + "-fixture-old"
	if e = os.Rename(path, oldRoot); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	unknown, e := readNativeSignalWatchPinned(t.Context(), root, path, canonical, info, id, observed)
	if e != nil || unknown.Status != "unconfirmed" || unknown.StartedAt != nil {
		t.Fatal(unknown, e)
	}
}
