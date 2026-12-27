package app

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeBaselineFixture(t *testing.T) (string, NativeSignalTrackView, NativeSignalBaselineRequest) {
	t.Helper()
	ctx := t.Context()
	state, v, now := nativePastActionFixture(t)
	read := func(context.Context, string) ([]byte, error) { return []byte("notice February"), nil }
	tick, e := checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}, func() time.Time { return now }, read)
	if e != nil || tick.Status != "applied" || tick.View.LastCheck.Result != personal.SignalChanged {
		t.Fatal(tick, e)
	}
	q := NativeSignalChangeSourceRequest{v.MandateID, tick.NewRevision, tick.View.LastCheck.Digest, true}
	p, e := previewNativeSignalChangeSource(ctx, state, q, read)
	if e != nil {
		t.Fatal(e)
	}
	r, e := confirmNativeSignalChangeSource(ctx, state, NativeSignalChangeSourceConfirmRequest{q, p.BaseDigest, p.ReviewDigest}, read)
	if e != nil {
		t.Fatal(e)
	}
	return state, *tick.View, NativeSignalBaselineRequest{MandateID: v.MandateID, Revision: tick.NewRevision, ChangeDigest: q.ChangeDigest, SignalID: r.RecordID}
}

func TestNativeSignalBaselineContract(t *testing.T) {
	for _, mode := range []string{"same", "changed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			state, v, q := nativeBaselineFixture(t)
			s := Service{}
			before := followupStateSnapshot(t, state)
			for _, bad := range []NativeSignalBaselineRequest{{q.MandateID, q.Revision - 1, q.ChangeDigest, q.SignalID}, {q.MandateID, q.Revision, q.ChangeDigest, v.RecordID}, {q.MandateID, q.Revision, "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", q.SignalID}} {
				if _, e := s.PreviewNativeSignalBaseline(ctx, state, bad); e == nil {
					t.Fatal("bad selection")
				}
			}
			p, e := s.PreviewNativeSignalBaseline(ctx, state, q)
			if e != nil || p.Status != "reviewable" || p.SignalID != q.SignalID || p.PreviousBaselineDigest == q.ChangeDigest || p.OriginalRecordID != v.RecordID || p.Excerpt != "notice February" || p.SourceURL != v.SourceURL || p.Checks != v.Checks || p.ChecksPerformed != *v.ChecksPerformed || !p.NextAt.Equal(*v.NextAt) || !p.MandateUntil.Equal(*v.Until) {
				t.Fatal(p, e)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("preview mutated")
			}
			confirm := NativeSignalBaselineConfirmRequest{q, p.BaseDigest, p.ReviewDigest}
			bad := confirm
			bad.ReviewDigest = p.BaseDigest
			if _, e = s.ConfirmNativeSignalBaseline(ctx, state, bad); e == nil {
				t.Fatal("bad proof")
			}
			r, e := s.ConfirmNativeSignalBaseline(ctx, state, confirm)
			if e != nil || r.Status != "applied" || r.NewRevision != v.Revision+1 || r.View == nil || r.View.LastCheck.Result != personal.SignalAccepted || r.View.LastCheck.Digest != q.ChangeDigest || *r.View.ChecksPerformed != *v.ChecksPerformed || !r.View.NextAt.Equal(*v.NextAt) || !r.View.Until.Equal(*v.Until) {
				t.Fatal(r, e)
			}
			after := followupStateSnapshot(t, state)
			if len(after) != len(before) {
				t.Fatal("ack added resources")
			}
			for name, bytes := range before {
				if filepath.Base(name) != v.MandateID+".json" && after[name] != bytes {
					t.Fatal("ack altered unrelated", name)
				}
			}
			if _, e = s.ConfirmNativeSignalBaseline(ctx, state, confirm); e == nil {
				t.Fatal("stale replay")
			}
			contents := "notice February"
			want := personal.SignalSame
			if mode == "changed" {
				contents = "notice January"
				want = personal.SignalChanged
			}
			n := 0
			next, e := checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{v.MandateID, r.NewRevision, true}, time.Now, func(context.Context, string) ([]byte, error) { n++; return []byte(contents), nil })
			if e != nil || next.Status != "applied" || next.View.LastCheck.Result != want || n != 1 || *next.View.ChecksPerformed != *v.ChecksPerformed+1 {
				t.Fatal(next, e, n)
			}

			if mode == "changed" {
				// 回到旧网页文字仍是对新比较基准的一次变化；原始早期记录不能替代本次观察。
				r2 := NativeSignalChangeSourceRequest{v.MandateID, next.NewRevision, next.View.LastCheck.Digest, true}
				raw := func(context.Context, string) ([]byte, error) { return []byte(contents), nil }
				p2, e := previewNativeSignalChangeSource(ctx, state, r2, raw)
				if e != nil || p2.Status != "reviewable" {
					t.Fatal(p2, e)
				}
				record, e := confirmNativeSignalChangeSource(ctx, state, NativeSignalChangeSourceConfirmRequest{r2, p2.BaseDigest, p2.ReviewDigest}, raw)
				if e != nil || record.RecordID == v.RecordID {
					t.Fatal(record, e)
				}
				q2 := NativeSignalBaselineRequest{r2.MandateID, r2.Revision, r2.ChangeDigest, record.RecordID}
				plan, e := s.PreviewNativeSignalBaseline(ctx, state, q2)
				if e != nil || plan.PreviousBaselineDigest != q.ChangeDigest || plan.ChangeDigest != p.PreviousBaselineDigest {
					t.Fatal(plan, e)
				}
				r3, e := s.ConfirmNativeSignalBaseline(ctx, state, NativeSignalBaselineConfirmRequest{q2, plan.BaseDigest, plan.ReviewDigest})
				if e != nil || r3.Status != "applied" || r3.View.LastCheck.Result != personal.SignalAccepted || r3.View.LastCheck.Digest != plan.ChangeDigest || *r3.View.ChecksPerformed != *next.View.ChecksPerformed {
					t.Fatal(r3, e)
				}
			}
		})
	}
}

func TestNativeSignalBaselineStalesPriorReviewDecisionAndFollowup(t *testing.T) {
	for _, mode := range []string{"pending_followup", "saved_followup"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			state, v, q := nativeBaselineFixture(t)
			s := Service{}
			list, e := s.ListPersonalMemory(ctx, state, "explorer")
			if e != nil {
				t.Fatal(e)
			}
			add := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "intent", Text: "synthetic issue", TTLHours: 48}
			addPreview, e := s.PreviewPersonalMemoryChange(ctx, state, add)
			if e != nil {
				t.Fatal(e)
			}
			intent, e := s.ConfirmPersonalMemoryChange(ctx, state, add, addPreview.ReviewDigest)
			if e != nil {
				t.Fatal(e)
			}
			choice := SignalReviewRequest{StateDir: state, ID: v.MandateID, Revision: v.Revision, IntentID: intent.RecordID, SignalID: q.SignalID}
			if _, e = s.ReviewSignal(ctx, choice); e != nil {
				t.Fatal(e)
			}
			decision := SignalDecisionRequest{SignalReviewRequest: choice, Choice: "follow_up", Until: time.Now().Add(time.Hour)}
			pr, e := s.DecideSignal(ctx, decision, "")
			if e != nil {
				t.Fatal(e)
			}
			saved, e := s.DecideSignal(ctx, decision, pr.Digest)
			if e != nil || !saved.Saved {
				t.Fatal(saved, e)
			}
			follow := SignalFollowupRequest{SignalReviewRequest: choice, DecisionVersion: saved.Version, Text: "synthetic next step", Due: time.Now().Add(20 * time.Minute)}
			fp, e := s.PrepareSignalFollowup(ctx, follow, "")
			if e != nil || fp.Digest == "" {
				t.Fatal(fp, e)
			}
			if mode == "saved_followup" {
				fr, e := s.PrepareSignalFollowup(ctx, follow, fp.Digest)
				if e != nil || fr.State != "created" {
					t.Fatal(fr, e)
				}
			}
			old, e := s.SignalDecisionStatus(ctx, choice)
			if e != nil || old.State != "active" {
				t.Fatal(old, e)
			}
			p, e := s.PreviewNativeSignalBaseline(ctx, state, q)
			if e != nil {
				t.Fatal(e)
			}
			before := followupStateSnapshot(t, state)
			receipt, e := s.ConfirmNativeSignalBaseline(ctx, state, NativeSignalBaselineConfirmRequest{q, p.BaseDigest, p.ReviewDigest})
			if e != nil || receipt.Status != "applied" {
				t.Fatal(receipt, e)
			}
			after := followupStateSnapshot(t, state)
			if len(before) != len(after) {
				t.Fatal("unexpected resources after acknowledgement")
			}
			for name, bytes := range before {
				if filepath.Base(name) != v.MandateID+".json" && after[name] != bytes {
					t.Fatal("unrelated edited", name)
				}
			}
			if _, e = s.ReviewSignal(ctx, choice); e == nil {
				t.Fatal("old review still authorized")
			}
			current, e := s.SignalDecisionStatus(ctx, choice)
			if e != nil || current.State != "stale" {
				t.Fatal(current, e)
			}
			if _, e = s.PrepareSignalFollowup(ctx, follow, fp.Digest); e == nil {
				t.Fatal("old selection still authorized")
			}
			if !reflect.DeepEqual(after, followupStateSnapshot(t, state)) {
				t.Fatal("old request mutated state")
			}
		})
	}
}

func TestNativeSignalBaselineRejectsWrongRecordAndCAS(t *testing.T) {
	ctx := t.Context()
	state, v, q := nativeBaselineFixture(t)
	s := Service{}
	l, e := s.ListPersonalMemory(ctx, state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	insert := func(text, source string, created time.Time, ttl time.Duration) PersonalRecord {
		list, e := s.ListPersonalMemory(ctx, state, "explorer")
		if e != nil {
			t.Fatal(e)
		}
		_, r, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "signal", Source: source, Text: text}, ttl, created)
		if e != nil {
			t.Fatal(e)
		}
		_, _, _, e = withNativePersonalMutation(state, seed, list.BaseDigest, func(f *personalFile, _ time.Time) (PersonalRecord, error) {
			f.Records = append(f.Records, r)
			return r, nil
		})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	earlier := insert("notice February", v.SourceURL, v.LastCheck.At.Add(-time.Minute), time.Hour*24)
	wrong := insert("notice February", "https://example.org/elsewhere", time.Now().Add(-time.Minute), time.Hour)
	expired := insert("notice February", v.SourceURL, v.LastCheck.At, time.Minute)
	for _, r := range []PersonalRecord{earlier, wrong, expired} {
		bad := q
		bad.SignalID = r.ID
		if _, e = s.PreviewNativeSignalBaseline(ctx, state, bad); e == nil {
			t.Fatal("unqualified selection", r.ID)
		}
	}
	p, e := s.PreviewNativeSignalBaseline(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	duplicate := insert("notice February", v.SourceURL, time.Now(), time.Hour)
	// 同一摘要与新证据的另一条实际ID也可显式选择，但不能套用旧选择的确认。
	other := q
	other.SignalID = duplicate.ID
	alternative, e := s.PreviewNativeSignalBaseline(ctx, state, other)
	if e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	if _, e = s.ConfirmNativeSignalBaseline(ctx, state, NativeSignalBaselineConfirmRequest{q, p.BaseDigest, p.ReviewDigest}); e == nil {
		t.Fatal("stale memory base")
	}
	if _, e = s.ConfirmNativeSignalBaseline(ctx, state, NativeSignalBaselineConfirmRequest{q, alternative.BaseDigest, alternative.ReviewDigest}); e == nil {
		t.Fatal("changed selected id")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("invalid confirmation wrote")
	}
	l, e = s.ListPersonalMemory(ctx, state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	withdraw := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: l.BaseDigest, Action: "withdraw", ID: other.SignalID}
	wp, e := s.PreviewPersonalMemoryChange(ctx, state, withdraw)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ConfirmPersonalMemoryChange(ctx, state, withdraw, wp.ReviewDigest); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ConfirmNativeSignalBaseline(ctx, state, NativeSignalBaselineConfirmRequest{other, alternative.BaseDigest, alternative.ReviewDigest}); e == nil {
		t.Fatal("withdrawn selected record")
	}
	if _, e = s.PreviewNativeSignalBaseline(ctx, state, other); e == nil {
		t.Fatal("withdrawn selection")
	}
}

func TestNativeSignalBaselineConcurrentConfirmation(t *testing.T) {
	ctx := t.Context()
	state, v, q := nativeBaselineFixture(t)
	s := Service{}
	p, e := s.PreviewNativeSignalBaseline(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	req := NativeSignalBaselineConfirmRequest{q, p.BaseDigest, p.ReviewDigest}
	start := make(chan struct{})
	result := make(chan NativeSignalBaselineReceipt, 2)
	errc := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { <-start; r, e := s.ConfirmNativeSignalBaseline(ctx, state, req); result <- r; errc <- e }()
	}
	close(start)
	a, b, e1, e2 := <-result, <-result, <-errc, <-errc
	success := 0
	for _, r := range []NativeSignalBaselineReceipt{a, b} {
		if r.Status == "applied" {
			success++
		}
	}
	cold, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
	if e != nil || success != 1 || cold.Revision != v.Revision+1 || cold.LastCheck.Result != personal.SignalAccepted || *cold.ChecksPerformed != *v.ChecksPerformed {
		t.Fatal(a, b, e1, e2, cold, e)
	}
}
