package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestSignalReviewReadOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, q, entry := signalFixture(t)
		ctx := t.Context()
		svc := Service{}
		add := func(scope PersonalScope, e PersonalEntry, ttl time.Duration) PersonalRecord {
			t.Helper()
			r, err := scope.Add(e, ttl)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		intent := add(s, PersonalEntry{Kind: "intent", Text: "寻找线下学习机会"}, 0)
		constraint := add(s, PersonalEntry{Kind: "constraint", Text: "只花一小时核实"}, 0)
		m, err := svc.TrackSignal(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		tick := MandateCommand{Action: "tick", StateDir: s.StateDir, ID: m.ID}
		tick.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
			digest, err := signalDigest(m.AgentDigest, entry)
			return SourceExcerpt{Entry: entry, Digest: digest, ObservedAt: time.Now()}, err
		}
		entry.Text = "报名已经开始"
		change, err := svc.RunMandate(ctx, tick)
		if err != nil || change.Phase != "review_change" {
			t.Fatal(change, err)
		}
		time.Sleep(time.Second)
		first := add(s, entry, 0)
		req := SignalReviewRequest{StateDir: s.StateDir, ID: m.ID, Revision: change.Revision, IntentID: intent.ID, ConstraintID: constraint.ID, SignalID: first.ID}
		snapshot := func() map[string]string {
			t.Helper()
			dir, err := assistantRoot(s.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]string{}
			for _, f := range files {
				if f.IsDir() {
					t.Fatal("unexpected directory", f.Name())
				}
				raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
				if err != nil {
					t.Fatal(err)
				}
				out[f.Name()] = string(raw)
			}
			return out
		}
		before := snapshot()
		v, err := svc.ReviewSignal(ctx, req)
		if err != nil || v.Intent.ID != intent.ID || v.Constraint == nil || v.Constraint.ID != constraint.ID || v.Signal.ID != first.ID || v.Change.Digest != change.Excerpt.Digest || v.BaselineDigest != m.Spec.Signal.Baseline || v.Assessment != "insufficient_evidence" || v.NextCheck == "" {
			t.Fatal(v, err)
		}
		for _, edit := range []func(*SignalReviewRequest){
			func(r *SignalReviewRequest) { r.Revision-- },
			func(r *SignalReviewRequest) { r.SignalID = q.RecordID },
			func(r *SignalReviewRequest) { r.IntentID = constraint.ID },
			func(r *SignalReviewRequest) { r.ConstraintID = intent.ID },
			func(r *SignalReviewRequest) { r.SignalID = "../bad" },
		} {
			bad := req
			edit(&bad)
			if got, err := svc.ReviewSignal(ctx, bad); err == nil || got.Intent.ID != "" {
				t.Fatal("accepted invalid selection", got, err)
			}
		}
		if !reflect.DeepEqual(before, snapshot()) {
			t.Fatal("review modified state")
		}
		ack := MandateCommand{Action: "ack", StateDir: s.StateDir, ID: m.ID, Revision: change.Revision, Confirm: change.Excerpt.Digest}
		if _, err = svc.RunMandate(ctx, ack); err != nil {
			t.Fatal(err)
		}
		if _, err = svc.ReviewSignal(ctx, req); err == nil {
			t.Fatal("accepted acknowledged selection")
		}
		time.Sleep(q.Every)
		entry.Text = "报名已经结束"
		second, err := svc.RunMandate(ctx, tick)
		if err != nil || second.Phase != "review_change" {
			t.Fatal(second, err)
		}
		time.Sleep(time.Second)
		newSignal := add(s, entry, 0)
		req.Revision = second.Revision
		if _, err = svc.ReviewSignal(ctx, req); err == nil {
			t.Fatal("accepted previous change")
		}
		req.SignalID = newSignal.ID
		v, err = svc.ReviewSignal(ctx, req)
		if err != nil || v.BaselineDigest != firstDigest(t, m.AgentDigest, first.Entry) || v.Change.Digest != second.Excerpt.Digest {
			t.Fatal(v, err)
		}
		other, err := SelectAssistant("organizer", "")
		if err != nil {
			t.Fatal(err)
		}
		foreign := add(PersonalScope{StateDir: s.StateDir, Agent: other, Category: "memory"}, PersonalEntry{Kind: "intent", Text: "私有其他角色"}, 0)
		bad := req
		bad.IntentID = foreign.ID
		if _, err = svc.ReviewSignal(ctx, bad); err == nil {
			t.Fatal("accepted another role")
		}
		drift := add(s, PersonalEntry{Kind: "signal", Text: entry.Text, Source: "https://example.org/other"}, 0)
		bad = req
		bad.SignalID = drift.ID
		if _, err = svc.ReviewSignal(ctx, bad); err == nil {
			t.Fatal("accepted source drift")
		}
		if _, err = s.Close(newSignal.ID, true); err != nil {
			t.Fatal(err)
		}
		if _, err = svc.ReviewSignal(ctx, req); err == nil {
			t.Fatal("accepted withdrawn signal")
		}
		req.SignalID = add(s, entry, time.Second).ID
		time.Sleep(time.Second)
		if _, err = svc.ReviewSignal(ctx, req); err == nil {
			t.Fatal("accepted expired signal")
		}
		req.SignalID = add(s, entry, 0).ID
		time.Sleep(q.Duration)
		if _, err = svc.ReviewSignal(ctx, req); err == nil {
			t.Fatal("accepted expired mandate")
		}
	})
}

func firstDigest(t *testing.T, role string, e PersonalEntry) string {
	t.Helper()
	d, err := signalDigest(role, e)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// 同一内容在不同观察周期再次出现：既有普通摘录不冒充新观察，绑定确认能无重复地收口。
func TestSignalReviewRecurringSourceConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, q, entry := signalFixture(t)
		ctx := t.Context()
		svc := Service{}
		intent, err := s.Add(PersonalEntry{Kind: "intent", Text: "核对是否值得报名"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		m, err := svc.TrackSignal(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		original := entry
		tick := MandateCommand{Action: "tick", StateDir: s.StateDir, ID: m.ID}
		tick.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
			d, err := signalDigest(m.AgentDigest, entry)
			return SourceExcerpt{Entry: entry, Digest: d, ObservedAt: time.Now()}, err
		}
		entry.Text = "报名已经开始"
		first, err := svc.RunMandate(ctx, tick)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		d := first.Excerpt.Digest
		src := DiscoverySource{Kind: "signal", URL: q.URL, Match: q.Match, MandateID: m.ID, MandateRevision: first.Revision}
		rec, err := svc.saveSourceObservation(ctx, s.StateDir, src, s.Agent, entry, d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.RunMandate(ctx, MandateCommand{Action: "ack", ID: m.ID, StateDir: s.StateDir, Revision: first.Revision, Confirm: d}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(q.Every)
		entry = original
		second, err := svc.RunMandate(ctx, tick)
		if err != nil || second.Phase != "review_change" {
			t.Fatal(second, err)
		}
		time.Sleep(time.Second)
		d = second.Excerpt.Digest
		qr := SignalReviewRequest{StateDir: s.StateDir, ID: m.ID, Revision: second.Revision, IntentID: intent.ID, SignalID: q.RecordID}
		if _, err = svc.ReviewSignal(ctx, qr); err == nil {
			t.Fatal("old baseline accepted as current observation")
		}
		// 原默认行为保持：相同摘录不延展有效期，也不另建记录。
		defaultRec, err := svc.saveSourceObservation(ctx, s.StateDir, DiscoverySource{Kind: "signal", URL: q.URL, Match: q.Match}, s.Agent, entry, d)
		if err != nil || defaultRec.ID != q.RecordID {
			t.Fatal(defaultRec, err)
		}
		if _, err = svc.saveSourceObservation(ctx, s.StateDir, src, s.Agent, entry, d); err == nil {
			t.Fatal("stale revision accepted")
		}
		src.MandateRevision = second.Revision
		if err := withAssistantState(s.StateDir, m.ID+".json", true, func(_ *os.Root) error {
			if _, err := svc.saveSourceObservation(ctx, s.StateDir, src, s.Agent, entry, d); err == nil {
				t.Fatal("confirmed while mandate transition lock held")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		fresh, err := svc.saveSourceObservation(ctx, s.StateDir, src, s.Agent, entry, d)
		if err != nil || fresh.ID == q.RecordID || fresh.ID == rec.ID || fresh.Created.Before(second.History[len(second.History)-1].At) {
			t.Fatal(fresh, err)
		}
		again, err := svc.saveSourceObservation(ctx, s.StateDir, src, s.Agent, entry, d)
		if err != nil || again.ID != fresh.ID || !again.Created.Equal(fresh.Created) {
			t.Fatal(again, err)
		}
		qr.SignalID = fresh.ID
		v, err := svc.ReviewSignal(ctx, qr)
		if err != nil || v.Original.ID != q.RecordID || v.Signal.ID != fresh.ID || v.BaselineDigest != first.Excerpt.Digest {
			t.Fatal(v, err)
		}
		before, err := s.All()
		if err != nil {
			t.Fatal(err)
		}
		src.Match = "错误定位"
		if _, err = svc.saveSourceObservation(ctx, s.StateDir, src, s.Agent, entry, d); err == nil {
			t.Fatal("wrong match accepted")
		}
		after, err := s.All()
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatal("rejected confirmation mutated records", err)
		}
	})
}
