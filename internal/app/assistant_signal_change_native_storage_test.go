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

type nativeSignalChangeStorageFixture struct {
	F     nativeTrackFixture
	Entry PersonalEntry
}
type nativeSignalChangeStorageRun = func(personal.Mandate, personalFile, string, func() error, func(PersonalEntry) (personalFile, PersonalRecord, string, error)) error

func nativeSignalChangeFixture(t *testing.T) (nativeSignalChangeStorageFixture, PersonalScope) {
	t.Helper()
	f, s := nativeTrackStorageFixture(t)
	if _, e := claimNativeSignalTrack(t.Context(), f.State, f.Base, f.M, f.Valid); e != nil {
		t.Fatal(e)
	}
	rows, e := s.All()
	if e != nil || len(rows) != 1 {
		t.Fatal(rows, e)
	}
	entry := rows[0].Entry
	entry.Text += "，现已开放"
	digest, e := signalDigest(f.M.AgentDigest, entry)
	if e != nil {
		t.Fatal(e)
	}
	m, e := withNativeSignalMandateMutation(t.Context(), f.State, f.M.ID, 1, func(m personal.Mandate, save func(personal.Mandate) error, _ func() error) error {
		if e := m.BeginSignal(time.Now()); e != nil {
			return e
		}
		if e := save(m); e != nil {
			return e
		}
		if e := m.FinishSignal(personal.SignalChanged, digest); e != nil {
			return e
		}
		return save(m)
	})
	if e != nil || m.Revision != 2 || m.History[0].Digest != digest {
		t.Fatal(m, e)
	}
	f.M = m
	return nativeSignalChangeStorageFixture{F: f, Entry: entry}, s
}

func TestNativeSignalChangeStorageProcessRecovery(t *testing.T) {
	const key = "YIFOLD_NATIVE_SIGNAL_CHANGE_STORE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var fx nativeSignalChangeStorageFixture
		if json.Unmarshal([]byte(raw), &fx) != nil {
			os.Exit(85)
		}
		e := withNativeSignalChangeSnapshot(context.Background(), fx.F.State, fx.F.M.ID, fx.F.M.Revision, func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(PersonalEntry) (personalFile, PersonalRecord, string, error)) error {
			if verify() != nil || base != fx.F.Base || len(f.Records) != 1 {
				os.Exit(86)
			}
			actual, r, newBase, e := commit(fx.Entry)
			if e != nil || newBase == base || len(actual.Records) != 2 || r.Entry != fx.Entry || verify() != nil {
				os.Exit(87)
			}
			os.Exit(79)
			return nil
		})
		if e != nil {
			os.Exit(88)
		}
		os.Exit(89)
	}
	fx, s := nativeSignalChangeFixture(t)
	dir, _ := assistantRoot(fx.F.State)
	name := filepath.Join(dir, fx.F.M.ID+".json")
	before, e := os.ReadFile(name)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(fx)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeSignalChangeStorageProcessRecovery$")
	cmd.Env = append(os.Environ(), key+"="+string(raw))
	output, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("child: %v %s", e, output)
	}
	all, e := s.All()
	if e != nil || len(all) != 2 {
		t.Fatal("physical memory", all, e)
	}
	want := all[1]
	if want.Entry != fx.Entry || want.Expires == nil || want.Created.Before(fx.F.M.History[0].At) {
		t.Fatal(want)
	}
	_, seed, e := nativePersonalMemoryScope(fx.F.State, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	mp := filepath.Join(dir, seed.name())
	mb, e := os.ReadFile(mp)
	if e != nil {
		t.Fatal(e)
	}
	e = withNativeSignalChangeSnapshot(ctx, fx.F.State, fx.F.M.ID, fx.F.M.Revision, func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(PersonalEntry) (personalFile, PersonalRecord, string, error)) error {
		got, r, base2, e := commit(fx.Entry)
		if e != nil || base2 != base || !reflect.DeepEqual(r, want) || len(got.Records) != 2 {
			t.Fatal("reuse/expiry", r, e)
		}
		if e = verify(); e != nil {
			t.Fatal(e)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	current, e := os.ReadFile(mp)
	if e != nil || !bytes.Equal(current, mb) {
		t.Fatal("duplicate changed revision/TTL", e)
	}
	after, e := os.ReadFile(name)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("mandate bytes changed", e)
	}
}

func TestNativeSignalChangeStorageContention(t *testing.T) {
	fx, s := nativeSignalChangeFixture(t)
	start := make(chan struct{})
	result := make(chan bool, 12)
	for range 12 {
		go func() {
			<-start
			created := false
			e := withNativeSignalChangeSnapshot(t.Context(), fx.F.State, fx.F.M.ID, fx.F.M.Revision, func(_ personal.Mandate, _ personalFile, base string, _ func() error, commit func(PersonalEntry) (personalFile, PersonalRecord, string, error)) error {
				_, _, newBase, e := commit(fx.Entry)
				created = e == nil && base != newBase
				return e
			})
			result <- e == nil && created
		}()
	}
	close(start)
	wins := 0
	for range 12 {
		if <-result {
			wins++
		}
	}
	all, e := s.All()
	if wins != 1 || e != nil || len(all) != 2 {
		t.Fatal("same source created", wins, len(all), e)
	}
}

func TestNativeSignalChangeStorageRejectsAndLocks(t *testing.T) {
	for _, mode := range []string{"stale-revision", "mandate-lock-missing", "memory-lock-missing", "mandate-lock-held", "memory-lock-held", "mandate-change", "memory-change", "mandate-swap", "memory-swap", "wrong-source", "wrong-digest", "double-commit", "read-only", "historical-candidate", "ambiguous-candidates"} {
		t.Run(mode, func(t *testing.T) {
			fx, s := nativeSignalChangeFixture(t)
			dir, _ := assistantRoot(fx.F.State)
			name := filepath.Join(dir, fx.F.M.ID+".json")
			_, seed, e := nativePersonalMemoryScope(fx.F.State, "explorer")
			if e != nil {
				t.Fatal(e)
			}
			mem := filepath.Join(dir, seed.name())
			rev := fx.F.M.Revision
			var removeLock string
			if mode == "mandate-lock-missing" {
				removeLock = name + ".lock"
			}
			if mode == "memory-lock-missing" {
				removeLock = mem + ".lock"
			}
			if removeLock != "" {
				if e = os.Remove(removeLock); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "stale-revision" {
				rev--
			}
			if mode == "historical-candidate" {
				// Construct a physical prior candidate before change time using a separate
				// frozen record timestamp, not a fake later result.
				past := fx.F.M.History[0].At.Add(-time.Minute)
				_, r, e := personal.Add(nil, seed.Category, fx.Entry, personal.DefaultTTL, past)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) { return append(rows, r), r, nil }); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "ambiguous-candidates" {
				for range 2 {
					if _, e = s.Add(fx.Entry, time.Hour); e != nil {
						t.Fatal(e)
					}
				}
			}
			before, e := os.ReadFile(mem)
			if e != nil {
				t.Fatal(e)
			}
			callbacks := 0
			e = withNativeSignalChangeSnapshot(t.Context(), fx.F.State, fx.F.M.ID, rev, func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(PersonalEntry) (personalFile, PersonalRecord, string, error)) error {
				callbacks++
				switch mode {
				case "mandate-lock-held", "memory-lock-held":
					p := name + ".lock"
					if mode == "memory-lock-held" {
						p = mem + ".lock"
					}
					lease, e := lock.Acquire(p)
					if e != nil {
						t.Fatal("read callback must not hold write locks", e)
					}
					defer lease.Release()
				case "mandate-change":
					_, e := (Service{}).RunMandate(t.Context(), MandateCommand{StateDir: fx.F.State, ID: fx.F.M.ID, Action: "revoke", Revision: rev})
					if e != nil {
						t.Fatal("read callback must not block revoke", e)
					}
				case "memory-change":
					if _, e = s.Add(PersonalEntry{Kind: "intent", Text: "隔离的新资料"}, time.Hour); e != nil {
						t.Fatal("read callback must not block memory", e)
					}
					before, e = os.ReadFile(mem)
					if e != nil {
						t.Fatal(e)
					}
				case "mandate-swap", "memory-swap":
					p := name
					if mode == "memory-swap" {
						p = mem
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
				case "wrong-source":
					fx.Entry.Source = "https://example.org/other"
				case "wrong-digest":
					fx.Entry.Text += " forged"
				case "read-only":
					return verify()
				}
				actual, r, newBase, e := commit(fx.Entry)
				if mode == "historical-candidate" {
					if e != nil || len(actual.Records) != 3 || !r.Created.After(fx.F.M.History[0].At) || base == newBase {
						t.Fatal("history not treated as new confirmation", r, e)
					}
					return nil
				}
				if mode == "double-commit" {
					if e != nil || newBase == base {
						t.Fatal(e)
					}
					before, e = os.ReadFile(mem)
					if e != nil {
						t.Fatal(e)
					}
					if _, _, _, e = commit(fx.Entry); e == nil {
						t.Fatal("second commit accepted")
					}
				}
				return e
			})
			if mode == "read-only" || mode == "historical-candidate" {
				if e != nil {
					t.Fatal(e)
				}
				if mode == "historical-candidate" {
					return
				}
			} else if e == nil {
				t.Fatal("bad state accepted")
			}
			if removeLock != "" {
				if callbacks != 0 {
					t.Fatal("invalid preflight callback")
				}
				if _, e = os.Lstat(removeLock); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("missing lock created", e)
				}
			}
			after, e := os.ReadFile(mem)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("modified memory despite denial", e)
			}
		})
	}
}
