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
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrGoalDAGClaimProgramStartedUnconfirmedV1 consumes the original append attempt.
var ErrGoalDAGClaimProgramStartedUnconfirmedV1 = errors.New("goal DAG Program bind commit/readback unconfirmed; do not retry")

// This is a narrow reader of the existing native App verification-plan artifact
// wire shape. It cannot create commands or derive authority from the payload.
type goalDAGProgramPlanEnvelopeV1 struct {
	Version        int                          `json:"version"`
	Kind           string                       `json:"kind"`
	WorkflowID     string                       `json:"workflow_id"`
	StepID         string                       `json:"step_id"`
	Acceptance     *contract.AcceptanceContract `json:"acceptance,omitempty"`
	SubjectVersion string                       `json:"subject_version,omitempty"`
}

func verifyGoalDAGProgramPlanV1(event workflow.Event, definitionJSON []byte, workerEvents []domain.Event, raw []byte) error {
	if len(raw) == 0 || len(raw) > 1<<20 {
		return workflow.ErrConflict
	}
	run, err := domain.Replay(workerEvents)
	if err != nil || !contract.ValidEvidenceDigest(run.WorkspaceObservation) || run.LastVerificationSeq == 0 || run.LastVerificationSeq > uint64(len(workerEvents)) {
		return errors.Join(workflow.ErrConflict, err)
	}
	finish := workerEvents[run.LastVerificationSeq-1]
	var fi domain.VerificationFinishedPayload
	if finish.Type != domain.EventVerificationFinished || finish.TurnID == nil || json.Unmarshal(finish.Payload, &fi) != nil || fi.VerificationID == "" {
		return workflow.ErrConflict
	}
	matched := false
	for i := int(run.LastVerificationSeq) - 2; i >= 0; i-- {
		e := workerEvents[i]
		if e.Type != domain.EventVerificationStarted || e.TurnID == nil || *e.TurnID != *finish.TurnID {
			continue
		}
		var st struct {
			VerificationID       string `json:"verification_id"`
			LastMutationSeq      uint64 `json:"last_mutation_seq"`
			WorkspaceObservation string `json:"workspace_observation"`
		}
		if json.Unmarshal(e.Payload, &st) != nil || st.VerificationID != fi.VerificationID || st.LastMutationSeq != run.LastMutationSeq || st.WorkspaceObservation != run.WorkspaceObservation {
			return workflow.ErrConflict
		}
		matched = true
		break
	}
	if !matched {
		return workflow.ErrConflict
	}
	var def workflow.Definition
	if json.Unmarshal(definitionJSON, &def) != nil || def.Verification == nil || def.Verification.Validate() != nil {
		return workflow.ErrConflict
	}
	var value goalDAGProgramPlanEnvelopeV1
	if json.Unmarshal(raw, &value) != nil || value.Version != 1 || value.Kind != "workflow-verify" || value.WorkflowID != string(event.WorkflowID) || value.StepID != "program" || value.Acceptance == nil || !reflect.DeepEqual(*value.Acceptance, *def.Verification) || value.SubjectVersion != run.WorkspaceObservation {
		return workflow.ErrConflict
	}
	// Native storeWorkflowScriptPlan marshals the typed envelope and then
	// artifact.Store.Put(application/json) applies contract.RedactJSON.
	// Re-encode once via the same native contract: member-order declaration
	// bytes or extra argv/null/unknown members cannot match persisted bytes.
	encoded, err := contract.EncodeRedactedJSON(value)
	if err != nil || !bytes.Equal(encoded, raw) {
		return errors.Join(workflow.ErrConflict, err)
	}
	var started workflow.StepStartedPayload
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	if json.Unmarshal(event.Payload, &started) != nil || started.Input.Ref != digest || started.Input.SHA != digest {
		return workflow.ErrConflict
	}
	return nil
}

func verifyGoalDAGProgramStartedCandidateTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, head ColdWorkflowHeadV1, definitionJSON []byte, runEvents []domain.Event, outputJSON, programPlanJSON []byte) error {
	if err := verifyGoalDAGWorkflowSchemaV1(ctx, tx); err != nil {
		return err
	}
	var count, blobs int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json)<=? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, event.WorkflowID).Scan(&count, &blobs); err != nil || count != 3 || blobs != 3 {
		return errors.Join(workflow.ErrConflict, err)
	}
	rows, err := tx.QueryContext(ctx, loadWorkflowEventsSQL+" LIMIT 4", event.WorkflowID)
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
	if len(original) != 3 || original[2].Seq != head.Sequence || original[2].EventHash != head.EventHash || original[2].Type != workflow.EventStepFinished || original[0].SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || original[0].WorkflowID != event.WorkflowID || original[0].WorkspaceHash != event.WorkspaceHash || event.OccurredAt.Before(original[2].OccurredAt) {
		return workflow.ErrConflict
	}
	if err = workflow.ValidateGoalDAGClaimDefinitionV1(original[0], definitionJSON); err != nil {
		return err
	}
	projected, err := workflow.Project(append(original, event))
	if err != nil || projected.GoalDAGClaimIntent == nil || projected.Definition == nil || projected.LastSeq != 4 {
		return errors.Join(workflow.ErrConflict, err)
	}
	if err = verifyTaskParallelDefinitionRefV2(ctx, tx, event.WorkspaceHash, *projected.Definition); err != nil {
		return err
	}
	// All reservation families must be verified in the same transaction. Only
	// the exact original marker may own either preallocated coordinate.
	marker := projected.GoalDAGClaimIntent
	if e := verifyGoalDAGWorkerFinishedRunV1(original[2], projected, definitionJSON, runEvents, outputJSON); e != nil {
		return e
	}
	if e := verifyGoalDAGProgramPlanV1(event, definitionJSON, runEvents, programPlanJSON); e != nil {
		return e
	}
	var started workflow.StepStartedPayload
	if json.Unmarshal(event.Payload, &started) != nil {
		return workflow.ErrConflict
	}
	for _, coordinates := range []struct {
		run      domain.RunID
		creation string
	}{{run: domain.RunID(started.RunID)}, {creation: started.CreationEventID}} {
		owners, e := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, coordinates.run, coordinates.creation, true)
		if e != nil || len(owners) != 0 {
			return errors.Join(workflow.ErrConflict, e)
		}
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

// AppendGoalDAGClaimProgramStartedV1 reserves the original Program at seq4
// after the exact successful Worker. Supplied Run/plan/output bytes are verified,
// not authenticated; App owns physical evidence, reviewed config and live authority.
// No Run journal creation, program execution, approval, retry, or Task acceptance.
func AppendGoalDAGClaimProgramStartedV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte, runEvents []domain.Event, outputJSON, programPlanJSON []byte) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || head.Sequence != 3 || !validColdWorkflowHeadV1(head) || draft.Type != workflow.EventStepStarted || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > workflow.MaxGoalDAGClaimIntentPayloadBytesV1 {
		return zero, workflow.ErrConflict
	}
	var started workflow.StepStartedPayload
	if json.Unmarshal(draft.Payload, &started) != nil {
		return zero, workflow.ErrConflict
	}
	event, err := workflow.NewEvent(draft, 4, head.EventHash)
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
	err = verifyGoalDAGProgramStartedCandidateTxV1(ctx, pre, event, head, definitionJSON, runEvents, outputJSON, programPlanJSON)
	err = errors.Join(err, pre.Rollback(), ro.Close())
	after, obsErr := observeColdWorkflowFilesV1(path)
	if err != nil || obsErr != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, err, obsErr)
	}
	// Use the original WAL database in rw (not rwc) and FULL synchronization;
	// no schema/DDL migration path, only exact Program binding within one write transaction.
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
	if err = verifyGoalDAGProgramStartedCandidateTxV1(ctx, tx, event, head, definitionJSON, runEvents, outputJSON, programPlanJSON); err != nil {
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
		return event, errors.Join(ErrGoalDAGClaimProgramStartedUnconfirmedV1, err)
	}
	if err = db.Close(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimProgramStartedUnconfirmedV1, err)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return event, errors.Join(ErrGoalDAGClaimProgramStartedUnconfirmedV1, e)
	}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, &ColdWorkflowHeadV1{Sequence: 4, EventHash: event.EventHash})
	if e != nil || len(readback.Events) != 4 || readback.Events[2].EventHash != head.EventHash || readback.Events[3].EventID != event.EventID || readback.Snapshot.GoalDAGClaimIntent == nil {
		return event, errors.Join(ErrGoalDAGClaimProgramStartedUnconfirmedV1, e)
	}
	return event, nil
}
