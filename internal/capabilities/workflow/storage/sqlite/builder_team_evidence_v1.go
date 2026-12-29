package sqlite

import (
	"context"
	"database/sql"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

// ReadBuilderParallelTeamClaimV1 projects only the selected historical claim.
// It does not scan other reservations or establish current ownership or execution authority.
// The caller pins the checkpointed database and its sidecars around this read.
func (c *BuilderJoinColdV1) ReadBuilderParallelTeamClaimV1(ctx context.Context, workspace, launch string) (workflow.BuilderAgentParallelRootsReservationV1, error) {
	var zero workflow.BuilderAgentParallelRootsReservationV1
	if ctx == nil || ctx.Err() != nil || c == nil || c.db == nil || !contract.ValidEvidenceDigest(workspace) || !workflow.DefinitionID(launch).Valid() {
		return zero, workflow.ErrConflict
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	r, err := loadBuilderAgentParallelRootsTxV1(ctx, tx, workflow.BuilderAgentParallelRootsIDV1(workspace, launch))
	if err != nil {
		return zero, err
	}
	if r.WorkspaceHash != workspace || r.Claim.LaunchID != launch || ctx.Err() != nil {
		return zero, ErrPersistedContent
	}
	if err = tx.Rollback(); err != nil {
		return zero, err
	}
	return r, nil
}
