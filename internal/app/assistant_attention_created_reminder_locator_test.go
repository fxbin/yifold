package app

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestAttentionCreatedReminderLocatorOptionalWireAndLegacyDecoy(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("可选提醒定位需要已支持平台的严格文件身份核验")
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		models := 0
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			models++
			return nil, errors.New("readonly native reminder locator cannot construct provider")
		}}
		// An empty original local source still uses the existing Agenda shape.
		before := followupStateSnapshot(t, state)
		empty, err := s.Attention(ctx, state)
		if err != nil || empty.Agenda == nil || len(empty.Agenda) != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal(empty, err)
		}
		due := time.Now().UTC().Add(-time.Second)
		todo := nativeTodoReminderTestAdd(t, s, state, "合成原待办与真实已创建提醒定位", &due)
		p := nativeTodoReminderTestPreview(t, s, state, todo.ID, time.Now)
		armed, err := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
		if err != nil || armed.State != "armed" || armed.Phase != "due" {
			t.Fatal(armed, err)
		}
		created, err := s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{
			MandateID: armed.MandateID, Revision: armed.Revision, AllowLocalReminder: true,
		})
		if err != nil || created.Status != "checked" || created.State != "created" || created.ReminderObservation != "found" ||
			created.ReminderID != armed.ReminderID || created.ReminderCreatedAt == nil {
			t.Fatal(created, err)
		}
		// A manual legacy reminder may use the same generated text. Only the
		// exact original durable reminder ID can carry the native locator.
		legacy := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
		other, err := legacy.Add(PersonalEntry{Text: nativeTodoReminderText(todo.ID), At: created.ReminderCreatedAt}, 0)
		if err != nil || other.ID == created.ReminderID {
			t.Fatal(other, err)
		}
		// An independently armed and overdue native authorization still shows
		// its existing B72 locator, not the new created-reminder metadata.
		untouched := nativeTodoReminderTestAdd(t, s, state, "合成另一个到期未检查待办", &due)
		up := nativeTodoReminderTestPreview(t, s, state, untouched.ID, time.Now)
		u, err := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(up))
		if err != nil || u.State != "armed" {
			t.Fatal(u, err)
		}
		before = followupStateSnapshot(t, state)
		v, err := s.Attention(ctx, state)
		if err != nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models != 0 ||
			slices.Contains(v.Gaps, "本机已创建提醒的原授权暂无法完整核对") {
			t.Fatal("new locator is not a read-only observation", v.Gaps, err, models)
		}
		originalSeen, decoySeen := false, false
		for _, row := range v.Agenda {
			switch row.ID {
			case created.ReminderID:
				want := AttentionReminderLocator{MandateID: created.MandateID, ReminderID: created.ReminderID}
				if row.ReminderLocator == nil || *row.ReminderLocator != want ||
					row.Status != "due" || row.Title != other.Text || row.Detail != "提醒 · "+created.ReminderCreatedAt.Local().Format("01/02 15:04") {
					t.Fatal("original Agenda row identity or existing field changed", row, want)
				}
				originalSeen = true
			case other.ID:
				if row.Title != other.Text || row.Status != "due" || row.ReminderLocator != nil {
					t.Fatal("legacy generated-text decoy incorrectly acquired native locator", row)
				}
				decoySeen = true
			default:
				if row.ReminderLocator != nil {
					t.Fatal("non-reminder or unrelated row linked", row)
				}
			}
		}
		if !originalSeen || !decoySeen || len(v.Mandates) != 1 || v.Mandates[0].ID != "native-todo-reminder-"+u.MandateID ||
			v.Mandates[0].Status != "due" || v.Mandates[0].ReminderLocator != nil {
			t.Fatal("missing original created row, decoy, or original due locator", v)
		}
		// The optional object is entirely absent from older/unlinked rows.
		raw, err := json.Marshal(v)
		var wire struct {
			Agenda []map[string]json.RawMessage `json:"agenda"`
		}
		if err != nil || json.Unmarshal(raw, &wire) != nil {
			t.Fatal(err)
		}
		for _, row := range wire.Agenda {
			var id string
			if json.Unmarshal(row["id"], &id) != nil {
				t.Fatal(row)
			}
			metadata, present := row["reminder_locator"]
			if id != created.ReminderID {
				if present {
					t.Fatal("optional key emitted for unlinked row", id, string(metadata))
				}
				continue
			}
			var fields map[string]string
			if !present || json.Unmarshal(metadata, &fields) != nil || len(fields) != 2 ||
				fields["mandate_id"] != created.MandateID || fields["reminder_id"] != created.ReminderID {
				t.Fatal("not exact nested original pair", string(metadata))
			}
		}
		cold, err := s.Attention(ctx, state)
		if err != nil || !reflect.DeepEqual(v, cold) || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models != 0 {
			t.Fatal("cold locator changed bytes or projection", err, models)
		}
	})
}

func TestAttentionCreatedReminderLocatorExactAgendaPosition(t *testing.T) {
	// Pure annotation contract: the backend helper has already proven
	// durable identity. Test defensive rejection of an invalid projection
	// input, not a fabricated successful durable reminder record.
	id := "item_1_" + strings.Repeat("a", 22)
	mandate := "mandate_2_" + strings.Repeat("b", 22)
	now := time.Now().UTC()
	rem := personal.Commitment{Record: PersonalRecord{ID: id, Category: contract.CapabilityReminder,
		Entry: PersonalEntry{Text: "SYNTHETIC_REMINDER_ROW", At: &now}, Created: now}, Status: "due"}
	todo := personal.Commitment{Record: rem.Record, Status: "today"}
	todo.ID, todo.Category, todo.Text = "item_4_"+strings.Repeat("d", 22), contract.CapabilityTodo, "SYNTHETIC_UNRELATED_TODO"
	view := func() AttentionView {
		return AttentionView{Agenda: []AttentionItem{
			{ID: todo.ID, Title: todo.Text, Status: todo.Status},
			{ID: rem.ID, Title: rem.Text, Status: rem.Status},
		}}
	}
	items := []personal.Commitment{todo, rem}
	links := map[string]AttentionReminderLocator{id: {MandateID: mandate, ReminderID: id}}
	v := view()
	if attentionApplyCreatedReminderLocators(&v, items, links) || v.Agenda[0].ReminderLocator != nil ||
		v.Agenda[1].ReminderLocator == nil || *v.Agenda[1].ReminderLocator != links[id] {
		t.Fatal("linked wrong Agenda position/category", v.Agenda)
	}
	v = view()
	bad := map[string]AttentionReminderLocator{id: {MandateID: mandate, ReminderID: "item_3_" + strings.Repeat("c", 22)}}
	if !attentionApplyCreatedReminderLocators(&v, items, bad) || v.Agenda[0].ReminderLocator != nil || v.Agenda[1].ReminderLocator != nil {
		t.Fatal("cross-ID locator accepted", v.Agenda)
	}
	v = view()
	v.Agenda[0], v.Agenda[1] = v.Agenda[1], v.Agenda[0]
	if !attentionApplyCreatedReminderLocators(&v, items, links) || v.Agenda[0].ReminderLocator != nil || v.Agenda[1].ReminderLocator != nil {
		t.Fatal("stale switched Agenda position accepted", v.Agenda)
	}
	v = view()
	duplicateTodo := todo
	duplicateTodo.ID = rem.ID
	v.Agenda[0].ID = rem.ID
	if !attentionApplyCreatedReminderLocators(&v, []personal.Commitment{duplicateTodo, rem}, links) ||
		v.Agenda[0].ReminderLocator != nil || v.Agenda[1].ReminderLocator != nil {
		t.Fatal("ambiguous duplicate across Agenda categories accepted", v.Agenda)
	}
	v = view()
	v.Agenda[0] = v.Agenda[1]
	if !attentionApplyCreatedReminderLocators(&v, []personal.Commitment{rem, rem}, links) ||
		v.Agenda[0].ReminderLocator != nil || v.Agenda[1].ReminderLocator != nil {
		t.Fatal("ambiguous duplicate same original reminder accepted", v.Agenda)
	}
}
