package sqlite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrGoalDAGClaimWorkerFinishedUnconfirmedV1 means the original settlement may
// already be committed. Only inspect the original identity; never repeat it.
var ErrGoalDAGClaimWorkerFinishedUnconfirmedV1 = errors.New("goal DAG Worker finish commit/readback unconfirmed; do not retry")

// Recompute the successful output from the original Run projection using the
// existing native Workflow output byte contract. The App independently reads
// the actual physical output artifact and passes exactly its bytes.
func verifyGoalDAGWorkerFinishedRunV1(event workflow.Event, snapshot *workflow.Snapshot, definitionJSON []byte, events []domain.Event, output []byte) error {
	if len(events) == 0 || len(events) > 65536 || len(output) == 0 || len(output) > 256*1024 {
		return workflow.ErrConflict
	}
	var total int
	for _, e := range events {
		if len(e.Payload) > 1<<20 || total > 64<<20-len(e.Payload) {
			return workflow.ErrConflict
		}
		total += len(e.Payload)
	}
	marker := snapshot.GoalDAGClaimIntent
	if marker == nil {
		return workflow.ErrConflict
	}
	run, err := domain.Replay(events)
	if err != nil || run.ID != domain.RunID(marker.WorkerRunID) || run.WorkspaceHash != event.WorkspaceHash || run.SessionID != snapshot.SessionID || run.ConfigFingerprint != marker.WorkerConfigFingerprint || run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil || len(run.Children) != 0 || run.State != domain.RunCompleted || run.PendingApproval != nil || run.PendingOperation != nil || run.CurrentTurn != nil || events[0].Type != domain.EventRunCreated || events[0].EventID != marker.WorkerCreationEventID {
		return errors.Join(workflow.ErrConflict, err)
	}
	last := events[len(events)-1]
	var creation struct {
		WorkflowMaxModelRequests uint64 `json:"workflow_max_model_requests"`
	}
	if json.Unmarshal(events[0].Payload, &creation) != nil || creation.WorkflowMaxModelRequests != marker.MaxModelRequests || last.Type != domain.EventRunCompleted || event.OccurredAt.Before(last.OccurredAt) {
		return workflow.ErrConflict
	}
	var used uint64
	requests := map[domain.AttemptID]bool{}
	for _, e := range events {
		switch e.Type {
		case domain.EventModelRequestStarted:
			if e.AttemptID == nil || *e.AttemptID == "" {
				return workflow.ErrConflict
			}
			if _, exists := requests[*e.AttemptID]; exists {
				return workflow.ErrConflict
			}
			requests[*e.AttemptID] = false
			used++
		case domain.EventModelResponseFinished, domain.EventModelRequestFailed:
			if e.AttemptID == nil || *e.AttemptID == "" {
				return workflow.ErrConflict
			}
			closed, exists := requests[*e.AttemptID]
			if !exists || closed {
				return workflow.ErrConflict
			}
			requests[*e.AttemptID] = true
		// Unknown side effects cannot be promoted by this initial success route.
		case domain.EventOperationReconciled:
			return workflow.ErrConflict
		}
	}
	workerLimit, e := exactGoalDAGWorkerStageLimitV164(definitionJSON, marker.MaxModelRequests)
	if e != nil || used == 0 || used > workerLimit {
		return workflow.ErrConflict
	}
	for _, closed := range requests {
		if !closed {
			return workflow.ErrConflict
		}
	}
	var finished workflow.StepFinishedPayload
	if json.Unmarshal(event.Payload, &finished) != nil || finished.Terminal == nil || finished.Terminal.Sequence != last.Seq || finished.Terminal.EventHash != last.EventHash {
		return workflow.ErrConflict
	}
	const maxOutput = 32 * 1024 // native workflowRunOutput bound
	response := run.LastAssistantMessage
	if len(response) > maxOutput {
		response = strings.ToValidUTF8(response[:maxOutput], "")
	}
	expected, err := contract.EncodeRedactedJSON(struct {
		RunID     domain.RunID `json:"run_id"`
		Response  string       `json:"response"`
		Truncated bool         `json:"truncated,omitempty"`
	}{run.ID, response, response != run.LastAssistantMessage})
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(output))
	if err != nil || !bytes.Equal(expected, output) || finished.Output.Ref != digest || finished.Output.SHA != digest {
		return errors.Join(workflow.ErrConflict, err)
	}
	return nil
}

func verifyGoalDAGWorkerFinishedCandidateTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, head ColdWorkflowHeadV1, definitionJSON []byte, runEvents []domain.Event, outputJSON []byte) error {
	if err := verifyGoalDAGWorkflowSchemaV1(ctx, tx); err != nil {
		return err
	}
	var count, blobs int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json)<=? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, event.WorkflowID).Scan(&count, &blobs); err != nil || count != 2 || blobs != 2 {
		return errors.Join(workflow.ErrConflict, err)
	}
	rows, err := tx.QueryContext(ctx, loadWorkflowEventsSQL+" LIMIT 3", event.WorkflowID)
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
	if len(original) != 2 || original[1].Seq != head.Sequence || original[1].EventHash != head.EventHash || original[1].Type != workflow.EventStepStarted || original[0].SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || original[0].WorkflowID != event.WorkflowID || original[0].WorkspaceHash != event.WorkspaceHash || event.OccurredAt.Before(original[1].OccurredAt) {
		return workflow.ErrConflict
	}
	if err = workflow.ValidateGoalDAGClaimDefinitionV1(original[0], definitionJSON); err != nil {
		return err
	}
	projected, err := workflow.Project(append(original, event))
	if err != nil || projected.GoalDAGClaimIntent == nil || projected.Definition == nil || projected.LastSeq != 3 {
		return errors.Join(workflow.ErrConflict, err)
	}
	if err = verifyTaskParallelDefinitionRefV2(ctx, tx, event.WorkspaceHash, *projected.Definition); err != nil {
		return err
	}
	// All reservation families must be verified in the same transaction. Only
	// the exact original marker may own either preallocated coordinate.
	marker := projected.GoalDAGClaimIntent
	if e := verifyGoalDAGWorkerFinishedRunV1(event, projected, definitionJSON, runEvents, outputJSON); e != nil {
		return e
	}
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

// AppendGoalDAGClaimWorkerFinishedV1 appends only the original first Worker
// successful result. The caller must independently read the actual pinned original
// Run journal, artifacts, and attached Task under its locks. Supplied event bytes
// are replayed here; this helper cannot authenticate their physical source.
// No Program execution, Run creation, retry, or Task acceptance is authorized.
func AppendGoalDAGClaimWorkerFinishedV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte, runEvents []domain.Event, outputJSON []byte) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || head.Sequence != 2 || !validColdWorkflowHeadV1(head) || draft.Type != workflow.EventStepFinished || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > workflow.MaxGoalDAGClaimIntentPayloadBytesV1 {
		return zero, workflow.ErrConflict
	}
	var finished workflow.StepFinishedPayload
	if json.Unmarshal(draft.Payload, &finished) != nil {
		return zero, workflow.ErrConflict
	}
	event, err := workflow.NewEvent(draft, 3, head.EventHash)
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
	err = verifyGoalDAGWorkerFinishedCandidateTxV1(ctx, pre, event, head, definitionJSON, runEvents, outputJSON)
	err = errors.Join(err, pre.Rollback(), ro.Close())
	after, obsErr := observeColdWorkflowFilesV1(path)
	if err != nil || obsErr != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, err, obsErr)
	}
	// Use the original WAL database in rw (not rwc) and FULL synchronization;
	// no schema/DDL migration path, only exact successful Worker settlement within one write transaction.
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
	if err = verifyGoalDAGWorkerFinishedCandidateTxV1(ctx, tx, event, head, definitionJSON, runEvents, outputJSON); err != nil {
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
		return event, errors.Join(ErrGoalDAGClaimWorkerFinishedUnconfirmedV1, err)
	}
	if err = db.Close(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimWorkerFinishedUnconfirmedV1, err)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return event, errors.Join(ErrGoalDAGClaimWorkerFinishedUnconfirmedV1, e)
	}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, &ColdWorkflowHeadV1{Sequence: 3, EventHash: event.EventHash})
	if e != nil || len(readback.Events) != 3 || readback.Events[1].EventHash != head.EventHash || readback.Events[2].EventID != event.EventID || readback.Snapshot.GoalDAGClaimIntent == nil {
		return event, errors.Join(ErrGoalDAGClaimWorkerFinishedUnconfirmedV1, e)
	}
	return event, nil
}

// Original schema12 marker freezes the definition artifact. New stage budgets
// are checked against the exact same reviewed bytes, including when an older
// terminal proof is re-observed before fixed Program start. No partition means
// the original total cap; null/alias/duplicate cannot masquerade as omission.
func exactGoalDAGWorkerStageLimitV164(raw []byte, total uint64) (uint64, error) {
	var d workflow.Definition
	if json.Unmarshal(raw, &d) != nil || d.Validate() != nil || d.MaxModelRequests != total || workflow.ValidateStageModelBudgetArtifactV1(raw, d) != nil {
		return 0, workflow.ErrConflict
	}

	cap, _, e := d.StageModelRequestLimitV1("worker")
	if e != nil || cap == 0 {
		return 0, workflow.ErrConflict
	}
	return cap, nil
}
