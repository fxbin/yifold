package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestNativeCalendarStrictAbsoluteTime(t *testing.T) {
	good := map[string]string{
		"2027-01-01T08:00:00+08:00":           "2027-01-01T00:00:00Z",
		"2027-01-01T00:00:00.123456789Z":      "2027-01-01T00:00:00.123456789Z",
		"2026-12-31T18:59:59.999999999-05:00": "2026-12-31T23:59:59.999999999Z",
		"2027-01-01T18:00:00+23:59":           "2026-12-31T18:01:00Z",
		"2027-01-01T10:00:00+00:00":           "2027-01-01T10:00:00Z",
	}
	for in, want := range good {
		v, e := parseNativeCalendarTime(in)
		if e != nil || v.Location() != time.UTC || v.Format(time.RFC3339Nano) != want {
			t.Fatal(in, v, e)
		}
	}
	for _, bad := range []string{
		"", "2027-01-01", "2027-01-01T00:00:00", "2027-01-01T00:00:00-00:00", "2027-01-01T00:00:00+24:00", "2027-01-01T00:00:00+08:60",
		"2027-02-29T00:00:00Z", "2027-04-31T00:00:00Z", "2027-00-01T00:00:00Z", "2027-01-01T24:00:00Z", "2027-01-01T00:60:00Z", "2027-01-01T00:00:60Z",
		"2027-01-01T00:00:00.1234567890Z", "2027-01-01T00:00:00,1Z", "2027-01-01T0:00:00Z", "2027-1-01T00:00:00Z", "2027-01-01t00:00:00z", " 2027-01-01T00:00:00Z",
		"0000-12-31T23:59:59-01:00", "0001-01-01T00:00:00+01:00", "9999-12-31T23:59:59-01:00",
	} {
		t.Run(bad, func(t *testing.T) {
			if _, e := parseNativeCalendarTime(bad); e == nil {
				t.Fatal("invalid absolute time accepted")
			}
		})
	}
}

func nativeCalendarTestPreview(t *testing.T, s Service, state, text, start, end string, clock func() time.Time) NativeCalendarAddPreview {
	t.Helper()
	list, e := s.ListNativePersonalCalendar(t.Context(), state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: text, StartAt: start, EndAt: end}
	p, e := s.previewNativeCalendarAdd(t.Context(), state, q, clock)
	if e != nil || p.Status != "reviewable" || p.Candidate == nil || p.CreatedAt == nil || p.ValidUntil == nil || !p.ValidUntil.Equal(p.CreatedAt.Add(5*time.Minute)) || !validNativeTodoConfirmation(q.BaseDigest, p.ReviewDigest) {
		t.Fatal(p, e)
	}
	return p
}
func nativeCalendarTestConfirm(p NativeCalendarAddPreview, text, start, end string) NativeCalendarAddConfirmRequest {
	return NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: NativeCalendarAddRequest{BaseDigest: p.BaseDigest, Text: text, StartAt: start, EndAt: end}, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}
}
func nativeCalendarTestAdd(t *testing.T, s Service, state, text, start, end string) NativeCalendarItem {
	t.Helper()
	p := nativeCalendarTestPreview(t, s, state, text, start, end, time.Now)
	r, e := s.ConfirmNativeCalendarAdd(t.Context(), state, nativeCalendarTestConfirm(p, text, start, end))
	if e != nil || r.Status != "applied" || r.Record == nil || r.Record.ID != p.RecordID {
		t.Fatal(r, e)
	}
	return *r.Record
}
func nativeCalendarTestCancel(t *testing.T, s Service, state, id string) (NativeCalendarCancelPreview, NativeCalendarCancelConfirmRequest) {
	t.Helper()
	v, e := s.ReadNativePersonalCalendarStatus(t.Context(), state, id)
	if e != nil || v.Status != "found" || v.Record == nil || v.Record.State != "open" {
		t.Fatal(v, e)
	}
	p, e := s.PreviewNativeCalendarCancel(t.Context(), state, NativeCalendarCancelRequest{BaseDigest: v.BaseDigest, RecordID: id})
	if e != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || !reflect.DeepEqual(p.Record, *v.Record) {
		t.Fatal(p, e)
	}
	q := NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: p.NativeCalendarCancelRequest, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}
	return p, q
}
func nativeCalendarAssertKeys(t *testing.T, v any, keys ...string) {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var m map[string]json.RawMessage
	if e = json.Unmarshal(b, &m); e != nil || len(m) != len(keys) {
		t.Fatal(m, e)
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			t.Fatal("missing", k)
		}
	}
}

func TestNativeCalendarRealAddOverlapCancel(t *testing.T) {
	s, state := Service{}, t.TempDir()
	ctx := t.Context()
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	empty, e := s.ListNativePersonalCalendar(ctx, state)
	if e != nil || empty.Status != "missing" || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatal(empty, e)
	}
	if _, e = os.Lstat(root); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("read created root", e)
	}
	absent, e := s.ReadNativePersonalCalendarStatus(ctx, state, domain.NewID("item"))
	if e != nil || absent.Status != "not_found" || absent.BaseDigest != empty.BaseDigest || absent.Record != nil {
		t.Fatal(absent, e)
	}
	// Absolute instants cross a calendar date and timezone, with nanosecond
	// overlap on one boundary and an exactly adjacent non-overlap on another.
	aStart, aEnd := "2027-01-02T07:30:00+08:00", "2027-01-02T08:30:00.000000001+08:00"
	a := nativeCalendarTestAdd(t, s, state, "跨时区合成日程", aStart, aEnd)
	if a.StartAt.Format(time.RFC3339Nano) != "2027-01-01T23:30:00Z" || a.EndAt.Format(time.RFC3339Nano) != "2027-01-02T00:30:00.000000001Z" || a.State != "open" || a.Conflicts == nil || len(a.Conflicts) != 0 {
		t.Fatal(a)
	}
	b := nativeCalendarTestAdd(t, s, state, "边界重叠", "2027-01-02T00:30:00Z", "2027-01-02T01:00:00Z")
	if !reflect.DeepEqual(b.Conflicts, []string{a.ID}) {
		t.Fatal(b)
	}
	c := nativeCalendarTestAdd(t, s, state, "相邻", "2027-01-02T01:00:00Z", "2027-01-02T02:00:00Z")
	if c.Conflicts == nil || len(c.Conflicts) != 0 {
		t.Fatal(c)
	}
	list, e := s.ListNativePersonalCalendar(ctx, state)
	if e != nil || list.Status != "checked" || len(list.Items) != 3 || list.Items[0].ID != a.ID || !reflect.DeepEqual(list.Items[0].Conflicts, []string{b.ID}) || list.Items[1].ID != b.ID || list.Items[2].ID != c.ID {
		t.Fatal(list, e)
	}
	nativeCalendarAssertKeys(t, list.Items[0], "id", "text", "created_at", "start_at", "end_at", "state", "displayable", "can_cancel", "conflicts", "identity_digest")
	before := followupStateSnapshot(t, state)
	// Offset-equivalent exact duplicate does not create a fresh event.
	dup, e := s.PreviewNativeCalendarAdd(ctx, state, NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: "跨时区合成日程", StartAt: "2027-01-01T23:30:00Z", EndAt: "2027-01-02T00:30:00.000000001Z"})
	if e != nil || dup.Status != "existing" || dup.Existing == nil || dup.Existing.ID != a.ID || dup.ReviewDigest != "" || dup.CreatedAt != nil || dup.ValidUntil != nil || dup.Candidate != nil {
		t.Fatal(dup, e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("duplicate wrote")
	}
	p, q := nativeCalendarTestCancel(t, s, state, b.ID)
	receipt, e := s.ConfirmNativeCalendarCancel(ctx, state, q)
	if e != nil || receipt.Status != "applied" || receipt.Record == nil || receipt.Record.State != "cancelled" || receipt.Record.CancelledAt == nil || receipt.Record.CanCancel || len(receipt.Record.Conflicts) != 0 ||
		!receipt.Record.StartAt.Equal(b.StartAt) || !receipt.Record.EndAt.Equal(b.EndAt) || receipt.Record.Text != b.Text || !receipt.Record.CreatedAt.Equal(b.CreatedAt) ||
		receipt.Record.CancelledAt.Before(*p.ReviewedAt) || !receipt.Record.CancelledAt.Before(*p.ValidUntil) {
		t.Fatal(receipt, e)
	}
	cold, e := s.ReadNativePersonalCalendarStatus(ctx, state, b.ID)
	if e != nil || cold.Status != "found" || cold.BaseDigest != receipt.NewDigest || !reflect.DeepEqual(cold.Record, receipt.Record) {
		t.Fatal(cold, e)
	}
	list, e = s.ListNativePersonalCalendar(ctx, state)
	if e != nil || len(list.Items) != 3 || list.Items[0].ID != a.ID || len(list.Items[0].Conflicts) != 0 || list.Items[2].ID != b.ID || list.Items[2].State != "cancelled" {
		t.Fatal(list, e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.ConfirmNativeCalendarCancel(ctx, state, q); e == nil {
		t.Fatal("cancel replay accepted")
	}
	existing, e := s.PreviewNativeCalendarCancel(ctx, state, NativeCalendarCancelRequest{BaseDigest: cold.BaseDigest, RecordID: b.ID})
	if e != nil || existing.Status != "existing" || existing.ReviewDigest != "" || existing.ReviewedAt != nil || existing.ValidUntil != nil || !reflect.DeepEqual(existing.Record, *cold.Record) {
		t.Fatal(existing, e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("cancel replay wrote")
	}
	// A deliberately newly entered identical event after cancellation is a new
	// record, not reopening old history.
	b2 := nativeCalendarTestAdd(t, s, state, b.Text, b.StartAt.Format(time.RFC3339Nano), b.EndAt.Format(time.RFC3339Nano))
	if b2.ID == b.ID || b2.State != "open" {
		t.Fatal(b2)
	}
	cold, e = s.ReadNativePersonalCalendarStatus(ctx, state, b.ID)
	if e != nil || cold.Record == nil || cold.Record.State != "cancelled" {
		t.Fatal(cold, e)
	}
}

func TestNativeCalendarProofAndOldCLIIsolation(t *testing.T) {
	s, state := Service{}, t.TempDir()
	ctx := t.Context()
	start, end := "2027-01-02T10:00:00+08:00", "2027-01-02T11:00:00+08:00"
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	before := followupStateSnapshot(t, state)
	p := nativeCalendarTestPreview(t, s, state, "样本", start, end, clock)
	q := nativeCalendarTestConfirm(p, "样本", start, end)
	for name, edit := range map[string]func(*NativeCalendarAddConfirmRequest){
		"consent": func(v *NativeCalendarAddConfirmRequest) { v.AllowLocalCalendar = false },
		"text":    func(v *NativeCalendarAddConfirmRequest) { v.Text = "不同文字" },
		"start":   func(v *NativeCalendarAddConfirmRequest) { v.StartAt = "2027-01-02T10:00:00.000000001+08:00" },
		"end":     func(v *NativeCalendarAddConfirmRequest) { v.EndAt = "2027-01-02T11:00:00.000000001+08:00" },
		"record":  func(v *NativeCalendarAddConfirmRequest) { v.RecordID = domain.NewID("item") },
		"review":  func(v *NativeCalendarAddConfirmRequest) { v.ReviewDigest = v.BaseDigest },
		"valid":   func(v *NativeCalendarAddConfirmRequest) { v.ValidUntil = v.ValidUntil.Add(time.Nanosecond) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := q
			edit(&bad)
			if _, e := s.confirmNativeCalendarAdd(ctx, state, bad, clock); e == nil {
				t.Fatal("tampered proof accepted")
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("denied wrote")
			}
		})
	}
	if _, e := s.PreviewNativeCalendarAdd(ctx, state, NativeCalendarAddRequest{BaseDigest: p.BaseDigest, Text: "倒置", StartAt: end, EndAt: start}); e == nil {
		t.Fatal("reversed interval")
	}
	if _, e := s.PreviewNativeCalendarAdd(ctx, state, NativeCalendarAddRequest{BaseDigest: p.BaseDigest, Text: "零长", StartAt: start, EndAt: "2027-01-02T02:00:00Z"}); e == nil {
		t.Fatal("equal absolute boundaries")
	}
	now = *p.ValidUntil
	if _, e := s.confirmNativeCalendarAdd(ctx, state, q, clock); e == nil {
		t.Fatal("expired proof accepted")
	}
	now = *p.CreatedAt
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("preview/expiry wrote")
	}
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	calendar := PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityCalendar}
	at := time.Now().UTC().Add(-30 * time.Minute)
	until := at.Add(time.Hour)
	// Old CLI allows valid opaque tab text. Native UI must not expose it,
	// but must still permit exact local cancellation without rewriting it.
	legacy, e := calendar.Add(PersonalEntry{Text: "旧\t日程", At: &at, Until: &until}, 0)
	if e != nil {
		t.Fatal(e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.confirmNativeCalendarAdd(ctx, state, q, clock); e == nil {
		t.Fatal("old CAS accepted after old CLI add")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("stale preview wrote")
	}
	v, e := s.ReadNativePersonalCalendarStatus(ctx, state, legacy.ID)
	if e != nil || v.Record == nil || v.Record.Displayable || v.Record.Text != "" || !v.Record.CanCancel {
		t.Fatal(v, e)
	}
	_, cancel := nativeCalendarTestCancel(t, s, state, legacy.ID)
	seed, e := nativeCalendarSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := lock.Acquire(filepath.Join(root, seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	before = followupStateSnapshot(t, state)
	r, e := s.ConfirmNativeCalendarCancel(ctx, state, cancel)
	if e != nil || r.Status != "unconfirmed" || r.Record != nil || r.NewDigest != "" || r.RecordID != legacy.ID {
		t.Fatal(r, e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("lock contention wrote")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	// Explicit cold verification of the original ID precedes a fresh review;
	// an uncertain receipt never authorizes an automatic resubmission.
	cold, e := s.ReadNativePersonalCalendarStatus(ctx, state, legacy.ID)
	if e != nil || cold.Record == nil || cold.Record.State != "open" || cold.BaseDigest != cancel.BaseDigest {
		t.Fatal(cold, e)
	}
	_, fresh := nativeCalendarTestCancel(t, s, state, legacy.ID)
	r, e = s.ConfirmNativeCalendarCancel(ctx, state, fresh)
	if e != nil || r.Status != "applied" || r.Record == nil || r.Record.Displayable || r.Record.Text != "" || r.Record.State != "cancelled" {
		t.Fatal(r, e)
	}
	all, e := calendar.All()
	if e != nil || len(all) != 1 || all[0].Closed == nil {
		t.Fatal(all, e)
	}
	expect := legacy
	expect.Closed = all[0].Closed
	if !reflect.DeepEqual(expect, all[0]) {
		t.Fatal("legacy record rewritten", all)
	}
}

func TestNativeCalendarTodayAndAttention(t *testing.T) {
	s, state := Service{}, t.TempDir()
	ctx := t.Context()
	now := time.Now().UTC()
	start, end := now.Add(-time.Minute), now.Add(time.Hour)
	item := nativeCalendarTestAdd(t, s, state, "本机合成正在发生的安排", start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano))
	other := nativeCalendarTestAdd(t, s, state, "重叠安排", start.Add(time.Second).Format(time.RFC3339Nano), end.Add(time.Second).Format(time.RFC3339Nano))
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	scope := PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityTodo}
	todo, e := scope.Add(PersonalEntry{Text: "无关待办"}, 0)
	if e != nil {
		t.Fatal(e)
	}
	check := func(conflict bool) {
		t.Helper()
		a, e := s.Attention(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		states := map[string]string{}
		for _, r := range a.Agenda {
			states[r.ID] = r.Status
		}
		if states[todo.ID] == "" || states[item.ID] == "" || conflict && (states[item.ID] != "conflict" || states[other.ID] != "conflict") || !conflict && (states[item.ID] == "conflict" || states[other.ID] != "") {
			t.Fatal(states, conflict)
		}
		today, e := PersonalToday(state, d)
		if e != nil {
			t.Fatal(e)
		}
		ids := map[string]bool{}
		for _, r := range today {
			ids[r.ID] = true
		}
		if !ids[item.ID] || !ids[todo.ID] || ids[other.ID] != conflict {
			t.Fatal(ids, conflict)
		}
	}
	check(true)
	_, q := nativeCalendarTestCancel(t, s, state, other.ID)
	before := followupStateSnapshot(t, state)
	r, e := s.ConfirmNativeCalendarCancel(ctx, state, q)
	if e != nil || r.Status != "applied" {
		t.Fatal(r, e)
	}
	after := followupStateSnapshot(t, state)
	seed, e := nativeCalendarSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	partition := filepath.Join(path, seed.name())
	if before[partition] == after[partition] {
		t.Fatal("calendar unchanged")
	}
	delete(before, partition)
	delete(after, partition)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("cancel mutated other partition")
	}
	check(false)
}

func TestNativeCalendarCrossLayerClockRegression(t *testing.T) {
	s, state := Service{}, t.TempDir()
	start, end := "2027-01-02T10:00:00+08:00", "2027-01-02T11:00:00+08:00"
	p := nativeCalendarTestPreview(t, s, state, "时钟契约", start, end, time.Now)
	q := nativeCalendarTestConfirm(p, "时钟契约", start, end)
	before := followupStateSnapshot(t, state)
	samples := 0
	clock := func() time.Time {
		samples++
		switch samples {
		case 1:
			return q.CreatedAt.Add(2 * time.Second)
		case 2:
			return q.CreatedAt.Add(time.Second)
		default:
			return q.CreatedAt.Add(3 * time.Second)
		}
	}
	r, e := s.confirmNativeCalendarAdd(t.Context(), state, q, clock)
	if e != nil || r.Status != "unconfirmed" || r.NewDigest != "" || r.Record != nil || samples < 2 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(r, e, samples)
	}
	cold, e := s.ReadNativePersonalCalendarStatus(t.Context(), state, p.RecordID)
	if e != nil || cold.Status != "not_found" {
		t.Fatal(cold, e)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = s.ListNativePersonalCalendar(cancelled, state); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
