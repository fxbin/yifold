// [INPUT]: Exact schema10 reviewed pair and existing workflow SQLite event store.
// [OUTPUT]: Atomic both-identities reservation and independent cold receipt; no execution.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

var ErrBuilderAgentParallelRootsUnconfirmedV1 = errors.New("builder parallel root claim commit or cold readback unconfirmed; do not retry")

type BuilderAgentParallelRootsReceiptV1 struct {
	Attempted workflow.Event
	Confirmed bool
}

// A validated root claim preallocates either two (manual) or three (auto)
// identities. A later auto Join consumes its own existing third reservation.
func builderParallelReservedIdentitiesV1(c workflow.BuilderAgentParallelRootsClaimV1, join *workflow.BuilderAgentParallelJoinClaimV1) []workflow.BuilderAgentParallelRootClaimV1 {
	ids := make([]workflow.BuilderAgentParallelRootClaimV1, 0, 3)
	ids = append(ids, c.Claims[:]...)
	if c.AutoJoin != nil {
		ids = append(ids, c.AutoJoin.Join)
	} else if join != nil {
		ids = append(ids, join.Claims[0])
	}
	return ids
}

func loadBuilderAgentParallelRootsTxV1(ctx context.Context, tx *sql.Tx, id workflow.ID) (workflow.BuilderAgentParallelRootsReservationV1, error) {
	var out workflow.BuilderAgentParallelRootsReservationV1
	rows, err := tx.QueryContext(ctx, `SELECT schema_version,event_id,workflow_id,workspace_hash,seq,occurred_at,event_type,
CASE WHEN typeof(payload_json) = 'blob' AND length(payload_json) <= ? THEN payload_json ELSE NULL END,prev_hash,event_hash
FROM workflow_events WHERE workflow_id=? ORDER BY seq LIMIT 4`, workflow.BuilderAgentParallelRootsMaxPayloadV1, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var events []workflow.Event
	for rows.Next() {
		e, err := scanWorkflowEvent(rows)
		if err != nil {
			return out, err
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(events) == 0 {
		return out, sql.ErrNoRows
	}
	out, err = workflow.ProjectBuilderAgentParallelRootsV1(events)
	if err != nil || out.WorkflowID != id {
		return workflow.BuilderAgentParallelRootsReservationV1{}, fmt.Errorf("%w: invalid parallel Builder reservation", ErrPersistedContent)
	}
	return out, nil
}

func (store *Store) ReadBuilderAgentParallelRootsV1(ctx context.Context, workspace, launchID string) (workflow.BuilderAgentParallelRootsReservationV1, error) {
	var out workflow.BuilderAgentParallelRootsReservationV1
	if !contract.ValidEvidenceDigest(workspace) || !workflow.DefinitionID(launchID).Valid() {
		return out, workflow.ErrConflict
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return out, err
	}
	defer cold.Close()
	defer tx.Rollback()
	return readBuilderAgentParallelRootsInTxV1(ctx, tx, workspace, launchID)
}

func readBuilderAgentParallelRootsInTxV1(ctx context.Context, tx *sql.Tx, workspace, launchID string) (workflow.BuilderAgentParallelRootsReservationV1, error) {
	var out workflow.BuilderAgentParallelRootsReservationV1
	if !contract.ValidEvidenceDigest(workspace) || !workflow.DefinitionID(launchID).Valid() {
		return out, workflow.ErrConflict
	}
	id := workflow.BuilderAgentParallelRootsIDV1(workspace, launchID)
	out, err := loadBuilderAgentParallelRootsTxV1(ctx, tx, id)
	if err != nil {
		return out, err
	}
	if out.WorkspaceHash != workspace || out.Claim.LaunchID != launchID {
		return workflow.BuilderAgentParallelRootsReservationV1{}, ErrPersistedContent
	}
	runs, creations, err := taskParallelReservationsTxV2(ctx, tx, workspace)
	if err != nil {
		return workflow.BuilderAgentParallelRootsReservationV1{}, err
	}
	for _, root := range builderParallelReservedIdentitiesV1(out.Claim, out.Join) {
		if !runs[root.RunID] || !creations[root.CreationEventID] {
			return workflow.BuilderAgentParallelRootsReservationV1{}, ErrPersistedContent
		}
	}
	return out, nil
}

// ClaimBuilderAgentParallelRootsV1 publishes the single original claim event,
// not an execution permit. The caller must have checked the actual saved
// draft/admission and local physical scope under original workspace lock.
func (store *Store) ClaimBuilderAgentParallelRootsV1(ctx context.Context, workspace string, c workflow.BuilderAgentParallelRootsClaimV1, expectedReview string) (out BuilderAgentParallelRootsReceiptV1, err error) {
	if store == nil || store.readOnly || expectedReview == "" || expectedReview != c.ReviewDigest {
		return out, workflow.ErrConflict
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	event, err := workflow.NewBuilderAgentParallelRootsEventV1(workspace, c, time.Now().UTC())
	if err != nil {
		return out, err
	}
	// Same primary identity as the existing serial Builder launch: any
	// previous event under this launch prevents a new reservation.
	var occupied int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workflow_id=? LIMIT 1`, event.WorkflowID).Scan(&occupied)
	if err == nil {
		return out, workflow.ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	// The shared strict reservation scan includes all supported modes and
	// checks legacy overlap. Explicitly compare the new two IDs as well.
	runs, creations, err := taskParallelReservationsTxV2(ctx, tx, workspace)
	if err != nil {
		return out, err
	}
	newRuns := map[domain.RunID]bool{}
	newCreations := map[string]bool{}
	for _, root := range builderParallelReservedIdentitiesV1(c, nil) {
		if runs[root.RunID] || creations[root.CreationEventID] {
			return out, workflow.ErrConflict
		}
		newRuns[root.RunID] = true
		newCreations[root.CreationEventID] = true
	}
	if err = verifyLegacyReservationOverlapV2(ctx, tx, workspace, newRuns, newCreations); err != nil {
		return out, err
	}
	// Revalidate the absolute review window after potentially slow scans;
	// the event time must reflect the actual last pre-publication sample.
	now := time.Now().UTC()
	if now.Before(event.OccurredAt) {
		return out, workflow.ErrConflict
	}
	event, err = workflow.NewBuilderAgentParallelRootsEventV1(workspace, c, now)
	if err != nil {
		return out, err
	}
	out.Attempted = event
	_, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash)
VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.UTC().Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return out, errors.Join(ErrBuilderAgentParallelRootsUnconfirmedV1, err)
	}
	if err = tx.Commit(); err != nil {
		return out, errors.Join(ErrBuilderAgentParallelRootsUnconfirmedV1, err)
	}
	coldctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	cold, err := store.ReadBuilderAgentParallelRootsV1(coldctx, workspace, c.LaunchID)
	if err != nil || !equalTaskParallelEventV2(cold.Event, event) {
		return out, errors.Join(ErrBuilderAgentParallelRootsUnconfirmedV1, err)
	}
	out.Confirmed = true
	return out, nil
}

// scanBuilderAgentParallelRootsReservationsV1 is used by every old and new
// negative reservation lookup. Any damaged pair in scope denies the query.
func scanBuilderAgentParallelRootsReservationsV1(events []workflow.Event, id workflow.ID, workspace string, runs map[domain.RunID]bool, creations map[string]bool) error {
	r, err := workflow.ProjectBuilderAgentParallelRootsV1(events)
	if err != nil || r.WorkflowID != id || r.WorkspaceHash != workspace {
		return fmt.Errorf("%w: damaged builder parallel reservation", ErrPersistedContent)
	}
	for _, root := range builderParallelReservedIdentitiesV1(r.Claim, r.Join) {
		if runs[root.RunID] || creations[root.CreationEventID] {
			return fmt.Errorf("%w: duplicate builder parallel reservation", ErrPersistedContent)
		}
		runs[root.RunID] = true
		creations[root.CreationEventID] = true
	}
	return nil
}
