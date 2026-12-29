// Parent history upgrade fence. Absence of a new marker alone never proves
// old clients did not prepare/execute an ambiguously attributed Goal task.
package app

import (
	"context"
	"errors"
	"os"

	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
)

func requireGoalDAGParentHistoryClearV1(ctx context.Context, parent goalDAGObservedScopeV1, plan GoalDAGPlanV1) error {
	if ctx == nil || ctx.Err() != nil || parent.physical != plan.ParentScopeDigest || len(parent.databaseFiles) != 1 {
		return ErrTaskConflict
	}
	if e := parent.recheck(); e != nil {
		return e
	}
	if e := tasksqlite.RequireColdGoalDAGParentTaskHistoryClearV1(ctx, parent.scope.databasePath(parent.hash), parent.databaseFiles[0], parent.hash, plan.GoalID, plan.GoalRevision, plan.ParentTaskDigest); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	path := workflowDBPath(parent.scope.StateDir, parent.hash)
	info, e := os.Lstat(path)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = workflowsqlite.RequireColdGoalDAGParentWorkflowHistoryClearV1(ctx, path, info, parent.hash); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	return parent.recheck()
}

// Parent lock is held for grant/claim writes. During live child preparation it
// is a cold observation only (no parent lock reacquire under child lock); any
// later cross-version drift leaves the already consumed claim on HOLD.
func requireGoalDAGParentModeClearV1(ctx context.Context, parent goalDAGObservedScopeV1, plan GoalDAGPlanV1, base *os.Root) error {
	if e := requireGoalDAGLegacyModeAbsentV1(base, plan.GoalID, plan.GoalRevision); e != nil {
		return e
	}
	if e := requireGoalDAGParentHistoryClearV1(ctx, parent, plan); e != nil {
		return e
	}
	_, control, physical, e := goalContinuationScopeV1(parent.scope)
	if e != nil || physical != parent.physical {
		return errors.Join(ErrTaskConflict, e)
	}
	original, e := base.Stat(".")
	if e != nil {
		return e
	}
	now, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer now.Close()
	fresh, e := now.Stat(".")
	if e != nil || !os.SameFile(original, fresh) {
		return errors.Join(ErrTaskConflict, e)
	}
	return requireGoalDAGLegacyModeAbsentV1(now, plan.GoalID, plan.GoalRevision)
}
func requireGoalDAGCurrentParentModeClearV1(ctx context.Context, parent goalDAGObservedScopeV1, plan GoalDAGPlanV1) error {
	_, control, physical, e := goalContinuationScopeV1(parent.scope)
	if e != nil || physical != parent.physical {
		return errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer base.Close()
	return requireGoalDAGParentModeClearV1(ctx, parent, plan, base)
}
