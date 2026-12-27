package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

func TestSignalReviewChoicesExactCandidates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, track, e := signalFixture(t)
		ctx := t.Context()
		svc := Service{}
		add := func(s PersonalScope, entry PersonalEntry, ttl time.Duration) PersonalRecord {
			t.Helper()
			r, err := s.Add(entry, ttl)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		m, err := svc.TrackSignal(ctx, track)
		if err != nil {
			t.Fatal(err)
		}
		e.Text = "报名周末开放"
		// Matching content saved before the observed change is not a confirmation.
		older := add(scope, e, time.Hour)
		time.Sleep(time.Second)
		digest, err := signalDigest(m.AgentDigest, e)
		if err != nil {
			t.Fatal(err)
		}
		m, err = svc.RunMandate(ctx, MandateCommand{StateDir: scope.StateDir, ID: m.ID, Action: "tick", readSignal: func(context.Context, DiscoverySource) (SourceExcerpt, error) {
			return SourceExcerpt{Entry: e, Digest: digest, ObservedAt: time.Now()}, nil
		}})
		if err != nil || m.Phase != personal.SignalReview {
			t.Fatal(m, err)
		}
		check := func(intents, constraints, signals []string) SignalReviewChoices {
			t.Helper()
			before := followupStateSnapshot(t, scope.StateDir)
			got, err := svc.SignalReviewChoices(ctx, scope.StateDir, m.ID)
			if err != nil || got.ID != m.ID || got.Revision != m.Revision || !got.Until.Equal(m.Spec.Until) {
				t.Fatal(got, err)
			}
			actual := func(rows []SignalReviewChoice) []string {
				if rows == nil {
					t.Fatal("nil candidate array")
				}
				ids := []string{}
				for _, r := range rows {
					if r.ID == "" || r.Text == "" || !time.Now().Before(r.Expires) || r.Created.After(time.Now()) || len(r.Text) > 512 || !utf8.ValidString(r.Text) {
						t.Fatal(r)
					}
					ids = append(ids, r.ID)
				}
				return ids
			}
			if !reflect.DeepEqual(actual(got.Intents), intents) || !reflect.DeepEqual(actual(got.Constraints), constraints) || !reflect.DeepEqual(actual(got.Signals), signals) {
				t.Fatal("different candidates", got, intents, constraints, signals)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
				t.Fatal("choices wrote state")
			}
			return got
		}
		check([]string{}, []string{}, []string{})
		intent := add(scope, PersonalEntry{Kind: "intent", Text: strings.Repeat("目标", 150), Source: "https://example.org/private-intent"}, time.Hour)
		constraint := add(scope, PersonalEntry{Kind: "constraint", Text: "仅做人工核对", Source: "https://example.org/private-constraint"}, time.Hour)
		a := add(scope, e, time.Hour)
		time.Sleep(time.Second)
		b := add(scope, e, time.Hour)
		add(scope, PersonalEntry{Kind: "signal", Text: "报名周末开放", Source: "https://another.example.org/other"}, time.Hour)
		add(scope, PersonalEntry{Kind: "signal", Text: "报名下一年开放", Source: e.Source}, time.Hour)
		add(scope, PersonalEntry{Kind: "background", Text: "其他资料"}, time.Hour)
		add(scope, PersonalEntry{Kind: "intent", Text: "不合格\u202e控制内容"}, time.Hour)
		removed := add(scope, e, time.Hour)
		if _, err = scope.Close(removed.ID, true); err != nil {
			t.Fatal(err)
		}
		add(scope, e, time.Second)
		time.Sleep(time.Second)
		organizer, err := SelectAssistant("organizer", "")
		if err != nil {
			t.Fatal(err)
		}
		foreign := add(PersonalScope{StateDir: scope.StateDir, Agent: organizer, Category: "memory"}, PersonalEntry{Kind: "intent", Text: "另一角色资料"}, time.Hour)
		// Validly encoded future record must not leak into current choices.
		_, f, err := scope.locate()
		if err != nil {
			t.Fatal(err)
		}
		if err = withAssistantState(scope.StateDir, f.name(), true, func(root *os.Root) error {
			if err := f.read(root); err != nil {
				return err
			}
			rows, _, err := personal.Add(nil, f.Category, PersonalEntry{Kind: "intent", Text: "未来资料不应显示"}, time.Hour, time.Now().Add(time.Hour))
			if err != nil {
				return err
			}
			f.Records = append(f.Records, rows...)
			return f.write(root)
		}); err != nil {
			t.Fatal(err)
		}
		c := check([]string{intent.ID}, []string{constraint.ID}, []string{b.ID, a.ID})
		if !c.Intents[0].Truncated || !strings.HasPrefix(intent.Text, c.Intents[0].Text) || c.Constraints[0].Truncated || c.Signals[0].Truncated {
			t.Fatal("bad truncation", c)
		}
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{e.Source, intent.Source, constraint.Source, older.ID, foreign.ID, track.RecordID, "其他资料", "另一角色资料", "未来资料不应显示"} {
			if strings.Contains(string(raw), private) {
				t.Fatal("extra or private field leaked", private)
			}
		}
		// Every displayed signal can be explicitly selected and reviewed; neither is guessed.
		for _, r := range c.Signals {
			v, err := svc.ReviewSignal(ctx, SignalReviewRequest{StateDir: scope.StateDir, ID: m.ID, Revision: m.Revision, IntentID: intent.ID, ConstraintID: constraint.ID, SignalID: r.ID})
			if err != nil || v.Signal.ID != r.ID || v.Intent.Text != intent.Text {
				t.Fatal(v, err)
			}
		}
		cc, cancel := context.WithCancel(ctx)
		cancel()
		if v, err := svc.SignalReviewChoices(cc, scope.StateDir, m.ID); err == nil || v.ID != "" || len(v.Intents) > 0 {
			t.Fatal(v, err)
		}
		if _, err = svc.RunMandate(ctx, MandateCommand{Action: "ack", StateDir: scope.StateDir, ID: m.ID, Revision: m.Revision, Confirm: digest}); err != nil {
			t.Fatal(err)
		}
		if v, err := svc.SignalReviewChoices(ctx, scope.StateDir, m.ID); err == nil || v.ID != "" {
			t.Fatal(v, err)
		}
	})
}

func TestSignalReviewChoicesBoundAndInvalidOriginal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := decisionFixture(t)
		ctx := t.Context()
		svc := Service{}
		_, f, err := scope.locate()
		if err != nil {
			t.Fatal(err)
		}
		// Populate the existing global storage cap without repeated disk writes.
		if err = withAssistantState(scope.StateDir, f.name(), true, func(root *os.Root) error {
			if err := f.read(root); err != nil {
				return err
			}
			for len(f.Records) < personal.MaxRecords {
				var err error
				f.Records, _, err = personal.Add(f.Records, f.Category, PersonalEntry{Kind: "constraint", Text: fmt.Sprintf("约束 %d", len(f.Records))}, time.Hour, time.Now())
				if err != nil {
					return err
				}
			}
			return f.write(root)
		}); err != nil {
			t.Fatal(err)
		}
		p, err := svc.SignalReviewChoices(ctx, scope.StateDir, q.ID)
		if err != nil || len(p.Intents)+len(p.Constraints)+len(p.Signals) != personal.MaxRecords-1 {
			t.Fatal(len(p.Intents), len(p.Constraints), len(p.Signals), err)
		}
		m, err := svc.RunMandate(ctx, MandateCommand{Action: "status", StateDir: scope.StateDir, ID: q.ID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = scope.Close(m.Spec.Signal.RecordID, true); err != nil {
			t.Fatal(err)
		}
		if p, err = svc.SignalReviewChoices(ctx, scope.StateDir, q.ID); err == nil || p.ID != "" || len(p.Intents)+len(p.Constraints)+len(p.Signals) > 0 {
			t.Fatal("missing original exposed choices", err)
		}
		if p, err = svc.SignalReviewChoices(ctx, scope.StateDir, "../other"); err == nil || p.ID != "" {
			t.Fatal(p, err)
		}
	})
}
