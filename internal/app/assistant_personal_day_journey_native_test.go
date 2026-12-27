package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// Synthetic non-software journey, using one state across the production
// assistant App and storage surfaces. The initiating process has a coherent
// virtual wall clock; the second is a real fresh OS process, only observing
// durable original identities at a stated logical time, never waking a wait.
const nativePersonalDayJourneyChildEnv = "YIFOLD_NATIVE_PERSONAL_DAY_JOURNEY_COLD"
const nativePersonalDayJourneyRoleMemory = "合成对照：另角色只记录阅读偏好"

type nativePersonalDayJourneyEvidence struct {
	State                                                                                                                                          string
	CalendarID, AdjacentID, FutureCalendarID, TodoID, FutureTodoID, MandateID, ReminderID, WaitID, OtherRoleMemoryID                               string
	CalendarStart, CalendarEnd, AdjacentStart, AdjacentEnd, FutureStart, FutureEnd, TodoDue, FutureTodoDue, ReminderAt, AckAt, CompleteAt, QuietAt time.Time
	Wait                                                                                                                                           NativeTodoReminderWaitView
}

func nativePersonalDayJourneyOnlyChanged(t *testing.T, before, after map[string]string, wanted ...string) {
	t.Helper()
	changed := []string{}
	for k, v := range before {
		if v2, ok := after[k]; !ok || v2 != v {
			changed = append(changed, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	want := slices.Clone(wanted)
	slices.Sort(want)
	if !slices.Equal(changed, want) {
		t.Fatalf("stage changed unexpected entries: got=%v want=%v", changed, want)
	}
}
func nativePersonalDayJourneyNoWrite(t *testing.T, state string, before map[string]string) {
	t.Helper()
	if after := todoReminderHistoryAcceptanceTree(t, state); !reflect.DeepEqual(before, after) {
		t.Fatal("read/preview changed state")
	}
}
func nativePersonalDayJourneyBrief(t *testing.T, s Service, state string, at time.Time, expected map[string]string, coverage map[contract.AgentCapability]string, wantStatus string) AssistantBrief {
	t.Helper()
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.briefAt(t.Context(), BriefScope{StateDir: state, Sources: []contract.AgentCapability{contract.CapabilityCalendar, contract.CapabilityReminder, contract.CapabilityTodo}}, d, at)
	if e != nil {
		t.Fatal(e)
	}
	rows := make(map[string]string)
	for _, row := range b.Items {
		if _, duplicate := rows[row.ID]; duplicate {
			t.Fatal("duplicate agenda identity", row.ID)
		}
		if len(row.Conflicts) != 0 {
			t.Fatal("adjacent controls falsely conflict", row.ID, row.Conflicts)
		}
		rows[row.ID] = row.Status
	}
	gotCoverage := make(map[contract.AgentCapability]string)
	for _, c := range b.Coverage {
		gotCoverage[c.Category] = c.Status
	}
	if b.Status != wantStatus || !reflect.DeepEqual(rows, expected) || !reflect.DeepEqual(gotCoverage, coverage) || b.Goal != nil {
		t.Fatalf("brief at=%s status=%s items=%v coverage=%v want=%s/%v/%v", at, b.Status, rows, gotCoverage, wantStatus, expected, coverage)
	}
	if wantStatus == personal.Clear && (b.FocusID != "" || b.NextAction != "") {
		t.Fatal("quiet brief invents next action", b.FocusID, b.NextAction)
	}
	return b
}
func nativePersonalDayJourneyCoverage(calendar, todo, reminder string) map[contract.AgentCapability]string {
	return map[contract.AgentCapability]string{contract.CapabilityCalendar: calendar, contract.CapabilityTodo: todo, contract.CapabilityReminder: reminder}
}
func nativePersonalDayJourneyCalendar(t *testing.T, s Service, state, text string, from, until time.Time) NativeCalendarAddConfirmRequest {
	t.Helper()
	list, e := s.ListNativePersonalCalendar(t.Context(), state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: text, StartAt: from.Format(time.RFC3339Nano), EndAt: until.Format(time.RFC3339Nano)}
	before := todoReminderHistoryAcceptanceTree(t, state)
	p, e := s.PreviewNativeCalendarAdd(t.Context(), state, q)
	if e != nil || p.Status != "reviewable" || p.RecordID == "" || p.CreatedAt == nil || p.ValidUntil == nil || p.Candidate == nil || len(p.Candidate.Conflicts) != 0 {
		t.Fatal(p, e)
	}
	nativePersonalDayJourneyNoWrite(t, state, before)
	confirm := NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}
	got, e := s.ConfirmNativeCalendarAdd(t.Context(), state, confirm)
	if e != nil || got.Status != "applied" || got.Record == nil || got.Record.ID != p.RecordID || !got.Record.StartAt.Equal(from) || !got.Record.EndAt.Equal(until) || got.Record.State != "open" {
		t.Fatal(got, e)
	}
	return confirm
}
func nativePersonalDayJourneyTodo(t *testing.T, s Service, state, text string, due time.Time) NativeTodoAddConfirmRequest {
	t.Helper()
	list, e := s.ListNativePersonalTodos(t.Context(), state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeTodoAddRequest{BaseDigest: list.BaseDigest, Text: text, DueAt: &due}
	before := todoReminderHistoryAcceptanceTree(t, state)
	p, e := s.PreviewNativeTodoAdd(t.Context(), state, q)
	if e != nil || p.Status != "reviewable" || p.RecordID == "" || p.CreatedAt == nil || p.ValidUntil == nil {
		t.Fatal(p, e)
	}
	nativePersonalDayJourneyNoWrite(t, state, before)
	confirm := NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest}
	got, e := s.ConfirmNativeTodoAdd(t.Context(), state, confirm)
	if e != nil || got.Status != "applied" || got.Record == nil || got.Record.ID != p.RecordID || got.Record.DueAt == nil || !got.Record.DueAt.Equal(due) {
		t.Fatal(got, e)
	}
	return confirm
}

// Independent cold verification against the exact captured IDs and times:
// status DTOs, raw authorized checkpoint/grant/intent/final, and real
// partitions all agree. The observing clock is explicit and no check/host
// start is invoked here.
func nativePersonalDayJourneyCold(t *testing.T, x nativePersonalDayJourneyEvidence) {
	t.Helper()
	ctx := t.Context()
	modelBuilds := 0
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) { modelBuilds++; return nil, ErrTaskConflict }}
	before := todoReminderHistoryAcceptanceTree(t, x.State)
	for _, v := range []struct {
		id         string
		start, end time.Time
	}{{x.CalendarID, x.CalendarStart, x.CalendarEnd}, {x.AdjacentID, x.AdjacentStart, x.AdjacentEnd}, {x.FutureCalendarID, x.FutureStart, x.FutureEnd}} {
		c, e := s.ReadNativePersonalCalendarStatus(ctx, x.State, v.id)
		if e != nil || c.Status != "found" || c.Record == nil || c.Record.ID != v.id || c.Record.State != "open" || c.Record.CancelledAt != nil ||
			!c.Record.StartAt.Equal(v.start) || !c.Record.EndAt.Equal(v.end) || len(c.Record.Conflicts) != 0 {
			t.Fatal("calendar cold original identity", c, e)
		}
	}
	completed, e := s.ReadNativePersonalTodoStatus(ctx, x.State, x.TodoID)
	if e != nil || completed.Status != "found" || completed.Record == nil || completed.Record.State != "closed" || completed.Record.ClosedAt == nil || !completed.Record.ClosedAt.Equal(x.CompleteAt) ||
		completed.Record.DueAt == nil || !completed.Record.DueAt.Equal(x.TodoDue) {
		t.Fatal("todo cold original identity", completed, e)
	}
	future, e := s.ReadNativePersonalTodoStatus(ctx, x.State, x.FutureTodoID)
	if e != nil || future.Status != "found" || future.Record == nil || future.Record.State != "open" || future.Record.DueAt == nil || !future.Record.DueAt.Equal(x.FutureTodoDue) {
		t.Fatal(future, e)
	}
	c, found, e := readNativeTodoReminder(ctx, x.State, x.MandateID)
	if e != nil || !found || c.State != "created" || c.Revision != 3 || c.RecordID != x.TodoID || c.ReminderID != x.ReminderID || c.ReminderCreatedAt == nil || !c.ReminderCreatedAt.Equal(x.ReminderAt) || !c.DueAt.Equal(x.TodoDue) {
		t.Fatal("mandate cold original identity", c, found, e)
	}
	ack, e := s.ReadNativeTodoReminderAckStatus(ctx, x.State, NativeTodoReminderAckRequest{MandateID: x.MandateID, ReminderID: x.ReminderID})
	if e != nil || ack.Status != "closed" || ack.ClosedAt == nil || !ack.ClosedAt.Equal(x.AckAt) || ack.TodoID != x.TodoID {
		t.Fatal("ack cold original identity", ack, e)
	}
	wait, e := s.ReadNativeTodoReminderWaitStatus(ctx, x.State, x.WaitID)
	if e != nil || !reflect.DeepEqual(wait, x.Wait) {
		t.Fatal("original wait terminal history changed", wait, e)
	}
	grant, intent, final, found, e := readNativeTodoReminderWait(ctx, x.State, x.WaitID)
	if e != nil || !found || intent == nil || final == nil || grant.MandateID != x.MandateID || grant.Revision != 1 || grant.RecordID != x.TodoID || grant.ReminderID != x.ReminderID || intent.WaitID != x.WaitID || intent.Revision != 1 ||
		!intent.At.Equal(x.ReminderAt) || !final.CheckAttempted || final.Reason != "created" || final.Result == nil || final.Result.Revision != 3 || final.Result.ReminderID != x.ReminderID {
		t.Fatal("typed wait receipt identity", grant, intent, final, found, e)
	}
	history, e := s.ListNativeTodoReminderHistory(ctx, x.State)
	if e != nil || history.Coverage != "complete" || len(history.Gaps) != 0 || len(history.Items) != 1 || history.Items[0].MandateID != x.MandateID || history.Items[0].RecordID != x.TodoID || history.Items[0].ReminderID != x.ReminderID {
		t.Fatal(history, e)
	}
	waits, e := s.ListNativeTodoReminderWaitHistory(ctx, x.State, x.MandateID)
	if e != nil || waits.Coverage != "complete" || len(waits.Gaps) != 0 || len(waits.Items) != 1 || waits.Items[0].WaitID != x.WaitID || waits.Items[0].Revision != 1 {
		t.Fatal(waits, e)
	}
	// Read the actual old-compatible partition records, not just DTOs.
	cal := nativeTodoReminderTestScope(t, x.State, contract.CapabilityCalendar)
	todo := nativeTodoReminderTestScope(t, x.State, contract.CapabilityTodo)
	rem := nativeTodoReminderTestScope(t, x.State, contract.CapabilityReminder)
	cr, e := cal.All()
	if e != nil || len(cr) != 3 {
		t.Fatal(cr, e)
	}
	tr, e := todo.All()
	if e != nil || len(tr) != 2 {
		t.Fatal(tr, e)
	}
	rr, e := rem.All()
	if e != nil || len(rr) != 1 || rr[0].ID != x.ReminderID || rr[0].Text != nativeTodoReminderText(x.TodoID) || rr[0].Closed == nil || !rr[0].Closed.Equal(x.AckAt) || !rr[0].Created.Equal(x.ReminderAt) {
		t.Fatal(rr, e)
	}
	explorer, e := nativePersonalChatRole("explorer")
	if e != nil {
		t.Fatal(e)
	}
	roleRecords, e := (PersonalScope{StateDir: x.State, Agent: explorer, Category: contract.CapabilityMemory}).All()
	if e != nil || len(roleRecords) != 1 || roleRecords[0].ID != x.OtherRoleMemoryID || roleRecords[0].Text != nativePersonalDayJourneyRoleMemory {
		t.Fatal("other role contaminated", roleRecords, e)
	}
	n := 0
	path, e := assistantRoot(x.State)
	if e != nil {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, f := range entries {
		if strings.HasPrefix(f.Name(), "native-todo-reminder-wait-check-") {
			n++
			if f.Name() != nativeTodoReminderWaitCheckName(x.MandateID, 1) {
				t.Fatal("unexpected check slot", f.Name())
			}
		}
	}
	if n != 1 {
		t.Fatal("not exactly one durable check intent", n)
	}
	quiet := nativePersonalDayJourneyBrief(t, s, x.State, x.QuietAt, map[string]string{}, nativePersonalDayJourneyCoverage(personal.Checked, personal.Checked, personal.Checked), personal.Clear)
	later := nativePersonalDayJourneyBrief(t, s, x.State, x.QuietAt.Add(time.Hour), map[string]string{}, nativePersonalDayJourneyCoverage(personal.Checked, personal.Checked, personal.Checked), personal.Clear)
	if quiet.Digest != later.Digest || modelBuilds != 0 {
		t.Fatal("unstable quiet observations or model construction", modelBuilds)
	}
	nativePersonalDayJourneyNoWrite(t, x.State, before)
	t.Log("cold-process evidence: original calendar=3 todo=2 reminder=1 mandate=1 wait=1 intent=1; clear=2; model constructions=0; tree unchanged")
}
func TestNativePersonalDayJourneyNative(t *testing.T) {
	if raw := os.Getenv(nativePersonalDayJourneyChildEnv); raw != "" {
		var x nativePersonalDayJourneyEvidence
		if e := json.Unmarshal([]byte(raw), &x); e != nil {
			t.Fatal(e)
		}
		nativePersonalDayJourneyCold(t, x)
		return
	}
	x := nativePersonalDayJourneyEvidence{State: t.TempDir()}
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		modelBuilds := 0
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) { modelBuilds++; return nil, ErrTaskConflict }}
		zone := time.FixedZone("synthetic UTC+08", 8*60*60)
		n := time.Now().In(zone)
		midnight := time.Date(n.Year(), n.Month(), n.Day()+1, 0, 0, 0, 0, zone)
		time.Sleep(midnight.Add(-2 * time.Minute).Sub(time.Now()))
		now := func() time.Time { return time.Now().In(zone) }
		noRows := map[string]string{}
		before := todoReminderHistoryAcceptanceTree(t, x.State)
		nativePersonalDayJourneyBrief(t, s, x.State, now(), noRows, nativePersonalDayJourneyCoverage(personal.Missing, personal.Missing, personal.Missing), personal.Unknown)
		nativePersonalDayJourneyNoWrite(t, x.State, before)

		// Fictional "社区旧书义卖筹备": plan work locally; adjacent and
		// future events are negative controls, never a real external event.
		x.CalendarStart, x.CalendarEnd = midnight.Add(-time.Minute), midnight.Add(time.Minute)
		x.AdjacentStart, x.AdjacentEnd = x.CalendarEnd, midnight.Add(2*time.Minute)
		x.FutureStart, x.FutureEnd = midnight.Add(48*time.Hour), midnight.Add(49*time.Hour)
		x.TodoDue, x.FutureTodoDue = midnight.Add(-time.Nanosecond), midnight.Add(48*time.Hour)
		primary := nativePersonalDayJourneyCalendar(t, s, x.State, "社区旧书义卖筹备：整理书箱", x.CalendarStart, x.CalendarEnd)
		adjacent := nativePersonalDayJourneyCalendar(t, s, x.State, "社区旧书义卖筹备：相邻交接安排", x.AdjacentStart, x.AdjacentEnd)
		future := nativePersonalDayJourneyCalendar(t, s, x.State, "社区旧书义卖筹备：后日资料复盘", x.FutureStart, x.FutureEnd)
		x.CalendarID, x.AdjacentID, x.FutureCalendarID = primary.RecordID, adjacent.RecordID, future.RecordID
		todo := nativePersonalDayJourneyTodo(t, s, x.State, "社区旧书义卖筹备：清点捐赠书册", x.TodoDue)
		futureTodo := nativePersonalDayJourneyTodo(t, s, x.State, "社区旧书义卖筹备：后日整理清单", x.FutureTodoDue)
		x.TodoID, x.FutureTodoID = todo.RecordID, futureTodo.RecordID
		// Another role's explicit synthetic record must not become an agenda
		// commitment. This is a stored control, not an autonomous model act.
		explorer, e := nativePersonalChatRole("explorer")
		if e != nil {
			t.Fatal(e)
		}
		memory, e := (PersonalScope{StateDir: x.State, Agent: explorer, Category: contract.CapabilityMemory}).Add(PersonalEntry{Text: nativePersonalDayJourneyRoleMemory, Kind: "preference"}, time.Hour)
		if e != nil {
			t.Fatal(e)
		}
		x.OtherRoleMemoryID = memory.ID
		calendarList, e := s.ListNativePersonalCalendar(ctx, x.State)
		if e != nil || len(calendarList.Items) != 3 {
			t.Fatal(calendarList, e)
		}
		todoList, e := s.ListNativePersonalTodos(ctx, x.State)
		if e != nil || len(todoList.Items) != 2 {
			t.Fatal(todoList, e)
		}
		expectedDay1 := map[string]string{x.CalendarID: "scheduled", x.TodoID: "today"}
		nativePersonalDayJourneyBrief(t, s, x.State, now(), expectedDay1, nativePersonalDayJourneyCoverage(personal.Checked, personal.Checked, personal.Missing), personal.Unknown)

		// Explicitly delegate one overdue reminder for the original primary
		// todo; neither the adjacent calendar event nor the future todo gets
		// an authorization.
		before = todoReminderHistoryAcceptanceTree(t, x.State)
		rQ := NativeTodoReminderRequest{BaseDigest: todoList.BaseDigest, RecordID: x.TodoID, DurationHours: 2}
		p, e := s.PreviewNativeTodoReminder(ctx, x.State, rQ)
		if e != nil || p.Status != "reviewable" || p.CreatedAt == nil || p.DueAt == nil || p.Until == nil || p.ValidUntil == nil {
			t.Fatal(p, e)
		}
		nativePersonalDayJourneyNoWrite(t, x.State, before)
		rq := nativeTodoReminderTestConfirm(p)
		armed, e := s.ConfirmNativeTodoReminder(ctx, x.State, rq)
		if e != nil || armed.State != "armed" || armed.Revision != 1 || armed.RecordID != x.TodoID || armed.ReminderID != p.ReminderID {
			t.Fatal(armed, e)
		}
		x.MandateID, x.ReminderID = armed.MandateID, armed.ReminderID
		rel := func(name string) string { return filepath.Join("assistant-v1", name) }
		nativePersonalDayJourneyOnlyChanged(t, before, todoReminderHistoryAcceptanceTree(t, x.State), rel(nativeTodoReminderName(x.MandateID)), rel(nativeTodoReminderName(x.MandateID)+".lock"))
		remSeed, e := nativeTodoReminderSeed(x.State)
		if e != nil {
			t.Fatal(e)
		}
		todoSeed, e := nativeTodoSeed(x.State)
		if e != nil {
			t.Fatal(e)
		}
		reminders := nativeTodoReminderTestScope(t, x.State, contract.CapabilityReminder)
		if rr, e := reminders.All(); e != nil || len(rr) != 0 {
			t.Fatal("registration sent reminder", rr, e)
		}

		// Cross midnight by a production timer on the coherent virtual
		// clock. The only durable original check slot must settle exactly
		// one reminder; the cold read DURING the wait is not live-proof.
		time.Sleep(midnight.Add(-250 * time.Millisecond).Sub(time.Now()))
		expectationPreDue := map[string]string{x.CalendarID: "in_progress", x.TodoID: "today"}
		nativePersonalDayJourneyBrief(t, s, x.State, now(), expectationPreDue, nativePersonalDayJourneyCoverage(personal.Checked, personal.Checked, personal.Missing), personal.Unknown)
		before = todoReminderHistoryAcceptanceTree(t, x.State)
		wq := NativeTodoReminderWaitRequest{MandateID: x.MandateID, Revision: armed.Revision, DurationMinutes: 1}
		wp, e := s.PreviewNativeTodoReminderWait(ctx, x.State, wq)
		if e != nil || wp.Status != "reviewable" || wp.CreatedAt == nil || wp.Until == nil || wp.ValidUntil == nil {
			t.Fatal(wp, e)
		}
		nativePersonalDayJourneyNoWrite(t, x.State, before)
		wc := NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: wq, WaitID: wp.WaitID, CreatedAt: *wp.CreatedAt, Until: *wp.Until, ValidUntil: *wp.ValidUntil, ReviewDigest: wp.ReviewDigest, AllowLocalReminder: true}
		x.WaitID = wc.WaitID
		timerCalls := 0
		w, e := s.startNativeTodoReminderWait(ctx, x.State, wc, time.Now, func(ctx context.Context, d time.Duration) error {
			timerCalls++
			if d != 250*time.Millisecond {
				t.Fatal("unexpected virtual timer duration", d)
			}
			cold, e := s.ReadNativeTodoReminderWaitStatus(ctx, x.State, wc.WaitID)
			if e != nil || cold.Status != "unconfirmed" || cold.Result != nil || cold.CheckAttempted != nil {
				t.Fatal("waiting receipt claims live or attempted", cold, e)
			}
			if rr, e := reminders.All(); e != nil || len(rr) != 0 {
				t.Fatal("early reminder", rr, e)
			}
			return waitNativeTodoReminderTimer(ctx, d)
		})
		if e != nil || w.Status != "ended" || w.Reason != "created" || w.CheckAttempted == nil || !*w.CheckAttempted || w.Result == nil || w.Result.Revision != 3 || w.Result.ReminderID != x.ReminderID ||
			w.Result.ReminderCreatedAt == nil || !w.Result.ReminderCreatedAt.Equal(midnight) || timerCalls != 1 {
			t.Fatal(w, e, timerCalls)
		}
		x.Wait, x.ReminderAt = w, *w.Result.ReminderCreatedAt
		nativePersonalDayJourneyOnlyChanged(t, before, todoReminderHistoryAcceptanceTree(t, x.State),
			rel(nativeTodoReminderName(x.MandateID)), rel(remSeed.name()), rel(remSeed.name()+".lock"),
			rel(nativeTodoReminderWaitOwnerName(x.MandateID)), rel(nativeTodoReminderWaitDirectory(x.WaitID)),
			rel(filepath.Join(nativeTodoReminderWaitDirectory(x.WaitID), "start.json")), rel(filepath.Join(nativeTodoReminderWaitDirectory(x.WaitID), "final.json")),
			rel(nativeTodoReminderWaitCheckName(x.MandateID, armed.Revision)))
		checked := nativePersonalDayJourneyCoverage(personal.Checked, personal.Checked, personal.Checked)
		expectedDue := map[string]string{x.CalendarID: "in_progress", x.AdjacentID: "scheduled", x.TodoID: "overdue", x.ReminderID: "due"}
		b := nativePersonalDayJourneyBrief(t, s, x.State, now(), expectedDue, checked, personal.Attention)
		if b.FocusID != x.TodoID {
			t.Fatal("earliest overdue focus differs", b.FocusID)
		}
		startedTree := todoReminderHistoryAcceptanceTree(t, x.State)
		if _, e = s.StartNativeTodoReminderWait(ctx, x.State, wc); e == nil {
			t.Fatal("consumed wait grant replay accepted")
		}
		for _, rev := range []uint64{1, 3} {
			if _, e = s.CheckNativeTodoReminder(ctx, x.State, NativeTodoReminderCheckRequest{MandateID: x.MandateID, Revision: rev, AllowLocalReminder: true}); e == nil {
				t.Fatal("original reminder check replay accepted", rev)
			}
		}
		nativePersonalDayJourneyNoWrite(t, x.State, startedTree)

		// Acknowledgment is its own authorization. Only the reminder changes;
		// the still-overdue todo must not silently be considered completed.
		time.Sleep(time.Second)
		aQ := NativeTodoReminderAckRequest{MandateID: x.MandateID, ReminderID: x.ReminderID}
		a, e := s.ReadNativeTodoReminderAckStatus(ctx, x.State, aQ)
		if e != nil || a.Status != "open" || a.TodoID != x.TodoID {
			t.Fatal(a, e)
		}
		before = todoReminderHistoryAcceptanceTree(t, x.State)
		ap, e := s.PreviewNativeTodoReminderAck(ctx, x.State, NativeTodoReminderAckPreviewRequest{NativeTodoReminderAckRequest: aQ, BaseDigest: a.BaseDigest})
		if e != nil || ap.Status != "reviewable" || ap.ReviewedAt == nil || ap.ValidUntil == nil {
			t.Fatal(ap, e)
		}
		nativePersonalDayJourneyNoWrite(t, x.State, before)
		ac := NativeTodoReminderAckConfirmRequest{NativeTodoReminderAckPreviewRequest: ap.NativeTodoReminderAckPreviewRequest, ReviewedAt: *ap.ReviewedAt, ValidUntil: *ap.ValidUntil, ReviewDigest: ap.ReviewDigest, AllowLocalAcknowledge: true}
		ack, e := s.ConfirmNativeTodoReminderAck(ctx, x.State, ac)
		if e != nil || ack.Status != "applied" || ack.ClosedAt == nil || !ack.ClosedAt.Equal(now()) {
			t.Fatal(ack, e)
		}
		x.AckAt = *ack.ClosedAt
		nativePersonalDayJourneyOnlyChanged(t, before, todoReminderHistoryAcceptanceTree(t, x.State), rel(remSeed.name()))
		nativePersonalDayJourneyBrief(t, s, x.State, now(), map[string]string{x.CalendarID: "in_progress", x.AdjacentID: "scheduled", x.TodoID: "overdue"}, checked, personal.Attention)

		// User explicitly confirms completion, independent of acknowledging
		// the reminder. The calendar is not cancelled and ends naturally.
		time.Sleep(time.Second)
		todoList, e = s.ListNativePersonalTodos(ctx, x.State)
		if e != nil {
			t.Fatal(e)
		}
		tq := NativeTodoCompleteRequest{BaseDigest: todoList.BaseDigest, RecordID: x.TodoID}
		before = todoReminderHistoryAcceptanceTree(t, x.State)
		tp, e := s.PreviewNativeTodoComplete(ctx, x.State, tq)
		if e != nil || tp.Status != "reviewable" || tp.ReviewedAt == nil || tp.ValidUntil == nil {
			t.Fatal(tp, e)
		}
		nativePersonalDayJourneyNoWrite(t, x.State, before)
		tc := NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: tq, ReviewedAt: *tp.ReviewedAt, ValidUntil: *tp.ValidUntil, ReviewDigest: tp.ReviewDigest}
		done, e := s.ConfirmNativeTodoComplete(ctx, x.State, tc)
		if e != nil || done.Status != "applied" || done.Record == nil || done.Record.ClosedAt == nil || done.Record.ID != x.TodoID || !done.Record.ClosedAt.Equal(now()) {
			t.Fatal(done, e)
		}
		x.CompleteAt = *done.Record.ClosedAt
		nativePersonalDayJourneyOnlyChanged(t, before, todoReminderHistoryAcceptanceTree(t, x.State), rel(todoSeed.name()))
		nativePersonalDayJourneyBrief(t, s, x.State, now(), map[string]string{x.CalendarID: "in_progress", x.AdjacentID: "scheduled"}, checked, personal.Attention)
		before = todoReminderHistoryAcceptanceTree(t, x.State)
		if a, e := s.ConfirmNativeTodoReminderAck(ctx, x.State, ac); e == nil && a.Status == "applied" {
			t.Fatal("ack replay applied")
		}
		if d, e := s.ConfirmNativeTodoComplete(ctx, x.State, tc); e == nil && d.Status == "applied" {
			t.Fatal("todo replay applied")
		}
		nativePersonalDayJourneyNoWrite(t, x.State, before)

		// Same local next day, after both adjacent events ended. The future
		// events and other-role preference are still genuinely open/present;
		// quiet is the checked daily scope, not an assertion all life is done.
		time.Sleep(midnight.Add(3 * time.Minute).Sub(time.Now()))
		x.QuietAt = now()
		quiet := nativePersonalDayJourneyBrief(t, s, x.State, x.QuietAt, noRows, checked, personal.Clear)
		time.Sleep(time.Hour)
		again := nativePersonalDayJourneyBrief(t, s, x.State, now(), noRows, checked, personal.Clear)
		if quiet.Digest != again.Digest || modelBuilds != 0 {
			t.Fatal("quiet digest/model", modelBuilds)
		}
		nativePersonalDayJourneyNoWrite(t, x.State, before)
		t.Logf("virtual-clock journey evidence: calendar-add=3 todo-add=2 reminder-register=1 wait-start=1 production-timer=%d acknowledged=1 explicit-complete=1; virtual-midnight=%s; phase item counts 0/2/2/4/3/2/0/0; zero model constructions", timerCalls, midnight.Format(time.RFC3339Nano))
	})
	// Outside the virtual-clock bubble: a genuinely new test process must
	// discover and independently read the very same original IDs and hashes.
	before := todoReminderHistoryAcceptanceTree(t, x.State)
	raw, e := json.Marshal(x)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativePersonalDayJourneyNative$", "-test.v")
	cmd.Env = append(os.Environ(), nativePersonalDayJourneyChildEnv+"="+string(raw))
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("fresh process read failed: %v\n%s", e, out)
	}
	if !strings.Contains(string(out), "cold-process evidence: original calendar=3 todo=2 reminder=1 mandate=1 wait=1 intent=1; clear=2; model constructions=0; tree unchanged") {
		t.Fatalf("missing independent cold evidence: %s", out)
	}
	nativePersonalDayJourneyNoWrite(t, x.State, before)
	t.Log(fmt.Sprintf("real fresh-process cold verified; original IDs=%s/%s/%s/%s/%s; unchanged tree entries=%d", x.CalendarID, x.TodoID, x.MandateID, x.ReminderID, x.WaitID, len(before)))
}
