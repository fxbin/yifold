package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeTodoReminderAckStorageFixture struct {
	State, Base          string
	Checkpoint           nativeTodoReminderCheckpoint
	Record               PersonalRecord
	Reviewed, ValidUntil time.Time
}

func nativeTodoReminderAckStorageReadFixture(t *testing.T, state, mandateID, reminderID string) nativeTodoReminderAckStorageFixture {
	t.Helper()
	c, r, base, status, e := readNativeTodoReminderAck(t.Context(), state, mandateID, reminderID)
	if e != nil || status != "open" || r.Closed != nil || c.State != "created" {
		t.Fatal(c, r, base, status, e)
	}
	now := time.Now().UTC()
	return nativeTodoReminderAckStorageFixture{state, base, c, r, now, now.Add(5 * time.Minute)}
}
func nativeTodoReminderAckStorageSetup(t *testing.T) nativeTodoReminderAckStorageFixture {
	t.Helper()
	f := nativeTodoReminderStorageSetup(t)
	if _, e := f.register(t.Context()); e != nil {
		t.Fatal(e)
	}
	v, e := (Service{}).CheckNativeTodoReminder(t.Context(), f.State, NativeTodoReminderCheckRequest{MandateID: f.C.MandateID, Revision: f.C.Revision, AllowLocalReminder: true})
	if e != nil || v.State != "created" || v.ReminderObservation != "found" {
		t.Fatal(v, e)
	}
	return nativeTodoReminderAckStorageReadFixture(t, f.State, f.C.MandateID, f.C.ReminderID)
}
func (f nativeTodoReminderAckStorageFixture) apply(ctx context.Context, clock func() time.Time, verify func(time.Time) error) (PersonalRecord, string, error) {
	return applyNativeTodoReminderAck(ctx, f.State, f.Checkpoint, f.Base, f.Record, f.Reviewed, f.ValidUntil, clock, verify)
}
func (f nativeTodoReminderAckStorageFixture) read(ctx context.Context) (nativeTodoReminderCheckpoint, PersonalRecord, string, string, error) {
	return readNativeTodoReminderAck(ctx, f.State, f.Checkpoint.MandateID, f.Checkpoint.ReminderID)
}
func (f nativeTodoReminderAckStorageFixture) path(t *testing.T) string {
	t.Helper()
	p, e := assistantRoot(f.State)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func nativeTodoReminderAckStorageProof(time.Time) error { return nil }
func nativeTodoReminderAckStoragePartition(t *testing.T, state string) (personalFile, string) {
	t.Helper()
	seed, e := nativeTodoReminderSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	root, _, e := openAssistantProbeRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || s.absent {
		t.Fatal(e)
	}
	return s.file, s.baseDigest
}
func TestNativeTodoReminderAckStorageExactAndHistory(t *testing.T) {
	// Preserve a real stopped wait receipt as well as all original mandate
	// and todo bytes, while acknowledging only one of two reminders.
	w := nativeTodoReminderWaitStorageSetup(t)
	h, e := w.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if e = nativeTodoReminderWaitStorageStop(h); e != nil {
		t.Fatal(e)
	}
	h.Close()
	v, e := (Service{}).CheckNativeTodoReminder(t.Context(), w.State, NativeTodoReminderCheckRequest{MandateID: w.Grant.MandateID, Revision: w.Grant.Revision, AllowLocalReminder: true})
	if e != nil || v.State != "created" {
		t.Fatal(v, e)
	}
	scope := nativeTodoReminderTestScope(t, w.State, contract.CapabilityReminder)
	at := time.Now().UTC().Add(time.Hour)
	other, e := scope.Add(PersonalEntry{Text: "isolated unrelated reminder", At: &at}, 0)
	if e != nil {
		t.Fatal(e)
	}
	f := nativeTodoReminderAckStorageReadFixture(t, w.State, w.Grant.MandateID, w.Grant.ReminderID)
	path := f.path(t)
	before, base := nativeTodoReminderAckStoragePartition(t, f.State)
	names := nativeTodoReminderHistoryTestSnapshot(t, path)
	todoSeed, e := nativeTodoSeed(f.State)
	if e != nil {
		t.Fatal(e)
	}
	// Acknowledge while the independent todo lock is held: no read/write or
	// lock acquisition of that partition is required by this narrower action.
	todoLock, e := lock.Acquire(filepath.Join(path, todoSeed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	defer todoLock.Release()
	checked := 0
	saved, newBase, e := f.apply(t.Context(), time.Now, func(now time.Time) error {
		checked++
		for _, p := range []string{nativeTodoReminderName(f.Checkpoint.MandateID) + ".lock", before.name() + ".lock"} {
			if l, e := lock.Acquire(filepath.Join(path, p)); e == nil {
				l.Release()
				t.Fatal("proof outside original exclusive lock", p)
			}
		}
		if now.Before(f.Reviewed) || !now.Before(f.ValidUntil) {
			t.Fatal("proof outside review time")
		}
		return nil
	})
	if e != nil || checked != 1 || saved.Closed == nil || saved.Closed.Before(f.Reviewed) || newBase == base {
		t.Fatal(saved, newBase, checked, e)
	}
	expected := f.Record
	expected.Closed = saved.Closed
	if !reflect.DeepEqual(saved, expected) {
		t.Fatal("unexpected mutation", saved)
	}
	after, current := nativeTodoReminderAckStoragePartition(t, f.State)
	if current != newBase || after.Revision == before.Revision || after.Revision == "" || !reflect.DeepEqual(after.Reviewed, before.Reviewed) || len(after.Records) != len(before.Records) {
		t.Fatal(after, current)
	}
	for _, r := range after.Records {
		if r.ID == other.ID && !reflect.DeepEqual(r, other) {
			t.Fatal("unrelated changed")
		}
	}
	got, cold, b, status, e := f.read(t.Context())
	if e != nil || status != "closed" || !reflect.DeepEqual(cold, saved) || b != newBase || !reflect.DeepEqual(got, f.Checkpoint) {
		t.Fatal(got, cold, b, status, e)
	}
	actualNames := nativeTodoReminderHistoryTestSnapshot(t, path)
	delete(names, before.name())
	delete(actualNames, before.name())
	if !reflect.DeepEqual(names, actualNames) {
		t.Fatal("other bytes changed")
	}
	if _, _, e = f.apply(t.Context(), time.Now, nativeTodoReminderAckStorageProof); e == nil {
		t.Fatal("old acknowledgement replay")
	}
	// Historical created receipt continues to report an existing record,
	// preserving old observation semantics despite the current close.
	v, e = (Service{}).ReadNativeTodoReminderStatus(t.Context(), f.State, f.Checkpoint.MandateID)
	if e != nil || v.State != "created" || v.ReminderObservation != "found" {
		t.Fatal(v, e)
	}
}
func TestNativeTodoReminderAckStorageContention(t *testing.T) {
	f := nativeTodoReminderAckStorageSetup(t)
	start := make(chan struct{})
	wins := make(chan bool, 12)
	for range 12 {
		go func() {
			<-start
			_, _, e := f.apply(t.Context(), time.Now, nativeTodoReminderAckStorageProof)
			wins <- e == nil
		}()
	}
	close(start)
	n := 0
	for range 12 {
		if <-wins {
			n++
		}
	}
	_, r, base, status, e := f.read(t.Context())
	if n != 1 || e != nil || status != "closed" || r.Closed == nil || base == f.Base {
		t.Fatal(n, r, base, status, e)
	}
}
func TestNativeTodoReminderAckStorageStaleAndTime(t *testing.T) {
	for _, mode := range []string{"other-change", "cli-close", "bad-base", "bad-record", "bad-mandate", "already-closed", "expired", "future", "callback-reject", "callback-expiry", "callback-clock-regress", "acquire-clock-regress", "cancelled", "mandate-lock", "reminder-lock", "missing-reminder-lock", "missing-mandate-lock", "historical-expiry"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderAckStorageSetup(t)
			path := f.path(t)
			scope := nativeTodoReminderTestScope(t, f.State, contract.CapabilityReminder)
			clock := time.Now
			verify := nativeTodoReminderAckStorageProof
			ctx := t.Context()
			calls := 0
			seed, e := nativeTodoReminderSeed(f.State)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "other-change":
				at := time.Now().UTC()
				if _, e = scope.Add(PersonalEntry{Text: "other new record", At: &at}, 0); e != nil {
					t.Fatal(e)
				}
			case "cli-close", "already-closed":
				closed, e := scope.Close(f.Record.ID, false)
				if e != nil {
					t.Fatal(e)
				}
				if mode == "already-closed" {
					f.Record = closed
				}
			case "bad-base":
				f.Base = f.Checkpoint.RecordDigest
			case "bad-record":
				f.Record.Text = "not the bound reminder"
			case "bad-mandate":
				f.Checkpoint.Revision++
			case "expired":
				clock = func() time.Time { return f.ValidUntil }
			case "future":
				clock = func() time.Time { return f.Reviewed.Add(-time.Second) }
			case "callback-reject":
				verify = func(time.Time) error { calls++; return ErrTaskConflict }
			case "callback-expiry", "callback-clock-regress":
				at := f.Reviewed
				clock = func() time.Time { return at }
				verify = func(time.Time) error {
					calls++
					if mode == "callback-expiry" {
						at = f.ValidUntil
					} else {
						at = f.Reviewed.Add(-time.Second)
					}
					return nil
				}
			case "acquire-clock-regress":
				calls = 0
				clock = func() time.Time {
					calls++
					if calls == 1 {
						return f.Reviewed.Add(time.Second)
					}
					return f.Reviewed.Add(500 * time.Millisecond)
				}
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "mandate-lock", "reminder-lock":
				p := nativeTodoReminderName(f.Checkpoint.MandateID) + ".lock"
				if mode == "reminder-lock" {
					p = seed.name() + ".lock"
				}
				l, e := lock.Acquire(filepath.Join(path, p))
				if e != nil {
					t.Fatal(e)
				}
				defer l.Release()
			case "missing-reminder-lock":
				if e = os.Remove(filepath.Join(path, seed.name()+".lock")); e != nil {
					t.Fatal(e)
				}
			case "missing-mandate-lock":
				if e = os.Remove(filepath.Join(path, nativeTodoReminderName(f.Checkpoint.MandateID)+".lock")); e != nil {
					t.Fatal(e)
				}
			case "historical-expiry":
				f.Reviewed = f.Checkpoint.Until.Add(time.Hour)
				f.ValidUntil = f.Reviewed.Add(5 * time.Minute)
				clock = func() time.Time { return f.Reviewed }
			}
			before := nativeTodoReminderHistoryTestSnapshot(t, path)
			r, _, e := f.apply(ctx, clock, verify)
			if mode == "historical-expiry" {
				if e != nil || r.Closed == nil || !r.Closed.Equal(f.Reviewed) {
					t.Fatal(r, e)
				}
				return
			}
			if e == nil {
				t.Fatal("invalid/stale ack accepted", r)
			}
			if mode == "callback-reject" || mode == "callback-expiry" || mode == "callback-clock-regress" {
				if calls != 1 {
					t.Fatal("proof callback count", calls)
				}
			}
			if mode == "acquire-clock-regress" && calls != 2 {
				t.Fatal("initial-to-lock regression not rejected", calls)
			}
			if !reflect.DeepEqual(before, nativeTodoReminderHistoryTestSnapshot(t, path)) {
				t.Fatal("rejected ack changed bytes")
			}
		})
	}
}
func TestNativeTodoReminderAckStorageReadStates(t *testing.T) {
	for _, mode := range []string{"wrong-id", "missing-mandate", "record-removed", "record-diverged", "root-missing", "record-fifo", "reminder-lock-missing", "armed", "pending-found", "tombstone"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "record-fifo" && runtime.GOOS == "windows" {
				t.Skip("Unix FIFO fixture")
			}
			if mode == "armed" || mode == "pending-found" || mode == "tombstone" {
				f := nativeTodoReminderStorageSetup(t)
				path := f.path(t)
				if mode == "tombstone" {
					if e := os.WriteFile(filepath.Join(path, nativeTodoReminderName(f.C.MandateID)+".lock"), nil, 0600); e != nil {
						t.Fatal(e)
					}
				} else {
					if _, e := f.register(t.Context()); e != nil {
						t.Fatal(e)
					}
					if mode == "pending-found" {
						c, e := f.mutate(t.Context(), 1, nativeTodoReminderStorageControl("pending"))
						if e != nil {
							t.Fatal(e)
						}
						seed, e := nativeTodoReminderSeed(f.State)
						if e != nil {
							t.Fatal(e)
						}
						e = withAssistantState(f.State, seed.name(), true, func(root *os.Root) error {
							at := *c.ReminderCreatedAt
							_, r, e := personal.Add(nil, contract.CapabilityReminder, PersonalEntry{Text: nativeTodoReminderText(c.RecordID), At: &at}, 0, at)
							if e != nil {
								return e
							}
							r.ID = c.ReminderID
							seed.Records = []PersonalRecord{r}
							return seed.write(root)
						})
						if e != nil {
							t.Fatal(e)
						}
					}
				}
				got, r, base, status, e := readNativeTodoReminderAck(t.Context(), f.State, f.C.MandateID, f.C.ReminderID)
				want := "unconfirmed"
				if mode == "armed" {
					want = "not_created"
				}
				if e != nil || status != want || r.ID != "" || got.MandateID != "" || base != "" {
					t.Fatal(got, r, status, e)
				}
				return
			}
			f := nativeTodoReminderAckStorageSetup(t)
			path := f.path(t)
			want := "unconfirmed"
			scope := nativeTodoReminderTestScope(t, f.State, contract.CapabilityReminder)
			id, reminder := f.Checkpoint.MandateID, f.Checkpoint.ReminderID
			seed, e := nativeTodoReminderSeed(f.State)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "wrong-id":
				reminder = domain.NewID("item")
			case "missing-mandate":
				id = domain.NewID("mandate")
				want = "not_found"
			case "record-removed":
				if _, e = scope.Close(reminder, true); e != nil {
					t.Fatal(e)
				}
				want = "not_found"
			case "record-diverged":
				e = withAssistantState(f.State, seed.name(), true, func(root *os.Root) error {
					if e := seed.read(root); e != nil {
						return e
					}
					seed.Records[0].Text = "different synthetic reminder"
					return seed.write(root)
				})
				if e != nil {
					t.Fatal(e)
				}
			case "root-missing":
				if e = os.Rename(path, path+".saved"); e != nil {
					t.Fatal(e)
				}
				want = "not_found"
			case "record-fifo":
				p := filepath.Join(path, seed.name())
				if e = os.Remove(p); e != nil {
					t.Fatal(e)
				}
				if e = exec.Command("mkfifo", "-m", "600", p).Run(); e != nil {
					t.Fatal(e)
				}
			case "reminder-lock-missing":
				if e = os.Remove(filepath.Join(path, seed.name()+".lock")); e != nil {
					t.Fatal(e)
				}
			}
			c, r, base, status, e := readNativeTodoReminderAck(t.Context(), f.State, id, reminder)
			if e != nil || status != want || c.MandateID != "" || r.ID != "" || base != "" {
				t.Fatal(c, r, status, e)
			}
		})
	}
}
func TestNativeTodoReminderAckStoragePinnedAfterProof(t *testing.T) {
	for _, mode := range []string{"same-bytes-reminder", "same-bytes-mandate", "reminder-lock-swap", "root-swap"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderAckStorageSetup(t)
			path := f.path(t)
			seed, e := nativeTodoReminderSeed(f.State)
			if e != nil {
				t.Fatal(e)
			}
			called := false
			if _, _, e = f.apply(t.Context(), time.Now, func(time.Time) error {
				called = true
				switch mode {
				case "same-bytes-reminder", "same-bytes-mandate":
					name := seed.name()
					if mode == "same-bytes-mandate" {
						name = nativeTodoReminderName(f.Checkpoint.MandateID)
					}
					root, _, e := openAssistantProbeRoot(path)
					if e != nil {
						t.Fatal(e)
					}
					defer root.Close()
					raw, e := readAssistantData(root, name)
					if e != nil {
						t.Fatal(e)
					}
					return writeAssistantData(root, name, raw)
				case "reminder-lock-swap":
					p := filepath.Join(path, seed.name()+".lock")
					if e := os.Rename(p, p+".saved"); e != nil {
						return e
					}
					return os.WriteFile(p, nil, 0600)
				case "root-swap":
					if e := os.Rename(path, path+".saved"); e != nil {
						return e
					}
					return os.Mkdir(path, 0700)
				}
				return nil
			}); e == nil || !called {
				t.Fatal("changed preimage published", e, called)
			}
			if mode != "root-swap" {
				_, r, _, status, e := f.read(t.Context())
				if e != nil || status != "open" || r.Closed != nil {
					t.Fatal(r, status, e)
				}
			}
		})
	}
}
func TestNativeTodoReminderAckStorageProcessExit(t *testing.T) {
	const key = "YIFOLD_NATIVE_TODO_REMINDER_ACK_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var f nativeTodoReminderAckStorageFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(85)
		}
		r, base, e := f.apply(context.Background(), time.Now, nativeTodoReminderAckStorageProof)
		if e != nil || r.Closed == nil || base == f.Base {
			os.Exit(86)
		}
		// Durable write/readback succeeded; simulate the client never
		// receiving the mutation response and independently cold-read below.
		os.Exit(79)
	}
	f := nativeTodoReminderAckStorageSetup(t)
	raw, e := json.Marshal(f)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeTodoReminderAckStorageProcessExit$")
	cmd.Env = append(os.Environ(), key+"="+string(raw))
	out, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatal("child", e, string(out))
	}
	c, r, base, status, e := f.read(ctx)
	expected := f.Record
	expected.Closed = r.Closed
	if e != nil || status != "closed" || r.Closed == nil || !reflect.DeepEqual(r, expected) || base == f.Base || !reflect.DeepEqual(c, f.Checkpoint) {
		t.Fatal(c, r, status, e)
	}
	if _, _, e = f.apply(ctx, time.Now, nativeTodoReminderAckStorageProof); e == nil {
		t.Fatal("replayed lost receipt")
	}
}
