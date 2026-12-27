// [INPUT]: 隔离真实本地待办、原一次性有限提醒授权和跨日虚拟时间。
// [OUTPUT]: 今日关注只读真实原到期授权定位；用户明确检查、已阅、跨日冷读。
// [POS]: 不启动值守、后台、任务或模型。时间由 Go synctest 虚拟推进，不改变系统钟。
package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestNativeAttentionDueReminderCrossDayUserLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		var models atomic.Int32
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			models.Add(1)
			return nil, errors.New("Attention and local reminder must not construct model")
		}}
		must := func(e error) {
			t.Helper()
			if e != nil {
				t.Fatal(e)
			}
		}
		read := func(path string) []byte { t.Helper(); raw, e := os.ReadFile(path); must(e); return raw }
		// All timestamps observed by production public Attention, Check and Ack
		// actually advance in this test's synthetic clock. Start two hours before
		// the next local midnight; one original grant expires before selected due.
		now := time.Now().Local()
		day := now.AddDate(0, 0, 1)
		midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, now.Location())
		if !midnight.Add(-2 * time.Hour).After(now) {
			midnight = midnight.AddDate(0, 0, 1)
		}
		time.Sleep(time.Until(midnight.Add(-2 * time.Hour)))
		register := func(todo NativeTodoItem, hours int) NativeTodoReminderView {
			t.Helper()
			l, e := s.ListNativePersonalTodos(ctx, state)
			must(e)
			before := followupStateSnapshot(t, state)
			p, e := s.PreviewNativeTodoReminder(ctx, state, NativeTodoReminderRequest{BaseDigest: l.BaseDigest, RecordID: todo.ID, DurationHours: hours})
			if e != nil || p.Status != "reviewable" || p.Record == nil || p.Record.ID != todo.ID || p.Record.Text != todo.Text || p.ReviewDigest == "" || p.CreatedAt == nil || p.DueAt == nil || p.Until == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("actual pure selected grant preview failed", p, e)
			}
			v, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
			if e != nil || v.Status != "checked" || v.State != "armed" || v.Phase != "waiting" || v.RecordID != todo.ID || v.MandateID != p.MandateID || v.ReminderID != p.ReminderID || v.Revision != 1 || v.CreatedAt == nil || v.Until == nil || !v.CreatedAt.Equal(time.Now()) || v.Until.Sub(*v.CreatedAt) != time.Duration(hours)*time.Hour {
				t.Fatal("actual original finite grant failed", v, e)
			}
			return v
		}
		expiredDue := time.Now().UTC().Add(30 * time.Minute)
		expiredTodo := nativeTodoReminderTestAdd(t, s, state, "合成已过授权期限", &expiredDue)
		expired := register(expiredTodo, 1)
		time.Sleep(time.Until(midnight.Add(-30 * time.Minute)))
		if !time.Now().After(*expired.Until) {
			t.Fatal("virtual expired fixture wrong")
		}
		due := midnight.Add(-time.Nanosecond).UTC()
		add := func(title string) NativeTodoItem {
			t.Helper()
			return nativeTodoReminderTestAdd(t, s, state, title, &due)
		}
		originalTodo := add("社区旧书义卖：核对原选中待办")
		original := register(originalTodo, 48)
		pausedTodo := add("合成暂停待办")
		paused := register(pausedTodo, 48)
		revokedTodo := add("合成撤回待办")
		revoked := register(revokedTodo, 48)
		closedTodo := add("合成已完成待办")
		closed := register(closedTodo, 48)
		invalidTodo := add("合成原资格失效待办")
		invalid := register(invalidTodo, 48)
		pendingTodo := add("合成待对账的提醒")
		pending := register(pendingTodo, 48)
		unselected := add("合成未获提醒授权待办")
		ctrl := func(v NativeTodoReminderView, action string) NativeTodoReminderView {
			t.Helper()
			got, e := s.ControlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{MandateID: v.MandateID, Revision: v.Revision, Action: action})
			if e != nil || got.Status != "checked" || got.MandateID != v.MandateID || got.RecordID != v.RecordID || got.ReminderID != v.ReminderID || got.Revision != v.Revision+1 {
				t.Fatal("actual control failed", got, e)
			}
			return got
		}
		paused = ctrl(paused, "pause")
		revoked = ctrl(revoked, "revoke")
		if paused.State != "paused" || revoked.State != "revoked" {
			t.Fatal("actual control state wrong")
		}
		complete := func(todo NativeTodoItem) {
			t.Helper()
			l, e := s.ListNativePersonalTodos(ctx, state)
			must(e)
			q := NativeTodoCompleteRequest{BaseDigest: l.BaseDigest, RecordID: todo.ID}
			p, e := s.PreviewNativeTodoComplete(ctx, state, q)
			if e != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
			if e != nil || r.Status != "applied" || r.Record == nil || r.Record.ID != todo.ID || r.Record.State != "closed" {
				t.Fatal("actual independent todo completion failed", r, e)
			}
		}
		complete(closedTodo)
		complete(invalidTodo)
		todoScope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
		reminderScope := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
		beforeTime := time.Now().UTC().Add(-time.Minute)
		decoyReminder, e := reminderScope.Add(PersonalEntry{Text: "始终独立的合成旧提醒", At: &beforeTime}, 0)
		must(e)
		root, e := assistantRoot(state)
		must(e)
		originalPath := filepath.Join(root, nativeTodoReminderName(original.MandateID))
		originalRecorded := read(originalPath)
		dueID := "native-todo-reminder-" + original.MandateID
		pendingID := "native-todo-reminder-" + pending.MandateID
		expectedDue := AttentionItem{ID: dueID, Title: originalTodo.Text, Detail: "原授权已到核对时间 · 原截止 " + due.Local().Format(time.RFC3339) + " · 请手动核对原编号", Status: "due"}
		readAttention := func(wantDue, wantPending, wantGap bool) AttentionView {
			t.Helper()
			before := followupStateSnapshot(t, state)
			got, e := s.Attention(ctx, state)
			if e != nil || models.Load() != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("read-only Attention mutated actual state or constructed provider", e)
			}
			var countDue, countPending int
			for _, row := range got.Mandates {
				if !strings.HasPrefix(row.ID, "native-todo-reminder-") {
					continue
				}
				countDue++
				if !wantDue || row != expectedDue {
					t.Fatalf("unexpected or nonexact due authorization row: %#v, want %#v", row, expectedDue)
				}
			}
			for _, row := range got.Issues {
				if !strings.HasPrefix(row.ID, "native-todo-reminder-") {
					continue
				}
				countPending++
				if !wantPending || row.ID != pendingID || row.Status != "check_host" || row.ReviewRevision != 0 || row.Priority != "" || !strings.Contains(row.Detail, pending.MandateID) || strings.Contains(row.Detail, pendingTodo.Text) {
					t.Fatalf("pending actual issue distinct from due: %#v", row)
				}
			}
			if (countDue != 0) != wantDue || countDue > 1 || (countPending != 0) != wantPending || countPending > 1 || slices.Contains(got.Gaps, "本机提醒授权暂无法完整核对") != wantGap {
				t.Fatalf("wrong due/pending/gap projection: due=%d pending=%d gaps=%v", countDue, countPending, got.Gaps)
			}
			return got
		}
		assertReminderRows := func(expected map[string]*time.Time) {
			t.Helper()
			rows, e := reminderScope.All()
			must(e)
			if len(rows) != len(expected)+1 {
				t.Fatal("physical reminder count differs", rows)
			}
			for _, row := range rows {
				if row.ID == decoyReminder.ID {
					if !reflect.DeepEqual(row, decoyReminder) {
						t.Fatal("unrelated reminder changed")
					}
					continue
				}
				closeAt, ok := expected[row.ID]
				if !ok || row.ID != original.ReminderID || row.Text != nativeTodoReminderText(originalTodo.ID) || !reflect.DeepEqual(row.Closed, closeAt) {
					t.Fatal("physical reminder not exact original", row)
				}
			}
		}
		cold := func(v NativeTodoReminderView, wantState, wantPhase string) NativeTodoReminderView {
			t.Helper()
			before := followupStateSnapshot(t, state)
			got, e := s.ReadNativeTodoReminderStatus(ctx, state, v.MandateID)
			if e != nil || got.MandateID != v.MandateID || got.RecordID != v.RecordID || got.ReminderID != v.ReminderID || got.Revision != v.Revision || got.State != wantState || got.Phase != wantPhase || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("exact original cold observation differs", got, e, wantState, wantPhase)
			}
			return got
		}
		readAttention(false, false, false)
		cold(original, "armed", "waiting")
		cold(expired, "armed", "expired")
		assertReminderRows(map[string]*time.Time{})
		time.Sleep(time.Until(due))
		if !time.Now().Equal(due) {
			t.Fatal("virtual exact deadline not reached")
		}
		readAttention(false, false, false)
		cold(original, "armed", "waiting")
		if !reflect.DeepEqual(originalRecorded, read(originalPath)) {
			t.Fatal("at-deadline read changed grant")
		}
		time.Sleep(time.Nanosecond)
		if !time.Now().Equal(midnight) {
			t.Fatal("strict overdue boundary did not cross local date")
		}
		// The closed and invalid fixture authorizations look temporally due,
		// but neither may be presented as a valid open original obligation.
		cold(closed, "armed", "due")
		cold(paused, "paused", "paused")
		cold(revoked, "revoked", "revoked")
		badResult, e := s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: invalid.MandateID, Revision: invalid.Revision, AllowLocalReminder: true})
		if e != nil || badResult.State != "invalidated" || badResult.Revision != invalid.Revision+1 {
			t.Fatal("actual independent invalidated fixture failed", badResult, e)
		}
		invalid = badResult
		// A deliberately injected clock edge stops the real local check only
		// after its original pending checkpoint is durably saved. Existing
		// crash tests independently prove process-loss behavior. No fake pending
		// file or prewritten reminder; the original ID stays unconfirmed.
		sawPending := false
		pendingClock := func() time.Time {
			c, found, err := readNativeTodoReminder(ctx, state, pending.MandateID)
			if err == nil && found && c.State == "pending" && !sawPending {
				sawPending = true
				return c.Until
			}
			return time.Now()
		}
		p, e := s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: pending.MandateID, Revision: pending.Revision, AllowLocalReminder: true}, pendingClock)
		if e != nil || !sawPending || p.State != "pending" || p.Status != "unconfirmed" || p.Revision != pending.Revision+1 || p.ReminderID != pending.ReminderID || p.ReminderObservation != "not_found" {
			t.Fatal("actual pending fault fixture failed", p, e)
		}
		pending = p
		v := readAttention(true, true, false)
		assertReminderRows(map[string]*time.Time{})
		beforeNoConsent := followupStateSnapshot(t, state)
		selected := cold(original, "armed", "due")
		if selected.Status != "checked" || selected.Revision != 1 || !selected.DueAt.Equal(due) {
			t.Fatal("explicit manual locator cold differs")
		}
		if _, e = s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: selected.MandateID, Revision: selected.Revision, AllowLocalReminder: false}); e == nil || !reflect.DeepEqual(beforeNoConsent, followupStateSnapshot(t, state)) {
			t.Fatal("due row alone granted reminder check")
		}
		// An unrelated addition changes the todo partition digest but not
		// the fixed original record's reviewed digest/identity.
		unrelated := nativeTodoReminderTestAdd(t, s, state, "无关后增的合成待办", nil)
		readAttention(true, true, false)
		if !reflect.DeepEqual(originalRecorded, read(originalPath)) {
			t.Fatal("unrelated addition or attention changed original authorization")
		}
		originalTodos, e := todoScope.All()
		must(e)
		hasID := func(id string) bool {
			for _, r := range originalTodos {
				if r.ID == id {
					return true
				}
			}
			return false
		}
		if !hasID(unselected.ID) || !hasID(unrelated.ID) {
			t.Fatal("unrelated records missing")
		}
		// The locator itself does not run a check. User now separately
		// chooses the original exact revision and authorizes one manual check.
		created, e := s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: selected.MandateID, Revision: selected.Revision, AllowLocalReminder: true})
		if e != nil || created.Status != "checked" || created.State != "created" || created.Phase != "created" || created.Revision != selected.Revision+2 || created.ReminderID != selected.ReminderID || created.RecordID != originalTodo.ID || created.ReminderCreatedAt == nil || !created.ReminderCreatedAt.Equal(midnight) || created.ReminderObservation != "found" {
			t.Fatal("explicit original check failed", created, e)
		}
		assertReminderRows(map[string]*time.Time{created.ReminderID: nil})
		v = readAttention(false, true, false)
		reminderShown := 0
		for _, row := range v.Agenda {
			if row.ID == created.ReminderID {
				reminderShown++
				if row.Title != nativeTodoReminderText(originalTodo.ID) || row.Status != "due" {
					t.Fatal("actual created reminder wrong today row", row)
				}
			}
		}
		if reminderShown != 1 {
			t.Fatal("actual original reminder missing or duplicate", reminderShown)
		}
		settledBytes := read(originalPath)
		review := nativeTodoReminderAckTestPreview(t, s, state, created, time.Now)
		beforeAck := followupStateSnapshot(t, state)
		badAck := nativeTodoReminderAckTestConfirm(review)
		badAck.AllowLocalAcknowledge = false
		if _, e = s.ConfirmNativeTodoReminderAck(ctx, state, badAck); e == nil || !reflect.DeepEqual(beforeAck, followupStateSnapshot(t, state)) {
			t.Fatal("ack preview granted write")
		}
		ack, e := s.ConfirmNativeTodoReminderAck(ctx, state, nativeTodoReminderAckTestConfirm(review))
		if e != nil || ack.Status != "applied" || ack.ClosedAt == nil || ack.MandateID != created.MandateID || ack.ReminderID != created.ReminderID {
			t.Fatal("explicit original reminder acknowledgement missing", ack, e)
		}
		assertReminderRows(map[string]*time.Time{created.ReminderID: ack.ClosedAt})
		for _, row := range readAttention(false, true, false).Agenda {
			if row.ID == created.ReminderID {
				t.Fatal("acknowledged reminder remained current")
			}
		}
		// User's todo itself is still open and unchanged, history source is
		// preserved. By original ID read checks remain separate, not retries.
		if rows, e := todoScope.All(); e != nil || !reflect.DeepEqual(rows, originalTodos) {
			t.Fatal("check/ack changed original todo partition", e)
		}
		time.Sleep(24 * time.Hour)
		readAttention(false, true, false)
		settled := cold(created, "created", "created")
		if !reflect.DeepEqual(settled, created) || !reflect.DeepEqual(settledBytes, read(originalPath)) {
			t.Fatal("next-day read changed original historical settled authorization")
		}
		a, e := s.ReadNativeTodoReminderAckStatus(ctx, state, NativeTodoReminderAckRequest{MandateID: created.MandateID, ReminderID: created.ReminderID})
		if e != nil || a.Status != "closed" || a.TodoID != originalTodo.ID || !reflect.DeepEqual(a.ClosedAt, ack.ClosedAt) {
			t.Fatal("next-day actual cold acknowledgement differs", a, e)
		}
		beforeHist := followupStateSnapshot(t, state)
		for _, auth := range []NativeTodoReminderView{original, expired, paused, revoked, closed, invalid, pending} {
			wh, e := s.ListNativeTodoReminderWaitHistory(ctx, state, auth.MandateID)
			if e != nil || wh.Coverage != "complete" || len(wh.Items) != 0 {
				t.Fatal("local Attention/manual check unexpectedly started wait", wh, e)
			}
		}
		h, e := s.ListNativeTodoReminderHistory(ctx, state)
		if e != nil || h.Coverage != "complete" || len(h.Items) != 7 {
			t.Fatal("original authorized history missing", h, e)
		}
		if !reflect.DeepEqual(beforeHist, followupStateSnapshot(t, state)) || models.Load() != 0 {
			t.Fatal("cold history read mutated state or sent model")
		}
		// A broken actual fixture file is coverage gap only; never invent
		// original locator or change the original pending issue.
		badID := "mandate_999_" + strings.Repeat("g", 22)
		badPath := filepath.Join(root, nativeTodoReminderName(badID))
		must(os.WriteFile(badPath, []byte("SYNTHETIC INVALID DUE AUTHORIZATION"), 0600))
		readAttention(false, true, true)
		must(os.Remove(badPath))
		readAttention(false, true, false)
		assertReminderRows(map[string]*time.Time{created.ReminderID: ack.ClosedAt})
		t.Logf("actual virtual cross-day before/equal/strict due -> exact manual locator -> explicit one Check + one Ack -> next-day no due row, actual pending check_host retained, paused/revoked/closed/invalidated/expired/unrelated excluded; original7 auth histories, no wait/model, original todo partition unchanged; selected original id=%s", original.MandateID)
	})
}
