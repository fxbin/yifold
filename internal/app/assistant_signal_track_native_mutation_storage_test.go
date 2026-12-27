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
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativeTrackMutationFixture(t *testing.T) nativeTrackFixture {
	t.Helper()
	f, _ := nativeTrackStorageFixture(t)
	got, e := claimNativeSignalTrack(t.Context(), f.State, f.Base, f.M, f.Valid)
	if e != nil || !reflect.DeepEqual(got, f.M) {
		t.Fatal("prepare", e)
	}
	return f
}

type nativeTrackMutationRun = func(personal.Mandate, func(personal.Mandate) error, func() error) error

func nativeTrackMutationPause(m personal.Mandate, save func(personal.Mandate) error, _ func() error) error {
	if e := m.Change("pause", m.Revision, time.Now()); e != nil {
		return e
	}
	return save(m)
}

func TestNativeTrackMutationContention(t *testing.T) {
	f := nativeTrackMutationFixture(t)
	dir, _ := assistantRoot(f.State)
	// Actual legacy CLI lock precludes a native write.
	lease, e := lock.Acquire(filepath.Join(dir, f.M.ID+".json.lock"))
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	_, e = withNativeSignalMandateMutation(t.Context(), f.State, f.M.ID, 1, func(m personal.Mandate, s func(personal.Mandate) error, v func() error) error {
		calls++
		return nativeTrackMutationPause(m, s, v)
	})
	if !errors.Is(e, lock.ErrHeld) || calls != 0 {
		t.Fatal("legacy lock contention not rejected", calls, e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	start := make(chan struct{})
	results := make(chan error, 12)
	for range 12 {
		go func() {
			<-start
			_, e := withNativeSignalMandateMutation(t.Context(), f.State, f.M.ID, 1, nativeTrackMutationPause)
			results <- e
		}()
	}
	close(start)
	wins := 0
	for range 12 {
		if <-results == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatal("same revision winners", wins)
	}
	m, ok, e := readNativeSignalTrack(t.Context(), f.State, f.M.ID)
	if e != nil || !ok || m.Revision != 2 || m.State != "paused" || len(m.History) != 0 {
		t.Fatal("bad cold receipt", m, e)
	}
	// Reverse direction: native takes the exact lock before permitting callback.
	revoke := func(m personal.Mandate, s func(personal.Mandate) error, v func() error) error {
		_, e := (Service{}).RunMandate(t.Context(), MandateCommand{StateDir: f.State, ID: f.M.ID, Action: "resume", Revision: 2})
		if !errors.Is(e, lock.ErrHeld) {
			t.Fatalf("legacy mutation must contend: %v", e)
		}
		if e = m.Change("revoke", 2, time.Now()); e != nil {
			return e
		}
		return s(m)
	}
	m, e = withNativeSignalMandateMutation(t.Context(), f.State, f.M.ID, 2, revoke)
	if e != nil || m.Revision != 3 || m.State != "revoked" {
		t.Fatal(m, e)
	}
}

func TestNativeTrackMutationProcessExit(t *testing.T) {
	const key = "YIFOLD_NATIVE_TRACK_MUTATION_CRASH"
	if raw := os.Getenv(key); raw != "" {
		var f nativeTrackFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(85)
		}
		_, err := withNativeSignalMandateMutation(context.Background(), f.State, f.M.ID, f.M.Revision, func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
			if m.BeginSignal(time.Now()) != nil || save(m) != nil || verify() != nil {
				os.Exit(86)
			}
			os.Exit(79)
			return nil
		})
		if err != nil {
			os.Exit(87)
		}
		os.Exit(88)
	}
	f := nativeTrackMutationFixture(t)
	raw, e := json.Marshal(f)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeTrackMutationProcessExit$")
	cmd.Env = append(os.Environ(), key+"="+string(raw))
	output, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("physical child %v %s", e, output)
	}
	cold, ok, e := readNativeSignalTrack(ctx, f.State, f.M.ID)
	if e != nil || !ok || cold.Revision != 2 || len(cold.History) != 1 || cold.History[0].Signal != personal.SignalPending || cold.History[0].Digest != f.M.Spec.Signal.Baseline || !cold.Next.Equal(cold.History[0].At.Add(cold.Spec.Every)) {
		t.Fatal("pending fact not recoverable", cold, e)
	}
	calls := 0
	if _, e = withNativeSignalMandateMutation(ctx, f.State, f.M.ID, 1, func(personal.Mandate, func(personal.Mandate) error, func() error) error { calls++; return nil }); e == nil || calls > 0 {
		t.Fatal("stale revision callback reached", e)
	}
	// The failed check cannot be repeated even after the next interval has elapsed.
	future := cold
	future.History = append([]personal.Check(nil), cold.History...)
	if e = future.BeginSignal(cold.Next); e != nil {
		t.Fatal("legacy permits next cycle; fixture invalid", e)
	}
	if ok, _ := nativeTrackMutationTransition(cold, future, 0, false, cold.Next); ok {
		t.Fatal("pending previous dispatch repeated")
	}
}

func TestNativeTrackMutationRejects(t *testing.T) {
	for _, mode := range []string{"missing-lock", "missing-checkpoint", "foreign-role", "partial", "replaced-checkpoint", "replaced-lock", "bad-transition", "forged-second", "callback-no-write", "pending-only"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTrackMutationFixture(t)
			dir, _ := assistantRoot(f.State)
			name := f.M.ID + ".json"
			path := filepath.Join(dir, name)
			lockPath := path + ".lock"
			original, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			var expected = original
			run := nativeTrackMutationRun(nativeTrackMutationPause)
			calls := 0
			switch mode {
			case "missing-lock":
				e = os.Remove(lockPath)
			case "missing-checkpoint":
				e = os.Remove(path)
			case "foreign-role":
				_, seed, se := nativePersonalMemoryScope(f.State, "organizer")
				if se != nil {
					t.Fatal(se)
				}
				other := f.M
				other.AgentDigest = seed.Agent
				expected, e = checkpointBytes(name, other)
				if e == nil {
					e = os.WriteFile(path, expected, 0600)
				}
			case "partial":
				expected = []byte("{")
				e = os.WriteFile(path, expected, 0600)
			case "replaced-checkpoint", "replaced-lock":
				run = func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
					replaced := path
					if mode == "replaced-lock" {
						replaced = lockPath
					}
					// Replacing with identical bytes still changes the observed identity.
					b, e := os.ReadFile(replaced)
					if e != nil {
						return e
					}
					alt := replaced + ".fixture"
					if e = os.WriteFile(alt, b, 0600); e != nil {
						return e
					}
					if e = os.Rename(alt, replaced); e != nil {
						return e
					}
					if verify() == nil {
						t.Error("mutation accepted swapped inode")
					}
					return nativeTrackMutationPause(m, save, verify)
				}
			case "bad-transition":
				run = func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
					if e := m.Change("pause", m.Revision, time.Now()); e != nil {
						return e
					}
					m.Spec.Checks++
					return save(m)
				}
			case "forged-second", "pending-only":
				run = func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
					if e := m.BeginSignal(time.Now()); e != nil {
						return e
					}
					if e := save(m); e != nil {
						return e
					}
					expected, e = checkpointBytes(name, m)
					if e != nil {
						return e
					}
					if mode == "pending-only" {
						return nil
					}
					if e = m.FinishSignal(personal.SignalSame, m.History[len(m.History)-1].Digest); e != nil {
						return e
					}
					m.Spec.Checks++
					if save(m) == nil {
						t.Error("forged second accepted")
					}
					m.Spec.Checks--
					if save(m) == nil {
						t.Error("continued after rejected write")
					}
					return nil
				}
			case "callback-no-write":
				run = func(personal.Mandate, func(personal.Mandate) error, func() error) error { return nil }
			}
			if e != nil {
				t.Fatal(e)
			}
			_, e = withNativeSignalMandateMutation(t.Context(), f.State, f.M.ID, f.M.Revision, func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
				calls++
				return run(m, save, verify)
			})
			if e == nil {
				t.Fatal("unsafe mutation accepted")
			}
			if mode == "missing-lock" || mode == "missing-checkpoint" || mode == "foreign-role" || mode == "partial" {
				if calls > 0 {
					t.Fatal("unsafe preflight invoked callback")
				}
			}
			if mode == "missing-lock" {
				if _, e = os.Lstat(lockPath); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("created missing lock", e)
				}
			}
			if mode == "missing-checkpoint" {
				if _, e = os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("created missing checkpoint", e)
				}
				return
			}
			got, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(got, expected) {
				t.Fatal("changed persistent fact", e)
			}
		})
	}
}

func TestNativeTrackMutationCompleteAndCancellation(t *testing.T) {
	for _, cancelRead := range []bool{false, true} {
		t.Run(map[bool]string{true: "cancelled", false: "same"}[cancelRead], func(t *testing.T) {
			f := nativeTrackMutationFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m, e := withNativeSignalMandateMutation(ctx, f.State, f.M.ID, 1, func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
				if e := m.BeginSignal(time.Now()); e != nil {
					return e
				}
				if e := save(m); e != nil {
					return e
				}
				cold, ok, e := readNativeSignalTrack(t.Context(), f.State, f.M.ID)
				if e != nil || !ok || !reflect.DeepEqual(cold, m) || cold.History[len(cold.History)-1].Signal != personal.SignalPending {
					t.Fatal("not durable before reader boundary", e)
				}
				if e = verify(); e != nil {
					return e
				}
				result := personal.SignalSame
				digest := m.Spec.Signal.Baseline
				if cancelRead {
					cancel()
					result = personal.SignalUnavailable
					digest = ""
				}
				if e = m.FinishSignal(result, digest); e != nil {
					return e
				}
				return save(m)
			})
			want := personal.SignalSame
			if cancelRead {
				want = personal.SignalUnavailable
			}
			if e != nil || m.Revision != 2 || len(m.History) != 1 || m.History[0].Signal != want {
				t.Fatal("completion receipt", m, e)
			}
			cold, ok, e := readNativeSignalTrack(t.Context(), f.State, f.M.ID)
			if e != nil || !ok || !reflect.DeepEqual(cold, m) {
				t.Fatal("terminal cold read", e)
			}
		})
	}
}
