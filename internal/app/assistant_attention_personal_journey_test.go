package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

func TestAttentionPersonalJourneyCrossDayDate(t *testing.T) {
	state := t.TempDir()
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	local := time.Now().Local()
	start := time.Date(local.Year(), local.Month(), local.Day(), 23, 30, 0, 0, local.Location())
	end := start.Add(time.Hour)
	cal := PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityCalendar}
	r, e := cal.Add(PersonalEntry{Text: "社区旧书义卖筹备：合成跨日核对", At: &start, Until: &end}, 0)
	if e != nil {
		t.Fatal(e)
	}
	before := todoReminderHistoryAcceptanceTree(t, state)
	v, e := (Service{}).Attention(t.Context(), state)
	if e != nil {
		t.Fatal(e)
	}
	seen := 0
	for _, row := range v.Agenda {
		if row.ID == r.ID {
			seen++
			if !strings.Contains(row.Detail, start.Local().Format("01/02 15:04")+" – "+end.Local().Format("01/02 15:04")) {
				t.Errorf("跨日结束日期缺失: %s", row.Detail)
			}
		}
	}
	if seen != 1 {
		t.Fatal("expected one original calendar", seen)
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, state)) {
		t.Fatal("read modified state")
	}
}

func TestAttentionPersonalJourneyOriginalPendingReminder(t *testing.T) {
	r := acceptanceTodoReminderSetup(t)
	a := r.register(t)
	b := todoReminderHistoryAcceptanceRegister(t, r, r.other.ID)
	start := r.due.Add(-250 * time.Millisecond)
	q := todoReminderHistoryAcceptancePreview(t, r.state, a, start)
	todoReminderHistoryAcceptanceCrash(t, r.state, q, start, "after-reminder")
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	s := Service{}
	c, e := s.ReadNativeTodoReminderStatus(t.Context(), r.state, a.MandateID)
	if e != nil || c.State != "pending" || c.Status != "unconfirmed" {
		t.Fatal(c, e)
	}
	v, e := s.Attention(t.Context(), r.state)
	if e != nil {
		t.Fatal(e)
	}
	seen := 0
	for _, row := range v.Issues {
		if row.ID == "native-todo-reminder-"+a.MandateID {
			seen++
			if row.Status != "check_host" || row.ReviewRevision != 0 || !strings.Contains(row.Detail, a.MandateID) {
				t.Errorf("unexpected pending reminder issue: %#v", row)
			}
		}
		if row.ID == "native-todo-reminder-"+b.MandateID {
			t.Fatal("armed other reminder must not create issue")
		}
	}
	if seen != 1 {
		t.Errorf("expected one original pending reminder issue, got %d", seen)
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, r.state)) {
		t.Fatal("attention read changed state")
	}
}

func TestAttentionPersonalJourneyVerifiedCoverageOnly(t *testing.T) {
	r := acceptanceTodoReminderSetup(t)
	a := r.register(t)
	s := Service{}
	at := r.due.Add(time.Nanosecond)
	created, e := s.checkNativeTodoReminder(t.Context(), r.state, NativeTodoReminderCheckRequest{MandateID: a.MandateID, Revision: a.Revision, AllowLocalReminder: true}, func() time.Time { return at })
	if e != nil || created.State != "created" {
		t.Fatal(created, e)
	}
	root, e := assistantRoot(r.state)
	if e != nil {
		t.Fatal(e)
	}
	badID := "mandate_999_" + strings.Repeat("z", 22)
	if e := os.WriteFile(filepath.Join(root, nativeTodoReminderName(badID)), []byte("SYNTHETIC_INVALID_CANDIDATE"), 0600); e != nil {
		t.Fatal(e)
	}
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	v, e := s.Attention(t.Context(), r.state)
	if e != nil {
		t.Fatal(e)
	}
	for _, row := range v.Issues {
		if strings.HasPrefix(row.ID, "native-todo-reminder-") {
			t.Fatal("settled or malformed original should not appear as pending", row)
		}
	}
	found := false
	for _, gap := range v.Gaps {
		if gap == "本机提醒授权暂无法完整核对" {
			found = true
		}
		if strings.Contains(gap, badID) || strings.Contains(gap, "SYNTHETIC_INVALID_CANDIDATE") {
			t.Fatal("unverified metadata leaked", gap)
		}
	}
	if !found {
		t.Fatal("missing coverage warning", v.Gaps)
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, r.state)) {
		t.Fatal("attention read changed state")
	}
}
