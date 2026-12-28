package sqlite

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// AppendExactFinalResponseHead commits only the explicit five-event suffix on
// the original exact response head; any invalid event rolls back all five.
func (journal *Journal) AppendExactFinalResponseHead(ctx context.Context, seq uint64, hash string, drafts [5]domain.EventDraft) (out [5]domain.Event, err error) {
	bad := func() ([5]domain.Event, error) { return [5]domain.Event{}, ErrConflict }
	if ctx == nil || ctx.Err() != nil || seq == 0 || len(hash) != 64 || hash == domain.GenesisHash {
		return bad()
	}
	for _, c := range hash {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return bad()
		}
	}
	tx, e := journal.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	events, e := queryEventsFrom(ctx, tx, loadRunEventsSQL, drafts[0].RunID)
	if e != nil {
		return out, e
	}
	if len(events) == 0 {
		return bad()
	}
	last := events[len(events)-1]
	if last.Seq != seq || last.EventHash != hash || last.Type != domain.EventModelResponseFinished || last.TurnID == nil || last.AttemptID == nil {
		return bad()
	}
	p, e := domain.Replay(events)
	if e != nil {
		return out, e
	}
	var response struct {
		Text       string            `json:"text"`
		ToolCalls  []json.RawMessage `json:"tool_calls"`
		StopReason string            `json:"stop_reason"`
	}
	if json.Unmarshal(last.Payload, &response) != nil || response.Text == "" || response.StopReason != "stop" || len(response.ToolCalls) != 0 || p.CurrentTurn == nil || *p.CurrentTurn != *last.TurnID || p.LastVerificationSeq != 0 || p.LastMutationSeq != 0 || p.LastAssistantMessage != "" {
		return bad()
	}
	var verificationID string
	kinds := [5]domain.EventType{domain.EventAssistantMessageAppended, domain.EventVerificationStarted, domain.EventVerificationFinished, domain.EventTurnClosed, domain.EventRunCompleted}
	prev := hash
	for i, d := range drafts {
		if d.Type != kinds[i] || d.RunID != last.RunID || d.WorkspaceHash != last.WorkspaceHash || d.OperationID != nil || d.AttemptID != nil || d.TurnID == nil && i < 4 || i < 4 && *d.TurnID != *last.TurnID || i == 4 && d.TurnID != nil {
			return bad()
		}
		switch i {
		case 0:
			var x domain.AssistantMessagePayload
			if json.Unmarshal(d.Payload, &x) != nil || x.Text != response.Text {
				return bad()
			}
		case 1:
			var x struct {
				ID                  string        `json:"verification_id"`
				Mutation            uint64        `json:"last_mutation_seq"`
				Ref                 *contract.Ref `json:"plan_ref"`
				Observation         string        `json:"workspace_observation"`
				CommandsFingerprint string        `json:"commands_fingerprint"`
			}
			empty, e := contract.FingerprintVerificationCommands(nil)
			if e != nil || json.Unmarshal(d.Payload, &x) != nil || x.ID == "" || x.Mutation != 0 || x.Ref == nil || x.Ref.MediaType != "application/json" || x.Ref.Bytes <= 0 || !contract.ValidEvidenceDigest(x.Ref.SHA256) || !contract.ValidEvidenceDigest(x.Observation) || x.CommandsFingerprint != empty {
				return bad()
			}
			verificationID = x.ID
		case 2:
			var x domain.VerificationFinishedPayload
			if json.Unmarshal(d.Payload, &x) != nil || x.VerificationID != verificationID || x.OK || len(x.EvidenceRef) != 0 || x.ResultFingerprint != "" || x.VerifiedMutationSeq != nil {
				return bad()
			}
		case 3:
			var x domain.TurnClosedPayload
			if json.Unmarshal(d.Payload, &x) != nil || x.Outcome != "final" {
				return bad()
			}
		case 4:
			var x domain.RunCompletedPayload
			if json.Unmarshal(d.Payload, &x) != nil || x.FinalResponse != response.Text {
				return bad()
			}
		}
		if e = p.ValidateDraft(d); e != nil {
			return [5]domain.Event{}, e
		}
		ev, e := domain.NewEvent(d, seq+uint64(i+1), prev)
		if e != nil {
			return [5]domain.Event{}, e
		}
		if deadline, ok := ctx.Deadline(); ok && !ev.OccurredAt.Before(deadline) {
			return bad()
		}
		if ev.OccurredAt.Before(p.UpdatedAt) {
			return bad()
		}
		if e = p.Apply(ev); e != nil {
			return [5]domain.Event{}, e
		}
		if e = insertJournalEvent(ctx, tx, ev); e != nil {
			return [5]domain.Event{}, e
		}
		out[i] = ev
		prev = ev.EventHash
	}
	if p.State != domain.RunCompleted || p.VerificationSucceeded || ctx.Err() != nil {
		return bad()
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().UTC().Before(deadline) {
		return bad()
	}
	if e = tx.Commit(); e != nil {
		return [5]domain.Event{}, e
	}
	return out, nil
}
