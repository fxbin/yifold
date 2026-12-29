package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrGoalDAGClaimCreatedUnconfirmedV1 preserves a consumed append attempt.
// Recovery may only inspect the original Workflow identity; do not retry creation.
var ErrGoalDAGClaimCreatedUnconfirmedV1 = errors.New("goal DAG Workflow creation commit/readback unconfirmed; do not retry")

// Schema verification compares the existing schema2 objects (including absence
// of extra triggers/views/indexes) to the original migration layout; no DDL is executed.
func verifyGoalDAGWorkflowSchemaV1(ctx context.Context, tx *sql.Tx) error {
	if ctx == nil || ctx.Err() != nil {
		return workflow.ErrConflict
	}
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA main.user_version").Scan(&version); err != nil || version != definitionSchemaVersion {
		return errors.Join(ErrPersistedContent, err)
	}
	// Both existing migration functions are now in their schema2 verify-only branches.
	if err := migrateWorkflowEvents(ctx, tx, version); err != nil {
		return err
	}
	if err := migrateDefinitions(ctx, tx, version); err != nil {
		return err
	}
	type object struct {
		kind, table string
		sql         string
	}
	expected := map[string]object{
		"schema_migrations":                       {"table", "schema_migrations", `CREATE TABLE schema_migrations ( version INTEGER PRIMARY KEY, name TEXT NOT NULL, sha256 TEXT NOT NULL, applied_at TEXT NOT NULL )`},
		"workflow_events":                         {"table", "workflow_events", `CREATE TABLE workflow_events ( workflow_id TEXT NOT NULL, workspace_hash TEXT NOT NULL, seq INTEGER NOT NULL, event_id TEXT NOT NULL UNIQUE, schema_version INTEGER NOT NULL, occurred_at TEXT NOT NULL, event_type TEXT NOT NULL, payload_json BLOB NOT NULL, prev_hash TEXT NOT NULL, event_hash TEXT NOT NULL, PRIMARY KEY (workflow_id, seq) )`},
		"workflow_events_by_workspace":            {"index", "workflow_events", `CREATE INDEX workflow_events_by_workspace ON workflow_events(workspace_hash, workflow_id, seq)`},
		"workflow_definitions":                    {"table", "workflow_definitions", strings.TrimSuffix(strings.TrimSpace(definitionSchemaSQL), ";")},
		"sqlite_autoindex_workflow_events_1":      {"index", "workflow_events", ""},
		"sqlite_autoindex_workflow_events_2":      {"index", "workflow_events", ""},
		"sqlite_autoindex_workflow_definitions_1": {"index", "workflow_definitions", ""},
	}
	normalize := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	rows, err := tx.QueryContext(ctx, `SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY name LIMIT ?`, len(expected)+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name, table string
		var statement sql.NullString
		if err := rows.Scan(&kind, &name, &table, &statement); err != nil {
			return err
		}
		want, ok := expected[name]
		if !ok || kind != want.kind || table != want.table || statement.Valid != (want.sql != "") || normalize(statement.String) != normalize(want.sql) {
			return ErrPersistedContent
		}
		delete(expected, name)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(expected) != 0 {
		return ErrPersistedContent
	}
	return rows.Close()
}

func verifyGoalDAGCreationCandidateTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, snapshot *workflow.Snapshot, created workflow.RunCreatedPayload, definitionJSON []byte, mode goalDAGCreatedModeV2) error {
	if !goalDAGCreationModeCurrentV2(mode, *created.GoalDAGClaimIntent, event.OccurredAt) {
		return workflow.ErrConflict
	}
	if err := verifyGoalDAGWorkflowSchemaV1(ctx, tx); err != nil {
		return err
	}
	if err := verifyTaskParallelDefinitionRefV2(ctx, tx, snapshot.WorkspaceHash, *snapshot.Definition); err != nil {
		return err
	}
	// A dedicated DAG child is an original physically isolated scope. Saved
	// definitions are allowed, but *any* prior Workflow event in this existing
	// database (including another workspace namespace) makes the child unsafe
	// for initial creation. This check is repeated in the immediate write tx.
	var found int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events LIMIT 1`).Scan(&found); !errors.Is(err, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, err)
	}
	// Recheck exact created plan bytes in the write transaction. This does not verify live parent authority.
	if workflow.ValidateGoalDAGClaimDefinitionV1(event, definitionJSON) != nil {
		return workflow.ErrConflict
	}
	// The first Worker reservation is immutable metadata. Reject known pre-existing
	// special/legacy Run and creation IDs using the existing mixed-family exclusion checks.
	if mode == goalDAGCreatedWindowV2 {
		return verifyWindowCreatedCoordinateOwnersV2(ctx, tx, event, *created.GoalDAGClaimIntent, false)
	}
	owners, e := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, domain.RunID(created.GoalDAGClaimIntent.WorkerRunID), created.GoalDAGClaimIntent.WorkerCreationEventID, true)
	if e != nil || len(owners) != 0 {
		return errors.Join(workflow.ErrConflict, e)
	}
	return nil
}

// Recheck original directory and file identity under the write transaction;
// the intentional SQLite commit may change database metadata, not its origin.
func verifyGoalDAGWritePathV1(path string, before coldWorkflowFilesV1) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return errors.Join(workflow.ErrConflict, err)
	}
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dir.IsDir() || !os.SameFile(before.directory, dir) {
		return errors.Join(workflow.ErrConflict, err)
	}
	current, err := taskParallelDecisionDeliveryFileV1(path, before.database)
	if err != nil || current.Mode() != before.database.Mode() {
		return errors.Join(workflow.ErrConflict, err)
	}
	return nil
}

// AppendGoalDAGClaimCreatedV1 writes exactly one schema12 creation to the
// existing original workflow DB that contains no prior Workflow events.
// Saved plan definitions may already exist. expected is the caller's original physical
// DB pin under its locks. It never creates/migrates a database, attaches a Task,
// starts a Run or accepts a historical marker as live authority.
func AppendGoalDAGClaimCreatedV1(ctx context.Context, path string, expected os.FileInfo, draft workflow.EventDraft, definitionJSON []byte) (workflow.Event, error) {
	return appendGoalDAGClaimCreatedV1(ctx, path, expected, draft, definitionJSON, goalDAGCreatedLegacyV2, nil)
}

// AppendGoalDAGNativeSelectedClaimCreatedV1 is only the factual scoped-only
// native selected creation CAS. The caller must independently prove live
// original parent/whole-cohort preparation and hold original child locks.
// No Run, first bind, recovery or permission is granted by this receipt.
func AppendGoalDAGNativeSelectedClaimCreatedV1(ctx context.Context, path string, expected os.FileInfo, draft workflow.EventDraft, definitionJSON []byte) (workflow.Event, error) {
	return appendGoalDAGClaimCreatedV1(ctx, path, expected, draft, definitionJSON, goalDAGCreatedStaticV2, nil)
}

func appendGoalDAGClaimCreatedV1(ctx context.Context, path string, expected os.FileInfo, draft workflow.EventDraft, definitionJSON []byte, mode goalDAGCreatedModeV2, afterClose func(workflow.Event) error) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || draft.Type != workflow.EventRunCreated || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) {
		return zero, workflow.ErrConflict
	}
	event, err := workflow.NewEvent(draft, 1, workflow.GenesisHash)
	if err != nil || event.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || workflow.ValidateGoalDAGClaimDefinitionV1(event, definitionJSON) != nil {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	snapshot, err := workflow.Project([]workflow.Event{event})
	if err != nil || snapshot.GoalDAGClaimIntent == nil || snapshot.LastSeq != 1 || snapshot.Definition == nil {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	var created workflow.RunCreatedPayload
	if json.Unmarshal(event.Payload, &created) != nil || created.GoalDAGClaimIntent == nil || !goalDAGCreationModeCurrentV2(mode, *created.GoalDAGClaimIntent, event.OccurredAt) {
		return zero, workflow.ErrConflict
	}
	before, err := observeColdWorkflowFilesV1(path)
	if err != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	if mode == goalDAGCreatedWindowV2 && !windowCreatedPrivateIdentityV2(before.database, before.directory) {
		return zero, workflow.ErrConflict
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
	err = verifyGoalDAGCreationCandidateTxV1(ctx, pre, event, snapshot, created, definitionJSON, mode)
	err = errors.Join(err, pre.Rollback(), ro.Close())
	after, obsErr := observeColdWorkflowFilesV1(path)
	if err != nil || obsErr != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, err, obsErr)
	}
	if mode == goalDAGCreatedWindowV2 {
		fresh, e := observeColdWorkflowFilesV1(path)
		if e != nil || !before.same(fresh) || !windowCreatedPrivateIdentityV2(fresh.database, fresh.directory) || fresh.wal != nil || fresh.shm != nil {
			return zero, errors.Join(workflow.ErrConflict, e)
		}
	}
	// Use the original WAL database in rw (not rwc) and FULL synchronization;
	// no schema/DDL migration path, only exact append-zero within one write transaction.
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
	var transactionPair coldWorkflowFilesV1
	if mode == goalDAGCreatedWindowV2 {
		transactionPair, err = observeWindowCreatedWritePairV2(path, before)
		if err != nil {
			return zero, err
		}
	}
	if err = verifyGoalDAGCreationCandidateTxV1(ctx, tx, event, snapshot, created, definitionJSON, mode); err != nil {
		return zero, err
	}
	if mode == goalDAGCreatedWindowV2 {
		current, e := observeWindowCreatedWritePairV2(path, before)
		if e != nil || !sameWindowCreatedWritePairV2(transactionPair, current) {
			return zero, errors.Join(workflow.ErrConflict, e)
		}
	}
	if !goalDAGCreationModeCurrentV2(mode, *created.GoalDAGClaimIntent, event.OccurredAt) {
		return zero, workflow.ErrConflict
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return zero, err
	}
	if err = verifyGoalDAGWritePathV1(path, before); err != nil {
		return zero, err
	}
	if !goalDAGCreationModeCurrentV2(mode, *created.GoalDAGClaimIntent, event.OccurredAt) {
		return zero, workflow.ErrConflict
	}
	if mode == goalDAGCreatedWindowV2 {
		current, e := observeWindowCreatedWritePairV2(path, before)
		if e != nil || !sameWindowCreatedWritePairV2(transactionPair, current) {
			return zero, errors.Join(workflow.ErrConflict, e)
		}
	}
	if mode == goalDAGCreatedWindowV2 && (ctx.Err() != nil || !goalDAGCreationModeCurrentV2(mode, *created.GoalDAGClaimIntent, event.OccurredAt)) {
		return zero, errors.Join(workflow.ErrConflict, ctx.Err())
	}
	if err = tx.Commit(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimCreatedUnconfirmedV1, err)
	}
	if err = db.Close(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimCreatedUnconfirmedV1, err)
	}
	closed = true
	if afterClose != nil {
		if e := afterClose(event); e != nil {
			return event, errors.Join(ErrGoalDAGClaimCreatedUnconfirmedV1, e)
		}
	}
	if !goalDAGCreationModeCurrentV2(mode, *created.GoalDAGClaimIntent, event.OccurredAt) {
		return event, ErrGoalDAGClaimCreatedUnconfirmedV1
	}
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return event, errors.Join(ErrGoalDAGClaimCreatedUnconfirmedV1, e)
	}
	if mode == goalDAGCreatedWindowV2 && !sameWindowCreatedColdOriginV2(before, final) {
		return event, ErrGoalDAGClaimCreatedUnconfirmedV1
	}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: event.EventHash})
	if e != nil || len(readback.Events) != 1 || readback.Events[0].EventID != event.EventID || readback.Snapshot.GoalDAGClaimIntent == nil || *readback.Snapshot.GoalDAGClaimIntent != *created.GoalDAGClaimIntent {
		return event, errors.Join(ErrGoalDAGClaimCreatedUnconfirmedV1, e)
	}
	if mode == goalDAGCreatedWindowV2 {
		if e = RequireColdGoalDAGNativeWindowCreatedReservationV2(ctx, path, final.database, event, definitionJSON); e != nil {
			return event, errors.Join(ErrGoalDAGClaimCreatedUnconfirmedV1, e)
		}
		checked, x := observeColdWorkflowFilesV1(path)
		if x != nil || !sameWindowCreatedColdOriginV2(before, checked) || !final.same(checked) || !goalDAGCreationModeCurrentV2(mode, *created.GoalDAGClaimIntent, event.OccurredAt) {
			return event, errors.Join(ErrGoalDAGClaimCreatedUnconfirmedV1, x)
		}
	}
	return event, nil
}

// In a child scope with a schema12 reservation, ordinary StepStarted cannot
// borrow its pinned first Worker Run or creation identity. Corrupt marker
// identity makes even a negative check unavailable. No dedicated dispatch is
// supplied by this creation-only foundation.
func rejectGoalDAGClaimReservationCollisionV1(ctx context.Context, tx *sql.Tx, event workflow.Event) error {
	if event.Type != workflow.EventStepStarted {
		return nil
	}
	var started workflow.StepStartedPayload
	if err := json.Unmarshal(event.Payload, &started); err != nil {
		return err
	}
	if started.RunID == "" && started.CreationEventID == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash=? AND (schema_version=? OR substr(workflow_id,1,?)=?) LIMIT 2`, event.WorkspaceHash, workflow.GoalDAGClaimIntentEventSchemaV1, len(workflow.GoalDAGClaimWorkflowIDPrefixV1), workflow.GoalDAGClaimWorkflowIDPrefixV1)
	if err != nil {
		return err
	}
	ids := []workflow.ID{}
	for rows.Next() {
		var id workflow.ID
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if len(ids) != 1 {
		return workflow.ErrConflict
	}
	first, err := tx.QueryContext(ctx, loadWorkflowEventsSQL+" LIMIT 2", ids[0])
	if err != nil {
		return err
	}
	var events []workflow.Event
	for first.Next() {
		e, err := scanWorkflowEvent(first)
		if err != nil {
			_ = first.Close()
			return err
		}
		events = append(events, e)
	}
	if err := errors.Join(first.Err(), first.Close()); err != nil {
		return err
	}
	if len(events) != 1 || events[0].SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || events[0].WorkspaceHash != event.WorkspaceHash {
		return workflow.ErrConflict
	}
	snap, err := workflow.Project(events)
	if err != nil || snap.GoalDAGClaimIntent == nil {
		return errors.Join(workflow.ErrConflict, err)
	}
	m := snap.GoalDAGClaimIntent
	if started.RunID == m.WorkerRunID || started.CreationEventID == m.WorkerCreationEventID || (m.SelectedMode == workflow.GoalDAGNativeWindowScopedModeV2 && (started.RunID == m.ReviewerRunID || started.CreationEventID == m.ReviewerCreationEventID)) {
		return workflow.ErrConflict
	}
	return nil
}
