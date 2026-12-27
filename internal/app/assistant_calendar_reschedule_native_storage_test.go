//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type calendarRescheduleStorageFixture struct {
	State, Base          string
	Old, Replacement     PersonalRecord
	Reviewed, ValidUntil time.Time
}

func calendarRescheduleStorageSetup(t *testing.T) calendarRescheduleStorageFixture {
	t.Helper()
	f := nativeCalendarStorageSetup(t)
	_, old, base, e := f.apply(t.Context(), time.Now, nativeCalendarStorageProof)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	start, end := now.Add(time.Hour), now.Add(2*time.Hour)
	replacement := PersonalRecord{ID: domain.NewID("item"), Category: contract.CapabilityCalendar, Entry: PersonalEntry{Text: old.Text, At: &start, Until: &end}, Created: now}
	return calendarRescheduleStorageFixture{f.State, base, old, replacement, now, now.Add(5 * time.Minute)}
}
func (f calendarRescheduleStorageFixture) apply(ctx context.Context, clock func() time.Time, verify func(time.Time) error) (personalFile, PersonalRecord, PersonalRecord, string, error) {
	return applyNativeCalendarReschedule(ctx, f.State, f.Base, f.Old, f.Replacement, f.Reviewed, f.ValidUntil, clock, verify)
}
func (f calendarRescheduleStorageFixture) read(t *testing.T) (personalFile, string) {
	t.Helper()
	seed, e := nativeCalendarSeed(f.State)
	if e != nil {
		t.Fatal(e)
	}
	got, base, absent, e := readNativeCalendarFile(f.State, seed)
	if e != nil || absent {
		t.Fatal(absent, e)
	}
	return got, base
}
func (f calendarRescheduleStorageFixture) path(t *testing.T) string {
	t.Helper()
	dir, e := assistantRoot(f.State)
	if e != nil {
		t.Fatal(e)
	}
	return dir
}
func (f calendarRescheduleStorageFixture) file(t *testing.T) string {
	t.Helper()
	seed, e := nativeCalendarSeed(f.State)
	if e != nil {
		t.Fatal(e)
	}
	return filepath.Join(f.path(t), seed.name())
}
func calendarRescheduleNeed(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func calendarRescheduleAddLegacy(t *testing.T, f calendarRescheduleStorageFixture, text string, start, end time.Time) PersonalRecord {
	t.Helper()
	d, e := organizer()
	calendarRescheduleNeed(t, e)
	r, e := (PersonalScope{StateDir: f.State, Agent: d, Category: contract.CapabilityCalendar}).Add(PersonalEntry{Text: text, At: &start, Until: &end}, 0)
	calendarRescheduleNeed(t, e)
	return r
}
func calendarRescheduleAssertOldUnchanged(t *testing.T, f calendarRescheduleStorageFixture) {
	t.Helper()
	got, _ := f.read(t)
	old, ok := nativeFindMemory(got, f.Old.ID)
	if !ok || !reflect.DeepEqual(old, f.Old) {
		t.Fatal("old event changed unexpectedly")
	}
	if _, ok = nativeFindMemory(got, f.Replacement.ID); ok {
		t.Fatal("replacement unexpectedly created")
	}
}

func TestNativeCalendarRescheduleStorageExactAtomicHistory(t *testing.T) {
	f := calendarRescheduleStorageSetup(t)
	// Deliberately overlap the original interval itself, so the closed old
	// row must not remain a phantom conflict in the final new projection.
	movedStart, movedEnd := f.Old.At.Add(30*time.Minute), f.Old.Until.Add(30*time.Minute)
	f.Replacement.At, f.Replacement.Until = &movedStart, &movedEnd
	// One overlapping other row and one adjacent, as real legacy CLI writes.
	start, end := f.Replacement.At.Add(15*time.Minute), f.Replacement.Until.Add(-time.Minute)
	overlap := calendarRescheduleAddLegacy(t, f, "SYNTHETIC_OTHER_OVERLAP", start, end)
	adjacent := calendarRescheduleAddLegacy(t, f, "SYNTHETIC_ADJACENT", *f.Replacement.Until, f.Replacement.Until.Add(time.Hour))
	history := calendarRescheduleAddLegacy(t, f, "SYNTHETIC_HISTORICAL", start, end)
	d, e := organizer()
	calendarRescheduleNeed(t, e)
	history, e = (PersonalScope{StateDir: f.State, Agent: d, Category: contract.CapabilityCalendar}).Close(history.ID, false)
	calendarRescheduleNeed(t, e)
	// Actual other role partition and corrupt unrelated partition remain unread.
	otherSeed, e := nativeTodoSeed(f.State)
	calendarRescheduleNeed(t, e)
	otherPath := filepath.Join(f.path(t), otherSeed.name())
	calendarRescheduleNeed(t, os.WriteFile(otherPath, []byte("SYNTHETIC_CORRUPT_OTHER_PARTITION"), 0600))
	prior, base := f.read(t)
	f.Base = base
	lockInfo, e := os.Lstat(f.file(t) + ".lock")
	calendarRescheduleNeed(t, e)
	preFile, e := os.Lstat(f.file(t))
	calendarRescheduleNeed(t, e)
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	calls := 0
	out, closed, saved, newBase, e := f.apply(t.Context(), time.Now, func(time.Time) error {
		calls++
		if l, e := lock.Acquire(f.file(t) + ".lock"); e == nil {
			_ = l.Release()
			return errors.New("original lock not held")
		}
		// The real old file/old identity remains until just before one write.
		current, b := f.read(t)
		if b != base || !reflect.DeepEqual(current, prior) {
			return errors.New("intermediate partial calendar published")
		}
		return nil
	})
	if e != nil || calls != 1 || newBase == base || len(out.Records) != len(prior.Records)+1 || out.Revision == prior.Revision ||
		closed.ID != f.Old.ID || closed.Closed == nil || closed.Closed.Before(f.Reviewed) || !closed.Closed.Before(f.ValidUntil) ||
		!reflect.DeepEqual(saved, f.Replacement) {
		t.Fatal(e, calls, newBase, closed.ID, saved.ID)
	}
	expected := f.Old
	expected.Closed = closed.Closed
	if !reflect.DeepEqual(closed, expected) {
		t.Fatal("old original history changed")
	}
	for i, r := range prior.Records {
		want := r
		if r.ID == f.Old.ID {
			want = expected
		}
		if !reflect.DeepEqual(want, out.Records[i]) {
			t.Fatal("unexpected old row change", i)
		}
	}
	if !reflect.DeepEqual(out.Records[len(out.Records)-1], f.Replacement) {
		t.Fatal("new row not exact append")
	}
	if conflicts := nativeCalendarConflicts(saved, out.Records); !reflect.DeepEqual(conflicts, []string{overlap.ID}) {
		t.Fatal("wrong final half-open conflict", conflicts, adjacent.ID, history.ID)
	}
	cold, coldBase := f.read(t)
	if coldBase != newBase || !reflect.DeepEqual(cold, out) {
		t.Fatal("actual same-partition cold pair differs")
	}
	afterFile, e := os.Lstat(f.file(t))
	calendarRescheduleNeed(t, e)
	finalLock, e := os.Lstat(f.file(t) + ".lock")
	calendarRescheduleNeed(t, e)
	if os.SameFile(preFile, afterFile) || !os.SameFile(lockInfo, finalLock) {
		t.Fatal("unexpected old file/lock identity")
	}
	after := todoReminderHistoryAcceptanceTree(t, f.State)
	rel, e := filepath.Rel(f.State, f.file(t))
	calendarRescheduleNeed(t, e)
	if before[rel] == "" || after[rel] == "" || before[rel] == after[rel] {
		t.Fatal("exact one calendar file was not changed")
	}
	delete(before, rel)
	delete(after, rel)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("other state changed by one reschedule")
	}
	frozen := todoReminderHistoryAcceptanceTree(t, f.State)
	if _, _, _, _, e = f.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("old proof replay")
	}
	nativePersonalDayJourneyNoWrite(t, f.State, frozen)
	t.Log("actual one shared-lock old snapshot then atomic replacement; both exact IDs, ClosedAt, original history and final conflicts cold")
}

func TestNativeCalendarRescheduleStorageRefusalsNoPartial(t *testing.T) {
	for _, mode := range []string{"same-interval", "same-id", "changed-title", "opaque-title", "stale-old", "new-id-existing", "other-open-duplicate", "noncanonical-offset", "wrong-category", "created-drift", "old-closed", "full-capacity"} {
		t.Run(mode, func(t *testing.T) {
			f := calendarRescheduleStorageSetup(t)
			switch mode {
			case "same-interval":
				f.Replacement.At, f.Replacement.Until = f.Old.At, f.Old.Until
			case "same-id":
				f.Replacement.ID = f.Old.ID
			case "changed-title":
				f.Replacement.Text = "SYNTHETIC_DIFFERENT"
			case "stale-old":
				f.Old.Text = "SYNTHETIC_WRONG_OLD"
			case "opaque-title":
				old := calendarRescheduleAddLegacy(t, f, "valid legacy\ttext", *f.Old.At, *f.Old.Until)
				f.Old = old
				f.Replacement.Text = old.Text
			case "new-id-existing":
				r := calendarRescheduleAddLegacy(t, f, "SYNTHETIC_EXISTING_OTHER_ID", *f.Replacement.At, *f.Replacement.Until)
				f.Replacement.ID = r.ID
			case "other-open-duplicate":
				_ = calendarRescheduleAddLegacy(t, f, f.Replacement.Text, *f.Replacement.At, *f.Replacement.Until)
			case "noncanonical-offset":
				at := f.Replacement.At.In(time.FixedZone("synthetic", 3600))
				f.Replacement.At = &at
			case "wrong-category":
				f.Replacement.Category = contract.CapabilityTodo
			case "created-drift":
				f.Replacement.Created = f.Reviewed.Add(time.Nanosecond)
			case "old-closed":
				d, e := organizer()
				calendarRescheduleNeed(t, e)
				old, e := (PersonalScope{StateDir: f.State, Agent: d, Category: contract.CapabilityCalendar}).Close(f.Old.ID, false)
				calendarRescheduleNeed(t, e)
				f.Old = old
			case "full-capacity":
				d, e := organizer()
				calendarRescheduleNeed(t, e)
				_, e = (PersonalScope{StateDir: f.State, Agent: d, Category: contract.CapabilityCalendar}).update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
					var last PersonalRecord
					for len(rows) < personal.MaxRecords {
						now := time.Now().UTC()
						start := now.Add(time.Duration(len(rows)+20) * time.Hour)
						end := start.Add(time.Minute)
						rows, last, e = personal.Add(rows, contract.CapabilityCalendar, PersonalEntry{Text: "SYNTHETIC_CAP", At: &start, Until: &end}, 0, now)
						if e != nil {
							return nil, PersonalRecord{}, e
						}
					}
					return rows, last, nil
				})
				calendarRescheduleNeed(t, e)
			}
			_, f.Base = f.read(t)
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			out, closed, saved, digest, e := f.apply(t.Context(), time.Now, nativeCalendarStorageProof)
			if e == nil || len(out.Records) != 0 || closed.ID != "" || saved.ID != "" || digest != "" {
				t.Fatal("invalid replacement produced receipt", e)
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}

func TestNativeCalendarRescheduleStorageMissingRootCannotCreate(t *testing.T) {
	f := calendarRescheduleStorageSetup(t)
	f.State = filepath.Join(t.TempDir(), "absent")
	seed, e := nativeCalendarSeed(f.State)
	calendarRescheduleNeed(t, e)
	_, base, absent, e := readNativeCalendarFile(f.State, seed)
	if e != nil || !absent {
		t.Fatal(absent, e)
	}
	f.Base = base
	if _, _, _, _, e = f.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("missing original published")
	}
	if _, e = os.Lstat(f.State); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("reschedule initialized unexplored root", e)
	}
}

func TestNativeCalendarRescheduleStorageRealLegacyLockAndStale(t *testing.T) {
	f := calendarRescheduleStorageSetup(t)
	held, e := lock.AcquireExistingPinned(f.file(t)+".lock", func() os.FileInfo {
		info, e := os.Lstat(f.file(t) + ".lock")
		calendarRescheduleNeed(t, e)
		return info
	}())
	calendarRescheduleNeed(t, e)
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	if _, _, _, _, e = f.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("held old lock bypassed")
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	calendarRescheduleNeed(t, held.Release())
	_ = calendarRescheduleAddLegacy(t, f, "SYNTHETIC_INDEPENDENT_CLI", *f.Replacement.At, *f.Replacement.Until)
	before = todoReminderHistoryAcceptanceTree(t, f.State)
	if _, _, _, _, e = f.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
		t.Fatal("stale full base accepted")
	}
	calendarRescheduleAssertOldUnchanged(t, f)
	nativePersonalDayJourneyNoWrite(t, f.State, before)
}

func TestNativeCalendarRescheduleStoragePhysicalAndTimeFaults(t *testing.T) {
	for _, mode := range []string{"missing-lock", "samebytes-file", "lock-swap", "root-swap", "proof-reject", "clock-regress", "clock-expire", "cancel-before-publish"} {
		t.Run(mode, func(t *testing.T) {
			f := calendarRescheduleStorageSetup(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			now := f.Reviewed.Add(time.Second)
			clock := func() time.Time { return now }
			verify := nativeCalendarStorageProof
			switch mode {
			case "missing-lock":
				calendarRescheduleNeed(t, os.Remove(f.file(t)+".lock"))
			case "samebytes-file", "lock-swap", "root-swap":
				verify = func(time.Time) error {
					switch mode {
					case "samebytes-file":
						p := f.path(t)
						root, _, e := openAssistantProbeRoot(p)
						if e != nil {
							return e
						}
						defer root.Close()
						seed, e := nativeCalendarSeed(f.State)
						if e != nil {
							return e
						}
						raw, e := readAssistantData(root, seed.name())
						if e != nil {
							return e
						}
						return writeAssistantData(root, seed.name(), raw)
					case "lock-swap":
						p := f.file(t) + ".lock"
						if e := os.Rename(p, p+".saved"); e != nil {
							return e
						}
						return os.WriteFile(p, nil, 0600)
					case "root-swap":
						p := f.path(t)
						if e := os.Rename(p, p+".saved"); e != nil {
							return e
						}
						return os.Mkdir(p, 0700)
					}
					return ErrTaskConflict
				}
			case "proof-reject":
				verify = func(time.Time) error { return ErrTaskConflict }
			case "clock-regress":
				verify = func(time.Time) error { now = f.Reviewed; return nil }
			case "clock-expire":
				verify = func(time.Time) error { now = f.ValidUntil; return nil }
			case "cancel-before-publish":
				verify = func(time.Time) error { cancel(); return nil }
			}
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			if _, _, _, _, e := f.apply(ctx, clock, verify); e == nil {
				t.Fatal("unsafe reschedule accepted", mode)
			}
			if mode == "root-swap" {
				entries, e := os.ReadDir(f.path(t))
				if e != nil || len(entries) != 0 {
					t.Fatal("new root mutated", e)
				}
				raw, e := os.ReadFile(filepath.Join(f.path(t)+".saved", filepath.Base(f.file(t))))
				calendarRescheduleNeed(t, e)
				seed, e := nativeCalendarSeed(f.State)
				calendarRescheduleNeed(t, e)
				if e = seed.decode(raw); e != nil || len(seed.Records) != 1 || !reflect.DeepEqual(seed.Records[0], f.Old) {
					t.Fatal("old root received partial change", e)
				}
				return
			}
			calendarRescheduleAssertOldUnchanged(t, f)
			if mode != "lock-swap" {
				nativePersonalDayJourneyNoWrite(t, f.State, before)
			}
		})
	}
}

func TestNativeCalendarRescheduleStorageRealContenders(t *testing.T) {
	f := calendarRescheduleStorageSetup(t)
	type result struct {
		base string
		err  error
	}
	ch := make(chan result, 12)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, _, b, e := f.apply(t.Context(), time.Now, nativeCalendarStorageProof)
			ch <- result{b, e}
		}()
	}
	close(start)
	wg.Wait()
	close(ch)
	count := 0
	for r := range ch {
		if r.err == nil {
			count++
			if r.base == f.Base {
				t.Fatal("unchanged base")
			}
		}
	}
	got, _ := f.read(t)
	old, ok := nativeFindMemory(got, f.Old.ID)
	saved, ok2 := nativeFindMemory(got, f.Replacement.ID)
	expect := f.Old
	expect.Closed = old.Closed
	if count != 1 || len(got.Records) != 2 || !ok || !ok2 || old.Closed == nil || !reflect.DeepEqual(old, expect) || !reflect.DeepEqual(saved, f.Replacement) {
		t.Fatal("exactly one pair not persisted", count)
	}
}

func TestNativeCalendarRescheduleStorageRealProcessBoundaries(t *testing.T) {
	const key = "YIFOLD_SYNTHETIC_CAL_RESCHEDULE_CHILD"
	type payload struct {
		Fixture calendarRescheduleStorageFixture
		Mode    string
	}
	if raw := os.Getenv(key); raw != "" {
		var p payload
		if json.Unmarshal([]byte(raw), &p) != nil {
			os.Exit(85)
		}
		verify := nativeCalendarStorageProof
		if p.Mode == "prepublish" {
			verify = func(time.Time) error { os.Exit(79); return nil }
		}
		_, closed, saved, b, e := p.Fixture.apply(context.Background(), time.Now, verify)
		if e != nil || closed.Closed == nil || saved.ID != p.Fixture.Replacement.ID || b == p.Fixture.Base {
			os.Exit(86)
		}
		// Actual postpublication/verified readback, lost response.
		os.Exit(79)
	}
	for _, mode := range []string{"prepublish", "postpublish"} {
		t.Run(mode, func(t *testing.T) {
			f := calendarRescheduleStorageSetup(t)
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			raw, e := json.Marshal(payload{f, mode})
			calendarRescheduleNeed(t, e)
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeCalendarRescheduleStorageRealProcessBoundaries$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			out, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatal("wrong real child exit", e, string(out))
			}
			if mode == "prepublish" {
				calendarRescheduleAssertOldUnchanged(t, f)
				nativePersonalDayJourneyNoWrite(t, f.State, before)
				// This test does not retry the lost response.
				t.Log("actual child exit79 in last proof callback before publication; original open and replacement absent")
				return
			}
			cold, b := f.read(t)
			old, ok := nativeFindMemory(cold, f.Old.ID)
			replacement, ok2 := nativeFindMemory(cold, f.Replacement.ID)
			expected := f.Old
			expected.Closed = old.Closed
			if b == f.Base || len(cold.Records) != 2 || !ok || !ok2 || old.Closed == nil || !reflect.DeepEqual(expected, old) || !reflect.DeepEqual(replacement, f.Replacement) {
				t.Fatal("cold pair differs")
			}
			frozen := todoReminderHistoryAcceptanceTree(t, f.State)
			if _, _, _, _, e = f.apply(t.Context(), time.Now, nativeCalendarStorageProof); e == nil {
				t.Fatal("old confirmation replayed")
			}
			nativePersonalDayJourneyNoWrite(t, f.State, frozen)
			t.Log("actual child exit79 after one complete published/read-back pair before receipt; exact cold original IDs, replay refused")
		})
	}
}
