package app

import (
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/domain"
)

func nativeCalendarRescheduleTestConfirm(q NativeCalendarRescheduleRequest, p NativeCalendarReschedulePreview) NativeCalendarRescheduleConfirmRequest {
	return NativeCalendarRescheduleConfirmRequest{NativeCalendarRescheduleRequest: q, ReplacementID: p.ReplacementID, ReviewedAt: p.ReviewedAt, ValidUntil: p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}
}

func TestNativeCalendarRescheduleExactAtomicPair(t *testing.T) {
	s, state := Service{}, t.TempDir()
	ctx := t.Context()
	old := nativeCalendarTestAdd(t, s, state, "原合成预约", "2030-01-01T23:00:00Z", "2030-01-02T00:00:00Z")
	overlap := nativeCalendarTestAdd(t, s, state, "独立重叠预约", "2030-01-02T00:29:59.999999999Z", "2030-01-02T01:00:00Z")
	nativeCalendarTestAdd(t, s, state, "独立相邻预约", "2030-01-02T00:30:00Z", "2030-01-02T01:30:00Z")
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeCalendarRescheduleRequest{BaseDigest: base, RecordID: old.ID, IdentityDigest: old.IdentityDigest, StartAt: "2030-01-02T07:30:00+08:00", EndAt: "2030-01-01T19:30:00-05:00"}
	before := followupStateSnapshot(t, state)
	at := time.Now().UTC()
	p, e := s.previewNativeCalendarReschedule(ctx, state, q, func() time.Time { return at })
	if e != nil || p.Status != "reviewable" || p.Record.IdentityDigest != old.IdentityDigest || p.Record.ID != old.ID || p.ReplacementID == old.ID || p.Candidate.ID != p.ReplacementID || p.Candidate.Text != old.Text || !p.Candidate.CreatedAt.Equal(at) || !p.ValidUntil.Equal(at.Add(5*time.Minute)) ||
		p.Candidate.StartAt.Format(time.RFC3339Nano) != "2030-01-01T23:30:00Z" || p.Candidate.EndAt.Format(time.RFC3339Nano) != "2030-01-02T00:30:00Z" || !reflect.DeepEqual(p.Candidate.Conflicts, []string{overlap.ID}) || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(p, e)
	}
	nativeCalendarAssertKeys(t, p, "base_digest", "record_id", "replacement_id", "status", "reviewed_at", "valid_until", "review_digest", "record", "candidate")
	pair := NativeCalendarRescheduleStatusRequest{RecordID: old.ID, ReplacementID: p.ReplacementID}
	pre, e := s.ReadNativeCalendarRescheduleStatus(ctx, state, pair)
	if e != nil || pre.Status != "checked" || pre.BaseDigest != base || pre.Record == nil || pre.Replacement != nil {
		t.Fatal(pre, e)
	}
	c := nativeCalendarRescheduleTestConfirm(q, p)
	r, e := s.confirmNativeCalendarReschedule(ctx, state, c, func() time.Time { return at.Add(3 * time.Second) })
	if e != nil || r.Status != "applied" || r.Record == nil || r.Replacement == nil || r.Record.IdentityDigest != old.IdentityDigest || r.Record.State != "cancelled" || r.Record.CancelledAt == nil || !r.Record.CancelledAt.Equal(at.Add(3*time.Second)) ||
		r.Replacement.IdentityDigest != p.Candidate.IdentityDigest || r.Replacement.State != "open" || !reflect.DeepEqual(r.Replacement.Conflicts, p.Candidate.Conflicts) || r.NewDigest == base {
		t.Fatal(r, e)
	}
	nativeCalendarAssertKeys(t, r, "action", "record_id", "replacement_id", "base_digest", "review_digest", "status", "new_digest", "record", "replacement")
	_, after, afterBase, _, e := nativeCalendarRead(ctx, state)
	if e != nil || afterBase != r.NewDigest || len(after.Records) != len(f.Records)+1 || after.Revision == f.Revision {
		t.Fatal(after, e)
	}
	for i, row := range f.Records {
		want := row
		if row.ID == old.ID {
			want.Closed = r.Record.CancelledAt
		}
		if !reflect.DeepEqual(want, after.Records[i]) {
			t.Fatal("原记录发生非授权变化", row.ID)
		}
	}
	if after.Records[len(f.Records)].ID != p.ReplacementID {
		t.Fatal("未追加预览的新编号")
	}
	cold, e := s.ReadNativeCalendarRescheduleStatus(ctx, state, pair)
	if e != nil || cold.Status != "checked" || cold.BaseDigest != r.NewDigest || cold.Record == nil || cold.Replacement == nil || cold.Record.IdentityDigest != r.Record.IdentityDigest || cold.Replacement.IdentityDigest != r.Replacement.IdentityDigest {
		t.Fatal(cold, e)
	}
	frozen := followupStateSnapshot(t, state)
	if _, e = s.confirmNativeCalendarReschedule(ctx, state, c, func() time.Time { return at.Add(4 * time.Second) }); e == nil || !reflect.DeepEqual(frozen, followupStateSnapshot(t, state)) {
		t.Fatal("原确认可重复或冷读改变资料", e)
	}
	// 单次冷样本不推断两个任意已存在编号之间的历史关系。
	unrelated, e := s.ReadNativeCalendarRescheduleStatus(ctx, state, NativeCalendarRescheduleStatusRequest{RecordID: old.ID, ReplacementID: overlap.ID})
	if e != nil || unrelated.Status != "checked" || unrelated.Record == nil || unrelated.Replacement == nil || unrelated.Replacement.ID != overlap.ID {
		t.Fatal(unrelated, e)
	}
}

func TestNativeCalendarRescheduleRejectsUnreviewable(t *testing.T) {
	s, state := Service{}, t.TempDir()
	ctx := t.Context()
	old := nativeCalendarTestAdd(t, s, state, "相同事项", "2030-01-01T10:00:00Z", "2030-01-01T11:00:00Z")
	dup := nativeCalendarTestAdd(t, s, state, "相同事项", "2030-01-02T10:00:00Z", "2030-01-02T11:00:00Z")
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeCalendarRescheduleRequest{BaseDigest: base, RecordID: old.ID, IdentityDigest: old.IdentityDigest, StartAt: "2030-01-03T10:00:00Z", EndAt: "2030-01-03T11:00:00Z"}
	before := followupStateSnapshot(t, state)
	for name, change := range map[string]func(*NativeCalendarRescheduleRequest){
		"identity": func(v *NativeCalendarRescheduleRequest) { v.IdentityDigest = dup.IdentityDigest },
		"same-instant": func(v *NativeCalendarRescheduleRequest) {
			v.StartAt = "2030-01-01T18:00:00+08:00"
			v.EndAt = "2030-01-01T19:00:00+08:00"
		},
		"duplicate": func(v *NativeCalendarRescheduleRequest) {
			v.StartAt = "2030-01-02T18:00:00+08:00"
			v.EndAt = "2030-01-02T19:00:00+08:00"
		},
		"unknown-zone": func(v *NativeCalendarRescheduleRequest) { v.StartAt = "2030-01-03T10:00:00-00:00" },
		"invalid-date": func(v *NativeCalendarRescheduleRequest) { v.EndAt = "2030-02-30T11:00:00Z" },
	} {
		t.Run(name, func(t *testing.T) {
			b := q
			change(&b)
			if _, e := s.PreviewNativeCalendarReschedule(ctx, state, b); e == nil {
				t.Fatal("无效原身份/起止获准")
			}
		})
	}
	p, e := s.PreviewNativeCalendarReschedule(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	c := nativeCalendarRescheduleTestConfirm(q, p)
	for name, change := range map[string]func(*NativeCalendarRescheduleConfirmRequest){
		"no-consent":   func(v *NativeCalendarRescheduleConfirmRequest) { v.AllowLocalCalendar = false },
		"wrong-digest": func(v *NativeCalendarRescheduleConfirmRequest) { v.ReviewDigest = old.IdentityDigest },
		"same-id":      func(v *NativeCalendarRescheduleConfirmRequest) { v.ReplacementID = v.RecordID },
		"other-id":     func(v *NativeCalendarRescheduleConfirmRequest) { v.ReplacementID = domain.NewID("item") },
		"window":       func(v *NativeCalendarRescheduleConfirmRequest) { v.ValidUntil = v.ValidUntil.Add(time.Nanosecond) },
	} {
		t.Run(name, func(t *testing.T) {
			b := c
			change(&b)
			if _, e := s.confirmNativeCalendarReschedule(ctx, state, b, func() time.Time { return p.ReviewedAt }); e == nil {
				t.Fatal("无效原确认获准")
			}
		})
	}
	if _, e = s.confirmNativeCalendarReschedule(ctx, state, c, func() time.Time { return p.ValidUntil }); e == nil {
		t.Fatal("到期确认获准")
	}
	// 独立纯形状负例：合法旧不透明记录完整身份匹配仍不可改期。
	opaque := f
	opaque.Records = append([]PersonalRecord{}, f.Records...)
	for i := range opaque.Records {
		if opaque.Records[i].ID == old.ID {
			opaque.Records[i].Text = "不透明\t旧预约"
			d, e := nativeCalendarIdentity(opaque.Records[i])
			if e != nil || !nativeCalendarRecordValid(opaque.Records[i]) {
				t.Fatal(e)
			}
			b := q
			b.IdentityDigest = d
			if _, _, _, e = prepareNativeCalendarReschedule(opaque, base, b, domain.NewID("item"), p.ReviewedAt, p.ReviewedAt); e == nil {
				t.Fatal("不透明原文获准复制")
			}
		}
	}
	full := f
	full.Records = append([]PersonalRecord{}, f.Records...)
	for len(full.Records) < personal.MaxRecords {
		r := f.Records[0]
		r.ID = domain.NewID("item")
		r.Text = "合成容量占位" + r.ID
		full.Records = append(full.Records, r)
	}
	if _, _, _, e = prepareNativeCalendarReschedule(full, base, q, domain.NewID("item"), p.ReviewedAt, p.ReviewedAt); e == nil {
		t.Fatal("容量已满获准")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("拒绝/预览改变资料")
	}
	// 原独立取消保留旧行为；先前改期预览已失效。
	_, cancel := nativeCalendarTestCancel(t, s, state, old.ID)
	if r, e := s.ConfirmNativeCalendarCancel(ctx, state, cancel); e != nil || r.Status != "applied" {
		t.Fatal(r, e)
	}
	fresh, e := s.ListNativePersonalCalendar(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	q.BaseDigest = fresh.BaseDigest
	if _, e = s.PreviewNativeCalendarReschedule(ctx, state, q); e == nil {
		t.Fatal("已取消原日程获准")
	}
}

func TestNativeCalendarReschedulePairMissingReadOnly(t *testing.T) {
	s, state := Service{}, t.TempDir()
	before := followupStateSnapshot(t, state)
	q := NativeCalendarRescheduleStatusRequest{RecordID: domain.NewID("item"), ReplacementID: domain.NewID("item")}
	v, e := s.ReadNativeCalendarRescheduleStatus(t.Context(), state, q)
	if e != nil || v.Status != "checked" || v.BaseDigest == "" || v.Record != nil || v.Replacement != nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(v, e)
	}
	nativeCalendarAssertKeys(t, v, "record_id", "replacement_id", "status", "base_digest")
	q.ReplacementID = q.RecordID
	if _, e = s.ReadNativeCalendarRescheduleStatus(t.Context(), state, q); e == nil {
		t.Fatal("同一编号伪装为原两号")
	}
}

func TestNativeCalendarRescheduleClockRegression(t *testing.T) {
	s, state := Service{}, t.TempDir()
	ctx := t.Context()
	old := nativeCalendarTestAdd(t, s, state, "时钟隔离改期", "2030-01-01T10:00:00Z", "2030-01-01T11:00:00Z")
	_, _, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeCalendarRescheduleRequest{BaseDigest: base, RecordID: old.ID, IdentityDigest: old.IdentityDigest, StartAt: "2030-01-02T10:00:00Z", EndAt: "2030-01-02T11:00:00Z"}
	at := time.Now().UTC()
	p, e := s.previewNativeCalendarReschedule(ctx, state, q, func() time.Time { return at })
	if e != nil {
		t.Fatal(e)
	}
	c := nativeCalendarRescheduleTestConfirm(q, p)
	before := followupStateSnapshot(t, state)
	// 回退仍位于授权窗口，但不得写半个变更。未知后只查原两号。
	samples := 0
	unknown, e := s.confirmNativeCalendarReschedule(ctx, state, c, func() time.Time {
		samples++
		if samples == 1 {
			return at.Add(2 * time.Second)
		}
		return at.Add(time.Second)
	})
	if e != nil || unknown.Status != "unconfirmed" || samples < 2 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(unknown, e, samples)
	}
	nativeCalendarAssertKeys(t, unknown, "action", "record_id", "replacement_id", "base_digest", "review_digest", "status")
	pair, e := s.ReadNativeCalendarRescheduleStatus(ctx, state, NativeCalendarRescheduleStatusRequest{RecordID: old.ID, ReplacementID: p.ReplacementID})
	if e != nil || pair.Status != "checked" || pair.Record == nil || pair.Record.State != "open" || pair.Replacement != nil || pair.BaseDigest != base || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(pair, e)
	}
}
