package sqlite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// These are factual immutable Workflow coordinates, not authorization or
// proof of human acceptance. The caller must separately verify the original
// Task/Run/artifacts and retain the actual live physical owner.
type VerifiedProcedureAcceptedSourceAnchorV1 struct {
	WorkflowID      workflow.ID
	TaskID          string
	SourcePinDigest string
	Definition      workflow.DefinitionRef
	DefinitionJSON  []byte
	Head            ColdWorkflowHeadV1
	RunIDs          [3]domain.RunID
}
type VerifiedProcedureSelectedCreatedAnchorV1 struct {
	WorkflowID     workflow.ID
	CreatedEventID string
	Head           ColdWorkflowHeadV1
	MarkerDigest   string
}

// The attempted creation may exist even if readback or the deadline fails.
// No retry or recovery authority follows from the returned event.
var ErrVerifiedProcedureAssistCreatedUnconfirmedV1 = errors.New("verified procedure Workflow creation unconfirmed; do not retry")

func verifiedProcedureSelectedLiveV1(m workflow.VerifiedProcedureAssistIntentV1, now time.Time) bool {
	return !now.Before(m.SelectedAt) && now.Before(m.ExpiresAt)
}

func readVerifiedProcedureSourceTxV1(ctx context.Context, tx *sql.Tx, workspace string, source VerifiedProcedureAcceptedSourceAnchorV1) (*workflow.Snapshot, error) {
	if !workflow.DefinitionID(source.WorkflowID).Valid() || !strings.HasPrefix(source.TaskID, "task_") || !workflow.DefinitionID(source.TaskID).Valid() || !contract.ValidEvidenceDigest(source.SourcePinDigest) || !validColdWorkflowHeadV1(source.Head) {
		return nil, workflow.ErrConflict
	}
	var count, maxBytes, totalBytes int64
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(length(CAST(payload_json AS BLOB))),0),COALESCE(SUM(length(CAST(payload_json AS BLOB))),0) FROM workflow_events WHERE workflow_id=?`, source.WorkflowID).Scan(&count, &maxBytes, &totalBytes); e != nil || count < 1 || uint64(count) != source.Head.Sequence || count > coldWorkflowMaxEventsV1 || maxBytes < 1 || maxBytes > coldWorkflowMaxEventBytesV1 || totalBytes > coldWorkflowMaxBodyBytesV1 {
		return nil, errors.Join(workflow.ErrConflict, e)
	}
	rows, e := tx.QueryContext(ctx, loadWorkflowEventsSQL, source.WorkflowID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	events := make([]workflow.Event, 0, count)
	for rows.Next() {
		event, e := scanWorkflowEvent(rows)
		if e != nil || event.WorkflowID != source.WorkflowID || event.WorkspaceHash != workspace || event.SchemaVersion != workflow.SchemaVersion {
			return nil, errors.Join(workflow.ErrConflict, e)
		}
		events = append(events, event)
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil || len(events) != int(count) || events[len(events)-1].EventHash != source.Head.EventHash {
		return nil, errors.Join(workflow.ErrConflict, e)
	}
	s, e := workflow.Project(events)
	if e != nil || s == nil || s.Definition == nil || s.TaskID != source.TaskID || !s.Finished || s.FinishState != workflow.RunStateCompleted || s.LastRetry != nil || s.GoalWorkerMemoryIntent != nil || s.ManualSkillStartIntent != nil || s.GoalDAGClaimIntent != nil || s.VerifiedProcedureAssistIntent != nil || s.HostLaunch != nil || len(s.Steps) != 3 || len(s.Attempts) != 3 {
		return nil, errors.Join(workflow.ErrConflict, e)
	}
	if e = verifyVerifiedProcedureHistoricalDefinitionTxV1(ctx, tx, workspace, source, s); e != nil {
		return nil, e
	}
	kinds := [3]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview}
	seenRun := map[domain.RunID]bool{}
	seenCreation := map[string]bool{}
	for i, step := range s.Steps {
		tries := s.Attempts[step.ID]
		rid := source.RunIDs[i]
		if !strings.HasPrefix(string(rid), "run_") || !workflow.DefinitionID(rid).Valid() || seenRun[rid] || s.Kinds[step.ID] != kinds[i] || step.State != workflow.StepSucceeded || len(tries) != 1 || tries[0].Number != 1 || tries[0].State != workflow.StepSucceeded || tries[0].RunID != rid || tries[0].Terminal == nil || !strings.HasPrefix(tries[0].CreationEventID, "evt_") || !workflow.DefinitionID(tries[0].CreationEventID).Valid() || seenCreation[tries[0].CreationEventID] {
			return nil, workflow.ErrConflict
		}
		seenRun[rid] = true
		seenCreation[tries[0].CreationEventID] = true
		for _, q := range []struct {
			r domain.RunID
			c string
		}{{rid, ""}, {"", tries[0].CreationEventID}} {
			ids, e := taskParallelOwnerIDsV2(ctx, tx, workspace, q.r, q.c, true)
			if e != nil || len(ids) != 1 || ids[0] != source.WorkflowID {
				return nil, errors.Join(workflow.ErrConflict, e)
			}
		}
	}
	return s, nil
}

// Automatic legacy Task definitions are private immutable artifacts, not
// entries in the saved plan catalog. Only the exact original auto namespace
// and initial revision may have no index; actual exact canonical source bytes
// and frozen ref/step contract are mandatory for both indexed and private
// sources. The App independently pins the original artifact and accepted Task.
func verifyVerifiedProcedureHistoricalDefinitionTxV1(ctx context.Context, tx *sql.Tx, workspace string, source VerifiedProcedureAcceptedSourceAnchorV1, s *workflow.Snapshot) error {
	ref := source.Definition
	body := source.DefinitionJSON
	if s == nil || s.Definition == nil || ref != *s.Definition || ref.Validate() != nil || ref.Artifact.TruncatedPreview != "" || len(body) == 0 || len(body) > workflow.MaxDefinitionArtifactBytes || int64(len(body)) != ref.Artifact.Bytes || fmt.Sprintf("sha256:%x", sha256.Sum256(body)) != ref.Artifact.SHA256 {
		return workflow.ErrConflict
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var def workflow.Definition
	if decoder.Decode(&def) != nil || decoder.Decode(&struct{}{}) != io.EOF || def.Validate() != nil || def.SchemaVersion != workflow.DefinitionSchemaVersion || def.ID != ref.ID || def.Revision != ref.Revision || def.WorkspaceHash != workspace || def.PlanMode != "" || def.Verification == nil || def.IssueSourceDigest != "" || def.ProjectedBaseline != nil || def.ParallelBudgets != nil || def.StageModelBudgets != nil || def.ApprovalWaitSeconds != 0 || len(def.Nodes) != 3 || len(s.Specs) != 3 {
		return workflow.ErrConflict
	}
	canonical, e := contract.EncodeRedactedJSON(def)
	if e != nil || !bytes.Equal(canonical, body) {
		return errors.Join(workflow.ErrConflict, e)
	}
	for i, n := range def.Nodes {
		step := s.Specs[i]
		if n.ID != step.ID || n.Kind != step.Kind || step.Index != i || n.MaxAttempts != step.MaxAttempts || n.MaxAttempts != 1 || n.RetryFrom != "" || step.RetryFrom != "" || n.CapabilityProfile != "" || !slices.Equal(n.Inputs, step.Inputs) {
			return workflow.ErrConflict
		}
	}
	var sha string
	var size int64
	e = tx.QueryRowContext(ctx, `SELECT artifact_sha256,artifact_bytes FROM workflow_definitions WHERE workspace_hash=? AND definition_id=? AND revision=?`, workspace, ref.ID, ref.Revision).Scan(&sha, &size)
	if e == nil {
		if sha != ref.Artifact.SHA256 || size != ref.Artifact.Bytes {
			return workflow.ErrConflict
		}
		return nil
	}
	if !errors.Is(e, sql.ErrNoRows) || ref.ID != workflow.DefinitionID("wfl_task_"+source.TaskID) || ref.Revision != 1 {
		return errors.Join(workflow.ErrConflict, e)
	}
	// A source with any conflicting saved revision is not an original private
	// auto definition. Never repair/add a missing index on this read route.
	var found int
	if e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_definitions WHERE workspace_hash=? AND definition_id=? LIMIT 1`, workspace, ref.ID).Scan(&found); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	return nil
}

// Strictly exclude other reserved/unknown/foreign rows, including a hidden
// schema13 member on a legacy row. The exception is exactly one selected
// creation row, independently verified below; unrelated ordinary bodies are
// not recalled into the new Task.
func verifyVerifiedProcedureScopeTxV1(ctx context.Context, tx *sql.Tx, workspace string, selected workflow.ID) error {
	if e := verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return e
	}
	// Bound all payload bytes before the JSON-aware metadata predicate.
	var count, maxBytes, totalBytes int64
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(length(CAST(payload_json AS BLOB))),0),COALESCE(SUM(length(CAST(payload_json AS BLOB))),0) FROM workflow_events`).Scan(&count, &maxBytes, &totalBytes); e != nil || count < 1 || count > 65537 || maxBytes < 1 || maxBytes > coldWorkflowMaxEventBytesV1 || totalBytes > coldWorkflowMaxBodyBytesV1 {
		return errors.Join(workflow.ErrConflict, e)
	}
	var marker int
	args := []any{workspace, selected, workflow.VerifiedProcedureAssistIntentEventSchemaV1, workflow.EventRunCreated, len(workflow.TaskParallelWorkflowIDPrefixV2), workflow.TaskParallelWorkflowIDPrefixV2, len(workflow.GoalDAGClaimWorkflowIDPrefixV1), workflow.GoalDAGClaimWorkflowIDPrefixV1, workflow.SchemaVersion, workflow.EventRunCreated, workflow.EventStepStarted, workflow.EventStepFinished, workflow.EventRunFinished, workflow.EventWorkflowPaused, workflow.EventWorkflowContinued, workflow.EventRetryAuthorized, workflow.EventGateDecided}
	args = append(args, taskParallelReservedEventArgsV2()...)
	e := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? OR (NOT(workflow_id=? AND seq=1 AND schema_version=? AND event_type=?) AND (substr(workflow_id,1,?)=? OR substr(workflow_id,1,?)=? OR typeof(workflow_id)<>'text' OR typeof(schema_version)<>'integer' OR typeof(event_type)<>'text' OR schema_version NOT IN (0,?) OR event_type NOT IN (?,?,?,?,?,?,?,?) OR NOT json_valid(CAST(payload_json AS TEXT)) OR CASE WHEN json_valid(CAST(payload_json AS TEXT)) THEN EXISTS(SELECT 1 FROM json_each(CAST(payload_json AS TEXT)) AS special_fields WHERE replace(lower(CAST(special_fields.key AS TEXT)), 'ſ','s') IN ('goal_dag_claim_intent_v1','goal_worker_memory_intent_v1','manual_skill_start_intent_v1','manual_skill_reference_start_intent_v1','host_launch_v1','verified_procedure_assist_intent_v1')) ELSE 1 END OR `+taskParallelReservedEventPredicateV2+`)) LIMIT 1`, args...).Scan(&marker)
	if !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	return verifyVerifiedProcedureOrdinaryHistoriesTxV1(ctx, tx, workspace, selected)
}

// A selected exception is stricter than the old blanket's metadata-only
// negative test: every other observed ordinary chain must be well-formed.
// Bound the entire local scan and keep it within this transaction; no body
// is returned, recalled, copied into an artifact or conferred as authority.
func verifyVerifiedProcedureOrdinaryHistoriesTxV1(ctx context.Context, tx *sql.Tx, workspace string, selected workflow.ID) error {
	const maxScopeEvents = 65536
	const maxScopeChains = 4096
	var count, maxBytes, totalBytes int64
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(length(CAST(payload_json AS BLOB))),0),COALESCE(SUM(length(CAST(payload_json AS BLOB))),0) FROM workflow_events WHERE workflow_id<>?`, selected).Scan(&count, &maxBytes, &totalBytes); e != nil || count < 1 || count > maxScopeEvents || maxBytes < 1 || maxBytes > coldWorkflowMaxEventBytesV1 || totalBytes > coldWorkflowMaxBodyBytesV1 {
		return errors.Join(workflow.ErrConflict, e)
	}
	rows, e := tx.QueryContext(ctx, `SELECT schema_version,event_id,workflow_id,workspace_hash,seq,occurred_at,event_type,payload_json,prev_hash,event_hash FROM workflow_events WHERE workflow_id<>? ORDER BY workflow_id,seq LIMIT ?`, selected, maxScopeEvents+1)
	if e != nil {
		return e
	}
	defer rows.Close()
	var chain []workflow.Event
	chains := 0
	seen := int64(0)
	validate := func() error {
		if len(chain) == 0 {
			return nil
		}
		chains++
		if chains > maxScopeChains {
			return workflow.ErrConflict
		}
		snap, e := workflow.Project(chain)
		if e != nil || snap == nil || snap.WorkspaceHash != workspace || snap.GoalDAGClaimIntent != nil || snap.VerifiedProcedureAssistIntent != nil || snap.GoalWorkerMemoryIntent != nil || snap.ManualSkillStartIntent != nil || snap.HostLaunch != nil {
			return errors.Join(workflow.ErrConflict, e)
		}
		return nil
	}
	for rows.Next() {
		v, e := scanWorkflowEvent(rows)
		if e != nil || v.WorkspaceHash != workspace {
			return errors.Join(workflow.ErrConflict, e)
		}
		seen++
		if len(chain) > 0 && chain[0].WorkflowID != v.WorkflowID {
			if e = validate(); e != nil {
				return e
			}
			chain = nil
		}
		if len(chain) >= coldWorkflowMaxEventsV1 {
			return workflow.ErrConflict
		}
		chain = append(chain, v)
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil || seen != count {
		return errors.Join(workflow.ErrConflict, e)
	}
	return validate()
}
func verifyVerifiedProcedureTargetDefinitionTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, definitionJSON, material []byte) (workflow.VerifiedProcedureAssistIntentV1, error) {
	var zero workflow.VerifiedProcedureAssistIntentV1
	if workflow.ValidateVerifiedProcedureAssistDefinitionV1(event, definitionJSON) != nil || workflow.ValidateVerifiedProcedureAssistMaterialV1(event, material) != nil {
		return zero, workflow.ErrConflict
	}
	s, e := workflow.Project([]workflow.Event{event})
	if e != nil || s == nil || s.Definition == nil || s.VerifiedProcedureAssistIntent == nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if e = verifyTaskParallelDefinitionRefV2(ctx, tx, event.WorkspaceHash, *s.Definition); e != nil {
		return zero, e
	}
	var latest uint64
	if e = tx.QueryRowContext(ctx, `SELECT MAX(revision) FROM workflow_definitions WHERE workspace_hash=? AND definition_id=?`, event.WorkspaceHash, s.Definition.ID).Scan(&latest); e != nil || latest != s.Definition.Revision {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	return *s.VerifiedProcedureAssistIntent, nil
}
func verifyVerifiedProcedureTargetOwnerTxV1(ctx context.Context, tx *sql.Tx, workspace string, m workflow.VerifiedProcedureAssistIntentV1, expected workflow.ID) error {
	for _, q := range []struct {
		r domain.RunID
		c string
	}{{domain.RunID(m.WorkerRunID), ""}, {"", m.WorkerCreationEventID}} {
		ids, e := taskParallelOwnerIDsV2(ctx, tx, workspace, q.r, q.c, true)
		if e != nil || expected == "" && len(ids) != 0 || expected != "" && (len(ids) != 1 || ids[0] != expected) {
			return errors.Join(workflow.ErrConflict, e)
		}
	}
	return nil
}
func verifyVerifiedProcedureCreationTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, source VerifiedProcedureAcceptedSourceAnchorV1, definitionJSON, material []byte) error {
	if e := verifyVerifiedProcedureScopeTxV1(ctx, tx, event.WorkspaceHash, ""); e != nil {
		return e
	}
	if source.WorkflowID == event.WorkflowID {
		return workflow.ErrConflict
	}
	if _, e := readVerifiedProcedureSourceTxV1(ctx, tx, event.WorkspaceHash, source); e != nil {
		return e
	}
	var found int
	if e := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workflow_id=? LIMIT 1`, event.WorkflowID).Scan(&found); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	m, e := verifyVerifiedProcedureTargetDefinitionTxV1(ctx, tx, event, definitionJSON, material)
	if e != nil || source.TaskID == m.TaskID || source.SourcePinDigest != m.SourcePinDigest || !verifiedProcedureSelectedLiveV1(m, time.Now().UTC()) {
		return errors.Join(workflow.ErrConflict, e)
	}
	return verifyVerifiedProcedureTargetOwnerTxV1(ctx, tx, event.WorkspaceHash, m, "")
}

// Reuse the same physical private-owner predicate as native Window Created,
// without importing any Window marker, scope, or authorization semantics.
func verifiedProcedureCreatedColdOriginV1(path string, a, b coldWorkflowFilesV1) bool {
	if !sameWindowCreatedColdOriginV2(a, b) {
		return false
	}
	_, e := os.Lstat(path + "-journal")
	return os.IsNotExist(e)
}

// RequireColdSelectedVerifiedProcedureSourceV1 is intentionally separate from
// the existing B126 blanket exclusion. It admits only the exact sole selected
// schema13 row and exact old source chain under the current physical pin. It
// neither proves the historical Task acceptance nor grants new execution.
func RequireColdSelectedVerifiedProcedureSourceV1(ctx context.Context, path string, expected os.FileInfo, workspace string, source VerifiedProcedureAcceptedSourceAnchorV1, selected VerifiedProcedureSelectedCreatedAnchorV1, definitionJSON, material []byte) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || !contract.ValidEvidenceDigest(workspace) || source.WorkflowID == selected.WorkflowID || !workflow.DefinitionID(selected.WorkflowID).Valid() || !workflow.DefinitionID(selected.CreatedEventID).Valid() || selected.Head.Sequence != 1 || !validColdWorkflowHeadV1(selected.Head) || !contract.ValidEvidenceDigest(selected.MarkerDigest) {
		return workflow.ErrConflict
	}
	if len(source.DefinitionJSON) == 0 || len(source.DefinitionJSON) > workflow.MaxDefinitionArtifactBytes {
		return workflow.ErrConflict
	}
	source.DefinitionJSON = append([]byte(nil), source.DefinitionJSON...)
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil || !verifiedProcedureCreatedColdOriginV1(path, before, before) {
		return errors.Join(workflow.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	var selectedExpiry time.Time
	defer func() {
		closeErr := db.Close()
		after, observeErr := observeColdWorkflowFilesV1(path)
		if closeErr != nil || observeErr != nil || !before.same(after) || !verifiedProcedureCreatedColdOriginV1(path, before, after) || ctx.Err() != nil || !selectedExpiry.IsZero() && !time.Now().UTC().Before(selectedExpiry) {
			err = errors.Join(err, workflow.ErrConflict, closeErr, observeErr, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyVerifiedProcedureScopeTxV1(ctx, tx, workspace, selected.WorkflowID); e != nil {
		return e
	}
	events, e := loadTaskParallelEventsV2(ctx, tx, selected.WorkflowID)
	if e != nil || len(events) != 1 || events[0].WorkspaceHash != workspace || events[0].EventID != selected.CreatedEventID || events[0].EventHash != selected.Head.EventHash {
		return errors.Join(workflow.ErrConflict, e)
	}
	m, e := verifyVerifiedProcedureTargetDefinitionTxV1(ctx, tx, events[0], definitionJSON, material)
	if e != nil {
		return e
	}
	selectedExpiry = m.ExpiresAt
	digest, e := workflow.VerifiedProcedureAssistWorkflowMarkerDigestV1(m)
	if e != nil || digest != selected.MarkerDigest || source.TaskID == m.TaskID || source.SourcePinDigest != m.SourcePinDigest || !verifiedProcedureSelectedLiveV1(m, time.Now().UTC()) {
		return errors.Join(workflow.ErrConflict, e)
	}
	if _, e = readVerifiedProcedureSourceTxV1(ctx, tx, workspace, source); e != nil {
		return e
	}
	if e = verifyVerifiedProcedureTargetOwnerTxV1(ctx, tx, workspace, m, selected.WorkflowID); e != nil {
		return e
	}
	if !verifiedProcedureSelectedLiveV1(m, time.Now().UTC()) {
		return workflow.ErrConflict
	}
	return tx.Rollback()
}

// AppendVerifiedProcedureAssistCreatedV1 is a dedicated existing-only
// original append-zero. The accepted source is checked in both immutable
// preflight and immediate write transactions. No generic Write/Run/Task
// authority is created from this receipt.
func AppendVerifiedProcedureAssistCreatedV1(ctx context.Context, path string, expected os.FileInfo, draft workflow.EventDraft, source VerifiedProcedureAcceptedSourceAnchorV1, definitionJSON, material []byte) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || draft.Type != workflow.EventRunCreated || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || draft.OccurredAt.After(time.Now().UTC()) {
		return zero, workflow.ErrConflict
	}
	event, e := workflow.NewEvent(draft, 1, workflow.GenesisHash)
	if e != nil || event.SchemaVersion != workflow.VerifiedProcedureAssistIntentEventSchemaV1 || workflow.ValidateVerifiedProcedureAssistDefinitionV1(event, definitionJSON) != nil || workflow.ValidateVerifiedProcedureAssistMaterialV1(event, material) != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	snap, e := workflow.Project([]workflow.Event{event})
	if e != nil || snap == nil || snap.VerifiedProcedureAssistIntent == nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	m := *snap.VerifiedProcedureAssistIntent
	if !verifiedProcedureSelectedLiveV1(m, time.Now().UTC()) {
		return zero, workflow.ErrConflict
	}
	if len(source.DefinitionJSON) == 0 || len(source.DefinitionJSON) > workflow.MaxDefinitionArtifactBytes {
		return zero, workflow.ErrConflict
	}
	source.DefinitionJSON = append([]byte(nil), source.DefinitionJSON...)
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil || !verifiedProcedureCreatedColdOriginV1(path, before, before) {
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
	e = verifyVerifiedProcedureCreationTxV1(ctx, pre, event, source, definitionJSON, material)
	e = errors.Join(e, pre.Rollback(), ro.Close())
	after, observeErr := observeColdWorkflowFilesV1(path)
	if e != nil || observeErr != nil || !before.same(after) || !verifiedProcedureCreatedColdOriginV1(path, before, after) || !verifiedProcedureSelectedLiveV1(m, time.Now().UTC()) || ctx.Err() != nil {
		return zero, errors.Join(workflow.ErrConflict, e, observeErr)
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
	hot, e := observeWindowCreatedWritePairV2(path, before)
	if e != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if e = verifyTaskParallelDecisionDeliveryDurabilityV1(ctx, tx); e != nil {
		return zero, e
	}
	if e = verifyVerifiedProcedureCreationTxV1(ctx, tx, event, source, definitionJSON, material); e != nil {
		return zero, e
	}
	preinsert, e := observeWindowCreatedWritePairV2(path, before)
	if e != nil || !sameWindowCreatedWritePairV2(hot, preinsert) || !verifiedProcedureSelectedLiveV1(m, time.Now().UTC()) || ctx.Err() != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if e != nil {
		return zero, e
	}
	if afterInsert, pinErr := observeWindowCreatedWritePairV2(path, before); pinErr != nil || !sameWindowCreatedWritePairV2(hot, afterInsert) || !verifiedProcedureSelectedLiveV1(m, time.Now().UTC()) || ctx.Err() != nil {
		return event, ErrVerifiedProcedureAssistCreatedUnconfirmedV1
	}
	if e = tx.Commit(); e != nil {
		return event, errors.Join(ErrVerifiedProcedureAssistCreatedUnconfirmedV1, e)
	}
	if e = db.Close(); e != nil {
		return event, errors.Join(ErrVerifiedProcedureAssistCreatedUnconfirmedV1, e)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !verifiedProcedureCreatedColdOriginV1(path, before, final) {
		return event, errors.Join(ErrVerifiedProcedureAssistCreatedUnconfirmedV1, e)
	}
	digest, e := workflow.VerifiedProcedureAssistWorkflowMarkerDigestV1(m)
	if e != nil {
		return event, errors.Join(ErrVerifiedProcedureAssistCreatedUnconfirmedV1, e)
	}
	selected := VerifiedProcedureSelectedCreatedAnchorV1{WorkflowID: event.WorkflowID, CreatedEventID: event.EventID, Head: ColdWorkflowHeadV1{Sequence: 1, EventHash: event.EventHash}, MarkerDigest: digest}
	if e = RequireColdSelectedVerifiedProcedureSourceV1(ctx, path, final.database, event.WorkspaceHash, source, selected, definitionJSON, material); e != nil {
		return event, errors.Join(ErrVerifiedProcedureAssistCreatedUnconfirmedV1, e)
	}
	return event, nil
}
