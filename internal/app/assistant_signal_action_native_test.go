package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeActionFixture(t *testing.T) (string, NativeSignalTrackView) {
	t.Helper()
	state := t.TempDir()
	source := NativePublicSourceRequest{URL: "https://example.org/notices", Match: "notice", Kind: "signal", AllowPublicRead: true}
	reader := func(context.Context, string) ([]byte, error) { return []byte("notice January"), nil }
	p, e := previewNativePublicSource(t.Context(), state, source, reader)
	if e != nil {
		t.Fatal(e)
	}
	r, e := confirmNativePublicSource(t.Context(), state, NativePublicSourceConfirmRequest{source, p.BaseDigest, p.SourceDigest, p.ReviewDigest}, reader)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeSignalTrackRequest{BaseDigest: r.NewDigest, RecordID: r.RecordID, Title: "test fixture", Match: "notice", EveryMinutes: 15, DurationHours: 3, Checks: 3}
	svc := Service{}
	pr, e := svc.PreviewNativeSignalTrack(t.Context(), state, q)
	if e != nil {
		t.Fatal(e)
	}
	v, e := svc.ConfirmNativeSignalTrack(t.Context(), state, NativeSignalTrackConfirmRequest{q, pr.MandateID, *pr.CreatedAt, *pr.Until, *pr.ValidUntil, pr.ReviewDigest})
	if e != nil {
		t.Fatal(e)
	}
	return state, v
}

func TestNativeSignalCheckOneShotAndControl(t *testing.T) {
	state, v := nativeActionFixture(t)
	s := Service{}
	ctx := t.Context()
	if v.TickAllowed == nil || !*v.TickAllowed || v.SourceURL != "https://example.org/notices" || v.Match != "notice" {
		t.Fatal(v)
	}
	p, e := s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{v.MandateID, v.Revision, "pause"})
	if e != nil || p.Status != "applied" || p.View == nil || p.NewRevision != v.Revision+1 || p.View.Phase != "paused" || *p.View.TickAllowed {
		t.Fatal(p, e)
	}
	rr, e := s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{v.MandateID, p.NewRevision, "resume"})
	if e != nil || rr.View == nil || rr.View.Phase != "due" || !*rr.View.TickAllowed {
		t.Fatal(rr, e)
	}
	now := time.Now().UTC()
	n := 0
	read := func(_ context.Context, url string) ([]byte, error) {
		n++
		if url != v.SourceURL {
			t.Fatal(url)
		}
		cold, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
		if e != nil || cold.LastCheck == nil || cold.LastCheck.Result != personal.SignalPending || cold.ChecksPerformed == nil || *cold.ChecksPerformed != 1 || *cold.TickAllowed {
			t.Fatal("budget must precede read", cold, e)
		}
		return []byte("notice February"), nil
	}
	for _, q := range []NativeSignalTrackCheckRequest{{v.MandateID, v.Revision, true}, {v.MandateID, rr.NewRevision, false}} {
		if _, e = checkNativeSignalTrack(ctx, state, q, func() time.Time { return now }, read); e == nil || n != 0 {
			t.Fatal("preflight", e, n)
		}
	}
	q := NativeSignalTrackCheckRequest{v.MandateID, rr.NewRevision, true}
	receipt, e := checkNativeSignalTrack(ctx, state, q, func() time.Time { return now }, read)
	if e != nil || receipt.Status != "applied" || receipt.NewRevision != q.Revision+1 || receipt.View == nil || receipt.View.LastCheck == nil || receipt.View.LastCheck.Result != personal.SignalChanged || receipt.View.Phase != personal.SignalReview || *receipt.View.TickAllowed || n != 1 {
		t.Fatal(receipt, e, n)
	}
	if _, e = checkNativeSignalTrack(ctx, state, q, func() time.Time { return now }, read); e == nil || n != 1 {
		t.Fatal("replay", e, n)
	}
	q.Revision = receipt.NewRevision
	if _, e = checkNativeSignalTrack(ctx, state, q, func() time.Time { return now.Add(time.Hour) }, read); e == nil || n != 1 {
		t.Fatal("pending review should block", e, n)
	}
	revoke, e := s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{v.MandateID, receipt.NewRevision, "revoke"})
	if e != nil || revoke.View.Phase != "revoked" || revoke.View.ChecksPerformed == nil || *revoke.View.ChecksPerformed != 1 {
		t.Fatal(revoke, e)
	}
}
func TestNativeSignalUnknownAndUnavailable(t *testing.T) {
	state, v, now := nativePastActionFixture(t)
	ctx := t.Context()
	n := 0
	q := NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}
	read := func(context.Context, string) ([]byte, error) { n++; return nil, errors.New("synthetic failure") }
	fail, e := checkNativeSignalTrack(ctx, state, q, func() time.Time { return now }, read)
	if e != nil || fail.Status != "applied" || fail.View.LastCheck.Result != personal.SignalUnavailable || n != 1 || *fail.View.TickAllowed {
		t.Fatal(fail, e)
	}
	q.Revision = fail.NewRevision
	if _, e = checkNativeSignalTrack(ctx, state, q, func() time.Time { return now }, read); e == nil || n != 1 {
		t.Fatal("unavailable immediate replay")
	}
	next := now.Add(16 * time.Minute)
	ok, e := checkNativeSignalTrack(ctx, state, q, func() time.Time { return next }, func(context.Context, string) ([]byte, error) { n++; return []byte("notice January"), nil })
	if e != nil || ok.View.LastCheck.Result != personal.SignalSame || n != 2 {
		t.Fatal(ok, e, n)
	}
	third := next.Add(16 * time.Minute)
	_, e = withNativeSignalMandateMutation(ctx, state, v.MandateID, ok.NewRevision, func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
		if e := m.BeginSignal(third); e != nil {
			return e
		}
		return save(m)
	})
	if e == nil {
		t.Fatal("incomplete reservation must report unknown")
	}
	q.Revision = ok.NewRevision + 1
	if _, e = checkNativeSignalTrack(ctx, state, q, func() time.Time { return third.Add(time.Hour) }, read); e == nil || n != 2 {
		t.Fatal("unknown was replayed", e, n)
	}
}

// 已保存的历史委托模拟两个已到期但不补跑的检查间隔，无需等待 15 分钟。
func nativePastActionFixture(t *testing.T) (string, NativeSignalTrackView, time.Time) {
	t.Helper()
	state := t.TempDir()
	now := time.Now().UTC().Add(-time.Hour)
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	rows, r, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "signal", Text: "notice January", Source: "https://example.org/notices"}, personal.DefaultTTL, now.Add(-time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	if e = withAssistantState(state, seed.name(), true, func(root *os.Root) error { seed.Records = rows; return seed.write(root) }); e != nil {
		t.Fatal(e)
	}
	digest, e := signalDigest(seed.Agent, r.Entry)
	if e != nil {
		t.Fatal(e)
	}
	m, e := personal.NewMandate(personal.MandateSpec{Title: "history", Every: 15 * time.Minute, Checks: 4, Until: now.Add(4 * time.Hour), Signal: &personal.SignalBinding{RecordID: r.ID, Baseline: digest, MatchBytes: len("notice")}}, seed.Agent, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = storeMandate(t.Context(), state, m); e != nil {
		t.Fatal(e)
	}
	v, e := (Service{}).ReadNativeSignalTrackStatus(t.Context(), state, m.ID)
	if e != nil {
		t.Fatal(e)
	}
	return state, v, now
}

func TestNativeSignalWithdrawalAndCancellation(t *testing.T) {
	for _, during := range []string{"withdraw", "cancel"} {
		t.Run(during, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			state, v := nativeActionFixture(t)
			s := Service{}
			now := time.Now().UTC()
			n := 0
			receipt, e := checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}, func() time.Time { return now }, func(context.Context, string) ([]byte, error) {
				n++
				if during == "cancel" {
					cancel()
					return []byte("notice changed"), nil
				}
				l, e := s.ListPersonalMemory(ctx, state, "explorer")
				if e != nil {
					t.Fatal(e)
				}
				q := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: l.BaseDigest, Action: "withdraw", ID: v.RecordID}
				pr, e := s.PreviewPersonalMemoryChange(ctx, state, q)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.ConfirmPersonalMemoryChange(ctx, state, q, pr.ReviewDigest); e != nil {
					t.Fatal(e)
				}
				return []byte("notice changed"), nil
			})
			if e != nil || n != 1 {
				t.Fatal(receipt, e, n)
			}
			cold, e := s.ReadNativeSignalTrackStatus(t.Context(), state, v.MandateID)
			if e != nil || cold.LastCheck == nil || cold.TickAllowed == nil || *cold.TickAllowed || cold.Revision != v.Revision+1 || *cold.ChecksPerformed != 1 {
				t.Fatal(cold, e)
			}
			if during == "cancel" {
				if receipt.Status != "unconfirmed" || receipt.View != nil || receipt.NewRevision != 0 || cold.LastCheck.Result != personal.SignalPending {
					t.Fatal(receipt, cold)
				}
			} else if receipt.Status != "applied" || receipt.View == nil || cold.LastCheck.Result != personal.SignalLost || cold.SourceURL != "" || cold.Match != "" {
				t.Fatal(receipt, cold)
			}
			if _, e = checkNativeSignalTrack(t.Context(), state, NativeSignalTrackCheckRequest{v.MandateID, cold.Revision, true}, func() time.Time { return now.Add(time.Hour) }, func(context.Context, string) ([]byte, error) {
				t.Fatal("re-dispatch after unknown/lost")
				return nil, nil
			}); e == nil {
				t.Fatal("accepted unknown/lost")
			}
			revoke, e := s.ControlNativeSignalTrack(t.Context(), state, NativeSignalTrackControlRequest{v.MandateID, cold.Revision, "revoke"})
			if e != nil || revoke.View == nil || revoke.View.State != "revoked" {
				t.Fatal(revoke, e)
			}
		})
	}
}

func TestNativeSignalNonSignalAndWithdrawnBeforeDispatch(t *testing.T) {
	ctx := t.Context()
	s := Service{}
	state, v := nativeActionFixture(t)
	l, e := s.ListPersonalMemory(ctx, state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	q := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: l.BaseDigest, Action: "withdraw", ID: v.RecordID}
	p, e := s.PreviewPersonalMemoryChange(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest); e != nil {
		t.Fatal(e)
	}
	cold, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
	if e != nil || *cold.TickAllowed || cold.SourceURL != "" || cold.Match != "" || cold.Revision != v.Revision {
		t.Fatal(cold, e)
	}
	noRead := func(context.Context, string) ([]byte, error) { t.Fatal("not authorized"); return nil, nil }
	if _, e = checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}, time.Now, noRead); e == nil {
		t.Fatal("withdrawn before tick")
	}
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	m, e := personal.NewMandate(personal.MandateSpec{Title: "unrelated schedule", Sources: []contract.AgentCapability{contract.CapabilityTodo}, Until: now.Add(time.Hour), Every: time.Minute, Checks: 1}, d.Fingerprint(), now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = storeMandate(ctx, state, m); e != nil {
		t.Fatal(e)
	}
	if _, e = checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{m.ID, m.Revision, true}, time.Now, noRead); e == nil {
		t.Fatal("non-signal check")
	}
	if _, e = s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{m.ID, m.Revision, "revoke"}); e == nil {
		t.Fatal("non-signal control")
	}
	if _, e = s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{v.MandateID, v.Revision, "ack"}); e == nil {
		t.Fatal("ack not exposed")
	}
}

func TestNativeSignalConcurrentOriginalRevision(t *testing.T) {
	state, v := nativeActionFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan NativeSignalTrackActionReceipt, 1)
	errs := make(chan error, 1)
	q := NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}
	go func() {
		r, e := checkNativeSignalTrack(ctx, state, q, func() time.Time { return now }, func(context.Context, string) ([]byte, error) {
			close(entered)
			<-release
			return []byte("notice January"), nil
		})
		done <- r
		errs <- e
	}()
	<-entered
	_, e := checkNativeSignalTrack(ctx, state, q, func() time.Time { return now }, func(context.Context, string) ([]byte, error) { t.Error("second dispatch"); return nil, nil })
	close(release)
	first, fe := <-done, <-errs
	if e == nil || fe != nil || first.Status != "applied" || first.View == nil || *first.View.ChecksPerformed != 1 || first.View.LastCheck.Result != personal.SignalSame {
		t.Fatal(e, first, fe)
	}
}

func TestNativeSignalHistoryUnknownAndRevisionLimit(t *testing.T) {
	for _, mode := range []string{"history_pending", "revision_limit", "revision_over_limit"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			state, v, now := nativePastActionFixture(t)
			s := Service{}
			m, ok, e := readNativeSignalTrack(ctx, state, v.MandateID)
			if e != nil || !ok {
				t.Fatal(e)
			}
			if mode == "history_pending" {
				// 旧 CLI 允许下一计划时隙的独立检查；Native 不将此前未知的历史视为安全。
				if e = m.BeginSignal(now); e != nil {
					t.Fatal(e)
				}
				if e = m.BeginSignal(now.Add(15 * time.Minute)); e != nil {
					t.Fatal(e)
				}
				if e = m.FinishSignal(personal.SignalSame, m.Spec.Signal.Baseline); e != nil {
					t.Fatal(e)
				}
			} else {
				m.Revision = nativeMaxSignalRevision
				if mode == "revision_over_limit" {
					m.Revision++
				}
			}
			if e = withAssistantState(state, m.ID+".json", true, func(root *os.Root) error { return saveCheckpoint(root, m.ID+".json", m) }); e != nil {
				t.Fatal(e)
			}
			before := followupStateSnapshot(t, state)
			cold, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "revision_over_limit" {
				if cold.Status != "unconfirmed" || cold.TickAllowed != nil || cold.Revision != 0 {
					t.Fatal(cold)
				}
			} else {
				if cold.Status != "created" || cold.Revision != m.Revision || cold.TickAllowed == nil || *cold.TickAllowed {
					t.Fatal(cold)
				}
				if mode == "history_pending" && (cold.Phase != "due" || cold.LastCheck == nil || cold.LastCheck.Result != personal.SignalSame) {
					t.Fatal(cold)
				}
			}
			noRead := func(context.Context, string) ([]byte, error) {
				t.Fatal("unknown or overflow dispatched")
				return nil, nil
			}
			if _, e = checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{v.MandateID, m.Revision, true}, time.Now, noRead); e == nil {
				t.Fatal("unknown or overflow accepted")
			}
			if mode != "history_pending" {
				if _, e = s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{v.MandateID, m.Revision, "revoke"}); e == nil {
					t.Fatal("overflow control accepted")
				}
			}
			after := followupStateSnapshot(t, state)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("cold/prohibited actions wrote state")
			}
		})
	}
}
