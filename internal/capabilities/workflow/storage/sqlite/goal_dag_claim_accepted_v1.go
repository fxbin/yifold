package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// The original acceptance may already be committed. Inspect exact original
// coordinates and decision, never replay. No Task or parent acceptance here.
var ErrGoalDAGClaimAcceptedUnconfirmedV1 = errors.New("goal DAG Workflow acceptance commit/readback unconfirmed; do not retry")

type GoalDAGAcceptedEventsV1 struct{ Gate, Finished workflow.Event }

// RequireColdGoalDAGAcceptedReservationV1 checks the original atomic accepted
// workflow terminal and all six shared owner coordinates; not user auth.
func RequireColdGoalDAGAcceptedReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, head ColdWorkflowHeadV1, c GoalDAGReviewCoordinatesV1, decisionDigest string) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || workspace == "" || !workflow.IsGoalDAGClaimWorkflowIDV1(id) || head.Sequence != 9 || !validColdWorkflowHeadV1(head) || !c.valid() || !contract.ValidEvidenceDigest(decisionDigest) {
		return workflow.ErrConflict
	}
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) {
		return errors.Join(workflow.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		ce := db.Close()
		after, e := observeColdWorkflowFilesV1(path)
		if ce != nil || e != nil || !before.same(after) || ctx.Err() != nil {
			err = errors.Join(err, workflow.ErrConflict, ce, e, ctx.Err())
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
	var foreign int
	if e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, workspace).Scan(&foreign); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	events, e := loadTaskParallelEventsV2(ctx, tx, id)
	if e != nil || len(events) != 9 || events[8].EventHash != head.EventHash {
		return errors.Join(workflow.ErrConflict, e)
	}
	m, e := validateGoalDAGOwnerMarkerV1(ctx, tx, events, id, workspace)
	if e != nil || m.WorkerRunID != string(c.WorkerRunID) || m.WorkerCreationEventID != c.WorkerCreationEventID {
		return errors.Join(workflow.ErrConflict, e)
	}
	var p, r workflow.StepStartedPayload
	if json.Unmarshal(events[3].Payload, &p) != nil || json.Unmarshal(events[5].Payload, &r) != nil || p.RunID != string(c.ProgramRunID) || p.CreationEventID != c.ProgramCreationEventID || r.RunID != string(c.ReviewRunID) || r.CreationEventID != c.ReviewCreationEventID {
		return workflow.ErrConflict
	}
	var gate workflow.GateDecidedPayload
	if json.Unmarshal(events[7].Payload, &gate) != nil || gate.GoalDAGAcceptance == nil || gate.GoalDAGAcceptance.DecisionDigest != decisionDigest {
		return workflow.ErrConflict
	}
	if e = verifyGoalDAGReviewOwnersTxV1(ctx, tx, workspace, id, c, true); e != nil {
		return e
	}
	return tx.Rollback()
}

// AppendGoalDAGClaimAcceptedV1 stores only the explicitly selected original
// verified acceptance and the Workflow terminal in one existing pinned SQLite
// transaction. App must authenticate physical source/Task/parent and user
// consent independently; supplied copies and digests are not authorization.
func AppendGoalDAGClaimAcceptedV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte, proof GoalDAGReviewFinishedEvidenceV1) (GoalDAGAcceptedEventsV1, error) {
	return appendGoalDAGClaimAcceptedWithObservationV1(ctx, path, expected, head, draft, definitionJSON, proof, nil)
}

// Only a package synthetic test supplies an observation after the successful
// first INSERT. It receives row count, never a transaction or authority.
func appendGoalDAGClaimAcceptedWithObservationV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte, proof GoalDAGReviewFinishedEvidenceV1, afterGate func(int64) error) (GoalDAGAcceptedEventsV1, error) {
	var zero GoalDAGAcceptedEventsV1
	if ctx == nil || ctx.Err() != nil || expected == nil || head.Sequence != 7 || !validColdWorkflowHeadV1(head) || draft.Type != workflow.EventGateDecided || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > workflow.MaxGoalDAGClaimIntentPayloadBytesV1 {
		return zero, workflow.ErrConflict
	}
	var gate workflow.GateDecidedPayload
	if json.Unmarshal(draft.Payload, &gate) != nil || gate.GoalDAGAcceptance == nil || gate.Decision != workflow.GateApproved {
		return zero, workflow.ErrConflict
	}
	first, e := workflow.NewEvent(draft, 8, head.EventHash)
	if e != nil || first.SchemaVersion != workflow.SchemaVersion {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	raw, e := canonicaljson.Marshal(workflow.RunFinishedPayload{State: workflow.RunStateCompleted, ResumeIndex: -1, Reason: workflow.GoalDAGAcceptanceFinishReasonV1})
	if e != nil {
		return zero, e
	}
	finish, e := workflow.NewEvent(workflow.EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventRunFinished, OccurredAt: draft.OccurredAt, Payload: raw}, 9, first.EventHash)
	if e != nil || finish.SchemaVersion != workflow.SchemaVersion {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	events := GoalDAGAcceptedEventsV1{first, finish}
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	ro, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return zero, e
	}
	ro.SetMaxOpenConns(1)
	pre, e := ro.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return zero, errors.Join(e, ro.Close())
	}
	_, e = verifyGoalDAGAcceptedCandidateTxV1(ctx, pre, events, head, definitionJSON, proof)
	e = errors.Join(e, pre.Rollback(), ro.Close())
	after, oe := observeColdWorkflowFilesV1(path)
	if e != nil || oe != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, e, oe)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"))
	if e != nil {
		return zero, e
	}
	db.SetMaxOpenConns(1)
	closed := false
	defer func() {
		if !closed {
			_ = db.Close()
		}
	}()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	current, e := taskParallelDecisionDeliveryFileV1(path, before.database)
	if e != nil || !sameColdWorkflowFileV1(current, before.database) || verifyGoalDAGWritePathV1(path, before) != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if e = verifyTaskParallelDecisionDeliveryDurabilityV1(ctx, tx); e != nil {
		return zero, e
	}
	coords, e := verifyGoalDAGAcceptedCandidateTxV1(ctx, tx, events, head, definitionJSON, proof)
	if e != nil {
		return zero, e
	}
	for i, event := range []workflow.Event{first, finish} {
		result, e := tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
		if e != nil {
			return zero, e
		}
		rows, e := result.RowsAffected()
		if e != nil || rows != 1 {
			return zero, errors.Join(workflow.ErrConflict, e)
		}
		if i == 0 && afterGate != nil {
			if e = afterGate(rows); e != nil {
				return zero, e
			}
		}
		if e = verifyGoalDAGWritePathV1(path, before); e != nil {
			return zero, e
		}
	}
	// Both events now exist in the SAME uncommitted transaction. The scanner
	// rejects an orphan seq8 and independently retains every original owner.
	if e = verifyGoalDAGReviewOwnersTxV1(ctx, tx, draft.WorkspaceHash, draft.WorkflowID, coords, true); e != nil {
		return zero, e
	}
	if e = tx.Commit(); e != nil {
		return events, errors.Join(ErrGoalDAGClaimAcceptedUnconfirmedV1, e)
	}
	if e = db.Close(); e != nil {
		return events, errors.Join(ErrGoalDAGClaimAcceptedUnconfirmedV1, e)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return events, errors.Join(ErrGoalDAGClaimAcceptedUnconfirmedV1, e)
	}
	head9 := ColdWorkflowHeadV1{Sequence: 9, EventHash: finish.EventHash}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, first.WorkspaceHash, first.WorkflowID, &head9)
	if e != nil || len(readback.Events) != 9 || readback.Events[6].EventHash != head.EventHash || readback.Events[7].EventID != first.EventID || readback.Events[7].EventHash != first.EventHash || readback.Events[8].EventID != finish.EventID || !readback.Snapshot.Finished || readback.Snapshot.FinishState != workflow.RunStateCompleted {
		return events, errors.Join(ErrGoalDAGClaimAcceptedUnconfirmedV1, e)
	}
	if e = RequireColdGoalDAGAcceptedReservationV1(ctx, path, final.database, first.WorkspaceHash, first.WorkflowID, head9, coords, gate.GoalDAGAcceptance.DecisionDigest); e != nil {
		return events, errors.Join(ErrGoalDAGClaimAcceptedUnconfirmedV1, e)
	}
	return events, nil
}

func verifyGoalDAGAcceptedCandidateTxV1(ctx context.Context, tx *sql.Tx, events GoalDAGAcceptedEventsV1, head ColdWorkflowHeadV1, definitionJSON []byte, proof GoalDAGReviewFinishedEvidenceV1) (GoalDAGReviewCoordinatesV1, error) {
	var zero GoalDAGReviewCoordinatesV1
	event := events.Gate
	if e := verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return zero, e
	}
	var foreign int
	if e := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, event.WorkspaceHash).Scan(&foreign); !errors.Is(e, sql.ErrNoRows) {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	var count, blobs int
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json) BETWEEN 1 AND ? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, event.WorkflowID).Scan(&count, &blobs); e != nil || count != 7 || blobs != 7 {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	original, e := loadTaskParallelEventsV2(ctx, tx, event.WorkflowID)
	if e != nil || len(original) != 7 || original[6].EventHash != head.EventHash {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	m, e := validateGoalDAGOwnerMarkerV1(ctx, tx, original, event.WorkflowID, event.WorkspaceHash)
	if e != nil || m.HasNativeSelectedClaimV1() {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	after, e := workflow.Project(append(append([]workflow.Event{}, original...), events.Gate, events.Finished))
	if e != nil || after == nil || after.LastSeq != 9 || !after.Finished || after.ResumeIndex != -1 || after.FinishState != workflow.RunStateCompleted || after.Steps[3].State != workflow.StepSucceeded {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	coords, e := verifyGoalDAGReviewTerminalProofV1(original[:6], original[6], definitionJSON, proof)
	if e != nil {
		return zero, e
	}
	var gate workflow.GateDecidedPayload
	var plan GoalDAGReviewPlanV1
	var def workflow.Definition
	if json.Unmarshal(event.Payload, &gate) != nil || gate.GoalDAGAcceptance == nil || json.Unmarshal(proof.Prior.ReviewPlan, &plan) != nil || json.Unmarshal(definitionJSON, &def) != nil || def.Verification == nil {
		return zero, workflow.ErrConflict
	}
	selected := gate.GoalDAGAcceptance.Selection
	if selected.AcceptanceDigest != def.Verification.Digest || selected.SubjectVersion != plan.SubjectVersion || selected.ReviewReceiptSHA256 != reviewDigestV1(proof.ReviewReceipt) || selected.ReviewReportSHA256 != reviewDigestV1(proof.ReviewOutput) || selected.ReviewRunID != string(coords.ReviewRunID) || selected.ReviewCreationEventID != coords.ReviewCreationEventID {
		return zero, workflow.ErrConflict
	}
	// When originally marked, bind the reviewed attached Task digest to that
	// original native RunCreated proof. Unmarked legacy copies never supply
	// user authentication; App must independently authenticate the exact row.
	var created domain.RunCreatedPayload
	if json.Unmarshal(proof.Prior.Program.WorkerEvents[0].Payload, &created) != nil {
		return zero, workflow.ErrConflict
	}
	if r := created.GoalDAGPermissionRouteV1; r != nil && (r.AttachedTaskDigest != selected.AttachedTaskDigest || r.TaskRevision != selected.AttachedTaskRevision || r.TaskID != selected.ChildTaskID || r.GoalID != selected.GoalID || r.GoalRevision != selected.GoalRevision || r.GraphDigest != selected.GraphDigest || r.ClaimDigest != selected.ClaimDigest || r.ParentGrantDigest != selected.GrantDigest || r.WorkflowID != string(selected.WorkflowID)) {
		return zero, workflow.ErrConflict
	}
	if e = verifyGoalDAGReviewOwnersTxV1(ctx, tx, event.WorkspaceHash, event.WorkflowID, coords, true); e != nil {
		return zero, e
	}
	return coords, nil
}
