package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func nativeTodoReminderTestAdd(t *testing.T, s Service, state, text string, due *time.Time) NativeTodoItem {
	t.Helper()
	ctx := t.Context()
	list, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeTodoAddRequest{BaseDigest: list.BaseDigest, Text: text, DueAt: due}
	p, e := s.PreviewNativeTodoAdd(ctx, state, q)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	r, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{q, p.RecordID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest})
	if e != nil || r.Status != "applied" || r.Record == nil {
		t.Fatal(r, e)
	}
	return *r.Record
}

func nativeTodoReminderTestPreview(t *testing.T, s Service, state, id string, clock func() time.Time) NativeTodoReminderPreview {
	t.Helper()
	list, e := s.ListNativePersonalTodos(t.Context(), state)
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.previewNativeTodoReminder(t.Context(), state, NativeTodoReminderRequest{list.BaseDigest, id, 1}, clock)
	if e != nil || p.Status != "reviewable" || p.Record == nil || p.CreatedAt == nil || p.DueAt == nil || p.Until == nil || p.ValidUntil == nil {
		t.Fatal(p, e)
	}
	return p
}

func nativeTodoReminderTestConfirm(p NativeTodoReminderPreview) NativeTodoReminderConfirmRequest {
	return NativeTodoReminderConfirmRequest{NativeTodoReminderRequest: p.NativeTodoReminderRequest, MandateID: p.MandateID,
		ReminderID: p.ReminderID, RecordDigest: p.RecordDigest, ReviewDigest: p.ReviewDigest, CreatedAt: *p.CreatedAt,
		DueAt: *p.DueAt, Until: *p.Until, ValidUntil: *p.ValidUntil, AllowLocalReminder: true}
}

func nativeTodoReminderTestScope(t *testing.T, state string, category contract.AgentCapability) PersonalScope {
	t.Helper()
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	return PersonalScope{StateDir: state, Agent: d, Category: category}
}

func TestNativeTodoReminderEndToEndSingleLocal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := t.TempDir()
		ctx := t.Context()
		models := 0
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) { models++; return nil, ErrTaskConflict }}
		due := time.Now().UTC().Add(2 * time.Minute)
		todo := nativeTodoReminderTestAdd(t, s, state, "选定的合成待办", &due)
		_ = nativeTodoReminderTestAdd(t, s, state, "PRIVATE_OTHER_TODO_DECOY", nil)
		reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
		oldTime := time.Now().Add(-time.Hour).UTC()
		existing, e := reminders.Add(PersonalEntry{Text: "PRIVATE_OTHER_REMINDER_DECOY", At: &oldTime}, 0)
		if e != nil {
			t.Fatal(e)
		}
		before := followupStateSnapshot(t, state)
		p := nativeTodoReminderTestPreview(t, s, state, todo.ID, time.Now)
		if p.MandateID != nativeTodoReminderMandateID(todo.ID) || p.ReminderID == todo.ID || p.Record.Text != todo.Text || p.Record.ID != todo.ID || !p.DueAt.Equal(due) || p.Until.Sub(*p.CreatedAt) != time.Hour || p.ValidUntil.Sub(*p.CreatedAt) != 5*time.Minute {
			t.Fatal(p)
		}
		raw, e := json.Marshal(p)
		if e != nil || strings.Contains(string(raw), "PRIVATE_OTHER") || strings.Contains(string(raw), state) {
			t.Fatal("preview leaked", e)
		}
		q := nativeTodoReminderTestConfirm(p)
		for _, edit := range []func(*NativeTodoReminderConfirmRequest){
			func(v *NativeTodoReminderConfirmRequest) { v.AllowLocalReminder = false },
			func(v *NativeTodoReminderConfirmRequest) { v.BaseDigest = p.RecordDigest },
			func(v *NativeTodoReminderConfirmRequest) { v.RecordDigest = p.BaseDigest },
			func(v *NativeTodoReminderConfirmRequest) { v.ReviewDigest = p.BaseDigest },
			func(v *NativeTodoReminderConfirmRequest) { v.DueAt = v.DueAt.Add(time.Minute) },
			func(v *NativeTodoReminderConfirmRequest) { v.Until = v.Until.Add(time.Minute) },
			func(v *NativeTodoReminderConfirmRequest) { v.ReminderID = todo.ID },
		} {
			bad := q
			edit(&bad)
			if _, e = s.ConfirmNativeTodoReminder(ctx, state, bad); e == nil {
				t.Fatal("tamper accepted")
			}
		}
		if models != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal("preview or deny wrote")
		}
		armed, e := s.ConfirmNativeTodoReminder(ctx, state, q)
		if e != nil || armed.Status != "checked" || armed.State != "armed" || armed.Phase != "waiting" || armed.Revision != 1 || armed.RecordID != todo.ID || armed.ReminderID != p.ReminderID || armed.ReminderCreatedAt != nil {
			t.Fatal(armed, e)
		}
		root, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		data, e := os.ReadFile(filepath.Join(root, nativeTodoReminderName(armed.MandateID)))
		if e != nil || strings.Contains(string(data), todo.Text) || strings.Contains(string(data), "PRIVATE_OTHER") {
			t.Fatal("checkpoint copies personal records", e)
		}
		ex, e := s.PreviewNativeTodoReminder(ctx, state, p.NativeTodoReminderRequest)
		if e != nil || ex.Status != "existing" || ex.Existing == nil || !reflect.DeepEqual(*ex.Existing, armed) || ex.ReviewDigest != "" || ex.Record != nil || ex.ReminderID != "" || ex.CreatedAt != nil {
			t.Fatal(ex, e)
		}
		if _, e = s.ConfirmNativeTodoReminder(ctx, state, q); e == nil {
			t.Fatal("original confirm replay")
		}
		if rows, e := reminders.All(); e != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], existing) {
			t.Fatal(rows, e)
		}
		check := NativeTodoReminderCheckRequest{MandateID: armed.MandateID, Revision: 1, AllowLocalReminder: true}
		before = followupStateSnapshot(t, state)
		early, e := s.CheckNativeTodoReminder(ctx, state, check)
		if e != nil || early.Phase != "waiting" || early.Revision != 1 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal(early, e)
		}
		time.Sleep(time.Until(due))
		at, e := s.CheckNativeTodoReminder(ctx, state, check)
		if e != nil || at.Phase != "waiting" || at.Revision != 1 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal("at due must not write", at, e)
		}
		time.Sleep(time.Second)
		_ = nativeTodoReminderTestAdd(t, s, state, "无关新待办", nil)
		created, e := s.CheckNativeTodoReminder(ctx, state, check)
		if e != nil || created.Status != "checked" || created.State != "created" || created.Phase != "created" || created.Revision != 3 ||
			created.ReminderObservation != "found" || created.ReminderID != p.ReminderID || created.ReminderCreatedAt == nil || !created.ReminderCreatedAt.After(due) {
			t.Fatal(created, e)
		}
		rows, e := reminders.All()
		if e != nil || len(rows) != 2 || !reflect.DeepEqual(rows[0], existing) || rows[1].ID != p.ReminderID ||
			rows[1].Text != "请核对逾期待办 "+todo.ID || !rows[1].Created.Equal(*created.ReminderCreatedAt) || rows[1].At == nil || !rows[1].At.Equal(*created.ReminderCreatedAt) {
			t.Fatal(rows, e)
		}
		cold, e := s.ReadNativeTodoReminderStatus(ctx, state, p.MandateID)
		if e != nil || !reflect.DeepEqual(cold, created) {
			t.Fatal(cold, e)
		}
		d, e := organizer()
		if e != nil {
			t.Fatal(e)
		}
		today, e := PersonalToday(state, d)
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, r := range today {
			if r.ID == p.ReminderID {
				found = true
			}
		}
		if !found {
			t.Fatal("not integrated with existing Today")
		}
		attention, e := s.Attention(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		found = false
		for _, r := range attention.Agenda {
			if r.ID == p.ReminderID {
				found = true
			}
		}
		if !found {
			t.Fatal("not integrated with existing Attention")
		}
		if ls, e := s.ListMandates(ctx, state); e != nil || len(ls) != 0 {
			t.Fatal("old CLI sees new namespace", ls, e)
		}
		if _, e = s.RunMandate(ctx, MandateCommand{StateDir: state, ID: p.MandateID, Action: "status"}); e == nil {
			t.Fatal("old CLI gained native mandate authority")
		}
		before = followupStateSnapshot(t, state)
		for _, rev := range []uint64{1, 2, 3} {
			check.Revision = rev
			if _, e = s.CheckNativeTodoReminder(ctx, state, check); e == nil {
				t.Fatal("repeat")
			}
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models != 0 {
			t.Fatal("repeat changed state/model")
		}
		if _, e = reminders.Close(p.ReminderID, false); e != nil {
			t.Fatal(e)
		}
		cold, e = s.ReadNativeTodoReminderStatus(ctx, state, p.MandateID)
		if e != nil || cold.State != "created" || cold.ReminderObservation != "found" || cold.Status != "checked" {
			t.Fatal(cold, e)
		}
		if _, e = reminders.Close(p.ReminderID, true); e != nil {
			t.Fatal(e)
		}
		cold, e = s.ReadNativeTodoReminderStatus(ctx, state, p.MandateID)
		if e != nil || cold.State != "created" || cold.ReminderObservation != "not_found" || cold.Status != "checked" {
			t.Fatal(cold, e)
		}
	})
}

func TestNativeTodoReminderSelectedSourceInvalidates(t *testing.T) {
	for _, mode := range []string{"complete", "remove", "legacy", "duplicate_closed"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			ctx := t.Context()
			s := Service{}
			due := time.Now().UTC().Add(-time.Minute)
			todo := nativeTodoReminderTestAdd(t, s, state, "合成待办", &due)
			p := nativeTodoReminderTestPreview(t, s, state, todo.ID, time.Now)
			armed, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
			if e != nil || armed.State != "armed" {
				t.Fatal(armed, e)
			}
			scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
			reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
			switch mode {
			case "complete":
				_, e = scope.Close(todo.ID, false)
			case "remove":
				_, e = scope.Close(todo.ID, true)
			case "legacy":
				_, e = s.CreateMandate(ctx, state, "", AssistantMandateSpec{RemindTodo: todo.ID, Title: "原CLI委托", Sources: []contract.AgentCapability{contract.CapabilityTodo}, Every: time.Minute, Until: time.Now().Add(time.Hour), Checks: 1})
			case "duplicate_closed":
				at := time.Now().UTC()
				r, err := reminders.Add(PersonalEntry{Text: nativeTodoReminderText(todo.ID), At: &at}, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, e = reminders.Close(r.ID, false)
			}
			if e != nil {
				t.Fatal(e)
			}
			old, e := reminders.All()
			if e != nil {
				t.Fatal(e)
			}
			v, e := s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{p.MandateID, 1, true})
			if e != nil || v.State != "invalidated" || v.Status != "checked" || v.Revision != 2 || v.ReminderCreatedAt != nil || v.ReminderObservation != "" {
				t.Fatal(v, e)
			}
			after, e := reminders.All()
			if e != nil || !reflect.DeepEqual(old, after) {
				t.Fatal("unintended reminder", after, e)
			}
			if _, e = s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{p.MandateID, 2, true}); e == nil {
				t.Fatal("invalidated slot replay")
			}
		})
	}
}

func TestNativeTodoReminderControlsAndClock(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	due := time.Now().UTC().Add(10 * time.Minute)
	todo := nativeTodoReminderTestAdd(t, s, state, "合成待办", &due)
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	p := nativeTodoReminderTestPreview(t, s, state, todo.ID, clock)
	q := nativeTodoReminderTestConfirm(p)
	// Exact original reviewed preimage cannot be used after an unrelated edit
	// before registration. Only once registered may unrelated todo drift occur.
	_ = nativeTodoReminderTestAdd(t, s, state, "改变原分区版本", nil)
	before := followupStateSnapshot(t, state)
	if _, e := s.confirmNativeTodoReminder(ctx, state, q, clock); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("stale registration")
	}
	now = time.Now().UTC()
	p = nativeTodoReminderTestPreview(t, s, state, todo.ID, clock)
	armed, e := s.confirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p), clock)
	if e != nil || armed.State != "armed" {
		t.Fatal(armed, e)
	}
	now = now.Add(time.Second)
	pause, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{p.MandateID, 1, "pause"}, clock)
	if e != nil || pause.State != "paused" || pause.Revision != 2 || pause.Phase != "paused" {
		t.Fatal(pause, e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{p.MandateID, 2, true}, clock); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("paused check")
	}
	now = now.Add(time.Second)
	resume, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{p.MandateID, 2, "resume"}, clock)
	if e != nil || resume.State != "armed" || resume.Revision != 3 {
		t.Fatal(resume, e)
	}
	// Clock regression and absolute expiry never create a reminder.
	now = now.Add(-time.Second)
	regressed, e := s.readNativeTodoReminderStatus(ctx, state, p.MandateID, clock)
	if e != nil || regressed.Phase != "clock_regressed" {
		t.Fatal(regressed, e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{p.MandateID, 3, true}, clock); e == nil {
		t.Fatal("clock regression")
	}
	now = *p.Until
	expired, e := s.readNativeTodoReminderStatus(ctx, state, p.MandateID, clock)
	if e != nil || expired.Phase != "expired" {
		t.Fatal(expired, e)
	}
	if _, e = s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{p.MandateID, 3, true}, clock); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("expired check")
	}
	revoked, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{p.MandateID, 3, "revoke"}, clock)
	if e != nil || revoked.State != "revoked" || revoked.Revision != 4 {
		t.Fatal(revoked, e)
	}
	if _, e = s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{p.MandateID, 4, true}, clock); e == nil {
		t.Fatal("revoked check")
	}
}

func TestNativeTodoReminderPendingAndConcurrent(t *testing.T) {
	for _, mode := range []string{"pending", "concurrent"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			ctx := t.Context()
			s := Service{}
			due := time.Now().UTC().Add(-time.Minute)
			todo := nativeTodoReminderTestAdd(t, s, state, "合成逾期待办", &due)
			p := nativeTodoReminderTestPreview(t, s, state, todo.ID, time.Now)
			armed, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
			if e != nil || armed.State != "armed" {
				t.Fatal(armed, e)
			}
			check := NativeTodoReminderCheckRequest{p.MandateID, 1, true}
			reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
			if mode == "pending" {
				clock := func() time.Time {
					c, found, e := readNativeTodoReminder(context.Background(), state, p.MandateID)
					if e == nil && found && c.State == "pending" {
						return *p.Until
					}
					return time.Now().UTC()
				}
				v, e := s.checkNativeTodoReminder(ctx, state, check, clock)
				if e != nil || v.State != "pending" || v.Status != "unconfirmed" || v.Revision != 2 || v.ReminderID != p.ReminderID || v.ReminderObservation != "not_found" {
					t.Fatal(v, e)
				}
				if rows, e := reminders.All(); e != nil || len(rows) != 0 {
					t.Fatal(rows, e)
				}
				for _, rev := range []uint64{1, 2} {
					check.Revision = rev
					if _, e = s.CheckNativeTodoReminder(ctx, state, check); e == nil {
						t.Fatal("pending replay")
					}
				}
				return
			}
			type result struct {
				v NativeTodoReminderView
				e error
			}
			ch := make(chan result, 2)
			var wg sync.WaitGroup
			wg.Add(2)
			for i := 0; i < 2; i++ {
				go func() { defer wg.Done(); v, e := s.CheckNativeTodoReminder(ctx, state, check); ch <- result{v, e} }()
			}
			wg.Wait()
			close(ch)
			created := 0
			for r := range ch {
				if r.e == nil && r.v.State == "created" {
					created++
				} else if r.e == nil && r.v.Status != "unconfirmed" {
					t.Fatal(r)
				}
			}
			rows, e := reminders.All()
			if e != nil || len(rows) != 1 || rows[0].ID != p.ReminderID || created != 1 {
				t.Fatal(created, rows, e)
			}
		})
	}
}

func TestNativeTodoReminderLegacyPreviewAndUnsafe(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	due := time.Now().UTC().Add(-time.Minute)
	todo := nativeTodoReminderTestAdd(t, s, state, "合成任务", &due)
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
	unsafe, e := scope.Add(PersonalEntry{Text: "不安全\t正文", At: &due}, 0)
	if e != nil {
		t.Fatal(e)
	}
	noDue, e := scope.Add(PersonalEntry{Text: "无截止时间"}, 0)
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.CreateMandate(ctx, state, "", AssistantMandateSpec{RemindTodo: todo.ID, Title: "旧CLI实例", Sources: []contract.AgentCapability{contract.CapabilityTodo}, Every: time.Minute, Until: time.Now().Add(time.Hour), Checks: 1})
	if e != nil {
		t.Fatal(e)
	}
	list, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	for _, id := range []string{todo.ID, unsafe.ID, noDue.ID} {
		if _, e = s.PreviewNativeTodoReminder(ctx, state, NativeTodoReminderRequest{list.BaseDigest, id, 1}); e == nil {
			t.Fatal("unsafe/legacy creation accepted", id)
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("rejected preview wrote")
	}
}
