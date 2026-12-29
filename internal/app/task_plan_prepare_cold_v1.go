//go:build darwin || linux

package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type coldPrepareWorkflowPinsV1 struct{ db, dir, wal, shm os.FileInfo }

func observeColdPrepareWorkflowV1(path string) (coldPrepareWorkflowPinsV1, error) {
	var zero coldPrepareWorkflowPinsV1
	fail := func() (coldPrepareWorkflowPinsV1, error) { return zero, ErrTaskConflict }
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fail()
	}
	r, e := filepath.EvalSymlinks(path)
	if e != nil || r != path {
		return fail()
	}
	object := func(path string) (os.FileInfo, error) {
		i, e := os.Lstat(path)
		if e != nil {
			return nil, e
		}
		st, ok := i.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || !i.Mode().IsRegular() || i.Mode().Perm()&0022 != 0 {
			return nil, ErrTaskConflict
		}
		return i, nil
	}
	db, e := object(path)
	if e != nil || db.Size() == 0 {
		return fail()
	}
	dir, e := projectVerificationPairPrivateDir(filepath.Dir(path))
	if e != nil {
		return fail()
	}
	if _, e = os.Lstat(path + "-journal"); !os.IsNotExist(e) {
		return fail()
	}
	side := func(s string) (os.FileInfo, error) {
		i, e := object(path + s)
		if os.IsNotExist(e) {
			return nil, nil
		}
		return i, e
	}
	wal, e := side("-wal")
	if e != nil || (wal != nil && wal.Size() != 0) {
		return fail()
	}
	shm, e := side("-shm")
	if e != nil || ((wal == nil) != (shm == nil)) || (shm != nil && shm.Size() != 32768) {
		return fail()
	}
	if wal != nil && (os.SameFile(db, wal) || os.SameFile(db, shm) || os.SameFile(wal, shm)) {
		return fail()
	}
	return coldPrepareWorkflowPinsV1{db, dir, wal, shm}, nil
}
func (p coldPrepareWorkflowPinsV1) unchanged(path string) bool {
	cur, e := observeColdPrepareWorkflowV1(path)
	if e != nil {
		return false
	}
	same := func(a, b os.FileInfo) bool {
		if a == nil || b == nil {
			return a == nil && b == nil
		}
		return sameExperienceFileV1(a, b)
	}
	// The existing native Task CAS may create/remove a rollback journal in
	// the shared directory; pin its identity and mode, not its mtime.
	return same(p.db, cur.db) && os.SameFile(p.dir, cur.dir) && p.dir.Mode() == cur.dir.Mode() && same(p.wal, cur.wal) && same(p.shm, cur.shm)
}

// Private explicitly selected cold preparation of an existing ordinary Task.
// The public ordinary/live preparation path, generic reads and B126 remain
// unchanged. No new Workflow, model or sidecar normalization.
func (service Service) prepareReviewedTaskWorkflowColdV1(ctx context.Context, input TaskScope, id TaskID, anchor TaskPlanReviewAnchor, configFingerprint string) (out TaskView, err error) {
	var zero TaskView
	fail := func() (TaskView, error) { return zero, ErrTaskConflict }
	if ctx == nil || ctx.Err() != nil || anchor.TaskRevision == 0 || anchor.DefinitionRevision == 0 || anchor.Digest == "" || configFingerprint == "" || rejectResidentMiniMaxReservedMutationV1(input.StateDir) != nil {
		return fail()
	}
	observed, e := observeGoalDAGScopeV1(input)
	if e != nil || configFingerprint != observed.configFingerprint {
		return fail()
	}
	scope, hash := observed.scope, observed.hash
	lp := workspaceLockPath(scope.StateDir, hash)
	pin, e := os.Lstat(lp)
	if e != nil {
		return fail()
	}
	held, e := lock.AcquireExistingPinned(lp, pin)
	if e != nil {
		return fail()
	}
	defer func() {
		if releaseErr := held.Release(); releaseErr != nil {
			// A returned view may record an actual CAS, but never successful preparation.
			err = errors.Join(err, ErrTaskConflict, releaseErr)
		}
	}()
	wpath := workflowDBPath(scope.StateDir, hash)
	wp, e := observeColdPrepareWorkflowV1(wpath)
	if e != nil {
		return fail()
	}
	original, assignments, e := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), id)
	if e != nil || original.SchemaVersion != task.SchemaVersion || original.WorkspaceHash != hash || original.Revision != anchor.TaskRevision || original.State != task.Active || original.WorkflowBinding != nil || original.Completion != nil || original.HasGoalDAGParentAuthorityV1() || len(assignments) != 0 {
		return fail()
	}
	ref, e := workflowsqlite.ReadColdDefinition(ctx, wpath, hash, taskPlanDefinitionID(id))
	if e != nil || ref.Validate() != nil || ref.Revision != anchor.DefinitionRevision {
		return fail()
	}
	definition, e := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
	if e != nil {
		return fail()
	}
	// Fixed selected finite ordinary profile only; other shapes use their
	// own existing legacy or special entry points, never a cold fallback.
	if definition.PlanMode != "" || definition.ProjectedBaseline != nil || definition.IssueSourceDigest != "" || original.Definition.IssueSource != nil || definition.MaxModelRequests == 0 {
		return fail()
	}
	expected := task.WorkflowBinding{DefinitionID: string(ref.ID), DefinitionRevision: ref.Revision, DefinitionArtifact: ref.Artifact, ConfigFingerprint: configFingerprint, AuthorizedRevision: anchor.TaskRevision, ReviewedPlanDigest: anchor.Digest, MaxModelRequests: definition.MaxModelRequests}
	expected.WorkflowID = limitedReviewedWorkflowID(expected)
	prospective := workflow.ID(expected.WorkflowID)
	if !wp.unchanged(wpath) || held.RequireExistingPinned(lp, pin) != nil || !requireColdPreparedWorkflowAbsentV1(ctx, wpath, wp.db, hash, prospective) {
		return fail()
	}
	view, e := service.prepareReviewedTaskWorkflowLockedWithAdmissionV1(ctx, scope, hash, id, anchor, configFingerprint, func(live TaskView) (ReviewedTaskExecutionAdmission, error) {
		if !reflect.DeepEqual(live.Task, original) || len(live.Assignments) != 0 || live.Workflow != nil || held.RequireExistingPinned(lp, pin) != nil || !wp.unchanged(wpath) {
			return ReviewedTaskExecutionAdmission{}, ErrTaskConflict
		}
		current, e := workflowsqlite.ReadColdDefinition(ctx, wpath, hash, taskPlanDefinitionID(id))
		if e != nil || current != ref {
			return ReviewedTaskExecutionAdmission{}, ErrTaskConflict
		}
		fresh, e := readWorkflowDefinitionArtifact(scope.StateDir, hash, current)
		if e != nil || !reflect.DeepEqual(fresh, definition) {
			return ReviewedTaskExecutionAdmission{}, ErrTaskConflict
		}
		ready, e := compareSavedTaskPlan(ctx, scope, live, anchor, fresh, current)
		if e != nil {
			return ReviewedTaskExecutionAdmission{}, e
		}
		admission, e := validateSingleTaskPlanAdmissionObservedV1(scope, live, ready, fresh)
		if e != nil || !wp.unchanged(wpath) || held.RequireExistingPinned(lp, pin) != nil || !requireColdPreparedWorkflowAbsentV1(ctx, wpath, wp.db, hash, prospective) {
			return ReviewedTaskExecutionAdmission{}, ErrTaskConflict
		}
		return admission, nil
	})
	if e != nil {
		return view, e
	}
	// Unknown after actual CAS is HOLD, never rollback/retry or fabricate
	// another prepared Task. Confirm the original saved definition, exact
	// revision and absence of this specific Workflow without touching history.
	if view.WorkflowBinding == nil || view.Revision != anchor.TaskRevision+1 || !reflect.DeepEqual(*view.WorkflowBinding, expected) || !wp.unchanged(wpath) || held.RequireExistingPinned(lp, pin) != nil || !requireColdPreparedWorkflowAbsentV1(ctx, wpath, wp.db, hash, workflow.ID(view.WorkflowBinding.WorkflowID)) {
		return view, ErrTaskConflict
	}
	return view, nil
}

// Exact absence, not joined missing+drift.
func requireColdPreparedWorkflowAbsentV1(ctx context.Context, path string, pin os.FileInfo, hash string, id workflow.ID) bool {
	_, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, pin, hash, id, nil)
	return e == sql.ErrNoRows
}
