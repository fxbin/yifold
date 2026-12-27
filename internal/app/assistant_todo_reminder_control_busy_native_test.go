package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

func holdNativeTodoReminderControlTestLock(t *testing.T, state, id string) *lock.Lock {
	t.Helper()
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, nativeTodoReminderName(id)+".lock")
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := lock.AcquireExistingPinned(path, info)
	if e != nil {
		t.Fatal(e)
	}
	return lease
}

func TestNativeTodoReminderControlBusyExplicitColdRead(t *testing.T) {
	s, state, armed, _ := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	clock := func() time.Time { return now }
	lease := holdNativeTodoReminderControlTestLock(t, state, armed.MandateID)
	defer lease.Release()
	before := followupStateSnapshot(t, state)
	q := NativeTodoReminderControlRequest{MandateID: armed.MandateID, Revision: armed.Revision, Action: "revoke"}
	start := time.Now()
	v, e := s.controlNativeTodoReminder(ctx, state, q, clock)
	elapsed := time.Since(start)
	if e != nil || v != (NativeTodoReminderView{MandateID: q.MandateID, Revision: q.Revision, Status: "control_busy", ControlAction: q.Action}) || elapsed < 200*time.Millisecond || elapsed > 5*time.Second || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(v, e, elapsed)
	}
	nativeCalendarAssertKeys(t, v, "mandate_id", "revision", "status", "control_action")
	// 只有明确未写入的已核回执。后续为用户单独只读原授权及再次明确撤回。
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	cold, e := s.readNativeTodoReminderStatus(ctx, state, q.MandateID, clock)
	if e != nil || cold.Status != "checked" || cold.State != "armed" || cold.Revision != q.Revision || cold.ControlAction != "" || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(cold, e)
	}
	now = now.Add(time.Nanosecond)
	applied, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{MandateID: cold.MandateID, Revision: cold.Revision, Action: "revoke"}, clock)
	if e != nil || applied.Status != "checked" || applied.State != "revoked" || applied.Revision != q.Revision+1 || applied.ControlAction != "" {
		t.Fatal(applied, e)
	}
	nativeCalendarAssertKeys(t, applied, "mandate_id", "status", "record_id", "reminder_id", "revision", "state", "phase", "created_at", "due_at", "until", "updated_at")
}

func TestNativeTodoReminderControlBusyNeverMislabeledOtherFailures(t *testing.T) {
	for _, mode := range []string{"cancelled", "expired", "clock_regressed", "stale", "old_check"} {
		t.Run(mode, func(t *testing.T) {
			s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
			ctx := t.Context()
			lease := holdNativeTodoReminderControlTestLock(t, state, armed.MandateID)
			defer lease.Release()
			before := followupStateSnapshot(t, state)
			q := NativeTodoReminderControlRequest{MandateID: armed.MandateID, Revision: armed.Revision, Action: "pause"}
			now := *armed.CreatedAt
			samples := 0
			clock := func() time.Time {
				samples++
				switch mode {
				case "expired":
					if samples == 1 {
						return armed.Until.Add(-time.Nanosecond)
					}
					return *armed.Until
				case "clock_regressed":
					if samples == 1 {
						return now.Add(2 * time.Second)
					}
					return now.Add(time.Second)
				default:
					return now
				}
			}
			if mode == "old_check" {
				v, e := s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: armed.MandateID, Revision: armed.Revision, AllowLocalReminder: true}, func() time.Time { return due.Add(time.Nanosecond) })
				if e == nil || v.Status == "control_busy" || v.ControlAction != "" || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
					t.Fatal(v, e)
				}
				return
			}
			if mode == "cancelled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 25*time.Millisecond)
				defer cancel()
			}
			if mode == "stale" {
				q.Revision++
			}
			v, e := s.controlNativeTodoReminder(ctx, state, q, clock)
			if v.Status == "control_busy" || v.ControlAction != "" || (e == nil && v.Status != "unconfirmed") || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal(mode, v, e)
			}
		})
	}
}
func TestNativeTodoReminderControlLifetimeFinalAndExplicitExpiredRevoke(t *testing.T) {
	s, state, armed, _ := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	before := followupStateSnapshot(t, state)
	samples := 0
	clock := func() time.Time {
		samples++
		if samples <= 2 {
			return armed.Until.Add(-time.Nanosecond)
		}
		return *armed.Until
	}
	q := NativeTodoReminderControlRequest{MandateID: armed.MandateID, Revision: armed.Revision, Action: "pause"}
	v, e := s.controlNativeTodoReminder(ctx, state, q, clock)
	if v.Status == "control_busy" || v.ControlAction != "" || (e == nil && v.Status != "unconfirmed") || samples < 3 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(v, e, samples)
	}
	// 原撤回仍允许在原授权期限结束后；无需延长期限或新提醒。
	q.Action = "revoke"
	v, e = s.controlNativeTodoReminder(ctx, state, q, func() time.Time { return *armed.Until })
	if e != nil || v.State != "revoked" || v.Revision != q.Revision+1 || v.ControlAction != "" || !v.UpdatedAt.Equal(*armed.Until) {
		t.Fatal(v, e)
	}
}
