package desktop

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func TestNativePublicSourceServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-directory")
	if err := os.WriteFile(bad, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	base := "sha256:" + strings.Repeat("a", 64)
	q := app.NativePublicSourceRequest{URL: "https://127.0.0.1/source", Match: "fixture", Kind: "signal", AllowPublicRead: true}
	p, e := svc.PreviewPublicSourceNative(ctx, q)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.NativePublicSourcePreview{}) {
		t.Fatal(p, e)
	}
	r, e := svc.ConfirmPublicSourceNative(ctx, app.NativePublicSourceConfirmRequest{NativePublicSourceRequest: q, BaseDigest: base, SourceDigest: base, ReviewDigest: "sha256:" + strings.Repeat("b", 64)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativePublicSourceReceipt{}) {
		t.Fatal(r, e)
	}
	tReq := app.NativeSignalTrackRequest{BaseDigest: base, RecordID: "item_1_" + strings.Repeat("a", 22), Title: "fixture", Match: "fixture", EveryMinutes: 15, DurationHours: 1, Checks: 1}
	pv, e := svc.PreviewSignalMandateNative(ctx, tReq)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(pv, app.NativeSignalTrackPreview{}) {
		t.Fatal(pv, e)
	}
	id := "mandate_1_" + strings.Repeat("b", 22)
	v, e := svc.ConfirmSignalMandateNative(ctx, app.NativeSignalTrackConfirmRequest{NativeSignalTrackRequest: tReq, MandateID: id})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeSignalTrackView{}) {
		t.Fatal(v, e)
	}
	v, e = svc.ReadSignalMandateStatusNative(ctx, id)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeSignalTrackView{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
}
func TestNativePublicSourceRejectAndTrackFixture(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	before := nativeSignalTree(t, home)
	for _, q := range []app.NativePublicSourceRequest{
		{URL: "https://127.0.0.1/source", Kind: "signal", Match: "fixture", AllowPublicRead: false},
		{URL: "http://127.0.0.1/source", Kind: "signal", Match: "fixture", AllowPublicRead: true},
		{URL: "https://127.0.0.1/source", Kind: "signal", Match: "fixture", AllowPublicRead: true},
		{URL: "https://127.0.0.1/source", Kind: "signal", Match: "", AllowPublicRead: true},
		{URL: "https://127.0.0.1/source", Kind: "intent", Match: "fixture", AllowPublicRead: true},
		{URL: "https://fixture.example.invalid/space here", Kind: "signal", Match: "fixture", AllowPublicRead: true},
		{URL: "https://fixture.example.invalid/a\\b", Kind: "signal", Match: "fixture", AllowPublicRead: true},
	} {
		if _, e := svc.PreviewPublicSourceNative(ctx, q); e == nil {
			t.Fatal("invalid source accepted", q)
		}
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("invalid source wrote state")
	}
	d, e := app.SelectAssistant("explorer", "")
	if e != nil {
		t.Fatal(e)
	}
	scope := app.PersonalScope{Agent: d, Category: contract.CapabilityMemory}
	// Public address syntax only; no fetch to this example hostname occurs.
	sig, e := scope.Add(app.PersonalEntry{Kind: "signal", Source: "https://fixture.example.invalid/signal", Text: "隔离摘录 开头"}, 24*time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	list, e := svc.ReadPersonalMemoryListNative(ctx, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	req := app.NativeSignalTrackRequest{BaseDigest: list.BaseDigest, RecordID: sig.ID, Title: "隔离跟踪", Match: "隔离摘录", EveryMinutes: 60, DurationHours: 12, Checks: 6}
	for _, bad := range []app.NativeSignalTrackRequest{
		{BaseDigest: req.BaseDigest, RecordID: req.RecordID, Title: req.Title, Match: "错误前缀", EveryMinutes: 60, DurationHours: 12, Checks: 6},
		{BaseDigest: req.BaseDigest, RecordID: req.RecordID, Title: req.Title, Match: req.Match, EveryMinutes: 60, DurationHours: 48, Checks: 6},
	} {
		if _, err := svc.PreviewSignalMandateNative(ctx, bad); err == nil {
			t.Fatal("invalid tracking accepted", bad)
		}
	}
	snap := nativeSignalTree(t, home)
	p, e := svc.PreviewSignalMandateNative(ctx, req)
	if e != nil || p.Status != "reviewable" || !nativeSignalMandateID.MatchString(p.MandateID) || p.CreatedAt == nil || p.Until == nil || p.ValidUntil == nil || !contract.ValidEvidenceDigest(p.ReviewDigest) || !reflect.DeepEqual(snap, nativeSignalTree(t, home)) {
		t.Fatal(p, e)
	}
	confirm := app.NativeSignalTrackConfirmRequest{NativeSignalTrackRequest: req, MandateID: p.MandateID, CreatedAt: *p.CreatedAt, Until: *p.Until, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest}
	bad := confirm
	bad.Title = "错误候选"
	if _, e = svc.ConfirmSignalMandateNative(ctx, bad); e == nil {
		t.Fatal("changed reviewed title accepted")
	}
	if !reflect.DeepEqual(snap, nativeSignalTree(t, home)) {
		t.Fatal("bad confirmation wrote")
	}
	v, e := svc.ConfirmSignalMandateNative(ctx, confirm)
	if e != nil || v.MandateID != p.MandateID || v.Status != "created" || v.Revision != 1 || v.ChecksPerformed == nil || *v.ChecksPerformed != 0 || v.RecordID != sig.ID || v.Title != req.Title || v.Checks != 6 {
		t.Fatal(v, e)
	}
	created := nativeSignalTree(t, home)
	if _, e = svc.ConfirmSignalMandateNative(ctx, confirm); e == nil {
		t.Fatal("duplicate original ID accepted")
	}
	cold, e := svc.ReadSignalMandateStatusNative(ctx, p.MandateID)
	if e != nil || !reflect.DeepEqual(cold, v) || !reflect.DeepEqual(created, nativeSignalTree(t, home)) || calls.Load() != 0 {
		t.Fatal(cold, e)
	}
	duplicate, e := svc.PreviewSignalMandateNative(ctx, req)
	if e != nil || duplicate.Status != "existing" || duplicate.Existing == nil || duplicate.Existing.MandateID != p.MandateID || duplicate.ReviewDigest != "" || !reflect.DeepEqual(created, nativeSignalTree(t, home)) {
		t.Fatal(duplicate, e)
	}
}
