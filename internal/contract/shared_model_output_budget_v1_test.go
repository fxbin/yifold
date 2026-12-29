package contract

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Capability-absence control, not a production contract violation: the current
// per-Run cap has no shared scope, so two concurrent independent caps each allow
// 16 against a hypothetical shared Worker remainder of 24.
func TestB181IndependentPerRunControl(t *testing.T) {
	var wg sync.WaitGroup
	ready := make(chan struct{}, 2)
	begin := make(chan struct{})
	got := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := ports.WithModelAttempt(context.Background(), ports.ModelAttempt{RunID: domain.NewRunID(), ID: domain.NewAttemptID(), RemainingOutput: 16})
			ready <- struct{}{}
			<-begin
			got <- ports.BoundModelOutput(ctx, 16)
		}()
	}
	<-ready
	<-ready
	close(begin)
	wg.Wait()
	a, b := <-got, <-got
	if a != 16 || b != 16 || a+b != 32 || a+b <= 24 {
		t.Fatalf("independent control %d + %d", a, b)
	}
	t.Logf("old independent contexts each cap16; combined32 > hypothetical shared remainder24; no reviewed global contract existed")
}

func b181Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }

func b181Participant(i int, role string) SharedModelOutputParticipantV1 {
	return SharedModelOutputParticipantV1{
		ID: b181Digest(string(rune('1' + i))), Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"),
		WorkspaceHash: b181Digest("a"), PhysicalScopeDigest: b181Digest(string(rune('a' + i))), ConfigFingerprint: b181Digest("f"),
		MaxRequestOutput: 32, MinRequestOutput: 1,
	}
}

func b181Add(t *testing.T, p SharedModelOutputParticipantV1, events []domain.Event, d domain.EventDraft) []domain.Event {
	t.Helper()
	d.RunID = p.RunID
	d.WorkspaceHash = p.WorkspaceHash
	d.OccurredAt = time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC).Add(time.Duration(len(events)) * time.Second)
	prev := domain.GenesisHash
	if len(events) > 0 {
		prev = events[len(events)-1].EventHash
	}
	e, err := domain.NewEvent(d, uint64(len(events)+1), prev)
	if err != nil {
		t.Fatal(err)
	}
	return append(append([]domain.Event{}, events...), e)
}

func b181Start(t *testing.T, p SharedModelOutputParticipantV1) SharedModelOutputRunSourceV1 {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"task": "synthetic independent output accounting", "workspace": "/synthetic/local", "session_id": domain.NewID("session"), "config_fingerprint": p.ConfigFingerprint})
	var ev []domain.Event
	ev = b181Add(t, p, ev, domain.EventDraft{EventID: p.CreationEventID, Type: domain.EventRunCreated, Payload: body})
	ev = b181Add(t, p, ev, domain.EventDraft{Type: domain.EventRunStarted})
	turn := domain.NewTurnID()
	ev = b181Add(t, p, ev, domain.EventDraft{Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)})
	at := domain.NewAttemptID()
	ev = b181Add(t, p, ev, domain.EventDraft{Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &at, Payload: json.RawMessage(`{"provider":"synthetic","model":"offline"}`)})
	return SharedModelOutputRunSourceV1{ParticipantID: p.ID, PhysicalScopeDigest: p.PhysicalScopeDigest, Events: ev}
}

func b181Finish(t *testing.T, p SharedModelOutputParticipantV1, s SharedModelOutputRunSourceV1, body string, typ domain.EventType) SharedModelOutputRunSourceV1 {
	t.Helper()
	st := s.Events[len(s.Events)-1]
	s.Events = b181Add(t, p, s.Events, domain.EventDraft{Type: typ, TurnID: st.TurnID, AttemptID: st.AttemptID, Payload: json.RawMessage(body)})
	return s
}

func b181Fixture(t *testing.T, downsize bool) (SharedModelOutputBudgetReviewV1, []SharedModelOutputRunSourceV1, []SharedModelOutputBudgetEventV1) {
	t.Helper()
	p := []SharedModelOutputParticipantV1{b181Participant(0, SharedModelOutputWorkerV1), b181Participant(1, SharedModelOutputWorkerV1), b181Participant(2, SharedModelOutputWorkerV1), b181Participant(3, SharedModelOutputReviewerV1), b181Participant(4, SharedModelOutputWorkerV1)}
	r := SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: b181Digest("a"), ReviewedPlanDigest: b181Digest("b"), GrantDigest: b181Digest("c"), TotalOutput: 64, ReviewerReserve: 16, AllowDownsize: downsize, Participants: p}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	sources := make([]SharedModelOutputRunSourceV1, len(p))
	for i := range p {
		sources[i] = b181Start(t, p[i])
	}
	genesis, err := SharedModelOutputGenesisHeadV1(r)
	if err != nil {
		t.Fatal(err)
	}
	e, err := ReserveSharedModelOutputV1(r, nil, genesis, sources, p[0].ID, 32)
	if err != nil || e.ReservedOutput != 32 {
		t.Fatal("historical reservation", e, err)
	}
	ledger := []SharedModelOutputBudgetEventV1{e}
	sources[0] = b181Finish(t, p[0], sources[0], `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":24,"total_tokens":25}}`, domain.EventModelResponseFinished)
	s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil {
		t.Fatal(err)
	}
	e, err = SettleSharedModelOutputV1(r, ledger, s.Head, sources, *sources[0].Events[3].AttemptID)
	if err != nil || e.ActualOutput != 24 {
		t.Fatal("historical same-attempt positive settlement", e, err)
	}
	ledger = append(ledger, e)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || s.WorkerCharged != 24 || s.WorkerAvailable != 24 || s.ReviewerAvailable != 40 {
		t.Fatal("initial actual charged24, reserve16", s, err)
	}
	return r, sources, ledger
}

func TestB181SharedBudgetConcurrentCAS(t *testing.T) {
	r, sources, ledger := b181Fixture(t, true)
	before, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil {
		t.Fatal(err)
	}
	// In-memory CAS store fixture only. Both contenders hold the same previous
	// head before either enters the serial compare-and-append critical section.
	var mu sync.Mutex
	ready := make(chan struct{}, 2)
	begin := make(chan struct{})
	type result struct {
		i   int
		e   SharedModelOutputBudgetEventV1
		err error
	}
	out := make(chan result, 2)
	for _, i := range []int{1, 2} {
		go func(i int) {
			ready <- struct{}{}
			<-begin
			mu.Lock()
			e, err := ReserveSharedModelOutputV1(r, ledger, before.Head, sources, r.Participants[i].ID, 16)
			if err == nil {
				ledger = append(ledger, e)
			}
			mu.Unlock()
			out <- result{i, e, err}
		}(i)
	}
	<-ready
	<-ready
	close(begin)
	a, b := <-out, <-out
	first, stale := a, b
	if first.err != nil {
		first, stale = b, a
	}
	if first.err != nil || first.e.ReservedOutput != 16 || !errors.Is(stale.err, ErrSharedModelOutputConflictV1) {
		t.Fatal("CAS race", first, stale)
	}
	s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || s.WorkerAvailable != 8 {
		t.Fatal(s, err)
	}
	// Explicit fresh pre-send compare-and-swap; the stale request never acquired
	// a reservation and neither fixture can perform any real transport.
	e, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[stale.i].ID, 16)
	if err != nil || e.ReservedOutput != 8 || e.RequestedOutput != 16 {
		t.Fatal("reviewed downsizing", e, err)
	}
	ledger = append(ledger, e)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || s.WorkerAvailable != 0 || s.ReviewerAvailable != 16 {
		t.Fatal(s, err)
	}
	rev, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[3].ID, 16)
	if err != nil || rev.ReservedOutput != 16 {
		t.Fatal("protected Reviewer floor", rev, err)
	}
	ledger = append(ledger, rev)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || s.WorkerCharged != 48 || s.ReviewerCharged != 16 || s.WorkerAvailable != 0 || s.ReviewerAvailable != 0 {
		t.Fatal(s, err)
	}
	attempt := *sources[first.i].Events[3].AttemptID
	for _, variant := range []struct {
		name, body string
		typ        domain.EventType
	}{
		{"failed", `{"error":"synthetic failure"}`, domain.EventModelRequestFailed},
		{"missing", `{"text":"done"}`, domain.EventModelResponseFinished},
		{"estimated", `{"text":"done","usage_estimated":true,"usage":{"prompt_tokens":1,"completion_tokens":12,"total_tokens":13}}`, domain.EventModelResponseFinished},
		{"zero", `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`, domain.EventModelResponseFinished},
		{"unknown total", `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":12,"total_tokens":0}}`, domain.EventModelResponseFinished},
		{"partial", `{"text":"done","usage":{"completion_tokens":12}}`, domain.EventModelResponseFinished},
	} {
		t.Run(variant.name, func(t *testing.T) {
			changed := append([]SharedModelOutputRunSourceV1{}, sources...)
			changed[first.i] = b181Finish(t, r.Participants[first.i], sources[first.i], variant.body, variant.typ)
			if _, err := SettleSharedModelOutputV1(r, ledger, s.Head, changed, attempt); !errors.Is(err, ErrSharedModelOutputUnknownUsageV1) {
				t.Fatal("unproven usage refunded", err)
			}
			p, err := ProjectSharedModelOutputBudgetV1(r, ledger, changed)
			if err != nil || p.WorkerCharged != 48 || p.WorkerAvailable != 0 {
				t.Fatal("unknown full hold", p, err)
			}
		})
	}
	if _, err := SettleSharedModelOutputV1(r, ledger, s.Head, sources, attempt); !errors.Is(err, ErrSharedModelOutputUnknownUsageV1) {
		t.Fatal("unclosed usage refunded", err)
	}
	sources[first.i] = b181Finish(t, r.Participants[first.i], sources[first.i], `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":12,"total_tokens":13}}`, domain.EventModelResponseFinished)
	settled, err := SettleSharedModelOutputV1(r, ledger, s.Head, sources, attempt)
	if err != nil || settled.ActualOutput != 12 {
		t.Fatal(settled, err)
	}
	ledger = append(ledger, settled)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || s.WorkerCharged != 44 || s.WorkerAvailable != 4 || s.ReviewerAvailable != 4 {
		t.Fatal("only proven difference refunded", s, err)
	}
	if _, err = SettleSharedModelOutputV1(r, ledger, s.Head, sources, attempt); !errors.Is(err, ErrSharedModelOutputConflictV1) {
		t.Fatal("duplicate settlement", err)
	}
	// The outstanding downsized attempt reports more than the exact wire cap.
	sources[stale.i] = b181Finish(t, r.Participants[stale.i], sources[stale.i], `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":9,"total_tokens":10}}`, domain.EventModelResponseFinished)
	breach, err := SettleSharedModelOutputV1(r, ledger, s.Head, sources, *sources[stale.i].Events[3].AttemptID)
	if err != nil || breach.ActualOutput != 9 || breach.Kind != SharedModelOutputBreachV1 {
		t.Fatal("overrun must become visible breach", breach, err)
	}
	ledger = append(ledger, breach)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || !s.Breached || s.WorkerCharged != 45 || s.WorkerAvailable != 0 || s.ReviewerAvailable != 0 {
		t.Fatal(s, err)
	}
	if _, err = ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[4].ID, 1); !errors.Is(err, ErrSharedModelOutputExhaustedV1) {
		t.Fatal("breach failed to park scope", err)
	}
}

func TestB181SharedBudgetNoDownsizeAndStrictReplay(t *testing.T) {
	r, sources, ledger := b181Fixture(t, false)
	s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil {
		t.Fatal(err)
	}
	e, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[1].ID, 16)
	if err != nil {
		t.Fatal(err)
	}
	ledger = append(ledger, e)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[2].ID, 16); !errors.Is(err, ErrSharedModelOutputExhaustedV1) {
		t.Fatal("implicit downsizing", err)
	}
	if _, err = ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[1].ID, 1); !errors.Is(err, ErrSharedModelOutputConflictV1) {
		t.Fatal("same attempt duplicate", err)
	}
	raw, err := EncodeSharedModelOutputBudgetEventV1(e)
	if err != nil {
		t.Fatal(err)
	}
	if x, err := DecodeSharedModelOutputBudgetEventV1(raw); err != nil || x.EventHash != e.EventHash {
		t.Fatal(x, err)
	}
	for _, bad := range [][]byte{
		[]byte(strings.TrimSuffix(string(raw), "}") + `,"version":1}`),
		[]byte(strings.Replace(string(raw), `"version":1`, `"Version":1`, 1)),
		[]byte(strings.TrimSuffix(string(raw), "}") + `,"unexpected":1}`),
		append(append([]byte{}, raw...), ' '),
	} {
		if _, err = DecodeSharedModelOutputBudgetEventV1(bad); err == nil {
			t.Fatal("noncanonical event accepted")
		}
	}
	// Validly rehashed but source-inconsistent events cannot release a token.
	bad := append([]SharedModelOutputBudgetEventV1{}, ledger...)
	bad[1].ActualOutput = 1
	bad[1].EventHash, err = sharedModelOutputEventHashV1(bad[1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ProjectSharedModelOutputBudgetV1(r, bad[:2], sources); err == nil {
		t.Fatal("self-authenticated settlement accepted")
	}
	changed := append([]SharedModelOutputRunSourceV1{}, sources...)
	changed[0].PhysicalScopeDigest = b181Digest("e")
	if _, err = ProjectSharedModelOutputBudgetV1(r, ledger, changed); err == nil {
		t.Fatal("wrong physical scope accepted")
	}
	if _, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources[1:]); err == nil {
		t.Fatal("missing original source accepted")
	}
	changed = append([]SharedModelOutputRunSourceV1{}, sources...)
	changed[0].Events = append([]domain.Event{}, sources[0].Events...)
	changed[0].Events[4].EventHash = strings.Repeat("e", 64)
	if _, err = ProjectSharedModelOutputBudgetV1(r, ledger, changed); err == nil {
		t.Fatal("damaged native source accepted")
	}
	badReview := r
	badReview.Participants = append([]SharedModelOutputParticipantV1{}, r.Participants...)
	badReview.Participants[0], badReview.Participants[1] = badReview.Participants[1], badReview.Participants[0]
	if badReview.Validate() == nil {
		t.Fatal("noncanonical participant order")
	}
	badReview = r
	badReview.OwnerScopeDigest = b181Digest("d")
	if _, err = ProjectSharedModelOutputBudgetV1(badReview, ledger, sources); err == nil {
		t.Fatal("wrong owner/plan ledger accepted")
	}
}

func b181NextAttempt(t *testing.T, p SharedModelOutputParticipantV1, s SharedModelOutputRunSourceV1) SharedModelOutputRunSourceV1 {
	t.Helper()
	last := s.Events[len(s.Events)-1]
	s.Events = b181Add(t, p, s.Events, domain.EventDraft{Type: domain.EventTurnClosed, TurnID: last.TurnID, Payload: json.RawMessage(`{"outcome":"failed"}`)})
	turn := domain.NewTurnID()
	s.Events = b181Add(t, p, s.Events, domain.EventDraft{Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":2}`)})
	at := domain.NewAttemptID()
	s.Events = b181Add(t, p, s.Events, domain.EventDraft{Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &at, Payload: json.RawMessage(`{"provider":"synthetic","model":"offline"}`)})
	return s
}

func TestB181SharedBudgetOriginalCoverageAndUnknownContinuation(t *testing.T) {
	t.Run("unreserved previous model request", func(t *testing.T) {
		r, sources, ledger := b181Fixture(t, true)
		s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
		if err != nil {
			t.Fatal(err)
		}
		p := r.Participants[4]
		sources[4] = b181Finish(t, p, sources[4], `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":3,"total_tokens":4}}`, domain.EventModelResponseFinished)
		sources[4] = b181NextAttempt(t, p, sources[4])
		if _, err = ReserveSharedModelOutputV1(r, ledger, s.Head, sources, p.ID, 1); !errors.Is(err, ErrSharedModelOutputConflictV1) {
			t.Fatal("unreserved prior native attempt silently omitted", err)
		}
	})
	t.Run("same member held unknown", func(t *testing.T) {
		r, sources, ledger := b181Fixture(t, true)
		s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
		if err != nil {
			t.Fatal(err)
		}
		p := r.Participants[1]
		e, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, p.ID, 16)
		if err != nil {
			t.Fatal(err)
		}
		ledger = append(ledger, e)
		sources[1] = b181Finish(t, p, sources[1], `{"error":"synthetic unknown"}`, domain.EventModelRequestFailed)
		sources[1] = b181NextAttempt(t, p, sources[1])
		s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
		if err != nil {
			t.Fatal("projection must retain old charged cap", err)
		}
		if _, err = ReserveSharedModelOutputV1(r, ledger, s.Head, sources, p.ID, 1); !errors.Is(err, ErrSharedModelOutputConflictV1) {
			t.Fatal("new request attempted after unknown original member send", err)
		}
		if e, err = ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[2].ID, 16); err != nil || e.ReservedOutput != 8 {
			t.Fatal("unrelated member should retain bounded available capacity", e, err)
		}
	})
	t.Run("duplicate raw usage", func(t *testing.T) {
		r, sources, ledger := b181Fixture(t, true)
		s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
		if err != nil {
			t.Fatal(err)
		}
		p := r.Participants[1]
		e, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, p.ID, 16)
		if err != nil {
			t.Fatal(err)
		}
		ledger = append(ledger, e)
		s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
		if err != nil {
			t.Fatal(err)
		}
		sources[1] = b181Finish(t, p, sources[1], `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":3,"total_tokens":4}}`, domain.EventModelResponseFinished)
		x := &sources[1].Events[4]
		x.Payload = json.RawMessage(`{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":15,"completion_tokens":3,"total_tokens":4}}`)
		x.EventHash, err = domain.ComputeEventHash(*x)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = SettleSharedModelOutputV1(r, ledger, s.Head, sources, e.AttemptID); err == nil {
			t.Fatal("ambiguous raw usage refunded")
		}
	})
	t.Run("unusable protected floor", func(t *testing.T) {
		r, _, _ := b181Fixture(t, true)
		r.Participants[3].MinRequestOutput = 17
		if r.Validate() == nil {
			t.Fatal("reviewer minimum higher than protected floor")
		}
	})
}

func TestB181SharedBudgetSettledMemberAndReviewerRefund(t *testing.T) {
	r, sources, ledger := b181Fixture(t, true)
	p := r.Participants[0]
	sources[0] = b181NextAttempt(t, p, sources[0])
	s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil {
		t.Fatal(err)
	}
	e, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, p.ID, 2)
	if err != nil || e.ReservedOutput != 2 || e.Started.Sequence <= ledger[0].Started.Sequence {
		t.Fatal("settled original member may admit distinct later attempt", e, err)
	}
	ledger = append(ledger, e)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[3].ID, 0); !errors.Is(err, ErrSharedModelOutputConflictV1) {
		t.Fatal("zero request may not become unlimited", err)
	}
	reviewer, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[3].ID, 16)
	if err != nil {
		t.Fatal(err)
	}
	ledger = append(ledger, reviewer)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || s.WorkerAvailable != 22 {
		t.Fatal(s, err)
	}
	sources[3] = b181Finish(t, r.Participants[3], sources[3], `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":4,"total_tokens":5}}`, domain.EventModelResponseFinished)
	e, err = SettleSharedModelOutputV1(r, ledger, s.Head, sources, reviewer.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	ledger = append(ledger, e)
	s, err = ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || s.ReviewerCharged != 4 || s.WorkerCharged != 26 || s.WorkerAvailable != 22 || s.ReviewerAvailable != 34 {
		t.Fatal("reviewer refund must restore its protected floor", s, err)
	}
}

func TestB181SharedBudgetOvershootOverflowIsHeld(t *testing.T) {
	r, sources, ledger := b181Fixture(t, true)
	for _, i := range []int{1, 2} {
		s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
		if err != nil {
			t.Fatal(err)
		}
		e, err := ReserveSharedModelOutputV1(r, ledger, s.Head, sources, r.Participants[i].ID, 16)
		if err != nil {
			t.Fatal(err)
		}
		ledger = append(ledger, e)
	}
	for _, i := range []int{1, 2} {
		s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
		if err != nil {
			t.Fatal(err)
		}
		sources[i] = b181Finish(t, r.Participants[i], sources[i], `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":9223372036854775806,"total_tokens":9223372036854775807}}`, domain.EventModelResponseFinished)
		e, err := SettleSharedModelOutputV1(r, ledger, s.Head, sources, *sources[i].Events[3].AttemptID)
		if err != nil || e.Kind != SharedModelOutputBreachV1 {
			t.Fatal("exact huge overrun recorded, no wrap", e, err)
		}
		ledger = append(ledger, e)
	}
	s, err := ProjectSharedModelOutputBudgetV1(r, ledger, sources)
	if err != nil || !s.Breached || !s.AccountingOverflow || s.WorkerCharged != math.MaxUint64 || s.WorkerAvailable != 0 || s.ReviewerAvailable != 0 {
		t.Fatal("aggregate overflow must stay held, saturated lower bound", s, err)
	}
}
