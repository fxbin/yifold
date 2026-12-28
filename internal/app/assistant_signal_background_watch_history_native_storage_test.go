//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func signalBackgroundHistoryNeed(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func signalBackgroundHistorySecondActual(t *testing.T, state string) signalBackgroundStorageFixture {
	t.Helper()
	ctx := t.Context()
	svc := Service{}
	req := NativePublicSourceRequest{URL: "https://example.org/second", Match: "second", Kind: "signal", AllowPublicRead: true}
	read := func(context.Context, string) ([]byte, error) { return []byte("second February"), nil }
	preview, e := previewNativePublicSource(ctx, state, req, read)
	signalBackgroundHistoryNeed(t, e)
	r, e := confirmNativePublicSource(ctx, state, NativePublicSourceConfirmRequest{req, preview.BaseDigest, preview.SourceDigest, preview.ReviewDigest}, read)
	signalBackgroundHistoryNeed(t, e)
	q := NativeSignalTrackRequest{BaseDigest: r.NewDigest, RecordID: r.RecordID, Title: "second fixture", Match: "second", EveryMinutes: 15, DurationHours: 3, Checks: 3}
	p, e := svc.PreviewNativeSignalTrack(ctx, state, q)
	signalBackgroundHistoryNeed(t, e)
	m, e := svc.ConfirmNativeSignalTrack(ctx, state, NativeSignalTrackConfirmRequest{q, p.MandateID, *p.CreatedAt, *p.Until, *p.ValidUntil, p.ReviewDigest})
	signalBackgroundHistoryNeed(t, e)
	w, e := svc.PreviewNativeSignalWatch(ctx, state, NativeSignalWatchRequest{MandateID: m.MandateID, Revision: m.Revision, DurationMinutes: 45, MaxChecks: 1})
	signalBackgroundHistoryNeed(t, e)
	outer, e := nativeSignalBackgroundWatchReviewDigest(nativeSignalBackgroundWatchGrantFromPlan(w))
	signalBackgroundHistoryNeed(t, e)
	return signalBackgroundStorageFixture{State: state, Plan: w, Outer: outer}
}
func TestNativeSignalBackgroundWatchHistoryStorageMissingAndActualGlobal(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	before := todoReminderHistoryAcceptanceTree(t, state)
	rows, coverage, gaps, e := listNativeSignalBackgroundWatchHistory(ctx, state)
	if e != nil || coverage != "complete" || len(rows) != 0 || len(gaps) != 0 {
		t.Fatal(rows, coverage, gaps, e)
	}
	nativePersonalDayJourneyNoWrite(t, state, before)
	f := signalBackgroundStorageSetup(t)
	l, e := f.reserve(ctx)
	signalBackgroundHistoryNeed(t, e)
	// Move original mandate revision after a real launch-only receipt. Historical
	// list never reconstructs the current mandate or tries to execute this grant.
	p, e := (Service{}).ControlNativeSignalTrack(ctx, f.State, NativeSignalTrackControlRequest{f.Plan.MandateID, f.Plan.Revision, "pause"})
	signalBackgroundHistoryNeed(t, e)
	if p.Status != "applied" {
		t.Fatal(p.Status)
	}
	second := signalBackgroundHistorySecondActual(t, f.State)
	l2, e := second.reserve(ctx)
	signalBackgroundHistoryNeed(t, e)
	h, e := second.consume(ctx, l2)
	signalBackgroundHistoryNeed(t, e)
	signalBackgroundHistoryNeed(t, h.Close())
	if f.Plan.MandateID == second.Plan.MandateID {
		t.Fatal("not independent mandates")
	}
	// Current mandate/memory and absent inner watch are intentionally not read.
	before = todoReminderHistoryAcceptanceTree(t, f.State)
	rows, coverage, gaps, e = listNativeSignalBackgroundWatchHistory(ctx, f.State)
	if e != nil || coverage != "complete" || len(rows) != 2 || len(gaps) != 0 {
		t.Fatal(len(rows), coverage, gaps, e)
	}
	got := map[string]nativeSignalBackgroundWatchLaunch{}
	for _, v := range rows {
		got[v.Grant.WatchID] = v
	}
	if !reflect.DeepEqual(got[l.Grant.WatchID], l) || !reflect.DeepEqual(got[l2.Grant.WatchID], l2) {
		t.Fatal("not both exact original launch facts")
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	// Poison unrelated and inner entries with nonregular paths: no open/body.
	root := f.path(t)
	signalBackgroundHistoryNeed(t, os.Mkdir(filepath.Join(root, l2.Grant.WatchID), 0700))
	signalBackgroundHistoryNeed(t, syscall.Mkfifo(filepath.Join(root, l2.Grant.WatchID, "start.json"), 0600))
	signalBackgroundHistoryNeed(t, syscall.Mkfifo(filepath.Join(root, "unrelated-fifo"), 0600))
	rows, coverage, gaps, e = listNativeSignalBackgroundWatchHistory(ctx, f.State)
	if e != nil || coverage != "complete" || len(rows) != 2 || len(gaps) != 0 {
		t.Fatal(len(rows), coverage, gaps, e)
	}
}
func TestNativeSignalBackgroundWatchHistoryStorageMalformedAliasOrphan(t *testing.T) {
	for _, mode := range []string{"alias", "orphan", "hardlink", "malformed", "cross-body", "bad-consume"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			f := signalBackgroundStorageSetup(t)
			l, e := f.reserve(ctx)
			signalBackgroundHistoryNeed(t, e)
			path := f.path(t)
			ln := nativeSignalBackgroundWatchLaunchName(f.Plan.WatchID)
			cn := nativeSignalBackgroundWatchConsumeName(f.Plan.WatchID)
			switch mode {
			case "alias":
				signalBackgroundHistoryNeed(t, os.Rename(filepath.Join(path, ln), filepath.Join(path, strings.ToUpper(ln))))
			case "orphan":
				signalBackgroundHistoryNeed(t, os.Remove(filepath.Join(path, ln)))
				signalBackgroundHistoryNeed(t, os.WriteFile(filepath.Join(path, cn), []byte("partial"), 0600))
			case "hardlink":
				signalBackgroundHistoryNeed(t, os.Link(filepath.Join(path, ln), filepath.Join(path, "other-copy")))
			case "malformed":
				signalBackgroundHistoryNeed(t, os.WriteFile(filepath.Join(path, ln), []byte("corrupt"), 0600))
			case "bad-consume":
				signalBackgroundHistoryNeed(t, os.WriteFile(filepath.Join(path, cn), []byte("wrong"), 0600))
			case "cross-body":
				signalBackgroundHistoryNeed(t, os.Remove(filepath.Join(path, ln)))
				root, _, e := openAssistantProbeRoot(path)
				signalBackgroundHistoryNeed(t, e)
				defer root.Close()
				other := "watch_" + strings.Repeat("e", 64)
				_, e = writeAssistantProbeRecord(root, nativeSignalBackgroundWatchLaunchName(other), l)
				signalBackgroundHistoryNeed(t, e)
			}
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			rows, coverage, gaps, e := listNativeSignalBackgroundWatchHistory(ctx, f.State)
			if e != nil || coverage != "partial" || len(rows) != 0 || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidate) {
				t.Fatal(len(rows), coverage, gaps, e)
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}
func TestNativeSignalBackgroundWatchHistoryStorageLimits(t *testing.T) {
	t.Run("candidates", func(t *testing.T) {
		f := signalBackgroundStorageSetup(t)
		l, e := f.reserve(t.Context())
		signalBackgroundHistoryNeed(t, e)
		path := f.path(t)
		root, _, e := openAssistantProbeRoot(path)
		signalBackgroundHistoryNeed(t, e)
		defer root.Close()
		canonical, e := canonicalNativePersonalRoot(path)
		signalBackgroundHistoryNeed(t, e)
		// Structurally valid synthetic receipt metadata for bound test only; no
		// claim of real original mandate or any model/public read for these rows.
		for i := 0; i < 128; i++ {
			x := l
			x.Grant.Revision = uint64(i + 2)
			x.Grant.WatchID, e = nativeSignalWatchID(canonical, x.Grant.MandateID, x.Grant.Revision)
			signalBackgroundHistoryNeed(t, e)
			x.ReviewDigest, e = nativeSignalBackgroundWatchReviewDigest(x.Grant)
			signalBackgroundHistoryNeed(t, e)
			x.LaunchDigest, e = nativeSignalBackgroundWatchLaunchDigest(x)
			signalBackgroundHistoryNeed(t, e)
			_, e = writeAssistantProbeRecord(root, nativeSignalBackgroundWatchLaunchName(x.Grant.WatchID), x)
			signalBackgroundHistoryNeed(t, e)
		}
		rows, coverage, gaps, e := listNativeSignalBackgroundWatchHistory(t.Context(), f.State)
		if e != nil || coverage != "partial" || len(rows) != 128 || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidateLimit) {
			t.Fatal(len(rows), coverage, gaps, e)
		}
	})
	t.Run("root", func(t *testing.T) {
		f := signalBackgroundStorageSetup(t)
		path := f.path(t)
		for i := 0; i <= 4096; i++ {
			signalBackgroundHistoryNeed(t, os.WriteFile(filepath.Join(path, fmt.Sprintf("noise-%04d", i)), nil, 0600))
		}
		rows, coverage, gaps, e := listNativeSignalBackgroundWatchHistory(t.Context(), f.State)
		if e != nil || coverage != "unavailable" || len(rows) != 0 || !slices.Contains(gaps, nativeTodoReminderHistoryGapRootLimit) {
			t.Fatal(len(rows), coverage, gaps, e)
		}
	})
}
func TestNativeSignalBackgroundWatchHistoryStoragePinnedDriftAndCancel(t *testing.T) {
	for _, mode := range []string{"same-bytes", "new-consume", "alias-appears", "root", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := signalBackgroundStorageSetup(t)
			_, e := f.reserve(t.Context())
			signalBackgroundHistoryNeed(t, e)
			path := f.path(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			mutated := false
			rows, coverage, gaps, e := listNativeSignalBackgroundWatchHistoryIndex(ctx, f.State, func(a *nativeTodoReminderBackgroundAnchor, c nativeSignalBackgroundHistoryCandidate) (nativeSignalBackgroundHistoryObservation, string) {
				ob, gap := observeNativeSignalBackgroundWatchHistory(a, c)
				if gap != "" {
					t.Fatal(gap)
				}
				mutated = true
				ln := filepath.Join(path, nativeSignalBackgroundWatchLaunchName(c.id))
				switch mode {
				case "same-bytes":
					raw, e := os.ReadFile(ln)
					signalBackgroundHistoryNeed(t, e)
					signalBackgroundHistoryNeed(t, os.Rename(ln, ln+".retired"))
					signalBackgroundHistoryNeed(t, os.WriteFile(ln, raw, 0600))
				case "new-consume":
					signalBackgroundHistoryNeed(t, os.WriteFile(filepath.Join(path, nativeSignalBackgroundWatchConsumeName(c.id)), []byte("new"), 0600))
				case "alias-appears":
					signalBackgroundHistoryNeed(t, os.Rename(ln, filepath.Join(path, strings.ToUpper(filepath.Base(ln)))))
				case "root":
					signalBackgroundHistoryNeed(t, os.Rename(path, path+".retired"))
					signalBackgroundHistoryNeed(t, os.Mkdir(path, 0700))
				case "cancel":
					cancel()
				}
				return ob, gap
			})
			if !mutated {
				t.Fatal("no actual observation")
			}
			if mode == "cancel" {
				if !errors.Is(e, context.Canceled) {
					t.Fatal(e)
				}
				return
			}
			if mode == "root" {
				if e != nil || coverage != "unavailable" || len(rows) != 0 {
					t.Fatal(len(rows), coverage, gaps, e)
				}
				return
			}
			if e != nil || coverage != "partial" || len(rows) != 0 || !slices.Contains(gaps, nativeTodoReminderHistoryGapChanged) {
				t.Fatal(len(rows), coverage, gaps, e)
			}
		})
	}
}
