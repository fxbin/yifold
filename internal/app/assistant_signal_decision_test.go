package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
)

func decisionFixture(t *testing.T) (PersonalScope, SignalReviewRequest) {
	t.Helper()
	scope, track, e := signalFixture(t)
	svc := Service{}
	m, err := svc.TrackSignal(t.Context(), track)
	if err != nil {
		t.Fatal(err)
	}
	e.Text = "报名开始于周三"
	digest, err := signalDigest(m.AgentDigest, e)
	if err != nil {
		t.Fatal(err)
	}
	m, err = svc.RunMandate(t.Context(), MandateCommand{StateDir: scope.StateDir, ID: m.ID, Action: "tick", readSignal: func(context.Context, DiscoverySource) (SourceExcerpt, error) {
		return SourceExcerpt{Entry: e, Digest: digest}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := scope.Add(e, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	i, err := scope.Add(PersonalEntry{Text: "寻找短期课程", Kind: "intent"}, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return scope, SignalReviewRequest{StateDir: scope.StateDir, ID: m.ID, Revision: m.Revision, IntentID: i.ID, SignalID: r.ID}
}

func TestSignalDecisionLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "irrelevant", Until: time.Now().Add(30 * time.Minute)}
		s, err := svc.SignalDecisionStatus(ctx, q)
		if err != nil || s.State != "missing" {
			t.Fatal(s, err)
		}
		dir, err := assistantRoot(q.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		list, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		p, err := svc.DecideSignal(ctx, d, "")
		if err != nil || p.Saved || p.Version != 1 || p.Digest == "" {
			t.Fatal(p, err)
		}
		after, err := os.ReadDir(dir)
		if err != nil || len(after) != len(list) {
			t.Fatal("preview wrote file", err)
		}
		bad := d
		bad.Choice = "follow_up"
		if _, err = svc.DecideSignal(ctx, bad, p.Digest); err == nil {
			t.Fatal("substituted choice")
		}
		s, err = svc.SignalDecisionStatus(ctx, q)
		if err != nil || s.State != "missing" {
			t.Fatal(s, err)
		}
		saved, err := svc.DecideSignal(ctx, d, p.Digest)
		if err != nil || !saved.Saved || saved.Version != 1 {
			t.Fatal(saved, err)
		}
		if _, err = svc.DecideSignal(ctx, d, p.Digest); err == nil {
			t.Fatal("replayed confirmation")
		}
		s, err = (Service{}).SignalDecisionStatus(ctx, q)
		if err != nil || s.State != "active" || s.Choice != "irrelevant" || s.Version != 1 {
			t.Fatal(s, err)
		}
		before, err := svc.RunMandate(ctx, MandateCommand{StateDir: q.StateDir, ID: q.ID, Action: "status"})
		if err != nil || before.Revision != q.Revision || len(before.History) != 1 || before.Phase != "review_change" {
			t.Fatal(before, err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, signalDecisionFilename(q.ID)))
		if err != nil || strings.Contains(string(raw), "短期课程") || strings.Contains(string(raw), "报名") || strings.Contains(string(raw), "example.org") {
			t.Fatal("copied private source or wrong receipt", err)
		}
		d.ExpectedVersion = s.Version
		d.Choice = "defer"
		d.Until = time.Now().Add(time.Minute)
		p, err = svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		saved, err = svc.DecideSignal(ctx, d, p.Digest)
		if err != nil || saved.Version != 2 {
			t.Fatal(saved, err)
		}
		time.Sleep(time.Minute)
		s, err = svc.SignalDecisionStatus(ctx, q)
		if err != nil || s.State != "expired" || s.Choice != "" {
			t.Fatal(s, err)
		}
		d.ExpectedVersion = 2
		d.Choice = "mistaken"
		d.Until = time.Now().Add(20 * time.Minute)
		p, err = svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = scope.Close(q.IntentID, true); err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(ctx, d, p.Digest); err == nil {
			t.Fatal("confirmed after memory withdrawal")
		}
		d.Choice = "withdraw"
		d.Until = time.Time{}
		p, err = svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		saved, err = svc.DecideSignal(ctx, d, p.Digest)
		if err != nil || saved.Version != 3 {
			t.Fatal(saved, err)
		}
		s, err = svc.SignalDecisionStatus(ctx, q)
		if err != nil || s.State != "withdrawn" || s.Choice != "" {
			t.Fatal(s, err)
		}
	})
}

func TestSignalDecisionBoundsAndConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, q := decisionFixture(t)
		ctx := t.Context()
		svc := Service{}
		now := time.Now()
		base := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: now.Add(time.Hour)}
		// 信号在一小时后立即到期；相等可登记，晚一纳秒不行。
		p, err := svc.DecideSignal(ctx, base, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, edit := range []func(*SignalDecisionRequest){
			func(x *SignalDecisionRequest) { x.Until = x.Until.Add(time.Nanosecond) },
			func(x *SignalDecisionRequest) { x.Until = now },
			func(x *SignalDecisionRequest) { x.ExpectedVersion = 1 },
			func(x *SignalDecisionRequest) { x.Choice = "execute" },
			func(x *SignalDecisionRequest) { x.Choice = "withdraw" },
			func(x *SignalDecisionRequest) { x.ID = "../other" },
			func(x *SignalDecisionRequest) { x.Revision++ },
			func(x *SignalDecisionRequest) { x.ConstraintID = q.IntentID },
		} {
			x := base
			edit(&x)
			if _, err := svc.DecideSignal(ctx, x, ""); err == nil {
				t.Fatal("accepted invalid preview", x)
			}
		}
		other, err := s.Add(PersonalEntry{Text: "同一目标的另一个记录", Kind: "intent"}, 2*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		x := base
		x.IntentID = other.ID
		if _, err := svc.DecideSignal(ctx, x, p.Digest); err == nil {
			t.Fatal("confirmation crossed IDs")
		}
		x = base
		x.Until = x.Until.Add(-time.Nanosecond)
		if _, err := svc.DecideSignal(ctx, x, p.Digest); err == nil {
			t.Fatal("confirmation crossed expiry")
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := svc.DecideSignal(canceled, base, p.Digest); err == nil {
			t.Fatal("canceled operation persisted")
		}
		_, _, f, err := decisionScope(q)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{q.ID + ".json", f.name()} {
			if err = withAssistantState(q.StateDir, name, true, func(_ *os.Root) error {
				if _, e := svc.DecideSignal(ctx, base, p.Digest); e == nil {
					t.Fatal("saved during competing writer", name)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		ready := make(chan struct{})
		res := make(chan error, 2)
		for range 2 {
			go func() { <-ready; _, err := svc.DecideSignal(ctx, base, p.Digest); res <- err }()
		}
		close(ready)
		a, b := <-res, <-res
		if (a == nil) == (b == nil) {
			t.Fatal("wanted one successful write", a, b)
		}
		if st, err := svc.SignalDecisionStatus(ctx, q); err != nil || st.State != "active" || st.Version != 1 {
			t.Fatal(st, err)
		}
		different := q
		different.IntentID = other.ID
		if st, err := svc.SignalDecisionStatus(ctx, different); err != nil || st.State != "missing" {
			t.Fatal("event choice affected other goal", st, err)
		}
		m, err := svc.RunMandate(ctx, MandateCommand{Action: "status", ID: q.ID, StateDir: q.StateDir})
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.RunMandate(ctx, MandateCommand{Action: "ack", ID: q.ID, StateDir: q.StateDir, Revision: q.Revision, Confirm: m.History[len(m.History)-1].Digest})
		if err != nil {
			t.Fatal(err)
		}
		if st, err := svc.SignalDecisionStatus(ctx, q); err != nil || st.State != "stale" || st.Choice != "" || st.Version != 1 {
			t.Fatal(st, err)
		}
	})
}

func TestSignalDecisionCorruptRefusesOverwrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		svc := Service{}
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
		v, err := svc.DecideSignal(t.Context(), d, "")
		if err != nil {
			t.Fatal(err)
		}
		dir, err := assistantRoot(q.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, signalDecisionFilename(q.ID))
		raw := []byte("invalid receipt")
		if err = os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		st, err := svc.SignalDecisionStatus(t.Context(), q)
		if err == nil || st.State != "unavailable" || st.Choice != "" || st.Version != 0 || !st.Until.IsZero() {
			t.Fatal(st, err)
		}
		if _, err = svc.DecideSignal(t.Context(), d, v.Digest); err == nil {
			t.Fatal("corrupt book overwritten")
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != string(raw) {
			t.Fatal("receipt changed", err)
		}
	})
}

func TestSignalDecisionWithdrawAfterReferenceRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := decisionFixture(t)
		svc := Service{}
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "defer", Until: time.Now().Add(20 * time.Minute)}
		v, err := svc.DecideSignal(t.Context(), d, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(t.Context(), d, v.Digest); err != nil {
			t.Fatal(err)
		}
		if _, err = scope.Close(q.IntentID, true); err != nil {
			t.Fatal(err)
		}
		st, err := svc.SignalDecisionStatus(t.Context(), q)
		if err != nil || st.State != "stale" || st.Version != 1 || st.Choice != "" {
			t.Fatal("cannot locate stale receipt for withdrawal", st, err)
		}
		d.Choice = "withdraw"
		d.ExpectedVersion = st.Version
		d.Until = time.Time{}
		v, err = svc.DecideSignal(t.Context(), d, "")
		if err != nil {
			t.Fatal(err)
		}
		v, err = svc.DecideSignal(t.Context(), d, v.Digest)
		if err != nil || !v.Saved {
			t.Fatal(v, err)
		}
	})
}

func TestSignalDecisionBookLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		ctx := t.Context()
		svc := Service{}
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "defer", Until: time.Now().Add(time.Minute)}
		p, err := svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		key, _, f, err := decisionScope(q)
		if err != nil {
			t.Fatal(err)
		}
		book := signalDecisionBook{Role: f.Agent, Entries: make(map[string]signalDecisionEntry)}
		entry := signalDecisionEntry{Choice: "withdraw", Binding: p.Digest, Version: 2}
		for i := range personal.MaxRecords {
			k, err := canonicaljson.Fingerprint("test-slot", fmt.Sprint(i))
			if err != nil {
				t.Fatal(err)
			}
			book.Entries[k] = entry
		}
		name := signalDecisionFilename(q.ID)
		save := func() {
			t.Helper()
			if err := withAssistantState(q.StateDir, q.ID+".json", true, func(root *os.Root) error { return saveCheckpoint(root, name, book) }); err != nil {
				t.Fatal(err)
			}
		}
		save()
		if _, err = svc.DecideSignal(ctx, d, p.Digest); err == nil {
			t.Fatal("capacity overflow")
		}
		for k := range book.Entries {
			delete(book.Entries, k)
			break
		}
		book.Entries[key] = entry
		save()
		d.ExpectedVersion = 2
		p, err = svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		p, err = svc.DecideSignal(ctx, d, p.Digest)
		if err != nil || p.Version != 3 || !p.Saved {
			t.Fatal("could not correct existing entry at capacity", p, err)
		}
	})
}

func TestSignalDecisionFinalReadRejectsOldSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		ctx := t.Context()
		svc := Service{}
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "irrelevant", Until: time.Now().Add(time.Minute)}
		save := func() {
			t.Helper()
			p, err := svc.DecideSignal(ctx, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if p, err = svc.DecideSignal(ctx, d, p.Digest); err != nil || !p.Saved {
				t.Fatal(p, err)
			}
		}
		save()
		key, _, f, err := decisionScope(q)
		if err != nil {
			t.Fatal(err)
		}
		read := func() signalDecisionEntry {
			t.Helper()
			var e signalDecisionEntry
			if err := withAssistantState(q.StateDir, q.ID+".json", false, func(root *os.Root) error {
				b, err := readSignalDecisions(root, q.ID, f.Agent)
				e = b.Entries[key]
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return e
		}
		check := func(ctx context.Context, snapshot signalDecisionEntry, state string, version uint64) {
			t.Helper()
			if err := withAssistantState(q.StateDir, q.ID+".json", false, func(root *os.Root) error {
				got, err := finalizeSignalDecisionStatus(ctx, root, q.ID, f.Agent, key, snapshot)
				if (err != nil) != (state == "unavailable") || got.State != state || got.Version != version {
					t.Fatal(got, err)
				}
				if state == "active" {
					if got.Choice != snapshot.Choice || !got.Until.Equal(snapshot.Until) {
						t.Fatal(got, snapshot)
					}
				} else if got.Choice != "" || !got.Until.IsZero() {
					t.Fatal("disclosed obsolete choice", got)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		// Simulate the first read; the actual writer then commits before the final read.
		snapshot := read()
		check(ctx, snapshot, "active", 1)
		d.ExpectedVersion = 1
		d.Choice = "follow_up"
		save()
		check(ctx, snapshot, "stale", 2)
		snapshot = read()
		check(ctx, snapshot, "active", 2)
		time.Sleep(time.Minute)
		check(ctx, snapshot, "expired", 2)
		d.ExpectedVersion = 2
		d.Choice = "defer"
		d.Until = time.Now().Add(time.Minute)
		save()
		snapshot = read()
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		check(canceled, snapshot, "unavailable", 0)
		d.ExpectedVersion = 3
		d.Choice = "withdraw"
		d.Until = time.Time{}
		save()
		check(ctx, snapshot, "stale", 4)
		check(ctx, read(), "withdrawn", 4)
	})
}

func TestCurrentSignalDecisionLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := decisionFixture(t)
		ctx := t.Context()
		svc := Service{}
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "irrelevant", Until: time.Now().Add(time.Minute)}
		check := func(state, choice string) {
			t.Helper()
			got, err := svc.CurrentSignalDecision(ctx, q.StateDir, q.ID, q.Revision)
			if err != nil || got.State != state || got.Choice != choice || (state != "active" && !got.Until.IsZero()) {
				t.Fatal(got, err)
			}
		}
		save := func(d SignalDecisionRequest) {
			t.Helper()
			p, err := svc.DecideSignal(ctx, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if p, err = svc.DecideSignal(ctx, d, p.Digest); err != nil || !p.Saved {
				t.Fatal(p, err)
			}
		}
		check("missing", "")
		save(d)
		check("active", "irrelevant")
		dir, err := assistantRoot(q.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, signalDecisionFilename(q.ID))
		before, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(before), "报名") || strings.Contains(string(before), "短期课程") || strings.Contains(string(before), "example.org") ||
			!strings.Contains(string(before), q.IntentID) || !strings.Contains(string(before), q.SignalID) {
			t.Fatal("unexpected persisted index")
		}
		check("active", "irrelevant")
		after, err := os.ReadFile(file)
		if err != nil || string(before) != string(after) {
			t.Fatal("read changed index", err)
		}
		time.Sleep(time.Minute)
		check("expired", "")
		d.ExpectedVersion = 1
		d.Choice = "defer"
		d.Until = time.Now().Add(time.Minute)
		save(d)
		check("active", "defer")
		if _, err = scope.Close(q.IntentID, true); err != nil {
			t.Fatal(err)
		}
		check("stale", "")
		d.ExpectedVersion = 2
		d.Choice = "withdraw"
		d.Until = time.Time{}
		save(d)
		check("withdrawn", "")
		other, err := scope.Add(PersonalEntry{Text: "另一个意愿", Kind: "intent"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		d.ExpectedVersion = 0
		d.IntentID = other.ID
		d.Choice = "follow_up"
		d.Until = time.Now().Add(time.Minute)
		save(d)
		check("ambiguous", "")
		m, err := svc.RunMandate(ctx, MandateCommand{StateDir: q.StateDir, ID: q.ID, Action: "status"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.RunMandate(ctx, MandateCommand{StateDir: q.StateDir, ID: q.ID, Action: "ack", Revision: q.Revision, Confirm: m.History[len(m.History)-1].Digest}); err != nil {
			t.Fatal(err)
		}
		check("stale", "")
	})
}

func TestCurrentSignalDecisionLegacyAndIntegrity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := decisionFixture(t)
		ctx := t.Context()
		svc := Service{}
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "defer", Until: time.Now().Add(time.Minute)}
		v, err := svc.ReviewSignal(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		binding, err := decisionBinding(v)
		if err != nil {
			t.Fatal(err)
		}
		key, _, f, err := decisionScope(q)
		if err != nil {
			t.Fatal(err)
		}
		// Reproduce original hash-only schema and exact canonical checkpoint bytes.
		type legacyEntry struct {
			Binding string    `json:"binding"`
			Version uint64    `json:"version"`
			Choice  string    `json:"choice"`
			Until   time.Time `json:"until"`
		}
		legacy := struct {
			Role    string                 `json:"role"`
			Entries map[string]legacyEntry `json:"entries"`
		}{f.Agent, map[string]legacyEntry{key: {Binding: binding, Version: 1, Choice: d.Choice, Until: d.Until.UTC()}}}
		name := signalDecisionFilename(q.ID)
		raw, err := checkpointBytes(name, legacy)
		if err != nil {
			t.Fatal(err)
		}
		dir, err := assistantRoot(q.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, name)
		if err = os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := svc.SignalDecisionStatus(ctx, q); err != nil || got.Choice != "defer" || got.State != "active" || got.Version != 1 {
			t.Fatal(got, err)
		}
		if got, err := svc.CurrentSignalDecision(ctx, q.StateDir, q.ID, q.Revision); err != nil || got.State != "unavailable" || got.Choice != "" {
			t.Fatal(got, err)
		}
		if after, err := os.ReadFile(file); err != nil || string(after) != string(raw) {
			t.Fatal("legacy query wrote file", err)
		}
		// User explicitly confirms same scope/value to backfill the reference and increment version.
		d.ExpectedVersion = 1
		p, err := svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		if p, err = svc.DecideSignal(ctx, d, p.Digest); err != nil || p.Version != 2 {
			t.Fatal(p, err)
		}
		if got, err := svc.CurrentSignalDecision(ctx, q.StateDir, q.ID, q.Revision); err != nil || got.State != "active" || got.Version != 2 {
			t.Fatal(got, err)
		}
		other, err := scope.Add(PersonalEntry{Text: "另一个意愿", Kind: "intent"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err = withAssistantState(q.StateDir, q.ID+".json", true, func(root *os.Root) error {
			book, err := readSignalDecisions(root, q.ID, f.Agent)
			if err != nil {
				return err
			}
			e := book.Entries[key]
			e.Reference.IntentID = other.ID // well-formed reference, but key does not bind it.
			book.Entries[key] = e
			return saveCheckpoint(root, name, book)
		}); err != nil {
			t.Fatal(err)
		}
		if got, err := svc.CurrentSignalDecision(ctx, q.StateDir, q.ID, q.Revision); err == nil || got.State != "unavailable" || got.Choice != "" || got.Version != 0 {
			t.Fatal(got, err)
		}
		if got, err := svc.SignalDecisionStatus(ctx, q); err == nil || got.State != "unavailable" || got.Choice != "" {
			t.Fatal(got, err)
		}
	})
}
