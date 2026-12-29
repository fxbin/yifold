package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

type goalDAGCreatedModeV2 uint8

const (
	goalDAGCreatedLegacyV2 goalDAGCreatedModeV2 = iota + 1
	goalDAGCreatedStaticV2
	goalDAGCreatedWindowV2
)

func goalDAGCreationModeCurrentV2(mode goalDAGCreatedModeV2, marker workflow.GoalDAGClaimIntentV1, at time.Time) bool {
	switch mode {
	case goalDAGCreatedLegacyV2:
		return !marker.HasNativeSelectedClaimV1()
	case goalDAGCreatedStaticV2:
		return marker.HasNativeSelectedClaimV1() && marker.SelectedMode == workflow.GoalDAGNativeScopedOnlyModeV1
	case goalDAGCreatedWindowV2:
		bound, be := time.Parse(time.RFC3339Nano, marker.ObservedParentUpdatedAt)
		prepared, pe := time.Parse(time.RFC3339Nano, marker.PreparedAt)
		expiry, ee := time.Parse(time.RFC3339Nano, marker.ExpiresAt)
		now := time.Now().UTC()
		return marker.SelectedMode == workflow.GoalDAGNativeWindowScopedModeV2 && marker.BindingMode == workflow.GoalDAGNativeWindowBindingModeV2 && be == nil && pe == nil && ee == nil && !at.Before(prepared) && !now.Before(at) && now.Before(expiry) && now.Sub(bound) <= 5*time.Minute
	default:
		return false
	}
}

// AppendGoalDAGNativeWindowClaimCreatedV2 records exactly one original Window
// reserved factual Workflow creation. It does not authenticate the supplied
// parent/Task/ledger facts or hold the original owner leases. The caller must
// separately establish all of them and retain those leases. No first Worker
// binding, permission, dispatch or historical recovery follows from this call.
func AppendGoalDAGNativeWindowClaimCreatedV2(ctx context.Context, path string, expected os.FileInfo, draft workflow.EventDraft, definitionJSON []byte) (workflow.Event, error) {
	return appendGoalDAGClaimCreatedV1(ctx, path, expected, draft, definitionJSON, goalDAGCreatedWindowV2, nil)
}

func verifyWindowCreatedCoordinateOwnersV2(ctx context.Context, tx *sql.Tx, event workflow.Event, marker workflow.GoalDAGClaimIntentV1, present bool) error {
	for _, c := range []struct {
		run      domain.RunID
		creation string
	}{
		{run: domain.RunID(marker.WorkerRunID)}, {creation: marker.WorkerCreationEventID},
		{run: domain.RunID(marker.ReviewerRunID)}, {creation: marker.ReviewerCreationEventID},
	} {
		ids, err := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, c.run, c.creation, true)
		if err != nil || (!present && len(ids) != 0) || (present && (len(ids) != 1 || ids[0] != event.WorkflowID)) {
			return errors.Join(workflow.ErrConflict, err)
		}
	}
	return nil
}

// RequireColdGoalDAGNativeWindowCreatedReservationV2 independently observes
// the exact current original Created event and four uniquely reserved role
// coordinates in the sole existing child DB. This read proof is not an owner
// or a permission, and deliberately refuses all subsequent Workflow heads.
func RequireColdGoalDAGNativeWindowCreatedReservationV2(ctx context.Context, path string, expected os.FileInfo, event workflow.Event, definitionJSON []byte) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || event.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || event.Seq != 1 || workflow.ValidateGoalDAGClaimDefinitionV1(event, definitionJSON) != nil {
		return workflow.ErrConflict
	}
	projected, e := workflow.Project([]workflow.Event{event})
	if e != nil || projected.GoalDAGClaimIntent == nil || !goalDAGCreationModeCurrentV2(goalDAGCreatedWindowV2, *projected.GoalDAGClaimIntent, event.OccurredAt) {
		return errors.Join(workflow.ErrConflict, e)
	}
	marker := *projected.GoalDAGClaimIntent
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil || !windowCreatedPrivateIdentityV2(before.database, before.directory) {
		return errors.Join(workflow.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, obs := observeColdWorkflowFilesV1(path)
		if closeErr != nil || obs != nil || !before.same(after) || !sameWindowCreatedColdOriginV2(before, after) || ctx.Err() != nil || !goalDAGCreationModeCurrentV2(goalDAGCreatedWindowV2, marker, event.OccurredAt) {
			err = errors.Join(err, workflow.ErrConflict, closeErr, obs, ctx.Err())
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
	if e = requireNativeSelectedWorkflowHistoryCountV1(ctx, tx, 1); e != nil {
		return e
	}
	events, e := loadTaskParallelEventsV2(ctx, tx, event.WorkflowID)
	if e != nil || len(events) != 1 || !reflect.DeepEqual(events[0], event) {
		return errors.Join(workflow.ErrConflict, e)
	}
	m, e := validateGoalDAGOwnerMarkerV1(ctx, tx, events, event.WorkflowID, event.WorkspaceHash)
	if e != nil || m != marker || !goalDAGCreationModeCurrentV2(goalDAGCreatedWindowV2, m, event.OccurredAt) {
		return errors.Join(workflow.ErrConflict, e)
	}
	return verifyWindowCreatedCoordinateOwnersV2(ctx, tx, event, m, true)
}

// No live transaction can be mistaken for an immutable cold observation.
// SQLite creates its own WAL/SHM when opening this existing-only write; pin
// those regular private objects without reading or deleting either sidecar.
func observeWindowCreatedWritePairV2(path string, original coldWorkflowFilesV1) (coldWorkflowFilesV1, error) {
	var zero coldWorkflowFilesV1
	if e := verifyGoalDAGWritePathV1(path, original); e != nil {
		return zero, e
	}
	db, e := os.Lstat(path)
	if e != nil {
		return zero, e
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil {
		return zero, e
	}
	if !sameWindowCreatedObjectV2(original.database, db) || !sameWindowCreatedObjectV2(original.directory, dir) || !windowCreatedPrivateIdentityV2(db, dir) {
		return zero, workflow.ErrConflict
	}
	if _, e = os.Lstat(path + "-journal"); !os.IsNotExist(e) {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	wal, e := os.Lstat(path + "-wal")
	if e != nil {
		return zero, e
	}
	shm, e := os.Lstat(path + "-shm")
	if e != nil {
		return zero, e
	}
	if !windowCreatedPrivateIdentityV2(wal, dir) || !windowCreatedPrivateIdentityV2(shm, dir) || os.SameFile(wal, shm) || os.SameFile(wal, db) || os.SameFile(shm, db) {
		return zero, workflow.ErrConflict
	}
	return coldWorkflowFilesV1{database: db, directory: dir, wal: wal, shm: shm}, nil
}
func sameWindowCreatedObjectV2(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode()
}
func sameWindowCreatedWritePairV2(a, b coldWorkflowFilesV1) bool {
	return sameWindowCreatedObjectV2(a.database, b.database) && sameWindowCreatedObjectV2(a.directory, b.directory) && sameWindowCreatedObjectV2(a.wal, b.wal) && sameWindowCreatedObjectV2(a.shm, b.shm)
}
func sameWindowCreatedColdOriginV2(a, b coldWorkflowFilesV1) bool {
	return sameWindowCreatedObjectV2(a.database, b.database) && sameWindowCreatedObjectV2(a.directory, b.directory) && windowCreatedPrivateIdentityV2(b.database, b.directory) && b.wal == nil && b.shm == nil
}
