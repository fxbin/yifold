package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

func signalFixture(t *testing.T) (PersonalScope, SignalRequest, PersonalEntry) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	s := PersonalScope{StateDir: t.TempDir(), Agent: d, Category: "memory"}
	e := PersonalEntry{Kind: "signal", Text: "报名尚未开始", Source: "https://example.org/course"}
	r, err := s.Add(e, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	q := SignalRequest{StateDir: s.StateDir, RecordID: r.ID, URL: r.Source, Match: "报名", Title: "关注课程", Every: time.Hour, Duration: 8 * time.Hour, Checks: 4}
	return s, q, e
}

func TestSignalMandateChangeReviewAndLimits(t *testing.T) { synctest.Test(t, checkSignalMandate) }
func checkSignalMandate(t *testing.T) {
	s, q, e := signalFixture(t)
	ctx := t.Context()
	svc := Service{}
	m, err := svc.TrackSignal(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	now := m.Created
	calls := 0
	cmd := MandateCommand{Action: "tick", StateDir: s.StateDir, ID: m.ID}
	cmd.readSignal = func(ctx context.Context, src DiscoverySource) (SourceExcerpt, error) {
		calls++
		if src.URL != q.URL || src.Match != q.Match || src.Kind != "signal" || src.Export != nil {
			t.Fatal(src)
		}
		status, err := svc.RunMandate(ctx, MandateCommand{Action: "status", ID: m.ID, StateDir: q.StateDir})
		if err != nil || len(status.History) != calls || status.History[calls-1].Signal != "pending" {
			t.Fatal(status, err)
		}
		if calls == 2 {
			return SourceExcerpt{}, errors.New("network failure")
		}
		if calls >= 3 {
			e.Text = "报名已经开始"
		}
		digest, err := signalDigest(m.AgentDigest, e)
		return SourceExcerpt{Entry: e, Digest: digest, ObservedAt: now}, err
	}
	apply := func(c MandateCommand) (MandateView, error) {
		return (Service{}).runMandate(ctx, c, func() time.Time { return now })
	}
	tick := func() MandateView {
		t.Helper()
		v, err := apply(cmd)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	same := tick()
	if same.Assessment != personal.Clear || same.Excerpt != nil || tick().Checked || calls != 1 {
		t.Fatal(same, calls)
	}
	time.Sleep(q.Every)
	now = time.Now()
	failed := tick()
	if failed.Assessment != personal.Unknown || failed.History[1].Signal != "unavailable" || tick().Checked || calls != 2 {
		t.Fatal(failed)
	}
	time.Sleep(q.Every)
	now = time.Now()
	change := tick()
	if change.Phase != "review_change" || change.Excerpt == nil || change.Excerpt.Entry.Text != e.Text || tick().Checked || calls != 3 {
		t.Fatal(change)
	}
	dir, _ := assistantRoot(q.StateDir)
	raw, err := os.ReadFile(filepath.Join(dir, m.ID+".json"))
	if err != nil || strings.Contains(string(raw), q.URL) || strings.Contains(string(raw), q.Match) {
		t.Fatal("checkpoint copied source", err)
	}
	items, err := svc.MandateInbox(ctx, q.StateDir)
	if err != nil || len(items) != 1 || items[0].ID != m.ID || !strings.Contains(items[0].Detail, "变化") {
		t.Fatal(items, err)
	}
	rows, err := s.List(false)
	if err != nil || len(rows) != 1 || rows[0].Text == e.Text {
		t.Fatal("unconfirmed memory")
	}
	ack := cmd
	ack.Action = "ack"
	ack.Revision = change.Revision
	ack.Confirm = m.Spec.Signal.Baseline
	if _, err = apply(ack); err == nil {
		t.Fatal("wrong digest accepted")
	}
	ack.Confirm = change.Excerpt.Digest
	ack.Revision--
	if _, err = apply(ack); err == nil {
		t.Fatal("stale revision accepted")
	}
	ack.Revision++
	accepted, err := apply(ack)
	if err != nil || accepted.Revision != change.Revision+1 || accepted.Phase != "waiting" || accepted.Assessment != personal.Unknown {
		t.Fatal(accepted, err)
	}
	if _, err = apply(ack); err == nil {
		t.Fatal("double acknowledgement")
	}
	time.Sleep(q.Every)
	now = time.Now()
	old := cmd
	old.control = mandateControl(change.Mandate)
	if _, err = apply(old); !errors.Is(err, errMandateChanged) {
		t.Fatal("old host still authorized", err)
	}
	final := tick()
	if final.Phase != "exhausted" || final.History[3].Signal != "same" || tick().Checked || calls != 4 {
		t.Fatal(final, calls)
	}
}

func TestSignalMandateStopsBeforeDisclosure(t *testing.T) {
	for _, mode := range []string{"withdraw", "during", "deadline", "pause", "revoke", "cancel", "drift"} {
		t.Run(mode, func(t *testing.T) {
			s, q, e := signalFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			svc := Service{}
			m, err := svc.TrackSignal(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			now := m.Created
			clock := func() time.Time { return now }
			forget := func() {
				if _, err := s.Close(q.RecordID, true); err != nil {
					t.Fatal(err)
				}
			}
			cmd := MandateCommand{ID: m.ID, StateDir: s.StateDir, Action: "tick"}
			calls := 0
			cmd.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
				calls++
				if mode == "during" {
					forget()
				} else {
					t.Fatal("unexpected dispatch", mode)
				}
				return SourceExcerpt{Entry: e, Digest: m.Spec.Signal.Baseline}, nil
			}
			switch mode {
			case "withdraw":
				forget()
			case "deadline":
				now = m.Spec.Until
			case "pause", "revoke":
				action := cmd
				action.Action, action.Revision = mode, m.Revision
				if _, err = svc.runMandate(ctx, action, clock); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
			case "drift":
				p, err := s.CorrectMemory(ctx, q.RecordID, "报名结束", "")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.CorrectMemory(ctx, q.RecordID, "报名结束", p.Digest); err != nil {
					t.Fatal(err)
				}
			}
			v, err := svc.runMandate(ctx, cmd, clock)
			if mode == "cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				return
			}
			if err != nil || v.Excerpt != nil || calls > 1 {
				t.Fatal(v, err)
			}
			if mode == "withdraw" || mode == "during" || mode == "drift" {
				if v.Phase != "source_lost" || (mode == "during") != (calls == 1) {
					t.Fatal(v, calls)
				}
				now = now.Add(q.Every)
				if next, err := svc.runMandate(ctx, cmd, clock); err != nil || next.Checked || calls > 1 {
					t.Fatal(next, err)
				}
			} else if v.Checked || calls != 0 {
				t.Fatal(v, calls)
			}
		})
	}
}

func TestSignalGrantRequiresExplicitAddressAndBoundedBudget(t *testing.T) {
	s, q, e := signalFixture(t)
	svc := Service{}
	for _, mutate := range []func(*SignalRequest){
		func(q *SignalRequest) { q.URL = "https://example.org/other" },
		func(q *SignalRequest) { q.Match = "不存在" },
		func(q *SignalRequest) { q.Every = time.Minute },
		func(q *SignalRequest) { q.Duration = 25 * time.Hour },
		func(q *SignalRequest) { q.Checks = 513 },
		func(q *SignalRequest) { q.RecordID = "../record" },
	} {
		bad := q
		mutate(&bad)
		if _, err := svc.TrackSignal(t.Context(), bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, addr := range []string{"https://127.0.0.1", "https://example.org/?a=b", "https://user@example.org", "http://example.org", "导出 · example"} {
		e.Source = addr
		r, err := s.Add(e, 0)
		if err != nil {
			t.Fatal(err)
		}
		q.RecordID, q.URL = r.ID, addr
		if _, err = svc.TrackSignal(t.Context(), q); err == nil {
			t.Fatal(addr)
		}
	}
	if rows, err := svc.ListMandates(t.Context(), s.StateDir); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestSignalWatchEndsDuringRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q, _ := signalFixture(t)
		svc := Service{}
		m, err := svc.TrackSignal(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		cmd := MandateCommand{ID: m.ID, StateDir: q.StateDir}
		called := false
		cmd.readSignal = func(ctx context.Context, _ DiscoverySource) (SourceExcerpt, error) {
			called = true
			<-ctx.Done()
			return SourceExcerpt{}, ctx.Err()
		}
		if err := svc.WatchMandate(t.Context(), cmd, time.Minute, func(MandateView) error { t.Fatal("late result"); return nil }); err != nil || !called {
			t.Fatal(err, called)
		}
		cmd.Action = "status"
		result, err := svc.RunMandate(t.Context(), cmd)
		if err != nil || len(result.History) != 1 || result.History[0].Signal != "unavailable" {
			t.Fatal(result, err)
		}
	})
}

func TestSignalUnavailableThenWithdrawn(t *testing.T) {
	s, q, _ := signalFixture(t)
	svc := Service{}
	m, err := svc.TrackSignal(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	cmd := MandateCommand{ID: m.ID, StateDir: q.StateDir, Action: "tick"}
	calls := 0
	cmd.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
		calls++
		return SourceExcerpt{}, errors.New("timeout")
	}
	if _, err = svc.RunMandate(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Close(q.RecordID, true); err != nil {
		t.Fatal(err)
	}
	v, err := svc.runMandate(t.Context(), cmd, func() time.Time { return m.Created.Add(2 * q.Every) })
	if err != nil || calls != 1 || v.Phase != "source_lost" || len(v.History) != 2 || !v.History[1].Changed {
		t.Fatal(v, err, calls)
	}
}
