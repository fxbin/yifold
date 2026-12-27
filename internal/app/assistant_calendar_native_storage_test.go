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

type nativeCalendarStorageFixture struct {
	State, Base, Action  string
	Seed                 personalFile
	Record               PersonalRecord
	Reviewed, ValidUntil time.Time
}

func nativeCalendarStorageSetup(t *testing.T) nativeCalendarStorageFixture {
	t.Helper()
	state := filepath.Join(t.TempDir(), "absent")
	seed, e := nativeCalendarSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	_, base, absent, e := readNativeCalendarFile(state, seed)
	if e != nil || !absent {
		t.Fatal(absent, e)
	}
	now := time.Now().UTC()
	start := now.Add(-48 * time.Hour)
	end := start.Add(2 * time.Hour)
	r := PersonalRecord{ID: domain.NewID("item"), Category: contract.CapabilityCalendar, Entry: PersonalEntry{Text: "isolated calendar fixture", At: &start, Until: &end}, Created: now}
	return nativeCalendarStorageFixture{state, base, "add", seed, r, now, now.Add(5 * time.Minute)}
}
func (f nativeCalendarStorageFixture) apply(ctx context.Context, clock func() time.Time, verify func(time.Time) error) (personalFile, PersonalRecord, string, error) {
	return applyNativeCalendarChange(ctx, f.State, f.Seed, f.Base, f.Action, f.Record, f.Reviewed, f.ValidUntil, clock, verify)
}
func nativeCalendarStorageProof(time.Time) error { return nil }
func (f nativeCalendarStorageFixture) read(t *testing.T) (personalFile, string, bool) {
	t.Helper()
	r, b, absent, e := readNativeCalendarFile(f.State, f.Seed)
	if e != nil {
		t.Fatal(e)
	}
	return r, b, absent
}
func (f nativeCalendarStorageFixture) cancel(t *testing.T, record PersonalRecord, base string) nativeCalendarStorageFixture {
	t.Helper()
	f.Action = "cancel"
	f.Record = record
	f.Base = base
	f.Reviewed = time.Now().UTC()
	f.ValidUntil = f.Reviewed.Add(5 * time.Minute)
	return f
}
func (f nativeCalendarStorageFixture) path(t *testing.T) string {
	t.Helper()
	p, e := assistantRoot(f.State)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestNativeCalendarStorageExactAndHistory(t *testing.T) {
	f := nativeCalendarStorageSetup(t)
	if _, e := os.Lstat(f.State); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("readonly preview created root", e)
	}
	got, r, base, e := f.apply(t.Context(), time.Now, nativeCalendarStorageProof)
	if e != nil || !reflect.DeepEqual(r, f.Record) || len(got.Records) != 1 || got.Revision == "" || base == f.Base {
		t.Fatal(got, r, base, e)
	}
	path := f.path(t)
	// Malformed unrelated partitions are not opened or rewritten by calendar.
	todoSeed, e := nativeTodoSeed(f.State)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(path, todoSeed.name()), []byte("corrupt unrelated fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	next := f
	next.Base = base
	next.Record.ID = domain.NewID("item")
	next.Record.Text = "overlapping but different event"
	next.Reviewed = time.Now().UTC()
	next.ValidUntil = next.Reviewed.Add(5 * time.Minute)
	next.Record.Created = next.Reviewed
	got2, r2, base2, e := next.apply(t.Context(), time.Now, nativeCalendarStorageProof)
	if e != nil || len(got2.Records) != 2 || !reflect.DeepEqual(got2.Records[0], r) || !reflect.DeepEqual(r2, next.Record) {
		t.Fatal(got2, r2, e)
	}
	before := nativeTodoReminderHistoryTestSnapshot(t, path)
	beforeFile := got2
	cancelled := f.cancel(t, r, base2)
	calls := 0
	actual, closed, base3, e := cancelled.apply(t.Context(), time.Now, func(now time.Time) error {
		calls++
		if l, e := lock.Acquire(filepath.Join(path, f.Seed.name()+".lock")); e == nil {
			l.Release()
			t.Fatal("callback outside original CLI lock")
		}
		if now.Before(cancelled.Reviewed) || !now.Before(cancelled.ValidUntil) {
			t.Fatal("callback outside review")
		}
		return nil
	})
	want := r
	want.Closed = closed.Closed
	if e != nil || calls != 1 || closed.Closed == nil || !reflect.DeepEqual(closed, want) || actual.Revision == beforeFile.Revision || len(actual.Records) != 2 || !reflect.DeepEqual(actual.Records[1], r2) || base3 == base2 {
		t.Fatal(actual, closed, base3, e, calls)
	}
	after := nativeTodoReminderHistoryTestSnapshot(t, path)
	delete(before, f.Seed.name())
	delete(after, f.Seed.name())
	if !reflect.DeepEqual(before, after) {
		t.Fatal("other records/files changed")
	}
	cold, coldBase, absent := f.read(t)
	if absent || coldBase != base3 || !reflect.DeepEqual(cold, actual) {
		t.Fatal(cold, coldBase, absent)
	}
	if _, _, _, e = cancelled.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("stale cancel replay")
	}
	// Explicit re-add of a cancelled record is a distinct ID; no deletion or
	// automatic reopening is involved.
	addAgain := f
	addAgain.Base = base3
	addAgain.Record.ID = domain.NewID("item")
	addAgain.Reviewed = time.Now().UTC()
	addAgain.ValidUntil = addAgain.Reviewed.Add(5 * time.Minute)
	addAgain.Record.Created = addAgain.Reviewed
	out, newRecord, _, e := addAgain.apply(t.Context(), time.Now, nativeCalendarStorageProof)
	if e != nil || newRecord.ID == closed.ID || len(out.Records) != 3 || !reflect.DeepEqual(out.Records[0], closed) {
		t.Fatal(out, newRecord, e)
	}
}
func TestNativeCalendarStorageContention(t *testing.T) {
	for _, sameID := range []bool{true, false} {
		name := "distinct-item-ids"
		if sameID {
			name = "same-item-id"
		}
		t.Run(name, func(t *testing.T) {
			f := nativeCalendarStorageSetup(t)
			start := make(chan struct{})
			wins := make(chan bool, 12)
			for range 12 {
				go func() {
					local := f
					if !sameID {
						local.Record.ID = domain.NewID("item")
					}
					<-start
					_, _, _, e := local.apply(t.Context(), time.Now, nativeCalendarStorageProof)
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
			actual, _, absent := f.read(t)
			if n != 1 || absent || len(actual.Records) != 1 {
				t.Fatal(n, actual, absent)
			}
		})
	}
}
func TestNativeCalendarStorageLegacyOffsetAndOpaque(t *testing.T) {
	f := nativeCalendarStorageSetup(t)
	scope := nativeTodoReminderTestScope(t, f.State, contract.CapabilityCalendar)
	start, e := time.Parse(time.RFC3339, "2026-12-27T22:00:00+08:00")
	if e != nil {
		t.Fatal(e)
	}
	end, e := time.Parse(time.RFC3339, "2026-12-28T01:00:00+08:00")
	if e != nil {
		t.Fatal(e)
	}
	legacy, e := scope.Add(PersonalEntry{Text: "same event across offsets", At: &start, Until: &end}, 0)
	if e != nil {
		t.Fatal(e)
	}
	opaque, e := scope.Add(PersonalEntry{Text: "opaque legacy\ttext", At: &start, Until: &end}, 0)
	if e != nil {
		t.Fatal(e)
	}
	actual, base, _ := f.read(t)
	dup := f
	dup.Base = base
	dup.Record.Text = legacy.Text
	utcStart, utcEnd := start.UTC(), end.UTC()
	dup.Record.At = &utcStart
	dup.Record.Until = &utcEnd
	if _, _, _, e = dup.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("duplicate absolute instants accepted")
	}
	legacyStored, ok := nativeFindMemory(actual, legacy.ID)
	if !ok {
		t.Fatal("legacy missing")
	}
	cancel := f.cancel(t, legacyStored, base)
	out, closed, base2, e := cancel.apply(t.Context(), time.Now, nativeCalendarStorageProof)
	want := legacyStored
	want.Closed = closed.Closed
	if e != nil || closed.Closed == nil || !reflect.DeepEqual(want, closed) || closed.At.UTC() != utcStart {
		t.Fatal(closed, e)
	}
	opaqueStored, ok := nativeFindMemory(out, opaque.ID)
	if !ok {
		t.Fatal("opaque missing")
	}
	cancel = f.cancel(t, opaqueStored, base2)
	_, closed, base3, e := cancel.apply(t.Context(), time.Now, nativeCalendarStorageProof)
	want = opaqueStored
	want.Closed = closed.Closed
	if e != nil || closed.Closed == nil || !reflect.DeepEqual(want, closed) {
		t.Fatal(closed, e)
	}
	newOpaque := f
	newOpaque.Base = base3
	newOpaque.Record.Text = opaque.Text
	if _, _, _, e = newOpaque.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("new opaque text accepted")
	}
}
func TestNativeCalendarStoragePreflight(t *testing.T) {
	for _, mode := range []string{"wrong-seed", "wrong-category", "bad-base", "bad-id", "bad-text", "missing-start", "missing-end", "end-equal", "end-before", "zero-date", "year-overflow", "noncanonical-offset", "closed-add", "bad-review", "expired", "future", "cancel-missing", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeCalendarStorageSetup(t)
			clock := time.Now
			ctx := t.Context()
			switch mode {
			case "wrong-seed":
				var e error
				f.Seed, e = nativeTodoSeed(f.State)
				if e != nil {
					t.Fatal(e)
				}
			case "wrong-category":
				f.Record.Category = contract.CapabilityTodo
			case "bad-base":
				f.Base = "bad"
			case "bad-id":
				f.Record.ID = "../other"
			case "bad-text":
				f.Record.Text = "legacy\ttab"
			case "missing-start":
				f.Record.At = nil
			case "missing-end":
				f.Record.Until = nil
			case "end-equal":
				f.Record.Until = f.Record.At
			case "end-before":
				at := f.Record.At.Add(-time.Second)
				f.Record.Until = &at
			case "zero-date":
				at := time.Time{}
				f.Record.At = &at
			case "year-overflow":
				at := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
				f.Record.Until = &at
			case "noncanonical-offset":
				at := f.Record.At.In(time.FixedZone("fixture", 8*60*60))
				f.Record.At = &at
			case "closed-add":
				at := f.Reviewed
				f.Record.Closed = &at
			case "bad-review":
				f.ValidUntil = f.ValidUntil.Add(time.Second)
			case "expired":
				clock = func() time.Time { return f.ValidUntil }
			case "future":
				clock = func() time.Time { return f.Reviewed.Add(-time.Second) }
			case "cancel-missing":
				f.Action = "cancel"
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if _, _, _, e := f.apply(ctx, clock, nativeCalendarStorageProof); e == nil {
				t.Fatal("invalid add accepted")
			}
			if _, e := os.Lstat(f.State); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("invalid request created root", e)
			}
		})
	}
}
func TestNativeCalendarStorageCLIWriterAndStale(t *testing.T) {
	f := nativeCalendarStorageSetup(t)
	scope := nativeTodoReminderTestScope(t, f.State, contract.CapabilityCalendar)
	// A real legacy update callback holds the very lock shared by CLI.
	// While held, a new native write cannot bypass it or invoke a proof.
	initial, _, base, e := f.apply(t.Context(), time.Now, nativeCalendarStorageProof)
	if e != nil {
		t.Fatal(e)
	}
	f.Base = base
	f.Record.ID = domain.NewID("item")
	f.Record.Text = "new native separate"
	entered := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, e := scope.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
			close(entered)
			<-release
			at := time.Now().UTC()
			end := at.Add(time.Hour)
			return personal.Add(rows, contract.CapabilityCalendar, PersonalEntry{Text: "actual legacy writer", At: &at, Until: &end}, 0, at)
		})
		result <- e
	}()
	<-entered
	called := false
	_, _, _, e = f.apply(t.Context(), time.Now, func(time.Time) error { called = true; return nil })
	close(release)
	legacyErr := <-result
	if e == nil || called || legacyErr != nil {
		t.Fatal("CLI lock bypass", e, called, legacyErr)
	}
	if _, _, _, e = f.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("stale base after CLI write accepted")
	}
	actual, _, _ := f.read(t)
	if len(actual.Records) != 2 || !reflect.DeepEqual(actual.Records[0], initial.Records[0]) {
		t.Fatal(actual)
	}
}
func TestNativeCalendarStorageFaults(t *testing.T) {
	for _, mode := range []string{"corrupt", "fifo", "samebytes-file", "lock-swap", "root-swap", "missing-lock", "callback-reject", "clock-regress", "callback-regress", "callback-expire", "cancelled-before-publish"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "fifo" && runtime.GOOS == "windows" {
				t.Skip("FIFO fixture")
			}
			f := nativeCalendarStorageSetup(t)
			_, r, base, e := f.apply(t.Context(), time.Now, nativeCalendarStorageProof)
			if e != nil {
				t.Fatal(e)
			}
			f = f.cancel(t, r, base)
			path := f.path(t)
			p := filepath.Join(path, f.Seed.name())
			ctx := t.Context()
			clock := time.Now
			calls := 0
			verify := nativeCalendarStorageProof
			switch mode {
			case "corrupt":
				if e = os.WriteFile(p, []byte("bad"), 0600); e != nil {
					t.Fatal(e)
				}
			case "fifo":
				if e = os.Remove(p); e != nil {
					t.Fatal(e)
				}
				if e = exec.Command("mkfifo", "-m", "600", p).Run(); e != nil {
					t.Fatal(e)
				}
			case "missing-lock":
				if e = os.Remove(p + ".lock"); e != nil {
					t.Fatal(e)
				}
			case "clock-regress":
				clock = func() time.Time {
					calls++
					if calls == 1 {
						return f.Reviewed.Add(time.Second)
					}
					return f.Reviewed.Add(time.Millisecond)
				}
			case "callback-regress", "callback-expire":
				at := f.Reviewed
				clock = func() time.Time { return at }
				verify = func(time.Time) error {
					if mode == "callback-expire" {
						at = f.ValidUntil
					} else {
						at = f.Reviewed.Add(-time.Second)
					}
					return nil
				}
			case "callback-reject":
				verify = func(time.Time) error { return ErrTaskConflict }
			case "cancelled-before-publish":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				verify = func(time.Time) error { cancel(); return nil }
			case "samebytes-file", "lock-swap", "root-swap":
				verify = func(time.Time) error {
					switch mode {
					case "samebytes-file":
						root, _, e := openAssistantProbeRoot(path)
						if e != nil {
							return e
						}
						defer root.Close()
						raw, e := readAssistantData(root, f.Seed.name())
						if e != nil {
							return e
						}
						return writeAssistantData(root, f.Seed.name(), raw)
					case "lock-swap":
						if e := os.Rename(p+".lock", p+".lock.saved"); e != nil {
							return e
						}
						return os.WriteFile(p+".lock", nil, 0600)
					case "root-swap":
						if e := os.Rename(path, path+".saved"); e != nil {
							return e
						}
						return os.Mkdir(path, 0700)
					}
					return ErrTaskConflict
				}
			}
			if _, _, _, e = f.apply(ctx, clock, verify); e == nil {
				t.Fatal("unsafe mutation accepted")
			}
			switch mode {
			case "corrupt", "fifo", "root-swap":
			case "missing-lock":
				if _, e = os.Lstat(p + ".lock"); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("missing lock recreated", e)
				}
			default:
				actual, b, _ := f.read(t)
				if b != base || len(actual.Records) != 1 || !reflect.DeepEqual(actual.Records[0], r) {
					t.Fatal(actual, b)
				}
			}
		})
	}
}
func TestNativeCalendarStorageProcessExit(t *testing.T) {
	const key = "YIFOLD_NATIVE_CALENDAR_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var f nativeCalendarStorageFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(85)
		}
		_, r, b, e := f.apply(context.Background(), time.Now, nativeCalendarStorageProof)
		if e != nil || r.ID != f.Record.ID || b == f.Base || (r.Closed != nil) != (f.Action == "cancel") {
			os.Exit(86)
		}
		// Storage write and independent cold verification completed; parent
		// simulates loss of the response, not an unverified internal write.
		os.Exit(79)
	}
	f := nativeCalendarStorageSetup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := func(local nativeCalendarStorageFixture) {
		raw, e := json.Marshal(local)
		if e != nil {
			t.Fatal(e)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeCalendarStorageProcessExit$")
		cmd.Env = append(os.Environ(), key+"="+string(raw))
		out, e := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(e, &exit) || exit.ExitCode() != 79 {
			t.Fatal("child", e, string(out))
		}
	}
	child(f)
	actual, base, absent := f.read(t)
	if absent || len(actual.Records) != 1 || !reflect.DeepEqual(actual.Records[0], f.Record) {
		t.Fatal(actual, absent)
	}
	cancelled := f.cancel(t, actual.Records[0], base)
	child(cancelled)
	cold, newBase, absent := f.read(t)
	expected := f.Record
	expected.Closed = cold.Records[0].Closed
	if absent || newBase == base || len(cold.Records) != 1 || expected.Closed == nil || !reflect.DeepEqual(cold.Records[0], expected) {
		t.Fatal(cold, absent)
	}
	if _, _, _, e := cancelled.apply(ctx, time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("lost response cancel replay")
	}
}
