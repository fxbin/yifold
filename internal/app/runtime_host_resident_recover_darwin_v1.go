//go:build darwin

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

type residentWorkerRecoveryProof struct {
	attempt            ResidentHostLaunchAttempt
	digest             string
	baseInfo, hostInfo os.FileInfo
	sample             residentStatusSample
}

func captureResidentWorkerRecoveryProof(ctx context.Context, scope RuntimeHostControlScope, id string) (residentWorkerRecoveryProof, error) {
	var result residentWorkerRecoveryProof
	if e := ctx.Err(); e != nil {
		return result, e
	}
	base, baseInfo, e := openResidentBase(scope, false)
	if e != nil {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	defer base.Close()
	host, hostInfo, e := OpenRuntimeHostPrivateDirectory(base, id)
	if e != nil {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	defer host.Close()
	if !residentPrivateDir(hostInfo) {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	read := func() (residentStatusSample, error) {
		for _, name := range []string{RuntimeHostCancelMarker, RuntimeHostClosedMarker} {
			f, e := residentStatusReadFile(host, name, 0)
			if e != nil || f.info != nil {
				return residentStatusSample{}, ErrResidentWorkerRecoveryBlocked
			}
		}
		return readResidentStatusSample(base, host, id)
	}
	first, e := read()
	if e != nil {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	second, e := read()
	if e != nil || !first.same(second) {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	reopened, info, e := openResidentBase(scope, false)
	if e != nil {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	defer reopened.Close()
	current, e := reopened.Lstat(id)
	if e != nil || !residentPrivateDir(current) || !os.SameFile(baseInfo, info) || !os.SameFile(hostInfo, current) {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	view := projectResidentStatus(scope, ResidentHostDispatchStatus{HostID: id, WorkspaceHash: residentDigest([]byte(scope.Workspace))}, second)
	if view.Status != "dispatch_recorded" || !view.OwnerRecorded || view.Selection == nil {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	var attempt ResidentHostLaunchAttempt
	if json.Unmarshal(second.files[residentStatusLaunch].raw, &attempt) != nil || attempt.PilotDigest != "" {
		return result, ErrResidentWorkerRecoveryBlocked
	}
	return residentWorkerRecoveryProof{attempt: attempt, digest: view.AttemptDigest, baseInfo: baseInfo, hostInfo: hostInfo, sample: second}, ctx.Err()
}

func (p residentWorkerRecoveryProof) same(other residentWorkerRecoveryProof) bool {
	return p.attempt == other.attempt && p.digest == other.digest && os.SameFile(p.baseInfo, other.baseInfo) && os.SameFile(p.hostInfo, other.hostInfo) && p.sample.same(other.sample)
}

// validateResidentWorkerRecoveryLink reads only the actual original content addressed Run ownership marker.
func validateResidentWorkerRecoveryLink(stateDir, hash string, first domain.Event, snapshot *workflow.Snapshot, limit uint64) error {
	var created struct {
		TaskRef                  *contract.Ref `json:"task_ref"`
		WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if first.Type != domain.EventRunCreated || json.Unmarshal(first.Payload, &created) != nil || created.TaskRef == nil ||
		created.TaskRef.MediaType != workflowRunLinkMediaType || created.WorkflowMaxModelRequests != limit {
		return ErrResidentWorkerRecoveryBlocked
	}
	ref := *created.TaskRef
	body, e := (&artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}).OpenBounded(ref, 16*1024)
	if e != nil || int64(len(body)) != ref.Bytes {
		return ErrResidentWorkerRecoveryBlocked
	}
	var link workflowRunLink
	if contract.DecodeToolArguments(body, &link) != nil || link.WorkflowID != string(snapshot.WorkflowID) || link.StepID != taskWorkerStepID ||
		link.MaxModelRequests != limit || link.GoalWorkerMemoryIntent != nil || link.ManualSkillStartIntent != nil || link.ManualSkillReferenceStartIntent != nil {
		return ErrResidentWorkerRecoveryBlocked
	}
	return nil
}

// RecoverResidentWorker uses the original frozen Task/Run authority, not the observer as a dispatch grant.
func (service Service) RecoverResidentWorker(ctx context.Context, scope TaskScope, hostID string, onEvent EventSink) (ResidentWorkerRecoveryResult, error) {
	return service.recoverResidentWorker(ctx, scope, hostID, onEvent, false, nil)
}

// RecoverResidentWorkerToProgram settles a completed original worker and explicitly enters at most its frozen Program Ask.
func (service Service) RecoverResidentWorkerToProgram(ctx context.Context, scope TaskScope, hostID string, onEvent EventSink) (ResidentWorkerRecoveryResult, error) {
	return service.recoverResidentWorker(ctx, scope, hostID, onEvent, true, nil)
}

func (service Service) recoverResidentWorker(ctx context.Context, scope TaskScope, hostID string, onEvent EventSink, throughProgram bool, expectedWatchProof *residentWorkerRecoveryProof) (out ResidentWorkerRecoveryResult, err error) {
	block := func(e error) (ResidentWorkerRecoveryResult, error) {
		return ResidentWorkerRecoveryResult{}, errors.Join(ErrResidentWorkerRecoveryBlocked, e)
	}
	if !filepath.IsAbs(scope.Workspace) || filepath.Clean(scope.Workspace) != scope.Workspace ||
		!filepath.IsAbs(scope.StateDir) || filepath.Clean(scope.StateDir) != scope.StateDir || !ValidRuntimeHostControlID(hostID) ||
		!residentWorkerRecoveryConfig(scope.Config) {
		return block(nil)
	}
	if e := rejectResidentMiniMaxControlV1(scope.StateDir); e != nil {
		return block(e)
	}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil || control.Workspace != scope.Workspace || control.StateDir != scope.StateDir {
		return block(e)
	}
	proof, e := captureResidentWorkerRecoveryProof(ctx, control, hostID)
	if e != nil || proof.attempt.ConfigFingerprint != scope.Config.Fingerprint() {
		return block(e)
	}
	// Only the one-shot same-launch watcher supplies the earlier immutable
	// receipt sample and physical root identities. Never reacquire a different
	// original just because the HostID is the same. Existing public recovery
	// calls intentionally pass nil and establish their own fresh proof.
	safeTurnWatch := expectedWatchProof != nil && !throughProgram
	if expectedWatchProof != nil && (!expectedWatchProof.same(proof) || safeTurnWatch && !ResidentSafeTurnWatchConfigSupported(scope.Config)) {
		return block(nil)
	}
	s := proof.attempt.Selection
	observer, e := AcquireResidentHostRecovery(control, hostID, s, proof.digest)
	if e != nil {
		return block(e)
	}
	defer func() { err = errors.Join(err, observer.Close()) }()
	verifyOriginal := func(checkCtx context.Context) error {
		if e := observer.verifyOriginal(); e != nil {
			return ErrResidentWorkerRecoveryBlocked
		}
		fresh, e := captureResidentWorkerRecoveryProof(checkCtx, control, hostID)
		if e != nil || !proof.same(fresh) {
			return ErrResidentWorkerRecoveryBlocked
		}
		return nil
	}
	if e = verifyOriginal(ctx); e != nil {
		return block(e)
	}
	// Check static unsafe boundaries with read-only stores before opening the
	// writable workflow store or acquiring the workflow mutation lock.
	cold, e := service.GetTask(ctx, scope, s.Task)
	if e != nil || cold.WorkflowBinding == nil {
		return block(e)
	}
	snapshot, wfEvents, e := loadTaskWorkflowHistory(ctx, scope.StateDir, cold.WorkspaceHash, cold.Task)
	if e != nil || len(wfEvents) == 0 || validateTaskWorkflowSnapshot(cold.Task, snapshot) != nil {
		return block(e)
	}
	definition, e := verificationBoundDefinition(scope.StateDir, cold.WorkspaceHash, snapshot)
	if e != nil {
		return block(e)
	}
	execution := workflowExecution{service: service, stateDir: scope.StateDir, workspacePath: scope.Workspace, workspaceHash: cold.WorkspaceHash, configuration: scope.Config, definition: &definition}
	workflowHead := wfEvents[len(wfEvents)-1].EventHash
	if snapshot.TaskID != string(s.Task) || snapshot.Paused || snapshot.Finished || snapshot.ResumeIndex != 0 || len(snapshot.Steps) != 4 ||
		snapshot.Steps[0].ID != taskWorkerStepID || snapshot.Steps[0].State != workflow.StepRunning || snapshot.HostLaunch == nil ||
		snapshot.HostLaunch.PreparedRevision != s.Revision || snapshot.HostLaunch.LaunchSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-host-launch-v1:"+hostID))) ||
		snapshot.GoalWorkerMemoryIntent != nil || snapshot.ManualSkillStartIntent != nil ||
		execution.definition.MaxModelRequests != proof.attempt.MaxModelRequests || execution.definition.Revision != s.DefinitionRevision {
		return block(nil)
	}
	current, e := execution.taskWorkflowOwner(ctx, snapshot, execution.definition)
	if e != nil || current.State != task.Active || !current.WorkflowBinding.Attached ||
		current.WorkflowBinding.GoalSequenceDigest != "" || current.WorkflowBinding.PreparedGoalSequenceDigest != "" || current.Definition.IssueSource != nil {
		return block(e)
	}
	original, ok := originalResidentSelection(current)
	if !ok || original.Task != s.Task || original.Workflow != s.Workflow || original.DefinitionRevision != s.DefinitionRevision ||
		s.Revision < original.Revision || current.Revision <= s.Revision {
		return block(nil)
	}
	attempts := snapshot.Attempts[taskWorkerStepID]
	if len(attempts) != 1 || attempts[0].Number != 1 || attempts[0].Terminal != nil {
		return block(nil)
	}
	for _, step := range snapshot.Steps[1:] {
		if len(snapshot.Attempts[step.ID]) != 0 || snapshot.StepRuns[step.ID] != "" {
			return block(nil)
		}
	}
	attempt := attempts[0]
	node := execution.definition.Nodes[0]
	configuration, e := workflowConfiguredNode(scope.Config, execution.definition, node)
	if e != nil || node.Kind != workflow.StepKindExecute || !residentWorkerRecoveryConfig(configuration) {
		return block(e)
	}
	run, events, observation, e := execution.loadLegacyResidentStepRunV1(ctx, snapshot, snapshot.SessionID, attempt)
	if e != nil || len(events) == 0 || run.ConfigFingerprint != configuration.Fingerprint() {
		return block(e)
	}
	if e = validateResidentWorkerRecoveryLink(scope.StateDir, execution.workspaceHash, events[0], snapshot, proof.attempt.MaxModelRequests); e != nil {
		return block(e)
	}
	if throughProgram {
		if e = residentTerminalWorkerRecoveryBoundary(events, run, configuration, proof.attempt.MaxModelRequests, time.Now().UTC()); e != nil {
			return block(e)
		}
		if e = validateReviewedTaskExecutionDefinition(current, definition); e != nil || !residentProgramAskConfig(scope.Config, &definition) || snapshot.LastRetry != nil || len(snapshot.RequiresReconcile) != 0 {
			return block(e)
		}
		// Reject known workspace drift read-only before any mutable workflow open.
		// The same original observation is rechecked under both mutation locks.
		subject, e := workflowObservedRunVersion(run, events)
		if e != nil {
			return block(e)
		}
		if e = execution.requireWorkflowSubjectVersion(subject); e != nil {
			return block(e)
		}
	} else if e = residentWorkerRecoveryBoundary(events, run, configuration, proof.attempt.MaxModelRequests, time.Now().UTC()); e != nil {
		return block(e)
	}
	if e = enforceAdmissionGate(scope.StateDir, execution.workspaceHash, configuration); e != nil {
		return block(e)
	}
	if e = verifyOriginal(ctx); e != nil {
		return block(e)
	}
	head := events[len(events)-1]
	locked, lockedSnapshot, release, e := service.openWorkflowMutation(ctx, WorkflowScope(scope), snapshot.WorkflowID, onEvent)
	if e != nil {
		return block(e)
	}
	defer release()
	_, lockedHistory, e := locked.reloadHistory(ctx, snapshot.WorkflowID)
	if e != nil || len(lockedHistory) == 0 || lockedSnapshot.LastSeq != snapshot.LastSeq || lockedHistory[len(lockedHistory)-1].EventHash != workflowHead {
		return block(e)
	}
	execution = locked
	execution.residentOriginalObservation = observation
	if throughProgram {
		return execution.recoverResidentTerminalToProgram(ctx, scope, hostID, s, current, snapshot, workflowHead, attempt, run, events, configuration, proof.attempt.MaxModelRequests, verifyOriginal)
	}
	entered := false
	guard := func(checkCtx context.Context, fresh []domain.Event, projection domain.RunProjection) error {
		if safeTurnWatch && !ResidentSafeTurnWatchConfigSupported(configuration) {
			return ErrResidentWorkerRecoveryBlocked
		}
		if len(fresh) == 0 || projection.ID != run.ID || projection.LastSeq != head.Seq || fresh[len(fresh)-1].EventHash != head.EventHash {
			return ErrResidentWorkerRecoveryBlocked
		}
		if e := verifyOriginal(checkCtx); e != nil {
			return e
		}
		reloaded, history, e := execution.reloadHistory(checkCtx, snapshot.WorkflowID)
		if e != nil || len(history) == 0 || reloaded.LastSeq != snapshot.LastSeq || history[len(history)-1].EventHash != workflowHead {
			return ErrResidentWorkerRecoveryBlocked
		}
		owner, e := execution.taskWorkflowOwner(checkCtx, reloaded, execution.definition)
		if e != nil || owner.State != task.Active || owner.Revision != current.Revision || !owner.WorkflowBinding.Attached {
			return ErrResidentWorkerRecoveryBlocked
		}
		if e = residentWorkerRecoveryBoundary(fresh, projection, configuration, proof.attempt.MaxModelRequests, time.Now().UTC()); e != nil {
			return e
		}
		entered = true
		return nil
	}
	// Retain the original narrow stop/identity behavior during this one Worker
	// invocation. No new background host or process authority is created.
	runCtx, cancel := context.WithCancel(ctx)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if verifyOriginal(runCtx) != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-watchDone }()
	if safeTurnWatch && !ResidentSafeTurnWatchConfigSupported(configuration) {
		return block(nil)
	}
	resumeOptions := ResumeOptions{RunID: run.ID, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: configuration, OnEvent: onEvent, residentRecoveryGuard: guard}
	resumeService, e := execution.legacyResidentControlServiceV1(runCtx, lockedSnapshot, attempt, events, observation, configuration, legacyResidentResumeActionV1(resumeOptions), resumeOptions.residentRecoveryGuard)
	if e != nil {
		return block(e)
	}
	_, runErr := resumeService.Resume(runCtx, resumeOptions)
	if !entered {
		return block(runErr)
	}
	// Only settle the same original attempt; never call workflow advance.
	settleErr := execution.observeVersionedStepRun(ctx, snapshot.WorkflowID, node, attempt, snapshot.SessionID, runErr)
	out = ResidentWorkerRecoveryResult{HostID: hostID, WorkspaceHash: execution.workspaceHash, Selection: s, RunID: run.ID, WorkflowSequence: snapshot.LastSeq, Status: "unconfirmed"}
	queryCtx, queryCancel := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer queryCancel()
	latest, e := execution.reload(queryCtx, snapshot.WorkflowID)
	if e != nil || len(latest.Attempts[taskWorkerStepID]) != 1 || latest.Attempts[taskWorkerStepID][0].RunID != run.ID {
		return out, errors.Join(settleErr, e)
	}
	final, finalEvents, e := execution.loadVersionedStepRun(queryCtx, snapshot.SessionID, latest.Attempts[taskWorkerStepID][0])
	if e != nil || len(finalEvents) <= len(events) {
		return out, errors.Join(settleErr, e)
	}
	out.WorkflowSequence = latest.LastSeq
	out.RunPhase = final.Phase()
	if final.Terminal() || out.RunPhase == "waiting_approval" || out.RunPhase == "waiting_reconcile" {
		out.Status = "returned"
	}
	return out, settleErr
}
