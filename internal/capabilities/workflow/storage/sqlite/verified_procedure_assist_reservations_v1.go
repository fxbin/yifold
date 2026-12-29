package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

// Inspect decoded top-level member names, never a text search of user data.
// SQLite lower is ASCII only; Unicode simple-fold long-s additionally aliases
// the s in this fixed marker name. A hidden alias/null/later-row marker must
// not silently become unreserved schema1 data.
const verifiedProcedureAssistMarkerPredicateV1 = `CASE WHEN json_valid(CAST(payload_json AS TEXT)) THEN EXISTS(SELECT 1 FROM json_each(CAST(payload_json AS TEXT)) AS assist_fields WHERE replace(lower(CAST(assist_fields.key AS TEXT)), 'ſ','s')='verified_procedure_assist_intent_v1') ELSE 0 END`

// A schema13 reservation is a real original creation row, not a hypothetical
// future Run, consent or ownership to dispatch. Other ordinary assisted
// selections may coexist only as independently valid distinct chains.
func validateVerifiedProcedureAssistOwnerMarkerV1(ctx context.Context, tx *sql.Tx, events []workflow.Event, id workflow.ID, workspace string) (workflow.VerifiedProcedureAssistIntentV1, error) {
	var zero workflow.VerifiedProcedureAssistIntentV1
	if len(events) != 1 || events[0].SchemaVersion != workflow.VerifiedProcedureAssistIntentEventSchemaV1 || events[0].WorkflowID != id || events[0].WorkspaceHash != workspace {
		return zero, fmt.Errorf("%w: damaged verified procedure assist reservation chain", ErrPersistedContent)
	}
	snap, e := workflow.Project(events)
	if e != nil || snap == nil || snap.LastSeq != 1 || snap.Definition == nil || snap.VerifiedProcedureAssistIntent == nil {
		return zero, fmt.Errorf("%w: invalid verified procedure assist reservation", ErrPersistedContent)
	}
	if e = verifyTaskParallelDefinitionRefV2(ctx, tx, workspace, *snap.Definition); e != nil {
		return zero, e
	}
	return *snap.VerifiedProcedureAssistIntent, nil
}
