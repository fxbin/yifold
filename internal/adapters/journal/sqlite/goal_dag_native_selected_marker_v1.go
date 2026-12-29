package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const nativeSelectedRawMarkerPayloadMaxV1 = 64 << 10

// ObserveColdGoalDAGNativeSelectedRunMarkerV1 is a bounded negative
// observation of one original Run's first two coordinates. It does not
// authorize use of an unmarked/absent Run. A malformed or changed original
// remains unavailable; a seen raw marker is retained even on replay failure.
// Strict checkpointed only: no sidecar is accepted or created.
func ObserveColdGoalDAGNativeSelectedRunMarkerV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id domain.RunID) (found, marked bool, retErr error) {
	return observeGoalDAGNativeSelectedRunMarkerV1(ctx, path, expected, workspace, id, false)
}

// ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1 explicitly permits
// the stable, owner-pinned zero WAL and exact SHM pair left by ordinary
// read-only inspection. This remains negative-only, never a hot reader,
// recovery primitive or authorization. The default strict API is unchanged.
func ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id domain.RunID) (found, marked bool, retErr error) {
	return observeGoalDAGNativeSelectedRunMarkerV1(ctx, path, expected, workspace, id, true)
}

func observeGoalDAGNativeSelectedRunMarkerV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id domain.RunID, allowEmpty bool) (found, marked bool, retErr error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || !contract.ValidEvidenceDigest(workspace) || id == "" || len(id) > 256 || strings.ContainsRune(string(id), 0) {
		return false, false, ErrConflict
	}
	// Use the exact original Journal physical pin. The optional
	// checkpointed sidecar pair is only admitted on its explicit route.
	// Leaf owner/single-link identity is required on both routes.
	before, e := observeNativeSelectedMarkerPinV1(path, allowEmpty)
	if e != nil || !sameNativeSelectedMarkerFileV1(before.file, expected) {
		return false, false, errors.Join(ErrConflict, e)
	}
	fd, e := os.Open(path)
	if e != nil {
		return false, false, e
	}
	defer fd.Close()
	info, e := fd.Stat()
	if e != nil || !sameNativeSelectedMarkerFileV1(before.file, info) || !verifiedProcedureMarkerOwnerV1(fd, info) {
		return false, false, errors.Join(ErrConflict, e)
	}
	// Preserve both existing original sidecar descriptors throughout the
	// immutable transaction. We never open either for write, initialize or
	// checkpoint; a changed descriptor/path/namespace remains unavailable.
	var walFD, shmFD *os.File
	if before.wal != nil {
		walFD, e = os.Open(path + "-wal")
		if e != nil {
			return false, false, e
		}
		defer walFD.Close()
		shmFD, e = os.Open(path + "-shm")
		if e != nil {
			return false, false, e
		}
		defer shmFD.Close()
		if !nativeSelectedMarkerSideFDV1(walFD, before.wal) || !nativeSelectedMarkerSideFDV1(shmFD, before.shm) {
			return false, false, ErrConflict
		}
	}
	j, e := OpenBuilderJoinColdV1(ctx, path, before.file)
	if e != nil {
		return false, false, e
	}
	defer func() {
		ce := j.Close()
		actual, fe := fd.Stat()
		after, pe := observeNativeSelectedMarkerPinV1(path, allowEmpty)
		if ce != nil || fe != nil || pe != nil || !before.same(after) || !sameNativeSelectedMarkerFileV1(before.file, actual) || !verifiedProcedureMarkerOwnerV1(fd, actual) || (walFD != nil && (!nativeSelectedMarkerSideFDV1(walFD, before.wal) || !nativeSelectedMarkerSideFDV1(shmFD, before.shm))) || ctx.Err() != nil {
			retErr = errors.Join(retErr, ErrConflict, ce, fe, pe, ctx.Err())
		}
	}()
	tx, e := j.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return false, false, e
	}
	defer tx.Rollback()
	if e = verifyNativeSelectedMarkerJournalSchemaV1(ctx, tx); e != nil {
		return false, false, e
	}
	// The PK bounds the selected coordinates; malformed oversized metadata
	// is excluded and independently detected by existence-only checks below.
	// CASE prevents large or non-BLOB payload from reaching the Go process.
	rows, e := tx.QueryContext(ctx, `SELECT schema_version,event_id,run_id,workspace_hash,seq,occurred_at,event_type,turn_id,operation_id,attempt_id,CASE WHEN typeof(payload_json)='blob' AND length(payload_json)<=? THEN payload_json ELSE NULL END,prev_hash,event_hash
 FROM events WHERE run_id=? AND seq IN (1,2)
 AND typeof(schema_version)='integer'
 AND typeof(event_id)='text' AND length(event_id)<=256
 AND typeof(workspace_hash)='text' AND length(workspace_hash)<=128
 AND typeof(occurred_at)='text' AND length(occurred_at)<=64
 AND typeof(event_type)='text' AND length(event_type)<=128
 AND (turn_id IS NULL OR (typeof(turn_id)='text' AND length(turn_id)<=256))
 AND (operation_id IS NULL OR (typeof(operation_id)='text' AND length(operation_id)<=256))
 AND (attempt_id IS NULL OR (typeof(attempt_id)='text' AND length(attempt_id)<=256))
 AND typeof(prev_hash)='text' AND length(prev_hash)<=64
 AND typeof(event_hash)='text' AND length(event_hash)<=64
 ORDER BY seq LIMIT 3`, nativeSelectedRawMarkerPayloadMaxV1, id)
	if e != nil {
		return false, false, e
	}
	events := make([]domain.Event, 0, 2)
	defer rows.Close()
	for rows.Next() {
		found = true
		ev, se := scanJournalEvent(rows)
		if se != nil {
			return found, marked, se
		}
		events = append(events, ev)
		marked = domain.HasRawGoalDAGNativeSelectedScopeMarkerV1(events)
		if len(events) > 2 {
			return found, marked, ErrConflict
		}
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return found, marked, e
	}
	// An absent first coordinate is distinct from a filtered invalid original
	// row or orphan. A missing second is only valid if no row follows first.
	var any int
	if len(events) < 2 {
		e = tx.QueryRowContext(ctx, `SELECT 1 FROM events WHERE run_id=? AND (seq<=0 OR seq>?) LIMIT 1`, id, len(events)).Scan(&any)
	} else {
		e = tx.QueryRowContext(ctx, `SELECT 1 FROM events WHERE run_id=? AND seq<=0 LIMIT 1`, id).Scan(&any)
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return found || e == nil, marked, errors.Join(ErrConflict, e)
	}
	if len(events) == 0 {
		return false, false, tx.Rollback()
	}
	for i, ev := range events {
		if ev.RunID != id || ev.WorkspaceHash != workspace || ev.Seq != uint64(i+1) || len(ev.Payload) == 0 || len(ev.Payload) > nativeSelectedRawMarkerPayloadMaxV1 {
			return found, marked, ErrConflict
		}
	}
	if events[0].Type != domain.EventRunCreated {
		return found, marked, ErrConflict
	}
	// Raw detection occurs before replay: null/aliases/duplicates, misplaced
	// or malformed nested selected markers cannot downgrade to ordinary.
	// Ordinary valid second transitions are left to the shared domain replay.
	p, e := domain.Replay(events)
	if e != nil || p.ID != id || p.WorkspaceHash != workspace || p.LastSeq != uint64(len(events)) {
		return found, marked, errors.Join(ErrConflict, e)
	}
	return found, marked, tx.Rollback()
}
