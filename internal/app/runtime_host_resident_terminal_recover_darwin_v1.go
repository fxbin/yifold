//go:build darwin

// [INPUT]: same original resident owner, actual completed-but-unobserved root Worker, frozen exact workflow
// [OUTPUT]: original terminal projection and at most a single explicit original fixed Program approval boundary
// No model request, automatic approval, process execution, retry or acceptance.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func residentProgramAskConfig(base config.Config, definition *WorkflowDefinition) bool {
	if definition == nil || len(definition.Nodes) != 4 || definition.Verification == nil || definition.MaxModelRequests == 0 {
		return false
	}
	node := definition.Nodes[1]
	if node.ID != taskProgramStepID || node.Kind != workflow.StepKindVerify || node.MaxAttempts != 1 || node.ReadOnly || len(node.Argv) != 0 {
		return false
	}
	cfg, e := workflowConfiguredNode(base, definition, node)
	if e != nil || !residentWorkerRecoveryConfig(cfg) || cfg.Policy.Exec != "ask" || len(cfg.Verification.Commands) != 1 {
		return false
	}
	commands, e := verificationCommands(cfg.Verification)
	return e == nil && len(commands) == 1
}

// This initial slice only accepts successful terminal, read-only Worker histories.
// Ordinary reviewed writes and explicit reconciliation keep their existing manual paths.
func residentTerminalWorkerRecoveryBoundary(events []domain.Event, run domain.RunProjection, cfg config.Config, limit uint64, now time.Time) error {
	if len(events) == 0 || run.ID == "" || run.State != domain.RunCompleted || run.CurrentTurn != nil || run.PendingApproval != nil ||
		run.PendingOperation != nil || run.LastMutationSeq != 0 || len(run.Children) != 0 || run.ParentRunID != "" || limit == 0 || run.LastVerificationSeq == 0 {
		return ErrResidentWorkerRecoveryBlocked
	}
	last := events[len(events)-1]
	wall, e := cfg.WallTime()
	if e != nil || last.Type != domain.EventRunCompleted || last.Seq != run.LastSeq || now.Before(last.OccurredAt) ||
		now.Before(run.CreatedAt) || !now.Before(run.CreatedAt.Add(wall)) {
		return ErrResidentWorkerRecoveryBlocked
	}
	pending := map[domain.AttemptID]domain.TurnID{}
	seen := map[domain.AttemptID]bool{}
	operations := map[domain.OperationID]uint8{}
	var requests uint64
	var turns int
	for _, event := range events {
		switch event.Type {
		case domain.EventTurnOpened:
			turns++
		case domain.EventModelRequestStarted:
			if event.AttemptID == nil || event.TurnID == nil || *event.AttemptID == "" || seen[*event.AttemptID] {
				return ErrResidentWorkerRecoveryBlocked
			}
			seen[*event.AttemptID] = true
			pending[*event.AttemptID] = *event.TurnID
			requests++
		case domain.EventModelResponseFinished:
			if event.AttemptID == nil || event.TurnID == nil {
				return ErrResidentWorkerRecoveryBlocked
			}
			turn, ok := pending[*event.AttemptID]
			if !ok || turn != *event.TurnID {
				return ErrResidentWorkerRecoveryBlocked
			}
			delete(pending, *event.AttemptID)
		case domain.EventOperationStarted:
			var payload struct {
				SideEffectClass string `json:"side_effect_class"`
			}
			if event.OperationID == nil || operations[*event.OperationID] != 0 || json.Unmarshal(event.Payload, &payload) != nil || payload.SideEffectClass != "none" {
				return ErrResidentWorkerRecoveryBlocked
			}
			operations[*event.OperationID] = 1
		case domain.EventOperationSucceeded:
			if event.OperationID == nil || operations[*event.OperationID] != 1 {
				return ErrResidentWorkerRecoveryBlocked
			}
			operations[*event.OperationID] = 2
		case domain.EventToolResultAppended:
			if event.OperationID == nil || operations[*event.OperationID] != 2 {
				return ErrResidentWorkerRecoveryBlocked
			}
			operations[*event.OperationID] = 3
		case domain.EventModelRequestFailed, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled,
			domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventApprovalDenied,
			domain.EventRunResumed, domain.EventRunCancelRequested, domain.EventRunFailed, domain.EventRunCancelled, domain.EventSubagentDelegated,
			domain.EventSubagentCompleted, domain.EventSteeringInputSubmitted, domain.EventSteeringInputConsumed, domain.EventQueueInputSubmitted,
			domain.EventQueueInputConsumed, domain.EventQueueInputCancelled:
			return ErrResidentWorkerRecoveryBlocked
		}
	}
	if len(pending) != 0 || requests == 0 || requests >= limit || (cfg.Budget.MaxTurns > 0 && turns > cfg.Budget.MaxTurns) {
		return ErrResidentWorkerRecoveryBlocked
	}
	for _, state := range operations {
		if state != 3 {
			return ErrResidentWorkerRecoveryBlocked
		}
	}
	_, e = workflowObservedRunVersion(run, events)
	return e
}

// Caller owns original recovery observer and original workflow lock until return.
func (execution workflowExecution) recoverResidentTerminalToProgram(
	ctx context.Context, scope TaskScope, hostID string, selection RuntimeHostSelectedTask,
	owner Task, original *workflow.Snapshot, workflowHead string, workerAttempt workflow.Attempt,
	worker domain.RunProjection, workerEvents []domain.Event, workerCfg config.Config, limit uint64,
	verifyOriginal func(context.Context) error,
) (out ResidentWorkerRecoveryResult, err error) {
	block := func(e error) (ResidentWorkerRecoveryResult, error) {
		return ResidentWorkerRecoveryResult{}, errors.Join(ErrResidentWorkerRecoveryBlocked, e)
	}
	wall, e := workerCfg.WallTime()
	if e != nil {
		return block(e)
	}
	runCtx, cancel := context.WithDeadline(ctx, worker.CreatedAt.Add(wall))
	defer cancel()
	// Original cancellation/ownership drift during the invocation closes the bounded context.
	done := make(chan struct{})
	go func() {
		defer close(done)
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
	defer func() { cancel(); <-done }()
	workerHead := workerEvents[len(workerEvents)-1]
	version, e := workflowObservedRunVersion(worker, workerEvents)
	if e != nil {
		return block(e)
	}
	// This readback runs under the actual workspace lock, including again inside
	// the Program's binding callback. It never creates or reuses Worker Run.
	check := func(checkCtx context.Context, wantSeq uint64, wantHead string, index int) (*workflow.Snapshot, domain.RunProjection, []domain.Event, error) {
		fail := func(e error) (*workflow.Snapshot, domain.RunProjection, []domain.Event, error) {
			return nil, domain.RunProjection{}, nil, errors.Join(ErrResidentWorkerRecoveryBlocked, e)
		}
		if e := checkCtx.Err(); e != nil {
			return fail(e)
		}
		if e := verifyOriginal(checkCtx); e != nil {
			return fail(e)
		}
		fresh, history, e := execution.reloadHistory(checkCtx, original.WorkflowID)
		if e != nil || len(history) == 0 || fresh.LastSeq != wantSeq || history[len(history)-1].EventHash != wantHead || fresh.Paused || fresh.Finished ||
			fresh.ResumeIndex != index || len(fresh.Steps) != 4 || fresh.LastRetry != nil || len(fresh.RequiresReconcile) != 0 {
			return fail(e)
		}
		current, e := execution.taskWorkflowOwner(checkCtx, fresh, execution.definition)
		if e != nil || current.State != task.Active || current.Revision != owner.Revision || !current.WorkflowBinding.Attached {
			return fail(e)
		}
		attempts := fresh.Attempts[taskWorkerStepID]
		if len(attempts) != 1 || attempts[0].RunID != worker.ID || attempts[0].CreationEventID != workerAttempt.CreationEventID {
			return fail(nil)
		}
		a := attempts[0]
		if index == 0 && (a.State != workflow.StepRunning || a.Terminal != nil) ||
			index == 1 && (a.State != workflow.StepSucceeded || a.Terminal == nil || a.Terminal.Sequence != workerHead.Seq || a.Terminal.EventHash != workerHead.EventHash) {
			return fail(nil)
		}
		for _, step := range fresh.Steps[1:] {
			if step.State != workflow.StepPending || len(fresh.Attempts[step.ID]) != 0 || fresh.StepRuns[step.ID] != "" {
				return fail(nil)
			}
		}
		cold, ev, e := execution.loadVersionedStepRun(checkCtx, fresh.SessionID, a)
		if e != nil || len(ev) == 0 || cold.LastSeq != workerHead.Seq || ev[len(ev)-1].EventHash != workerHead.EventHash ||
			cold.ConfigFingerprint != workerCfg.Fingerprint() {
			return fail(e)
		}
		if e = residentTerminalWorkerRecoveryBoundary(ev, cold, workerCfg, limit, time.Now().UTC()); e != nil {
			return fail(e)
		}
		if e = execution.requireWorkflowSubjectVersion(version); e != nil {
			return fail(e)
		}
		if e = enforceAdmissionGate(scope.StateDir, execution.workspaceHash, workerCfg); e != nil {
			return fail(e)
		}
		if e = verifyOriginal(checkCtx); e != nil {
			return fail(e)
		}
		return fresh, cold, ev, checkCtx.Err()
	}
	// Workspace lock protects both active Task revision and actual durable terminal
	// check across the existing terminal settlement. Program boot will reacquire it.
	workspaceLease, e := acquireWorkspaceLock(scope.StateDir, execution.workspaceHash)
	if e != nil {
		return block(e)
	}
	var settled bool
	e = func() (innerErr error) {
		defer func() { innerErr = errors.Join(innerErr, workspaceLease.Release()) }()
		_, fresh, events, e := check(runCtx, original.LastSeq, workflowHead, 0)
		if e != nil {
			return e
		}
		out = ResidentWorkerRecoveryResult{HostID: hostID, WorkspaceHash: execution.workspaceHash, Selection: selection, RunID: worker.ID, WorkflowSequence: original.LastSeq, RunPhase: worker.Phase(), Status: "unconfirmed"}
		e = execution.settleVersionedAttempt(runCtx, original.WorkflowID, execution.definition.Nodes[0], workerAttempt, fresh, events, nil)
		settled = e == nil
		return e
	}()
	if e != nil {
		if out.Status == "" {
			return block(e)
		}
		return out, e
	}
	if !settled {
		return out, ErrResidentWorkerRecoveryBlocked
	}
	next, history, e := execution.reloadHistory(runCtx, original.WorkflowID)
	if e != nil || len(history) == 0 || next.LastSeq != original.LastSeq+1 || history[len(history)-1].PrevHash != workflowHead ||
		history[len(history)-1].Type != workflow.EventStepFinished {
		return out, errors.Join(ErrResidentWorkerRecoveryBlocked, e)
	}
	out.WorkflowSequence = next.LastSeq
	nextHead := history[len(history)-1].EventHash
	if _, _, _, e = check(runCtx, next.LastSeq, nextHead, 1); e != nil {
		return out, e
	}
	program := execution.definition.Nodes[1]
	cfg, e := workflowConfiguredNode(scope.Config, execution.definition, program)
	if e != nil || !residentProgramAskConfig(scope.Config, execution.definition) {
		return out, ErrResidentWorkerRecoveryBlocked
	}
	// startVersionedStepRun calls this immediately before its StepStarted CAS,
	// within the actual original Boot workspace lock. No new authority/claim.
	reserve := func(a workflow.StepStartedPayload) error {
		if a.StepID != taskProgramStepID || a.Attempt != 1 || a.ConfigFingerprint != cfg.Fingerprint() {
			return ErrResidentWorkerRecoveryBlocked
		}
		_, _, _, e := check(runCtx, next.LastSeq, nextHead, 1)
		return e
	}
	runErr := execution.startVersionedStepRun(runCtx, next, program, cfg, reserve)
	queryCtx, queryCancel := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer queryCancel()
	final, e := execution.reload(queryCtx, original.WorkflowID)
	if e != nil || len(final.Attempts[taskProgramStepID]) != 1 || len(final.Attempts[taskWorkerStepID]) != 1 ||
		final.Attempts[taskWorkerStepID][0].Terminal == nil || final.Attempts[taskWorkerStepID][0].Terminal.EventHash != workerHead.EventHash ||
		len(final.Attempts[taskReviewStepID]) != 0 || len(final.Attempts["accept"]) != 0 {
		return out, errors.Join(runErr, e)
	}
	a := final.Attempts[taskProgramStepID][0]
	observed, events, e := execution.loadVersionedStepRun(queryCtx, final.SessionID, a)
	if e != nil || len(events) == 0 {
		return out, errors.Join(runErr, e)
	}
	out.WorkflowSequence = final.LastSeq
	out.ProgramRunID, out.ProgramPhase = observed.ID, observed.Phase()
	var waiting *ports.WaitingApprovalError
	if !errors.As(runErr, &waiting) || observed.PendingApproval == nil || observed.Phase() != "waiting_approval" ||
		waiting.RunID != observed.ID || waiting.OperationID != observed.PendingApproval.OperationID || waiting.Fingerprint != observed.PendingApproval.Fingerprint {
		return out, errors.Join(ErrResidentWorkerRecoveryBlocked, runErr)
	}
	for _, event := range events {
		if event.Type == domain.EventModelRequestStarted || event.Type == domain.EventOperationStarted || event.Type == domain.EventApprovalGranted || event.Type == domain.EventApprovalGrantedBoundedV1 {
			return out, errors.Join(ErrResidentWorkerRecoveryBlocked, runErr)
		}
	}
	out.Status = "returned"
	return out, runErr
}
