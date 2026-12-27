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

// One real fixed organizer calendar partition in a temporary state, with
// other local categories present to verify that they are never changed.
type acceptanceNativeCalendar struct {
	state                                    string
	cal, todo, reminder, memory              PersonalScope
	todoRecord, reminderRecord, memoryRecord PersonalRecord
}

func acceptanceNativeCalendarSetup(t *testing.T) acceptanceNativeCalendar {
	t.Helper()
	x := acceptanceNativeCalendar{state: t.TempDir()}
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	x.cal = PersonalScope{StateDir: x.state, Agent: d, Category: contract.CapabilityCalendar}
	x.todo = PersonalScope{StateDir: x.state, Agent: d, Category: contract.CapabilityTodo}
	x.reminder = PersonalScope{StateDir: x.state, Agent: d, Category: contract.CapabilityReminder}
	x.memory = PersonalScope{StateDir: x.state, Agent: d, Category: contract.CapabilityMemory}
	past := time.Now().UTC().Add(-time.Hour)
	x.todoRecord, e = x.todo.Add(PersonalEntry{Text: "SYNTHETIC_OTHER_TODO", At: &past}, 0)
	if e != nil {
		t.Fatal(e)
	}
	x.reminderRecord, e = x.reminder.Add(PersonalEntry{Text: "SYNTHETIC_OTHER_REMINDER", At: &past}, 0)
	if e != nil {
		t.Fatal(e)
	}
	// Organizer has an independent memory partition; no calendar API needs it.
	x.memoryRecord, e = x.memory.Add(PersonalEntry{Text: "SYNTHETIC_OTHER_MEMORY", Kind: "preference"}, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	return x
}
func (x acceptanceNativeCalendar) list(t *testing.T) NativeCalendarList {
	t.Helper()
	l, e := (Service{}).ListNativePersonalCalendar(t.Context(), x.state)
	if e != nil || l.BaseDigest == "" || l.Items == nil {
		t.Fatal(l, e)
	}
	return l
}
func (x acceptanceNativeCalendar) prepareAdd(t *testing.T, text, start, end string) NativeCalendarAddConfirmRequest {
	t.Helper()
	l := x.list(t)
	q := NativeCalendarAddRequest{BaseDigest: l.BaseDigest, Text: text, StartAt: start, EndAt: end}
	p, e := (Service{}).PreviewNativeCalendarAdd(t.Context(), x.state, q)
	if e != nil || p.Status != "reviewable" || p.RecordID == "" || p.Candidate == nil || p.CreatedAt == nil || p.ValidUntil == nil || p.ReviewDigest == "" || p.Candidate.ID != p.RecordID || p.Candidate.Text != text {
		t.Fatal(p, e)
	}
	return NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}
}
func (x acceptanceNativeCalendar) add(t *testing.T, text, start, end string) NativeCalendarItem {
	t.Helper()
	q := x.prepareAdd(t, text, start, end)
	r, e := (Service{}).ConfirmNativeCalendarAdd(t.Context(), x.state, q)
	if e != nil || r.Status != "applied" || r.Action != "add" || r.RecordID != q.RecordID || r.Record == nil || r.Record.ID != q.RecordID || r.NewDigest == "" || r.NewDigest == q.BaseDigest || r.Record.State != "open" {
		t.Fatal(r, e)
	}
	return *r.Record
}
func (x acceptanceNativeCalendar) prepareCancel(t *testing.T, id string) NativeCalendarCancelConfirmRequest {
	t.Helper()
	l := x.list(t)
	q := NativeCalendarCancelRequest{BaseDigest: l.BaseDigest, RecordID: id}
	p, e := (Service{}).PreviewNativeCalendarCancel(t.Context(), x.state, q)
	if e != nil || p.Status != "reviewable" || p.Record.ID != id || p.ReviewedAt == nil || p.ValidUntil == nil || p.ReviewDigest == "" {
		t.Fatal(p, e)
	}
	return NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}
}
func (x acceptanceNativeCalendar) onlyCalendarPartitionChanged(t *testing.T, before map[string]string) {
	t.Helper()
	path, seed, e := x.cal.locate()
	if e != nil {
		t.Fatal(e)
	}
	rel, e := filepath.Rel(x.state, filepath.Join(path, seed.name()))
	if e != nil {
		t.Fatal(e)
	}
	after := todoReminderHistoryAcceptanceTree(t, x.state)
	if before[rel] == "" || after[rel] == "" || before[rel] == after[rel] {
		t.Fatal("expected exact calendar partition change missing", rel)
	}
	delete(before, rel)
	delete(after, rel)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("calendar operation changed other categories or state", before, after)
	}
}
func acceptanceCalendarItem(t *testing.T, l NativeCalendarList, id string) NativeCalendarItem {
	t.Helper()
	for _, r := range l.Items {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("missing exact original %s", id)
	return NativeCalendarItem{}
}
func acceptanceCalendarInstant(t *testing.T, v string) time.Time {
	t.Helper()
	at, e := time.Parse(time.RFC3339Nano, v)
	if e != nil {
		t.Fatal(e)
	}
	return at
}

func TestNativeCalendarAcceptanceCrossDayAndExactCancel(t *testing.T) {
	x := acceptanceNativeCalendarSetup(t)
	s := Service{}
	before := todoReminderHistoryAcceptanceTree(t, x.state)
	empty := x.list(t)
	if empty.Status != "missing" || len(empty.Items) != 0 || !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, x.state)) {
		t.Fatal("missing calendar read changed state", empty)
	}
	// Same local-evening event across +08 midnight; B is adjacent to A's
	// absolute end. C overlaps A by fifteen minutes via a different offset,
	// but is also adjacent to B. No event is moved or auto-scheduled.
	a := x.add(t, "跨午夜合成事项", "2031-02-01T23:30:00+08:00", "2031-02-02T00:30:00+08:00")
	b := x.add(t, "相邻合成事项", "2031-02-01T11:30:00-05:00", "2031-02-01T12:00:00-05:00")
	c := x.add(t, "重叠合成事项", "2031-02-01T17:15:00+01:00", "2031-02-01T17:30:00+01:00")
	list := x.list(t)
	aa, bb, cc := acceptanceCalendarItem(t, list, a.ID), acceptanceCalendarItem(t, list, b.ID), acceptanceCalendarItem(t, list, c.ID)
	if !reflect.DeepEqual(aa.Conflicts, []string{c.ID}) || len(bb.Conflicts) != 0 || !reflect.DeepEqual(cc.Conflicts, []string{a.ID}) {
		t.Fatal("half-open overlap or adjacent interval incorrect", aa, bb, cc)
	}
	if !aa.StartAt.Equal(acceptanceCalendarInstant(t, "2031-02-01T15:30:00Z")) || !aa.EndAt.Equal(acceptanceCalendarInstant(t, "2031-02-01T16:30:00Z")) || !bb.StartAt.Equal(aa.EndAt) || !cc.EndAt.Equal(bb.StartAt) {
		t.Fatal("timezone absolute values wrong", aa, bb, cc)
	}
	duplicateBefore := todoReminderHistoryAcceptanceTree(t, x.state)
	p, e := s.PreviewNativeCalendarAdd(t.Context(), x.state, NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: a.Text, StartAt: "2031-02-01T15:30:00Z", EndAt: "2031-02-01T16:30:00Z"})
	if e != nil || p.Status != "existing" || p.RecordID != a.ID || p.Existing == nil || p.Existing.ID != a.ID || p.ReviewDigest != "" || p.ValidUntil != nil {
		t.Fatal("equivalent UTC duplicate offered a new record", p, e)
	}
	raw, e := json.Marshal(list)
	if e != nil || strings.Contains(string(raw), x.todoRecord.Text) || strings.Contains(string(raw), x.reminderRecord.Text) || strings.Contains(string(raw), x.memoryRecord.Text) || !reflect.DeepEqual(duplicateBefore, todoReminderHistoryAcceptanceTree(t, x.state)) {
		t.Fatal("read/duplicate exposed other category or wrote state", e)
	}
	// Render actual Today projection in the chosen explicit offset. Original
	// A is ongoing before and after midnight; B only appears on next day.
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	scope := BriefScope{StateDir: x.state, Sources: []contract.AgentCapability{contract.CapabilityCalendar, contract.CapabilityReminder, contract.CapabilityTodo}}
	getBrief := func(at time.Time) map[string]string {
		b, e := s.briefAt(t.Context(), scope, d, at)
		if e != nil {
			t.Fatal(e)
		}
		rows := map[string]string{}
		for _, r := range b.Items {
			rows[r.ID] = r.Status
		}
		return rows
	}
	at1 := acceptanceCalendarInstant(t, "2031-02-01T23:45:00+08:00")
	at2 := acceptanceCalendarInstant(t, "2031-02-02T00:10:00+08:00")
	day1, day2 := getBrief(at1), getBrief(at2)
	if day1[a.ID] != "in_progress" || day1[b.ID] != "" || day2[a.ID] != "in_progress" || day2[b.ID] != "scheduled" || day2[x.todoRecord.ID] != "overdue" || day2[x.reminderRecord.ID] != "due" {
		t.Fatal("actual Today cross-day incorrect", day1, day2)
	}
	prevRows, e := x.cal.All()
	if e != nil {
		t.Fatal(e)
	}
	before = todoReminderHistoryAcceptanceTree(t, x.state)
	q := x.prepareCancel(t, a.ID)
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, x.state)) {
		t.Fatal("cancel preview altered state")
	}
	out, e := s.ConfirmNativeCalendarCancel(t.Context(), x.state, q)
	if e != nil || out.Status != "applied" || out.Action != "cancel" || out.RecordID != a.ID || out.Record == nil || out.Record.CancelledAt == nil || out.Record.State != "cancelled" || len(out.Record.Conflicts) != 0 {
		t.Fatal(out, e)
	}
	next, e := x.cal.All()
	if e != nil || len(prevRows) != len(next) {
		t.Fatal(next, e)
	}
	for i, r := range prevRows {
		if r.ID == a.ID {
			r.Closed = out.Record.CancelledAt
		}
		if !reflect.DeepEqual(r, next[i]) {
			t.Fatal("precise cancel altered other data", r, next[i])
		}
	}
	x.onlyCalendarPartitionChanged(t, before)
	nowList := x.list(t)
	aa = acceptanceCalendarItem(t, nowList, a.ID)
	cc = acceptanceCalendarItem(t, nowList, c.ID)
	if aa.State != "cancelled" || aa.CanCancel || len(aa.Conflicts) != 0 || len(cc.Conflicts) != 0 {
		t.Fatal("cancelled event contributes live conflict", aa, cc)
	}
	afterDay := getBrief(at2)
	if afterDay[a.ID] != "" || afterDay[b.ID] != day2[b.ID] || afterDay[c.ID] != day2[c.ID] || afterDay[x.todoRecord.ID] != day2[x.todoRecord.ID] || afterDay[x.reminderRecord.ID] != day2[x.reminderRecord.ID] {
		t.Fatal("precise cancel changed unrelated Today rows", afterDay)
	}
	cold, e := (Service{}).ReadNativePersonalCalendarStatus(t.Context(), x.state, a.ID)
	if e != nil || cold.Status != "found" || cold.Record == nil || !reflect.DeepEqual(*cold.Record, aa) {
		t.Fatal(cold, e)
	}
	stable := todoReminderHistoryAcceptanceTree(t, x.state)
	if got, e := s.ConfirmNativeCalendarCancel(t.Context(), x.state, q); e == nil && got.Status == "applied" {
		t.Fatal("stale cancel proof applied twice", got)
	}
	cp, e := s.PreviewNativeCalendarCancel(t.Context(), x.state, NativeCalendarCancelRequest{BaseDigest: nowList.BaseDigest, RecordID: a.ID})
	if e != nil || cp.Status != "existing" || cp.Record.State != "cancelled" || cp.ReviewDigest != "" {
		t.Fatal(cp, e)
	}
	if !reflect.DeepEqual(stable, todoReminderHistoryAcceptanceTree(t, x.state)) {
		t.Fatal("duplicate cancellation rewrote history")
	}
}

// Real subprocess exit after the confirmed atomic local write but before a
// serialized success reply leaves that process. No product instrumentation.
func TestNativeCalendarAcceptanceChild(t *testing.T) {
	mode := os.Getenv("YIFOLD_CAL_ACCEPTANCE_CHILD")
	if mode == "" {
		return
	}
	state := os.Getenv("YIFOLD_CAL_ACCEPTANCE_STATE")
	payload := []byte(os.Getenv("YIFOLD_CAL_ACCEPTANCE_REQUEST"))
	if state == "" || len(payload) == 0 {
		t.Fatal("isolated child fixture required")
	}
	clock := func() time.Time {
		if strings.HasSuffix(mode, "before") {
			os.Exit(79)
		}
		return time.Now()
	}
	var r NativeCalendarChangeReceipt
	var e error
	switch {
	case strings.HasPrefix(mode, "add-"):
		var q NativeCalendarAddConfirmRequest
		if e = json.Unmarshal(payload, &q); e != nil {
			t.Fatal(e)
		}
		r, e = (Service{}).confirmNativeCalendarAdd(t.Context(), state, q, clock)
	case strings.HasPrefix(mode, "cancel-"):
		var q NativeCalendarCancelConfirmRequest
		if e = json.Unmarshal(payload, &q); e != nil {
			t.Fatal(e)
		}
		r, e = (Service{}).confirmNativeCalendarCancel(t.Context(), state, q, clock)
	default:
		t.Fatal("unsupported fixture mode")
	}
	if e != nil || r.Status != "applied" || r.Record == nil {
		t.Fatal("child transaction not committed", r, e)
	}
	if strings.HasSuffix(mode, "after") {
		os.Exit(79)
	}
	t.Fatal("should exit before confirmation publication")
}
func TestNativeCalendarAcceptanceInterruptedAndColdRead(t *testing.T) {
	for _, mode := range []string{"add-before", "add-after", "cancel-before", "cancel-after"} {
		t.Run(mode, func(t *testing.T) {
			x := acceptanceNativeCalendarSetup(t)
			s := Service{}
			var q any
			var id string
			if strings.HasPrefix(mode, "add-") {
				p := x.prepareAdd(t, "原子新增合成事项", "2031-02-01T23:30:00+08:00", "2031-02-02T00:30:00+08:00")
				q = p
				id = p.RecordID
			} else {
				a := x.add(t, "原子取消合成事项", "2031-02-01T23:30:00+08:00", "2031-02-02T00:30:00+08:00")
				p := x.prepareCancel(t, a.ID)
				q = p
				id = a.ID
			}
			before := todoReminderHistoryAcceptanceTree(t, x.state)
			payload, e := json.Marshal(q)
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeCalendarAcceptanceChild$")
			cmd.Env = append(os.Environ(), "YIFOLD_CAL_ACCEPTANCE_CHILD="+mode, "YIFOLD_CAL_ACCEPTANCE_STATE="+x.state, "YIFOLD_CAL_ACCEPTANCE_REQUEST="+string(payload))
			log, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("child failed to exit at authorized boundary without reply: %v %s", e, log)
			}
			cold, e := s.ReadNativePersonalCalendarStatus(t.Context(), x.state, id)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "add-before":
				if cold.Status != "not_found" || cold.Record != nil {
					t.Fatal(cold)
				}
			case "add-after", "cancel-before":
				if cold.Status != "found" || cold.Record == nil || cold.Record.State != "open" || cold.Record.CancelledAt != nil {
					t.Fatal(cold)
				}
			case "cancel-after":
				if cold.Status != "found" || cold.Record == nil || cold.Record.State != "cancelled" || cold.Record.CancelledAt == nil {
					t.Fatal(cold)
				}
			}
			if strings.HasSuffix(mode, "before") {
				if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, x.state)) {
					t.Fatal("prepublication interruption changed state")
				}
				return
			}
			if mode == "cancel-after" {
				x.onlyCalendarPartitionChanged(t, before)
			} else {
				// First-ever calendar may create its own lock and private partition;
				// every pre-existing file/dir must remain unchanged.
				after := todoReminderHistoryAcceptanceTree(t, x.state)
				path, seed, e := x.cal.locate()
				if e != nil {
					t.Fatal(e)
				}
				rel, e := filepath.Rel(x.state, filepath.Join(path, seed.name()))
				if e != nil {
					t.Fatal(e)
				}
				if after[rel] == "" || after[rel+".lock"] == "" {
					t.Fatal("durable first calendar file/lock missing")
				}
				delete(after, rel)
				delete(after, rel+".lock")
				if !reflect.DeepEqual(before, after) {
					t.Fatal("first calendar created other files", before, after)
				}
			}
			snapshot := todoReminderHistoryAcceptanceTree(t, x.state)
			switch p := q.(type) {
			case NativeCalendarAddConfirmRequest:
				r, e := s.ConfirmNativeCalendarAdd(t.Context(), x.state, p)
				if e == nil && r.Status == "applied" {
					t.Fatal("lost add reply replay allowed", r)
				}
			case NativeCalendarCancelConfirmRequest:
				r, e := s.ConfirmNativeCalendarCancel(t.Context(), x.state, p)
				if e == nil && r.Status == "applied" {
					t.Fatal("lost cancel reply replay allowed", r)
				}
			}
			if after := todoReminderHistoryAcceptanceTree(t, x.state); !reflect.DeepEqual(snapshot, after) {
				t.Fatal("lost reply replay changed state")
			}
		})
	}
}

func TestNativeCalendarAcceptanceConsentAndExplicitOffsets(t *testing.T) {
	x := acceptanceNativeCalendarSetup(t)
	s := Service{}
	l := x.list(t)
	base := l.BaseDigest
	before := todoReminderHistoryAcceptanceTree(t, x.state)
	validText := "合成待安排事项"
	for _, pair := range [][2]string{{"2031-02-01T23:30:00", "2031-02-02T00:30:00+08:00"}, {"2031-02-30T23:30:00+08:00", "2031-03-01T00:00:00+08:00"}, {"2031-02-01T23:30:00.0000000001+08:00", "2031-02-02T00:30:00+08:00"}, {"2031-02-01T23:30:00-00:00", "2031-02-02T00:30:00Z"}, {"2031-02-01T23:30:00+08:00", "2031-02-01T15:30:00Z"}, {"2031-02-01T23:30:00+08:00", "2031-02-02T00:30:00+12:00"}} {
		p, e := s.PreviewNativeCalendarAdd(t.Context(), x.state, NativeCalendarAddRequest{BaseDigest: base, Text: validText, StartAt: pair[0], EndAt: pair[1]})
		if e == nil {
			t.Fatal("ambiguous/nonpositive calendar window accepted", pair, p)
		}
	}
	q := x.prepareAdd(t, validText, "2031-02-01T23:30:00.000000001+08:00", "2031-02-02T00:30:00.000000001+08:00")
	noConsent := q
	noConsent.AllowLocalCalendar = false
	wrongTime := q
	wrongTime.EndAt = "2031-02-02T00:30:00.000000002+08:00"
	for _, v := range []struct {
		q  NativeCalendarAddConfirmRequest
		at time.Time
	}{{noConsent, q.CreatedAt}, {wrongTime, q.CreatedAt}, {q, q.CreatedAt.Add(-time.Nanosecond)}, {q, q.ValidUntil}} {
		r, e := s.confirmNativeCalendarAdd(t.Context(), x.state, v.q, func() time.Time { return v.at })
		if e == nil && r.Status == "applied" {
			t.Fatal("invalid add receipt accepted", r)
		}
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, x.state)) {
		t.Fatal("invalid add preview/confirm created state")
	}
	out, e := s.ConfirmNativeCalendarAdd(t.Context(), x.state, q)
	if e != nil || out.Status != "applied" || out.Record == nil || out.Record.StartAt.Nanosecond() != 1 || out.Record.EndAt.Nanosecond() != 1 {
		t.Fatal("exact nanosecond add failed", out, e)
	}
	l = x.list(t)
	before = todoReminderHistoryAcceptanceTree(t, x.state)
	for _, id := range []string{x.todoRecord.ID, x.reminderRecord.ID, x.memoryRecord.ID} {
		c, e := s.ReadNativePersonalCalendarStatus(t.Context(), x.state, id)
		if e != nil || c.Status != "not_found" || c.Record != nil {
			t.Fatal("cross-category cold read leaked", c, e)
		}
		if p, e := s.PreviewNativeCalendarCancel(t.Context(), x.state, NativeCalendarCancelRequest{BaseDigest: l.BaseDigest, RecordID: id}); e == nil {
			t.Fatal("cross-category cancel allowed", p)
		}
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, x.state)) {
		t.Fatal("invalid cross-category read/cancel changed state")
	}
	// A legacy valid record with text unsuitable to render still permits
	// precise cancellation, never echoing or rewriting the opaque original.
	at := acceptanceCalendarInstant(t, "2032-03-01T12:00:00Z")
	until := at.Add(time.Hour)
	old, e := x.cal.Add(PersonalEntry{Text: "旧\t合成事项", At: &at, Until: &until}, 0)
	if e != nil {
		t.Fatal(e)
	}
	oldView := acceptanceCalendarItem(t, x.list(t), old.ID)
	if oldView.Displayable || oldView.Text != "" || !oldView.CanCancel {
		t.Fatal("opaque legacy rendering/cancel mismatch", oldView)
	}
	cancel := x.prepareCancel(t, old.ID)
	r, e := s.ConfirmNativeCalendarCancel(t.Context(), x.state, cancel)
	if e != nil || r.Status != "applied" || r.Record == nil || r.Record.Displayable || r.Record.Text != "" || r.Record.CancelledAt == nil {
		t.Fatal(r, e)
	}
	actual, e := x.cal.All()
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range actual {
		if v.ID == old.ID {
			old.Closed = r.Record.CancelledAt
			if !reflect.DeepEqual(old, v) {
				t.Fatal("legacy text or original interval changed", v)
			}
			return
		}
	}
	t.Fatal("cancelled legacy event vanished")
}

func TestNativeCalendarAcceptanceCliRaceAndStalePartition(t *testing.T) {
	t.Run("native-native-add", func(t *testing.T) {
		x := acceptanceNativeCalendarSetup(t)
		q := x.prepareAdd(t, "并发合成事项", "2031-02-01T23:30:00+08:00", "2031-02-02T00:30:00+08:00")
		ready := make(chan struct{})
		results := make(chan bool, 2)
		for i := 0; i < 2; i++ {
			go func() {
				<-ready
				v, e := (Service{}).ConfirmNativeCalendarAdd(t.Context(), x.state, q)
				results <- e == nil && v.Status == "applied"
			}()
		}
		close(ready)
		a, b := <-results, <-results
		if a == b {
			t.Fatal("exactly one native add expected", a, b)
		}
		l := x.list(t)
		if len(l.Items) != 1 || l.Items[0].ID != q.RecordID {
			t.Fatal(l)
		}
	})
	t.Run("native-cli-cancel", func(t *testing.T) {
		x := acceptanceNativeCalendarSetup(t)
		a := x.add(t, "共享锁合成事项", "2031-02-01T23:30:00+08:00", "2031-02-02T00:30:00+08:00")
		q := x.prepareCancel(t, a.ID)
		before := todoReminderHistoryAcceptanceTree(t, x.state)
		ready := make(chan struct{})
		type outcome struct {
			ok bool
			at *time.Time
		}
		out := make(chan outcome, 2)
		go func() {
			<-ready
			v, e := (Service{}).ConfirmNativeCalendarCancel(t.Context(), x.state, q)
			var at *time.Time
			if v.Record != nil {
				at = v.Record.CancelledAt
			}
			out <- outcome{e == nil && v.Status == "applied", at}
		}()
		go func() { <-ready; v, e := x.cal.Close(a.ID, false); out <- outcome{e == nil, v.Closed} }()
		close(ready)
		u, v := <-out, <-out
		if u.ok == v.ok {
			t.Fatal("actual shared-lock close must succeed once", u, v)
		}
		winner := u
		if v.ok {
			winner = v
		}
		cold, e := (Service{}).ReadNativePersonalCalendarStatus(t.Context(), x.state, a.ID)
		if e != nil || cold.Status != "found" || cold.Record == nil || cold.Record.CancelledAt == nil || winner.at == nil || !cold.Record.CancelledAt.Equal(*winner.at) {
			t.Fatal(cold, e, winner)
		}
		x.onlyCalendarPartitionChanged(t, before)
	})
	t.Run("cli-update-stales-add", func(t *testing.T) {
		x := acceptanceNativeCalendarSetup(t)
		q := x.prepareAdd(t, "旧基线合成事项", "2031-02-01T23:30:00+08:00", "2031-02-02T00:30:00+08:00")
		at := time.Now().UTC()
		until := at.Add(time.Hour)
		old, e := x.cal.Add(PersonalEntry{Text: "独立CLI合成日程", At: &at, Until: &until}, 0)
		if e != nil {
			t.Fatal(e)
		}
		before := todoReminderHistoryAcceptanceTree(t, x.state)
		r, e := (Service{}).ConfirmNativeCalendarAdd(t.Context(), x.state, q)
		if e == nil && r.Status == "applied" {
			t.Fatal("stale partition write applied", r)
		}
		rows := x.list(t)
		if len(rows.Items) != 1 || rows.Items[0].ID != old.ID || !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, x.state)) {
			t.Fatal("stale add changed CLI state", rows)
		}
	})
}
