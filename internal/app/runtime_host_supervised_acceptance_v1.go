// 有限普通手动监督器仅从原真实首批 Ask 观察独立 Task 验收，不恢复或批准。
package app

import (
	"context"
	"errors"
	"os"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// ManualHostAcceptanceWatchV1 is a private, in-process observation token for
// one originally bound ordinary Task. Its fields cannot authorize a dispatch.
type ManualHostAcceptanceWatchV1 struct {
	task                                                Task
	scopeWorkspace, scopeState, hash, configFingerprint string
	lockInfo, workflowLockInfo                          os.FileInfo
	workflowSeq                                         uint64
	workflowHead                                        string
	workerID                                            domain.RunID
	workerSeq                                           uint64
	workerHead, workerCreation                          string
}

func manualHostAcceptanceOptionsV1(entry RuntimeHostSupervisedAnchor) PreparedTaskFirstStartOptions {
	return PreparedTaskFirstStartOptions{Revision: entry.Revision, WorkflowID: workflow.ID(entry.Workflow), DefinitionRevision: entry.DefinitionRevision, manualHost: true}
}
func manualHostAcceptanceOrdinaryV1(v TaskView, scope TaskScope, hash string, entry RuntimeHostSupervisedAnchor, attached bool) bool {
	// Narrow first version: ordinary four-step, one attempt, no explicit Goal,
	// Issue, special decision, memory or selected-manual Skill route.
	return v.ID == entry.Task && v.SchemaVersion == task.SchemaVersion &&
		manualSkillOrdinaryBinding(v, scope, hash, manualHostAcceptanceOptionsV1(entry), attached) &&
		v.WorkflowBinding.PreparedGoalSequenceDigest == ""
}

// PreviewManualHostAcceptanceEntryV1 is the new opt-in mode's read-only
// ordinary preflight; existing manual supervisor preflight is unchanged.
func (service Service) PreviewManualHostAcceptanceEntryV1(ctx context.Context, input TaskScope, entry RuntimeHostSupervisedAnchor) (uint64, error) {
	if ctx == nil || !goalDeferredConfigAllowed(input.Config) {
		return 0, ErrTaskConflict
	}
	budget, e := service.PreviewManualHostPreparedTask(ctx, input, entry)
	if e != nil {
		return 0, e
	}
	scope, hash, e := input.resolve()
	if e != nil {
		return 0, e
	}
	v, e := service.GetTask(ctx, scope, entry.Task)
	if e != nil || v.Workflow != nil || !manualHostAcceptanceOrdinaryV1(v, scope, hash, entry, false) || v.WorkflowBinding.MaxModelRequests != budget {
		return 0, errors.Join(ErrTaskConflict, e)
	}
	return budget, ctx.Err()
}

// Observe the same two actual lock files in the same order as existing
// Workflow control (instance before workspace), neither ever created here.
func manualHostAcceptanceLeaseV1(scope TaskScope, hash string, id workflow.ID, workspaceInfo, workflowInfo os.FileInfo) (func() error, error) {
	wp, fp := workspaceLockPath(scope.StateDir, hash), workflowInstanceLockPath(scope.StateDir, hash, id)
	if workspaceInfo == nil || workflowInfo == nil || !workspaceInfo.Mode().IsRegular() || !workflowInfo.Mode().IsRegular() {
		return nil, ErrTaskConflict
	}
	instance, e := lock.AcquireExistingPinned(fp, workflowInfo)
	if e != nil {
		return nil, e
	}
	workspace, e := lock.AcquireExistingPinned(wp, workspaceInfo)
	if e != nil {
		if releaseErr := instance.Release(); releaseErr != nil {
			return nil, errors.Join(e, releaseErr, ErrTaskConflict)
		}
		return nil, e
	}
	return func() error {
		return errors.Join(manualHostAcceptanceLockIdentityV1(scope, hash, id, workspaceInfo, workflowInfo), workspace.Release(), instance.Release())
	}, nil
}

// This identity sample never acquires a writer's lock. It only permits a
// non-authorizing wait hint; the definitive sample still acquires both locks.
func manualHostAcceptanceLockIdentityV1(scope TaskScope, hash string, id workflow.ID, workspaceInfo, workflowInfo os.FileInfo) error {
	for _, item := range []struct {
		path     string
		expected os.FileInfo
	}{{workspaceLockPath(scope.StateDir, hash), workspaceInfo}, {workflowInstanceLockPath(scope.StateDir, hash, id), workflowInfo}} {
		actual, e := os.Lstat(item.path)
		if e != nil || item.expected == nil || !actual.Mode().IsRegular() || !os.SameFile(actual, item.expected) || actual.Mode() != item.expected.Mode() {
			return ErrTaskConflict
		}
	}
	return nil
}
func manualHostAcceptanceSnapshotV1(v TaskView, s *workflow.Snapshot, h []workflow.Event) bool {
	if s == nil || len(h) == 0 || v.WorkflowBinding == nil || v.Workflow == nil || s.WorkflowID != workflow.ID(v.WorkflowBinding.WorkflowID) || s.TaskID != string(v.ID) || s.WorkspaceHash != v.WorkspaceHash || s.ConfigFingerprint != v.WorkflowBinding.ConfigFingerprint || s.LastSeq != v.Workflow.Sequence || s.Definition == nil || *s.Definition != taskWorkflowDefinitionRef(*v.WorkflowBinding) || s.GoalWorkerMemoryIntent != nil || s.ManualSkillStartIntent != nil || s.HostLaunch != nil || s.Paused || s.LastRetry != nil || len(s.RequiresReconcile) != 0 || len(s.Specs) != 4 || len(v.Workflow.Steps) != 4 {
		return false
	}
	ids := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	for i, id := range ids {
		if s.Specs[i].ID != id || s.Specs[i].Kind != kinds[i] || len(s.Attempts[id]) > 1 {
			return false
		}
	}
	return true
}
func manualHostAcceptanceReadWorkerV1(ctx context.Context, scope TaskScope, hash string, s *workflow.Snapshot) (domain.RunProjection, []domain.Event, error) {
	if len(s.Attempts[taskWorkerStepID]) != 1 {
		return domain.RunProjection{}, nil, ErrTaskConflict
	}
	journal, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return domain.RunProjection{}, nil, e
	}
	defer journal.Close()
	return readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(s.SessionID, workflow.StepKindExecute), s.Attempts[taskWorkerStepID][0])
}

// BeginManualHostAcceptanceWatchV1 accepts only the actual known first
// Worker Ask returned by the original explicit start, with same cold Task,
// workflow chain, original Worker creation and pending operation identity.
func (service Service) BeginManualHostAcceptanceWatchV1(ctx context.Context, input TaskScope, entry RuntimeHostSupervisedAnchor, returned TaskView, startErr error) (out *ManualHostAcceptanceWatchV1, retErr error) {
	var waiting *ports.WaitingApprovalError
	if ctx == nil || !goalDeferredConfigAllowed(input.Config) || !errors.As(startErr, &waiting) || waiting == nil || waiting.RunID == "" || waiting.OperationID == "" || waiting.Fingerprint == "" || ctx.Err() != nil {
		return nil, ErrTaskConflict
	}
	scope, hash, e := input.resolve()
	if e != nil {
		return nil, e
	}
	info, e := os.Lstat(workspaceLockPath(scope.StateDir, hash))
	if e != nil {
		return nil, e
	}
	wfInfo, e := os.Lstat(workflowInstanceLockPath(scope.StateDir, hash, workflow.ID(entry.Workflow)))
	if e != nil {
		return nil, e
	}
	release, e := manualHostAcceptanceLeaseV1(scope, hash, workflow.ID(entry.Workflow), info, wfInfo)
	if e != nil {
		return nil, e
	}
	defer func() { retErr = errors.Join(retErr, release()) }()
	v, e := service.GetTask(ctx, scope, entry.Task)
	if e != nil || !reflect.DeepEqual(returned, v) || !manualHostAcceptanceOrdinaryV1(v, scope, hash, entry, true) || v.Workflow == nil || v.Workflow.Paused || v.Workflow.Finished || v.Workflow.PendingReconcile != nil || len(v.Workflow.RequiresReconcile) != 0 || v.Workflow.ResumeIndex != 0 {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	p := v.Workflow.PendingApproval
	if p == nil || p.RunID != waiting.RunID || p.OperationID != waiting.OperationID || p.Fingerprint != waiting.Fingerprint {
		return nil, ErrTaskConflict
	}
	s, h, e := loadTaskWorkflowHistory(ctx, scope.StateDir, hash, v.Task)
	if e != nil || !manualHostAcceptanceSnapshotV1(v, s, h) || len(s.Attempts[taskProgramStepID]) != 0 || len(s.Attempts[taskReviewStepID]) != 0 {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	run, events, e := manualHostAcceptanceReadWorkerV1(ctx, scope, hash, s)
	if e != nil || len(events) == 0 || run.ID != waiting.RunID || run.PendingApproval == nil || run.PendingApproval.OperationID != waiting.OperationID || run.PendingApproval.Fingerprint != waiting.Fingerprint || run.PendingOperation != nil || run.Terminal() {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return &ManualHostAcceptanceWatchV1{task: v.Task, scopeWorkspace: scope.Workspace, scopeState: scope.StateDir, hash: hash, configFingerprint: scope.Config.Fingerprint(), lockInfo: info, workflowLockInfo: wfInfo, workflowSeq: s.LastSeq, workflowHead: h[len(h)-1].EventHash, workerID: run.ID, workerSeq: run.LastSeq, workerHead: events[len(events)-1].EventHash, workerCreation: events[0].EventHash}, nil
}

// ObserveManualHostAcceptanceV1 observes only the original live-pass anchor.
// A busy original workspace lease is not proof of liveness or completion:
// return false without interpreting its possibly mid-operation state. Once
// quiescent, unresolved/unknown, paused, failed or displaced state is terminal.
func (service Service) ObserveManualHostAcceptanceV1(ctx context.Context, input TaskScope, watch *ManualHostAcceptanceWatchV1) (bool, error) {
	return service.observeManualHostAcceptanceV1(ctx, input, watch, manualHostAcceptanceLeaseV1)
}

func (service Service) observeManualHostAcceptanceV1(ctx context.Context, input TaskScope, watch *ManualHostAcceptanceWatchV1,
	acquire func(TaskScope, string, workflow.ID, os.FileInfo, os.FileInfo) (func() error, error)) (accepted bool, retErr error) {
	if ctx == nil || watch == nil || watch.task.WorkflowBinding == nil || ctx.Err() != nil {
		return false, ErrTaskConflict
	}
	scope, hash, e := input.resolve()
	if e != nil || hash != watch.hash || scope.Workspace != watch.scopeWorkspace || scope.StateDir != watch.scopeState || scope.Config.Fingerprint() != watch.configFingerprint {
		return false, errors.Join(ErrTaskConflict, e)
	}
	id := workflow.ID(watch.task.WorkflowBinding.WorkflowID)
	sameLocks := func() error {
		return manualHostAcceptanceLockIdentityV1(scope, hash, id, watch.lockInfo, watch.workflowLockInfo)
	}
	// A complete original active human gate is only a wait hint. Never take
	// the exclusive writer leases just to wait for an independent approval.
	// Mixed samples, unknown state and any completion candidate go through
	// the original definitive locked sample; no unlocked sample can advance.
	if sameLocks() == nil {
		if accepted, hintErr := service.manualHostAcceptanceSampleV1(ctx, scope, hash, watch, false); !accepted && hintErr == nil && sameLocks() == nil {
			return false, ctx.Err()
		}
	}
	release, e := acquire(scope, hash, id, watch.lockInfo, watch.workflowLockInfo)
	if e == lock.ErrHeld { // joined cleanup/identity errors are never busy
		return false, ctx.Err()
	}
	if e != nil {
		return false, e
	}
	defer func() { retErr = errors.Join(retErr, release()) }()
	return service.manualHostAcceptanceSampleV1(ctx, scope, hash, watch, true)
}

// Only a definitive sample under the original two leases can accept. The
// exact same original history/provenance checks also protect unlocked waits.
func (service Service) manualHostAcceptanceSampleV1(ctx context.Context, scope TaskScope, hash string, watch *ManualHostAcceptanceWatchV1, allowAcceptance bool) (bool, error) {
	v, e := service.GetTask(ctx, scope, watch.task.ID)
	if e != nil || v.ID != watch.task.ID || v.WorkspaceHash != watch.hash || v.SchemaVersion != watch.task.SchemaVersion || !reflect.DeepEqual(v.Definition, watch.task.Definition) || !reflect.DeepEqual(v.WorkflowBinding, watch.task.WorkflowBinding) || len(v.Assignments) != 0 || v.Workflow == nil || v.Workflow.Paused || v.Workflow.PendingReconcile != nil || len(v.Workflow.RequiresReconcile) != 0 || v.Workflow.LastRetry != nil {
		return false, errors.Join(ErrTaskConflict, e)
	}
	s, h, e := loadTaskWorkflowHistory(ctx, scope.StateDir, hash, v.Task)
	if e != nil || !manualHostAcceptanceSnapshotV1(v, s, h) || watch.workflowSeq == 0 || watch.workflowSeq > uint64(len(h)) || h[watch.workflowSeq-1].EventHash != watch.workflowHead {
		return false, errors.Join(ErrTaskConflict, e)
	}
	run, events, e := manualHostAcceptanceReadWorkerV1(ctx, scope, hash, s)
	if e != nil || run.ID != watch.workerID || len(events) == 0 || events[0].EventHash != watch.workerCreation || watch.workerSeq == 0 || watch.workerSeq > uint64(len(events)) || events[watch.workerSeq-1].EventHash != watch.workerHead || run.State == domain.RunFailed || run.State == domain.RunCancelled {
		return false, errors.Join(ErrTaskConflict, e)
	}
	switch v.State {
	case task.Active:
		if !reflect.DeepEqual(v.Task, watch.task) || (v.Workflow.Finished && v.Workflow.FinishState != workflow.RunStateCompleted) {
			return false, ErrTaskConflict
		}
		if p := v.Workflow.PendingApproval; p != nil && p.RunID != "" && p.OperationID != "" && p.Fingerprint != "" {
			return false, ctx.Err()
		}
		// Expected human gates only while the original lease is free. A
		// running/unsettled view without such a gate is not a wait token.
		if (v.Workflow.Phase == "waiting_human" && !v.Workflow.Finished) || (v.Workflow.Finished && v.Workflow.FinishState == workflow.RunStateCompleted) {
			if manualHostAcceptanceRunsV1(ctx, scope, hash, v, s, watch.workerID) != nil {
				return false, ErrTaskUnverified
			}
			return false, ctx.Err()
		}
		return false, ErrTaskConflict
	case task.Completed:
		if !allowAcceptance {
			return false, ErrTaskConflict
		}
		if watch.task.Revision == ^uint64(0) || v.Revision != watch.task.Revision+1 || v.Completion == nil || v.Workflow.PendingApproval != nil || !v.Workflow.Finished || v.Workflow.FinishState != workflow.RunStateCompleted {
			return false, ErrTaskConflict
		}
		if e = manualHostAcceptanceRunsV1(ctx, scope, hash, v, s, watch.workerID); e != nil {
			return false, e
		}
		evidence, e := taskWorkflowCompletion(v, scope.StateDir)
		if e != nil || evidence == nil || !reflect.DeepEqual(evidence, v.Completion) {
			return false, errors.Join(ErrTaskUnverified, e)
		}
		return true, ctx.Err()
	default:
		return false, ErrTaskConflict
	}
}
func manualHostAcceptanceRunsV1(ctx context.Context, scope TaskScope, hash string, v TaskView, s *workflow.Snapshot, worker domain.RunID) error {
	r := v.Workflow.Verification
	if r == nil || r.Evaluation.Verdict != "passed" || r.Evaluation.AcceptanceDigest != v.Definition.AcceptanceDigest || r.WorkerRunID != worker || r.ProgramRunID == "" || r.ReviewRunID == "" || worker == r.ProgramRunID || worker == r.ReviewRunID || r.ProgramRunID == r.ReviewRunID {
		return ErrTaskUnverified
	}
	j, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return e
	}
	defer j.Close()
	ids := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview}
	runs := []domain.RunID{worker, r.ProgramRunID, r.ReviewRunID}
	for i, id := range ids {
		a := s.Attempts[id]
		if len(a) != 1 || a[0].State != workflow.StepSucceeded || a[0].Terminal == nil || a[0].RunID != runs[i] {
			return ErrTaskUnverified
		}
		projected, ev, e := readWorkflowAttempt(ctx, j, hash, workflowAttemptSession(s.SessionID, kinds[i]), a[0])
		if e != nil || projected.State != domain.RunCompleted || len(ev) == 0 {
			return errors.Join(ErrTaskUnverified, e)
		}
	}
	return ctx.Err()
}
