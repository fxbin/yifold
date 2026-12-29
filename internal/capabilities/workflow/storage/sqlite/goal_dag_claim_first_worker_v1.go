package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrGoalDAGClaimFirstWorkerUnconfirmedV1 means the original bind may already
// be committed. Only inspect the original identity; never repeat the bind.
var ErrGoalDAGClaimFirstWorkerUnconfirmedV1 = errors.New("goal DAG first Worker bind commit/readback unconfirmed; do not retry")

func verifyGoalDAGFirstWorkerCandidateTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, head ColdWorkflowHeadV1, definitionJSON []byte) error {
	if err := verifyGoalDAGWorkflowSchemaV1(ctx, tx); err != nil {
		return err
	}
	var count, blobs int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json)<=? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, event.WorkflowID).Scan(&count, &blobs); err != nil || count != 1 || blobs != 1 {
		return errors.Join(workflow.ErrConflict, err)
	}
	rows, err := tx.QueryContext(ctx, loadWorkflowEventsSQL+" LIMIT 2", event.WorkflowID)
	if err != nil {
		return err
	}
	var original []workflow.Event
	for rows.Next() {
		e, eErr := scanWorkflowEvent(rows)
		if eErr != nil {
			_ = rows.Close()
			return eErr
		}
		original = append(original, e)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(original) != 1 || original[0].Seq != head.Sequence || original[0].EventHash != head.EventHash || original[0].SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || original[0].WorkflowID != event.WorkflowID || original[0].WorkspaceHash != event.WorkspaceHash || event.OccurredAt.Before(original[0].OccurredAt) {
		return workflow.ErrConflict
	}
	if err = workflow.ValidateGoalDAGClaimDefinitionV1(original[0], definitionJSON); err != nil {
		return err
	}
	projected, err := workflow.Project(append(original, event))
	if err != nil || projected.GoalDAGClaimIntent == nil || projected.Definition == nil || projected.LastSeq != 2 {
		return errors.Join(workflow.ErrConflict, err)
	}
	if err = verifyTaskParallelDefinitionRefV2(ctx, tx, event.WorkspaceHash, *projected.Definition); err != nil {
		return err
	}
	// All reservation families must be verified in the same transaction. Only
	// the exact original marker may own either preallocated coordinate.
	marker := projected.GoalDAGClaimIntent
	for _, coordinates := range []struct {
		run      domain.RunID
		creation string
	}{{run: domain.RunID(marker.WorkerRunID)}, {creation: marker.WorkerCreationEventID}} {
		owners, err := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, coordinates.run, coordinates.creation, true)
		if err != nil || len(owners) != 1 || owners[0] != event.WorkflowID {
			return errors.Join(workflow.ErrConflict, err)
		}
	}
	return nil
}

// AppendGoalDAGClaimFirstWorkerV1 binds only the original schema12 reserved
// first Worker to its original Workflow in the existing pinned database.
// The caller must hold exact live parent and attached child authority and all
// applicable locks. Neither this helper nor its receipt creates a native Run,
// proves live authority, grants retry, or authorizes arbitrary later appends.
func AppendGoalDAGClaimFirstWorkerV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || head.Sequence != 1 || !validColdWorkflowHeadV1(head) || draft.Type != workflow.EventStepStarted || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > workflow.MaxGoalDAGClaimIntentPayloadBytesV1 {
		return zero, workflow.ErrConflict
	}
	var started workflow.StepStartedPayload
	if json.Unmarshal(draft.Payload, &started) != nil {
		return zero, workflow.ErrConflict
	}
	event, err := workflow.NewEvent(draft, 2, head.EventHash)
	if err != nil || event.SchemaVersion != workflow.SchemaVersion {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	before, err := observeColdWorkflowFilesV1(path)
	if err != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	// Strict schema preflight itself is immutable and cannot initialize sidecars.
	ro, err := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if err != nil {
		return zero, err
	}
	ro.SetMaxOpenConns(1)
	pre, err := ro.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, errors.Join(err, ro.Close())
	}
	err = verifyGoalDAGFirstWorkerCandidateTxV1(ctx, pre, event, head, definitionJSON)
	err = errors.Join(err, pre.Rollback(), ro.Close())
	after, obsErr := observeColdWorkflowFilesV1(path)
	if err != nil || obsErr != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, err, obsErr)
	}
	// Use the original WAL database in rw (not rwc) and FULL synchronization;
	// no schema/DDL migration path, only exact first bind within one write transaction.
	db, err := sql.Open("sqlite", sqliteDSN(path, "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"))
	if err != nil {
		return zero, err
	}
	db.SetMaxOpenConns(1)
	closed := false
	defer func() {
		if !closed {
			_ = db.Close()
		}
	}()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	current, e := taskParallelDecisionDeliveryFileV1(path, before.database)
	if e != nil || !sameColdWorkflowFileV1(current, before.database) || verifyGoalDAGWritePathV1(path, before) != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if err = verifyTaskParallelDecisionDeliveryDurabilityV1(ctx, tx); err != nil {
		return zero, err
	}
	if err = verifyGoalDAGFirstWorkerCandidateTxV1(ctx, tx, event, head, definitionJSON); err != nil {
		return zero, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return zero, err
	}
	if err = verifyGoalDAGWritePathV1(path, before); err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimFirstWorkerUnconfirmedV1, err)
	}
	if err = db.Close(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimFirstWorkerUnconfirmedV1, err)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return event, errors.Join(ErrGoalDAGClaimFirstWorkerUnconfirmedV1, e)
	}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, &ColdWorkflowHeadV1{Sequence: 2, EventHash: event.EventHash})
	if e != nil || len(readback.Events) != 2 || readback.Events[0].EventHash != head.EventHash || readback.Events[1].EventID != event.EventID || readback.Snapshot.GoalDAGClaimIntent == nil {
		return event, errors.Join(ErrGoalDAGClaimFirstWorkerUnconfirmedV1, e)
	}
	return event, nil
}
