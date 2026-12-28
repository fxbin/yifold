// [INPUT]: Original schema10 launch chain, exact user-reviewed next claim/head.
// [OUTPUT]: At most one durable join reservation and one human decision (not Run settlement).
package sqlite

import (
	"context"
	"errors"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

var ErrBuilderAgentParallelFollowupUnconfirmedV1 = errors.New("builder parallel follow-up commit or cold readback unconfirmed; do not retry")

func (store *Store) ClaimBuilderAgentParallelJoinV1(ctx context.Context, workspace, launch string, c workflow.BuilderAgentParallelJoinClaimV1, expected string) (BuilderAgentParallelRootsReceiptV1, error) {
	if expected == "" || c.ReviewDigest != expected {
		return BuilderAgentParallelRootsReceiptV1{}, workflow.ErrConflict
	}
	claim := c.Claims[0]
	return store.appendBuilderAgentParallelFollowupV1(ctx, workspace, launch, 2, claim.RunID, claim.CreationEventID, func(r workflow.BuilderAgentParallelRootsReservationV1, at time.Time) (workflow.Event, error) {
		return workflow.NewBuilderAgentParallelJoinEventV1(r, c, at)
	})
}
func (store *Store) DecideBuilderAgentParallelHumanV1(ctx context.Context, workspace, launch string, c workflow.BuilderAgentParallelHumanDecisionV1, expected string) (BuilderAgentParallelRootsReceiptV1, error) {
	if expected == "" || c.ReviewDigest != expected {
		return BuilderAgentParallelRootsReceiptV1{}, workflow.ErrConflict
	}
	return store.appendBuilderAgentParallelFollowupV1(ctx, workspace, launch, 3, "", "", func(r workflow.BuilderAgentParallelRootsReservationV1, at time.Time) (workflow.Event, error) {
		return workflow.NewBuilderAgentParallelHumanEventV1(r, c, at)
	})
}

func (store *Store) appendBuilderAgentParallelFollowupV1(ctx context.Context, workspace, launch string, seq uint64, run domain.RunID, creation string, build func(workflow.BuilderAgentParallelRootsReservationV1, time.Time) (workflow.Event, error)) (out BuilderAgentParallelRootsReceiptV1, err error) {
	if store == nil || store.readOnly || !contract.ValidEvidenceDigest(workspace) || !workflow.DefinitionID(launch).Valid() {
		return out, workflow.ErrConflict
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	r, err := loadBuilderAgentParallelRootsTxV1(ctx, tx, workflow.BuilderAgentParallelRootsIDV1(workspace, launch))
	if err != nil || r.WorkspaceHash != workspace || r.Claim.LaunchID != launch {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	event, err := build(r, time.Now().UTC())
	if err != nil || event.Seq != seq {
		return out, workflow.ErrConflict
	}
	runs, creations, err := taskParallelReservationsTxV2(ctx, tx, workspace)
	if err != nil {
		return out, err
	}
	if seq == 2 {
		if run == "" || creation == "" {
			return out, workflow.ErrConflict
		}
		if r.Claim.AutoJoin != nil {
			// The full authoritative scanner checked uniqueness and legacy overlap
			// across all chains. Do not insert/count this already reserved identity.
			own := r.Claim.AutoJoin.Join
			if run != own.RunID || creation != own.CreationEventID || !runs[run] || !creations[creation] {
				return out, workflow.ErrConflict
			}
		} else {
			if runs[run] || creations[creation] {
				return out, workflow.ErrConflict
			}
			if err = verifyLegacyReservationOverlapV2(ctx, tx, workspace, map[domain.RunID]bool{run: true}, map[string]bool{creation: true}); err != nil {
				return out, err
			}
		}
	} else if seq != 3 || run != "" || creation != "" {
		return out, workflow.ErrConflict
	}
	now := time.Now().UTC()
	if now.Before(event.OccurredAt) {
		return out, workflow.ErrConflict
	}
	event, err = build(r, now)
	if err != nil || event.Seq != seq {
		return out, workflow.ErrConflict
	}
	out.Attempted = event
	_, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.UTC().Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return out, errors.Join(ErrBuilderAgentParallelFollowupUnconfirmedV1, err)
	}
	if err = tx.Commit(); err != nil {
		return out, errors.Join(ErrBuilderAgentParallelFollowupUnconfirmedV1, err)
	}
	coldctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	cold, err := store.ReadBuilderAgentParallelRootsV1(coldctx, workspace, launch)
	if err != nil {
		return out, errors.Join(ErrBuilderAgentParallelFollowupUnconfirmedV1, err)
	}
	exact := cold.JoinEvent
	if seq == 3 {
		exact = cold.DecisionEvent
	}
	if exact == nil || !equalTaskParallelEventV2(*exact, event) {
		return out, ErrBuilderAgentParallelFollowupUnconfirmedV1
	}
	out.Confirmed = true
	return out, nil
}
