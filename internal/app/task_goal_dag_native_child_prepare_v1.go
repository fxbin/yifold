//go:build darwin || linux

// [INPUT]: one original, trusted live static-native root claim intent.
// [OUTPUT]: factual original native child prepared row; never a launch permit.
// [POS]: consume the inline claim only; no cold adoption, old file grant,
// WorkflowCreated, Run, provider, actual user effect or dispatch route.
package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type goalDAGNativeChildPrepareResultV1 struct {
	ReviewOnly, ClaimRecorded, Prepared       bool
	ParentAttemptedRevision                   uint64
	ParentAttemptedHead, ClaimDigest          string
	ChildAttemptedRevision                    uint64
	PreparedTaskDigest, PreparedBindingDigest string
	Task                                      task.Task
}

var errGoalDAGNativeChildPreparationHoldV1 = errors.New("original native claim or child preparation retained; no retry or live permit")

// Static admission deliberately holds all scoped/shared selections until the
// dedicated native owner exposes actual physical ledger and registry proofs.
func goalDAGNativeStaticPrepareParentV1(current task.Task) error {
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil || v.NativeScope != nil || v.SharedOutput != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// Read factual exact current parent under no parent lock while the original
// child lock may be held. Never discover 'latest' or adopt serialized claims;
// a concurrent parent head advance makes this consumed claim HOLD.
func (s Service) checkGoalDAGNativeChildParentV1(ctx context.Context, i *goalDAGParentClaimIntentV1, r goalDAGParentClaimResultV1) error {
	if ctx == nil || ctx.Err() != nil || i == nil || i.self != i || !i.used.Load() || !r.ReviewOnly || !r.Confirmed || r.AttemptedRevision != r.Current.Revision || r.Claim.TaskID != i.item.TaskID || r.Claim.ClaimDigest == "" {
		return ErrTaskConflict
	}
	a := i.activation
	current, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.pin, i.review.GoalID, r.AttemptedRevision, r.AttemptedHead)
	if e != nil || !reflect.DeepEqual(current, r.Current) {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGNativeStaticPrepareParentV1(current); e != nil {
		return e
	}
	if e = a.pristineExternal(ctx); e != nil {
		return e
	}
	if e = goalDAGParentClaimScopePinsV1(a); e != nil {
		return e
	}
	if e = goalDAGParentClaimSharedV1(ctx, s, a, current); e != nil {
		return e
	}
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil || v.HeadDigest != r.AttemptedHead || v.Sequence == 0 {
		return ErrTaskConflict
	}
	last := current.GoalDAGParentAuthority.Events[len(current.GoalDAGParentAuthority.Events)-1]
	if last.Kind != task.GoalDAGParentCapacityClaimV1 || last.EventHash != v.HeadDigest || last.PreviousHash != i.review.ParentHead || last.TaskID != i.item.TaskID || last.NodeDigest != i.review.NodeDigest || last.ClaimDigest != r.Claim.ClaimDigest {
		return ErrTaskConflict
	}
	for _, claim := range v.Claims {
		if claim.TaskID == i.item.TaskID && reflect.DeepEqual(claim, r.Claim) && !claim.Parked && claim.LastAsk == nil && claim.PhysicalScopeDigest == i.child.physical && claim.MaxModelRequests == i.review.Node.MaxModelRequests {
			if !time.Now().Before(i.review.Deadline) {
				return ErrTaskConflict
			}
			return nil
		}
	}
	return ErrTaskConflict
}

// Worker identity comes from the exact original reviewed four-stage definition,
// not from caller-supplied model runtime or a provider/Boot construction.
func goalDAGNativeChildWorkerFactsV1(ctx context.Context, child goalDAGObservedScopeV1, node GoalDAGNodeV1, original task.Task) (fingerprint string, cap uint64, err error) {
	if e := goalDAGPreparationCheckPlanV1(ctx, child, node, original); e != nil {
		return "", 0, e
	}
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.hash, workflow.DefinitionID(node.Definition.ID))
	if e != nil || string(ref.ID) != node.Definition.ID || ref.Revision != node.Definition.Revision || !reflect.DeepEqual(ref.Artifact, node.Definition.Artifact) {
		return "", 0, errors.Join(ErrTaskConflict, e)
	}
	def, e := readWorkflowDefinitionArtifact(child.scope.StateDir, child.hash, ref)
	if e != nil || len(def.Nodes) != 4 || def.Nodes[0].ID != taskWorkerStepID || def.Nodes[0].CapabilityProfile != WorkerCapabilityProfileFileEditOnly {
		return "", 0, errors.Join(ErrTaskConflict, e)
	}
	cfg, e := workflowConfiguredNode(child.scope.Config, &def, def.Nodes[0])
	if e != nil || !cfg.Tools.FileEditOnly || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "deny" || !validResidentDigest(cfg.Fingerprint()) {
		return "", 0, errors.Join(ErrTaskConflict, e)
	}
	cap, _, e = def.StageModelRequestLimitV1(taskWorkerStepID)
	if e != nil || cap == 0 || cap > node.MaxModelRequests {
		return "", 0, errors.Join(ErrTaskConflict, e)
	}
	return cfg.Fingerprint(), cap, child.recheck()
}

func (s Service) claimAndPrepareGoalDAGNativeRootV1(ctx context.Context, i *goalDAGParentClaimIntentV1, challenge, head string) (goalDAGNativeChildPrepareResultV1, error) {
	return s.claimAndPrepareGoalDAGNativeRootObservedV1(ctx, i, challenge, head, nil, nil)
}

// Test checkpoints only observe the real committed boundary; no checkpoint can
// supply a grant, fabricate a result or retry a historical claim.
func (s Service) claimAndPrepareGoalDAGNativeRootObservedV1(ctx context.Context, i *goalDAGParentClaimIntentV1, challenge, head string, afterClaim, afterChildCommit func() error) (out goalDAGNativeChildPrepareResultV1, err error) {
	out.ReviewOnly = true
	if ctx == nil || ctx.Err() != nil || i == nil || i.self != i || i.used.Load() || challenge != i.review.ChallengeID || head != i.review.ParentHead {
		return out, ErrTaskConflict
	}
	// Do not expend an old per-root callback or claim when the current selected
	// owner mode has no native preparation implementation.
	current, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.pin, i.review.GoalID, i.review.ParentRevision, head)
	if e != nil || !reflect.DeepEqual(current, i.prior) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGNativeStaticPrepareParentV1(current); e != nil {
		return out, e
	}
	child := i.child
	lp := workspaceLockPath(child.scope.StateDir, child.hash)
	locker, e := scopedPermissionExistingLockV1(lp)
	if e != nil {
		return out, e
	}
	// Reject already-held or noncanonical original child lock before consuming a
	// parent claim. Release this observation before the independent parent lock.
	pre, e := lock.AcquireExistingPinned(lp, locker)
	if e != nil {
		return out, e
	}
	// Independently prove the implemented static Worker profile and exact stage
	// cap while the original child lease is held, before spending a parent claim.
	// The lease is always released before B211 acquires the parent lease.
	var preOriginal task.Task
	var preFingerprint string
	var preCap uint64
	preErr := func() error {
		if e := pre.RequireExistingPinned(lp, locker); e != nil {
			return e
		}
		if e := rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir); e != nil {
			return e
		}
		if e := goalDAGParentClaimFreshChildV1(ctx, s, child, i.item, i.criterion, i.review.Node); e != nil {
			return e
		}
		original, assign, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), i.item.TaskID)
		if e != nil || len(assign) != 0 {
			return errors.Join(ErrTaskConflict, e)
		}
		preOriginal = original
		preFingerprint, preCap, e = goalDAGNativeChildWorkerFactsV1(ctx, child, i.review.Node, original)
		if e != nil {
			return e
		}
		return pre.RequireExistingPinned(lp, locker)
	}()
	if e = errors.Join(preErr, pre.Release()); e != nil {
		return out, e
	}
	r, e := s.claimGoalDAGParentRootV1(ctx, i, challenge, head)
	out.ParentAttemptedRevision, out.ParentAttemptedHead = r.AttemptedRevision, r.AttemptedHead
	hold := func(e error) (goalDAGNativeChildPrepareResultV1, error) {
		return out, errors.Join(errGoalDAGNativeChildPreparationHoldV1, e)
	}
	if e != nil || !r.Confirmed {
		if out.ParentAttemptedRevision != 0 || out.ParentAttemptedHead != "" {
			return hold(e)
		}
		return out, errors.Join(ErrTaskConflict, e)
	}
	out.ClaimRecorded, out.ClaimDigest = true, r.Claim.ClaimDigest
	if afterClaim != nil {
		if e = afterClaim(); e != nil {
			return hold(e)
		}
	}
	childCtx, cancel := context.WithDeadline(ctx, i.review.Deadline)
	defer cancel()
	// Parent claim invocation has released its workspace lease. This is the only
	// subsequent write lease; never reacquire the parent from inside it.
	lease, e := lock.AcquireExistingPinned(lp, locker)
	if e != nil {
		return hold(e)
	}
	defer func() {
		if le := lease.Release(); le != nil {
			out.Prepared = false
			out.Task = task.Task{}
			err = errors.Join(err, errGoalDAGNativeChildPreparationHoldV1, le)
		}
	}()
	if e = rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir); e != nil {
		return hold(e)
	}
	if e = s.checkGoalDAGNativeChildParentV1(childCtx, i, r); e != nil {
		return hold(e)
	}
	if e = goalDAGParentClaimFreshChildV1(childCtx, s, child, i.item, i.criterion, i.review.Node); e != nil {
		return hold(e)
	}
	original, assign, e := tasksqlite.ReadColdTask(childCtx, child.scope.databasePath(child.hash), i.item.TaskID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(original, preOriginal) {
		return hold(errors.Join(ErrTaskConflict, e))
	}
	fp, cap, e := goalDAGNativeChildWorkerFactsV1(childCtx, child, i.review.Node, original)
	if e != nil || fp != preFingerprint || cap != preCap {
		return hold(errors.Join(ErrTaskConflict, e))
	}
	coords := task.GoalDAGNativeWorkerCoordinatesV1{RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: fp, MaxModelRequests: cap}
	binding, e := task.NewGoalDAGNativeClaimBindingV1(r.Current, r.AttemptedHead, original, coords, nil, time.Now().UTC())
	if e != nil {
		return hold(e)
	}
	draft := original
	if e = draft.PrepareGoalDAGNativeClaimV1(binding); e != nil {
		return hold(e)
	}
	if e = goalDAGPreparationNoWorkflowV1(childCtx, child, binding.WorkflowID); e != nil {
		return hold(e)
	}
	if e = s.checkGoalDAGNativeChildParentV1(childCtx, i, r); e != nil {
		return hold(e)
	}
	if e = goalDAGParentClaimFreshChildV1(childCtx, s, child, i.item, i.criterion, i.review.Node); e != nil {
		return hold(e)
	}
	if fp2, cap2, e := goalDAGNativeChildWorkerFactsV1(childCtx, child, i.review.Node, original); e != nil || fp2 != fp || cap2 != cap {
		return hold(errors.Join(ErrTaskConflict, e))
	}
	if e = lease.RequireExistingPinned(lp, locker); e != nil {
		return hold(e)
	}
	result, e := tasksqlite.CommitGoalDAGNativeClaimPreparationV1(childCtx, child.scope.databasePath(child.hash), child.databaseFiles[0], original, draft)
	out.ChildAttemptedRevision, out.PreparedTaskDigest, out.PreparedBindingDigest = result.AttemptedRevision, result.AttemptedTaskDigest, result.AttemptedBindingDigest
	if e != nil || !result.Confirmed {
		return hold(e)
	}
	if afterChildCommit != nil {
		if e = afterChildCommit(); e != nil {
			return hold(e)
		}
	}
	if e = s.checkGoalDAGNativeChildParentV1(childCtx, i, r); e != nil {
		return hold(e)
	}
	if e = goalDAGAttachmentChildHistoryClearV1(childCtx, child); e != nil {
		return hold(e)
	}
	if e = goalDAGAttachmentNoJournalV1(child); e != nil {
		return hold(e)
	}
	if e = goalDAGPreparationNoWorkflowV1(childCtx, child, binding.WorkflowID); e != nil {
		return hold(e)
	}
	if fp2, cap2, e := goalDAGNativeChildWorkerFactsV1(childCtx, child, i.review.Node, original); e != nil || fp2 != fp || cap2 != cap {
		return hold(errors.Join(ErrTaskConflict, e))
	}
	prepared, assign, e := tasksqlite.ReadColdTask(childCtx, child.scope.databasePath(child.hash), original.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(prepared, result.Current) || prepared.Revision != original.Revision+1 || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.WorkflowBinding.PlanMode != task.GoalDAGNativeClaimBindingModeV1 {
		return hold(errors.Join(ErrTaskConflict, e))
	}
	d, de := task.GoalDAGPreparedTaskDigestV1(prepared)
	bd, be := task.GoalDAGPreparedBindingDigestV1(*prepared.WorkflowBinding)
	if de != nil || be != nil || d != out.PreparedTaskDigest || bd != out.PreparedBindingDigest {
		return hold(ErrTaskConflict)
	}
	if e = lease.RequireExistingPinned(lp, locker); e != nil {
		return hold(e)
	}
	if e = child.recheck(); e != nil {
		return hold(e)
	}
	if e = s.checkGoalDAGNativeChildParentV1(childCtx, i, r); e != nil {
		return hold(e)
	}
	if childCtx.Err() != nil {
		return hold(childCtx.Err())
	}
	out.Prepared, out.Task = true, prepared
	return out, nil
}
