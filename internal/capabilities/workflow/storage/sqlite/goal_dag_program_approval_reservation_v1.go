package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// RequireColdGoalDAGProgramReservationV1 confirms the exact original seq4
// current chain and unique ownership of each Worker and Program Run/creation
// coordinate in the same immutable strict-schema SQLite snapshot. This is
// descriptive evidence only: no Run, approval or execution permission.
func RequireColdGoalDAGProgramReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, head ColdWorkflowHeadV1, workerRun domain.RunID, workerCreation string, programRun domain.RunID, programCreation string) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || workspace == "" || !workflow.IsGoalDAGClaimWorkflowIDV1(id) || head.Sequence != 4 || !validColdWorkflowHeadV1(head) || workerRun == "" || programRun == "" || workerRun == programRun || workerCreation == "" || programCreation == "" || workerCreation == programCreation {
		return workflow.ErrConflict
	}
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) {
		return errors.Join(workflow.ErrConflict, e)
	}
	// No implicit WAL recovery, SHM initialization, migration or writable store.
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, e := observeColdWorkflowFilesV1(path)
		if closeErr != nil || e != nil || !before.same(after) || ctx.Err() != nil {
			err = errors.Join(err, workflow.ErrConflict, closeErr, e, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return e
	}
	// The original fresh physically isolated child DB cannot silently acquire
	// another workspace namespace. Same-workspace old reservations still use
	// the shared scanner and existing overlap rules.
	var found int
	if e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, workspace).Scan(&found); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	var count, blobs int
	if e = tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json) BETWEEN 1 AND ? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, id).Scan(&count, &blobs); e != nil || count != 4 || blobs != 4 {
		return errors.Join(workflow.ErrConflict, e)
	}
	events, e := loadTaskParallelEventsV2(ctx, tx, id)
	if e != nil || len(events) != 4 {
		return errors.Join(workflow.ErrConflict, e)
	}
	marker, e := validateGoalDAGOwnerMarkerV1(ctx, tx, events, id, workspace)
	if e != nil || events[3].Seq != head.Sequence || events[3].EventHash != head.EventHash || marker.WorkerRunID != string(workerRun) || marker.WorkerCreationEventID != workerCreation {
		return errors.Join(workflow.ErrConflict, e)
	}
	var program workflow.StepStartedPayload
	if json.Unmarshal(events[3].Payload, &program) != nil || program.StepID != "program" || program.RunID != string(programRun) || program.CreationEventID != programCreation {
		return workflow.ErrConflict
	}
	// Each coordinate is checked separately. A union-only lookup could hide
	// a missing identity. The scanner independently verifies every reserved
	// family, exact own seq2/seq4 exemptions, and all legacy overlap.
	for _, q := range []struct {
		run      domain.RunID
		creation string
	}{{run: workerRun}, {creation: workerCreation}, {run: programRun}, {creation: programCreation}} {
		owners, e := taskParallelOwnerIDsV2(ctx, tx, workspace, q.run, q.creation, true)
		if e != nil || len(owners) != 1 || owners[0] != id {
			return errors.Join(workflow.ErrConflict, e)
		}
	}
	return tx.Rollback()
}
