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

func TestNativeSignalChangeCaptureServerBeforeDisk(t *testing.T) {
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
	q := app.NativeSignalChangeSourceRequest{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 1, ChangeDigest: "sha256:" + strings.Repeat("a", 64), AllowPublicRead: true}
	r, e := svc.PreviewSignalChangeSourceNative(t.Context(), q)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeSignalChangeSourcePreview{}) {
		t.Fatal(r, e)
	}
	receipt, e := svc.ConfirmSignalChangeSourceNative(t.Context(), app.NativeSignalChangeSourceConfirmRequest{NativeSignalChangeSourceRequest: q, BaseDigest: "sha256:" + strings.Repeat("b", 64), ReviewDigest: "sha256:" + strings.Repeat("c", 64)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(receipt, app.NativeSignalChangeSourceReceipt{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(receipt, e)
	}
}
func TestNativeSignalChangeCaptureExistingFixture(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	f := seedNativeSignal(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	before := nativeSignalTree(t, f.home)
	q := app.NativeSignalChangeSourceRequest{MandateID: f.review.ID, Revision: f.review.Revision, ChangeDigest: f.digest, AllowPublicRead: true}
	for _, bad := range []app.NativeSignalChangeSourceRequest{
		{MandateID: q.MandateID, Revision: q.Revision, ChangeDigest: q.ChangeDigest},
		{MandateID: q.MandateID, Revision: 0, ChangeDigest: q.ChangeDigest, AllowPublicRead: true},
		{MandateID: q.MandateID, Revision: 1 << 53, ChangeDigest: q.ChangeDigest, AllowPublicRead: true},
		{MandateID: "../fixture", Revision: q.Revision, ChangeDigest: q.ChangeDigest, AllowPublicRead: true},
		{MandateID: q.MandateID, Revision: q.Revision, ChangeDigest: "invalid", AllowPublicRead: true},
		{MandateID: q.MandateID, Revision: q.Revision, ChangeDigest: "sha256:" + strings.Repeat("f", 64), AllowPublicRead: true},
		{MandateID: q.MandateID, Revision: q.Revision + 1, ChangeDigest: q.ChangeDigest, AllowPublicRead: true},
	} {
		r, e := svc.PreviewSignalChangeSourceNative(t.Context(), bad)
		if e == nil || !reflect.DeepEqual(r, app.NativeSignalChangeSourcePreview{}) {
			t.Fatal(bad, r, e)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := svc.PreviewSignalChangeSourceNative(cancelled, q); e == nil {
		t.Fatal("cancelled allowed")
	}
	badConfirm := app.NativeSignalChangeSourceConfirmRequest{NativeSignalChangeSourceRequest: q, BaseDigest: q.ChangeDigest, ReviewDigest: q.ChangeDigest}
	if _, e := svc.ConfirmSignalChangeSourceNative(t.Context(), badConfirm); e == nil {
		t.Fatal("confused digest allowed")
	}
	// Existing candidate is local and was created after exactly this change: no GET, no new file.
	r, e := svc.PreviewSignalChangeSourceNative(t.Context(), q)
	if e != nil || r.Status != "existing" || r.RecordID != f.signal.ID || r.RecordID == f.old.ID || r.ReviewDigest != "" || r.CreatedAt == nil || !r.CreatedAt.Equal(f.signal.Created) || r.ExpiresAt == nil || !r.ExpiresAt.Equal(*f.signal.Expires) || r.ObservedAt != nil {
		t.Fatal(r, e)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("existing path wrote or dispatched")
	}
	// Saving or choosing a record is not acknowledging the change.
	choices, e := svc.ReadSignalReviewChoices(t.Context(), q.MandateID)
	if e != nil || choices.Revision != q.Revision || len(choices.Signals) != 1 || choices.Signals[0].ID != f.signal.ID {
		t.Fatal(choices, e)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
		t.Fatal("choices read changed state")
	}
}
