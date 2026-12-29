//go:build darwin || linux

// [INPUT]: trusted native host's explicit graph review and one local authentication callback.
// [OUTPUT]: factual original schema10 parent CAS head, never a child execution permit.
// [POS]: private inactive integration seam; no legacy grant, retry or public route.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type goalDAGParentActivationReviewV1 struct {
	Graph                                                        GoalDAGPlanV1
	GraphDigest, ChallengeID, ParentConfigFingerprint, Principal string
	ExpiresAt, AuthenticationDeadline                            time.Time
}
type goalDAGParentActivationAuthenticateV1 func(context.Context, goalDAGParentActivationReviewV1) error

type goalDAGParentActivationV1 struct {
	self               *goalDAGParentActivationV1
	used               atomic.Bool
	parent             goalDAGObservedScopeV1
	children           []goalDAGObservedScopeV1
	items              []GoalDAGPreviewItemV1
	origin             task.Task
	review             goalDAGParentActivationReviewV1
	dirs               [3]os.FileInfo
	locker, workflowDB os.FileInfo
	authenticate       goalDAGParentActivationAuthenticateV1
}

type goalDAGParentActivationResultV1 struct {
	ReviewOnly, Confirmed bool
	AttemptedRevision     uint64
	AttemptedHead         string
	Current               task.Task
}

func goalDAGParentActivationOptionalFileV1(path string) (os.FileInfo, error) {
	i, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil || !i.Mode().IsRegular() {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	return i, nil
}

// An absent control base is checked through the original pinned native state
// directory; a preexisting base (even empty or unrelated) holds this P0 mode.
// No file or directory is created to prove absence. Any parent Run state holds.
func (a *goalDAGParentActivationV1) pristineExternal(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || a.parent.recheck() != nil {
		return ErrTaskConflict
	}
	dirs, e := goalDAGScopedParentDirsV1(a.parent)
	if e != nil || !goalDAGScopedSamePinsV1(a.dirs, dirs) {
		return ErrTaskConflict
	}
	if e = rejectResidentMiniMaxControlV1(a.parent.scope.StateDir); e != nil {
		return e
	}
	_, control, physical, e := goalContinuationScopeV1(a.parent.scope)
	if e != nil || physical != a.parent.physical {
		return ErrTaskConflict
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if base != nil {
		_ = base.Close()
		return ErrTaskConflict
	}
	if !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrTaskConflict, e)
	}
	path := goalDAGWorkerJournalPathV1(a.parent)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	wfPath := workflowDBPath(a.parent.scope.StateDir, a.parent.hash)
	current, e := goalDAGParentActivationOptionalFileV1(wfPath)
	if e != nil || (current == nil) != (a.workflowDB == nil) || (current != nil && !sameExperienceFileV1(current, a.workflowDB)) {
		return ErrTaskConflict
	}
	if e = workflowsqlite.RequireColdGoalDAGParentWorkflowHistoryClearV1(ctx, wfPath, a.workflowDB, a.parent.hash); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	// Recheck physical parent directories and host absence after cold observation.
	dirs, e = goalDAGScopedParentDirsV1(a.parent)
	if e != nil || !goalDAGScopedSamePinsV1(a.dirs, dirs) || a.parent.recheck() != nil {
		return ErrTaskConflict
	}
	base, e = control.OpenRuntimeHostControlBase(false)
	if base != nil {
		_ = base.Close()
		return ErrTaskConflict
	}
	if !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrTaskConflict, e)
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	return ctx.Err()
}

func (a *goalDAGParentActivationV1) recheckChildren(ctx context.Context, s Service) error {
	acceptance, structured, e := a.origin.Definition.Contract()
	if e != nil || !structured || acceptance.Digest != a.review.Graph.AcceptanceDigest {
		return ErrTaskConflict
	}
	scopes := []goalDAGObservedScopeV1{a.parent}
	for n, item := range a.items {
		scope := a.children[n]
		if e = scope.recheck(); e != nil {
			return e
		}
		for _, prior := range scopes {
			if e = goalDAGDisjointV1(prior, scope); e != nil {
				return e
			}
		}
		scopes = append(scopes, scope)
		var idx int = -1
		for i, c := range acceptance.Criteria {
			if c.ID == item.GoalCriterionID && c.Required {
				idx = i
				break
			}
		}
		if idx < 0 {
			return ErrTaskConflict
		}
		node, e := s.observeGoalDAGNodeV1(ctx, scope, item, acceptance.Criteria[idx])
		if e != nil {
			return e
		}
		exact, ok := goalDAGFindNodeV1(a.review.Graph, item.TaskID)
		got, e := node.Digest()
		want, we := exact.Digest()
		if !ok || e != nil || we != nil || got != want {
			return ErrTaskConflict
		}
	}
	return ctx.Err()
}

func (s Service) newGoalDAGParentActivationV1(ctx context.Context, input TaskScope, preview GoalDAGPreviewV1, items []GoalDAGPreviewItemV1, ttl time.Duration, authenticate goalDAGParentActivationAuthenticateV1) (*goalDAGParentActivationV1, error) {
	if ctx == nil || ctx.Err() != nil || !preview.ReviewOnly || authenticate == nil || ttl <= 0 || ttl > task.GoalDAGParentCapacityMaxLifetimeV1 {
		return nil, ErrTaskConflict
	}
	graph, e := preview.Plan.Normalize()
	if e != nil {
		return nil, e
	}
	d, e := graph.Digest()
	if e != nil || d != preview.Digest || !reflect.DeepEqual(graph, preview.Plan) {
		return nil, ErrTaskConflict
	}
	parent, e := observeGoalDAGScopeV1(input)
	if e != nil {
		return nil, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return nil, fmt.Errorf("activation parent.pinDatabases: %w", e)
	}
	original, e := s.recheckGoalDAGParentV1(ctx, parent, graph)
	if e != nil {
		return nil, fmt.Errorf("activation s.recheckGoalDAGParentV1: %w", e)
	}
	dirs, e := goalDAGScopedParentDirsV1(parent)
	if e != nil {
		return nil, fmt.Errorf("activation goalDAGScopedParentDirsV1: %w", e)
	}
	locker, e := scopedPermissionExistingLockV1(workspaceLockPath(parent.scope.StateDir, parent.hash))
	if e != nil {
		return nil, fmt.Errorf("activation scopedPermissionExistingLockV1: %w", e)
	}
	wf, e := goalDAGParentActivationOptionalFileV1(workflowDBPath(parent.scope.StateDir, parent.hash))
	if e != nil {
		return nil, fmt.Errorf("activation goalDAGParentActivationOptionalFileV1: %w", e)
	}
	challenge, e := scopedPermissionRandomV1("goal_activation_")
	if e != nil {
		return nil, e
	}
	now := time.Now().UTC()
	deadline := now.Add(min(ttl, task.GoalDAGParentCapacityMaxActivationDelayV1))
	a := &goalDAGParentActivationV1{parent: parent, origin: original.Task, dirs: dirs, locker: locker, workflowDB: wf, authenticate: authenticate, items: slices.Clone(items), review: goalDAGParentActivationReviewV1{Graph: graph, GraphDigest: d, ChallengeID: challenge, ParentConfigFingerprint: parent.configFingerprint, Principal: fmt.Sprintf("local_uid_%d", os.Geteuid()), ExpiresAt: now.Add(ttl), AuthenticationDeadline: deadline}}
	a.self = a
	for i := range a.items {
		a.items[i].DependsOn = slices.Clone(a.items[i].DependsOn)
		child, e := observeGoalDAGScopeV1(a.items[i].Scope)
		if e != nil {
			return nil, e
		}
		if e = child.pinDatabases(true); e != nil {
			return nil, e
		}
		a.children = append(a.children, child)
	}
	current, e := s.PreviewGoalDAGV1(ctx, parent.scope, graph.GoalID, graph.GoalRevision, a.items, graph.MaxParallel)
	if e != nil || current.Digest != d || !current.ReviewOnly {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	if e = a.recheckChildren(ctx, s); e != nil {
		return nil, fmt.Errorf("activation a.recheckChildren: %w", e)
	}
	if e = requireGoalDAGParentHistoryClearV1(ctx, parent, graph); e != nil {
		return nil, fmt.Errorf("activation requireGoalDAGParentHistoryClearV1: %w", e)
	}
	if e = a.pristineExternal(ctx); e != nil {
		return nil, fmt.Errorf("activation a.pristineExternal: %w", e)
	}
	return a, nil
}

func (a *goalDAGParentActivationV1) presentation() (goalDAGParentActivationReviewV1, error) {
	if a == nil || a.self != a || a.used.Load() {
		return goalDAGParentActivationReviewV1{}, ErrTaskConflict
	}
	return a.copyReview()
}
func (a *goalDAGParentActivationV1) copyReview() (goalDAGParentActivationReviewV1, error) {
	r := a.review
	var e error
	r.Graph, e = r.Graph.Normalize()
	return r, e
}

func (s Service) activateGoalDAGParentV1(ctx context.Context, a *goalDAGParentActivationV1, challenge, digest string) (out goalDAGParentActivationResultV1, err error) {
	out.ReviewOnly = true
	if ctx == nil || ctx.Err() != nil || a == nil || a.self != a || a.authenticate == nil || challenge != a.review.ChallengeID || digest != a.review.GraphDigest || !a.used.CompareAndSwap(false, true) {
		return out, ErrTaskConflict
	}
	if !time.Now().Before(a.review.AuthenticationDeadline) {
		return out, ErrTaskConflict
	}
	review, e := a.copyReview()
	if e != nil {
		return out, e
	}
	authCtx, cancel := context.WithDeadline(ctx, a.review.AuthenticationDeadline)
	defer cancel()
	if e = a.authenticate(authCtx, review); e != nil || authCtx.Err() != nil {
		return out, errors.Join(ErrTaskConflict, e, authCtx.Err())
	}
	approved := time.Now().UTC()
	if !approved.Before(review.AuthenticationDeadline) {
		return out, ErrTaskConflict
	}
	// Bind a private callback success to this one exact review, not a
	// caller-supplied receipt or a replayed digest; never authentication from disk.
	proof, e := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-activation-auth.v1", struct {
		Review     goalDAGParentActivationReviewV1
		ApprovedAt time.Time
	}{a.review, approved})
	if e != nil {
		return out, e
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(a.review.Graph, a.review.Principal, proof, approved, a.review.ExpiresAt)
	if e != nil {
		return out, e
	}
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return out, e
	}
	defer func() {
		if le := lease.Release(); le != nil {
			out.Confirmed = false
			out.Current = task.Task{}
			err = errors.Join(err, le)
			if out.AttemptedRevision != 0 {
				err = errors.Join(err, tasksqlite.ErrGoalDAGParentCapacityCommitUnconfirmedV1)
			}
		}
	}()
	original, e := s.recheckGoalDAGParentV1(authCtx, a.parent, a.review.Graph)
	if e != nil || !reflect.DeepEqual(original.Task, a.origin) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = a.recheckChildren(authCtx, s); e != nil {
		return out, e
	}
	if e = requireGoalDAGParentHistoryClearV1(authCtx, a.parent, a.review.Graph); e != nil {
		return out, e
	}
	if e = a.pristineExternal(authCtx); e != nil {
		return out, e
	}
	if e = lease.RequireExistingPinned(lp, a.locker); e != nil {
		return out, e
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		return out, e
	}
	next, e := task.ActivateGoalDAGParentCapacityV1(original.Task, m, time.Now().UTC())
	if e != nil {
		return out, e
	}
	result, e := tasksqlite.CommitGoalDAGParentCapacityV1(authCtx, pin, original.Task, next)
	return s.confirmGoalDAGParentActivationV1(authCtx, a, lease, pin, next, result, e)
}

// The shared post-commit observation has no mutation path. A committed but
// unconfirmed row is retained, and the already consumed intent stays burned.
func (s Service) confirmGoalDAGParentActivationV1(ctx context.Context, a *goalDAGParentActivationV1, lease *lock.Lock, pin tasksqlite.GoalDAGParentCapacityPinV1, next task.Task, result tasksqlite.GoalDAGParentCapacityCommitV1, commitErr error) (goalDAGParentActivationResultV1, error) {
	out := goalDAGParentActivationResultV1{ReviewOnly: true, AttemptedRevision: result.AttemptedRevision, AttemptedHead: result.AttemptedHead}
	hold := func(e error) (goalDAGParentActivationResultV1, error) {
		return out, errors.Join(tasksqlite.ErrGoalDAGParentCapacityCommitUnconfirmedV1, e)
	}
	if commitErr != nil || !result.Confirmed {
		if out.AttemptedRevision != 0 || out.AttemptedHead != "" {
			return hold(commitErr)
		}
		return out, errors.Join(ErrTaskConflict, commitErr)
	}
	if a == nil || a.self != a || !a.used.Load() || ctx == nil || !reflect.DeepEqual(result.Current, next) {
		return hold(ErrTaskConflict)
	}
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	if e := lease.RequireExistingPinned(lp, a.locker); e != nil {
		return hold(e)
	}
	if e := a.pristineExternal(ctx); e != nil {
		return hold(e)
	}
	if e := a.recheckChildren(ctx, s); e != nil {
		return hold(e)
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, pin, next.ID, next.Revision, result.AttemptedHead)
	if e != nil || !reflect.DeepEqual(cold, next) {
		return hold(errors.Join(ErrTaskConflict, e))
	}
	if e = lease.RequireExistingPinned(lp, a.locker); e != nil {
		return hold(e)
	}
	if ctx.Err() != nil || !time.Now().Before(a.review.ExpiresAt) {
		return hold(ErrTaskConflict)
	}
	out.Confirmed, out.Current = true, cold
	return out, nil
}
