package sqlite

import (
	"context"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/domain"
)

const (
	builderTeamMaxEventsV1       = 512
	builderTeamMaxEventPayloadV1 = 1 << 20
	builderTeamMaxRunPayloadV1   = 8 << 20
)

// LoadBuilderParallelTeamEvidenceV1 reads only one exact original Run from
// this transaction. It rejects excess rows and bounds payload bytes before
// allocation by the SQLite driver. It never follows referenced artifacts;
// the caller verifies the physical DB pins and replays the selected chain.
func (s *RunReadSnapshot) LoadBuilderParallelTeamEvidenceV1(ctx context.Context, runID domain.RunID) ([]domain.Event, error) {
	if ctx == nil || ctx.Err() != nil || s == nil || s.tx == nil || runID == "" || runID == domain.QueueRunID || len(runID) > 128 {
		return nil, ErrConflict
	}
	rows, err := s.tx.QueryContext(ctx, `SELECT schema_version,event_id,run_id,workspace_hash,seq,occurred_at,event_type,
turn_id,operation_id,attempt_id,
CASE WHEN typeof(payload_json)='blob' AND length(payload_json) BETWEEN 1 AND ? THEN payload_json ELSE NULL END,
prev_hash,event_hash FROM events WHERE run_id=? ORDER BY seq ASC LIMIT 513`, builderTeamMaxEventPayloadV1, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []domain.Event
	total := 0
	for rows.Next() {
		if len(events) == builderTeamMaxEventsV1 {
			return nil, ErrPersistedContent
		}
		e, err := scanJournalEvent(rows)
		if err != nil || e.RunID != runID || len(e.Payload) == 0 || !utf8.Valid(e.Payload) || len(e.Payload) > builderTeamMaxRunPayloadV1-total {
			return nil, ErrPersistedContent
		}
		total += len(e.Payload)
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(events) == 0 || ctx.Err() != nil || domain.VerifyChain(events) != nil {
		return nil, ErrPersistedContent
	}
	return events, nil
}
