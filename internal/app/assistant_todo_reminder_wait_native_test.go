package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

func nativeTodoReminderWaitTestFixture(t *testing.T) (Service, string, NativeTodoReminderView, time.Time) {
	t.Helper()
	s, state := Service{}, t.TempDir()
	due := time.Now().UTC().Add(3 * time.Second)
	todo := nativeTodoReminderTestAdd(t, s, state, "前台等待的合成待办", &due)
	p := nativeTodoReminderTestPreview(t, s, state, todo.ID, time.Now)
	armed, e := s.ConfirmNativeTodoReminder(t.Context(), state, nativeTodoReminderTestConfirm(p))
	if e != nil || armed.State != "armed" || armed.Revision != 1 {
		t.Fatal(armed, e)
	}
	return s, state, armed, due
}

func nativeTodoReminderWaitTestPreview(t *testing.T, s Service, state string, armed NativeTodoReminderView, clock func() time.Time) NativeTodoReminderWaitPreview {
	t.Helper()
	p, e := s.previewNativeTodoReminderWait(t.Context(), state, NativeTodoReminderWaitRequest{MandateID: armed.MandateID, Revision: armed.Revision, DurationMinutes: 1}, clock)
	if e != nil || p.Status != "reviewable" || p.DueAt == nil || p.MandateUntil == nil || p.CreatedAt == nil || p.Until == nil || p.ValidUntil == nil ||
		p.RecordID != armed.RecordID || p.ReminderID != armed.ReminderID || !p.DueAt.Equal(*armed.DueAt) || !p.MandateUntil.Equal(*armed.Until) ||
		!p.Until.Equal(p.CreatedAt.Add(time.Minute)) || !p.ValidUntil.Equal(*p.Until) {
		t.Fatal(p, e)
	}
	return p
}
func nativeTodoReminderWaitTestStart(p NativeTodoReminderWaitPreview) NativeTodoReminderWaitStartRequest {
	return NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: p.NativeTodoReminderWaitRequest, WaitID: p.WaitID, CreatedAt: *p.CreatedAt,
		Until: *p.Until, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalReminder: true}
}
func nativeTodoReminderWaitAssertUnknown(t *testing.T, v NativeTodoReminderWaitView, p NativeTodoReminderWaitPreview) {
	t.Helper()
	if v.Status != "unconfirmed" || v.WaitID != p.WaitID || v.MandateID != p.MandateID || v.Revision != p.Revision || v.RecordID != p.RecordID ||
		v.ReminderID != p.ReminderID || v.ReviewDigest != p.ReviewDigest || v.StartedAt == nil || v.EndedAt != nil || v.CheckAttempted != nil || v.Result != nil || v.Reason != "" {
		t.Fatal(v)
	}
}

func TestNativeTodoReminderWaitExactDueAndTerminal(t *testing.T) {
	s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	clock := func() time.Time { return now }
	before := followupStateSnapshot(t, state)
	p := nativeTodoReminderWaitTestPreview(t, s, state, armed, clock)
	c := nativeTodoReminderWaitTestStart(p)
	for _, edit := range []func(*NativeTodoReminderWaitStartRequest){
		func(v *NativeTodoReminderWaitStartRequest) { v.AllowLocalReminder = false },
		func(v *NativeTodoReminderWaitStartRequest) { v.ReviewDigest = "invalid" },
		func(v *NativeTodoReminderWaitStartRequest) { v.ReviewDigest = armed.MandateID },
		func(v *NativeTodoReminderWaitStartRequest) { v.Revision++ },
		func(v *NativeTodoReminderWaitStartRequest) { v.Until = v.Until.Add(time.Second) },
	} {
		bad := c
		edit(&bad)
		if _, e := s.startNativeTodoReminderWait(ctx, state, bad, clock, func(context.Context, time.Duration) error { t.Fatal("invalid wait went live"); return nil }); e == nil {
			t.Fatal("tampered grant")
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("preview or denied grant wrote")
	}
	waitCalls := 0
	reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
	wait := func(_ context.Context, d time.Duration) error {
		waitCalls++
		if rows, e := reminders.All(); e != nil || len(rows) != 0 {
			t.Fatal("before/equal due generated reminder", rows, e)
		}
		current, e := s.readNativeTodoReminderStatus(ctx, state, armed.MandateID, clock)
		if e != nil || current.State != "armed" || current.Revision != 1 || current.Phase != "waiting" {
			t.Fatal(current, e)
		}
		switch waitCalls {
		case 1:
			if d <= 0 || d > time.Second {
				t.Fatal("bad poll delay", d)
			}
			now = due // force exact due boundary, still not eligible
		case 2:
			if d != time.Nanosecond {
				t.Fatal("strict due boundary", d)
			}
			now = due.Add(time.Nanosecond)
		default:
			t.Fatal("extra wait")
		}
		return nil
	}
	v, e := s.startNativeTodoReminderWait(ctx, state, c, clock, wait)
	if e != nil || v.Status != "ended" || v.Reason != "created" || v.CheckAttempted == nil || !*v.CheckAttempted || v.Result == nil ||
		v.Result.State != "created" || v.Result.Revision != armed.Revision+2 || v.Result.ReminderID != armed.ReminderID || v.Result.ReminderCreatedAt == nil || !v.Result.ReminderCreatedAt.Equal(due.Add(time.Nanosecond)) ||
		waitCalls != 2 {
		t.Fatal(v, e, waitCalls)
	}
	cold, e := s.ReadNativeTodoReminderWaitStatus(ctx, state, p.WaitID)
	if e != nil || !reflect.DeepEqual(v, cold) {
		t.Fatal(cold, e)
	}
	rows, e := reminders.All()
	if e != nil || len(rows) != 1 || rows[0].ID != armed.ReminderID || rows[0].Text != nativeTodoReminderText(armed.RecordID) {
		t.Fatal(rows, e)
	}
	if _, e = s.startNativeTodoReminderWait(ctx, state, c, clock, wait); e == nil {
		t.Fatal("same grant replay")
	}
	if _, e = s.previewNativeTodoReminderWait(ctx, state, p.NativeTodoReminderWaitRequest, clock); e == nil {
		t.Fatal("original revision granted after check")
	}
}

func TestNativeTodoReminderWaitPrecheckStopAndChanges(t *testing.T) {
	for _, mode := range []string{"stop", "expired", "clock_regressed", "paused", "revoked", "todo_completed", "unrelated_change"} {
		t.Run(mode, func(t *testing.T) {
			s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
			ctx := t.Context()
			now := *armed.CreatedAt
			clock := func() time.Time { return now }
			p := nativeTodoReminderWaitTestPreview(t, s, state, armed, clock)
			start := nativeTodoReminderWaitTestStart(p)
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			calls := 0
			wait := func(_ context.Context, d time.Duration) error {
				calls++
				if d <= 0 || d > time.Second || calls != 1 {
					t.Fatal("unexpected wait", d, calls)
				}
				switch mode {
				case "stop":
					cancel()
					return context.Canceled
				case "expired":
					now = *p.Until
				case "clock_regressed":
					now = now.Add(-time.Nanosecond)
				case "paused", "revoked":
					now = now.Add(time.Nanosecond)
					action := "pause"
					if mode == "revoked" {
						action = "revoke"
					}
					if v, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{armed.MandateID, armed.Revision, action}, clock); e != nil || (v.State != "paused" && v.State != "revoked") {
						t.Fatal(v, e)
					}
				case "todo_completed":
					scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
					if _, e := scope.Close(armed.RecordID, false); e != nil {
						t.Fatal(e)
					}
					now = now.Add(time.Nanosecond)
				case "unrelated_change":
					_ = nativeTodoReminderTestAdd(t, s, state, "无关新增待办", nil)
					now = due.Add(time.Nanosecond)
				}
				return nil
			}
			v, e := s.startNativeTodoReminderWait(call, state, start, clock, wait)
			want := map[string]string{"stop": "stopped", "expired": "elapsed", "clock_regressed": "clock_regressed", "paused": "mandate_changed", "revoked": "mandate_changed", "todo_completed": "todo_changed", "unrelated_change": "created"}[mode]
			attempted := mode == "unrelated_change"
			if e != nil || v.Status != "ended" || v.Reason != want || v.CheckAttempted == nil || *v.CheckAttempted != attempted || (v.Result != nil) != attempted || calls != 1 {
				t.Fatal(v, e, calls)
			}
			cold, e := s.ReadNativeTodoReminderWaitStatus(ctx, state, p.WaitID)
			if e != nil || !reflect.DeepEqual(v, cold) {
				t.Fatal(cold, e)
			}
			rows, e := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder).All()
			count := 0
			if attempted {
				count = 1
			}
			if e != nil || len(rows) != count {
				t.Fatal(rows, e)
			}
			if mode == "stop" {
				current, e := s.readNativeTodoReminderStatus(ctx, state, armed.MandateID, clock)
				if e != nil || current.State != "armed" || current.Revision != armed.Revision {
					t.Fatal("Stop revoked original", current, e)
				}
				if _, e = s.startNativeTodoReminderWait(ctx, state, start, clock, wait); e == nil {
					t.Fatal("stopped grant replay")
				}
				// A new explicitly reviewed grant is allowed; same old slot is not.
				next := nativeTodoReminderWaitTestPreview(t, s, state, armed, clock)
				if next.WaitID == p.WaitID || next.ReviewDigest == p.ReviewDigest {
					t.Fatal("fresh grant reused")
				}
			}
		})
	}
}

func TestNativeTodoReminderWaitShorterDeadlineAfterPending(t *testing.T) {
	s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	armedClock := func() time.Time { return now }
	p := nativeTodoReminderWaitTestPreview(t, s, state, armed, armedClock)
	pendingObserved := false
	clock := func() time.Time {
		c, found, e := readNativeTodoReminder(context.Background(), state, armed.MandateID)
		if e == nil && found && c.State == "pending" {
			pendingObserved = true
			return *p.Until // remain inside original 29 mandate deadline
		}
		return now
	}
	wait := func(context.Context, time.Duration) error { now = due.Add(time.Nanosecond); return nil }
	v, e := s.startNativeTodoReminderWait(ctx, state, nativeTodoReminderWaitTestStart(p), clock, wait)
	if e != nil || !pendingObserved {
		t.Fatal(v, e, pendingObserved)
	}
	nativeTodoReminderWaitAssertUnknown(t, v, p)
	current, e := s.readNativeTodoReminderStatus(ctx, state, armed.MandateID, armedClock)
	if e != nil || current.Status != "unconfirmed" || current.State != "pending" || current.ReminderObservation != "not_found" || current.Revision != 2 {
		t.Fatal(current, e)
	}
	cold, e := s.ReadNativeTodoReminderWaitStatus(ctx, state, p.WaitID)
	if e != nil || !reflect.DeepEqual(v, cold) {
		t.Fatal(cold, e)
	}
	if _, e = os.Stat(filepath.Join(root, nativeTodoReminderWaitCheckName(armed.MandateID, armed.Revision))); e != nil {
		t.Fatal("missing global attempt", e)
	}
	if _, e = s.startNativeTodoReminderWait(ctx, state, nativeTodoReminderWaitTestStart(p), armedClock, wait); e == nil {
		t.Fatal("unknown grant replay")
	}
	if _, e = s.previewNativeTodoReminderWait(ctx, state, p.NativeTodoReminderWaitRequest, armedClock); e == nil {
		t.Fatal("unknown original revision regranted")
	}
	if rows, e := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder).All(); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
}

func TestNativeTodoReminderWaitRootSwapRejectsOldIntent(t *testing.T) {
	s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	plainClock := func() time.Time { return now }
	p := nativeTodoReminderWaitTestPreview(t, s, state, armed, plainClock)
	seed, e := nativeTodoSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	original := root + "-old"
	swapped := false
	clock := func() time.Time {
		if !swapped {
			if _, e := os.Stat(filepath.Join(root, nativeTodoReminderWaitCheckName(armed.MandateID, armed.Revision))); e == nil {
				swapped = true
				if e = os.Rename(root, original); e != nil {
					t.Fatal(e)
				}
				if e = os.Mkdir(root, 0700); e != nil {
					t.Fatal(e)
				}
				// Same canonical path and exact old checkpoint/todo bytes but
				// a different root inode: old owner and intent cannot authorize it.
				for _, name := range []string{seed.name(), seed.name() + ".lock", nativeTodoReminderName(armed.MandateID), nativeTodoReminderName(armed.MandateID) + ".lock"} {
					b, e := os.ReadFile(filepath.Join(original, name))
					if e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(filepath.Join(root, name), b, 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
		}
		return now
	}
	wait := func(context.Context, time.Duration) error { now = due.Add(time.Nanosecond); return nil }
	v, e := s.startNativeTodoReminderWait(ctx, state, nativeTodoReminderWaitTestStart(p), clock, wait)
	if e != nil || !swapped || v.Status != "unconfirmed" || v.Result != nil {
		t.Fatal(v, e, swapped)
	}
	after, e := s.readNativeTodoReminderStatus(ctx, state, armed.MandateID, plainClock)
	if e != nil || after.State != "armed" || after.Revision != 1 {
		t.Fatal("replacement incorrectly modified", after, e)
	}
	if rows, e := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder).All(); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	// The original directory must also contain no reminder partition.
	remSeed, e := nativeTodoReminderSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(original, remSeed.name())); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("old root received reminder", e)
	}
}

func TestNativeTodoReminderWaitClockRegressesAfterIntent(t *testing.T) {
	s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	plainClock := func() time.Time { return now }
	p := nativeTodoReminderWaitTestPreview(t, s, state, armed, plainClock)
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	intentPath := filepath.Join(root, nativeTodoReminderWaitCheckName(armed.MandateID, armed.Revision))
	regressed := false
	clock := func() time.Time {
		if now.After(due) {
			if _, e := os.Stat(intentPath); e == nil {
				regressed = true
				// The sampled time is still strictly after due and later than
				// the prior outer-loop poll; only the newest intent/lock
				// samples reveal the one-nanosecond regression.
				return now.Add(-time.Nanosecond)
			}
			now = now.Add(10 * time.Nanosecond)
		}
		return now
	}
	wait := func(context.Context, time.Duration) error { now = due.Add(10 * time.Nanosecond); return nil }
	v, e := s.startNativeTodoReminderWait(ctx, state, nativeTodoReminderWaitTestStart(p), clock, wait)
	if e != nil || !regressed {
		t.Fatal(v, e, regressed)
	}
	nativeTodoReminderWaitAssertUnknown(t, v, p)
	current, e := s.readNativeTodoReminderStatus(ctx, state, armed.MandateID, plainClock)
	if e != nil || current.State != "armed" || current.Revision != 1 {
		t.Fatal("clock regression wrote original mandate", current, e)
	}
	if rows, e := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder).All(); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if _, e = s.previewNativeTodoReminderWait(ctx, state, p.NativeTodoReminderWaitRequest, plainClock); e == nil {
		t.Fatal("consumed intent allowed another grant")
	}
}
