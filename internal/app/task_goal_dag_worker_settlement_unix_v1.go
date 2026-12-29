//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"
)

func goalDAGWorkerColdPinV1(child goalDAGObservedScopeV1) (out goalDAGWorkerJournalPinsV1, err error) {
	path := goalDAGWorkerJournalPathV1(child)
	db, e := goalDAGWorkerJournalObjectV1(child)
	if e != nil {
		return out, e
	}
	check := func(i os.FileInfo) bool {
		stat, ok := i.Sys().(*syscall.Stat_t)
		return ok && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1 && i.Mode().IsRegular() && i.Mode().Perm()&0022 == 0
	}
	if !check(db) {
		return out, ErrTaskConflict
	}
	if _, e = os.Lstat(path + "-journal"); !os.IsNotExist(e) {
		return out, ErrTaskConflict
	}
	side := func(suffix string, size int64) (os.FileInfo, error) {
		i, e := os.Lstat(path + suffix)
		if os.IsNotExist(e) {
			return nil, nil
		}
		if e != nil || !check(i) || i.Size() != size {
			return nil, ErrTaskConflict
		}
		return i, nil
	}
	wal, e := side("-wal", 0)
	if e != nil {
		return out, e
	}
	shm, e := side("-shm", 32768)
	if e != nil || (wal == nil) != (shm == nil) {
		return out, ErrTaskConflict
	}
	return goalDAGWorkerJournalPinsV1{db, wal, shm}, nil
}
func (p goalDAGWorkerJournalPinsV1) unchanged(child goalDAGObservedScopeV1) bool {
	now, e := goalDAGWorkerColdPinV1(child)
	if e != nil {
		return false
	}
	same := func(a, b os.FileInfo) bool {
		if a == nil || b == nil {
			return a == nil && b == nil
		}
		return sameExperienceFileV1(a, b)
	}
	return same(p.db, now.db) && same(p.wal, now.wal) && same(p.shm, now.shm)
}

// Recheck the original live authority without reopening execution permission.
// p.live() intentionally remains false after dispatch (no new model send).
func (c *goalDAGWorkerCompletionV1) recheckAuthority(ctx context.Context, service Service) error {
	p := c.permit
	if p == nil || p.self != p || !p.exactWorkerConfig() || p.token == nil || !p.token.coordinatesValid() || p.token.witness.phase.Load() != goalDAGLiveSettlingWorkerV1 {
		return ErrTaskConflict
	}
	if e := service.verifyGoalDAGPreparationParentV1(ctx, goalDAGLiveParentPinV1(p.token.witness), p.plan, p.node, true); e != nil {
		return e
	}
	if e := p.child.recheck(); e != nil {
		return e
	}
	current, assigned, e := tasksqlite.ReadColdTask(ctx, p.child.scope.databasePath(p.child.hash), p.node.TaskID)
	if e != nil || len(assigned) != 0 || !reflect.DeepEqual(current, p.current) || current.ValidateSchema() != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	original := current
	original.SchemaVersion = task.SchemaVersion
	original.Revision = current.WorkflowBinding.GoalDAGClaim.ChildTaskRevision
	original.UpdatedAt = current.WorkflowBinding.GoalDAGClaim.ChildUpdatedAt
	original.WorkflowBinding = nil
	if e = goalDAGPreparationCheckPlanV1(ctx, p.child, p.node, original); e != nil {
		return e
	}
	raw, e := goalDAGAttachmentDefinitionBytesV1(p.child, current)
	if e != nil || !bytes.Equal(raw, p.definitionJSON) {
		return errors.Join(ErrTaskConflict, e)
	}
	if !c.journalPin.unchanged(p.child) {
		return ErrTaskConflict
	}
	return nil
}

func (c *goalDAGWorkerCompletionV1) recheck(ctx context.Context, service Service) error {
	if e := c.recheckAuthority(ctx, service); e != nil {
		return e
	}
	return c.permit.checkBoundChain(ctx, c.started)
}

func (service Service) settleGoalDAGWorkerCompletionV1(ctx context.Context, c *goalDAGWorkerCompletionV1) (workflow.Event, error) {
	var zero workflow.Event
	if c == nil || c.self != c || c.permit == nil || c.permit.token == nil || c.permit.token.witness == nil || !c.permit.token.witness.phase.CompareAndSwap(goalDAGLiveWorkerConsumedV1, goalDAGLiveSettlingWorkerV1) {
		return zero, ErrTaskConflict
	}
	p := c.permit
	defer p.token.witness.phase.CompareAndSwap(goalDAGLiveSettlingWorkerV1, goalDAGLiveSettlementConsumedV1)
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	child := p.child
	state, hash := child.scope.StateDir, child.hash
	wl, e := lockWorkflowInstance(state, hash, p.created.WorkflowID)
	if e != nil {
		return zero, e
	}
	defer wl.Release()
	cl, e := acquireWorkspaceLock(state, hash)
	if e != nil {
		return zero, e
	}
	defer cl.Release()
	if e = rejectResidentMiniMaxReservedMutationV1(state); e != nil {
		return zero, e
	}
	if e = c.recheck(ctx, service); e != nil {
		return zero, e
	}
	j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, goalDAGWorkerJournalPathV1(child), c.journalPin.db)
	if e != nil {
		return zero, e
	}
	attempt := workflow.Attempt{Number: 1, RunID: p.token.coords.RunID, CreationEventID: p.token.coords.CreationEventID, ConfigFingerprint: p.cfg.Fingerprint(), State: workflow.StepSucceeded, Terminal: &c.terminal}
	run, events, e := readWorkflowAttempt(ctx, j, hash, p.token.coords.SessionID, attempt)
	e = errors.Join(e, j.Close())
	if e != nil || run.State != domain.RunCompleted || run.Workspace != child.scope.Workspace || len(events) == 0 || events[len(events)-1].Type != domain.EventRunCompleted {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = requireFileEditOnlyWorkerAttempt(p.cfg, attempt, events); e != nil {
		return zero, e
	}
	root := manifestArtifactRoot(state, hash)
	pins, e := experienceArtifactsV1(events, root)
	if e != nil {
		return zero, e
	}
	if e = checkRunArtifactReferences(events, state, hash); e != nil {
		return zero, e
	}
	output, e := contract.EncodeRedactedJSON(workflowRunOutput{RunID: run.ID, Response: boundWorkflowOutput(run.LastAssistantMessage, workflowOutputMaxBytes), Truncated: len(run.LastAssistantMessage) > workflowOutputMaxBytes})
	if e != nil {
		return zero, e
	}
	// Store native bounded output only after original run, Task, policy and all
	// declared artifacts were verified. An orphan output on failure is not a receipt.
	if e = c.recheck(ctx, service); e != nil || !experienceArtifactsUnchangedV1(pins) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	// Refuse aliases before artifact Store.Put can create or chmod paths.
	expectedDigest := fmt.Sprintf("%x", sha256.Sum256(output))
	for _, dir := range []string{root, filepath.Join(root, "sha256"), filepath.Join(root, "sha256", expectedDigest[:2])} {
		info, e := os.Lstat(dir)
		if os.IsNotExist(e) && dir != root {
			continue
		}
		resolved, re := filepath.EvalSymlinks(dir)
		if e != nil || re != nil || !info.IsDir() || resolved != dir {
			return zero, errors.Join(ErrTaskConflict, e, re)
		}
	}
	prospective := filepath.Join(root, "sha256", expectedDigest[:2], expectedDigest)
	if _, e := os.Lstat(prospective); !os.IsNotExist(e) {
		i, e := experienceArtifactFileV1(prospective)
		if e != nil || !experienceArtifactHashV1(prospective, i) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
	}
	store := artifact.Store{Root: root, MaxBytes: 256 * 1024}
	ref, e := store.Put(output, "application/json")
	if e != nil {
		return zero, e
	}
	raw, e := store.OpenBounded(ref, 256*1024)
	if e != nil || !bytes.Equal(output, raw) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	digest := strings.TrimPrefix(ref.SHA256, "sha256:")
	if len(digest) != 64 {
		return zero, ErrTaskConflict
	}
	outputPath := filepath.Join(root, "sha256", digest[:2], digest)
	outputPin, e := experienceArtifactFileV1(outputPath)
	if e != nil || !experienceArtifactHashV1(outputPath, outputPin) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	body, e := canonicaljson.Marshal(workflow.StepFinishedPayload{StepID: taskWorkerStepID, State: workflow.StepSucceeded, Attempt: 1, Output: workflow.StepIO{Ref: ref.SHA256, SHA: ref.SHA256, Summary: "run " + string(run.ID)}, Terminal: &c.terminal})
	if e != nil {
		return zero, e
	}
	path := workflowDBPath(state, hash)
	info, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, child.databaseFiles[1]) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = c.recheck(ctx, service); e != nil || !experienceArtifactsUnchangedV1(pins) || !experienceArtifactHashV1(outputPath, outputPin) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	done, e := workflowsqlite.AppendGoalDAGClaimWorkerFinishedV1(ctx, path, info, workflowsqlite.ColdWorkflowHeadV1{Sequence: 2, EventHash: c.started.EventHash}, workflow.EventDraft{WorkflowID: p.created.WorkflowID, WorkspaceHash: hash, Type: workflow.EventStepFinished, Payload: body, OccurredAt: time.Now().UTC()}, p.definitionJSON, events, raw)
	if e != nil {
		return done, e
	}
	// A durable seq3 is a fact, not a launch permit or acceptance. Recheck the
	// actual output and journal pins after append; failures are unconfirmed HOLD.
	if e = c.recheckAuthority(ctx, service); e != nil || !experienceArtifactsUnchangedV1(pins) || !experienceArtifactHashV1(outputPath, outputPin) {
		return done, errors.Join(ErrTaskConflict, e)
	}
	return done, nil
}

func (service Service) dispatchAndSettleGoalDAGWorkerV1(ctx context.Context, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, token *goalDAGAttachTokenV1, onEvent EventSink) (out goalDAGWorkerSettlementOutcomeV1, err error) {
	return service.dispatchAndSettleGoalDAGWorkerWithSuccessorV1(ctx, plan, item, token, onEvent, false)
}

func (service Service) dispatchAndSettleGoalDAGWorkerForProgramV1(ctx context.Context, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, token *goalDAGAttachTokenV1, onEvent EventSink) (goalDAGWorkerSettlementOutcomeV1, error) {
	return service.dispatchAndSettleGoalDAGWorkerWithSuccessorV1(ctx, plan, item, token, onEvent, true)
}

func (service Service) dispatchAndSettleGoalDAGWorkerWithSuccessorV1(ctx context.Context, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, token *goalDAGAttachTokenV1, onEvent EventSink, permitSuccessor bool) (out goalDAGWorkerSettlementOutcomeV1, err error) {
	out.Worker, err = service.dispatchGoalDAGFirstWorkerWithCompletionV1(ctx, plan, item, token, onEvent, true)
	if err != nil || !out.Worker.RunObserved || out.Worker.RunPhase != "completed" || out.Worker.completion == nil {
		return out, errors.Join(ErrTaskConflict, err)
	}
	completion := out.Worker.completion
	out.Finished, err = service.settleGoalDAGWorkerCompletionV1(ctx, completion)
	out.Settled = err == nil
	if out.Settled && permitSuccessor {
		// Never revive a consumed or unconfirmed attempt. The old settlement-only
		// route deliberately leaves the original token permanently consumed.
		if ctx.Err() != nil || !token.witness.grant.active(time.Now().UTC()) || out.Finished.Seq != 3 || out.Finished.Type != workflow.EventStepFinished || !token.witness.phase.CompareAndSwap(goalDAGLiveSettlementConsumedV1, goalDAGLiveWorkerSettledV1) {
			err = ErrTaskConflict
		} else {
			next := &goalDAGWorkerSettledV1{completion: completion, finished: out.Finished}
			next.self = next
			out.settled = next
		}
	}
	// No witness escapes the same invocation wrapper.
	out.Worker.completion = nil
	return out, err
}
