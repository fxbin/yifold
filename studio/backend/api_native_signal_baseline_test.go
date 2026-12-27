package desktop

import (
	"context"
	"github.com/fxbin/yifold/internal/app"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNativeSignalBaselineServerBeforeDisk(t *testing.T) {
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
	q := app.NativeSignalBaselineRequest{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 1, SignalID: "item_1_" + strings.Repeat("b", 22), ChangeDigest: "sha256:" + strings.Repeat("a", 64)}
	p, e := svc.PreviewSignalBaselineNative(t.Context(), q)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.NativeSignalBaselinePreview{}) {
		t.Fatal(p, e)
	}
	r, e := svc.ConfirmSignalBaselineNative(t.Context(), app.NativeSignalBaselineConfirmRequest{NativeSignalBaselineRequest: q, BaseDigest: "sha256:" + strings.Repeat("b", 64), ReviewDigest: "sha256:" + strings.Repeat("c", 64)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeSignalBaselineReceipt{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, e)
	}
}

func TestNativeSignalBaselineColdFixture(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	f := seedNativeSignal(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	before := nativeSignalTree(t, f.home)
	q := app.NativeSignalBaselineRequest{MandateID: f.review.ID, Revision: f.review.Revision, SignalID: f.signal.ID, ChangeDigest: f.digest}
	for _, bad := range []app.NativeSignalBaselineRequest{
		{MandateID: q.MandateID, Revision: 0, SignalID: q.SignalID, ChangeDigest: q.ChangeDigest},
		{MandateID: q.MandateID, Revision: 1<<53 - 1, SignalID: q.SignalID, ChangeDigest: q.ChangeDigest},
		{MandateID: "../fixture", Revision: q.Revision, SignalID: q.SignalID, ChangeDigest: q.ChangeDigest},
		{MandateID: q.MandateID, Revision: q.Revision + 1, SignalID: q.SignalID, ChangeDigest: q.ChangeDigest},
		{MandateID: q.MandateID, Revision: q.Revision, SignalID: f.original.ID, ChangeDigest: q.ChangeDigest},
		{MandateID: q.MandateID, Revision: q.Revision, SignalID: f.old.ID, ChangeDigest: q.ChangeDigest},
		{MandateID: q.MandateID, Revision: q.Revision, SignalID: f.wrong.ID, ChangeDigest: q.ChangeDigest},
		{MandateID: q.MandateID, Revision: q.Revision, SignalID: q.SignalID, ChangeDigest: "sha256:" + strings.Repeat("f", 64)},
	} {
		p, e := svc.PreviewSignalBaselineNative(t.Context(), bad)
		if e == nil || !reflect.DeepEqual(p, app.NativeSignalBaselinePreview{}) {
			t.Fatal(bad, p, e)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := svc.PreviewSignalBaselineNative(cancelled, q); e == nil {
		t.Fatal("cancelled accepted")
	}
	p, e := svc.PreviewSignalBaselineNative(t.Context(), q)
	if e != nil || p.Status != "reviewable" || p.MandateID != q.MandateID || p.Revision != q.Revision || p.SignalID != q.SignalID || p.ChangeDigest != q.ChangeDigest || p.BaseDigest == "" || p.ReviewDigest == "" || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
		t.Fatal(p, e)
	}
	c := app.NativeSignalBaselineConfirmRequest{NativeSignalBaselineRequest: q, BaseDigest: p.BaseDigest, ReviewDigest: p.ReviewDigest}
	bad := c
	bad.ReviewDigest = bad.BaseDigest
	if _, e := svc.ConfirmSignalBaselineNative(t.Context(), bad); e == nil {
		t.Fatal("mixed digests accepted")
	}
	bad = c
	bad.SignalID = f.old.ID
	if _, e := svc.ConfirmSignalBaselineNative(t.Context(), bad); e == nil {
		t.Fatal("changed selection accepted")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
		t.Fatal("preview or rejection wrote")
	}
	old, e := svc.ReadSignalMandateStatusNative(t.Context(), q.MandateID)
	if e != nil || old.Revision != q.Revision || old.Phase != "review_change" {
		t.Fatal(old, e)
	}
	r, e := svc.ConfirmSignalBaselineNative(t.Context(), c)
	if e != nil || r.Status != "applied" || r.NewRevision != q.Revision+1 {
		t.Fatal(r, e)
	}
	after := nativeSignalTree(t, f.home)
	// The only changed file is the exact original mandate; memory and decision records do not change.
	changes := 0
	for path, old := range before {
		now, ok := after[path]
		if !ok {
			t.Fatal("deleted", path)
		}
		if !reflect.DeepEqual(old, now) {
			changes++
			if filepath.Base(path) != q.MandateID+".json" {
				t.Fatal("unexpected mutation", path)
			}
		}
	}
	if len(before) != len(after) || changes != 1 {
		t.Fatal("unexpected mutation count", changes)
	}
	cold, e := svc.ReadSignalMandateStatusNative(t.Context(), q.MandateID)
	if e != nil || cold.Revision != q.Revision+1 || cold.LastCheck == nil || cold.LastCheck.Result != "acknowledged" || cold.LastCheck.Digest != q.ChangeDigest || cold.State != old.State || cold.Checks != old.Checks || cold.ChecksPerformed == nil || old.ChecksPerformed == nil || *cold.ChecksPerformed != *old.ChecksPerformed || !cold.Until.Equal(*old.Until) || !cold.NextAt.Equal(*old.NextAt) {
		t.Fatal(cold, e)
	}
	if _, e := svc.ConfirmSignalBaselineNative(t.Context(), c); e == nil {
		t.Fatal("old confirmation replay allowed")
	}
	if _, e := svc.ReadSignalReviewChoices(t.Context(), q.MandateID); e == nil {
		t.Fatal("old change still eligible")
	}
	if calls.Load() != 0 || !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) {
		t.Fatal("replay wrote or dispatched")
	}
}
