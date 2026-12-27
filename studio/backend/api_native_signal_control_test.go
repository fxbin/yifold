package desktop

import (
	"context"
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

func TestNativeSignalControlServerBeforeDisk(t *testing.T) {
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
	svc := nativeSignalTestBridge(t, &calls)
	id := "mandate_1_" + strings.Repeat("a", 22)
	r, e := svc.TickSignalMandateNative(t.Context(), app.NativeSignalTrackCheckRequest{MandateID: id, Revision: 1, AllowPublicRead: true})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeSignalTrackActionReceipt{}) {
		t.Fatal(r, e)
	}
	r, e = svc.ControlSignalMandateNative(t.Context(), app.NativeSignalTrackControlRequest{MandateID: id, Revision: 1, Action: "revoke"})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeSignalTrackActionReceipt{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, e)
	}
}

func TestNativeSignalControlFixture(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	before := nativeSignalTree(t, home)
	id := "mandate_1_" + strings.Repeat("a", 22)
	for _, q := range []app.NativeSignalTrackCheckRequest{
		{MandateID: id, Revision: 1},
		{MandateID: id, Revision: 0, AllowPublicRead: true},
		{MandateID: id, Revision: 1 << 53, AllowPublicRead: true},
		{MandateID: "../fixture", Revision: 1, AllowPublicRead: true},
		{MandateID: id, Revision: 1, AllowPublicRead: true},
	} {
		r, e := svc.TickSignalMandateNative(ctx, q)
		if e == nil || !reflect.DeepEqual(r, app.NativeSignalTrackActionReceipt{}) {
			t.Fatal(q, r, e)
		}
	}
	for _, q := range []app.NativeSignalTrackControlRequest{
		{MandateID: id, Revision: 1, Action: "tick"},
		{MandateID: id, Revision: 1, Action: "ack"},
		{MandateID: id, Revision: 0, Action: "revoke"},
		{MandateID: id, Revision: 1 << 53, Action: "pause"},
		{MandateID: id, Revision: 1, Action: "resume"},
	} {
		r, e := svc.ControlSignalMandateNative(ctx, q)
		if e == nil || !reflect.DeepEqual(r, app.NativeSignalTrackActionReceipt{}) {
			t.Fatal(q, r, e)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := svc.TickSignalMandateNative(cancelled, app.NativeSignalTrackCheckRequest{MandateID: id, Revision: 1, AllowPublicRead: true}); e == nil {
		t.Fatal("cancelled check accepted")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("blocked requests wrote state")
	}
	d, e := app.SelectAssistant("explorer", "")
	if e != nil {
		t.Fatal(e)
	}
	scope := app.PersonalScope{Agent: d, Category: contract.CapabilityMemory}
	// No public network request is made; this is only a local control fixture.
	sig, e := scope.Add(app.PersonalEntry{Kind: "signal", Source: "https://fixture.example.invalid/signal", Text: "隔离摘录 开头"}, 24*time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	list, e := svc.ReadPersonalMemoryListNative(ctx, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	q := app.NativeSignalTrackRequest{BaseDigest: list.BaseDigest, RecordID: sig.ID, Title: "隔离跟踪", Match: "隔离摘录", EveryMinutes: 60, DurationHours: 12, Checks: 6}
	p, e := svc.PreviewSignalMandateNative(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	v, e := svc.ConfirmSignalMandateNative(ctx, app.NativeSignalTrackConfirmRequest{NativeSignalTrackRequest: q, MandateID: p.MandateID, CreatedAt: *p.CreatedAt, Until: *p.Until, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
	if e != nil {
		t.Fatal(e)
	}
	id = v.MandateID
	for _, action := range []string{"pause", "resume", "revoke"} {
		revision := v.Revision
		r, e := svc.ControlSignalMandateNative(ctx, app.NativeSignalTrackControlRequest{MandateID: id, Revision: revision, Action: action})
		if e != nil || r.Status != "applied" {
			t.Fatal(r, e)
		}
		v, e = svc.ReadSignalMandateStatusNative(ctx, id)
		if e != nil || v.Revision != revision+1 || v.ChecksPerformed == nil || *v.ChecksPerformed != 0 || !v.Until.Equal(*p.Until) {
			t.Fatal(v, e)
		}
		state := map[string]string{"pause": "paused", "resume": "active", "revoke": "revoked"}[action]
		if v.State != state {
			t.Fatal(v)
		}
		snap := nativeSignalTree(t, home)
		if _, e = svc.ControlSignalMandateNative(ctx, app.NativeSignalTrackControlRequest{MandateID: id, Revision: revision, Action: action}); e == nil {
			t.Fatal("stale control accepted")
		}
		if _, e = svc.TickSignalMandateNative(ctx, app.NativeSignalTrackCheckRequest{MandateID: id, Revision: revision, AllowPublicRead: true}); e == nil {
			t.Fatal("stale check accepted")
		}
		if !reflect.DeepEqual(snap, nativeSignalTree(t, home)) {
			t.Fatal("stale request changed state")
		}
	}
	if _, e = svc.TickSignalMandateNative(ctx, app.NativeSignalTrackCheckRequest{MandateID: id, Revision: v.Revision, AllowPublicRead: true}); e == nil {
		t.Fatal("revoked check accepted")
	}
	if calls.Load() != 0 {
		t.Fatal("model dispatched")
	}
}
