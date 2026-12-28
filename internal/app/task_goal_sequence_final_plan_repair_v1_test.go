package app

import (
	"context"
	"encoding/json"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestGoalSequenceFinalPlanRepairExpiredOnlyV1(t *testing.T) {
	exp := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		now  time.Time
		want bool
	}{
		{exp.Add(-time.Nanosecond), false}, {exp, true}, {exp.Add(time.Nanosecond), true},
	} {
		if goalSequenceFinalRepairExpiredV1(c.now, exp) != c.want {
			t.Fatal("historical expiry boundary", c)
		}
	}
	if goalSequenceFinalRepairExpiredV1(exp, time.Time{}) {
		t.Fatal("missing expiry admitted")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, ctx := range []context.Context{nil, canceled, t.Context()} {
		got, e := (Service{}).ReviewGoalSequenceFinalPlanRepairV1(ctx, TaskScope{}, GoalSequenceContinuationReviewV2{}, "")
		if e == nil || got.Digest != "" || got.Version != 0 {
			t.Fatal("invalid context/review returned usable proposal", got, e)
		}
	}
}

// This is a Journal-chain unit fixture, not Task/approval acceptance proof.
func TestGoalSequenceFinalPlanRepairCreationAnchorV1(t *testing.T) {
	at := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	d := GoalSequenceContinuationDecisionV2{AcceptedAt: at, ExpiresAt: at.Add(15 * time.Minute)}
	hash := "sha256:" + strings.Repeat("a", 64)
	id := domain.RunID("run_fixture_final")
	chain := func(when time.Time) []domain.Event {
		var events []domain.Event
		turn := domain.TurnID("turn_fixture")
		drafts := []domain.EventDraft{
			{Type: domain.EventRunCreated, Payload: json.RawMessage(`{"task":"fixture","workspace":"fixture"}`)},
			{Type: domain.EventRunStarted},
			{Type: domain.EventTurnOpened, TurnID: &turn},
			{Type: domain.EventVerificationFinished, TurnID: &turn, Payload: json.RawMessage(`{"ok":true}`)},
			{Type: domain.EventTurnClosed, TurnID: &turn, Payload: json.RawMessage(`{"outcome":"final"}`)},
			{Type: domain.EventRunCompleted, Payload: json.RawMessage(`{"final_response":"done"}`)},
		}
		prev := domain.GenesisHash
		for i, draft := range drafts {
			draft.RunID = id
			draft.WorkspaceHash = hash
			draft.OccurredAt = when.Add(time.Duration(i) * time.Nanosecond)
			event, e := domain.NewEvent(draft, uint64(i+1), prev)
			if e != nil {
				t.Fatal("valid fixture event", e)
			}
			events = append(events, event)
			prev = event.EventHash
		}
		return events
	}
	for _, c := range []struct {
		when time.Time
		pass bool
	}{
		{at.Add(-time.Nanosecond), false}, {at, true}, {d.ExpiresAt.Add(-time.Nanosecond), true}, {d.ExpiresAt, false},
	} {
		events := chain(c.when)
		first := events[0]
		f := goalDeferredSourceFacts{worker: id, workerCreationID: first.EventID, workerCreationHash: first.EventHash}
		if e := goalSequenceFinalRepairCreationV1(events, hash, f, d); (e == nil) != c.pass {
			t.Fatal("exact original creation boundary", c, e)
		}
	}
	events := chain(at)
	f := goalDeferredSourceFacts{worker: id, workerCreationID: events[0].EventID, workerCreationHash: events[0].EventHash}
	wrong := f
	wrong.workerCreationHash = strings.Repeat("e", 64)
	if goalSequenceFinalRepairCreationV1(events, hash, wrong, d) == nil {
		t.Fatal("wrong original creation hash admitted")
	}
	tampered := append([]domain.Event(nil), events...)
	tampered[0].OccurredAt = at.Add(time.Second)
	if goalSequenceFinalRepairCreationV1(tampered, hash, f, d) == nil {
		t.Fatal("timestamp changed while stored hash unchanged")
	}
	if goalSequenceFinalRepairCreationV1(events[:1], hash, f, d) == nil {
		t.Fatal("incomplete B Run admitted")
	}
}
