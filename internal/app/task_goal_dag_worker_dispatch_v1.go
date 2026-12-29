// 原 Goal DAG 首 Worker 的同次 live attachment→dispatch，绝不从历史恢复派发。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const goalDAGLiveDispatchingWorkerV1 uint32 = goalDAGLiveFailedV1 + 1
const goalDAGLiveWorkerConsumedV1 uint32 = goalDAGLiveFailedV1 + 2

// This is private authority from the exact successful attachment token, not a
// persisted or caller-reconstructible Run option. One start and one binder only.
type goalDAGFirstWorkerPermitV1 struct {
	self                           *goalDAGFirstWorkerPermitV1
	token                          *goalDAGAttachTokenV1
	plan                           GoalDAGPlanV1
	node                           GoalDAGNodeV1
	child                          goalDAGObservedScopeV1
	current                        task.Task
	created                        workflow.Event
	snapshot                       *workflow.Snapshot
	definitionJSON                 []byte
	definition                     WorkflowDefinition
	cfg                            config.Config
	started, factoryUsed, bindUsed atomic.Bool
	sendMu                         sync.Mutex
	lastSendAttempt                domain.AttemptID
}

type goalDAGFirstWorkerOutcomeV1 struct {
	AttemptRecorded bool
	RunObserved     bool
	WorkflowID      workflow.ID
	RunID           domain.RunID
	RunPhase        string
	StepStarted     workflow.Event
	completion      *goalDAGWorkerCompletionV1
}

func (p *goalDAGFirstWorkerPermitV1) live() bool {
	return p != nil && p.self == p && p.token != nil && p.token.coordinatesValid() && p.token.witness != nil && p.token.witness.self == p.token.witness && p.token.witness.phase.Load() == goalDAGLiveDispatchingWorkerV1
}
func (p *goalDAGFirstWorkerPermitV1) exactWorkerConfig() bool {
	return p != nil && p.snapshot != nil && p.snapshot.GoalDAGClaimIntent != nil && p.cfg.Tools.FileEditOnly && !p.cfg.Telemetry.Enabled && p.cfg.Fingerprint() == p.snapshot.GoalDAGClaimIntent.WorkerConfigFingerprint
}
func (p *goalDAGFirstWorkerPermitV1) optionsMatch(o RunOptions) bool {
	if !p.live() || !p.exactWorkerConfig() || len(p.definition.Nodes) != 4 || !reflect.DeepEqual(o.Config, p.cfg) {
		return false
	}
	l := o.workflowLink
	m := p.snapshot.GoalDAGClaimIntent
	return l != nil && l.WorkflowID == string(p.created.WorkflowID) && l.StepID == taskWorkerStepID && l.MaxModelRequests == m.MaxModelRequests && l.GoalWorkerMemoryIntent == nil && l.ManualSkillStartIntent == nil && l.ManualSkillReferenceStartIntent == nil &&
		o.PreassignedRunID == p.token.coords.RunID && o.Workspace == p.child.scope.Workspace && o.StateDir == p.child.scope.StateDir && o.SessionID == p.token.coords.SessionID && o.Task == workflowAgentPrompt(p.definition.Nodes[0].Prompt, nil, nil) && o.DisableUserInstructions &&
		o.PrevRunID == "" && o.ParentRunID == "" && len(o.ParentTools) == 0 && o.PriorContext == "" && o.PriorContextRef == nil && o.ForkSource == nil && !o.RequireSessionTail && o.Acceptance == nil && o.Steering == nil && o.workflowScript == nil && o.builderParallelRoot == nil && o.taskParallelV2 == nil && o.sideAdmissionStateDir == nil && !o.personalMemoryContext
}
func (p *goalDAGFirstWorkerPermitV1) beginRun(o RunOptions, bound bool) bool {
	return bound && p.optionsMatch(o) && p.started.CompareAndSwap(false, true)
}

func (p *goalDAGFirstWorkerPermitV1) checkReservation(ctx context.Context) error {
	if !p.live() || !p.exactWorkerConfig() || p.created.Seq != 1 || p.token.createdHead.Sequence != 1 || p.created.EventHash != p.token.createdHead.EventHash {
		return ErrTaskConflict
	}
	path := workflowDBPath(p.child.scope.StateDir, p.child.hash)
	info, e := os.Lstat(path)
	if e != nil || len(p.child.databaseFiles) != 2 || !os.SameFile(info, p.child.databaseFiles[1]) || info.Mode() != p.child.databaseFiles[1].Mode() {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = workflowsqlite.RequireColdGoalDAGFirstWorkerReservationV1(ctx, path, info, p.child.hash, p.created.WorkflowID, p.token.createdHead, p.token.coords.RunID, p.token.coords.CreationEventID); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, p.child.hash, p.created.WorkflowID, &p.token.createdHead)
	if e != nil || len(chain.Events) != 1 || !reflect.DeepEqual(chain.Events[0], p.created) || chain.Snapshot == nil || chain.Snapshot.GoalDAGClaimIntent == nil || !reflect.DeepEqual(chain.Snapshot, p.snapshot) {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// The exact attached row, marker and live parent are cold-read under child lock.
func (p *goalDAGFirstWorkerPermitV1) recheckAuthority(ctx context.Context, service Service) error {
	if !p.live() || !p.exactWorkerConfig() {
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
	return nil
}
func (p *goalDAGFirstWorkerPermitV1) recheck(ctx context.Context, service Service) error {
	if e := p.recheckAuthority(ctx, service); e != nil {
		return e
	}
	return p.checkReservation(ctx)
}

// Keep the physical send on the same live, bound invocation. In particular,
// an EventSink or concurrent parent change between RunCreated and the first
// model request cannot turn previously verified metadata into new authority.
type goalDAGFirstWorkerProviderV1 struct {
	next  ports.Provider
	check func(context.Context, ports.ModelRequest) error
}

func (v goalDAGFirstWorkerProviderV1) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if v.next == nil || v.check == nil {
		return ErrTaskConflict
	}
	if e := v.check(ctx, r); e != nil {
		return e
	}
	return v.next.Stream(ctx, r, emit)
}
func (p *goalDAGFirstWorkerPermitV1) checkBoundChain(ctx context.Context, started workflow.Event) error {
	path := workflowDBPath(p.child.scope.StateDir, p.child.hash)
	info, e := os.Lstat(path)
	if e != nil || len(p.child.databaseFiles) != 2 || !os.SameFile(info, p.child.databaseFiles[1]) || info.Mode() != p.child.databaseFiles[1].Mode() || started.Seq != 2 || started.EventHash == "" {
		return errors.Join(ErrTaskConflict, e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, p.child.hash, p.created.WorkflowID, &workflowsqlite.ColdWorkflowHeadV1{Sequence: 2, EventHash: started.EventHash})
	if e != nil || len(chain.Events) != 2 || !reflect.DeepEqual(chain.Events[0], p.created) || !reflect.DeepEqual(chain.Events[1], started) {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}
func (p *goalDAGFirstWorkerPermitV1) checkSend(ctx context.Context, service Service, started workflow.Event, r ports.ModelRequest) error {
	if !p.live() || !p.exactWorkerConfig() || !p.bindUsed.Load() || r.Model != p.cfg.Provider.Model {
		return ErrTaskConflict
	}
	seen := map[string]bool{}
	for _, tool := range r.Tools {
		switch tool.Name {
		case "list_files", "read_file", "search_text", "apply_patch":
		default:
			return ErrTaskConflict
		}
		if seen[tool.Name] {
			return ErrTaskConflict
		}
		seen[tool.Name] = true
	}
	if e := p.recheckAuthority(ctx, service); e != nil {
		return e
	}
	if e := p.checkBoundChain(ctx, started); e != nil {
		return e
	}
	j, e := openReadOnlyJournalContext(ctx, p.child.scope.StateDir, p.child.hash)
	if e != nil {
		return e
	}
	defer j.Close()
	attempt := workflow.Attempt{Number: 1, RunID: p.token.coords.RunID, CreationEventID: p.token.coords.CreationEventID, ConfigFingerprint: p.cfg.Fingerprint(), State: workflow.StepRunning}
	run, events, e := readWorkflowAttempt(ctx, j, p.child.hash, p.token.coords.SessionID, attempt)
	if e != nil || run.Terminal() || len(events) < 3 || run.PendingApproval != nil || requireFileEditOnlyWorkerAttempt(p.cfg, attempt, events) != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	current, ok := ports.CurrentModelAttempt(ctx)
	last := events[len(events)-1]
	if !ok || current.RunID != p.token.coords.RunID || current.ID == "" || last.Type != domain.EventModelRequestStarted || last.AttemptID == nil || *last.AttemptID != current.ID {
		return ErrTaskConflict
	}
	var used uint64
	for _, e := range events {
		if e.Type == domain.EventModelRequestStarted {
			used++
		}
	}
	limit, _, limitErr := p.definition.StageModelRequestLimitV1(taskWorkerStepID)
	if limitErr != nil || p.definition.MaxModelRequests != p.snapshot.GoalDAGClaimIntent.MaxModelRequests || used == 0 || used > limit {
		return ErrTaskConflict
	}
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	if p.lastSendAttempt == current.ID {
		return ErrTaskConflict
	}
	p.lastSendAttempt = current.ID
	return ctx.Err()
}

func goalDAGFreshJournalV1(ctx context.Context, j ports.Journal) error {
	l, ok := j.(ports.RunLister)
	if !ok {
		return ErrTaskConflict
	}
	ids, e := l.RunIDs(ctx)
	if e != nil || len(ids) != 0 {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// A worker can only consume the exact same in-memory attached token. A failed
// preflight, lost process or unknown result is permanently consumed.
func (service Service) dispatchGoalDAGFirstWorkerV1(ctx context.Context, input GoalDAGPlanV1, item GoalDAGPreviewItemV1, t *goalDAGAttachTokenV1, onEvent EventSink) (out goalDAGFirstWorkerOutcomeV1, retErr error) {
	return service.dispatchGoalDAGFirstWorkerWithCompletionV1(ctx, input, item, t, onEvent, false)
}

func (service Service) dispatchGoalDAGFirstWorkerWithCompletionV1(ctx context.Context, input GoalDAGPlanV1, item GoalDAGPreviewItemV1, t *goalDAGAttachTokenV1, onEvent EventSink, captureCompletion bool) (out goalDAGFirstWorkerOutcomeV1, retErr error) {
	if t == nil || t.self != t || t.witness == nil || t.witness.self != t.witness || !t.witness.phase.CompareAndSwap(goalDAGLiveAttachedV1, goalDAGLiveDispatchingWorkerV1) {
		return out, ErrTaskConflict
	}
	defer t.witness.phase.CompareAndSwap(goalDAGLiveDispatchingWorkerV1, goalDAGLiveWorkerConsumedV1)
	if ctx == nil || ctx.Err() != nil || !t.coordinatesValid() {
		return out, ErrTaskConflict
	}
	w := t.witness
	// A live grant cannot authorize new transport after its hard expiry.
	ctx, grantCancel := context.WithDeadline(ctx, w.grant.Decision.ExpiresAt)
	defer grantCancel()
	plan, e := input.Normalize()
	if e != nil {
		return out, e
	}
	node, ok := goalDAGFindNodeV1(plan, item.TaskID)
	gd, ge := plan.Digest()
	nd, ne := node.Digest()
	if !ok || ge != nil || ne != nil || len(node.DependsOn) != 0 || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID || w.record.GraphDigest != gd || w.record.NodeDigest != nd || w.record.TaskID != node.TaskID {
		return out, ErrTaskConflict
	}
	child, e := goalDAGPreparationObserveChildV1(item.Scope, w.parent, node)
	if e != nil || !sameGoalDAGLiveScopeV1(w.child, child) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir); e != nil {
		return out, e
	}
	out.WorkflowID = workflow.ID(w.preparedWorkflowID)
	out.RunID = t.coords.RunID
	lease, e := lockWorkflowInstance(child.scope.StateDir, child.hash, out.WorkflowID)
	if e != nil {
		return out, e
	}
	defer lease.Release()
	cl, e := acquireWorkspaceLock(child.scope.StateDir, child.hash)
	if e != nil {
		return out, e
	}
	p := &goalDAGFirstWorkerPermitV1{token: t, plan: plan, node: node, child: child}
	p.self = p
	e = func() error {
		if e := goalDAGAttachmentNoJournalV1(child); e != nil {
			return e
		}
		current, assigned, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), node.TaskID)
		if e != nil || len(assigned) != 0 || current.ValidateSchema() != nil || current.WorkflowBinding == nil || !current.WorkflowBinding.Attached || current.WorkflowBinding.GoalDAGClaim == nil || current.WorkflowBinding.GoalDAGClaim.Attachment == nil {
			return errors.Join(ErrTaskConflict, e)
		}
		digest, e := canonicaljson.Fingerprint("yifold.goal-dag.attached-task.v1", current)
		if e != nil || digest != t.attachedTaskDigest || current.Revision != t.attachedRevision || current.WorkflowBinding.WorkflowID != string(out.WorkflowID) {
			return errors.Join(ErrTaskConflict, e)
		}
		a := current.WorkflowBinding.GoalDAGClaim.Attachment
		path := workflowDBPath(child.scope.StateDir, child.hash)
		info, e := os.Lstat(path)
		if e != nil || !os.SameFile(info, child.databaseFiles[1]) || info.Mode() != child.databaseFiles[1].Mode() {
			return errors.Join(ErrTaskConflict, e)
		}
		chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, child.hash, out.WorkflowID, &t.createdHead)
		if e != nil || len(chain.Events) != 1 || chain.Snapshot == nil || chain.Snapshot.GoalDAGClaimIntent == nil {
			return errors.Join(ErrTaskConflict, e)
		}
		created := chain.Events[0]
		m := chain.Snapshot.GoalDAGClaimIntent
		md, e := canonicaljson.Fingerprint("yifold.goal-dag.workflow-created-marker.v1", *m)
		if e != nil || md != a.CreatedMarkerDigest || a.CreatedEventHash != created.EventHash || a.CreatedEventID != created.EventID || !a.CreatedAt.Equal(created.OccurredAt) || a.CreatedSequence != created.Seq || m.WorkerRunID != string(t.coords.RunID) || m.WorkerCreationEventID != t.coords.CreationEventID || chain.Snapshot.SessionID != t.coords.SessionID || a.WorkerRunID != m.WorkerRunID || a.WorkerCreationEventID != m.WorkerCreationEventID || a.SessionID != chain.Snapshot.SessionID || a.WorkerConfigFingerprint != m.WorkerConfigFingerprint || m.MaxModelRequests != current.WorkflowBinding.MaxModelRequests {
			return errors.Join(ErrTaskConflict, e)
		}
		raw, e := goalDAGAttachmentDefinitionBytesV1(child, current)
		if e != nil || workflow.ValidateGoalDAGClaimDefinitionV1(created, raw) != nil {
			return errors.Join(ErrTaskConflict, e)
		}
		var def WorkflowDefinition
		if e = json.Unmarshal(raw, &def); e != nil || def.Validate() != nil || len(def.Nodes) != 4 {
			return errors.Join(ErrTaskConflict, e)
		}
		cfg, e := workflowConfiguredNode(child.scope.Config, &def, def.Nodes[0])
		if e != nil || cfg.Fingerprint() != m.WorkerConfigFingerprint || !cfg.Tools.FileEditOnly || cfg.Telemetry.Enabled {
			return errors.Join(ErrTaskConflict, e)
		}
		p.current, p.created, p.snapshot, p.definitionJSON, p.definition, p.cfg = current, created, chain.Snapshot, raw, def, cfg
		return p.recheck(ctx, service)
	}()
	e = errors.Join(e, cl.Release())
	if e != nil {
		return out, e
	}
	original := service
	service.NewProvider = func(cfg config.Config) (ports.Provider, error) {
		if !p.live() || !p.exactWorkerConfig() || !p.started.Load() || !p.factoryUsed.CompareAndSwap(false, true) || !reflect.DeepEqual(cfg, p.cfg) {
			return nil, ErrTaskConflict
		}
		if e := p.recheck(ctx, original); e != nil {
			return nil, e
		}
		j, e := openReadOnlyJournalContext(ctx, child.scope.StateDir, child.hash)
		if e != nil {
			return nil, e
		}
		e = errors.Join(goalDAGFreshJournalV1(ctx, j), j.Close())
		if e != nil {
			return nil, e
		}
		provider, e := original.withModelState(child.scope.StateDir).provider(cfg, child.scope.Workspace)
		if e != nil || provider == nil {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		return goalDAGFirstWorkerProviderV1{next: provider, check: func(sendCtx context.Context, r ports.ModelRequest) error {
			return p.checkSend(sendCtx, original, out.StepStarted, r)
		}}, nil
	}
	options := RunOptions{Task: workflowAgentPrompt(p.definition.Nodes[0].Prompt, nil, nil), Workspace: child.scope.Workspace, StateDir: child.scope.StateDir, Config: p.cfg, SessionID: t.coords.SessionID, PreassignedRunID: t.coords.RunID, DisableUserInstructions: true, OnEvent: onEvent, workflowLink: &workflowRunLink{WorkflowID: string(out.WorkflowID), StepID: taskWorkerStepID, MaxModelRequests: p.snapshot.GoalDAGClaimIntent.MaxModelRequests}, goalDAGFirstWorker: p}
	var originalJournal os.FileInfo
	bind := func(boot *Boot, draft *domain.EventDraft) error {
		if !p.live() || !p.exactWorkerConfig() || !p.started.Load() || !p.factoryUsed.Load() || !p.bindUsed.CompareAndSwap(false, true) || boot == nil || draft == nil || boot.WorkspaceHash != child.hash || boot.Workspace.Root != child.scope.Workspace || boot.Config.Fingerprint() != p.cfg.Fingerprint() || draft.WorkspaceHash != child.hash || draft.RunID != t.coords.RunID || draft.EventID != "" || draft.Type != domain.EventRunCreated {
			return ErrTaskConflict
		}
		if e := p.recheck(ctx, original); e != nil {
			return e
		}
		if e := goalDAGFreshJournalV1(ctx, boot.Journal); e != nil {
			return e
		}
		var d struct {
			domain.RunCreatedPayload
			TaskRef                  *contract.Ref `json:"task_ref"`
			WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
		}
		if json.Unmarshal(draft.Payload, &d) != nil || d.Workspace != child.scope.Workspace || d.Task != options.Task || d.SessionID != t.coords.SessionID || d.PrevRunID != "" || d.ParentRunID != "" || d.ForkSource != nil || len(d.PriorContextRef) != 0 || d.ConfigFingerprint != p.cfg.Fingerprint() || d.WorkflowMaxModelRequests != options.workflowLink.MaxModelRequests || d.TaskRef == nil || d.TaskRef.MediaType != workflowRunLinkMediaType {
			return ErrTaskConflict
		}
		linked, e := boot.Artifacts.OpenBounded(*d.TaskRef, 16*1024)
		if e != nil || !bytes.Equal(linked, contract.MustEncodeRedactedJSON(*options.workflowLink)) {
			return errors.Join(ErrTaskConflict, e)
		}
		if e := bindWorkflowRequestLimit(ctx, boot, p.snapshot, p.definition, *options.workflowLink, nil); e != nil {
			return e
		}
		boot.Loop.NoReplayOnInterrupt = true
		started := workflow.StepStartedPayload{StepID: taskWorkerStepID, Attempt: 1, RunID: string(t.coords.RunID), CreationEventID: t.coords.CreationEventID, ConfigFingerprint: p.cfg.Fingerprint()}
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
		if !w.grant.active(now) {
			return ErrTaskConflict
		}
		event, e := workflowsqlite.AppendGoalDAGClaimFirstWorkerV1(ctx, path, info, t.createdHead, workflow.EventDraft{WorkflowID: out.WorkflowID, WorkspaceHash: child.hash, Type: workflow.EventStepStarted, Payload: body, OccurredAt: now}, p.definitionJSON)
		if e != nil {
			return e
		}
		out.AttemptRecorded = true
		out.StepStarted = event
		if e := p.recheckAuthority(ctx, original); e != nil {
			return e
		}
		if e := goalDAGFreshJournalV1(ctx, boot.Journal); e != nil {
			return e
		}
		if e := p.checkBoundChain(ctx, event); e != nil {
			return e
		}
		if !w.grant.active(time.Now().UTC()) {
			return ErrTaskConflict
		}
		if captureCompletion {
			originalJournal, _ = goalDAGWorkerJournalObjectV1(child)
		}
		draft.EventID = t.coords.CreationEventID
		return nil
	}
	_, runErr := service.run(ctx, options, bind)
	if !out.AttemptRecorded {
		return out, errors.Join(ErrTaskConflict, runErr)
	}
	// Observation is not settlement or acceptance; never run the next stage.
	observe, cancel := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer cancel()
	j, e := openReadOnlyJournalContext(observe, child.scope.StateDir, child.hash)
	if e != nil {
		return out, errors.Join(runErr, e)
	}
	defer j.Close()
	attempt := workflow.Attempt{Number: 1, RunID: t.coords.RunID, CreationEventID: t.coords.CreationEventID, ConfigFingerprint: p.cfg.Fingerprint(), State: workflow.StepRunning}
	run, events, e := readWorkflowAttempt(observe, j, child.hash, t.coords.SessionID, attempt)
	if e != nil {
		return out, errors.Join(runErr, e)
	}
	if e = requireFileEditOnlyWorkerAttempt(p.cfg, attempt, events); e != nil {
		return out, errors.Join(runErr, e)
	}
	if e = checkRunArtifactReferences(events, child.scope.StateDir, child.hash); e != nil {
		return out, errors.Join(runErr, e)
	}
	if e = p.checkBoundChain(observe, out.StepStarted); e != nil {
		return out, errors.Join(runErr, e)
	}
	out.RunObserved = true
	out.RunPhase = run.Phase()
	if captureCompletion && runErr == nil && run.State == domain.RunCompleted && len(events) != 0 {
		// The old dispatch observation is unchanged if an exact completion witness is unavailable.
		if j.Close() == nil {
			out.completion = newGoalDAGWorkerCompletionV1(p, originalJournal, out.StepStarted, run, events[len(events)-1])
		}
	}
	return out, runErr
}
