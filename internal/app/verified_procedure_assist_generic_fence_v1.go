package app

import (
	"context"

	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
)

// Only a recognized, exact cold schema11 row owns this early denial. The
// existing legacy readers remain responsible for ordinary/hot/missing/corrupt
// rows. This check creates neither directories nor SQLite sidecars, and never
// interprets cold failure as a selection or execution permission.
func rejectGenericVerifiedProcedureAssistTaskV1(ctx context.Context, scope TaskScope, hash string, id TaskID) error {
	current, _, err := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), id)
	if err == nil && current.HasVerifiedProcedureAssistV1() {
		return ErrTaskTransition
	}
	return nil
}
