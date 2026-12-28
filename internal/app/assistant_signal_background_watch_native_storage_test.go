//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

type signalBackgroundStorageFixture struct {
	State, Outer, Mode string
	Plan               NativeSignalWatchPreview
	Launch             nativeSignalBackgroundWatchLaunch
}

func signalBackgroundStorageSetup(t *testing.T) signalBackgroundStorageFixture {
	t.Helper()
	state, v := nativeActionFixture(t)
	p, e := (Service{}).PreviewNativeSignalWatch(t.Context(), state, NativeSignalWatchRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 45, MaxChecks: 1})
	if e != nil {
		t.Fatal(e)
	}
	outer, e := nativeSignalBackgroundWatchReviewDigest(nativeSignalBackgroundWatchGrantFromPlan(p))
	if e != nil {
		t.Fatal(e)
	}
	return signalBackgroundStorageFixture{State: state, Plan: p, Outer: outer}
}
func (f signalBackgroundStorageFixture) reserve(ctx context.Context) (nativeSignalBackgroundWatchLaunch, error) {
	return reserveNativeSignalBackgroundWatchLaunch(ctx, f.State, f.Plan, f.Outer, time.Now)
}
func (f signalBackgroundStorageFixture) consume(ctx context.Context, l nativeSignalBackgroundWatchLaunch) (*nativeSignalBackgroundWatchLaunchHandle, error) {
	return consumeNativeSignalBackgroundWatchLaunch(ctx, f.State, f.Plan.MandateID, f.Plan.Revision, f.Plan.WatchID, f.Outer, l.LaunchDigest, time.Now)
}
func (f signalBackgroundStorageFixture) cold(ctx context.Context) (nativeSignalBackgroundWatchLaunch, bool, bool, NativeSignalWatchView, error) {
	return readNativeSignalBackgroundWatchStatus(ctx, f.State, f.Plan.MandateID, f.Plan.Revision, f.Plan.WatchID)
}
func (f signalBackgroundStorageFixture) path(t *testing.T) string {
	t.Helper()
	path, e := assistantRoot(f.State)
	if e != nil {
		t.Fatal(e)
	}
	return path
}
func TestNativeSignalBackgroundWatchStorageExactOneClaim(t *testing.T) {
	f := signalBackgroundStorageSetup(t)
	ctx := t.Context()
	root := f.path(t)
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	if _, found, c, _, e := f.cold(ctx); e != nil || found || c {
		t.Fatal(found, c, e)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	l, e := f.reserve(ctx)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(root, nativeSignalBackgroundWatchLaunchName(f.Plan.WatchID)))
	if e != nil || bytes.Contains(raw, []byte(f.Plan.SourceURL)) || bytes.Contains(raw, []byte(f.Plan.Match)) {
		t.Fatal("source body copied or read failed", e)
	}
	if got, found, c, v, e := f.cold(ctx); e != nil || !found || c || v.Status != "not_found" || !reflect.DeepEqual(got, l) {
		t.Fatal(found, c, v.Status, e)
	}
	if bg, e := nativeSignalWatchIsBackground(ctx, f.State, f.Plan.WatchID); e != nil || !bg {
		t.Fatal(bg, e)
	}
	if old, e := claimNativeSignalWatch(ctx, f.State, f.Plan); e == nil {
		_ = old.Close()
		t.Fatal("foreground reclaimed background original")
	}
	if _, e = f.reserve(ctx); e == nil {
		t.Fatal("launch replay")
	}
	h, e := f.consume(ctx, l)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	if other, e := f.consume(ctx, l); e == nil {
		_ = other.Close()
		t.Fatal("consume replay")
	}
	if _, found, c, v, e := f.cold(ctx); e != nil || !found || !c || v.Status != "not_found" {
		t.Fatal(found, c, v.Status, e)
	}
	w, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	if other, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h); e == nil {
		_ = other.Close()
		t.Fatal("handle replay")
	}
	if w.claim.ReviewDigest != f.Outer || w.claim.ReviewDigest == f.Plan.ReviewDigest {
		t.Fatal("inner proof exposed")
	}
	if e = w.BeginRound(ctx, f.Plan.Revision); e != nil {
		t.Fatal(e)
	}
	calls := 0
	receipt, e := checkNativeSignalTrack(ctx, f.State, NativeSignalTrackCheckRequest{MandateID: f.Plan.MandateID, Revision: f.Plan.Revision, AllowPublicRead: true}, time.Now, func(_ context.Context, url string) ([]byte, error) {
		if e := w.VerifyRound(); e != nil {
			return nil, e
		}
		if url != f.Plan.SourceURL {
			t.Fatal("wrong URL")
		}
		calls++
		return []byte("notice January"), nil
	})
	if e != nil || receipt.Status != "applied" || calls != 1 {
		t.Fatal(receipt.Status, calls, e)
	}
	if e = w.FinishRound(ctx, receipt); e != nil {
		t.Fatal(e)
	}
	if e = w.BeginRound(ctx, receipt.NewRevision); e == nil {
		t.Fatal("second check allowed")
	}
	// A rejected attempted second reservation deliberately marks the handle
	// unknown; a cold terminal is only asserted in the untouched single path.
	if w.attempted != 1 || w.confirmed != 1 || calls != 1 {
		t.Fatal("budget breached")
	}
}
func TestNativeSignalBackgroundWatchStorageActualTerminal(t *testing.T) {
	f := signalBackgroundStorageSetup(t)
	ctx := t.Context()
	l, e := f.reserve(ctx)
	if e != nil {
		t.Fatal(e)
	}
	h, e := f.consume(ctx, l)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	w, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	if e = w.BeginRound(ctx, f.Plan.Revision); e != nil {
		t.Fatal(e)
	}
	receipt, e := nativeWatchStorageTick(ctx, nativeWatchStorageFixture{State: f.State, Plan: f.Plan}, w, false)
	if e != nil || receipt.Status != "applied" {
		t.Fatal(receipt.Status, e)
	}
	if e = w.FinishRound(ctx, receipt); e != nil {
		t.Fatal(e)
	}
	terminal, e := w.Finish("budget")
	if e != nil || terminal.Status != "ended" || terminal.ReviewDigest != f.Outer || terminal.ChecksConfirmed == nil || *terminal.ChecksConfirmed != 1 {
		t.Fatal(terminal, e)
	}
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	got, found, c, v, e := f.cold(ctx)
	if e != nil || !found || !c || !reflect.DeepEqual(got, l) || !reflect.DeepEqual(v, terminal) {
		t.Fatal(found, c, v, e)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
}
func TestNativeSignalBackgroundWatchStorageExclusiveAndForegroundOwner(t *testing.T) {
	t.Run("foreground first", func(t *testing.T) {
		f := signalBackgroundStorageSetup(t)
		w, e := claimNativeSignalWatch(t.Context(), f.State, f.Plan)
		if e != nil {
			t.Fatal(e)
		}
		defer w.Close()
		before := todoReminderHistoryAcceptanceTree(t, f.State)
		if _, e = f.reserve(t.Context()); e == nil {
			t.Fatal("background accepted old foreground slot")
		}
		nativePersonalDayJourneyNoWrite(t, f.State, before)
	})
	f := signalBackgroundStorageSetup(t)
	ctx := t.Context()
	var wins atomic.Int32
	var wg sync.WaitGroup
	var l nativeSignalBackgroundWatchLaunch
	var mu sync.Mutex
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, e := f.reserve(ctx)
			if e == nil {
				wins.Add(1)
				mu.Lock()
				l = got
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("launch wins", wins.Load())
	}
	wins.Store(0)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h, e := f.consume(ctx, l)
			if e == nil {
				wins.Add(1)
				_ = h.Close()
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("consume wins", wins.Load())
	}
}
func TestNativeSignalBackgroundWatchStorageDriftAndInvalid(t *testing.T) {
	for _, mode := range []string{"wrong-proof", "max2", "expired", "orphan", "hardlink-source", "same-bytes-launch", "root"} {
		t.Run(mode, func(t *testing.T) {
			f := signalBackgroundStorageSetup(t)
			ctx := t.Context()
			path := f.path(t)
			switch mode {
			case "wrong-proof":
				f.Outer = f.Plan.ReviewDigest
			case "max2":
				f.Plan.MaxChecks = 2
			case "expired":
				if _, e := reserveNativeSignalBackgroundWatchLaunch(ctx, f.State, f.Plan, f.Outer, func() time.Time { return f.Plan.ValidUntil }); e == nil {
					t.Fatal("expired")
				}
				return
			case "orphan":
				if e := os.WriteFile(filepath.Join(path, nativeSignalBackgroundWatchConsumeName(f.Plan.WatchID)), []byte("partial"), 0600); e != nil {
					t.Fatal(e)
				}
			case "hardlink-source":
				_, seed, e := nativePersonalMemoryScope(f.State, "explorer")
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Link(filepath.Join(path, seed.name()), filepath.Join(path, "other-copy")); e != nil {
					t.Fatal(e)
				}
			default:
				l, e := f.reserve(ctx)
				if e != nil {
					t.Fatal(e)
				}
				h, e := f.consume(ctx, l)
				if e != nil {
					t.Fatal(e)
				}
				defer h.Close()
				if mode == "same-bytes-launch" {
					n := filepath.Join(path, nativeSignalBackgroundWatchLaunchName(f.Plan.WatchID))
					raw, e := os.ReadFile(n)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(n, n+".old"); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(n, raw, 0600); e != nil {
						t.Fatal(e)
					}
				} else {
					if e = os.Rename(path, path+".old"); e != nil {
						t.Fatal(e)
					}
					if e = os.Mkdir(path, 0700); e != nil {
						t.Fatal(e)
					}
				}
				if w, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h); e == nil {
					_ = w.Close()
					t.Fatal("replaced anchor accepted")
				}
				if _, e = os.Lstat(filepath.Join(path, f.Plan.WatchID)); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("unexpected new watch", e)
				}
				return
			}
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			if _, e := f.reserve(ctx); e == nil {
				t.Fatal(mode, "accepted")
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}
func TestNativeSignalBackgroundWatchStorageRealProcessUnknown(t *testing.T) {
	const key = "YIFOLD_SIGNAL_BACKGROUND_WATCH_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var f signalBackgroundStorageFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(80)
		}
		l, e := f.reserve(context.Background())
		if e != nil {
			os.Exit(81)
		}
		if f.Mode == "consume" {
			if _, e = f.consume(context.Background(), l); e != nil {
				os.Exit(82)
			}
		}
		os.Exit(79)
	}
	for _, mode := range []string{"launch", "consume"} {
		t.Run(mode, func(t *testing.T) {
			f := signalBackgroundStorageSetup(t)
			f.Mode = mode
			raw, e := json.Marshal(f)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeSignalBackgroundWatchStorageRealProcessUnknown$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			b, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("%v %s", e, b)
			}
			l, found, c, v, e := f.cold(ctx)
			if e != nil || !found || c != (mode == "consume") || v.Status != "not_found" {
				t.Fatal(found, c, v.Status, e)
			}
			if _, e = f.reserve(ctx); e == nil {
				t.Fatal("relaunch after crash")
			}
			if mode == "consume" {
				if h, e := f.consume(ctx, l); e == nil {
					_ = h.Close()
					t.Fatal("consume replay after child crash")
				}
			}
			if w, e := claimNativeSignalWatch(ctx, f.State, f.Plan); e == nil {
				_ = w.Close()
				t.Fatal("foreground launch escape")
			}
		})
	}
}

// The borrowed root must be the exact OS object opened by each original
// storage operation, not a separate check against the expected path.
func TestNativeSignalBackgroundWatchStorageBorrowedRootGuards(t *testing.T) {
	ctx := t.Context()
	f := signalBackgroundStorageSetup(t)
	l, e := f.reserve(ctx)
	if e != nil {
		t.Fatal(e)
	}
	h, e := f.consume(ctx, l)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	other := signalBackgroundStorageSetup(t)
	_, seed, e := nativePersonalMemoryScope(other.State, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	ownBefore := todoReminderHistoryAcceptanceTree(t, f.State)
	otherBefore := todoReminderHistoryAcceptanceTree(t, other.State)
	called := 0
	if e = withNativeSourceSnapshotGuarded(other.State, seed, h.VerifyAgainst, func(_ personalFile, _ string) error { called++; return nil }); e == nil || called != 0 {
		t.Fatal("wrong borrowed source root callback", called, e)
	}
	if _, e = withNativeSignalMandateMutationGuarded(ctx, other.State, other.Plan.MandateID, other.Plan.Revision, h.VerifyAgainst, func(_ personal.Mandate, _ func(personal.Mandate) error, _ func() error) error { called++; return nil }); e == nil || called != 0 {
		t.Fatal("wrong borrowed mutation root callback", called, e)
	}
	nativePersonalDayJourneyNoWrite(t, other.State, otherBefore)
	// Guard passes on correct root before the mutation callback, then fails
	// at its actual save boundary. No first or second write may occur.
	entered := false
	saveGuard := func(root *os.Root, canonical string) error {
		if e := h.VerifyAgainst(root, canonical); e != nil {
			return e
		}
		if entered {
			return ErrStateCorrupt
		}
		return nil
	}
	if _, e = withNativeSignalMandateMutationGuarded(ctx, f.State, f.Plan.MandateID, f.Plan.Revision, saveGuard, func(m personal.Mandate, save func(personal.Mandate) error, _ func() error) error {
		entered = true
		if e := m.BeginSignal(time.Now()); e != nil {
			return e
		}
		return save(m)
	}); e == nil || !entered {
		t.Fatal("save guard not effective", entered, e)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, ownBefore)
	// The source visit itself is bracketed by the original guard. A later
	// failure cannot turn a visited source into a successful read receipt.
	entered = false
	if e = withNativeSourceSnapshotGuarded(f.State, seed, saveGuard, func(_ personalFile, _ string) error { entered = true; return nil }); e == nil || !entered {
		t.Fatal("post-visit guard not effective", entered, e)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, ownBefore)
}

func TestNativeSignalBackgroundWatchStorageStrictColdHardlink(t *testing.T) {
	f := signalBackgroundStorageSetup(t)
	ctx := t.Context()
	l, e := f.reserve(ctx)
	if e != nil {
		t.Fatal(e)
	}
	h, e := f.consume(ctx, l)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	w, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	terminal, e := w.Finish("cancelled")
	if e != nil || terminal.Status != "ended" {
		t.Fatal(terminal, e)
	}
	root := f.path(t)
	final := filepath.Join(root, f.Plan.WatchID, "final.json")
	if e = os.Link(final, filepath.Join(root, "alias-final.json")); e != nil {
		t.Fatal(e)
	}
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	_, _, _, v, e := f.cold(ctx)
	if e == nil && v.Status == "ended" {
		t.Fatal("strict detached cold accepted hardlinked historical terminal despite original receipt")
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
}

func TestNativeSignalBackgroundWatchStorageStrictColdShapes(t *testing.T) {
	for _, mode := range []string{"zero-step", "pending", "unavailable", "replace", "disappear", "unexpected-entry"} {
		t.Run(mode, func(t *testing.T) {
			f := signalBackgroundStorageSetup(t)
			ctx := t.Context()
			l, e := f.reserve(ctx)
			if e != nil {
				t.Fatal(e)
			}
			h, e := f.consume(ctx, l)
			if e != nil {
				t.Fatal(e)
			}
			defer h.Close()
			w, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h)
			if e != nil {
				t.Fatal(e)
			}
			defer w.Close()
			if mode == "pending" || mode == "unavailable" {
				if e = w.BeginRound(ctx, f.Plan.Revision); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "unavailable" {
				r, e := checkNativeSignalTrack(ctx, f.State, NativeSignalTrackCheckRequest{MandateID: f.Plan.MandateID, Revision: f.Plan.Revision, AllowPublicRead: true}, time.Now, func(context.Context, string) ([]byte, error) { return nil, errors.New("synthetic unavailable") })
				if e != nil || r.Status != "applied" {
					t.Fatal(r.Status, e)
				}
				if e = w.FinishRound(ctx, r); e != nil {
					t.Fatal(e)
				}
				if _, e = w.Finish("unavailable"); e != nil {
					t.Fatal(e)
				}
			} else if mode != "pending" {
				if _, e = w.Finish("cancelled"); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "replace" || mode == "disappear" {
				before, e := nativeSignalBackgroundWatchInnerSnapshot(w.dir)
				if e != nil {
					t.Fatal(e)
				}
				root := f.path(t)
				final := filepath.Join(root, f.Plan.WatchID, "final.json")
				raw, e := os.ReadFile(final)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(final, filepath.Join(root, "old-final.json")); e != nil {
					t.Fatal(e)
				}
				if mode == "replace" {
					if e = os.WriteFile(final, raw, 0600); e != nil {
						t.Fatal(e)
					}
				}
				after, e := nativeSignalBackgroundWatchInnerSnapshot(w.dir)
				if e != nil || nativeSignalBackgroundWatchInnerSame(before, after) {
					t.Fatal("replacement or disappearance accepted across snapshot", e)
				}
				return
			}
			if mode == "unexpected-entry" {
				if e = os.WriteFile(filepath.Join(f.path(t), f.Plan.WatchID, "other.json"), []byte("synthetic"), 0600); e != nil {
					t.Fatal(e)
				}
				_, _, _, v, e := f.cold(ctx)
				if e == nil && v.Status == "ended" {
					t.Fatal("unknown child file accepted")
				}
				return
			}
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			_, found, c, v, e := f.cold(ctx)
			if e != nil || !found || !c || v.ChecksAttempted == nil || v.ChecksConfirmed == nil {
				t.Fatal(found, c, v, e)
			}
			switch mode {
			case "zero-step":
				if v.Status != "ended" || *v.ChecksAttempted != 0 || *v.ChecksConfirmed != 0 {
					t.Fatal(v)
				}
			case "pending":
				if v.Status != "unconfirmed" || *v.ChecksAttempted != 1 || *v.ChecksConfirmed != 0 {
					t.Fatal(v)
				}
			case "unavailable":
				if v.Status != "ended" || *v.ChecksConfirmed != 1 || v.Reason != "unavailable" {
					t.Fatal(v)
				}
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}

func TestNativeSignalBackgroundWatchStorageModeSurvivesSiblingLoss(t *testing.T) {
	f := signalBackgroundStorageSetup(t)
	ctx := t.Context()
	l, e := f.reserve(ctx)
	if e != nil {
		t.Fatal(e)
	}
	h, e := f.consume(ctx, l)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	w, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	terminal, e := w.Finish("cancelled")
	if e != nil || terminal.Status != "ended" {
		t.Fatal(terminal, e)
	}
	for _, name := range []string{nativeSignalBackgroundWatchLaunchName(f.Plan.WatchID), nativeSignalBackgroundWatchConsumeName(f.Plan.WatchID)} {
		if e = os.Remove(filepath.Join(f.path(t), name)); e != nil {
			t.Fatal(e)
		}
	}
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	v, e := (Service{}).ReadNativeSignalWatchStatus(ctx, f.State, f.Plan.WatchID)
	if e != nil || !reflect.DeepEqual(v, NativeSignalWatchView{WatchID: f.Plan.WatchID, Status: "unconfirmed"}) {
		t.Fatal("background receipt misclassified as foreground after both siblings lost", v.Status, e)
	}
	bg, e := (Service{}).ReadNativeSignalBackgroundWatchStatus(ctx, f.State, NativeSignalBackgroundWatchStatusRequest{MandateID: f.Plan.MandateID, Revision: f.Plan.Revision, WatchID: f.Plan.WatchID})
	if e != nil || bg.Status != "unconfirmed" {
		t.Fatal("orphaned background falsely absent", bg.Status, e)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
}

// The original untagged JSON fields and order must remain byte-for-byte
// compatible, including the envelope digest, not simply decode successfully.
func TestNativeSignalBackgroundWatchStorageModeLegacyClaimBytes(t *testing.T) {
	f := signalBackgroundStorageSetup(t)
	w, e := claimNativeSignalWatch(t.Context(), f.State, f.Plan)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	type legacyClaim struct {
		WatchID, MandateID, ReviewDigest, SpecDigest, RecordDigest, InitialDigest string
		Revision                                                                  uint64
		InitialChecks, MaxChecks                                                  int
		StartedAt, Until                                                          time.Time
	}
	c := w.claim
	if c.Mode != "" {
		t.Fatal("ordinary claim unexpectedly marked")
	}
	old := legacyClaim{c.WatchID, c.MandateID, c.ReviewDigest, c.SpecDigest, c.RecordDigest, c.InitialDigest, c.Revision, c.InitialChecks, c.MaxChecks, c.StartedAt, c.Until}
	original, e := checkpointBytes("start.json", old)
	if e != nil {
		t.Fatal(e)
	}
	actual, e := os.ReadFile(filepath.Join(f.path(t), f.Plan.WatchID, "start.json"))
	if e != nil || !bytes.Equal(original, actual) || bytes.Contains(actual, []byte(`"Mode"`)) {
		t.Fatal("old claim raw compatibility changed", e)
	}
	if _, e = w.Finish("cancelled"); e != nil {
		t.Fatal(e)
	}
	_, found, _, _, e := f.cold(t.Context())
	if e != nil || found {
		t.Fatal("ordinary exact start mistaken for background", found, e)
	}
}
func TestNativeSignalBackgroundWatchStorageModeAlias(t *testing.T) {
	f := signalBackgroundStorageSetup(t)
	ctx := t.Context()
	l, e := f.reserve(ctx)
	if e != nil {
		t.Fatal(e)
	}
	h, e := f.consume(ctx, l)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	w, e := claimNativeSignalBackgroundWatch(ctx, f.State, f.Plan, h)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	if w.claim.Mode != nativeSignalBackgroundWatchMode {
		t.Fatal("missing explicit background mode")
	}
	if _, e = w.Finish("cancelled"); e != nil {
		t.Fatal(e)
	}
	literalAbsent := true
	for _, name := range []string{nativeSignalBackgroundWatchLaunchName(f.Plan.WatchID), nativeSignalBackgroundWatchConsumeName(f.Plan.WatchID)} {
		literal := filepath.Join(f.path(t), name)
		if e = os.Rename(literal, filepath.Join(f.path(t), strings.ToUpper(name))); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Lstat(literal); !errors.Is(e, os.ErrNotExist) {
			literalAbsent = false
		}
	}
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	v, e := (Service{}).ReadNativeSignalWatchStatus(ctx, f.State, f.Plan.WatchID)
	if e != nil || !reflect.DeepEqual(v, NativeSignalWatchView{WatchID: f.Plan.WatchID, Status: "unconfirmed"}) {
		t.Fatal("case aliases yielded foreground fact", v, e)
	}
	if literalAbsent {
		bg, e := (Service{}).ReadNativeSignalBackgroundWatchStatus(ctx, f.State, NativeSignalBackgroundWatchStatusRequest{MandateID: f.Plan.MandateID, Revision: f.Plan.Revision, WatchID: f.Plan.WatchID})
		if e != nil || bg.Status != "unconfirmed" {
			t.Fatal("case-sensitive aliases falsely absent", bg.Status, e)
		}
	} else {
		t.Log("filesystem resolves uppercase sibling aliases by lower name; old foreground remains bare unknown. Both-gone test independently covers missing literal paths.")
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
}
