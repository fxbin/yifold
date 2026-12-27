package app

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

type acceptanceTodoReminder struct {
	state          string
	todo, reminder PersonalScope
	start, due     time.Time
	record, other  PersonalRecord
	request        NativeTodoReminderRequest
	preview        NativeTodoReminderPreview
	confirm        NativeTodoReminderConfirmRequest
}

func acceptanceTodoReminderSetup(t *testing.T) acceptanceTodoReminder {
	t.Helper()
	r := acceptanceTodoReminder{state: t.TempDir()}
	role, err := organizer()
	if err != nil {
		t.Fatal(err)
	}
	r.todo = PersonalScope{StateDir: r.state, Agent: role, Category: contract.CapabilityTodo}
	r.reminder = PersonalScope{StateDir: r.state, Agent: role, Category: contract.CapabilityReminder}
	// Fixed offset calendar day boundary. Virtual clock advances across a day;
	// the test never modifies the system date or contacts a scheduling service.
	zone := time.FixedZone("synthetic-east-eight", 8*3600)
	r.start = time.Now().UTC().Add(time.Second)
	lt := r.start.In(zone)
	nextDay := lt.AddDate(0, 0, 1)
	midnight := time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), 0, 0, 0, 0, zone)
	r.due = midnight.Add(-time.Nanosecond).UTC()
	if !r.due.After(r.start) {
		r.due = r.due.Add(24 * time.Hour)
	}
	r.record, err = r.todo.Add(PersonalEntry{Text: "SYNTHETIC_SELECTED_TODO", At: &r.due}, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherDue := r.due
	r.other, err = r.todo.Add(PersonalEntry{Text: "SYNTHETIC_UNSELECTED_TODO", At: &otherDue}, 0)
	if err != nil {
		t.Fatal(err)
	}
	list, err := (Service{}).ListNativePersonalTodos(t.Context(), r.state)
	if err != nil {
		t.Fatal(err)
	}
	r.request = NativeTodoReminderRequest{BaseDigest: list.BaseDigest, RecordID: r.record.ID, DurationHours: 48}
	r.preview, err = (Service{}).previewNativeTodoReminder(t.Context(), r.state, r.request, func() time.Time { return r.start })
	p := r.preview
	if err != nil || p.Status != "reviewable" || p.Record == nil || p.Record.ID != r.record.ID || p.CreatedAt == nil || p.DueAt == nil || p.Until == nil || p.ValidUntil == nil {
		t.Fatal(p, err)
	}
	raw, err := json.Marshal(p)
	if err != nil || strings.Contains(string(raw), r.other.Text) || strings.Contains(string(raw), r.other.ID) || p.MandateID != "mandate_"+strings.TrimPrefix(r.record.ID, "item_") {
		t.Fatal("unrelated todo disclosed or unstable mandate identity", err)
	}
	r.confirm = NativeTodoReminderConfirmRequest{NativeTodoReminderRequest: r.request, MandateID: p.MandateID, ReminderID: p.ReminderID, RecordDigest: p.RecordDigest, ReviewDigest: p.ReviewDigest, CreatedAt: *p.CreatedAt, DueAt: *p.DueAt, Until: *p.Until, ValidUntil: *p.ValidUntil, AllowLocalReminder: true}
	if rows, e := r.reminder.All(); e != nil || len(rows) != 0 {
		t.Fatal("preview wrote reminder", rows, e)
	}
	cold, e := (Service{}).readNativeTodoReminderStatus(t.Context(), r.state, p.MandateID, func() time.Time { return r.start })
	if e != nil || cold.Status != "not_found" {
		t.Fatal("preview occupied durable authorization", cold, e)
	}
	return r
}

func (r acceptanceTodoReminder) register(t *testing.T) NativeTodoReminderView {
	t.Helper()
	v, e := (Service{}).confirmNativeTodoReminder(t.Context(), r.state, r.confirm, func() time.Time { return r.start })
	if e != nil || v.Status != "checked" || v.State != "armed" || v.Phase != "waiting" || v.Revision != 1 || v.MandateID != r.preview.MandateID || v.ReminderID != r.preview.ReminderID {
		t.Fatal(v, e)
	}
	if rows, e := r.reminder.All(); e != nil || len(rows) != 0 {
		t.Fatal("registration wrote reminder", rows, e)
	}
	return v
}

func TestNativeTodoReminderAcceptanceCrossDay(t *testing.T) {
	r := acceptanceTodoReminderSetup(t)
	v := r.register(t)
	s := Service{}
	before, e := r.todo.All()
	if e != nil {
		t.Fatal(e)
	}
	check := NativeTodoReminderCheckRequest{MandateID: v.MandateID, Revision: v.Revision, AllowLocalReminder: true}
	// At the exact due instant, the todo is not yet overdue.
	_, _ = s.checkNativeTodoReminder(t.Context(), r.state, check, func() time.Time { return r.due })
	atDue, e := s.readNativeTodoReminderStatus(t.Context(), r.state, v.MandateID, func() time.Time { return r.due })
	if e != nil || atDue.State != "armed" || atDue.Phase != "waiting" || atDue.Revision != v.Revision {
		t.Fatal("early check changed authorization", atDue, e)
	}
	if rr, e := r.reminder.All(); e != nil || len(rr) != 0 {
		t.Fatal("at due is not overdue", rr, e)
	}
	now := r.due.Add(time.Nanosecond)
	// Cold reopened Service observes due but does not execute a reminder.
	cold, e := (Service{}).readNativeTodoReminderStatus(t.Context(), r.state, v.MandateID, func() time.Time { return now })
	if e != nil || cold.State != "armed" || cold.Phase != "due" || cold.Revision != v.Revision {
		t.Fatal(cold, e)
	}
	if rr, e := r.reminder.All(); e != nil || len(rr) != 0 {
		t.Fatal("cold read caused local reminder", rr, e)
	}
	created, e := s.checkNativeTodoReminder(t.Context(), r.state, check, func() time.Time { return now })
	if e != nil || created.Status != "checked" || created.State != "created" || created.ReminderID != r.preview.ReminderID || created.ReminderCreatedAt == nil || !created.ReminderCreatedAt.Equal(now) || created.ReminderObservation != "found" {
		t.Fatal(created, e)
	}
	rows, e := r.reminder.All()
	if e != nil || len(rows) != 1 || rows[0].ID != r.preview.ReminderID || rows[0].Text != "请核对逾期待办 "+r.record.ID || rows[0].At == nil || !rows[0].At.Equal(now) || strings.Contains(rows[0].Text, r.record.Text) || strings.Contains(rows[0].Text, r.other.ID) {
		t.Fatal("not exact one local reminder", rows, e)
	}
	after, e := r.todo.All()
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("reminder modified todo", e)
	}
	// Replays of the old or current revision cannot create a second record.
	_, _ = s.checkNativeTodoReminder(t.Context(), r.state, check, func() time.Time { return now.Add(time.Second) })
	check.Revision = created.Revision
	_, _ = s.checkNativeTodoReminder(t.Context(), r.state, check, func() time.Time { return now.Add(time.Second) })
	_, _ = s.confirmNativeTodoReminder(t.Context(), r.state, r.confirm, func() time.Time { return r.start })
	again, e := s.previewNativeTodoReminder(t.Context(), r.state, r.request, func() time.Time { return now.Add(time.Second) })
	if e != nil || again.Status != "existing" || again.Existing == nil || again.Existing.MandateID != v.MandateID || again.Existing.ReminderID != r.preview.ReminderID || again.ReviewDigest != "" {
		t.Fatal("duplicate authorization appeared new", again, e)
	}
	rows2, e := r.reminder.All()
	if e != nil || !reflect.DeepEqual(rows, rows2) {
		t.Fatal("duplicate reminder", rows2, e)
	}
	// The dedicated namespace is not a legacy CLI mandate.
	old, e := s.ListMandates(t.Context(), r.state)
	if e != nil || len(old) != 0 {
		t.Fatal("native authorization leaked into legacy ListMandates", old, e)
	}
	if _, e = s.RunMandate(t.Context(), MandateCommand{StateDir: r.state, ID: v.MandateID, Action: "tick"}); e == nil {
		t.Fatal("legacy CLI acted on native authorization")
	}
}

func TestNativeTodoReminderAcceptanceChild(t *testing.T) {
	mode := os.Getenv("YIFOLD_TODO_REMINDER_ACCEPTANCE_CHILD")
	if mode == "" {
		return
	}
	state, id, when := os.Getenv("YIFOLD_TODO_REMINDER_ACCEPTANCE_STATE"), os.Getenv("YIFOLD_TODO_REMINDER_ACCEPTANCE_ID"), os.Getenv("YIFOLD_TODO_REMINDER_ACCEPTANCE_TIME")
	now, e := time.Parse(time.RFC3339Nano, when)
	if e != nil || state == "" || id == "" {
		t.Fatal("isolated child fixture required")
	}
	role, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	reminders := PersonalScope{StateDir: state, Agent: role, Category: contract.CapabilityReminder}
	clock := func() time.Time {
		// Both checks happen during the real App callback, at the physical
		// persistence boundary, via independent read-only snapshots.
		c, found, err := readNativeTodoReminder(t.Context(), state, id)
		if err == nil && found && c.State == "pending" {
			rr, err := reminders.All()
			if err != nil {
				t.Fatal(err)
			}
			foundReminder := false
			for _, r := range rr {
				if r.ID == c.ReminderID {
					foundReminder = true
				}
			}
			if (mode == "before-reminder" && !foundReminder) || (mode == "after-reminder" && foundReminder) {
				os.Exit(79)
			}
		}
		return now
	}
	_, e = (Service{}).checkNativeTodoReminder(t.Context(), state, NativeTodoReminderCheckRequest{MandateID: id, Revision: 1, AllowLocalReminder: true}, clock)
	t.Fatalf("did not reach required real interruption point %q: %v", mode, e)
}

func TestNativeTodoReminderAcceptanceInterrupted(t *testing.T) {
	for _, mode := range []string{"before-reminder", "after-reminder"} {
		t.Run(mode, func(t *testing.T) {
			r := acceptanceTodoReminderSetup(t)
			v := r.register(t)
			now := r.due.Add(time.Nanosecond)
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeTodoReminderAcceptanceChild$")
			cmd.Env = append(os.Environ(), "YIFOLD_TODO_REMINDER_ACCEPTANCE_CHILD="+mode, "YIFOLD_TODO_REMINDER_ACCEPTANCE_STATE="+r.state, "YIFOLD_TODO_REMINDER_ACCEPTANCE_ID="+v.MandateID, "YIFOLD_TODO_REMINDER_ACCEPTANCE_TIME="+now.Format(time.RFC3339Nano))
			log, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("child did not exit at physical boundary: %v %s", err, log)
			}
			s := Service{}
			cold, e := s.readNativeTodoReminderStatus(t.Context(), r.state, v.MandateID, func() time.Time { return now.Add(time.Second) })
			wanted, observation := 0, "not_found"
			if mode == "after-reminder" {
				wanted, observation = 1, "found"
			}
			if e != nil || cold.Status != "unconfirmed" || cold.State != "pending" || cold.ReminderID != r.preview.ReminderID || cold.ReminderObservation != observation || cold.ReminderCreatedAt == nil || !cold.ReminderCreatedAt.Equal(now) {
				t.Fatal("cold pending distinction", cold, e)
			}
			rr, e := r.reminder.All()
			if e != nil || len(rr) != wanted {
				t.Fatal("wrong physical reminder count", rr, e)
			}
			if wanted == 1 && (rr[0].ID != r.preview.ReminderID || rr[0].Text != "请核对逾期待办 "+r.record.ID) {
				t.Fatal("physical reminder not exact original", rr)
			}
			// Neither original nor pending revision, old confirmation, nor fresh
			// registration may choose a new ID after an unknown result.
			for _, rev := range []uint64{v.Revision, cold.Revision} {
				_, _ = s.checkNativeTodoReminder(t.Context(), r.state, NativeTodoReminderCheckRequest{MandateID: v.MandateID, Revision: rev, AllowLocalReminder: true}, func() time.Time { return now.Add(2 * time.Second) })
			}
			_, _ = s.confirmNativeTodoReminder(t.Context(), r.state, r.confirm, func() time.Time { return r.start })
			p, e := s.previewNativeTodoReminder(t.Context(), r.state, r.request, func() time.Time { return now.Add(2 * time.Second) })
			if e != nil || p.Status != "existing" || p.Existing == nil || p.Existing.ReminderID != r.preview.ReminderID || p.Existing.State != "pending" {
				t.Fatal("pending became a fresh authorization", p, e)
			}
			last, e := r.reminder.All()
			if e != nil || !reflect.DeepEqual(rr, last) {
				t.Fatal("interruption recovery retried reminder", last, e)
			}
			// Ensure deterministic checkpoint remains in the new namespace.
			root, e := assistantRoot(r.state)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = os.Stat(filepath.Join(root, nativeTodoReminderName(v.MandateID))); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestNativeTodoReminderAcceptanceCompletedOrRevoked(t *testing.T) {
	for _, mode := range []string{"completed", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			r := acceptanceTodoReminderSetup(t)
			v := r.register(t)
			s := Service{}
			now := r.due.Add(time.Nanosecond)
			if mode == "completed" {
				// Actual ordinary todo completion on the same lock/partition,
				// without changing the original todo ID or deleting history.
				list, e := s.ListNativePersonalTodos(t.Context(), r.state)
				if e != nil {
					t.Fatal(e)
				}
				p, e := s.PreviewNativeTodoComplete(t.Context(), r.state, NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: r.record.ID})
				if e != nil || p.Status != "reviewable" {
					t.Fatal(p, e)
				}
				a, e := s.ConfirmNativeTodoComplete(t.Context(), r.state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: r.record.ID}, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
				if e != nil || a.Status != "applied" {
					t.Fatal(a, e)
				}
			} else {
				a, e := s.controlNativeTodoReminder(t.Context(), r.state, NativeTodoReminderControlRequest{MandateID: v.MandateID, Revision: v.Revision, Action: "revoke"}, func() time.Time { return r.start.Add(time.Second) })
				if e != nil || a.State != "revoked" {
					t.Fatal(a, e)
				}
				v = a
			}
			_, _ = s.checkNativeTodoReminder(t.Context(), r.state, NativeTodoReminderCheckRequest{MandateID: v.MandateID, Revision: v.Revision, AllowLocalReminder: true}, func() time.Time { return now })
			cold, e := s.readNativeTodoReminderStatus(t.Context(), r.state, v.MandateID, func() time.Time { return now })
			want := "invalidated"
			if mode == "revoked" {
				want = "revoked"
			}
			if e != nil || cold.State != want {
				t.Fatal(cold, e)
			}
			if rows, e := r.reminder.All(); e != nil || len(rows) != 0 {
				t.Fatal("completed/revoked todo produced reminder", rows, e)
			}
		})
	}
}

func TestNativeTodoReminderAcceptanceLegacyConflict(t *testing.T) {
	for _, mode := range []string{"before-registration", "after-registration", "existing-reminder"} {
		t.Run(mode, func(t *testing.T) {
			r := acceptanceTodoReminderSetup(t)
			s := Service{}
			var v NativeTodoReminderView
			if mode != "before-registration" {
				v = r.register(t)
			}
			if mode == "existing-reminder" {
				at := r.start
				if _, e := r.reminder.Add(PersonalEntry{Text: "请核对逾期待办 " + r.record.ID, At: &at}, 0); e != nil {
					t.Fatal(e)
				}
			} else {
				legacy, e := s.CreateMandate(t.Context(), r.state, "", AssistantMandateSpec{
					Title: "独立旧 CLI 合成委托", Sources: []contract.AgentCapability{contract.CapabilityTodo}, RemindTodo: r.record.ID,
					Every: time.Hour, Checks: 2, Until: r.start.Add(48 * time.Hour),
				})
				if e != nil || legacy.Spec.RemindTodo != r.record.ID {
					t.Fatal(legacy, e)
				}
			}
			before, e := r.reminder.All()
			if e != nil {
				t.Fatal(e)
			}
			if mode == "before-registration" {
				got, e := s.confirmNativeTodoReminder(t.Context(), r.state, r.confirm, func() time.Time { return r.start })
				if e == nil && got.State == "armed" {
					t.Fatal("legacy mandate introduced after preview was ignored")
				}
				if _, e := s.previewNativeTodoReminder(t.Context(), r.state, r.request, func() time.Time { return r.start }); e == nil {
					t.Fatal("known existing historical CLI authorization allowed fresh native preview")
				}
				cold, e := s.readNativeTodoReminderStatus(t.Context(), r.state, r.preview.MandateID, func() time.Time { return r.start })
				if e != nil || cold.Status != "not_found" {
					t.Fatal("failed legacy conflict consumed slot", cold, e)
				}
			} else {
				now := r.due.Add(time.Nanosecond)
				got, e := s.checkNativeTodoReminder(t.Context(), r.state, NativeTodoReminderCheckRequest{MandateID: v.MandateID, Revision: v.Revision, AllowLocalReminder: true}, func() time.Time { return now })
				if e != nil || got.State != "invalidated" {
					t.Fatal("known old reminder/mandate did not invalidate native authorization", got, e)
				}
			}
			after, e := r.reminder.All()
			if e != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("native duplicate reminder changed old CLI data", after, e)
			}
		})
	}
}
