package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeSourceTrackRoundTrip(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	n := 0
	q := NativePublicSourceRequest{URL: "https://example.org/news", Match: "update", Kind: "signal", AllowPublicRead: true}
	read := func(_ context.Context, url string) ([]byte, error) {
		n++
		if url != q.URL {
			t.Fatal(url)
		}
		return []byte("not saved  update  A"), nil
	}
	p, e := previewNativePublicSource(ctx, state, q, read)
	if e != nil || p.Status != "reviewable" || p.Excerpt != "update A" || n != 1 {
		t.Fatalf("preview %+v %v", p, e)
	}
	c := NativePublicSourceConfirmRequest{NativePublicSourceRequest: q, BaseDigest: p.BaseDigest, SourceDigest: p.SourceDigest, ReviewDigest: p.ReviewDigest}
	bad := c
	bad.Kind = "case"
	if _, e := confirmNativePublicSource(ctx, state, bad, read); e == nil || n != 1 {
		t.Fatalf("bad proof/read: %v %d", e, n)
	}
	if _, e := confirmNativePublicSource(ctx, state, c, func(context.Context, string) ([]byte, error) { return []byte("update B"), nil }); e == nil {
		t.Fatal("drift")
	}
	receipt, e := confirmNativePublicSource(ctx, state, c, read)
	if e != nil || receipt.State != "applied" || n != 2 {
		t.Fatalf("confirm %+v %v", receipt, e)
	}
	if _, e = confirmNativePublicSource(ctx, state, c, read); e == nil || n != 2 {
		t.Fatal("replayed or read")
	}
	again, e := previewNativePublicSource(ctx, state, q, read)
	if e != nil || again.Status != "existing" || again.RecordID != receipt.RecordID || again.ExpiresAt == nil || !again.ExpiresAt.Equal(receipt.ExpiresAt) || again.ReviewDigest != "" {
		t.Fatalf("existing: %+v %v", again, e)
	}
	svc := Service{}
	tr := NativeSignalTrackRequest{BaseDigest: receipt.NewDigest, RecordID: receipt.RecordID, Title: "Fixture", Match: "update", EveryMinutes: 15, DurationHours: 1, Checks: 2}
	candidate, e := svc.PreviewNativeSignalTrack(ctx, state, tr)
	if e != nil || candidate.Status != "reviewable" || candidate.URL != q.URL || candidate.CreatedAt == nil || candidate.Until == nil || candidate.ValidUntil == nil {
		t.Fatalf("track preview: %+v %v", candidate, e)
	}
	tc := NativeSignalTrackConfirmRequest{NativeSignalTrackRequest: tr, MandateID: candidate.MandateID, CreatedAt: *candidate.CreatedAt, Until: *candidate.Until, ValidUntil: *candidate.ValidUntil, ReviewDigest: candidate.ReviewDigest}
	badTrack := tc
	badTrack.Title = "unexpected"
	if _, e = svc.ConfirmNativeSignalTrack(ctx, state, badTrack); e == nil {
		t.Fatal("tampered review")
	}
	v, e := svc.ReadNativeSignalTrackStatus(ctx, state, tc.MandateID)
	if e != nil || v.Status != "not_found" {
		t.Fatalf("preview wrote? %+v %v", v, e)
	}
	v, e = svc.ConfirmNativeSignalTrack(ctx, state, tc)
	if e != nil || v.Status != "created" || v.MandateID != tc.MandateID || v.ChecksPerformed == nil || *v.ChecksPerformed != 0 {
		t.Fatalf("create %+v %v", v, e)
	}
	cold, e := svc.ReadNativeSignalTrackStatus(ctx, state, tc.MandateID)
	if e != nil || cold.Status != "created" || cold.ChecksPerformed == nil || *cold.ChecksPerformed != 0 {
		t.Fatalf("cold %+v %v", cold, e)
	}
	tr.Title = "Different title"
	p2, e := svc.PreviewNativeSignalTrack(ctx, state, tr)
	if e != nil || p2.Status != "existing" || p2.Existing == nil || p2.Existing.Title != v.Title || p2.ReviewDigest != "" || p2.CreatedAt != nil {
		t.Fatalf("duplicate: %+v %v", p2, e)
	}
}
func TestNativeSourceInvalidNoDispatch(t *testing.T) {
	state := t.TempDir()
	ctx := context.Background()
	for _, q := range []NativePublicSourceRequest{
		{URL: "https://example.org/a b", Kind: "signal", Match: "hello", AllowPublicRead: true},
		{URL: "https://example.org/a\\b", Kind: "signal", Match: "hello", AllowPublicRead: true},
		{URL: "https://example.org/a　b", Kind: "signal", Match: "hello", AllowPublicRead: true},
		{URL: "https://example.org", Kind: "signal", Match: "hello"},
		{URL: "http://example.org", Kind: "signal", Match: "hello", AllowPublicRead: true},
		{URL: "https://example.org", Kind: "preference", Match: "hello", AllowPublicRead: true},
		{URL: "https://example.org", Kind: "case", Match: "", AllowPublicRead: true},
		{URL: "https://example.org/?q=a", Kind: "counterexample", Match: "hello", AllowPublicRead: true},
	} {
		if _, e := previewNativePublicSource(ctx, state, q, func(context.Context, string) ([]byte, error) {
			t.Fatal("invalid dispatch")
			return nil, errors.New("invalid")
		}); e == nil {
			t.Fatal("accepted invalid")
		}
	}

}
func TestNativeSourceDuringReadDriftAndCancellation(t *testing.T) {
	ctx := t.Context()
	q := NativePublicSourceRequest{URL: "https://example.org/news", Match: "label", Kind: "signal", AllowPublicRead: true}
	state := filepath.Join(t.TempDir(), "state")
	svc := Service{}
	read := func(context.Context, string) ([]byte, error) { return []byte("label actual fixture"), nil }
	changed, e := previewNativePublicSource(ctx, state, q, func(ctx context.Context, _ string) ([]byte, error) {
		l, e := svc.ListPersonalMemory(ctx, state, "explorer")
		if e != nil {
			t.Fatal(e)
		}
		req := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: l.BaseDigest, Action: "add", Kind: "intent", Text: "unrelated fixture", TTLHours: 12}
		p, e := svc.PreviewPersonalMemoryChange(ctx, state, req)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = svc.ConfirmPersonalMemoryChange(ctx, state, req, p.ReviewDigest); e != nil {
			t.Fatal(e)
		}
		return read(ctx, q.URL)
	})
	if e == nil || changed.Excerpt != "" {
		t.Fatal("preview survived drift", changed, e)
	}
	p, e := previewNativePublicSource(ctx, state, q, read)
	if e != nil {
		t.Fatal(e)
	}
	c := NativePublicSourceConfirmRequest{NativePublicSourceRequest: q, BaseDigest: p.BaseDigest, SourceDigest: p.SourceDigest, ReviewDigest: p.ReviewDigest}
	// 即使内容完全相同，也不能把跨过文件替换的一次取材当成同一快照。
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	repath := filepath.Join(path, seed.name())
	receipt, e := confirmNativePublicSource(ctx, state, c, func(ctx context.Context, _ string) ([]byte, error) {
		b, e := os.ReadFile(repath)
		if e != nil {
			t.Fatal(e)
		}
		tmp := filepath.Join(path, "same-bytes-fixture.tmp")
		if e = os.WriteFile(tmp, b, 0600); e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(tmp, repath); e != nil {
			t.Fatal(e)
		}
		return read(ctx, q.URL)
	})
	if e == nil || receipt.RecordID != "" {
		t.Fatal("source inode replacement accepted")
	}
	cc, cancel := context.WithCancel(ctx)
	defer cancel()
	_, e = confirmNativePublicSource(cc, state, c, func(context.Context, string) ([]byte, error) { cancel(); return []byte("label actual fixture"), nil })
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	l, e := svc.ListPersonalMemory(ctx, state, "explorer")
	if e != nil || len(l.Items) != 1 || l.BaseDigest != p.BaseDigest {
		t.Fatalf("unexpected mutation %+v %v", l, e)
	}
}
func TestNativeSourceTrackLimitsAndRevokedRecord(t *testing.T) {
	ctx := t.Context()
	s := Service{}
	state := t.TempDir()
	source := NativePublicSourceRequest{URL: "https://example.org/news", Kind: "signal", Match: "标题", AllowPublicRead: true}
	read := func(context.Context, string) ([]byte, error) {
		return []byte("前文　标题 " + strings.Repeat("片", 200)), nil
	}
	p, e := previewNativePublicSource(ctx, state, source, read)
	if e != nil || len(p.Excerpt) > 512 || !strings.HasPrefix(p.Excerpt, "标题 ") {
		t.Fatal(p, e)
	}
	receipt, e := confirmNativePublicSource(ctx, state, NativePublicSourceConfirmRequest{source, p.BaseDigest, p.SourceDigest, p.ReviewDigest}, read)
	if e != nil {
		t.Fatal(e)
	}
	req := NativeSignalTrackRequest{BaseDigest: receipt.NewDigest, RecordID: receipt.RecordID, Title: "隔离标题", Match: "标题", EveryMinutes: 15, DurationHours: 1, Checks: 1}
	edits := []func(*NativeSignalTrackRequest){
		func(q *NativeSignalTrackRequest) { q.Match = "无关" }, func(q *NativeSignalTrackRequest) { q.Match = "" }, func(q *NativeSignalTrackRequest) { q.Title = "不\n允许" },
		func(q *NativeSignalTrackRequest) { q.DurationHours = 720 }, func(q *NativeSignalTrackRequest) { q.Checks = 513 }, func(q *NativeSignalTrackRequest) { q.EveryMinutes = 14 }, func(q *NativeSignalTrackRequest) { q.BaseDigest = receipt.BaseDigest },
	}
	for i, edit := range edits {
		bad := req
		edit(&bad)
		if _, e := s.PreviewNativeSignalTrack(ctx, state, bad); e == nil {
			t.Fatal("invalid candidate", i)
		}
	}
	pr, e := s.PreviewNativeSignalTrack(ctx, state, req)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	if _, e = prepareNativeSignalTrack(ctx, state, req, pr.MandateID, *pr.CreatedAt, pr.CreatedAt.Add(-time.Nanosecond)); e == nil {
		t.Fatal("future creation")
	}
	if _, e = prepareNativeSignalTrack(ctx, state, req, pr.MandateID, *pr.CreatedAt, *pr.ValidUntil); e == nil {
		t.Fatal("expired preview")
	}
	exact := NativeSignalTrackConfirmRequest{req, pr.MandateID, *pr.CreatedAt, *pr.Until, *pr.ValidUntil, pr.ReviewDigest}
	for i, edit := range []func(*NativeSignalTrackConfirmRequest){
		func(q *NativeSignalTrackConfirmRequest) { q.Until = q.Until.Add(time.Second) }, func(q *NativeSignalTrackConfirmRequest) { q.ValidUntil = now.Add(time.Hour) }, func(q *NativeSignalTrackConfirmRequest) { q.ReviewDigest = q.BaseDigest }, func(q *NativeSignalTrackConfirmRequest) { q.MandateID = "" }} {
		bad := exact
		edit(&bad)
		if _, e = s.ConfirmNativeSignalTrack(ctx, state, bad); e == nil {
			t.Fatal("invalid confirmation", i)
		}
	}
	withdraw := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: req.BaseDigest, Action: "withdraw", ID: req.RecordID}
	pv, e := s.PreviewPersonalMemoryChange(ctx, state, withdraw)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ConfirmPersonalMemoryChange(ctx, state, withdraw, pv.ReviewDigest); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ConfirmNativeSignalTrack(ctx, state, exact); e == nil {
		t.Fatal("withdrawn")
	}
	cold, e := s.ReadNativeSignalTrackStatus(ctx, state, exact.MandateID)
	if e != nil || cold.Status != "not_found" {
		t.Fatal(cold, e)
	}
}
