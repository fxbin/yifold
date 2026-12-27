// [INPUT]: 真实原本机提醒已创建、同文普通提醒、原 pending 已写未结算提醒。
// [OUTPUT]: 跨虚拟日重开独立 Service 后原提醒精确双编号定位、另行用户已阅。
// [POS]: 不从展示文案猜授权，不改变提醒原正文；无模型、等候或自动执行。
package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestNativeAttentionCreatedReminderColdAckLifecycle(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, home)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		var models atomic.Int32
		makeService := func() Service {
			return Service{NewProvider: func(config.Config) (ports.Provider, error) {
				models.Add(1)
				return nil, errors.New("reminder navigation and acknowledgement must not construct model")
			}}
		}
		s := makeService()
		must := func(e error) {
			t.Helper()
			if e != nil {
				t.Fatal(e)
			}
		}
		raw := func(path string) []byte { t.Helper(); b, e := os.ReadFile(path); must(e); return b }
		due := time.Now().UTC().Add(2 * time.Minute)
		originalTodo := nativeTodoReminderTestAdd(t, s, state, "合成原选中待办：核对旧书义卖", &due)
		pendingTodo := nativeTodoReminderTestAdd(t, s, state, "合成后需独立对账的待办", &due)
		otherTodo := nativeTodoReminderTestAdd(t, s, state, "始终独立的合成待办", nil)
		register := func(todo NativeTodoItem) NativeTodoReminderView {
			t.Helper()
			p := nativeTodoReminderTestPreview(t, s, state, todo.ID, time.Now)
			a, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
			if e != nil || a.Status != "checked" || a.State != "armed" || a.Phase != "waiting" || a.RecordID != todo.ID || a.Revision != 1 || a.ReminderID != p.ReminderID || a.MandateID != p.MandateID {
				t.Fatal("actual exact original authorization missing", a, e)
			}
			return a
		}
		selected, pendingOriginal := register(originalTodo), register(pendingTodo)
		todos := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
		reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
		time.Sleep(time.Until(due) + time.Nanosecond)
		// User explicitly executes precisely one local Check for original grant.
		created, e := s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: selected.MandateID, Revision: selected.Revision, AllowLocalReminder: true})
		if e != nil || created.Status != "checked" || created.State != "created" || created.ReminderObservation != "found" || created.Revision != selected.Revision+2 || created.MandateID != selected.MandateID || created.ReminderID != selected.ReminderID || created.RecordID != originalTodo.ID || created.ReminderCreatedAt == nil || !created.ReminderCreatedAt.Equal(time.Now()) {
			t.Fatal("actual original reminder creation failed", created, e)
		}
		// A separate actual ordinary reminder with the very same text and due
		// instant cannot gain original authorization by parsing text.
		text := nativeTodoReminderText(originalTodo.ID)
		decoy, e := reminders.Add(PersonalEntry{Text: text, At: created.ReminderCreatedAt}, 0)
		must(e)
		if decoy.ID == created.ReminderID || decoy.At == nil || !decoy.At.Equal(*created.ReminderCreatedAt) || decoy.Text != text {
			t.Fatal("ordinary exact-text decoy fixture failed")
		}
		// A second real original check persists a pending checkpoint then its
		// actual reminder, but injected clock regression stops before final
		// created settlement. This is a fault seam, not a second successful
		// check or a manufactured pending receipt. Existing child-exit tests
		// independently prove physical restart.
		sawWrittenPending := false
		clock := func() time.Time {
			c, found, err := readNativeTodoReminder(ctx, state, pendingOriginal.MandateID)
			if err == nil && found && c.State == "pending" && !sawWrittenPending {
				rr, err := reminders.All()
				must(err)
				for _, r := range rr {
					if r.ID == c.ReminderID {
						sawWrittenPending = true
						return c.UpdatedAt.Add(-time.Nanosecond)
					}
				}
			}
			return time.Now()
		}
		pending, e := s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: pendingOriginal.MandateID, Revision: pendingOriginal.Revision, AllowLocalReminder: true}, clock)
		if e != nil || !sawWrittenPending || pending.Status != "unconfirmed" || pending.State != "pending" || pending.Phase != "pending" || pending.ReminderObservation != "found" || pending.ReminderID != pendingOriginal.ReminderID || pending.ReminderCreatedAt == nil {
			t.Fatal("real pending-found fixture missing", pending, e)
		}
		priorReminders, e := reminders.All()
		must(e)
		priorTodos, e := todos.All()
		must(e)
		if len(priorReminders) != 3 || len(priorTodos) != 3 {
			t.Fatal("unexpected actual fixture record counts")
		}
		root, e := assistantRoot(state)
		must(e)
		originalGrantPath := filepath.Join(root, nativeTodoReminderName(created.MandateID))
		pendingGrantPath := filepath.Join(root, nativeTodoReminderName(pending.MandateID))
		originalGrantBytes, pendingGrantBytes := raw(originalGrantPath), raw(pendingGrantPath)
		// Cold Service starts from original persisted fixture, not saved UI
		// state. The actual authorization expiry must not hide created/open
		// reminder, and next-day read must not infer a new Check or run.
		time.Sleep(24 * time.Hour)
		if !time.Now().After(*created.Until) {
			t.Fatal("original created reminder should outlive its former finite create window")
		}
		cold := makeService()
		attention := func(wantOriginal bool) (AttentionReminderLocator, AttentionView) {
			t.Helper()
			before := followupStateSnapshot(t, state)
			v, e := cold.Attention(ctx, state)
			if e != nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models.Load() != 0 {
				t.Fatal("created locator read changed real state", e)
			}
			counts := map[string]int{}
			locators := 0
			var pair AttentionReminderLocator
			for _, row := range v.Agenda {
				counts[row.ID]++
				if row.ReminderLocator != nil {
					locators++
					if !wantOriginal || row.ID != created.ReminderID || row.ReminderLocator.MandateID != created.MandateID || row.ReminderLocator.ReminderID != created.ReminderID {
						t.Fatal("false or nonexact created reminder locator", row)
					}
					pair = *row.ReminderLocator
					body, e := json.Marshal(row)
					must(e)
					var obj map[string]json.RawMessage
					must(json.Unmarshal(body, &obj))
					var loc map[string]string
					must(json.Unmarshal(obj["reminder_locator"], &loc))
					if len(loc) != 2 || loc["mandate_id"] != created.MandateID || loc["reminder_id"] != created.ReminderID {
						t.Fatal("locator does not have exact two-field wire shape", loc)
					}
				} else {
					body, e := json.Marshal(row)
					must(e)
					var obj map[string]json.RawMessage
					must(json.Unmarshal(body, &obj))
					if _, exists := obj["reminder_locator"]; exists {
						t.Fatal("ordinary or pending row carries locator field")
					}
				}
				expectedTitle := ""
				var at *time.Time
				switch row.ID {
				case created.ReminderID:
					expectedTitle, at = text, created.ReminderCreatedAt
				case decoy.ID:
					expectedTitle, at = decoy.Text, decoy.At
				case pending.ReminderID:
					expectedTitle, at = nativeTodoReminderText(pendingTodo.ID), pending.ReminderCreatedAt
				}
				if expectedTitle != "" {
					if at == nil || row.Title != expectedTitle || row.Detail != "提醒 · "+at.Local().Format("01/02 15:04") || row.Status != "due" || row.ReviewRevision != 0 || row.Priority != "" {
						t.Fatal("old actual Agenda display fields changed", row)
					}
				}
			}
			wantCount := 0
			if wantOriginal {
				wantCount = 1
			}
			if counts[decoy.ID] != 1 || counts[pending.ReminderID] != 1 || counts[created.ReminderID] != wantCount || locators != wantCount {
				t.Fatal("current actual agenda rows/locator counts differ", counts, locators)
			}
			pendingIssues := 0
			for _, row := range v.Issues {
				if row.ReminderLocator != nil {
					t.Fatal("non-Agenda row acquired created locator")
				}
				if row.ID == "native-todo-reminder-"+pending.MandateID {
					pendingIssues++
					if row.Status != "check_host" {
						t.Fatal("pending not a known created reminder", row)
					}
				}
			}
			for _, row := range append(v.Mandates, v.Opportunities...) {
				if row.ReminderLocator != nil {
					t.Fatal("unrelated row acquired created locator")
				}
			}
			if pendingIssues != 1 {
				t.Fatal("actual pending issue lost", pendingIssues)
			}
			if !reflect.DeepEqual(originalGrantBytes, raw(originalGrantPath)) || !reflect.DeepEqual(pendingGrantBytes, raw(pendingGrantPath)) {
				t.Fatal("read-only locator rewrote original history")
			}
			return pair, v
		}
		pair, _ := attention(true)
		if rr, e := reminders.All(); e != nil || !reflect.DeepEqual(rr, priorReminders) {
			t.Fatal("cold nextday changed original raw records", e)
		}
		// Independently, user completes original task from the normal list;
		// created/open reminder remains independently acknowledged only when
		// user chooses it and no reconstructed title is introduced.
		list, e := cold.ListNativePersonalTodos(ctx, state)
		must(e)
		completeReq := NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: originalTodo.ID}
		completePreview, e := cold.PreviewNativeTodoComplete(ctx, state, completeReq)
		if e != nil || completePreview.Status != "reviewable" || completePreview.ReviewedAt == nil || completePreview.ValidUntil == nil {
			t.Fatal("actual independent original todo complete preview", completePreview, e)
		}
		completed, e := cold.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: completeReq, ReviewedAt: *completePreview.ReviewedAt, ValidUntil: *completePreview.ValidUntil, ReviewDigest: completePreview.ReviewDigest})
		if e != nil || completed.Status != "applied" || completed.Record == nil || completed.Record.ID != originalTodo.ID || completed.Record.ClosedAt == nil {
			t.Fatal("actual original todo complete failed", completed, e)
		}
		actualTodos, e := todos.All()
		must(e)
		if len(actualTodos) != len(priorTodos) {
			t.Fatal("completion removed original or unrelated todo")
		}
		for i, prior := range priorTodos {
			expected := prior
			if prior.ID == originalTodo.ID {
				v := completed.Record.ClosedAt.UTC()
				expected.Closed = &v
			}
			if !reflect.DeepEqual(expected, actualTodos[i]) {
				t.Fatal("independent todo completion changed unrelated/raw record", prior.ID)
			}
		}
		originalFound, unrelatedFound := false, false
		for _, row := range actualTodos {
			if row.ID == originalTodo.ID {
				originalFound = row.Text == originalTodo.Text && row.Closed != nil
			}
			if row.ID == otherTodo.ID {
				unrelatedFound = row.Text == otherTodo.Text && row.Closed == nil
			}
		}
		if !originalFound || !unrelatedFound {
			t.Fatal("fixture original and unrelated todo identities wrong")
		}
		samePair, _ := attention(true)
		if samePair != pair {
			t.Fatal("exact created locator must persist independent todo completion")
		}
		// By-ID cold opens original authorization using pair from actual row,
		// then a separate cold in the already-proven native Ack contract.
		beforeCold := followupStateSnapshot(t, state)
		selectedCold, e := cold.ReadNativeTodoReminderStatus(ctx, state, pair.MandateID)
		if e != nil || !reflect.DeepEqual(selectedCold, created) || selectedCold.ReminderID != pair.ReminderID {
			t.Fatal("actual original by-ID cold mismatch", selectedCold, e)
		}
		q := NativeTodoReminderAckRequest{MandateID: pair.MandateID, ReminderID: pair.ReminderID}
		open, e := cold.ReadNativeTodoReminderAckStatus(ctx, state, q)
		if e != nil || open.Status != "open" || open.TodoID != originalTodo.ID || open.CreatedAt == nil || !open.CreatedAt.Equal(*created.ReminderCreatedAt) || open.BaseDigest == "" {
			t.Fatal("exact original manual Ack cold missing", open, e)
		}
		otherPair := NativeTodoReminderAckRequest{MandateID: pair.MandateID, ReminderID: decoy.ID}
		rejected, e := cold.ReadNativeTodoReminderAckStatus(ctx, state, otherPair)
		if e == nil && (rejected.Status == "open" || rejected.Status == "closed") {
			t.Fatal("ordinary same-text false Ack proof", rejected)
		}
		pendingPair := NativeTodoReminderAckRequest{MandateID: pending.MandateID, ReminderID: pending.ReminderID}
		rejected, e = cold.ReadNativeTodoReminderAckStatus(ctx, state, pendingPair)
		if e == nil && (rejected.Status == "open" || rejected.Status == "closed") {
			t.Fatal("actual pending-found false Ack proof", rejected)
		}
		if !reflect.DeepEqual(beforeCold, followupStateSnapshot(t, state)) || models.Load() != 0 {
			t.Fatal("cold pair read created or acknowledged reminder")
		}
		// User explicitly previews and confirms exact original pair only.
		request := NativeTodoReminderAckPreviewRequest{NativeTodoReminderAckRequest: q, BaseDigest: open.BaseDigest}
		review, e := cold.PreviewNativeTodoReminderAck(ctx, state, request)
		if e != nil || review.Status != "reviewable" || review.ReviewedAt == nil || review.ValidUntil == nil || review.ReviewDigest == "" || !reflect.DeepEqual(review.View, open) {
			t.Fatal("actual Ack preview mismatch", review, e)
		}
		beforeAck := followupStateSnapshot(t, state)
		bad := nativeTodoReminderAckTestConfirm(review)
		bad.AllowLocalAcknowledge = false
		if _, e = cold.ConfirmNativeTodoReminderAck(ctx, state, bad); e == nil || !reflect.DeepEqual(beforeAck, followupStateSnapshot(t, state)) {
			t.Fatal("locator or preview alone granted Ack")
		}
		receipt, e := cold.ConfirmNativeTodoReminderAck(ctx, state, nativeTodoReminderAckTestConfirm(review))
		if e != nil || receipt.Status != "applied" || receipt.MandateID != pair.MandateID || receipt.ReminderID != pair.ReminderID || receipt.ClosedAt == nil {
			t.Fatal("explicit original Ack failed", receipt, e)
		}
		afterAck := followupStateSnapshot(t, state)
		dir, seed, e := reminders.locate()
		must(e)
		reminderFile := filepath.Join(dir, seed.name())
		if beforeAck[reminderFile] == afterAck[reminderFile] {
			t.Fatal("actual reminder partition was not updated")
		}
		delete(beforeAck, reminderFile)
		delete(afterAck, reminderFile)
		if !reflect.DeepEqual(beforeAck, afterAck) {
			t.Fatal("Ack modified more than original reminder partition")
		}
		rr, e := reminders.All()
		must(e)
		if len(rr) != len(priorReminders) {
			t.Fatal("actual Ack removed history")
		}
		for i, prior := range priorReminders {
			expected := prior
			if prior.ID == created.ReminderID {
				v := receipt.ClosedAt.UTC()
				expected.Closed = &v
			}
			if !reflect.DeepEqual(expected, rr[i]) {
				t.Fatal("actual Ack modified original body/time or other reminder", prior.ID)
			}
		}
		if tds, e := todos.All(); e != nil || !reflect.DeepEqual(tds, actualTodos) {
			t.Fatal("Ack altered actual original/unrelated todo records", e)
		}
		attention(false)
		time.Sleep(24 * time.Hour)
		cold = makeService()
		attention(false)
		beforeHistory := followupStateSnapshot(t, state)
		for _, original := range []NativeTodoReminderView{created, pending} {
			v, e := cold.ListNativeTodoReminderWaitHistory(ctx, state, original.MandateID)
			if e != nil || v.Coverage != "complete" || len(v.Items) != 0 {
				t.Fatal("history navigation created a wait", v, e)
			}
		}
		history, e := cold.ListNativeTodoReminderHistory(ctx, state)
		if e != nil || history.Coverage != "complete" || len(history.Items) != 2 {
			t.Fatal("original authorization history missing", history, e)
		}
		closeView, e := cold.ReadNativeTodoReminderAckStatus(ctx, state, q)
		if e != nil || closeView.Status != "closed" || !reflect.DeepEqual(closeView.ClosedAt, receipt.ClosedAt) {
			t.Fatal("cold exactly acknowledged reminder history missing", closeView, e)
		}
		if !reflect.DeepEqual(beforeHistory, followupStateSnapshot(t, state)) || models.Load() != 0 {
			t.Fatal("read-history caused model or write")
		}
		t.Logf("actual created-open locator across next-day cold Service, independent identical text+time ordinary reminder and actual pending-found generic excluded, original todo independently closed, explicit pair Cold+Ack only changes original ClosedAt, nextday no locator; both auth histories/decoy/pending raw bytes unchanged, zero wait/model")
	})
}
