package desktop

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeCalendarRescheduleWireFixture() NativeCalendarRescheduleConfirmRequest {
	at := time.Date(2030, 1, 1, 12, 0, 0, 123456789, time.UTC)
	return NativeCalendarRescheduleConfirmRequest{NativeCalendarRescheduleRequest: NativeCalendarRescheduleRequest{BaseDigest: "sha256:" + strings.Repeat("a", 64), RecordID: "item_1_" + strings.Repeat("a", 22), IdentityDigest: "sha256:" + strings.Repeat("b", 64), StartAt: "2030-01-02T08:00:00+08:00", EndAt: "2030-01-02T01:00:00Z"}, ReplacementID: "item_1_" + strings.Repeat("b", 22), ReviewedAt: at, ValidUntil: at.Add(5 * time.Minute), ReviewDigest: "sha256:" + strings.Repeat("c", 64), AllowLocalCalendar: true}
}

func TestNativeCalendarRescheduleJSONExactShape(t *testing.T) {
	q := nativeCalendarRescheduleWireFixture()
	type wireCase struct {
		value    any
		newValue func() any
		key      string
	}
	for _, tc := range []wireCase{
		{q.NativeCalendarRescheduleRequest, func() any { return &NativeCalendarRescheduleRequest{} }, "base_digest"},
		{q, func() any { return &NativeCalendarRescheduleConfirmRequest{} }, "allow_local_calendar"},
		{NativeCalendarRescheduleStatusRequest{RecordID: q.RecordID, ReplacementID: q.ReplacementID}, func() any { return &NativeCalendarRescheduleStatusRequest{} }, "replacement_id"},
	} {
		raw, e := json.Marshal(tc.value)
		if e != nil {
			t.Fatal(e)
		}
		v := tc.newValue()
		if e = json.Unmarshal(raw, v); e != nil || !reflect.DeepEqual(reflect.ValueOf(v).Elem().Interface(), tc.value) {
			t.Fatal(string(raw), v, e)
		}
		var fields map[string]json.RawMessage
		if e = json.Unmarshal(raw, &fields); e != nil {
			t.Fatal(e)
		}
		original := fields[tc.key]
		delete(fields, tc.key)
		missing, _ := json.Marshal(fields)
		fields[tc.key] = json.RawMessage("null")
		null, _ := json.Marshal(fields)
		fields[tc.key] = original
		extra := append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"state_dir":"private"}`)...)
		dup := append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"`+tc.key+`":`+string(original)+`}`)...)
		cased := []byte(strings.Replace(string(raw), `"`+tc.key+`"`, `"`+strings.ToUpper(tc.key)+`"`, 1))
		for _, bad := range [][]byte{missing, null, extra, dup, cased, []byte("[]"), append(append([]byte{}, raw...), []byte("{}")...)} {
			if e = json.Unmarshal(bad, tc.newValue()); e == nil {
				t.Fatal("非法请求被接纳", string(bad))
			}
		}
	}
	raw, _ := json.Marshal(q)
	for _, bad := range []string{
		strings.Replace(string(raw), `"allow_local_calendar":true`, `"allow_local_calendar":false`, 1),
		strings.Replace(string(raw), q.ReviewedAt.Format(time.RFC3339Nano), "2030-01-01T12:00:00.123456789+00:00", 1),
		strings.Replace(string(raw), q.ValidUntil.Format(time.RFC3339Nano), "2030-01-01T12:05:00.123456788Z", 1),
		strings.Replace(string(raw), q.ReplacementID, q.RecordID, 1),
	} {
		var v NativeCalendarRescheduleConfirmRequest
		if json.Unmarshal([]byte(bad), &v) == nil {
			t.Fatal("非法明确确认字段被接纳", bad)
		}
	}
}

func TestNativeCalendarRescheduleNativeBeforeDisk(t *testing.T) {
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	s := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeCalendarRescheduleWireFixture()
	if s.NativePersonalCalendarRescheduleAvailable(ctx) != nativeAttentionEnabled {
		t.Fatal("原生可用性不符")
	}
	if !nativeAttentionEnabled {
		if _, e := s.PreviewPersonalCalendarRescheduleNative(ctx, q.NativeCalendarRescheduleRequest); e == nil || !strings.Contains(e.Error(), "原生") {
			t.Fatal(e)
		}
		if _, e := s.ConfirmPersonalCalendarRescheduleNative(ctx, q); e == nil || !strings.Contains(e.Error(), "原生") {
			t.Fatal(e)
		}
		if _, e := s.ReadPersonalCalendarRescheduleStatusNative(ctx, NativeCalendarRescheduleStatusRequest{RecordID: q.RecordID, ReplacementID: q.ReplacementID}); e == nil || !strings.Contains(e.Error(), "原生") {
			t.Fatal(e)
		}
	} else {
		if _, e := s.PreviewPersonalCalendarRescheduleNative(ctx, NativeCalendarRescheduleRequest{}); e == nil {
			t.Fatal("空原日程被接纳")
		}
		if _, e := s.PreviewPersonalCalendarRescheduleNative(ctx, q.NativeCalendarRescheduleRequest); e == nil {
			t.Fatal("未存在原日程被接纳")
		}
		if _, e := s.ConfirmPersonalCalendarRescheduleNative(ctx, q); e == nil {
			t.Fatal("虚构确认被接纳")
		}
		pair, e := s.ReadPersonalCalendarRescheduleStatusNative(ctx, NativeCalendarRescheduleStatusRequest{RecordID: q.RecordID, ReplacementID: q.ReplacementID})
		if e != nil || pair.Status != "checked" || pair.BaseDigest == "" || pair.Record != nil || pair.Replacement != nil {
			t.Fatal(pair, e)
		}
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("只读或拒绝触发写入/模型")
	}
}

func TestNativeCalendarRescheduleNativeActualReview(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	s := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	l, e := s.ListPersonalCalendarNative(ctx)
	if e != nil {
		t.Fatal(e)
	}
	q := app.NativeCalendarAddRequest{BaseDigest: l.BaseDigest, Text: "合成改期日程", StartAt: "2030-01-01T11:00:00Z", EndAt: "2030-01-01T12:00:00Z"}
	p, e := s.PreviewPersonalCalendarAddNative(ctx, q)
	if e != nil || p.CreatedAt == nil || p.ValidUntil == nil {
		t.Fatal(p, e)
	}
	r, e := s.ConfirmPersonalCalendarAddNative(ctx, app.NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
	if e != nil || r.Status != "applied" || r.Record == nil {
		t.Fatal(r, e)
	}
	before := nativeSignalTree(t, home)
	rq := NativeCalendarRescheduleRequest{BaseDigest: r.NewDigest, RecordID: r.RecordID, IdentityDigest: r.Record.IdentityDigest, StartAt: "2030-01-02T19:30:00+08:00", EndAt: "2030-01-02T12:30:00Z"}
	rp, e := s.PreviewPersonalCalendarRescheduleNative(ctx, rq)
	if e != nil || !reflect.DeepEqual(rp.Record, *r.Record) || rp.Status != "reviewable" || rp.Candidate.Text != q.Text || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(rp, e)
	}
	rc := NativeCalendarRescheduleConfirmRequest{NativeCalendarRescheduleRequest: rq, ReplacementID: rp.ReplacementID, ReviewedAt: rp.ReviewedAt, ValidUntil: rp.ValidUntil, ReviewDigest: rp.ReviewDigest}
	if _, e = s.ConfirmPersonalCalendarRescheduleNative(ctx, rc); e == nil || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("未明确同意", e)
	}
	rc.AllowLocalCalendar = true
	out, e := s.ConfirmPersonalCalendarRescheduleNative(ctx, rc)
	if e != nil || out.Status != "applied" || out.Record == nil || out.Replacement == nil || out.Record.IdentityDigest != r.Record.IdentityDigest || out.Record.State != "cancelled" || out.Replacement.ID != rp.ReplacementID || out.Replacement.IdentityDigest != rp.Candidate.IdentityDigest {
		t.Fatal(out, e)
	}
	frozen := nativeSignalTree(t, home)
	pair, e := s.ReadPersonalCalendarRescheduleStatusNative(ctx, NativeCalendarRescheduleStatusRequest{RecordID: rq.RecordID, ReplacementID: rp.ReplacementID})
	if e != nil || pair.Status != "checked" || pair.Record == nil || pair.Replacement == nil || pair.BaseDigest != out.NewDigest || !reflect.DeepEqual(pair.Record, out.Record) || !reflect.DeepEqual(pair.Replacement, out.Replacement) || calls.Load() != 0 || !reflect.DeepEqual(frozen, nativeSignalTree(t, home)) {
		t.Fatal(pair, e)
	}
}
