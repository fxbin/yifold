package agent

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// SharedModelOutputHostV1 is a private composition-root dependency, not a
// provider, authority or persisted budget. Hosts independently validate the
// exact original native event and durably reserve/settle a shared allowance.
// Core must not proceed on an unknown response or unconfirmed reservation.
type SharedModelOutputHostV1 interface {
	PrepareOriginalModelAttemptV1(context.Context, ports.ModelAttempt, domain.Event) (int, error)
	ObserveCommittedModelResponseV1(context.Context, ports.ModelAttempt, domain.Event) error
}

// ErrSharedModelOutputHoldV1 deliberately never wraps host/provider errors or
// context cancellation. An unknown original attempt must not trigger legacy
// cancellation repair, retry, response replay, or implicit settlement.
var ErrSharedModelOutputHoldV1 = errors.New("shared model output attempt requires original reconciliation")

func sharedOutputHoldV1(input RunInput) (Result, error) {
	return Result{RunID: input.RunID}, ErrSharedModelOutputHoldV1
}

func (loop *Loop) sharedOutputExactEventV1(ctx context.Context, a ports.ModelAttempt, turn domain.TurnID, seq uint64, kind domain.EventType) (domain.Event, bool) {
	if ctx.Err() != nil || a.RunID == "" || a.ID == "" || a.RemainingOutput <= 0 || turn == "" || seq == 0 {
		return domain.Event{}, false
	}
	events, e := loop.Journal.Load(ctx, a.RunID)
	if e != nil || uint64(len(events)) != seq {
		return domain.Event{}, false
	}
	projected, e := domain.Replay(events)
	if e != nil || projected.ID != a.RunID || projected.LastSeq != seq || projected.State != domain.RunRunning || projected.PendingOperation != nil || projected.PendingApproval != nil || projected.CurrentTurn == nil || *projected.CurrentTurn != turn {
		return domain.Event{}, false
	}
	last := events[len(events)-1]
	return last, last.RunID == a.RunID && last.Type == kind && last.Seq == seq && last.AttemptID != nil && *last.AttemptID == a.ID && last.TurnID != nil && *last.TurnID == turn
}

func (loop *Loop) prepareSharedOutputV1(ctx context.Context, a ports.ModelAttempt, turn domain.TurnID, seq uint64) (context.Context, error) {
	ctx = ports.WithModelAttempt(ctx, a)
	if loop.nativeSharedOutputCurrentV1(ctx, a.RunID, true) != nil {
		return nil, ErrSharedModelOutputHoldV1
	}
	if loop.SharedModelOutputHostV1 == nil {
		return ctx, nil
	}
	ev, ok := loop.sharedOutputExactEventV1(ctx, a, turn, seq, domain.EventModelRequestStarted)
	if !ok {
		return nil, ErrSharedModelOutputHoldV1
	}
	cap, e := loop.SharedModelOutputHostV1.PrepareOriginalModelAttemptV1(ctx, a, ev)
	if e != nil || cap <= 0 || cap > a.RemainingOutput || loop.nativeSharedOutputCurrentV1(ctx, a.RunID, true) != nil {
		return nil, ErrSharedModelOutputHoldV1
	}
	if b := loop.nativeSharedOutputV1; b != nil && (uint64(cap) < b.route.MinRequestOutput || uint64(cap) > b.route.MaxRequestOutput) {
		return nil, ErrSharedModelOutputHoldV1
	}
	current, ok := loop.sharedOutputExactEventV1(ctx, a, turn, seq, domain.EventModelRequestStarted)
	if !ok || current.EventHash != ev.EventHash {
		return nil, ErrSharedModelOutputHoldV1
	}
	a.RemainingOutput = cap
	return ports.WithModelAttempt(ctx, a), nil
}

func (loop *Loop) settleSharedOutputV1(ctx context.Context, original ports.ModelAttempt, turn domain.TurnID, seq uint64) error {
	if loop.nativeSharedOutputCurrentV1(ctx, original.RunID, false) != nil {
		return ErrSharedModelOutputHoldV1
	}
	if loop.SharedModelOutputHostV1 == nil {
		return nil
	}
	current, ok := ports.CurrentModelAttempt(ctx)
	if !ok || current.RunID != original.RunID || current.ID != original.ID || current.RemainingOutput <= 0 || current.RemainingOutput > original.RemainingOutput {
		return ErrSharedModelOutputHoldV1
	}
	ev, ok := loop.sharedOutputExactEventV1(ctx, current, turn, seq, domain.EventModelResponseFinished)
	if !ok {
		return ErrSharedModelOutputHoldV1
	}
	if e := loop.SharedModelOutputHostV1.ObserveCommittedModelResponseV1(ctx, current, ev); e != nil || loop.nativeSharedOutputCurrentV1(ctx, original.RunID, false) != nil {
		return ErrSharedModelOutputHoldV1
	}
	after, ok := loop.sharedOutputExactEventV1(ctx, current, turn, seq, domain.EventModelResponseFinished)
	if !ok || after.EventHash != ev.EventHash {
		return ErrSharedModelOutputHoldV1
	}
	// The durable host is responsible for recording a breach/unknown result.
	// Core also refuses to consume a response with nonpositive, estimated,
	// incomplete or exceeding usage even if a host reports success.
	var response modelResponsePayload
	if json.Unmarshal(after.Payload, &response) != nil || response.UsageEstimated || response.Usage == nil {
		return ErrSharedModelOutputHoldV1
	}
	u := response.Usage
	if u.PromptTokens < 0 || u.CompletionTokens <= 0 || u.CompletionTokens > current.RemainingOutput || u.TotalTokens < u.CompletionTokens || u.PromptTokens != u.TotalTokens-u.CompletionTokens {
		return ErrSharedModelOutputHoldV1
	}
	return nil
}
