package app

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// The App supplies the existing logical Attention read; the desktop caller,
// not the App, decides to invoke it once for an exact live applied receipt.
// A cold historical receipt may have the same bytes, but is not a new action.
// This no-report fixture uses a virtual clock with the production wait timer;
// it proves neither physical elapsed time nor model/provider or UI performance.
func TestNativeAttentionAfterAppliedLocalReminderChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		models, reads, applied := 0, 0, 0
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			models++
			return nil, errors.New("local reminder and Attention must not construct a provider")
		}}
		now := time.Now()
		noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
		if noon.Before(now) {
			noon = noon.AddDate(0, 0, 1)
		}
		time.Sleep(time.Until(noon))
		past, future := time.Now().UTC().Add(-time.Second), time.Now().UTC().Add(3*time.Second)
		a := nativeTodoReminderTestAdd(t, s, state, "手动检查的合成待办", &past)
		b := nativeTodoReminderTestAdd(t, s, state, "前台等待的合成待办", &future)
		decoy := nativeTodoReminderTestAdd(t, s, state, "始终独立的合成待办", nil)
		todoScope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
		originalTodos, e := todoScope.All()
		if e != nil || len(originalTodos) != 3 {
			t.Fatal(originalTodos, e)
		}
		reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
		otherAt := past.Add(-time.Hour)
		other, e := reminders.Add(PersonalEntry{Text: "始终独立的合成提醒", At: &otherAt}, 0)
		if e != nil {
			t.Fatal(e)
		}
		register := func(id string) NativeTodoReminderView {
			t.Helper()
			p := nativeTodoReminderTestPreview(t, s, state, id, time.Now)
			v, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
			if e != nil || v.Status != "checked" || v.State != "armed" || v.Revision != 1 ||
				v.RecordID != id || v.MandateID != p.MandateID || v.ReminderID != p.ReminderID {
				t.Fatal(v, e)
			}
			return v
		}
		manual, waiting := register(a.ID), register(b.ID)
		if manual.Phase != "due" || waiting.Phase != "waiting" {
			t.Fatal(manual, waiting)
		}
		assertOriginalTodos := func() {
			t.Helper()
			v, e := todoScope.All()
			if e != nil || !reflect.DeepEqual(v, originalTodos) {
				t.Fatal("check/ack/wait or read changed original todo partition", v, e)
			}
		}
		assertReminders := func(expected map[string]*time.Time) {
			t.Helper()
			rows, e := reminders.All()
			if e != nil || len(rows) != len(expected)+1 {
				t.Fatal(rows, e, expected)
			}
			for _, row := range rows {
				if row.ID == other.ID {
					if !reflect.DeepEqual(row, other) {
						t.Fatal("changed unrelated reminder", row)
					}
					continue
				}
				closed, ok := expected[row.ID]
				if !ok || !reflect.DeepEqual(row.Closed, closed) {
					t.Fatal("wrong original reminder identity or closure", row, expected)
				}
			}
			assertOriginalTodos()
		}
		read := func(want map[string]string) {
			t.Helper()
			before := followupStateSnapshot(t, state)
			reads++
			v, e := s.Attention(ctx, state)
			if e != nil || v.Agenda == nil || v.Gaps == nil || v.Issues == nil ||
				v.Mandates == nil || v.Opportunities == nil {
				t.Fatal(v, e)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models != 0 {
				t.Fatal("Attention changed no-report state or constructed a model", models)
			}
			got := map[string]string{}
			for _, row := range v.Agenda {
				if _, dup := got[row.ID]; dup {
					t.Fatal("duplicate agenda row", row)
				}
				got[row.ID] = row.Status
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatal("wrong Attention rows", got, want)
			}
			for _, gap := range []string{"提醒未录入", "待办未录入", "本机提醒授权暂无法完整核对"} {
				if slices.Contains(v.Gaps, gap) {
					t.Fatal("verified source reported missing", v)
				}
			}
			for _, issue := range v.Issues {
				if issue.ID == "todo" || issue.ID == "reminder" || issue.ID == "native-todo-reminder-"+manual.MandateID || issue.ID == "native-todo-reminder-"+waiting.MandateID {
					t.Fatal("settled healthy source reported unavailable/pending", issue)
				}
			}
			assertOriginalTodos()
		}
		// One explicit initial observation independent of the four effects.
		baseRows := func(bStatus string) map[string]string {
			return map[string]string{a.ID: "overdue", b.ID: bStatus, decoy.ID: "undated", other.ID: "due"}
		}
		read(baseRows("today"))
		after := func(want map[string]string) {
			t.Helper()
			applied++
			if reads != applied {
				t.Fatal("unexpected extra read before applied effect", reads, applied)
			}
			read(want)
			if reads != applied+1 {
				t.Fatal("not exactly one read after applied", reads, applied)
			}
		}
		assertCreated := func(original, result NativeTodoReminderView) {
			t.Helper()
			if result.Status != "checked" || result.State != "created" || result.Phase != "created" ||
				result.Revision != original.Revision+2 || result.ReminderObservation != "found" ||
				result.MandateID != original.MandateID || result.RecordID != original.RecordID ||
				result.ReminderID != original.ReminderID || !reflect.DeepEqual(result.CreatedAt, original.CreatedAt) ||
				!reflect.DeepEqual(result.DueAt, original.DueAt) || !reflect.DeepEqual(result.Until, original.Until) ||
				result.ReminderCreatedAt == nil || result.UpdatedAt == nil || !result.ReminderCreatedAt.After(*original.DueAt) ||
				!result.ReminderCreatedAt.Before(*original.Until) || result.UpdatedAt.Before(*result.ReminderCreatedAt) {
				t.Fatal("not exact current original created receipt", result, original)
			}
			rows, e := reminders.All()
			if e != nil {
				t.Fatal(e)
			}
			matches := 0
			for _, row := range rows {
				if row.ID == result.ReminderID {
					matches++
					if row.Text != nativeTodoReminderText(original.RecordID) || row.Closed != nil ||
						!row.Created.Equal(*result.ReminderCreatedAt) || row.At == nil || !row.At.Equal(row.Created) {
						t.Fatal("not original persisted reminder", row)
					}
				}
			}
			if matches != 1 {
				t.Fatal("expected exactly one generated reminder", matches)
			}
		}
		ack := func(v NativeTodoReminderView) *time.Time {
			t.Helper()
			p := nativeTodoReminderAckTestPreview(t, s, state, v, time.Now)
			r, e := s.ConfirmNativeTodoReminderAck(ctx, state, nativeTodoReminderAckTestConfirm(p))
			if e != nil || r.Status != "applied" || r.NativeTodoReminderAckPreviewRequest != p.NativeTodoReminderAckPreviewRequest ||
				r.ReviewDigest != p.ReviewDigest || !contract.ValidEvidenceDigest(r.NewDigest) || r.NewDigest == p.BaseDigest ||
				r.NewDigest == p.ReviewDigest || r.ClosedAt == nil || r.ClosedAt.Before(*p.ReviewedAt) || !r.ClosedAt.Before(*p.ValidUntil) {
				t.Fatal(r, e)
			}
			return r.ClosedAt
		}

		created, e := s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: manual.MandateID, Revision: manual.Revision, AllowLocalReminder: true})
		if e != nil {
			t.Fatal(e)
		}
		assertCreated(manual, created)
		want := baseRows("today")
		want[created.ReminderID] = "due"
		after(want)
		assertReminders(map[string]*time.Time{created.ReminderID: nil})
		closedManual := ack(created)
		after(baseRows("today"))
		assertReminders(map[string]*time.Time{created.ReminderID: closedManual})
		if untouched, e := s.ReadNativeTodoReminderStatus(ctx, state, waiting.MandateID); e != nil || !reflect.DeepEqual(untouched, waiting) {
			t.Fatal("manual operation or read touched other armed authority", untouched, e)
		}

		p := nativeTodoReminderWaitTestPreview(t, s, state, waiting, time.Now)
		start := time.Now()
		ended, e := s.StartNativeTodoReminderWait(ctx, state, nativeTodoReminderWaitTestStart(p))
		if e != nil || ended.Status != "ended" || ended.Reason != "created" || ended.CheckAttempted == nil || !*ended.CheckAttempted ||
			ended.Result == nil || ended.WaitID != p.WaitID || ended.ReviewDigest != p.ReviewDigest ||
			ended.MandateID != waiting.MandateID || ended.Revision != waiting.Revision ||
			ended.RecordID != waiting.RecordID || ended.ReminderID != waiting.ReminderID ||
			ended.StartedAt == nil || !ended.StartedAt.Equal(start) || ended.EndedAt == nil || !ended.EndedAt.Equal(time.Now()) ||
			!reflect.DeepEqual(ended.DueAt, p.DueAt) || !reflect.DeepEqual(ended.Until, p.Until) ||
			!time.Now().Equal(future.Add(time.Nanosecond)) || !start.Before(future) {
			t.Fatal("production timer or original live receipt invalid", ended, e, start, time.Now(), future)
		}
		assertCreated(waiting, *ended.Result)
		want = baseRows("overdue")
		want[waiting.ReminderID] = "due"
		after(want)
		assertReminders(map[string]*time.Time{created.ReminderID: closedManual, waiting.ReminderID: nil})
		closedWait := ack(*ended.Result)
		after(baseRows("overdue"))
		assertReminders(map[string]*time.Time{created.ReminderID: closedManual, waiting.ReminderID: closedWait})

		// Cold reads after both acknowledgements must preserve the original
		// histories (created does not imply currently open), but are not new
		// live effects and do not trigger any extra Attention read.
		before := followupStateSnapshot(t, state)
		for _, original := range []NativeTodoReminderView{created, *ended.Result} {
			cold, e := s.ReadNativeTodoReminderStatus(ctx, state, original.MandateID)
			if e != nil || !reflect.DeepEqual(cold, original) {
				t.Fatal("original settled checkpoint rewritten", cold, e, original)
			}
			av, e := s.ReadNativeTodoReminderAckStatus(ctx, state, NativeTodoReminderAckRequest{MandateID: original.MandateID, ReminderID: original.ReminderID})
			if e != nil || av.Status != "closed" || av.TodoID != original.RecordID || !reflect.DeepEqual(av.CreatedAt, original.ReminderCreatedAt) ||
				av.ClosedAt == nil {
				t.Fatal(av, e)
			}
		}
		coldWait, e := s.ReadNativeTodoReminderWaitStatus(ctx, state, ended.WaitID)
		if e != nil || !reflect.DeepEqual(coldWait, ended) {
			t.Fatal("original terminal wait receipt changed", coldWait, e)
		}
		history, e := s.ListNativeTodoReminderHistory(ctx, state)
		if e != nil || history.Coverage != "complete" || len(history.Items) != 2 {
			t.Fatal(history, e)
		}
		waitHistory, e := s.ListNativeTodoReminderWaitHistory(ctx, state, waiting.MandateID)
		if e != nil || waitHistory.Coverage != "complete" || len(waitHistory.Items) != 1 || waitHistory.Items[0].WaitID != ended.WaitID {
			t.Fatal(waitHistory, e)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || reads != 5 || applied != 4 || models != 0 {
			t.Fatal("cold reads changed state or extra read/model", reads, applied, models)
		}
		t.Logf("actual manual Check=1, production virtual Wait=1, Ack=2, explicit post-effect Attention reads=%d, initial read separate; original todos and both authority histories intact; cold not attributed, provider constructions=%d", applied, models)
	})
}
