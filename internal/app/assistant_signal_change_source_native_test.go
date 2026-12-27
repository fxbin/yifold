package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeChangeFixture(t *testing.T) (string, NativeSignalTrackView, NativeSignalChangeSourceRequest) {
	t.Helper()
	state, v := nativeActionFixture(t)
	r, e := checkNativeSignalTrack(t.Context(), state, NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}, time.Now, func(context.Context, string) ([]byte, error) { return []byte("notice February"), nil })
	if e != nil || r.Status != "applied" || r.View == nil || r.View.LastCheck == nil || r.View.LastCheck.Result != personal.SignalChanged {
		t.Fatal(r, e)
	}
	return state, *r.View, NativeSignalChangeSourceRequest{MandateID: v.MandateID, Revision: r.NewRevision, ChangeDigest: r.View.LastCheck.Digest, AllowPublicRead: true}
}
func TestNativeSignalChangeSourceContract(t *testing.T) {
	state, v, q := nativeChangeFixture(t)
	ctx := t.Context()
	s := Service{}
	before := followupStateSnapshot(t, state)
	n := 0
	reader := func(_ context.Context, url string) ([]byte, error) {
		n++
		if url != v.SourceURL {
			t.Fatal(url)
		}
		return []byte("prefix notice February"), nil
	}
	for _, bad := range []NativeSignalChangeSourceRequest{{q.MandateID, q.Revision, q.ChangeDigest, false}, {q.MandateID, q.Revision - 1, q.ChangeDigest, true}, {q.MandateID, q.Revision, "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true}} {
		if _, e := previewNativeSignalChangeSource(ctx, state, bad, reader); e == nil || n != 0 {
			t.Fatal("bad request", e, n)
		}
	}
	p, e := previewNativeSignalChangeSource(ctx, state, q, reader)
	if e != nil || p.Status != "reviewable" || p.Excerpt != "notice February" || p.ObservedAt == nil || p.CreatedAt != nil || p.RecordID != "" || p.ReviewDigest == "" || p.ChangeDigest != q.ChangeDigest || p.Match != v.Match || p.URL != v.SourceURL || n != 1 || !p.CheckStartedAt.Equal(v.LastCheck.At) || !p.Until.Equal(*v.Until) {
		t.Fatal(p, e, n)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("preview wrote")
	}
	confirm := NativeSignalChangeSourceConfirmRequest{q, p.BaseDigest, p.ReviewDigest}
	bad := confirm
	bad.ReviewDigest = q.ChangeDigest
	if _, e = confirmNativeSignalChangeSource(ctx, state, bad, reader); e == nil || n != 1 {
		t.Fatal("bad proof", e, n)
	}
	if _, e = confirmNativeSignalChangeSource(ctx, state, confirm, func(context.Context, string) ([]byte, error) { return []byte("notice drifted"), nil }); e == nil {
		t.Fatal("source drifted")
	}
	receipt, e := confirmNativeSignalChangeSource(ctx, state, confirm, reader)
	if e != nil || receipt.State != "applied" || receipt.NewDigest == p.BaseDigest || receipt.RecordID == v.RecordID || receipt.ChangeDigest != q.ChangeDigest || receipt.Revision != q.Revision || n != 2 {
		t.Fatal(receipt, e, n)
	}
	if _, e = confirmNativeSignalChangeSource(ctx, state, confirm, reader); e == nil || n != 2 {
		t.Fatal("stale replay", e, n)
	}
	cold, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
	if e != nil || !reflect.DeepEqual(cold, v) {
		t.Fatal("mandate changed", cold, v, e)
	}
	actual, e := previewNativeSignalChangeSource(ctx, state, q, reader)
	if e != nil || actual.Status != "existing" || actual.RecordID != receipt.RecordID || actual.ReviewDigest != "" || actual.ObservedAt != nil || actual.CreatedAt == nil || actual.ExpiresAt == nil || !actual.ExpiresAt.Equal(receipt.ExpiresAt) || actual.CreatedAt.Before(actual.CheckStartedAt) || n != 2 {
		t.Fatal("existing must local-only", actual, e, n)
	}
}

func TestNativeSignalChangeSourceEarlierMatchesAreNotCurrentEvidence(t *testing.T) {
	ctx := t.Context()
	state, v := nativeActionFixture(t)
	s := Service{}
	q := NativePublicSourceRequest{URL: v.SourceURL, Match: v.Match, Kind: "signal", AllowPublicRead: true}
	read := func(context.Context, string) ([]byte, error) { return []byte("notice February"), nil }
	p, e := previewNativePublicSource(ctx, state, q, read)
	if e != nil {
		t.Fatal(e)
	}
	old, e := confirmNativePublicSource(ctx, state, NativePublicSourceConfirmRequest{q, p.BaseDigest, p.SourceDigest, p.ReviewDigest}, read)
	if e != nil {
		t.Fatal(e)
	}
	result, e := checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}, time.Now, read)
	if e != nil || result.Status != "applied" || result.View.LastCheck.Result != personal.SignalChanged {
		t.Fatal(result, e)
	}
	request := NativeSignalChangeSourceRequest{v.MandateID, result.NewRevision, result.View.LastCheck.Digest, true}
	n := 0
	actual, e := previewNativeSignalChangeSource(ctx, state, request, func(ctx context.Context, url string) ([]byte, error) { n++; return read(ctx, url) })
	if e != nil || actual.Status != "reviewable" || n != 1 {
		t.Fatal("historical record reused", actual, e)
	}
	fresh, e := confirmNativeSignalChangeSource(ctx, state, NativeSignalChangeSourceConfirmRequest{request, actual.BaseDigest, actual.ReviewDigest}, read)
	if e != nil || fresh.RecordID == old.RecordID {
		t.Fatal(fresh, e)
	}
	list, e := s.ListPersonalMemory(ctx, state, "explorer")
	if e != nil || len(list.Items) != 3 {
		t.Fatal(list, e)
	}
	// 额外一条同时符合本次变化的活跃记录应视为歧义，而不是任挑一条。
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	_, duplicate, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "signal", Source: v.SourceURL, Text: "notice February"}, personal.DefaultTTL, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	_, _, _, e = withNativePersonalMutation(state, seed, list.BaseDigest, func(f *personalFile, _ time.Time) (PersonalRecord, error) {
		f.Records = append(f.Records, duplicate)
		return duplicate, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = previewNativeSignalChangeSource(ctx, state, request, func(context.Context, string) ([]byte, error) { t.Fatal("ambiguous fetched"); return nil, nil }); e == nil {
		t.Fatal("ambiguous existing")
	}
}

func TestNativeSignalChangeSourceRejectsSnapshotDrift(t *testing.T) {
	for _, mode := range []string{"same_inode_replaced", "mandate_revoked", "unrelated_memory", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			state, v, q := nativeChangeFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := Service{}
			reader := func(context.Context, string) ([]byte, error) { return []byte("notice February"), nil }
			p, e := previewNativeSignalChangeSource(ctx, state, q, reader)
			if e != nil {
				t.Fatal(e)
			}
			confirm := NativeSignalChangeSourceConfirmRequest{q, p.BaseDigest, p.ReviewDigest}
			calls := 0
			r, e := confirmNativeSignalChangeSource(ctx, state, confirm, func(call context.Context, url string) ([]byte, error) {
				calls++
				switch mode {
				case "same_inode_replaced":
					_, seed, e := nativePersonalMemoryScope(state, "explorer")
					if e != nil {
						t.Fatal(e)
					}
					root, e := assistantRoot(state)
					if e != nil {
						t.Fatal(e)
					}
					name := filepath.Join(root, seed.name())
					tmp := filepath.Join(root, "fixture-replace.tmp")
					bytes, e := os.ReadFile(name)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(tmp, bytes, 0600); e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(tmp, name); e != nil {
						t.Fatal(e)
					}
				case "mandate_revoked":
					r, e := s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{v.MandateID, v.Revision, "revoke"})
					if e != nil || r.Status != "applied" {
						t.Fatal(r, e)
					}
				case "unrelated_memory":
					l, e := s.ListPersonalMemory(ctx, state, "explorer")
					if e != nil {
						t.Fatal(e)
					}
					req := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: l.BaseDigest, Action: "add", Kind: "intent", Text: "unrelated fixture", TTLHours: 1}
					pr, e := s.PreviewPersonalMemoryChange(ctx, state, req)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = s.ConfirmPersonalMemoryChange(ctx, state, req, pr.ReviewDigest); e != nil {
						t.Fatal(e)
					}
				case "cancelled":
					cancel()
				}
				return reader(call, url)
			})
			if e == nil || r.RecordID != "" || calls != 1 {
				t.Fatal("drift accepted", r, e, calls)
			}
			list, e := s.ListPersonalMemory(t.Context(), state, "explorer")
			if e != nil {
				t.Fatal(e)
			}
			count := 1
			if mode == "unrelated_memory" {
				count = 2
			}
			if len(list.Items) != count {
				t.Fatal("unexpected storage", list)
			}
		})
	}
}

func TestNativeSignalChangeSourceExpiredOrWrongScope(t *testing.T) {
	ctx := t.Context()
	state, v, now := nativePastActionFixture(t)
	m, ok, e := readNativeSignalTrack(ctx, state, v.MandateID)
	if e != nil || !ok {
		t.Fatal(e)
	}
	m.Spec.Until = now.Add(20 * time.Minute)
	if e = m.BeginSignal(now); e != nil {
		t.Fatal(e)
	}
	entry := PersonalEntry{Kind: "signal", Source: v.SourceURL, Text: "notice February"}
	digest, e := signalDigest(m.AgentDigest, entry)
	if e != nil {
		t.Fatal(e)
	}
	if e = m.FinishSignal(personal.SignalChanged, digest); e != nil {
		t.Fatal(e)
	}
	if e = withAssistantState(state, m.ID+".json", true, func(root *os.Root) error { return saveCheckpoint(root, m.ID+".json", m) }); e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	request := NativeSignalChangeSourceRequest{m.ID, m.Revision, digest, true}
	read := func(context.Context, string) ([]byte, error) { t.Fatal("expired fetched"); return nil, nil }
	if _, e = previewNativeSignalChangeSource(ctx, state, request, read); e == nil {
		t.Fatal("expired review reused")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("expired mutated")
	}
	state2, v2 := nativeActionFixture(t)
	request = NativeSignalChangeSourceRequest{v2.MandateID, v2.Revision, digest, true}
	if _, e = previewNativeSignalChangeSource(ctx, state2, request, read); e == nil {
		t.Fatal("due not change-review")
	}
	if _, e = previewNativeSignalChangeSource(ctx, state2, NativeSignalChangeSourceRequest{v2.MandateID, v2.Revision, "raw", true}, read); e == nil {
		t.Fatal("invalid digest")
	}
}

func TestNativeSignalChangeSourceConcurrentConfirmations(t *testing.T) {
	ctx := t.Context()
	state, _, q := nativeChangeFixture(t)
	reader := func(context.Context, string) ([]byte, error) { return []byte("notice February"), nil }
	p, e := previewNativeSignalChangeSource(ctx, state, q, reader)
	if e != nil {
		t.Fatal(e)
	}
	confirm := NativeSignalChangeSourceConfirmRequest{q, p.BaseDigest, p.ReviewDigest}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	type result struct {
		r NativeSignalChangeSourceReceipt
		e error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			r, e := confirmNativeSignalChangeSource(ctx, state, confirm, func(call context.Context, url string) ([]byte, error) {
				entered <- struct{}{}
				<-release
				return reader(call, url)
			})
			results <- result{r, e}
		}()
	}
	<-entered
	<-entered
	close(release)
	a, b := <-results, <-results
	success := 0
	for _, x := range []result{a, b} {
		if x.e == nil && x.r.State == "applied" {
			success++
		}
	}
	if success != 1 {
		t.Fatal(a, b)
	}
	l, e := (Service{}).ListPersonalMemory(ctx, state, "explorer")
	if e != nil || len(l.Items) != 2 {
		t.Fatal(l, e)
	}
}
