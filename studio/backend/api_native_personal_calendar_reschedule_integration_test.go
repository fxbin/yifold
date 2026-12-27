// [INPUT]: 明确原本机日程编号、原身份和分区摘要，单独预览新的绝对起止。
// [OUTPUT]: 一次原子取消旧记录并新增同标题替代记录、原双编号只读恢复、实际跨日今日安排。
// [POS]: 纯隔离本机资料；无外部日历、模型、自动执行或身份变化。
package desktop

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

func calendarRescheduleActualScope(t *testing.T, category contract.AgentCapability) app.PersonalScope {
	t.Helper()
	for _, role := range assistant.Roles() {
		if role.ID == "organizer" {
			d, err := config.ResolveAssistantDefinition(role)
			if err != nil {
				t.Fatal(err)
			}
			return app.PersonalScope{StateDir: app.DefaultStateDir(), Agent: d, Category: category}
		}
	}
	t.Fatal("missing built-in organizer")
	return app.PersonalScope{}
}

func calendarRescheduleActualList(t *testing.T, s *Service) app.NativeCalendarList {
	t.Helper()
	l, err := s.ListPersonalCalendarNative(t.Context())
	if err != nil || l.Items == nil || !contract.ValidEvidenceDigest(l.BaseDigest) {
		t.Fatal("actual native calendar list unavailable", l, err)
	}
	return l
}
func calendarRescheduleActualAdd(t *testing.T, s *Service, title string, begin, end time.Time) app.NativeCalendarItem {
	t.Helper()
	l := calendarRescheduleActualList(t, s)
	q := app.NativeCalendarAddRequest{BaseDigest: l.BaseDigest, Text: title, StartAt: begin.Format(time.RFC3339Nano), EndAt: end.Format(time.RFC3339Nano)}
	p, err := s.PreviewPersonalCalendarAddNative(t.Context(), q)
	if err != nil || p.Status != "reviewable" || p.Candidate == nil || p.CreatedAt == nil || p.ValidUntil == nil {
		t.Fatal("independent actual add preview unavailable", p, err)
	}
	r, err := s.ConfirmPersonalCalendarAddNative(t.Context(), app.NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
	if err != nil || r.Status != "applied" || r.Record == nil || r.Record.ID != p.RecordID || r.Record.Text != title || !r.Record.StartAt.Equal(begin) || !r.Record.EndAt.Equal(end) {
		t.Fatal("independent actual add failed", r, err)
	}
	return *r.Record
}
func calendarRescheduleActualFind(t *testing.T, l app.NativeCalendarList, id string) app.NativeCalendarItem {
	t.Helper()
	for _, r := range l.Items {
		if r.ID == id {
			return r
		}
	}
	t.Fatal("original actual calendar row missing", id)
	return app.NativeCalendarItem{}
}
func calendarRescheduleActualConfirm(q NativeCalendarRescheduleRequest, p app.NativeCalendarReschedulePreview) NativeCalendarRescheduleConfirmRequest {
	return NativeCalendarRescheduleConfirmRequest{NativeCalendarRescheduleRequest: q, ReplacementID: p.ReplacementID, ReviewDigest: p.ReviewDigest, ReviewedAt: p.ReviewedAt, ValidUntil: p.ValidUntil, AllowLocalCalendar: true}
}

func TestNativeCalendarRescheduleAtomicActualCrossDay(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, home)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		var models atomic.Int32
		s := nativeSignalTestBridge(t, &models)
		must := func(e error) {
			t.Helper()
			if e != nil {
				t.Fatal(e)
			}
		}
		// A fixed virtual evening and genuine subsequent local day; preserve
		// actual local display time, but deliberately send different absolute
		// wire offsets and a nanosecond to exercise exact interval identity.
		now := time.Now().Local()
		tomorrow := now.AddDate(0, 0, 1)
		midnight := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 0, 0, 0, 0, now.Location())
		if !midnight.Add(-2 * time.Hour).After(now) {
			midnight = midnight.AddDate(0, 0, 1)
		}
		time.Sleep(time.Until(midnight.Add(-2 * time.Hour)))
		west := time.FixedZone("UTC-05", -5*3600)
		east := time.FixedZone("UTC+08", 8*3600)
		start, end := midnight.Add(-30*time.Minute), midnight.Add(15*time.Minute)
		nextStart, nextEnd := midnight.Add(30*time.Minute+time.Nanosecond), midnight.Add(90*time.Minute+time.Nanosecond)
		title := "社区旧书义卖：核对场地"
		original := calendarRescheduleActualAdd(t, s, title, start.In(east), end.In(west))
		// Both nonselected intervals are legitimate separate entries.
		overlap := calendarRescheduleActualAdd(t, s, "另一个真正重叠的合成安排", midnight.Add(45*time.Minute), midnight.Add(time.Hour))
		adjacent := calendarRescheduleActualAdd(t, s, "另一个与新终点相邻的合成安排", nextEnd, midnight.Add(2*time.Hour))
		duplicate := calendarRescheduleActualAdd(t, s, title, midnight.AddDate(0, 0, 2).Add(time.Hour), midnight.AddDate(0, 0, 2).Add(2*time.Hour))
		scope := calendarRescheduleActualScope(t, contract.CapabilityCalendar)
		opaqueAt, opaqueEnd := midnight.AddDate(0, 0, 3), midnight.AddDate(0, 0, 3).Add(time.Hour)
		opaque, err := scope.Add(app.PersonalEntry{Text: "旧\t不展示合成日程", At: &opaqueAt, Until: &opaqueEnd}, 0)
		must(err)
		todoScope := calendarRescheduleActualScope(t, contract.CapabilityTodo)
		reminderScope := calendarRescheduleActualScope(t, contract.CapabilityReminder)
		memoryScope := calendarRescheduleActualScope(t, contract.CapabilityMemory)
		due := time.Now().Add(-time.Minute).UTC()
		todo, err := todoScope.Add(app.PersonalEntry{Text: "不随日程改期的合成待办", At: &due}, 0)
		must(err)
		reminder, err := reminderScope.Add(app.PersonalEntry{Text: "不随日程改期的合成提醒", At: &due}, 0)
		must(err)
		_, err = memoryScope.Add(app.PersonalEntry{Text: "不随日程改期的合成记忆", Kind: "preference"}, time.Hour)
		must(err)
		physicalBefore, err := scope.All()
		must(err)
		afterSetup := nativeSignalTree(t, home)
		noChange := func(want map[string]nativeSignalTestFile) {
			t.Helper()
			if models.Load() != 0 || !reflect.DeepEqual(want, nativeSignalTree(t, home)) {
				t.Fatal("calendar read/deny changed local state or model")
			}
		}
		findAgenda := func() map[string]app.AttentionItem {
			t.Helper()
			before := nativeSignalTree(t, home)
			view, err := s.ReadAttention(ctx)
			must(err)
			noChange(before)
			m := map[string]app.AttentionItem{}
			for _, row := range view.Agenda {
				if _, ok := m[row.ID]; ok {
					t.Fatal("duplicate Agenda ID", row.ID)
				}
				m[row.ID] = row
			}
			return m
		}
		first := findAgenda()
		if first[original.ID].Title != title || first[original.ID].Status != "scheduled" || first[overlap.ID].ID != "" || first[adjacent.ID].ID != "" || first[todo.ID].Status != "overdue" || first[reminder.ID].Status != "due" {
			t.Fatal("actual first day oracle invalid", first)
		}
		l := calendarRescheduleActualList(t, s)
		old := calendarRescheduleActualFind(t, l, original.ID)
		legacy := calendarRescheduleActualFind(t, l, opaque.ID)
		if !contract.ValidEvidenceDigest(old.IdentityDigest) || !old.Displayable || legacy.Displayable || legacy.Text != "" || !legacy.CanCancel || !contract.ValidEvidenceDigest(legacy.IdentityDigest) {
			t.Fatal("original immutable identity or old opaque fixture differs", old, legacy)
		}
		q := NativeCalendarRescheduleRequest{BaseDigest: l.BaseDigest, RecordID: old.ID, IdentityDigest: old.IdentityDigest, StartAt: nextStart.In(west).Format(time.RFC3339Nano), EndAt: nextEnd.In(east).Format(time.RFC3339Nano)}
		denyPreview := func(bad NativeCalendarRescheduleRequest) {
			t.Helper()
			if out, err := s.PreviewPersonalCalendarRescheduleNative(ctx, bad); err == nil {
				t.Fatal("invalid reschedule preview succeeded", out)
			}
			noChange(afterSetup)
		}
		bad := q
		bad.StartAt = start.In(west).Format(time.RFC3339Nano)
		bad.EndAt = end.In(east).Format(time.RFC3339Nano)
		denyPreview(bad) // same absolute interval, other offsets
		bad = q
		bad.StartAt = nextStart.Format("2006-01-02T15:04:05.999999999")
		denyPreview(bad)
		bad = q
		bad.EndAt = q.StartAt
		denyPreview(bad)
		bad = q
		bad.BaseDigest = "sha256:" + strings.Repeat("a", 64)
		denyPreview(bad)
		bad = q
		bad.IdentityDigest = "sha256:" + strings.Repeat("b", 64)
		denyPreview(bad)
		bad = q
		bad.RecordID = overlap.ID
		denyPreview(bad)
		bad = q
		bad.RecordID = legacy.ID
		bad.IdentityDigest = legacy.IdentityDigest
		denyPreview(bad)
		bad = q
		bad.StartAt = duplicate.StartAt.Format(time.RFC3339Nano)
		bad.EndAt = duplicate.EndAt.Format(time.RFC3339Nano)
		denyPreview(bad)
		p, err := s.PreviewPersonalCalendarRescheduleNative(ctx, q)
		if err != nil || p.Status != "reviewable" || p.BaseDigest != q.BaseDigest || p.RecordID != q.RecordID || p.ReplacementID == q.RecordID ||
			!contract.ValidEvidenceDigest(p.ReviewDigest) || p.ReviewDigest == q.BaseDigest || !p.ReviewedAt.Equal(time.Now()) || !p.ValidUntil.Equal(p.ReviewedAt.Add(5*time.Minute)) ||
			!reflect.DeepEqual(p.Record, old) || p.Candidate.ID != p.ReplacementID || p.Candidate.Text != title || p.Candidate.State != "open" ||
			!p.Candidate.CreatedAt.Equal(p.ReviewedAt) || !p.Candidate.StartAt.Equal(nextStart) || !p.Candidate.EndAt.Equal(nextEnd) ||
			p.Candidate.IdentityDigest == old.IdentityDigest || !contract.ValidEvidenceDigest(p.Candidate.IdentityDigest) ||
			!reflect.DeepEqual(p.Candidate.Conflicts, []string{overlap.ID}) {
			t.Fatal("exact independent new interval preview invalid", p, err)
		}
		pair := NativeCalendarRescheduleStatusRequest{RecordID: old.ID, ReplacementID: p.ReplacementID}
		pairBefore, err := s.ReadPersonalCalendarRescheduleStatusNative(ctx, pair)
		if err != nil || pairBefore.Status != "checked" || pairBefore.RecordID != old.ID || pairBefore.ReplacementID != p.ReplacementID || pairBefore.BaseDigest != l.BaseDigest || pairBefore.Record == nil || pairBefore.Record.State != "open" || pairBefore.Replacement != nil {
			t.Fatal("original pair precommit cold observation differs", pairBefore, err)
		}
		noChange(afterSetup)
		confirm := calendarRescheduleActualConfirm(q, p)
		raw, err := json.Marshal(q)
		must(err)
		var wire map[string]json.RawMessage
		must(json.Unmarshal(raw, &wire))
		if len(wire) != 5 {
			t.Fatal("q5 widened")
		}
		raw, err = json.Marshal(confirm)
		must(err)
		var confirmedWire map[string]json.RawMessage
		must(json.Unmarshal(raw, &confirmedWire))
		if len(confirmedWire) != 10 {
			t.Fatal("q10 widened")
		}
		raw, err = json.Marshal(pair)
		must(err)
		var pairWire map[string]json.RawMessage
		must(json.Unmarshal(raw, &pairWire))
		if len(pairWire) != 2 {
			t.Fatal("pair q2 widened")
		}
		for _, change := range []func(*NativeCalendarRescheduleConfirmRequest){
			func(c *NativeCalendarRescheduleConfirmRequest) { c.AllowLocalCalendar = false },
			func(c *NativeCalendarRescheduleConfirmRequest) { c.ReplacementID = adjacent.ID },
			func(c *NativeCalendarRescheduleConfirmRequest) { c.RecordID = adjacent.ID },
			func(c *NativeCalendarRescheduleConfirmRequest) { c.IdentityDigest = legacy.IdentityDigest },
			func(c *NativeCalendarRescheduleConfirmRequest) {
				c.BaseDigest = "sha256:" + strings.Repeat("f", 64)
			},
			func(c *NativeCalendarRescheduleConfirmRequest) {
				c.ReviewDigest = "sha256:" + strings.Repeat("e", 64)
			},
			func(c *NativeCalendarRescheduleConfirmRequest) {
				c.StartAt = nextStart.Add(time.Nanosecond).Format(time.RFC3339Nano)
			},
			func(c *NativeCalendarRescheduleConfirmRequest) { c.ValidUntil = c.ValidUntil.Add(time.Nanosecond) },
		} {
			altered := confirm
			change(&altered)
			if out, err := s.ConfirmPersonalCalendarRescheduleNative(ctx, altered); err == nil {
				t.Fatal("invalid reschedule confirmation succeeded", out)
			}
			noChange(afterSetup)
		}
		// Genuine later independent add invalidates the old whole-file proof.
		late := calendarRescheduleActualAdd(t, s, "独立稍后新增合成安排", midnight.AddDate(0, 0, 4), midnight.AddDate(0, 0, 4).Add(time.Hour))
		afterLate := nativeSignalTree(t, home)
		if out, err := s.ConfirmPersonalCalendarRescheduleNative(ctx, confirm); err == nil {
			t.Fatal("stale actual partition approved", out)
		}
		noChange(afterLate)
		l = calendarRescheduleActualList(t, s)
		q.BaseDigest = l.BaseDigest
		p, err = s.PreviewPersonalCalendarRescheduleNative(ctx, q)
		if err != nil || p.Status != "reviewable" {
			t.Fatal("fresh legitimate preview failed", p, err)
		}
		confirm = calendarRescheduleActualConfirm(q, p)
		pair = NativeCalendarRescheduleStatusRequest{RecordID: old.ID, ReplacementID: p.ReplacementID}
		physicalBefore, err = scope.All()
		must(err)
		time.Sleep(time.Second) // separate actual commit time, not review timestamp
		applied, err := s.ConfirmPersonalCalendarRescheduleNative(ctx, confirm)
		if err != nil || applied.Status != "applied" || applied.Action != "reschedule" || applied.BaseDigest != q.BaseDigest || applied.ReviewDigest != p.ReviewDigest || applied.RecordID != old.ID || applied.ReplacementID != p.ReplacementID ||
			!contract.ValidEvidenceDigest(applied.NewDigest) || applied.NewDigest == q.BaseDigest || applied.Record == nil || applied.Replacement == nil ||
			applied.Record.CancelledAt == nil || !applied.Record.CancelledAt.Equal(time.Now()) || applied.Record.CancelledAt.Equal(p.ReviewedAt) ||
			applied.Record.State != "cancelled" || applied.Record.IdentityDigest != old.IdentityDigest || len(applied.Record.Conflicts) != 0 || !reflect.DeepEqual(*applied.Replacement, p.Candidate) {
			t.Fatal("single exact atomic reschedule failed", applied, err)
		}
		afterCommit := nativeSignalTree(t, home)
		calendarPath, err := filepath.Rel(home, filepath.Join(app.DefaultStateDir(), "assistant-v1", "personal-"+strings.TrimPrefix(scope.Agent.Fingerprint(), "sha256:")+"-calendar.json"))
		must(err)
		if afterLate[calendarPath].Data == "" || afterCommit[calendarPath].Data == "" || afterLate[calendarPath].Data == afterCommit[calendarPath].Data {
			t.Fatal("expected one physical calendar partition publication not observed", calendarPath)
		}
		for name, entry := range afterLate {
			if name != calendarPath && afterCommit[name] != entry {
				t.Fatal("unrelated local state changed", name)
			}
		}
		for name := range afterCommit {
			if _, found := afterLate[name]; !found {
				t.Fatal("unexpected sidecar or state created", name)
			}
		}
		physicalAfter, err := scope.All()
		must(err)
		if len(physicalAfter) != len(physicalBefore)+1 {
			t.Fatal("rescheduling must retain old history plus exactly one replacement")
		}
		for i, want := range physicalBefore {
			if want.ID == old.ID {
				want.Closed = applied.Record.CancelledAt
			}
			if !reflect.DeepEqual(want, physicalAfter[i]) {
				t.Fatal("original raw record rewritten beyond exact ClosedAt", want.ID)
			}
		}
		last := physicalAfter[len(physicalAfter)-1]
		if last.ID != p.ReplacementID || last.Text != title || last.Closed != nil || !last.At.Equal(nextStart) || !last.Until.Equal(nextEnd) || !last.Created.Equal(p.ReviewedAt) {
			t.Fatal("replacement raw record differs", last)
		}

		s = nativeSignalTestBridge(t, &models)
		cold, err := s.ReadPersonalCalendarRescheduleStatusNative(ctx, pair)
		if err != nil || cold.Status != "checked" || cold.RecordID != old.ID || cold.ReplacementID != p.ReplacementID || cold.BaseDigest != applied.NewDigest || !reflect.DeepEqual(cold.Record, applied.Record) || !reflect.DeepEqual(cold.Replacement, applied.Replacement) {
			t.Fatal("exact original pair not cold-recoverable", cold, err)
		}
		// Pair cold status observes only these two requested current rows,
		// not a causal transaction receipt: even a different existing second
		// row cannot be presented as a reschedule proof.
		otherPair, err := s.ReadPersonalCalendarRescheduleStatusNative(ctx, NativeCalendarRescheduleStatusRequest{RecordID: old.ID, ReplacementID: adjacent.ID})
		if err != nil || otherPair.Status != "checked" || otherPair.RecordID != old.ID || otherPair.ReplacementID != adjacent.ID ||
			otherPair.Record == nil || otherPair.Replacement == nil || otherPair.Replacement.ID != adjacent.ID || otherPair.Replacement.Text != adjacent.Text ||
			otherPair.Replacement.IdentityDigest == applied.Replacement.IdentityDigest {
			t.Fatal("pair cold observation substituted or inferred original replacement", otherPair, err)
		}
		if out, err := s.ConfirmPersonalCalendarRescheduleNative(ctx, confirm); err == nil {
			t.Fatal("original reschedule repeated", out)
		}
		noChange(afterCommit)
		list := calendarRescheduleActualList(t, s)
		if len(list.Items) != len(physicalAfter) || !reflect.DeepEqual(calendarRescheduleActualFind(t, list, overlap.ID).Conflicts, []string{p.ReplacementID}) ||
			len(calendarRescheduleActualFind(t, list, adjacent.ID).Conflicts) != 0 ||
			calendarRescheduleActualFind(t, list, late.ID).Text != late.Text {
			t.Fatal("half-open conflict recomputation failed", list)
		}
		evening := findAgenda()
		if evening[old.ID].ID != "" || evening[p.ReplacementID].ID != "" || evening[todo.ID].Status != "overdue" || evening[reminder.ID].Status != "due" {
			t.Fatal("old and future replacement not removed from current day", evening)
		}
		time.Sleep(time.Until(midnight.Add(40 * time.Minute)))
		next := findAgenda()
		if next[old.ID].ID != "" || next[p.ReplacementID].Title != title || next[p.ReplacementID].Status != "conflict" ||
			next[p.ReplacementID].Detail != "日历 · "+nextStart.Local().Format("01/02 15:04")+" – "+nextEnd.Local().Format("15:04") ||
			next[overlap.ID].Status != "conflict" || next[adjacent.ID].Status != "scheduled" || next[todo.ID].Status != "overdue" || next[reminder.ID].Status != "due" {
			t.Fatal("actual next-day Agenda did not use only replacement interval", next)
		}
		noChange(afterCommit)
		// Old exact cancellation still permits opaque legacy records, and
		// distinct original add/cancel is unaffected by the new pair path.
		legacyCancel := app.NativeCalendarCancelRequest{BaseDigest: list.BaseDigest, RecordID: legacy.ID}
		cp, err := s.PreviewPersonalCalendarCancelNative(ctx, legacyCancel)
		if err != nil || cp.Status != "reviewable" || cp.ReviewedAt == nil || cp.ValidUntil == nil {
			t.Fatal(cp, err)
		}
		cr, err := s.ConfirmPersonalCalendarCancelNative(ctx, app.NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: legacyCancel, ReviewedAt: *cp.ReviewedAt, ValidUntil: *cp.ValidUntil, ReviewDigest: cp.ReviewDigest, AllowLocalCalendar: true})
		if err != nil || cr.Status != "applied" || cr.Record == nil || cr.Record.State != "cancelled" || cr.Record.Text != "" || models.Load() != 0 {
			t.Fatal("old exact opaque cancellation regressed", cr, err)
		}
		t.Logf("actual atomic calendar reschedule %s -> %s; old records unchanged except ClosedAt, one new replacement, only original partition published, independent next-day Agenda and half-open conflicts, zero model", old.ID, p.ReplacementID)
	})
}

func TestNativeCalendarRescheduleActualCapacity(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, home)
	}
	var models atomic.Int32
	s := nativeSignalTestBridge(t, &models)
	scope := calendarRescheduleActualScope(t, contract.CapabilityCalendar)
	start := time.Now().UTC().Add(time.Hour)
	end := start.Add(time.Hour)
	var first app.PersonalRecord
	for i := 0; i < personal.MaxRecords; i++ {
		at, until := start.Add(time.Duration(i)*2*time.Hour), end.Add(time.Duration(i)*2*time.Hour)
		row, err := scope.Add(app.PersonalEntry{Text: fmt.Sprintf("独立合成容量事项%03d", i), At: &at, Until: &until}, 0)
		if err != nil {
			t.Fatal("actual capacity fixture", i, err)
		}
		if i == 0 {
			first = row
		}
	}
	l := calendarRescheduleActualList(t, s)
	item := calendarRescheduleActualFind(t, l, first.ID)
	before := nativeSignalTree(t, home)
	q := NativeCalendarRescheduleRequest{BaseDigest: l.BaseDigest, RecordID: item.ID, IdentityDigest: item.IdentityDigest, StartAt: start.Add(time.Duration(personal.MaxRecords+1) * 2 * time.Hour).Format(time.RFC3339Nano), EndAt: end.Add(time.Duration(personal.MaxRecords+1) * 2 * time.Hour).Format(time.RFC3339Nano)}
	if out, err := s.PreviewPersonalCalendarRescheduleNative(t.Context(), q); err == nil {
		t.Fatal("capacity must not prune history for rescheduling", out)
	}
	if len(l.Items) != personal.MaxRecords || models.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("capacity refusal modified data")
	}
}
