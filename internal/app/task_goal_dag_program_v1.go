//go:build darwin || linux

// 原已结算 Worker 的同次活体 Program 首启，只到固定验证 Ask，不批准或执行命令。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/policy"
)

const goalDAGLiveProgramStartingV1 uint32 = goalDAGLiveWorkerSettledV1 + 1
const goalDAGLiveProgramConsumedV1 uint32 = goalDAGLiveWorkerSettledV1 + 2
const goalDAGProgramTaskV1 = "工作流固定命令：program"

type goalDAGProgramOutcomeV1 struct {
	WorkflowID                   workflow.ID
	RunID                        domain.RunID
	CreationEventID              string
	AttemptRecorded, RunObserved bool
	Started                      workflow.Event
	RunPhase                     string
	OperationID                  domain.OperationID
	ApprovalFingerprint          string
}

type goalDAGProgramPermitV1 struct {
	self                                     *goalDAGProgramPermitV1
	settled                                  *goalDAGWorkerSettledV1
	worker                                   *goalDAGFirstWorkerPermitV1
	ctx                                      context.Context
	service                                  Service
	runID                                    domain.RunID
	creationID                               string
	lockInfo                                 os.FileInfo
	cfg                                      config.Config
	plan                                     workflowScriptPlan
	planJSON                                 []byte
	subject                                  string
	deps                                     []workflow.Dependency
	workerEvents                             []domain.Event
	workerOutput                             []byte
	sourcePins                               map[string]os.FileInfo
	started, bootUsed, factoryUsed, bindUsed atomic.Bool
	programStarted                           workflow.Event
}

func (p *goalDAGProgramPermitV1) live() bool {
	return p != nil && p.self == p && p.settled != nil && p.settled.self == p.settled && p.settled.completion != nil && p.settled.completion.self == p.settled.completion && p.worker != nil && p.worker.self == p.worker && p.worker == p.settled.completion.permit && p.worker.token != nil && p.worker.token.coordinatesValid() && p.worker.token.witness != nil && p.worker.token.witness.self == p.worker.token.witness && p.worker.token.witness.phase.Load() == goalDAGLiveProgramStartingV1
}
func (p *goalDAGProgramPermitV1) optionsMatch(o RunOptions) bool {
	if !p.live() || !p.worker.exactWorkerConfig() || !reflect.DeepEqual(o.Config, p.cfg) || o.workflowScript == nil || o.Acceptance == nil || !reflect.DeepEqual(*o.workflowScript, p.plan) || p.plan.Acceptance == nil || !reflect.DeepEqual(*o.Acceptance, *p.plan.Acceptance) {
		return false
	}
	l := o.workflowLink
	w := p.worker
	return l != nil && l.WorkflowID == string(w.created.WorkflowID) && l.StepID == taskProgramStepID && l.MaxModelRequests == w.snapshot.GoalDAGClaimIntent.MaxModelRequests && l.GoalWorkerMemoryIntent == nil && l.ManualSkillStartIntent == nil && l.ManualSkillReferenceStartIntent == nil &&
		o.Task == goalDAGProgramTaskV1 && o.PreassignedRunID == p.runID && o.SessionID == w.token.coords.SessionID && o.PrevRunID == w.token.coords.RunID && o.Workspace == w.child.scope.Workspace && o.StateDir == w.child.scope.StateDir && o.DisableUserInstructions &&
		o.ParentRunID == "" && len(o.ParentTools) == 0 && o.PriorContext == "" && o.PriorContextRef == nil && o.ForkSource == nil && !o.RequireSessionTail && o.Steering == nil && o.builderParallelRoot == nil && o.taskParallelV2 == nil && o.sideAdmissionStateDir == nil && !o.personalMemoryContext
}
func (p *goalDAGProgramPermitV1) beginRun(o RunOptions, bound bool) bool {
	return bound && p.optionsMatch(o) && p.started.CompareAndSwap(false, true)
}

func (p *goalDAGProgramPermitV1) checkChain(ctx context.Context, after bool) (workflowsqlite.ColdWorkflowChainV1, error) {
	var zero workflowsqlite.ColdWorkflowChainV1
	if !p.live() {
		return zero, ErrTaskConflict
	}
	w := p.worker
	child := w.child
	path := workflowDBPath(child.scope.StateDir, child.hash)
	info, e := os.Lstat(path)
	if e != nil || len(child.databaseFiles) != 2 || !os.SameFile(info, child.databaseFiles[1]) || info.Mode() != child.databaseFiles[1].Mode() {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	head := workflowsqlite.ColdWorkflowHeadV1{Sequence: 3, EventHash: p.settled.finished.EventHash}
	count := 3
	if after {
		head = workflowsqlite.ColdWorkflowHeadV1{Sequence: 4, EventHash: p.programStarted.EventHash}
		count = 4
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, child.hash, w.created.WorkflowID, &head)
	if e != nil || len(chain.Events) != count || chain.Snapshot == nil || chain.Snapshot.GoalDAGClaimIntent == nil || !reflect.DeepEqual(chain.Events[0], w.created) || !reflect.DeepEqual(chain.Events[1], p.settled.completion.started) || !reflect.DeepEqual(chain.Events[2], p.settled.finished) || (after && !reflect.DeepEqual(chain.Events[3], p.programStarted)) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return chain, nil
}

func (p *goalDAGProgramPermitV1) authority(ctx context.Context, after bool) error {
	if !p.live() || !p.worker.exactWorkerConfig() {
		return ErrTaskConflict
	}
	w := p.worker
	child := w.child
	live := w.token.witness
	if e := p.service.verifyGoalDAGPreparationParentV1(ctx, goalDAGLiveParentPinV1(live), w.plan, w.node, true); e != nil {
		return e
	}
	if e := child.recheck(); e != nil {
		return e
	}
	current, assigned, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), w.node.TaskID)
	if e != nil || len(assigned) != 0 || !reflect.DeepEqual(current, w.current) || current.ValidateSchema() != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	original := current
	original.SchemaVersion = task.SchemaVersion
	original.Revision = current.WorkflowBinding.GoalDAGClaim.ChildTaskRevision
	original.UpdatedAt = current.WorkflowBinding.GoalDAGClaim.ChildUpdatedAt
	original.WorkflowBinding = nil
	if e = goalDAGPreparationCheckPlanV1(ctx, child, w.node, original); e != nil {
		return e
	}
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, current)
	if e != nil || !bytes.Equal(raw, w.definitionJSON) {
		return errors.Join(ErrTaskConflict, e)
	}
	cfg, e := workflowConfiguredNode(child.scope.Config, &w.definition, w.definition.Nodes[1])
	if e != nil || !reflect.DeepEqual(cfg, p.cfg) || cfg.Fingerprint() != p.cfg.Fingerprint() || cfg.Policy.Exec != "ask" || cfg.Telemetry.Enabled || len(cfg.Verification.Commands) == 0 {
		return errors.Join(ErrTaskConflict, e)
	}
	if p.sourcePins != nil && !experienceArtifactsUnchangedV1(p.sourcePins) {
		return ErrTaskConflict
	}
	if p.subject != "" {
		if e = requireObservedWorkflowVersion(child.scope.Workspace, p.cfg, p.subject); e != nil {
			return e
		}
	}
	if _, e = p.checkChain(ctx, after); e != nil {
		return e
	}
	return nil
}

func (p *goalDAGProgramPermitV1) coldJournalUnchanged() bool {
	if !p.live() {
		return false
	}
	orig := p.settled.completion.journalPin
	now, e := goalDAGWorkerColdPinV1(p.worker.child)
	if e != nil {
		return false
	}
	same := func(a, b os.FileInfo) bool {
		if a == nil || b == nil {
			return a == nil && b == nil
		}
		return sameExperienceFileV1(a, b)
	}
	return same(orig.db, now.db) && same(orig.wal, now.wal) && same(orig.shm, now.shm)
}
func (p *goalDAGProgramPermitV1) journalObject() bool {
	current, e := goalDAGWorkerJournalObjectV1(p.worker.child)
	orig := p.settled.completion.journalPin.db
	return e == nil && orig != nil && os.SameFile(current, orig) && current.Mode() == orig.Mode()
}
func (p *goalDAGProgramPermitV1) readWorker(ctx context.Context, j ports.Journal, after bool) (domain.RunProjection, []domain.Event, error) {
	var zero domain.RunProjection
	w := p.worker
	child := w.child
	if !p.journalObject() {
		return zero, nil, fmt.Errorf("Program original Journal identity: %w", ErrTaskConflict)
	}
	l, ok := j.(ports.RunLister)
	if !ok {
		return zero, nil, ErrTaskConflict
	}
	ids, e := l.RunIDs(ctx)
	want := []domain.RunID{w.token.coords.RunID}
	if after {
		want = append(want, p.runID)
		slices.Sort(want)
	}
	if e != nil || !slices.Equal(ids, want) {
		return zero, nil, fmt.Errorf("Program original Journal Run set: %w", errors.Join(ErrTaskConflict, e))
	}
	a := workflow.Attempt{Number: 1, RunID: w.token.coords.RunID, CreationEventID: w.token.coords.CreationEventID, ConfigFingerprint: w.cfg.Fingerprint(), State: workflow.StepSucceeded, Terminal: &p.settled.completion.terminal}
	run, events, e := readWorkflowAttempt(ctx, j, child.hash, w.token.coords.SessionID, a)
	if e != nil || run.State != domain.RunCompleted || run.Workspace != child.scope.Workspace || run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil || len(run.Children) != 0 || run.PendingApproval != nil || run.PendingOperation != nil || len(events) == 0 || events[len(events)-1].Type != domain.EventRunCompleted || requireFileEditOnlyWorkerAttempt(w.cfg, a, events) != nil {
		return zero, nil, fmt.Errorf("Program original Worker projection: %w", errors.Join(ErrTaskConflict, e))
	}
	if p.workerEvents != nil && !reflect.DeepEqual(p.workerEvents, events) {
		return zero, nil, fmt.Errorf("Program original Worker event chain drift: %w", ErrTaskConflict)
	}
	for _, ev := range events {
		if ev.EventID == p.creationID {
			return zero, nil, ErrTaskConflict
		}
	}
	if e = checkRunArtifactReferences(events, child.scope.StateDir, child.hash); e != nil {
		return zero, nil, e
	}
	frozen, e := readFrozenRunConfig(events, child.scope.StateDir, child.hash)
	if e != nil {
		return zero, nil, e
	}
	if e = contract.ValidateFrozenRunConfig(events, frozen); e != nil {
		return zero, nil, e
	}
	subject, e := workflowObservedRunVersion(run, events)
	if e != nil || !contract.ValidEvidenceDigest(subject) || (p.subject != "" && p.subject != subject) {
		return zero, nil, errors.Join(ErrTaskConflict, e)
	}
	return run, events, nil
}

// Private Boot path locks the exact existing child first, then opens only the
// original current native Journal (no create/migrate or shared-lock path).
func (p *goalDAGProgramPermitV1) openBootJournal(workspace, state, hash string, cfg config.Config) (*journalsqlite.Journal, *lock.Lock, error) {
	if !p.live() || !p.started.Load() || !p.bootUsed.CompareAndSwap(false, true) || !reflect.DeepEqual(cfg, p.cfg) || workspace != p.worker.child.scope.Workspace || state != p.worker.child.scope.StateDir || hash != p.worker.child.hash || p.lockInfo == nil {
		return nil, nil, ErrTaskConflict
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(state, hash), p.lockInfo)
	if e != nil {
		return nil, nil, e
	}
	fail := func(e error) (*journalsqlite.Journal, *lock.Lock, error) {
		return nil, nil, errors.Join(e, lease.Release())
	}
	if !p.coldJournalUnchanged() {
		return fail(fmt.Errorf("Program existing cold Journal drift: %w", ErrTaskConflict))
	}
	if e = p.authority(p.ctx, false); e != nil {
		return fail(fmt.Errorf("Program Boot authority: %w", e))
	}
	j, e := journalsqlite.OpenExistingReadWriteContext(p.ctx, goalDAGWorkerJournalPathV1(p.worker.child), p.settled.completion.journalPin.db)
	if e != nil {
		return fail(fmt.Errorf("Program existing Journal open: %w", e))
	}
	if _, _, e = p.readWorker(p.ctx, j, false); e != nil {
		return fail(errors.Join(e, j.Close()))
	}
	return j, lease, nil
}

func (p *goalDAGProgramPermitV1) checkSession(ctx context.Context, boot *Boot, o RunOptions) error {
	if !p.optionsMatch(o) || !p.started.Load() || !p.bootUsed.Load() || boot == nil || boot.WorkspaceHash != p.worker.child.hash {
		return ErrTaskConflict
	}
	// Exact single terminal Worker root plus frozen contract, no extra ancestor,
	// same session, no fork. Avoid generic decision-only ReadOnly opening WAL.
	_, _, e := p.readWorker(ctx, boot.Journal, false)
	if e != nil {
		return e
	}
	return p.authority(ctx, false)
}

type goalDAGProgramNoTransportV1 struct{}

func (goalDAGProgramNoTransportV1) Stream(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error {
	return ErrWorkflowRunControlled
}

func (p *goalDAGProgramPermitV1) beforeAsk(ctx context.Context, boot *Boot, first domain.Event) error {
	if !p.live() || !p.bindUsed.Load() || boot == nil || first.RunID != p.runID || first.EventID != p.creationID || first.WorkspaceHash != p.worker.child.hash || first.Type != domain.EventRunCreated {
		return ErrTaskConflict
	}
	if e := p.authority(ctx, true); e != nil {
		return e
	}
	if _, _, e := p.readWorker(ctx, boot.Journal, true); e != nil {
		return e
	}
	events, e := boot.Journal.Load(ctx, p.runID)
	if e != nil || len(events) != 2 || !reflect.DeepEqual(events[0], first) || events[1].Type != domain.EventRunStarted {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = p.validateCreated(boot, events[0].Payload); e != nil {
		return e
	}
	commands, e := verificationCommands(p.cfg.Verification)
	if e != nil || len(commands) == 0 || boot.Gate == nil || boot.Gate.ExecMode != policy.Ask || !reflect.DeepEqual(commands, boot.Verification) {
		return errors.Join(ErrTaskConflict, e)
	}
	return requireWorkflowVerificationVersion(boot, p.subject)
}
func (p *goalDAGProgramPermitV1) validateCreated(boot *Boot, raw []byte) error {
	var d struct {
		domain.RunCreatedPayload
		TaskRef                  *contract.Ref `json:"task_ref"`
		WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	w := p.worker
	if e := json.Unmarshal(raw, &d); e != nil {
		return fmt.Errorf("Program created payload decode: %w", e)
	}
	if d.Workspace != w.child.scope.Workspace || d.Task != goalDAGProgramTaskV1 {
		return fmt.Errorf("Program created subject identity: %w", ErrTaskConflict)
	}
	if d.SessionID != w.token.coords.SessionID || d.PrevRunID != w.token.coords.RunID || d.ParentRunID != "" || d.ForkSource != nil {
		return fmt.Errorf("Program created session identity: %w", ErrTaskConflict)
	}
	if d.ConfigFingerprint != p.cfg.Fingerprint() || d.WorkflowMaxModelRequests != 0 {
		return fmt.Errorf("Program created config or request limit: %w", ErrTaskConflict)
	}
	if d.TaskRef == nil || d.TaskRef.MediaType != goalDAGProgramPlanMediaTypeV1 {
		return fmt.Errorf("Program created artifact media: %w", ErrTaskConflict)
	}
	linked, e := boot.Artifacts.OpenBounded(*d.TaskRef, workflowScriptPlanMaxBytes)
	if e != nil || int64(len(linked)) != d.TaskRef.Bytes {
		return fmt.Errorf("Program created artifact physical content: %w", errors.Join(ErrTaskConflict, e))
	}
	if !bytes.Equal(linked, p.planJSON) {
		return fmt.Errorf("Program created artifact exact plan bytes: %w", ErrTaskConflict)
	}
	return nil
}

// Same-invocation successful Worker settlement is the only source of Program
// authority. The exact token is consumed before locks or side effects.
func (service Service) dispatchGoalDAGProgramV1(ctx context.Context, s *goalDAGWorkerSettledV1, onEvent EventSink) (out goalDAGProgramOutcomeV1, retErr error) {
	if s == nil || s.self != s || s.completion == nil || s.completion.self != s.completion || s.completion.permit == nil || s.completion.permit.token == nil || s.completion.permit.token.witness == nil || !s.completion.permit.token.witness.phase.CompareAndSwap(goalDAGLiveWorkerSettledV1, goalDAGLiveProgramStartingV1) {
		return out, ErrTaskConflict
	}
	w := s.completion.permit
	defer w.token.witness.phase.CompareAndSwap(goalDAGLiveProgramStartingV1, goalDAGLiveProgramConsumedV1)
	if ctx == nil || ctx.Err() != nil || len(w.definition.Nodes) != 4 || w.definition.Verification == nil {
		return out, ErrTaskConflict
	}
	ctx, cancel := context.WithDeadline(ctx, w.token.witness.grant.Decision.ExpiresAt)
	defer cancel()
	child := w.child
	p := &goalDAGProgramPermitV1{settled: s, worker: w, ctx: ctx, service: service, runID: domain.NewRunID(), creationID: domain.NewID("evt")}
	p.self = p
	out.WorkflowID = w.created.WorkflowID
	out.RunID = p.runID
	out.CreationEventID = p.creationID
	wl, e := lockWorkflowInstance(child.scope.StateDir, child.hash, out.WorkflowID)
	if e != nil {
		return out, e
	}
	defer wl.Release()
	lockPath := workspaceLockPath(child.scope.StateDir, child.hash)
	p.lockInfo, e = os.Lstat(lockPath)
	if e != nil {
		return out, e
	}
	cl, e := lock.AcquireExistingPinned(lockPath, p.lockInfo)
	if e != nil {
		return out, e
	}
	e = func() error {
		if !p.live() || !p.coldJournalUnchanged() {
			return ErrTaskConflict
		}
		if e := rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir); e != nil {
			return e
		}
		cfg, e := workflowConfiguredNode(child.scope.Config, &w.definition, w.definition.Nodes[1])
		if e != nil || cfg.Policy.Exec != "ask" || cfg.Telemetry.Enabled || len(cfg.Verification.Commands) == 0 {
			return errors.Join(ErrTaskConflict, e)
		}
		p.cfg = cfg
		if e = p.authority(ctx, false); e != nil {
			return e
		}
		j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, goalDAGWorkerJournalPathV1(child), s.completion.journalPin.db)
		if e != nil {
			return e
		}
		run, events, e := p.readWorker(ctx, j, false)
		e = errors.Join(e, j.Close())
		if e != nil {
			return e
		}
		p.workerEvents = events
		p.subject, e = workflowObservedRunVersion(run, events)
		if e != nil {
			return e
		}
		chain, e := p.checkChain(ctx, false)
		if e != nil {
			return e
		}
		p.deps, e = chain.Snapshot.Dependencies(1)
		if e != nil || len(p.deps) != 1 || p.deps[0].StepID != taskWorkerStepID {
			return errors.Join(ErrTaskConflict, e)
		}
		root := manifestArtifactRoot(child.scope.StateDir, child.hash)
		p.sourcePins, e = experienceArtifactsV1(events, root)
		if e != nil {
			return e
		}
		ref := p.deps[0].Output.Ref
		digest := strings.TrimPrefix(ref, "sha256:")
		if len(digest) != 64 || ref != p.deps[0].Output.SHA || !validResidentDigest(ref) {
			return ErrTaskConflict
		}
		path := filepath.Join(root, "sha256", digest[:2], digest)
		info, e := experienceArtifactFileV1(path)
		if e != nil || !experienceArtifactHashV1(path, info) {
			return errors.Join(ErrTaskConflict, e)
		}
		p.sourcePins[path] = info
		p.workerOutput, e = (&artifact.Store{Root: root}).OpenBounded(contract.Ref{SHA256: ref, Bytes: info.Size(), MediaType: "application/json"}, 256*1024)
		if e != nil {
			return e
		}
		a := w.definition.Verification.Clone()
		p.plan = workflowScriptPlan{Version: workflowScriptPlanVersion, Kind: workflowVerifyPlanKind, WorkflowID: string(out.WorkflowID), StepID: taskProgramStepID, Acceptance: &a, SubjectVersion: p.subject}
		p.planJSON, e = contract.EncodeRedactedJSON(p.plan)
		if e != nil {
			return e
		}
		if !p.coldJournalUnchanged() {
			return ErrTaskConflict
		}
		return p.authority(ctx, false)
	}()
	e = errors.Join(e, cl.Release())
	if e != nil {
		return out, fmt.Errorf("Program cold preflight: %w", e)
	}
	service.goalDAGProgramBoot = p
	service.NewProvider = func(c config.Config) (ports.Provider, error) {
		if !p.live() || !p.bootUsed.Load() || !p.factoryUsed.CompareAndSwap(false, true) || !reflect.DeepEqual(c, p.cfg) {
			return nil, ErrTaskConflict
		}
		if e := p.authority(ctx, false); e != nil {
			return nil, e
		}
		return goalDAGProgramNoTransportV1{}, nil
	}
	options := RunOptions{Task: goalDAGProgramTaskV1, Workspace: child.scope.Workspace, StateDir: child.scope.StateDir, Config: p.cfg, SessionID: w.token.coords.SessionID, PrevRunID: w.token.coords.RunID, PreassignedRunID: p.runID, DisableUserInstructions: true, OnEvent: onEvent, workflowLink: &workflowRunLink{WorkflowID: string(out.WorkflowID), StepID: taskProgramStepID, MaxModelRequests: w.snapshot.GoalDAGClaimIntent.MaxModelRequests}, goalDAGProgram: p}
	bind := func(boot *Boot, draft *domain.EventDraft) error {
		if !p.live() || !p.started.Load() || !p.bootUsed.Load() || !p.factoryUsed.Load() || !p.bindUsed.CompareAndSwap(false, true) || boot == nil || draft == nil || draft.RunID != p.runID || draft.EventID != "" || draft.Type != domain.EventRunCreated || draft.WorkspaceHash != child.hash || !reflect.DeepEqual(boot.Config, p.cfg) {
			return fmt.Errorf("Program native binder identity: %w", ErrTaskConflict)
		}
		if e := p.authority(ctx, false); e != nil {
			return fmt.Errorf("Program bind authority: %w", e)
		}
		if _, _, e := p.readWorker(ctx, boot.Journal, false); e != nil {
			return e
		}
		if e := p.validateCreated(boot, draft.Payload); e != nil {
			return fmt.Errorf("Program draft plan binding: %w", e)
		}
		if e := requireWorkflowVerificationVersion(boot, p.subject); e != nil {
			return e
		}
		var linked struct {
			TaskRef contract.Ref `json:"task_ref"`
		}
		if json.Unmarshal(draft.Payload, &linked) != nil {
			return ErrTaskConflict
		}
		started := workflow.StepStartedPayload{StepID: taskProgramStepID, Attempt: 1, RunID: string(p.runID), CreationEventID: p.creationID, ConfigFingerprint: p.cfg.Fingerprint(), Dependencies: p.deps, Input: workflow.StepIO{Ref: linked.TaskRef.SHA256, SHA: linked.TaskRef.SHA256, Summary: "goal DAG Program plan"}}
		body, e := canonicaljson.Marshal(started)
		if e != nil {
			return e
		}
		path := workflowDBPath(child.scope.StateDir, child.hash)
		info, e := os.Lstat(path)
		if e != nil || !os.SameFile(info, child.databaseFiles[1]) || info.Mode() != child.databaseFiles[1].Mode() {
			return errors.Join(ErrTaskConflict, e)
		}
		now := time.Now().UTC()
		if !w.token.witness.grant.active(now) {
			return ErrTaskConflict
		}
		event, e := workflowsqlite.AppendGoalDAGClaimProgramStartedV1(ctx, path, info, workflowsqlite.ColdWorkflowHeadV1{Sequence: 3, EventHash: s.finished.EventHash}, workflow.EventDraft{WorkflowID: out.WorkflowID, WorkspaceHash: child.hash, Type: workflow.EventStepStarted, Payload: body, OccurredAt: now}, w.definitionJSON, p.workerEvents, p.workerOutput, p.planJSON)
		if e != nil {
			return fmt.Errorf("Program seq4 durable append: %w", e)
		}
		p.programStarted = event
		out.Started = event
		out.AttemptRecorded = true
		if e = p.authority(ctx, true); e != nil {
			return e
		}
		if _, _, e = p.readWorker(ctx, boot.Journal, false); e != nil {
			return e
		}
		if e = requireWorkflowVerificationVersion(boot, p.subject); e != nil {
			return e
		}
		boot.Loop.Delegator = nil
		boot.Loop.NoReplayOnInterrupt = true
		zero := uint64(0)
		boot.Loop.WorkflowModelRequestAllowance = &zero
		draft.EventID = p.creationID
		return nil
	}
	_, runErr := service.runWithWorkflowScript(ctx, options, bind, p.plan)
	if !out.AttemptRecorded {
		return out, fmt.Errorf("Program native start: %w", errors.Join(ErrTaskConflict, runErr))
	}
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	if !p.journalObject() {
		return out, errors.Join(ErrTaskConflict, runErr)
	}
	j, e := openReadOnlyJournalContext(observe, child.scope.StateDir, child.hash)
	if e != nil {
		return out, errors.Join(runErr, e)
	}
	defer j.Close()
	attempt := workflow.Attempt{Number: 1, RunID: p.runID, CreationEventID: p.creationID, ConfigFingerprint: p.cfg.Fingerprint(), State: workflow.StepRunning}
	run, events, e := readWorkflowAttempt(observe, j, child.hash, w.token.coords.SessionID, attempt)
	if e != nil {
		return out, errors.Join(runErr, e)
	}
	if e = checkRunArtifactReferences(events, child.scope.StateDir, child.hash); e != nil {
		return out, errors.Join(runErr, e)
	}
	if _, e = p.checkChain(observe, true); e != nil {
		return out, errors.Join(runErr, e)
	}
	out.RunObserved = true
	out.RunPhase = run.Phase()
	for _, event := range events {
		if event.Type == domain.EventModelRequestStarted || event.Type == domain.EventOperationStarted {
			return out, errors.Join(ErrTaskConflict, runErr)
		}
	}
	if run.PendingApproval == nil {
		return out, errors.Join(ErrTaskConflict, runErr)
	}
	var waiting *ports.WaitingApprovalError
	if !errors.As(runErr, &waiting) || waiting.RunID != p.runID || waiting.OperationID != run.PendingApproval.OperationID || waiting.Fingerprint != run.PendingApproval.Fingerprint {
		return out, errors.Join(ErrTaskConflict, runErr)
	}
	out.OperationID = waiting.OperationID
	out.ApprovalFingerprint = waiting.Fingerprint
	return out, runErr
}
