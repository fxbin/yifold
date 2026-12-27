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

type nativeBaselineStorageFixture struct {
	FX       nativeSignalChangeStorageFixture
	Selected string
}

func nativeBaselineStorageSetup(t *testing.T) (nativeBaselineStorageFixture, PersonalScope) {
	t.Helper()
	fx, s := nativeSignalChangeFixture(t)
	var signal string
	e := withNativeSignalChangeSnapshot(t.Context(), fx.F.State, fx.F.M.ID, fx.F.M.Revision, func(_ personal.Mandate, _ personalFile, _ string, _ func() error, commit func(PersonalEntry) (personalFile, PersonalRecord, string, error)) error {
		_, r, _, e := commit(fx.Entry)
		signal = r.ID
		return e
	})
	if e != nil || signal == "" {
		t.Fatal(e)
	}
	return nativeBaselineStorageFixture{FX: fx, Selected: signal}, s
}

func nativeBaselineStorageApply(ctx context.Context, x nativeBaselineStorageFixture) (out personal.Mandate, err error) {
	err = withNativeSignalBaselineSnapshot(ctx, x.FX.F.State, x.FX.F.M.ID, x.FX.F.M.Revision, func(_ personal.Mandate, _ personalFile, _ string, _ func() error, commit func(string) (personal.Mandate, error)) error {
		var e error
		out, e = commit(x.Selected)
		return e
	})
	return out, err
}

func TestNativeBaselineStorageProcessExit(t *testing.T) {
	const key = "YIFOLD_NATIVE_BASELINE_STORE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var x nativeBaselineStorageFixture
		if json.Unmarshal([]byte(raw), &x) != nil {
			os.Exit(85)
		}
		e := withNativeSignalBaselineSnapshot(context.Background(), x.FX.F.State, x.FX.F.M.ID, x.FX.F.M.Revision, func(_ personal.Mandate, _ personalFile, _ string, verify func() error, commit func(string) (personal.Mandate, error)) error {
			m, e := commit(x.Selected)
			if e != nil || m.Revision != x.FX.F.M.Revision+1 || m.History[0].Signal != personal.SignalAccepted || verify() != nil {
				os.Exit(86)
			}
			os.Exit(79)
			return nil
		})
		if e != nil {
			os.Exit(87)
		}
		os.Exit(88)
	}
	x, s := nativeBaselineStorageSetup(t)
	old := x.FX.F.M
	rows, e := s.All()
	if e != nil || len(rows) != 2 {
		t.Fatal(e)
	}
	dir, _ := assistantRoot(x.FX.F.State)
	_, seed, e := nativePersonalMemoryScope(x.FX.F.State, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	mem := filepath.Join(dir, seed.name())
	before, e := os.ReadFile(mem)
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(mem)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(x)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeBaselineStorageProcessExit$")
	cmd.Env = append(os.Environ(), key+"="+string(raw))
	output, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("child recovery: %v %s", e, output)
	}
	m, ok, e := readNativeSignalTrack(ctx, x.FX.F.State, old.ID)
	if e != nil || !ok || m.Revision != old.Revision+1 || len(m.History) != len(old.History) || !reflect.DeepEqual(old.Spec, m.Spec) || !m.Next.Equal(old.Next) || !m.Created.Equal(old.Created) || m.AgentDigest != old.AgentDigest || m.State != old.State {
		t.Fatal("state invariants", m, e)
	}
	expected := old
	expected.History = append([]personal.Check(nil), old.History...)
	if e = expected.AcknowledgeSignal(old.Revision, old.History[0].Digest, m.Updated); e != nil || !reflect.DeepEqual(m, expected) {
		t.Fatal("not exact ack", e)
	}
	after, e := os.ReadFile(mem)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("memory bytes changed", e)
	}
	nowInfo, e := os.Stat(mem)
	if e != nil || !os.SameFile(info, nowInfo) {
		t.Fatal("memory rewritten", e)
	}
	if _, e = nativeBaselineStorageApply(ctx, x); e == nil {
		t.Fatal("old ack replayed")
	}
	_, e = withNativeSignalMandateMutation(ctx, x.FX.F.State, old.ID, m.Revision, func(m personal.Mandate, save func(personal.Mandate) error, _ func() error) error {
		// Check domain future baseline without changing device time or consuming budget.
		if e := m.BeginSignal(m.Next); e != nil {
			return e
		}
		if m.History[len(m.History)-1].Digest != old.History[0].Digest {
			t.Fatal("next check did not inherit acknowledged digest")
		}
		return errors.New("synthetic domain probe must not save")
	})
	if e == nil {
		t.Fatal("probe unexpectedly wrote")
	}
	cold, ok, e := readNativeSignalTrack(ctx, x.FX.F.State, old.ID)
	if e != nil || !ok || !reflect.DeepEqual(cold, expected) {
		t.Fatal("probe changed state", e)
	}
}

func TestNativeBaselineStorageContention(t *testing.T) {
	x, _ := nativeBaselineStorageSetup(t)
	start := make(chan struct{})
	out := make(chan error, 12)
	for range 12 {
		go func() { <-start; _, e := nativeBaselineStorageApply(t.Context(), x); out <- e }()
	}
	close(start)
	wins := 0
	for range 12 {
		if <-out == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatal("winning ack count", wins)
	}
	m, ok, e := readNativeSignalTrack(t.Context(), x.FX.F.State, x.FX.F.M.ID)
	if e != nil || !ok || m.Revision != x.FX.F.M.Revision+1 || m.History[0].Signal != personal.SignalAccepted {
		t.Fatal(m, e)
	}
}

func TestNativeBaselineStorageRejectsAndLocks(t *testing.T) {
	for _, mode := range []string{"stale-revision", "wrong-id", "original-id", "wrong-digest", "wrong-source", "old-record", "expired-record", "mandate-lock-held", "memory-lock-held", "mandate-lock-missing", "memory-lock-missing", "mandate-swap", "memory-swap", "removed-candidate", "revoked", "readonly", "second-commit"} {
		t.Run(mode, func(t *testing.T) {
			x, s := nativeBaselineStorageSetup(t)
			f := x.FX.F
			dir, _ := assistantRoot(f.State)
			_, seed, e := nativePersonalMemoryScope(f.State, "explorer")
			if e != nil {
				t.Fatal(e)
			}
			mp := filepath.Join(dir, seed.name())
			mandatePath := filepath.Join(dir, f.M.ID+".json")
			selected, rev := x.Selected, f.M.Revision
			switch mode {
			case "stale-revision":
				rev--
			case "wrong-id":
				selected = "bad"
			case "original-id":
				selected = f.M.Spec.Signal.RecordID
			case "wrong-digest", "wrong-source", "old-record", "expired-record":
				entry := x.FX.Entry
				now := time.Now()
				if mode == "wrong-digest" {
					entry.Text += " forged"
				}
				if mode == "wrong-source" {
					entry.Source = "https://example.org/unrelated"
				}
				if mode == "old-record" {
					now = f.M.History[0].At.Add(-time.Minute)
				}
				// Create a record whose absolute expiration is already past, physically
				// persisted on the local fixture, while the mandate and original remain valid.
				ttl := time.Hour
				if mode == "expired-record" {
					now = f.M.History[0].At
					ttl = time.Nanosecond
				}
				_, r, e := personal.Add(nil, seed.Category, entry, ttl, now)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) { return append(rows, r), r, nil }); e != nil {
					t.Fatal(e)
				}
				selected = r.ID
			case "mandate-lock-missing":
				if e = os.Remove(mandatePath + ".lock"); e != nil {
					t.Fatal(e)
				}
			case "memory-lock-missing":
				if e = os.Remove(mp + ".lock"); e != nil {
					t.Fatal(e)
				}
			}
			mBefore, e := os.ReadFile(mandatePath)
			if e != nil {
				t.Fatal(e)
			}
			fBefore, e := os.ReadFile(mp)
			if e != nil {
				t.Fatal(e)
			}
			calls := 0
			e = withNativeSignalBaselineSnapshot(t.Context(), f.State, f.M.ID, rev, func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(string) (personal.Mandate, error)) error {
				calls++
				switch mode {
				case "mandate-lock-held", "memory-lock-held":
					p := mandatePath + ".lock"
					if mode == "memory-lock-held" {
						p = mp + ".lock"
					}
					lease, e := lock.Acquire(p)
					if e != nil {
						t.Fatal("preview held write lock", e)
					}
					defer lease.Release()
				case "mandate-swap", "memory-swap":
					p := mandatePath
					if mode == "memory-swap" {
						p = mp
					}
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
				case "removed-candidate":
					if _, e = s.Close(selected, true); e != nil {
						t.Fatal(e)
					}
					fBefore, e = os.ReadFile(mp)
					if e != nil {
						t.Fatal(e)
					}
				case "revoked":
					if _, e = (Service{}).RunMandate(t.Context(), MandateCommand{StateDir: x.FX.F.State, ID: x.FX.F.M.ID, Action: "revoke", Revision: rev}); e != nil {
						t.Fatal(e)
					}
					mBefore, e = os.ReadFile(mandatePath)
					if e != nil {
						t.Fatal(e)
					}
				case "readonly":
					if _, e = nativeSignalBaselineCandidate(m, f, selected, time.Now()); e != nil {
						t.Fatal(e)
					}
					return verify()
				}
				_, e := commit(selected)
				if mode == "second-commit" {
					if e != nil {
						t.Fatal(e)
					}
					mBefore, e = os.ReadFile(mandatePath)
					if e != nil {
						t.Fatal(e)
					}
					_, e = commit(selected)
				}
				return e
			})
			if mode == "readonly" {
				if e != nil {
					t.Fatal(e)
				}
			} else if e == nil {
				t.Fatal("invalid ack accepted")
			}
			if mode == "stale-revision" || mode == "mandate-lock-missing" || mode == "memory-lock-missing" {
				if calls != 0 {
					t.Fatal("invalid preflight entered callback")
				}
			}
			ma, e := os.ReadFile(mandatePath)
			if e != nil || !bytes.Equal(ma, mBefore) {
				t.Fatal("mandate mutated", e)
			}
			fa, e := os.ReadFile(mp)
			if e != nil || !bytes.Equal(fa, fBefore) {
				t.Fatal("memory mutated", e)
			}
		})
	}
}
