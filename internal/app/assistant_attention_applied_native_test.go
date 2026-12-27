package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// Actual native mutations, followed by one explicit logical read of the
// existing Attention projection. This is an isolated no-report fixture;
// the full-file assertion is not a claim about SQLite journal sidecars in
// other Attention scenarios, nor about physical elapsed days or UI latency.
func TestNativeAttentionAfterAppliedLocalAgendaChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		models, reads, applied := 0, 0, 0
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			models++
			return nil, errors.New("attention must not construct a provider")
		}}
		// Fixed virtual local midday avoids ambiguous current-day boundaries
		// regardless of the host's actual time zone.
		now := time.Now()
		day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
		if day.Before(now) {
			day = day.AddDate(0, 0, 1)
		}
		time.Sleep(time.Until(day))
		tomorrow := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location()).AddDate(0, 0, 1)
		if !time.Now().Equal(day) {
			t.Fatal("virtual clock", time.Now(), day)
		}

		read := func() AttentionView {
			t.Helper()
			before := followupStateSnapshot(t, state)
			reads++
			view, e := s.Attention(ctx, state)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models != 0 {
				t.Fatal("Attention mutated no-report fixture or constructed model", models)
			}
			if view.Agenda == nil || view.Gaps == nil || view.Issues == nil || view.Mandates == nil || view.Opportunities == nil {
				t.Fatal("unavailable projection disguised", view)
			}
			return view
		}
		initial := read()
		for _, gap := range []string{"日历未录入", "待办未录入", "提醒未录入"} {
			if !slices.Contains(initial.Gaps, gap) {
				t.Fatal("missing coverage not reported", initial.Gaps)
			}
		}
		if len(initial.Agenda) != 0 {
			t.Fatal(initial.Agenda)
		}

		// Existing unrelated reminder (not yet due) and source mandate.
		// A local agenda write does not initiate either of these checks.
		reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
		futureRemAt := tomorrow.Add(3 * time.Hour)
		futureRem, e := reminders.Add(PersonalEntry{Text: "独立尚未到期提醒", At: &futureRemAt}, 0)
		if e != nil {
			t.Fatal(e)
		}
		// Add 保留调用者的 time.Location，而 JSON 冷读会把零偏移时间
		// 规范化为 UTC。先核对完整持久化记录及原时间点，再用冷读快照
		// 作为所有后续不变性断言的基线，不把 Location 表示差异当作改写。
		persistedReminders, e := reminders.All()
		if e != nil || len(persistedReminders) != 1 {
			t.Fatal("original reminder was not persisted", persistedReminders, e)
		}
		written, writeErr := json.Marshal(futureRem)
		persisted, readErr := json.Marshal(persistedReminders[0])
		if writeErr != nil || readErr != nil || !bytes.Equal(written, persisted) ||
			persistedReminders[0].At == nil || !persistedReminders[0].At.Equal(futureRemAt) ||
			!persistedReminders[0].Created.Equal(futureRem.Created) {
			t.Fatal("persisted original reminder differs from Add result", persistedReminders, writeErr, readErr)
		}
		futureRem = persistedReminders[0]
		explorer, _, e := nativePersonalMemoryScope(state, "explorer")
		if e != nil {
			t.Fatal(e)
		}
		baseline, e := explorer.Add(PersonalEntry{Kind: "signal", Text: "合成公告 初始", Source: "https://example.org/synthetic-notice"}, 48*time.Hour)
		if e != nil {
			t.Fatal(e)
		}
		ml, e := s.ListPersonalMemory(ctx, state, "explorer")
		if e != nil {
			t.Fatal(e)
		}
		tq := NativeSignalTrackRequest{BaseDigest: ml.BaseDigest, RecordID: baseline.ID, Title: "独立原公开信号", Match: "合成公告", EveryMinutes: 15, DurationHours: 1, Checks: 2}
		tp, e := s.PreviewNativeSignalTrack(ctx, state, tq)
		if e != nil || tp.Status != "reviewable" || tp.CreatedAt == nil || tp.Until == nil || tp.ValidUntil == nil {
			t.Fatal(tp, e)
		}
		track, e := s.ConfirmNativeSignalTrack(ctx, state, NativeSignalTrackConfirmRequest{NativeSignalTrackRequest: tq, MandateID: tp.MandateID, CreatedAt: *tp.CreatedAt, Until: *tp.Until, ValidUntil: *tp.ValidUntil, ReviewDigest: tp.ReviewDigest})
		if e != nil || track.Status != "created" || track.ChecksPerformed == nil || *track.ChecksPerformed != 0 {
			t.Fatal(track, e)
		}
		var armed *NativeTodoReminderView
		assertAgenda := func(v AttentionView, want map[string]string) {
			t.Helper()
			got := map[string]string{}
			for _, row := range v.Agenda {
				if _, dup := got[row.ID]; dup {
					t.Fatal("duplicate agenda identity", row)
				}
				got[row.ID] = row.Status
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatal("wrong current agenda original IDs/status", got, want)
			}
			if slices.Contains(v.Gaps, "提醒未录入") {
				t.Fatal("checked existing reminder reported missing")
			}
			for _, row := range v.Issues {
				if row.ID == "calendar" || row.ID == "todo" || row.ID == "reminder" {
					t.Fatal("healthy source reported unavailable", row)
				}
			}
			cold, e := s.ReadNativeSignalTrackStatus(ctx, state, track.MandateID)
			if e != nil || !reflect.DeepEqual(cold, track) {
				t.Fatal("attention advanced unrelated original mandate", cold, e)
			}
			all, e := reminders.All()
			if e != nil || len(all) != 1 || !reflect.DeepEqual(all[0], futureRem) {
				t.Fatal("attention created, changed or dismissed a reminder", all, e)
			}
			if armed != nil {
				v, e := s.ReadNativeTodoReminderStatus(ctx, state, armed.MandateID)
				if e != nil || !reflect.DeepEqual(v, *armed) {
					t.Fatal("attention checked or changed existing overdue reminder grant", v, e)
				}
			}
		}
		after := func(want map[string]string) {
			t.Helper()
			// Test-side guard: one logical Attention read per observed applied.
			applied++
			if reads != applied {
				t.Fatal("unexpected read before mutation completion", reads, applied)
			}
			assertAgenda(read(), want)
			if reads != applied+1 {
				t.Fatal("not exactly one post-commit read", reads, applied)
			}
		}
		addTodo := func(text string, due *time.Time, want func(string) map[string]string) NativeTodoItem {
			t.Helper()
			list, e := s.ListNativePersonalTodos(ctx, state)
			if e != nil {
				t.Fatal(e)
			}
			q := NativeTodoAddRequest{BaseDigest: list.BaseDigest, Text: text, DueAt: due}
			p, e := s.PreviewNativeTodoAdd(ctx, state, q)
			if e != nil || p.Status != "reviewable" || p.Candidate == nil {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
			if e != nil || r.Status != "applied" || r.Record == nil || r.RecordID != p.RecordID {
				t.Fatal(r, e)
			}
			after(want(r.RecordID))
			return *r.Record
		}
		completeTodo := func(id string, want map[string]string) {
			t.Helper()
			list, e := s.ListNativePersonalTodos(ctx, state)
			if e != nil {
				t.Fatal(e)
			}
			q := NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: id}
			p, e := s.PreviewNativeTodoComplete(ctx, state, q)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
			if e != nil || r.Status != "applied" || r.Record == nil || r.RecordID != id || r.Record.State != "closed" {
				t.Fatal(r, e)
			}
			after(want)
		}
		addCalendar := func(text string, start, end time.Time, want func(string) map[string]string) NativeCalendarItem {
			t.Helper()
			list, e := s.ListNativePersonalCalendar(ctx, state)
			if e != nil {
				t.Fatal(e)
			}
			q := NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: text, StartAt: start.Format(time.RFC3339Nano), EndAt: end.Format(time.RFC3339Nano)}
			p, e := s.PreviewNativeCalendarAdd(ctx, state, q)
			if e != nil || p.Status != "reviewable" || p.Candidate == nil {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeCalendarAdd(ctx, state, NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
			if e != nil || r.Status != "applied" || r.Record == nil || r.RecordID != p.RecordID {
				t.Fatal(r, e)
			}
			after(want(r.RecordID))
			return *r.Record
		}
		cancelCalendar := func(id string, want map[string]string) {
			t.Helper()
			list, e := s.ListNativePersonalCalendar(ctx, state)
			if e != nil {
				t.Fatal(e)
			}
			q := NativeCalendarCancelRequest{BaseDigest: list.BaseDigest, RecordID: id}
			p, e := s.PreviewNativeCalendarCancel(ctx, state, q)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeCalendarCancel(ctx, state, NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
			if e != nil || r.Status != "applied" || r.Record == nil || r.RecordID != id || r.Record.State != "cancelled" {
				t.Fatal(r, e)
			}
			after(want)
		}

		overdueAt := day.Add(-time.Nanosecond)
		a := addTodo("已到期的合成待办", &overdueAt, func(id string) map[string]string { return map[string]string{id: "overdue"} })
		// Preexisting due native reminder grant is read-only during every
		// later Attention read, including after its todo is closed.
		list, e := s.ListNativePersonalTodos(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		rp, e := s.PreviewNativeTodoReminder(ctx, state, NativeTodoReminderRequest{BaseDigest: list.BaseDigest, RecordID: a.ID, DurationHours: 1})
		if e != nil || rp.Status != "reviewable" {
			t.Fatal(rp, e)
		}
		registered, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(rp))
		if e != nil || registered.State != "armed" || registered.Phase != "due" {
			t.Fatal(registered, e)
		}
		armed = &registered
		b := addTodo("独立无截止待办", nil, func(id string) map[string]string { return map[string]string{a.ID: "overdue", id: "undated"} })
		futureTodoDue := tomorrow.Add(time.Hour)
		future := addTodo("次日待办", &futureTodoDue, func(string) map[string]string { return map[string]string{a.ID: "overdue", b.ID: "undated"} })
		x := addCalendar("正在进行的跨午夜安排", day.Add(-time.Hour), tomorrow.Add(time.Hour), func(id string) map[string]string {
			return map[string]string{a.ID: "overdue", b.ID: "undated", id: "in_progress"}
		})
		y := addCalendar("与跨日安排重叠", day.Add(time.Minute), day.Add(2*time.Minute), func(id string) map[string]string {
			return map[string]string{a.ID: "overdue", b.ID: "undated", x.ID: "conflict", id: "conflict"}
		})
		// Starts at the exact local next-day boundary: not visible today,
		// even though it overlaps a current event tomorrow.
		z := addCalendar("次日日程", tomorrow, tomorrow.Add(30*time.Minute), func(string) map[string]string {
			return map[string]string{a.ID: "overdue", b.ID: "undated", x.ID: "conflict", y.ID: "conflict"}
		})
		cancelCalendar(y.ID, map[string]string{a.ID: "overdue", b.ID: "undated", x.ID: "in_progress"})
		completeTodo(a.ID, map[string]string{b.ID: "undated", x.ID: "in_progress"})
		cancelCalendar(x.ID, map[string]string{b.ID: "undated"})
		completeTodo(b.ID, map[string]string{})
		completeTodo(future.ID, map[string]string{})
		cancelCalendar(z.ID, map[string]string{})
		if applied != 12 || reads != 13 || models != 0 {
			t.Fatal("read/action count", applied, reads, models)
		}
		// All local agenda records closed/cancelled, not equivalent to a
		// missing source or a judgement that all other issues are resolved.
		last := read()
		if len(last.Agenda) != 0 || slices.Contains(last.Gaps, "日历未录入") || slices.Contains(last.Gaps, "待办未录入") || slices.Contains(last.Gaps, "提醒未录入") {
			t.Fatal(last)
		}
		// Explicit diagnostic read of a deliberately damaged isolated source:
		// no silent empty coverage; unrelated valid sources remain unchanged.
		seed, e := nativeTodoSeed(state)
		if e != nil {
			t.Fatal(e)
		}
		root, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(root, seed.name()), []byte("synthetic corrupt partition"), 0600); e != nil {
			t.Fatal(e)
		}
		diagnostic := read()
		found := false
		for _, issue := range diagnostic.Issues {
			if issue.ID == "todo" && issue.Status == "unavailable" {
				found = true
			}
		}
		if !found || slices.Contains(diagnostic.Gaps, "待办未录入") {
			t.Fatal("corruption disguised as missing or quiet", diagnostic)
		}
		t.Logf("native applied agenda=%d, explicit post-commit Attention reads=%d; initial/final/diagnostic reads separate, all no-report reads byte-stable, provider constructions=%d, original reminder/mandate unchanged", applied, applied, models)
	})
}
