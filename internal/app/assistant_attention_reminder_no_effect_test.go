package app

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Independent negative oracles for the new receipt-triggered Attention
// refresh. The direct RPCs here are actual local App operations; a historical
// or non-writing success is not evidence of a new reminder/ack publication.
func TestNativeAttentionReminderNoEffect(t *testing.T) {
	for _, mode := range []string{"register-noop-controls-stop", "invalidated", "interrupted-pending", "historical-found-ack-unknown"} {
		t.Run(mode, func(t *testing.T) {
			builds := 0
			s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				builds++
				return nil, errors.New("unexpected provider assembly")
			}}
			ctx := t.Context()
			observe := func(state string, originalID string, pending bool, before map[string]string) {
				t.Helper()
				for i := 0; i < 2; i++ {
					v, e := s.Attention(ctx, state)
					if e != nil {
						t.Fatal(e)
					}
					seen := 0
					for _, row := range v.Issues {
						if row.ID == "native-todo-reminder-"+originalID {
							seen++
							if row.Status != "check_host" || row.ReviewRevision != 0 {
								t.Fatal("unexpected pending projection", row)
							}
						}
					}
					if (pending && seen != 1) || (!pending && seen != 0) {
						t.Fatal("projection fabricated or lost original pending fact", seen)
					}
					nativePersonalDayJourneyNoWrite(t, state, before)
				}
			}
			switch mode {
			case "register-noop-controls-stop", "invalidated":
				r := acceptanceTodoReminderSetup(t)
				a := r.register(t)
				checkpointPath := "assistant-v1/" + nativeTodoReminderName(a.MandateID)
				empty := func() {
					t.Helper()
					rows, e := r.reminder.All()
					if e != nil || len(rows) != 0 {
						t.Fatal("unexpected reminder created", rows, e)
					}
				}
				observe(r.state, a.MandateID, false, todoReminderHistoryAcceptanceTree(t, r.state))
				empty()
				for _, at := range []time.Time{r.start, r.due} {
					before := todoReminderHistoryAcceptanceTree(t, r.state)
					x, e := s.checkNativeTodoReminder(ctx, r.state, NativeTodoReminderCheckRequest{MandateID: a.MandateID, Revision: a.Revision, AllowLocalReminder: true}, func() time.Time { return at })
					if e != nil || x.Status != "checked" || x.State != "armed" || x.Phase != "waiting" || x.Revision != a.Revision || x.ReminderCreatedAt != nil || x.ReminderObservation != "" || !reflect.DeepEqual(x.UpdatedAt, a.UpdatedAt) {
						t.Fatal("non-due check not exact no-op", x, e)
					}
					observe(r.state, a.MandateID, false, before)
					empty()
				}
				if mode == "invalidated" {
					if _, e := r.todo.Close(r.record.ID, false); e != nil {
						t.Fatal(e)
					}
					before := todoReminderHistoryAcceptanceTree(t, r.state)
					x, e := s.checkNativeTodoReminder(ctx, r.state, NativeTodoReminderCheckRequest{MandateID: a.MandateID, Revision: a.Revision, AllowLocalReminder: true}, func() time.Time { return r.due.Add(time.Nanosecond) })
					if e != nil || x.Status != "checked" || x.State != "invalidated" || x.Revision != a.Revision+1 || x.ReminderCreatedAt != nil || x.ReminderObservation != "" {
						t.Fatal(x, e)
					}
					after := todoReminderHistoryAcceptanceTree(t, r.state)
					nativePersonalDayJourneyOnlyChanged(t, before, after, checkpointPath)
					observe(r.state, a.MandateID, false, after)
					empty()
					break
				}
				at := r.start
				for _, action := range []string{"pause", "resume"} {
					before := todoReminderHistoryAcceptanceTree(t, r.state)
					x, e := s.controlNativeTodoReminder(ctx, r.state, NativeTodoReminderControlRequest{MandateID: a.MandateID, Revision: a.Revision, Action: action}, func() time.Time { return at })
					want := map[string]string{"pause": "paused", "resume": "armed"}[action]
					if e != nil || x.Status != "checked" || x.State != want || x.Revision != a.Revision+1 || x.ReminderCreatedAt != nil || x.ReminderObservation != "" {
						t.Fatal(x, e)
					}
					after := todoReminderHistoryAcceptanceTree(t, r.state)
					nativePersonalDayJourneyOnlyChanged(t, before, after, checkpointPath)
					observe(r.state, a.MandateID, false, after)
					empty()
					a = x
				}
				// A real reservation and final are written, but cancellation
				// occurs while the foreground wait is still before due.
				waitAt := r.due.Add(-250 * time.Millisecond)
				if waitAt.Before(at) {
					waitAt = at
				}
				q := todoReminderHistoryAcceptancePreview(t, r.state, a, waitAt)
				wctx, cancel := context.WithCancel(ctx)
				defer cancel()
				wait, e := s.startNativeTodoReminderWait(wctx, r.state, q, func() time.Time { return waitAt }, func(context.Context, time.Duration) error { cancel(); return context.Canceled })
				if e != nil || wait.Status != "ended" || wait.Reason != "stopped" || wait.CheckAttempted == nil || *wait.CheckAttempted || wait.Result != nil {
					t.Fatal(wait, e)
				}
				g, intent, final, found, e := readNativeTodoReminderWait(ctx, r.state, wait.WaitID)
				if e != nil || !found || g.WaitID != wait.WaitID || intent != nil || final == nil || final.CheckAttempted || final.Result != nil {
					t.Fatal(g, intent, final, found, e)
				}
				snapshot := todoReminderHistoryAcceptanceTree(t, r.state)
				cold, e := s.ReadNativeTodoReminderWaitStatus(ctx, r.state, wait.WaitID)
				if e != nil || !reflect.DeepEqual(cold, wait) {
					t.Fatal("stop cold identity differs", cold, e)
				}
				observe(r.state, a.MandateID, false, snapshot)
				empty()
				x, e := s.controlNativeTodoReminder(ctx, r.state, NativeTodoReminderControlRequest{MandateID: a.MandateID, Revision: a.Revision, Action: "revoke"}, func() time.Time { return waitAt })
				if e != nil || x.Status != "checked" || x.State != "revoked" || x.Revision != a.Revision+1 || x.ReminderCreatedAt != nil {
					t.Fatal(x, e)
				}
				snapshot2 := todoReminderHistoryAcceptanceTree(t, r.state)
				nativePersonalDayJourneyOnlyChanged(t, snapshot, snapshot2, checkpointPath)
				observe(r.state, a.MandateID, false, snapshot2)
				empty()
			case "interrupted-pending":
				x := acceptanceTodoWaitSetup(t)
				r := x.reminder
				todoReminderHistoryAcceptanceCrash(t, r.state, x.start, x.now, "after-reminder")
				before := todoReminderHistoryAcceptanceTree(t, r.state)
				current, e := s.ReadNativeTodoReminderStatus(ctx, r.state, x.original.MandateID)
				if e != nil || current.Status != "unconfirmed" || current.State != "pending" || current.ReminderObservation != "found" || current.ReminderID != r.preview.ReminderID {
					t.Fatal(current, e)
				}
				wait, e := s.ReadNativeTodoReminderWaitStatus(ctx, r.state, x.start.WaitID)
				if e != nil || wait.Status != "unconfirmed" || wait.Result != nil {
					t.Fatal(wait, e)
				}
				ack, e := s.ReadNativeTodoReminderAckStatus(ctx, r.state, NativeTodoReminderAckRequest{MandateID: current.MandateID, ReminderID: current.ReminderID})
				if e != nil || ack.Status != "unconfirmed" || ack.BaseDigest != "" || ack.ClosedAt != nil {
					t.Fatal(ack, e)
				}
				observe(r.state, current.MandateID, true, before)
				rows, e := r.reminder.All()
				if e != nil || len(rows) != 1 || rows[0].ID != current.ReminderID || rows[0].Closed != nil {
					t.Fatal(rows, e)
				}
				nativePersonalDayJourneyNoWrite(t, r.state, before)

			case "historical-found-ack-unknown":
				x := acceptanceTodoReminderAckSetup(t)
				r := x.wait.reminder
				q := x.prepare(t, x.now)
				path, seed, e := r.reminder.locate()
				if e != nil {
					t.Fatal(e)
				}
				l, e := lock.Acquire(filepath.Join(path, seed.name()+".lock"))
				if e != nil {
					t.Fatal(e)
				}
				defer l.Release()
				before := todoReminderHistoryAcceptanceTree(t, r.state)
				unknown, e := s.confirmNativeTodoReminderAck(ctx, r.state, q, func() time.Time { return x.now })
				if e != nil || unknown.Status != "unconfirmed" || unknown.NewDigest != "" || unknown.ClosedAt != nil {
					t.Fatal(unknown, e)
				}
				observe(r.state, q.MandateID, false, before)
				// The independent read sees the original historical success
				// and the original still-open reminder, not an applied Ack.
				h, e := s.ReadNativeTodoReminderStatus(ctx, r.state, q.MandateID)
				if e != nil || h.Status != "checked" || h.State != "created" || h.ReminderObservation != "found" || h.ReminderID != q.ReminderID {
					t.Fatal(h, e)
				}
				w, e := s.ReadNativeTodoReminderWaitStatus(ctx, r.state, x.created.WaitID)
				if e != nil || !reflect.DeepEqual(w, x.created) {
					t.Fatal(w, e)
				}
				ack, e := s.ReadNativeTodoReminderAckStatus(ctx, r.state, q.NativeTodoReminderAckRequest)
				if e != nil || ack.Status != "open" || ack.ClosedAt != nil || ack.BaseDigest != q.BaseDigest {
					t.Fatal(ack, e)
				}
				observe(r.state, q.MandateID, false, before)
				rows, e := r.reminder.All()
				if e != nil || len(rows) != 2 || rows[0].Closed != nil || rows[1].Closed != nil {
					t.Fatal(rows, e)
				}
			}
			if builds != 0 {
				t.Fatal("unexpected provider construction", builds)
			}
		})
	}
}
