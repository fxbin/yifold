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
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrGoalDAGClaimReviewStartedUnconfirmedV1 consumes this original bind attempt.
var ErrGoalDAGClaimReviewStartedUnconfirmedV1 = errors.New("goal DAG Reviewer bind commit/readback unconfirmed; do not retry")

// GoalDAGReviewCoordinatesV1 names the exact third Run reservation alongside
// both already successful original Run/creation coordinates. No launch authority.
type GoalDAGReviewCoordinatesV1 struct {
	WorkerRunID            domain.RunID `json:"worker_run_id"`
	WorkerCreationEventID  string       `json:"worker_creation_event_id"`
	ProgramRunID           domain.RunID `json:"program_run_id"`
	ProgramCreationEventID string       `json:"program_creation_event_id"`
	ReviewRunID            domain.RunID `json:"review_run_id"`
	ReviewCreationEventID  string       `json:"review_creation_event_id"`
}

func (c GoalDAGReviewCoordinatesV1) valid() bool {
	return c.WorkerRunID != "" && c.ProgramRunID != "" && c.ReviewRunID != "" && c.WorkerRunID != c.ProgramRunID && c.WorkerRunID != c.ReviewRunID && c.ProgramRunID != c.ReviewRunID && c.WorkerCreationEventID != "" && c.ProgramCreationEventID != "" && c.ReviewCreationEventID != "" && c.WorkerCreationEventID != c.ProgramCreationEventID && c.WorkerCreationEventID != c.ReviewCreationEventID && c.ProgramCreationEventID != c.ReviewCreationEventID
}

// GoalDAGReviewPlanV1 freezes the reviewed independent stage, its prior
// terminal facts, nonborrowable model limit and exact native prompt/config
// artifact bytes. App independently constructs the prompt and guarantees its
// effective read-only tool surface; this storage envelope cannot grant tools.
type GoalDAGReviewPlanV1 struct {
	Version                    int                        `json:"version"`
	WorkflowID                 workflow.ID                `json:"workflow_id"`
	ProgramFinishedEventHash   string                     `json:"program_finished_event_hash"`
	DefinitionSHA256           string                     `json:"definition_sha256"`
	Coordinates                GoalDAGReviewCoordinatesV1 `json:"coordinates"`
	WorkerTerminal             workflow.RunAnchor         `json:"worker_terminal"`
	ProgramTerminal            workflow.RunAnchor         `json:"program_terminal"`
	WorkerOutputSHA256         string                     `json:"worker_output_sha256"`
	ProgramOutputSHA256        string                     `json:"program_output_sha256"`
	SubjectVersion             string                     `json:"subject_version"`
	AcceptanceDigest           string                     `json:"acceptance_digest"`
	ReviewerConfigFingerprint  string                     `json:"reviewer_config_fingerprint"`
	ReviewerMaxModelRequests   uint64                     `json:"reviewer_max_model_requests"`
	FrozenReviewerConfigSHA256 string                     `json:"frozen_reviewer_config_sha256"`
	PromptSHA256               string                     `json:"prompt_sha256"`
}

// Copies are read and authenticated by the App under its original locks. Only
// exact shape, content addresses and internal consistency are checked here.
type GoalDAGReviewStartedEvidenceV1 struct {
	Program                                        GoalDAGProgramFinishedEvidenceV1
	ReviewPlan, FrozenReviewerConfig, ReviewPrompt []byte
}

func reviewDigestV1(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }

func verifyGoalDAGReviewPlanV1(original []workflow.Event, before *workflow.Snapshot, event workflow.Event, definitionJSON []byte, proof GoalDAGReviewStartedEvidenceV1) (GoalDAGReviewCoordinatesV1, error) {
	var zero GoalDAGReviewCoordinatesV1
	if len(original) != 5 || before == nil || before.GoalDAGClaimIntent == nil || before.Definition == nil || len(proof.ReviewPlan) == 0 || len(proof.ReviewPlan) > 1<<20 || len(proof.FrozenReviewerConfig) == 0 || len(proof.FrozenReviewerConfig) > 1<<20 || len(proof.ReviewPrompt) == 0 || len(proof.ReviewPrompt) > 256*1024 || !utf8.Valid(proof.ReviewPrompt) {
		return zero, workflow.ErrConflict
	}
	// Re-prove the complete original native-shaped Program success, not only a
	// self-reported seq5 result/coverage digest.
	prior, e := workflow.Project(original[:4])
	if e != nil {
		return zero, e
	}
	if e = verifyGoalDAGProgramTerminalProofV1(original[:4], prior, original[4], definitionJSON, proof.Program); e != nil {
		return zero, e
	}
	var d workflow.Definition
	var started, program workflow.StepStartedPayload
	var workerFinished, programFinished workflow.StepFinishedPayload
	var script goalDAGProgramPlanEnvelopeV1
	if json.Unmarshal(definitionJSON, &d) != nil || d.Validate() != nil || workflow.ValidateStageModelBudgetArtifactV1(definitionJSON, d) != nil || d.StageModelBudgets == nil || d.Verification == nil || json.Unmarshal(event.Payload, &started) != nil || json.Unmarshal(original[3].Payload, &program) != nil || json.Unmarshal(original[2].Payload, &workerFinished) != nil || json.Unmarshal(original[4].Payload, &programFinished) != nil || workerFinished.Terminal == nil || programFinished.Terminal == nil || json.Unmarshal(proof.Program.ProgramPlan, &script) != nil {
		return zero, workflow.ErrConflict
	}
	cap, partitioned, e := d.StageModelRequestLimitV1("review")
	if e != nil || !partitioned || cap == 0 {
		return zero, workflow.ErrConflict
	}
	m := before.GoalDAGClaimIntent
	coords := GoalDAGReviewCoordinatesV1{domain.RunID(m.WorkerRunID), m.WorkerCreationEventID, domain.RunID(program.RunID), program.CreationEventID, domain.RunID(started.RunID), started.CreationEventID}
	if !coords.valid() {
		return zero, workflow.ErrConflict
	}
	var cfg, programCfg contract.FrozenRunConfig
	if json.Unmarshal(proof.FrozenReviewerConfig, &cfg) != nil || json.Unmarshal(proof.Program.FrozenProgramConfig, &programCfg) != nil || cfg.ConfigFingerprint != started.ConfigFingerprint || cfg.Projection.Preset != "read-only" || cfg.Projection.AgentDigest != "" || cfg.Projection.Policy.Write != "deny" || cfg.Projection.Policy.Exec != "deny" || cfg.Projection.Verification.Commands != 0 || !reflect.DeepEqual(cfg.Projection.Provider, programCfg.Projection.Provider) || !reflect.DeepEqual(cfg.Projection.Policy.ProtectedPaths, programCfg.Projection.Policy.ProtectedPaths) {
		return zero, workflow.ErrConflict
	}
	expectedCfg, e := contract.NewFrozenRunConfig(started.ConfigFingerprint, cfg.Projection)
	if e != nil {
		return zero, e
	}
	cfgBytes, e := contract.EncodeRedactedJSON(expectedCfg)
	if e != nil || !bytes.Equal(cfgBytes, proof.FrozenReviewerConfig) {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	emptyFP, e := contract.FingerprintVerificationCommands(nil)
	if e != nil || cfg.Projection.Verification.Fingerprint != emptyFP {
		return zero, workflow.ErrConflict
	}
	plan := GoalDAGReviewPlanV1{Version: 1, WorkflowID: event.WorkflowID, ProgramFinishedEventHash: original[4].EventHash, DefinitionSHA256: before.Definition.Artifact.SHA256, Coordinates: coords, WorkerTerminal: *workerFinished.Terminal, ProgramTerminal: *programFinished.Terminal, WorkerOutputSHA256: workerFinished.Output.SHA, ProgramOutputSHA256: programFinished.Output.SHA, SubjectVersion: script.SubjectVersion, AcceptanceDigest: d.Verification.Digest, ReviewerConfigFingerprint: started.ConfigFingerprint, ReviewerMaxModelRequests: cap, FrozenReviewerConfigSHA256: reviewDigestV1(proof.FrozenReviewerConfig), PromptSHA256: reviewDigestV1(proof.ReviewPrompt)}
	expected, e := contract.EncodeRedactedJSON(plan)
	if e != nil || !bytes.Equal(expected, proof.ReviewPlan) || started.Input.SHA != reviewDigestV1(expected) || started.Input.Ref != started.Input.SHA {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	return coords, nil
}

func verifyGoalDAGReviewOwnersTxV1(ctx context.Context, tx *sql.Tx, workspace string, id workflow.ID, c GoalDAGReviewCoordinatesV1, bound bool) error {
	if !c.valid() {
		return workflow.ErrConflict
	}
	if e := verifyGoalDAGProgramFinishedOwnersTxV1(ctx, tx, workspace, id, c.WorkerRunID, c.WorkerCreationEventID, c.ProgramRunID, c.ProgramCreationEventID); e != nil {
		return e
	}
	for _, q := range []struct {
		run      domain.RunID
		creation string
	}{{run: c.ReviewRunID}, {creation: c.ReviewCreationEventID}} {
		owners, e := taskParallelOwnerIDsV2(ctx, tx, workspace, q.run, q.creation, true)
		if e != nil || (bound && (len(owners) != 1 || owners[0] != id)) || (!bound && len(owners) != 0) {
			return errors.Join(workflow.ErrConflict, e)
		}
	}
	return nil
}

func verifyGoalDAGReviewStartedCandidateTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, head ColdWorkflowHeadV1, definitionJSON []byte, proof GoalDAGReviewStartedEvidenceV1) (GoalDAGReviewCoordinatesV1, error) {
	var zero GoalDAGReviewCoordinatesV1
	if e := verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return zero, e
	}
	var foreign int
	if e := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, event.WorkspaceHash).Scan(&foreign); !errors.Is(e, sql.ErrNoRows) {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	var count, blobs int
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json) BETWEEN 1 AND ? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, event.WorkflowID).Scan(&count, &blobs); e != nil || count != 5 || blobs != 5 {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	original, e := loadTaskParallelEventsV2(ctx, tx, event.WorkflowID)
	if e != nil || len(original) != 5 || original[4].Seq != head.Sequence || original[4].EventHash != head.EventHash {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if _, e = validateGoalDAGOwnerMarkerV1(ctx, tx, original, event.WorkflowID, event.WorkspaceHash); e != nil {
		return zero, e
	}
	before, e := workflow.Project(original)
	if e != nil || before == nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	after, e := workflow.Project(append(append([]workflow.Event{}, original...), event))
	if e != nil || after == nil || after.LastSeq != 6 || after.Finished {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	coords, e := verifyGoalDAGReviewPlanV1(original, before, event, definitionJSON, proof)
	if e != nil {
		return zero, e
	}
	if e = verifyGoalDAGReviewOwnersTxV1(ctx, tx, event.WorkspaceHash, event.WorkflowID, coords, false); e != nil {
		return zero, e
	}
	return coords, nil
}

// RequireColdGoalDAGReviewReservationV1 proves only exact original seq6 and
// all six current reservation coordinates. No Run or Reviewer start authority.
func RequireColdGoalDAGReviewReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, head ColdWorkflowHeadV1, c GoalDAGReviewCoordinatesV1) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || workspace == "" || !workflow.IsGoalDAGClaimWorkflowIDV1(id) || head.Sequence != 6 || !validColdWorkflowHeadV1(head) || !c.valid() {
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
	if e != nil || len(events) != 6 || events[5].EventHash != head.EventHash {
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
	if e = verifyGoalDAGReviewOwnersTxV1(ctx, tx, workspace, id, c, true); e != nil {
		return e
	}
	return tx.Rollback()
}

// AppendGoalDAGClaimReviewStartedV1 reserves only the original independent Reviewer
// after proven successful Program. The caller must independently read the actual pinned original
// Run journal, artifacts, and attached Task under its locks. Supplied event bytes
// are replayed here; this helper cannot authenticate their physical source.
// No Reviewer dispatch, Run creation, model request, retry or Task acceptance is authorized.
func AppendGoalDAGClaimReviewStartedV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte, proof GoalDAGReviewStartedEvidenceV1) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || head.Sequence != 5 || !validColdWorkflowHeadV1(head) || draft.Type != workflow.EventStepStarted || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > workflow.MaxGoalDAGClaimIntentPayloadBytesV1 {
		return zero, workflow.ErrConflict
	}
	var finished workflow.StepStartedPayload
	if json.Unmarshal(draft.Payload, &finished) != nil {
		return zero, workflow.ErrConflict
	}
	event, err := workflow.NewEvent(draft, 6, head.EventHash)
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
	_, err = verifyGoalDAGReviewStartedCandidateTxV1(ctx, pre, event, head, definitionJSON, proof)
	err = errors.Join(err, pre.Rollback(), ro.Close())
	after, obsErr := observeColdWorkflowFilesV1(path)
	if err != nil || obsErr != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, err, obsErr)
	}
	// Use the original WAL database in rw (not rwc) and FULL synchronization;
	// no schema/DDL migration path, only exact Reviewer reservation within one write transaction.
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
	coords, err := verifyGoalDAGReviewStartedCandidateTxV1(ctx, tx, event, head, definitionJSON, proof)
	if err != nil {
		return zero, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return zero, err
	}
	if err = verifyGoalDAGWritePathV1(path, before); err != nil {
		return zero, err
	}
	// Re-scan in the same transaction after the insert: exact six owners.
	if err = verifyGoalDAGReviewOwnersTxV1(ctx, tx, draft.WorkspaceHash, draft.WorkflowID, coords, true); err != nil {
		return zero, errors.Join(errors.New("post-insert Reviewer owner proof"), err)
	}
	if err = tx.Commit(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimReviewStartedUnconfirmedV1, err)
	}
	if err = db.Close(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimReviewStartedUnconfirmedV1, err)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return event, errors.Join(ErrGoalDAGClaimReviewStartedUnconfirmedV1, e)
	}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, &ColdWorkflowHeadV1{Sequence: 6, EventHash: event.EventHash})
	if e != nil || len(readback.Events) != 6 || readback.Events[4].EventHash != head.EventHash || readback.Events[5].EventID != event.EventID || readback.Snapshot.GoalDAGClaimIntent == nil {
		return event, errors.Join(ErrGoalDAGClaimReviewStartedUnconfirmedV1, e)
	}
	if e = RequireColdGoalDAGReviewReservationV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, ColdWorkflowHeadV1{Sequence: 6, EventHash: event.EventHash}, coords); e != nil {
		return event, errors.Join(ErrGoalDAGClaimReviewStartedUnconfirmedV1, e)
	}
	return event, nil
}
