package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativePersonalCalendarServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-directory")
	if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	s := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	id := "item_1_" + strings.Repeat("a", 22)
	check := func(e error) {
		t.Helper()
		if e == nil || !strings.Contains(e.Error(), "原生") {
			t.Fatal(e)
		}
	}
	_, e := s.ListPersonalCalendarNative(ctx)
	check(e)
	_, e = s.ReadPersonalCalendarStatusNative(ctx, id)
	check(e)
	_, e = s.PreviewPersonalCalendarAddNative(ctx, app.NativeCalendarAddRequest{})
	check(e)
	_, e = s.ConfirmPersonalCalendarAddNative(ctx, app.NativeCalendarAddConfirmRequest{})
	check(e)
	_, e = s.PreviewPersonalCalendarCancelNative(ctx, app.NativeCalendarCancelRequest{})
	check(e)
	_, e = s.ConfirmPersonalCalendarCancelNative(ctx, app.NativeCalendarCancelConfirmRequest{})
	check(e)
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server modified state")
	}
}
func TestNativePersonalCalendarAbsoluteAndExplicitConsent(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	s := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := s.ListPersonalCalendarNative(cancelled); e == nil {
		t.Fatal("cancelled list")
	}
	l, e := s.ListPersonalCalendarNative(ctx)
	if e != nil || l.Status != "missing" || len(l.Items) != 0 || l.Items == nil {
		t.Fatal(l, e)
	}
	q := app.NativeCalendarAddRequest{BaseDigest: l.BaseDigest, Text: "synthetic local calendar", StartAt: "2030-02-28T23:30:00+08:00", EndAt: "2030-02-28T16:00:00Z"}
	for _, bad := range []string{"2030-02-30T23:30:00+08:00", "2030-02-28T23:30:00", "2030-02-28T23:30:00+24:00", "2030-02-28T23:30:00-00:00", "2030-02-28T23:30:60Z", "0000-02-28T23:30:00Z"} {
		b := q
		b.StartAt = bad
		if _, e := s.PreviewPersonalCalendarAddNative(ctx, b); e == nil {
			t.Fatal("invalid absolute start", bad)
		}
	}
	b := q
	b.EndAt = "2030-02-28T15:00:00Z"
	if _, e := s.PreviewPersonalCalendarAddNative(ctx, b); e == nil {
		t.Fatal("reversed interval")
	}
	p, e := s.PreviewPersonalCalendarAddNative(ctx, q)
	if e != nil || p.Status != "reviewable" || p.CreatedAt == nil || p.ValidUntil == nil || p.ReviewDigest == "" || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(p, e)
	}
	c := app.NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest}
	if _, e := s.ConfirmPersonalCalendarAddNative(ctx, c); e == nil {
		t.Fatal("implicit consent")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("preview/denial changed state")
	}
	c.AllowLocalCalendar = true
	receipt, e := s.ConfirmPersonalCalendarAddNative(ctx, c)
	if e != nil || receipt.Status != "applied" || receipt.RecordID != p.RecordID || receipt.NewDigest == "" {
		t.Fatal(receipt, e)
	}
	current, e := s.ReadPersonalCalendarStatusNative(ctx, p.RecordID)
	if e != nil || current.Status != "found" || current.Record == nil || current.Record.State != "open" {
		t.Fatal(current, e)
	}
	cancelQ := app.NativeCalendarCancelRequest{BaseDigest: current.BaseDigest, RecordID: p.RecordID}
	cp, e := s.PreviewPersonalCalendarCancelNative(ctx, cancelQ)
	if e != nil || cp.Status != "reviewable" || cp.ReviewedAt == nil || cp.ValidUntil == nil {
		t.Fatal(cp, e)
	}
	cc := app.NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: cancelQ, ReviewedAt: *cp.ReviewedAt, ValidUntil: *cp.ValidUntil, ReviewDigest: cp.ReviewDigest, AllowLocalCalendar: true}
	closed, e := s.ConfirmPersonalCalendarCancelNative(ctx, cc)
	if e != nil || closed.Status != "applied" || closed.Record == nil || closed.Record.State != "cancelled" || calls.Load() != 0 {
		t.Fatal(closed, e)
	}
	after, e := s.ReadPersonalCalendarStatusNative(ctx, p.RecordID)
	if e != nil || after.Status != "found" || after.Record == nil || after.Record.State != "cancelled" {
		t.Fatal(after, e)
	}
}
