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
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

type nativeWatchStorageFixture struct {
	State, Mode string
	Plan        NativeSignalWatchPreview
}

func nativeWatchStoragePlan(t *testing.T) (nativeWatchStorageFixture, NativeSignalTrackView) {
	t.Helper()
	state, v := nativeActionFixture(t)
	p, e := (Service{}).PreviewNativeSignalWatch(t.Context(), state, NativeSignalWatchRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 45, MaxChecks: 2})
	if e != nil {
		t.Fatal(e)
	}
	return nativeWatchStorageFixture{State: state, Plan: p}, v
}
func nativeWatchStorageTick(ctx context.Context, fx nativeWatchStorageFixture, h *nativeSignalWatchHandle, kill bool) (NativeSignalTrackActionReceipt, error) {
	return checkNativeSignalTrack(ctx, fx.State, NativeSignalTrackCheckRequest{MandateID: fx.Plan.MandateID, Revision: fx.Plan.Revision, AllowPublicRead: true}, time.Now, func(_ context.Context, _ string) ([]byte, error) {
		if e := h.VerifyRound(); e != nil {
			return nil, e
		}
		if kill {
			os.Exit(79)
		}
		return []byte("notice January"), nil
	})
}
func TestNativeWatchStoragePhysicalCrash(t *testing.T) {
	const key = "YIFOLD_NATIVE_WATCH_STORE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var fx nativeWatchStorageFixture
		if json.Unmarshal([]byte(raw), &fx) != nil {
			os.Exit(85)
		}
		if fx.Mode == "directory-only" {
			path, e := assistantRoot(fx.State)
			if e != nil {
				os.Exit(86)
			}
			root, _, e := openAssistantProbeRoot(path)
			if e != nil {
				os.Exit(87)
			}
			if root.Mkdir(fx.Plan.WatchID, 0700) != nil || syncAssistantProbeDir(root) != nil {
				os.Exit(88)
			}
			os.Exit(79)
		}
		ctx := context.Background()
		h, e := claimNativeSignalWatch(ctx, fx.State, fx.Plan)
		if e != nil {
			os.Exit(89)
		}
		if fx.Mode == "claim" {
			os.Exit(79)
		}
		if h.BeginRound(ctx, fx.Plan.Revision) != nil || h.VerifyRound() != nil {
			os.Exit(90)
		}
		if fx.Mode == "intent" {
			os.Exit(79)
		}
		result, e := nativeWatchStorageTick(ctx, fx, h, fx.Mode == "pending")
		if e != nil || result.Status != "applied" {
			os.Exit(91)
		}
		if fx.Mode == "terminal-tick" {
			os.Exit(79)
		}
		if h.FinishRound(ctx, result) != nil {
			os.Exit(92)
		}
		if fx.Mode == "settled" {
			os.Exit(79)
		}
		os.Exit(93)
	}
	for _, mode := range []string{"directory-only", "claim", "intent", "pending", "terminal-tick", "settled"} {
		t.Run(mode, func(t *testing.T) {
			fx, old := nativeWatchStoragePlan(t)
			fx.Mode = mode
			raw, e := json.Marshal(fx)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeWatchStoragePhysicalCrash$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			output, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("%v %s", e, output)
			}
			cold, e := readNativeSignalWatch(ctx, fx.State, fx.Plan.WatchID)
			if e != nil || cold.Status != "unconfirmed" {
				t.Fatal("not unconfirmed", cold, e)
			}
			wantA, wantB := 0, 0
			if mode != "directory-only" {
				if mode == "intent" || mode == "pending" || mode == "terminal-tick" || mode == "settled" {
					wantA = 1
				}
				if mode == "settled" {
					wantB = 1
				}
				if cold.ChecksAttempted == nil || cold.ChecksConfirmed == nil || *cold.ChecksAttempted != wantA || *cold.ChecksConfirmed != wantB {
					t.Fatal("cold counts", cold)
				}
			}
			m, ok, e := readNativeSignalTrack(ctx, fx.State, old.MandateID)
			rev := old.Revision
			if mode == "pending" || mode == "terminal-tick" || mode == "settled" {
				rev++
			}
			if e != nil || !ok || m.Revision != rev {
				t.Fatal("mandate revision", m, e)
			}
			if mode == "pending" && m.History[0].Signal != personal.SignalPending {
				t.Fatal(m)
			}
			if mode == "terminal-tick" || mode == "settled" {
				if m.History[0].Signal != personal.SignalSame {
					t.Fatal(m)
				}
			}
			if _, e = claimNativeSignalWatch(ctx, fx.State, fx.Plan); e == nil {
				t.Fatal("replayed slot")
			}
		})
	}
}

func TestNativeWatchStorageContention(t *testing.T) {
	fx, _ := nativeWatchStoragePlan(t)
	start := make(chan struct{})
	results := make(chan bool, 12)
	for range 12 {
		go func() {
			<-start
			h, e := claimNativeSignalWatch(t.Context(), fx.State, fx.Plan)
			if e == nil {
				_ = h.Close()
			}
			results <- e == nil
		}()
	}
	close(start)
	wins := 0
	for range 12 {
		if <-results {
			wins++
		}
	}
	if wins != 1 {
		t.Fatal("winners", wins)
	}
	// Different duration/check count still cannot claim a second slot at same revision.
	p, e := (Service{}).PreviewNativeSignalWatch(t.Context(), fx.State, NativeSignalWatchRequest{MandateID: fx.Plan.MandateID, Revision: fx.Plan.Revision, DurationMinutes: 60, MaxChecks: 1})
	if e == nil && p.WatchID != fx.Plan.WatchID {
		t.Fatal("new limits changed identity")
	}
	if e == nil {
		if _, e = claimNativeSignalWatch(t.Context(), fx.State, p); e == nil {
			t.Fatal("distinct plan reclaims same revision")
		}
	}
	cold, e := readNativeSignalWatch(t.Context(), fx.State, fx.Plan.WatchID)
	if e != nil || cold.Status != "unconfirmed" {
		t.Fatal(cold, e)
	}
}
func TestNativeWatchStorageBoundaries(t *testing.T) {
	for _, mode := range []string{"forged-plan", "stale-plan", "claim-swap", "intent-swap", "no-round-final", "tamper-result", "unsettled-final", "wrong-round-rev", "extra-round", "root-missing"} {
		t.Run(mode, func(t *testing.T) {
			fx, v := nativeWatchStoragePlan(t)
			ctx := t.Context()
			if mode == "root-missing" {
				missing := filepath.Join(t.TempDir(), "absent")
				got, e := readNativeSignalWatch(ctx, missing, fx.Plan.WatchID)
				if e != nil || got.Status != "not_found" {
					t.Fatal(got, e)
				}
				if _, e = claimNativeSignalWatch(ctx, missing, fx.Plan); e == nil {
					t.Fatal("absent claimed")
				}
				if _, e = os.Lstat(missing); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("unknown root created", e)
				}
				return
			}
			if mode == "forged-plan" {
				fx.Plan.MaxChecks++
				if _, e := claimNativeSignalWatch(ctx, fx.State, fx.Plan); e == nil {
					t.Fatal("forged budget")
				}
				return
			}
			if mode == "stale-plan" {
				if _, e := (Service{}).ControlNativeSignalTrack(ctx, fx.State, NativeSignalTrackControlRequest{MandateID: fx.Plan.MandateID, Revision: fx.Plan.Revision, Action: "pause"}); e != nil {
					t.Fatal(e)
				}
				if _, e := claimNativeSignalWatch(ctx, fx.State, fx.Plan); e == nil {
					t.Fatal("stale rev")
				}
				return
			}
			h, e := claimNativeSignalWatch(ctx, fx.State, fx.Plan)
			if e != nil {
				t.Fatal(e)
			}
			defer h.Close()
			if mode == "no-round-final" {
				ended, e := h.Finish("cancelled")
				if e != nil || ended.Status != "ended" || *ended.ChecksAttempted != 0 || *ended.ChecksConfirmed != 0 {
					t.Fatal(ended, e)
				}
				read, e := readNativeSignalWatch(ctx, fx.State, fx.Plan.WatchID)
				if e != nil || !reflect.DeepEqual(ended, read) {
					t.Fatal(read, e)
				}
				return
			}
			if mode == "wrong-round-rev" {
				if e = h.BeginRound(ctx, v.Revision+1); e == nil {
					t.Fatal("wrong revision")
				}
				return
			}
			dir, _ := assistantRoot(fx.State)
			watchPath := filepath.Join(dir, fx.Plan.WatchID)
			replace := func(name string) {
				p := filepath.Join(watchPath, name)
				b, e := os.ReadFile(p)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(p+".fixture", b, 0600); e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(p+".fixture", p); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "claim-swap" {
				replace("start.json")
				if h.BeginRound(ctx, v.Revision) == nil {
					t.Fatal("same bytes claim swap")
				}
				return
			}
			if e = h.BeginRound(ctx, v.Revision); e != nil {
				t.Fatal(e)
			}
			if mode == "intent-swap" {
				replace(watchIntentName(1))
				if h.VerifyRound() == nil {
					t.Fatal("same bytes intent swap")
				}
				return
			}
			if mode == "unsettled-final" {
				got, e := h.Finish("budget")
				if e != nil || got.Status != "unconfirmed" || *got.ChecksAttempted != 1 || *got.ChecksConfirmed != 0 {
					t.Fatal(got, e)
				}
				return
			}
			if mode == "extra-round" {
				if h.BeginRound(ctx, v.Revision) == nil {
					t.Fatal("second round with unresolved intent")
				}
				return
			}
			result, e := nativeWatchStorageTick(ctx, fx, h, false)
			if e != nil || h.FinishRound(ctx, result) != nil {
				t.Fatal("no result", e)
			}
			end, e := h.Finish("cancelled")
			if e != nil || end.Status != "ended" {
				t.Fatal(end, e)
			}
			p := filepath.Join(watchPath, watchResultName(1))
			b, e := os.ReadFile(p)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(p, append(bytes.Clone(b), 'x'), 0600); e != nil {
				t.Fatal(e)
			}
			got, e := readNativeSignalWatch(ctx, fx.State, fx.Plan.WatchID)
			if e != nil || got.Status != "unconfirmed" {
				t.Fatal("tamper accepted", got, e)
			}
		})
	}
}
