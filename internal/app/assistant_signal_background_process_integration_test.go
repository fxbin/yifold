//go:build !server && (darwin || linux)

// Actual OS processes, real production launch/consume/old watch persistence.
// Only the package test child dispatch injects a fixed synthetic reader. It
// never invokes tools.PublicSource or a real provider, and cannot run unless
// the parent created the exact isolated HOME sentinel and original proof.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

const b82Observer = "b82-only-isolated-process-observer"
const b82Sentinel = "B82 isolated signal process fixture v1"
const b82Parent = "YIFOLD_B82_TEST_PARENT"
const b82URL = "https://example.org/notices"

type b82Proof struct {
	Mode       string
	Original   NativeSignalTrackView
	Foreground NativeSignalWatchPreview
	Background NativeSignalBackgroundWatchStartRequest
}
type b82Child struct {
	PID      int
	Args     []string
	EnvNames []string
	At       time.Time
}
type b82Read struct {
	PID     int
	URL     string
	Pending NativeSignalTrackView
	At      time.Time
}
type b82Exit struct {
	PID, Code int
	At        time.Time
}

func b82ObserverDir() string {
	home := os.Getenv("HOME")
	if !filepath.IsAbs(home) || filepath.Base(home) != "b82-isolated-home" {
		return ""
	}
	p := filepath.Join(home, b82Observer)
	info, e := os.Lstat(p)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return ""
	}
	info, e = os.Lstat(filepath.Join(p, "sentinel"))
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return ""
	}
	b, e := os.ReadFile(filepath.Join(p, "sentinel"))
	if e != nil || string(b) != b82Sentinel {
		return ""
	}
	return p
}
func b82Publish(path string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	tmp := path + ".tmp"
	f, e := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer os.Remove(tmp)
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return os.Link(tmp, path)
}
func b82ReadJSON[T any](t *testing.T, p string) T {
	t.Helper()
	var v T
	b, e := os.ReadFile(p)
	if e != nil || json.Unmarshal(b, &v) != nil {
		t.Fatalf("actual fixture observation unreadable %s: %v", filepath.Base(p), e)
	}
	return v
}
func b82Gate(ctx context.Context, p string) error {
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	for {
		b, e := os.ReadFile(p)
		if e == nil {
			if string(b) == b82Sentinel {
				return nil
			}
			return errors.New("invalid isolated fixture gate")
		}
		if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// This is the test executable's headless entry, before Go test argument
// parsing, not a production Studio override. Missing sentinel fails closed.
func TestMain(m *testing.M) {
	args := os.Args[1:]
	if HasNativeSignalBackgroundChildMarker(args) {
		p := b82ObserverDir()
		a, e := ParseNativeSignalBackgroundChildArgs(args)
		if p == "" || e != nil {
			os.Exit(2)
		}
		var proof b82Proof
		b, e := os.ReadFile(filepath.Join(p, "proof.json"))
		if e != nil || json.Unmarshal(b, &proof) != nil || a.MandateID != proof.Background.MandateID || a.Revision != proof.Background.Revision || a.WatchID != proof.Background.WatchID || a.ReviewDigest != proof.Background.ReviewDigest || proof.Original.SourceURL != b82URL {
			os.Exit(2)
		}
		state, e := NativeSignalBackgroundWatchState()
		if e != nil {
			os.Exit(2)
		}
		pid := os.Getpid()
		keys := []string{}
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if b82Publish(filepath.Join(p, fmt.Sprintf("child-%d.json", pid)), b82Child{pid, append([]string{}, args...), keys, time.Now().UTC()}) != nil {
			os.Exit(97)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		code := 1
		if b82Gate(ctx, filepath.Join(p, "release-child")) == nil {
			reader := func(readCtx context.Context, url string) ([]byte, error) {
				if url != b82URL {
					return nil, errors.New("unexpected synthetic read URL")
				}
				v, e := (Service{}).ReadNativeSignalTrackStatus(readCtx, state, a.MandateID)
				if e != nil || v.Revision != a.Revision+1 || v.ChecksPerformed == nil || *v.ChecksPerformed != 1 || v.LastCheck == nil || v.LastCheck.Result != personal.SignalPending || v.TickAllowed == nil || *v.TickAllowed {
					return nil, errors.New("actual pending budget missing before synthetic read")
				}
				if e = b82Publish(filepath.Join(p, fmt.Sprintf("read-%d.json", pid)), b82Read{pid, url, v, time.Now().UTC()}); e != nil {
					return nil, e
				}
				if e = b82Gate(readCtx, filepath.Join(p, "release-reader")); e != nil {
					return nil, e
				}
				return []byte("notice February"), nil
			}
			v, e := (Service{}).serveNativeSignalBackgroundWatch(ctx, state, a.MandateID, a.Revision, a.WatchID, a.ReviewDigest, a.LaunchDigest, time.Now, waitNativeSignalWatch, reader)
			if e == nil && v.Status == "ended" {
				code = 0
			}
		}
		if b82Publish(filepath.Join(p, fmt.Sprintf("exit-%d.json", pid)), b82Exit{pid, code, time.Now().UTC()}) != nil {
			os.Exit(97)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func b82Until(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("actual isolated process observation timeout")
}
func b82Files(t *testing.T, p, glob string) []string {
	t.Helper()
	x, e := filepath.Glob(filepath.Join(p, glob))
	if e != nil {
		t.Fatal(e)
	}
	return x
}
func b82OwnChild(o b82Child, exe string) bool {
	if o.PID <= 1 || o.PID == os.Getpid() || len(o.Args) != 6 || o.Args[0] != NativeSignalBackgroundChildFlag {
		return false
	}
	raw, e := exec.Command("/bin/ps", "-ww", "-p", strconv.Itoa(o.PID), "-o", "command=").Output()
	return e == nil && strings.TrimSpace(string(raw)) == exe+" "+strings.Join(o.Args, " ")
}
func b82Kill(t *testing.T, o b82Child, exe string) {
	t.Helper()
	if !b82OwnChild(o, exe) {
		t.Fatal("refusing to interrupt unverified PID")
	}
	p, e := os.FindProcess(o.PID)
	if e != nil {
		t.Fatal(e)
	}
	if e = p.Kill(); e != nil {
		t.Fatal(e)
	}
	b82Until(t, func() bool { return !b82OwnChild(o, exe) })
}

// Publish the complete sentinel in the same directory before the reader can
// see its final name; do not relax the gate or overwrite an observed release.
func b82PublishGate(path string) error {
	tmp := path + ".tmp"
	f, e := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer os.Remove(tmp)
	_, e = f.WriteString(b82Sentinel)
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return os.Link(tmp, path)
}
func b82Release(t *testing.T, dir, name string) {
	t.Helper()
	if e := b82PublishGate(filepath.Join(dir, name)); e != nil {
		t.Fatal(e)
	}
}

// Spawned only by the outer actual process test in an isolated HOME. The
// ordinary foreground proof is explicitly constructed and rejected; all
// source setup uses existing App logic with a fixed synthetic body.
func TestNativeSignalBackgroundProcessParentFixture(t *testing.T) {
	mode := os.Getenv(b82Parent)
	if mode == "" {
		t.Skip("only invoked in isolated subprocess")
	}
	dir := b82ObserverDir()
	if dir == "" || !slices.Contains([]string{"completed", "lost", "paused", "manual_preempts"}, mode) {
		t.Fatal("missing isolated fixture")
	}
	ctx := t.Context()
	svc := Service{}
	state, e := NativeSignalBackgroundWatchState()
	if e != nil || state != DefaultStateDir() {
		t.Fatal("isolated default state", e)
	}
	if e = os.MkdirAll(state, 0700); e != nil {
		t.Fatal(e)
	}
	reads := 0
	reader := func(_ context.Context, url string) ([]byte, error) {
		if url != b82URL {
			return nil, errors.New("unexpected source")
		}
		reads++
		return []byte("notice January"), nil
	}
	source := NativePublicSourceRequest{URL: b82URL, Match: "notice", Kind: "signal", AllowPublicRead: true}
	p, e := previewNativePublicSource(ctx, state, source, reader)
	if e != nil {
		t.Fatal(e)
	}
	r, e := confirmNativePublicSource(ctx, state, NativePublicSourceConfirmRequest{source, p.BaseDigest, p.SourceDigest, p.ReviewDigest}, reader)
	if e != nil || reads != 2 {
		t.Fatal(r, e, reads)
	}
	q := NativeSignalTrackRequest{BaseDigest: r.NewDigest, RecordID: r.RecordID, Title: "B82 synthetic original", Match: "notice", EveryMinutes: 15, DurationHours: 3, Checks: 3}
	pr, e := svc.PreviewNativeSignalTrack(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	v, e := svc.ConfirmNativeSignalTrack(ctx, state, NativeSignalTrackConfirmRequest{q, pr.MandateID, *pr.CreatedAt, *pr.Until, *pr.ValidUntil, pr.ReviewDigest})
	if e != nil || v.Revision != 1 || v.ChecksPerformed == nil || *v.ChecksPerformed != 0 {
		t.Fatal(v, e)
	}
	w := NativeSignalWatchRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 5, MaxChecks: 1}
	before := followupStateSnapshot(t, state)
	fg, e := svc.PreviewNativeSignalWatch(ctx, state, w)
	if e != nil {
		t.Fatal(e)
	}
	bg, e := svc.PreviewNativeSignalBackgroundWatch(ctx, state, w)
	if e != nil || bg.Status != "reviewable" || bg.Mode != "background" || bg.WatchID != fg.WatchID || bg.ReviewDigest == fg.ReviewDigest || bg.SourceURL != b82URL || bg.Match != "notice" || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(bg, e)
	}
	start := NativeSignalBackgroundWatchStartRequest{NativeSignalWatchRequest: w, WatchID: bg.WatchID, CreatedAt: bg.CreatedAt, Until: bg.Until, ValidUntil: bg.ValidUntil, ReviewDigest: bg.ReviewDigest, Mode: bg.Mode, AllowBackgroundPublicRead: true}
	bad := start
	bad.AllowBackgroundPublicRead = false
	if x, e := svc.StartNativeSignalBackgroundWatch(ctx, state, bad); e == nil || x.Status == "launch_requested" {
		t.Fatal("missing explicit background authority", x, e)
	}
	bad = start
	bad.WatchID = fg.WatchID
	bad.CreatedAt = fg.CreatedAt
	bad.Until = fg.Until
	bad.ValidUntil = fg.ValidUntil
	bad.ReviewDigest = fg.ReviewDigest
	if x, e := svc.StartNativeSignalBackgroundWatch(ctx, state, bad); e == nil || x.Status == "launch_requested" {
		t.Fatal("foreground proof elevated", x, e)
	}
	if reads != 2 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("preflight changed state")
	}
	if e = b82Publish(filepath.Join(dir, "proof.json"), b82Proof{mode, v, fg, start}); e != nil {
		t.Fatal(e)
	}
	out, e := svc.StartNativeSignalBackgroundWatch(ctx, state, start)
	want := NativeSignalBackgroundWatchReceipt{MandateID: start.MandateID, Revision: start.Revision, WatchID: start.WatchID, Mode: start.Mode, ReviewDigest: start.ReviewDigest, Status: "launch_requested"}
	if e != nil || !reflect.DeepEqual(out, want) {
		t.Fatal(out, e)
	}
	if e = b82Publish(filepath.Join(dir, "receipt.json"), out); e != nil {
		t.Fatal(e)
	}
	// Go test process exits now; the production detached child observes only
	// the test-owned release gate after this actual parent is gone.
}

func TestNativeSignalBackgroundProcessActual(t *testing.T) {
	for _, mode := range []string{"completed", "lost", "paused", "manual_preempts"} {
		t.Run(mode, func(t *testing.T) {
			root, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			home := filepath.Join(root, "b82-isolated-home")
			dir := filepath.Join(home, b82Observer)
			if e = os.MkdirAll(dir, 0700); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(dir, "sentinel"), []byte(b82Sentinel), 0600); e != nil {
				t.Fatal(e)
			}
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", "")
			t.Setenv("TZ", "UTC")
			state := DefaultStateDir()
			ctx := t.Context()
			svc := Service{}
			exe, e := os.Executable()
			if e != nil {
				t.Fatal(e)
			}
			// Cleanup targets only freshly observed actual children with the
			// exact full same-executable dispatch command and unique launch proof.
			defer func() {
				for _, path := range b82Files(t, dir, "child-*.json") {
					o := b82ReadJSON[b82Child](t, path)
					if b82OwnChild(o, exe) {
						b82Kill(t, o, exe)
					}
				}
			}()
			parentCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(parentCtx, exe, "-test.run=^TestNativeSignalBackgroundProcessParentFixture$", "-test.count=1")
			cmd.Env = []string{"HOME=" + home, "TZ=UTC", "PATH=/usr/bin:/bin", b82Parent + "=" + mode, "B82_TEST_SYNTHETIC_SECRET=not-forwarded"}
			raw, e := cmd.CombinedOutput()
			if e != nil {
				t.Fatalf("actual parent %s %v: %s", mode, e, raw)
			}
			parentExited := time.Now().UTC()
			proof := b82ReadJSON[b82Proof](t, filepath.Join(dir, "proof.json"))
			r := b82ReadJSON[NativeSignalBackgroundWatchReceipt](t, filepath.Join(dir, "receipt.json"))
			q := proof.Background
			original := NativeSignalBackgroundWatchStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID}
			if r.Status != "launch_requested" || r.MandateID != q.MandateID || r.ReviewDigest != q.ReviewDigest {
				t.Fatal(r)
			}
			b82Until(t, func() bool { return len(b82Files(t, dir, "child-*.json")) == 1 })
			o := b82ReadJSON[b82Child](t, b82Files(t, dir, "child-*.json")[0])
			if !b82OwnChild(o, exe) || o.PID == cmd.Process.Pid || !reflect.DeepEqual(o.EnvNames, []string{"HOME", "TZ"}) {
				t.Fatal("unexpected actual detached child", o)
			}
			a, e := ParseNativeSignalBackgroundChildArgs(o.Args)
			if e != nil || a.MandateID != q.MandateID || a.Revision != q.Revision || a.WatchID != q.WatchID || a.ReviewDigest != q.ReviewDigest || a.LaunchDigest == q.ReviewDigest {
				t.Fatal(a, e)
			}
			cold, e := svc.ReadNativeSignalBackgroundWatchStatus(ctx, state, original)
			if e != nil || cold.Status != "launch_reserved" || cold.ReviewDigest != q.ReviewDigest || cold.StartedAt != nil || cold.ChecksAttempted != nil || cold.ChecksConfirmed != nil || cold.LastResult != "" {
				t.Fatal(cold, e)
			}
			// Original old foreground state must not claim the same reserved slot.
			before := followupStateSnapshot(t, state)
			foreground := proof.Foreground
			old := NativeSignalWatchStartRequest{NativeSignalWatchRequest: q.NativeSignalWatchRequest, WatchID: foreground.WatchID, CreatedAt: foreground.CreatedAt, Until: foreground.Until, ValidUntil: foreground.ValidUntil, ReviewDigest: foreground.ReviewDigest, AllowPublicRead: true}
			oldReads := 0
			deniedReader := func(context.Context, string) ([]byte, error) {
				oldReads++
				return nil, errors.New("unexpected forbidden read")
			}
			if _, e = watchNativeSignalTrack(ctx, state, old, time.Now, waitNativeSignalWatch, deniedReader); e == nil || oldReads != 0 {
				t.Fatal("old foreground entered reserved slot", e, oldReads)
			}
			if other, e := svc.StartNativeSignalBackgroundWatch(ctx, state, q); e == nil && other.Status == "launch_requested" {
				t.Fatal("duplicate physical launch", other, e)
			}
			if p, e := svc.PreviewNativeSignalBackgroundWatch(ctx, state, q.NativeSignalWatchRequest); e == nil && p.Status == "reviewable" {
				t.Fatal("new same revision proof", p)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || len(b82Files(t, dir, "child-*.json")) != 1 || len(b82Files(t, dir, "read-*.json")) != 0 {
				t.Fatal("denied route changed actual state")
			}
			if mode == "paused" {
				p, e := svc.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{q.MandateID, q.Revision, "pause"})
				if e != nil || p.Status != "applied" || p.NewRevision != q.Revision+1 || p.View == nil || p.View.Phase != "paused" {
					t.Fatal(p, e)
				}
			}
			manualReads := 0
			if mode == "manual_preempts" {
				// Separately authorized old manual Check can win the original
				// revision CAS. This is not a retry or a background result.
				explicit := func(_ context.Context, url string) ([]byte, error) {
					manualReads++
					if url != b82URL {
						return nil, errors.New("unexpected explicit source")
					}
					m, e := svc.ReadNativeSignalTrackStatus(ctx, state, q.MandateID)
					if e != nil || m.Revision != q.Revision+1 || m.ChecksPerformed == nil || *m.ChecksPerformed != 1 || m.LastCheck == nil || m.LastCheck.Result != personal.SignalPending {
						return nil, errors.New("manual budget was not persisted before synthetic source")
					}
					return []byte("notice January"), nil
				}
				m, e := checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{q.MandateID, q.Revision, true}, time.Now, explicit)
				if e != nil || m.Status != "applied" || m.NewRevision != q.Revision+1 || m.View == nil || m.View.LastCheck == nil || m.View.LastCheck.Result != personal.SignalSame || manualReads != 1 {
					t.Fatal("explicit manual did not win original CAS", m, e, manualReads)
				}
			}
			b82Release(t, dir, "release-child")
			if mode == "manual_preempts" {
				b82Until(t, func() bool { return len(b82Files(t, dir, "exit-*.json")) == 1 })
				x := b82ReadJSON[b82Exit](t, b82Files(t, dir, "exit-*.json")[0])
				v, e := svc.ReadNativeSignalTrackStatus(ctx, state, q.MandateID)
				bg, e2 := svc.ReadNativeSignalBackgroundWatchStatus(ctx, state, original)
				if e != nil || e2 != nil || x.PID != o.PID || x.Code == 0 || v.Revision != q.Revision+1 || v.ChecksPerformed == nil || *v.ChecksPerformed != 1 ||
					v.LastCheck == nil || v.LastCheck.Result != personal.SignalSame || bg.Status != "launch_reserved" || bg.ReviewDigest != q.ReviewDigest ||
					bg.ChecksAttempted != nil || bg.ChecksConfirmed != nil || bg.LastResult != "" || len(b82Files(t, dir, "read-*.json")) != 0 {
					t.Fatal("background must not attribute explicit manual result", x, v, bg, e, e2)
				}
			} else if mode == "paused" {
				b82Until(t, func() bool { return len(b82Files(t, dir, "exit-*.json")) == 1 })
				x := b82ReadJSON[b82Exit](t, b82Files(t, dir, "exit-*.json")[0])
				v, e := svc.ReadNativeSignalTrackStatus(ctx, state, q.MandateID)
				if e != nil || v.Phase != "paused" || v.Revision != q.Revision+1 || v.ChecksPerformed == nil || *v.ChecksPerformed != 0 || len(b82Files(t, dir, "read-*.json")) != 0 || x.PID != o.PID {
					t.Fatal(x, v, e)
				}
			} else {
				b82Until(t, func() bool { return len(b82Files(t, dir, "read-*.json")) == 1 })
				seen := b82ReadJSON[b82Read](t, b82Files(t, dir, "read-*.json")[0])
				if seen.PID != o.PID || seen.URL != b82URL || seen.At.Before(parentExited) || seen.Pending.Revision != q.Revision+1 || seen.Pending.LastCheck == nil || seen.Pending.LastCheck.Result != personal.SignalPending || seen.Pending.ChecksPerformed == nil || *seen.Pending.ChecksPerformed != 1 {
					t.Fatal("read not exact original pending after actual parent exit", seen)
				}
				pending, e := svc.ReadNativeSignalBackgroundWatchStatus(ctx, state, original)
				if e != nil || pending.Status != "watch_claimed" || pending.ReviewDigest != q.ReviewDigest || pending.ChecksAttempted == nil || *pending.ChecksAttempted != 1 || pending.ChecksConfirmed == nil || *pending.ChecksConfirmed != 0 || pending.LastResult != "" {
					t.Fatal(pending, e)
				}
				if mode == "lost" {
					b82Kill(t, o, exe)
				} else {
					b82Release(t, dir, "release-reader")
					b82Until(t, func() bool { return len(b82Files(t, dir, "exit-*.json")) == 1 })
					x := b82ReadJSON[b82Exit](t, b82Files(t, dir, "exit-*.json")[0])
					if x.PID != o.PID || x.Code != 0 {
						t.Fatal(x)
					}
				}
				v, e := svc.ReadNativeSignalTrackStatus(ctx, state, q.MandateID)
				cold, e2 := svc.ReadNativeSignalBackgroundWatchStatus(ctx, state, original)
				if e != nil || e2 != nil || v.Revision != q.Revision+1 || v.ChecksPerformed == nil || *v.ChecksPerformed != 1 || v.LastCheck == nil || cold.ReviewDigest != q.ReviewDigest || len(b82Files(t, dir, "read-*.json")) != 1 {
					t.Fatal(v, cold, e, e2)
				}
				if mode == "lost" {
					if v.LastCheck.Result != personal.SignalPending || cold.Status != "watch_claimed" || cold.ChecksConfirmed == nil || *cold.ChecksConfirmed != 0 || v.TickAllowed == nil || *v.TickAllowed {
						t.Fatal(v, cold)
					}
				} else if v.LastCheck.Result != personal.SignalChanged || cold.Status != "ended" || cold.ChecksAttempted == nil || *cold.ChecksAttempted != 1 || cold.ChecksConfirmed == nil || *cold.ChecksConfirmed != 1 || cold.LastRevision != q.Revision+1 || cold.LastResult != personal.SignalChanged {
					t.Fatal(v, cold)
				}
			}
			// Actual direct replay of the exact same fixed child argv must reach
			// production consume and fail; only the fixture reader is substituted.
			final := followupStateSnapshot(t, state)
			replayCtx, cancelReplay := context.WithTimeout(ctx, 5*time.Second)
			defer cancelReplay()
			replay := exec.CommandContext(replayCtx, exe, o.Args...)
			replay.Env = []string{"HOME=" + home, "TZ=UTC"}
			if raw, e := replay.CombinedOutput(); e == nil {
				t.Fatalf("consumed physical launch replay succeeded: %s", raw)
			}
			if !reflect.DeepEqual(final, followupStateSnapshot(t, state)) || len(b82Files(t, dir, "child-*.json")) != 2 {
				t.Fatal("replay changed physical state")
			}
			expectedReads := 1
			if mode == "paused" || mode == "manual_preempts" {
				expectedReads = 0
			}
			if len(b82Files(t, dir, "read-*.json")) != expectedReads {
				t.Fatal("unexpected second synthetic read")
			}
			t.Logf("actual parent PID %d exited, same App test executable child PID %d %s, background synthetic fixed source reads %d + separately authorized manual reads %d, no real public source/network/model; exact one launch + one denied explicit child replay", cmd.Process.Pid, o.PID, mode, expectedReads, manualReads)
		})
	}
}

func TestB117SignalGateAtomicPublish(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "release-reader")
	// An unpublished staging file can be incomplete; the strict receiver must
	// observe no final gate until the atomic publication.
	if e := os.WriteFile(path+".tmp", []byte("incomplete"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	if e := b82Gate(ctx, path); !errors.Is(e, context.DeadlineExceeded) {
		cancel()
		t.Fatalf("unpublished staging file leaked to gate: %v", e)
	}
	cancel()
	if e := os.Remove(path + ".tmp"); e != nil {
		t.Fatal(e)
	}
	if e := b82PublishGate(path); e != nil {
		t.Fatal(e)
	}
	if e := b82Gate(t.Context(), path); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil || string(b) != b82Sentinel {
		t.Fatalf("exact sentinel differs: %q %v", b, e)
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("gate identity differs: %v %v", info, e)
	}
	if e := b82PublishGate(path); e == nil {
		t.Fatal("existing gate unexpectedly overwritten")
	}
	after, e := os.ReadFile(path)
	if e != nil || string(after) != string(b) {
		t.Fatal("existing gate changed")
	}
	if _, e = os.Lstat(path + ".tmp"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("release staging file remained")
	}
	t.Log("incomplete staging remained invisible, exact complete sentinel published without overwrite")
}
