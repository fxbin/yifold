package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"
)

type acceptanceTodoWait struct {
	reminder acceptanceTodoReminder
	original NativeTodoReminderView
	now      time.Time
	start    NativeTodoReminderWaitStartRequest
}

func acceptanceTodoWaitSetup(t *testing.T) acceptanceTodoWait {
	t.Helper()
	r := acceptanceTodoReminderSetup(t)
	v := r.register(t)
	now := r.due.Add(-250 * time.Millisecond)
	q := NativeTodoReminderWaitRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 1}
	p, e := (Service{}).previewNativeTodoReminderWait(t.Context(), r.state, q, func() time.Time { return now })
	if e != nil || p.Status != "reviewable" || p.CreatedAt == nil || p.Until == nil || p.ValidUntil == nil || p.DueAt == nil || !p.DueAt.Equal(r.due) || p.ReminderID != r.preview.ReminderID || p.RecordID != r.record.ID {
		t.Fatal(p, e)
	}
	c := NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: q, WaitID: p.WaitID, CreatedAt: *p.CreatedAt, Until: *p.Until, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalReminder: true}
	cold, e := (Service{}).ReadNativeTodoReminderWaitStatus(t.Context(), r.state, p.WaitID)
	if e != nil || cold.Status != "not_found" {
		t.Fatal("preview claimed a wait", cold, e)
	}
	if rows, e := r.reminder.All(); e != nil || len(rows) != 0 {
		t.Fatal("preview wrote a reminder", rows, e)
	}
	return acceptanceTodoWait{reminder: r, original: v, now: now, start: c}
}

func TestNativeTodoReminderWaitAcceptanceActualShortWait(t *testing.T) {
	x := acceptanceTodoWaitSetup(t)
	r := x.reminder
	now := x.now
	s := Service{}
	todoBefore, e := r.todo.All()
	if e != nil {
		t.Fatal(e)
	}
	waited := time.Duration(0)
	timerCalls := 0
	sleep := func(ctx context.Context, d time.Duration) error {
		timerCalls++
		if d <= 0 || d > time.Second {
			t.Fatalf("unexpected foreground sleep %s", d)
		}
		cold, e := s.ReadNativeTodoReminderWaitStatus(t.Context(), r.state, x.start.WaitID)
		if e != nil || cold.Status != "unconfirmed" || cold.Result != nil || cold.CheckAttempted != nil {
			t.Fatal("durable grant misrepresented live or settled", cold, e)
		}
		rows, e := r.reminder.All()
		if e != nil || len(rows) != 0 {
			t.Fatal("reminder appeared before due", rows, e)
		}
		begin := time.Now()
		if e = waitNativeTodoReminderTimer(ctx, d); e != nil {
			return e
		}
		waited += time.Since(begin)
		now = now.Add(d)
		return nil
	}
	result, e := s.startNativeTodoReminderWait(t.Context(), r.state, x.start, func() time.Time { return now }, sleep)
	if e != nil || result.Status != "ended" || result.Reason != "created" || result.CheckAttempted == nil || !*result.CheckAttempted || result.Result == nil || result.Result.ReminderID != r.preview.ReminderID || result.Result.State != "created" || result.Result.Revision != 3 || result.Result.ReminderObservation != "found" {
		t.Fatal("actual one-check foreground wait failed", result, e)
	}
	if timerCalls != 1 || waited < 200*time.Millisecond || waited > 3*time.Second {
		t.Fatalf("short actual timer did not run as expected: calls %d elapsed %s", timerCalls, waited)
	}
	rr, e := r.reminder.All()
	if e != nil || len(rr) != 1 || rr[0].ID != r.preview.ReminderID || rr[0].Text != "请核对逾期待办 "+r.record.ID || rr[0].Created.Compare(r.due) <= 0 {
		t.Fatal("not exactly one original reminder", rr, e)
	}
	todoAfter, e := r.todo.All()
	if e != nil || !reflect.DeepEqual(todoBefore, todoAfter) {
		t.Fatal("wait modified todo", e)
	}
	cold, e := (Service{}).ReadNativeTodoReminderWaitStatus(t.Context(), r.state, x.start.WaitID)
	if e != nil || !reflect.DeepEqual(cold, result) {
		t.Fatal("terminal cold receipt differs", cold, e)
	}
	if _, e = s.startNativeTodoReminderWait(t.Context(), r.state, x.start, func() time.Time { return now }, sleep); e == nil {
		t.Fatal("consumed grant replay accepted")
	}
	again, e := r.reminder.All()
	if e != nil || !reflect.DeepEqual(rr, again) {
		t.Fatal("replay wrote a second reminder")
	}
}

func TestNativeTodoReminderWaitAcceptanceStoppedOrChanged(t *testing.T) {
	for _, mode := range []string{"stopped", "elapsed", "clock_regressed", "todo_changed", "mandate_changed", "completed_by_other"} {
		t.Run(mode, func(t *testing.T) {
			x := acceptanceTodoWaitSetup(t)
			r := x.reminder
			now := x.now
			s := Service{}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			expected := mode
			if mode == "completed_by_other" {
				expected = "mandate_changed"
			}
			sleep := func(context.Context, time.Duration) error {
				calls++
				if calls != 1 {
					t.Fatal("wait unexpectedly repeated")
				}
				switch mode {
				case "stopped":
					cancel()
					return context.Canceled
				case "elapsed":
					now = x.start.Until
				case "clock_regressed":
					now = now.Add(-time.Nanosecond)
				case "todo_changed":
					if _, e := r.todo.Close(r.record.ID, false); e != nil {
						t.Fatal(e)
					}
					now = now.Add(time.Millisecond)
				case "mandate_changed":
					v, e := s.controlNativeTodoReminder(t.Context(), r.state, NativeTodoReminderControlRequest{MandateID: x.original.MandateID, Revision: 1, Action: "revoke"}, func() time.Time { return now })
					if e != nil || v.State != "revoked" {
						t.Fatal(v, e)
					}
					now = now.Add(time.Millisecond)
				case "completed_by_other":
					now = r.due.Add(time.Nanosecond)
					v, e := s.checkNativeTodoReminder(t.Context(), r.state, NativeTodoReminderCheckRequest{MandateID: x.original.MandateID, Revision: 1, AllowLocalReminder: true}, func() time.Time { return now })
					if e != nil || v.State != "created" {
						t.Fatal(v, e)
					}
				}
				return nil
			}
			got, e := s.startNativeTodoReminderWait(ctx, r.state, x.start, func() time.Time { return now }, sleep)
			if e != nil || got.Status != "ended" || got.Reason != expected || got.CheckAttempted == nil || *got.CheckAttempted || got.Result != nil {
				t.Fatal("wait claimed someone else's effect or attempted check", got, e)
			}
			cold, e := s.ReadNativeTodoReminderWaitStatus(t.Context(), r.state, x.start.WaitID)
			if e != nil || !reflect.DeepEqual(cold, got) {
				t.Fatal(cold, e)
			}
			rows, e := r.reminder.All()
			wanted := 0
			if mode == "completed_by_other" {
				wanted = 1
			}
			if e != nil || len(rows) != wanted {
				t.Fatal("unexpected reminder", rows, e)
			}
			original, e := s.readNativeTodoReminderStatus(t.Context(), r.state, x.original.MandateID, func() time.Time { return now })
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "mandate_changed":
				if original.State != "revoked" {
					t.Fatal(original)
				}
			case "completed_by_other":
				if original.State != "created" {
					t.Fatal(original)
				}
			default:
				if original.State != "armed" || original.Revision != 1 {
					t.Fatal("wait changed original authorization", original)
				}
			}
			if _, e = s.startNativeTodoReminderWait(t.Context(), r.state, x.start, func() time.Time { return now }, sleep); e == nil {
				t.Fatal("retired wait config replay accepted")
			}
		})
	}
}

func TestNativeTodoReminderWaitAcceptanceChild(t *testing.T) {
	mode := os.Getenv("YIFOLD_TODO_WAIT_ACCEPTANCE_CHILD")
	if mode == "" {
		return
	}
	var q NativeTodoReminderWaitStartRequest
	if e := json.Unmarshal([]byte(os.Getenv("YIFOLD_TODO_WAIT_ACCEPTANCE_REQUEST")), &q); e != nil {
		t.Fatal(e)
	}
	state := os.Getenv("YIFOLD_TODO_WAIT_ACCEPTANCE_STATE")
	clockAt, e := time.Parse(time.RFC3339Nano, os.Getenv("YIFOLD_TODO_WAIT_ACCEPTANCE_NOW"))
	if e != nil || state == "" {
		t.Fatal("isolated child fixture required")
	}
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	reminders := PersonalScope{StateDir: state, Agent: d, Category: "reminder"}
	clock := func() time.Time {
		g, intent, _, found, e := readNativeTodoReminderWait(t.Context(), state, q.WaitID)
		if e == nil && found && g.WaitID == q.WaitID && intent != nil {
			if mode == "intent-only" {
				os.Exit(79)
			}
			if mode == "after-reminder" {
				c, found, e := readNativeTodoReminder(t.Context(), state, q.MandateID)
				if e == nil && found && c.State == "pending" {
					rows, e := reminders.All()
					if e != nil {
						t.Fatal(e)
					}
					for _, r := range rows {
						if r.ID == c.ReminderID {
							os.Exit(79)
						}
					}
				}
			}
		}
		return clockAt
	}
	sleep := func(_ context.Context, delay time.Duration) error {
		if mode == "grant-only" {
			os.Exit(79)
		}
		clockAt = clockAt.Add(delay)
		return nil
	}
	_, e = (Service{}).startNativeTodoReminderWait(t.Context(), state, q, clock, sleep)
	t.Fatalf("child failed to exit at %q: %v", mode, e)
}

func TestNativeTodoReminderWaitAcceptanceInterrupted(t *testing.T) {
	for _, mode := range []string{"grant-only", "intent-only", "after-reminder"} {
		t.Run(mode, func(t *testing.T) {
			x := acceptanceTodoWaitSetup(t)
			r := x.reminder
			payload, e := json.Marshal(x.start)
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeTodoReminderWaitAcceptanceChild$")
			cmd.Env = append(os.Environ(), "YIFOLD_TODO_WAIT_ACCEPTANCE_CHILD="+mode, "YIFOLD_TODO_WAIT_ACCEPTANCE_STATE="+r.state, "YIFOLD_TODO_WAIT_ACCEPTANCE_REQUEST="+string(payload), "YIFOLD_TODO_WAIT_ACCEPTANCE_NOW="+x.now.Format(time.RFC3339Nano))
			log, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("child did not exit at physical boundary: %v %s", err, log)
			}
			s := Service{}
			now := r.due.Add(time.Nanosecond)
			cold, e := s.ReadNativeTodoReminderWaitStatus(t.Context(), r.state, x.start.WaitID)
			if e != nil || cold.Status != "unconfirmed" || cold.WaitID != x.start.WaitID || cold.ReviewDigest != x.start.ReviewDigest || cold.MandateID != x.start.MandateID || cold.ReminderID != r.preview.ReminderID || cold.Result != nil || cold.CheckAttempted != nil {
				t.Fatal("unknown durable wait guessed outcome", cold, e)
			}
			original, e := s.readNativeTodoReminderStatus(t.Context(), r.state, x.start.MandateID, func() time.Time { return now })
			want := 0
			if mode == "after-reminder" {
				want = 1
				if e != nil || original.State != "pending" || original.ReminderObservation != "found" {
					t.Fatal(original, e)
				}
			} else if e != nil || original.State != "armed" || original.Revision != 1 {
				t.Fatal(original, e)
			}
			rows, e := r.reminder.All()
			if e != nil || len(rows) != want {
				t.Fatal("wrong physical reminder count", rows, e)
			}
			never := func(context.Context, time.Duration) error {
				t.Fatal("consumed foreground wait slept again")
				return nil
			}
			if _, e = s.startNativeTodoReminderWait(t.Context(), r.state, x.start, func() time.Time { return now }, never); e == nil {
				t.Fatal("interrupted grant replay accepted")
			}
			if mode != "grant-only" {
				if _, e = s.previewNativeTodoReminderWait(t.Context(), r.state, x.start.NativeTodoReminderWaitRequest, func() time.Time { return now }); e == nil {
					t.Fatal("fresh grant bypassed consumed original revision intent")
				}
			}
			last, e := r.reminder.All()
			if e != nil || !reflect.DeepEqual(rows, last) {
				t.Fatal("cold read or replay wrote reminder", last, e)
			}
		})
	}
}
