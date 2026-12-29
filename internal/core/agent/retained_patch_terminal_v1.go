package agent

import (
	"bytes"
	"context"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Only the original live/resumed native terminal routes use this helper.
// Absence remains historical/no retained evidence; old payload bytes and CAS
// behavior are unchanged. A supplied receipt is never silently discarded:
// invalid proof or unconfirmed append retains the original reconciliation
// boundary without re-executing the operation or appending a model result.
func (loop *Loop) appendRetainedPatchTerminalV1(ctx context.Context, p *domain.RunProjection, draft domain.EventDraft, payload operationPayload, result contract.ToolResult) error {
	var op domain.OperationID
	if draft.OperationID != nil {
		op = *draft.OperationID
	}
	hold := func() error {
		return &ports.WaitingReconcileError{RunID: draft.RunID, OperationID: op, Reason: "original retained patch terminal evidence unconfirmed"}
	}
	if result.RetainedPatchDispositionV1 == nil {
		if payload.RetainedPatchDispositionV1 != nil {
			return hold()
		}
		draft.Payload = mustJSON(payload)
		return loop.append(ctx, p, draft)
	}
	if payload.RetainedPatchDispositionV1 != nil {
		return hold()
	}
	// Clone the closed value, never trust a mutable pointer in the business result.
	receipt := *result.RetainedPatchDispositionV1
	if ctx == nil || ctx.Err() != nil || loop == nil || loop.Journal == nil || p == nil || draft.Type != domain.EventOperationSucceeded || draft.OperationID == nil || draft.TurnID == nil || payload.ToolName != "apply_patch" || !result.OK || result.Code != "ok" || result.Truncated || receipt.Validate() != nil || receipt.RunID != draft.RunID || receipt.TurnID != *draft.TurnID || receipt.OperationID != op || receipt.WorkspaceHash != draft.WorkspaceHash {
		return hold()
	}
	// The domain replay validates the exact original marked route, Ask, grant,
	// started event, source, arguments, planned preimage, and result relation.
	// A redactor-altered receipt may never masquerade as the original fact.
	expectedResult, e := payloadJSON(result)
	actualResult, ae := payloadJSON(payload.Result)
	if e != nil || ae != nil || !bytes.Equal(expectedResult, actualResult) {
		return hold()
	}
	payload.RetainedPatchDispositionV1 = &receipt
	raw, e := payloadJSON(payload)
	if e != nil {
		return hold()
	}
	observed, present, e := domain.RetainedPatchDispositionFromEventV1(domain.Event{Type: draft.Type, Payload: raw})
	if e != nil || !present || observed != receipt {
		return hold()
	}
	draft.Payload = raw
	// Unlike ordinary CAS conflicts, a post-effect receipt gets only one native
	// append attempt. The native host has just authenticated the exact started
	// tail; a newer intervening event or unknown acknowledgement is HOLD.
	if p.PendingOperation == nil || p.PendingOperation.ID != op || p.LastSeq != receipt.StartedSequence || "sha256:"+p.PendingOperation.StartedEventHash != receipt.StartedEventHash {
		return hold()
	}
	if draft.OccurredAt.IsZero() {
		draft.OccurredAt = time.Now().UTC()
	}
	if draft.EventID == "" {
		draft.EventID = domain.NewID("evt")
	}
	want, e := domain.NewEvent(draft, p.LastSeq+1, p.PendingOperation.StartedEventHash)
	if e != nil || p.ValidateDraft(draft) != nil {
		return hold()
	}
	event, e := loop.Journal.Append(ctx, p.LastSeq, draft)
	if e != nil || !reflect.DeepEqual(event, want) {
		return hold()
	}
	// Read back the exact same original immutable event before it can be
	// applied, broadcast, or become a model-visible business result.
	events, e := loop.Journal.Load(ctx, draft.RunID)
	if e != nil || uint64(len(events)) != want.Seq || !reflect.DeepEqual(events[len(events)-1], want) || domain.VerifyChain(events) != nil || p.Apply(event) != nil {
		return hold()
	}
	if loop.OnEvent != nil {
		loop.OnEvent(event)
	}
	return nil
}
