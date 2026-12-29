//go:build darwin || linux

// 原 Goal DAG Program 冷人工审批：只执行原已挂起的固定命令，不恢复派发或推进工作流。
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
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/policy"
)

// Exact original caller-reviewed identities. No timestamp, executable, budget,
// re-dispatch token or alternate configuration is accepted from this selection.
// Scope/graph are re-observed independently from original local facts.
type goalDAGProgramApprovalSelectionV1 struct {
	GrantDigest, ClaimDigest                              string
	WorkflowID                                            workflow.ID
	WorkflowHead                                          workflowsqlite.ColdWorkflowHeadV1
	RunID                                                 domain.RunID
	CreationEventID                                       string
	AskSequence                                           uint64
	AskEventHash                                          string
	OperationID                                           domain.OperationID
	Fingerprint                                           string
	TaskRevision                                          uint64
	AttachedTaskDigest, ProgramPlanDigest, SubjectVersion string
}
type goalDAGProgramApprovalOutcomeV1 struct {
	WorkflowID       workflow.ID
	RunID            domain.RunID
	RunObserved      bool
	RunPhase         string
	CommandDelegated bool // exact approved command forwarded to native executor; not a success claim
}
type goalDAGProgramApprovalOwnerV1 struct {
	self                                    *goalDAGProgramApprovalOwnerV1
	service                                 Service
	ctx                                     context.Context
	parent, child                           goalDAGObservedScopeV1
	plan                                    GoalDAGPlanV1
	node                                    GoalDAGNodeV1
	selected                                goalDAGProgramApprovalSelectionV1
	cfg                                     config.Config
	current                                 task.Task
	pin                                     goalDAGPreparationParentPinV1
	chain                                   workflowsqlite.ColdWorkflowChainV1
	journalPin                              goalDAGWorkerJournalPinsV1
	lockInfo                                os.FileInfo
	workerEvents, programEvents             []domain.Event
	sourcePins                              map[string]os.FileInfo
	script                                  workflowScriptPlan
	command                                 agent.VerificationCommand
	approvalAt                              time.Time
	bootUsed, commandUsed, commandDelegated atomic.Bool
}

func goalDAGProgramApprovalPreparedV1(current task.Task) (task.Task, task.Task, error) {
	if current.ValidateSchema() != nil || current.State != task.Active || current.WorkflowBinding == nil || !current.WorkflowBinding.Attached || current.WorkflowBinding.GoalDAGClaim == nil || current.WorkflowBinding.GoalDAGClaim.Attachment == nil {
		return task.Task{}, task.Task{}, ErrTaskConflict
	}
	b := *current.WorkflowBinding
	d := *b.GoalDAGClaim
	a := *d.Attachment
	original := current
	original.SchemaVersion = task.SchemaVersion
	original.Revision = d.ChildTaskRevision
	original.UpdatedAt = d.ChildUpdatedAt
	original.WorkflowBinding = nil
	d.Attachment = nil
	b.Attached = false
	b.GoalDAGClaim = &d
	prepared := current
	prepared.Revision = a.PreparedRevision
	prepared.UpdatedAt = a.PreparedUpdatedAt
	prepared.WorkflowBinding = &b
	pd, e := canonicaljson.Fingerprint("yifold.goal-dag.prepared-task.v1", prepared)
	bd, be := canonicaljson.Fingerprint("yifold.goal-dag.claim-binding.v1", prepared.WorkflowBinding)
	if e != nil || be != nil || pd != a.PreparedTaskDigest || bd != a.BindingDigest || prepared.ValidateSchema() != nil || original.ValidateSchema() != nil {
		return task.Task{}, task.Task{}, ErrTaskConflict
	}
	return original, prepared, nil
}

// The exact physical parent, attached Task and existing Workflow are current
// facts only. No historical launch witness is minted or required for an Ask.
func (p *goalDAGProgramApprovalOwnerV1) authority(ctx context.Context) error {
	if p == nil || p.self != p || ctx == nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	if e := p.service.verifyGoalDAGPreparationParentV1(ctx, p.pin, p.plan, p.node, true); e != nil {
		return e
	}
	if e := p.child.recheck(); e != nil {
		return e
	}
	current, assigned, e := tasksqlite.ReadColdTask(ctx, p.child.scope.databasePath(p.child.hash), p.node.TaskID)
	if e != nil || len(assigned) != 0 || !reflect.DeepEqual(current, p.current) {
		return errors.Join(ErrTaskConflict, e)
	}
	original, _, e := goalDAGProgramApprovalPreparedV1(current)
	if e != nil {
		return e
	}
	if e = goalDAGPreparationCheckPlanV1(ctx, p.child, p.node, original); e != nil {
		return e
	}
	path := workflowDBPath(p.child.scope.StateDir, p.child.hash)
	info, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, p.child.databaseFiles[1]) || info.Mode() != p.child.databaseFiles[1].Mode() {
		return errors.Join(ErrTaskConflict, e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, p.child.hash, p.selected.WorkflowID, &p.selected.WorkflowHead)
	if e != nil || !reflect.DeepEqual(chain.Events, p.chain.Events) {
		return errors.Join(ErrTaskConflict, e)
	}
	// Own chain validity is insufficient: a new foreign/corrupt specialized
	// reservation can make current Worker/Program Run or creation ownership
	// ambiguous. Reuse the whole immutable shared scanner at each authority
	// check, including the last physical dispatch boundary after durable start.
	attachment := current.WorkflowBinding.GoalDAGClaim.Attachment
	if attachment == nil {
		return ErrTaskConflict
	}
	if e = workflowsqlite.RequireColdGoalDAGProgramReservationV1(ctx, path, info, p.child.hash, p.selected.WorkflowID, p.selected.WorkflowHead, domain.RunID(attachment.WorkerRunID), attachment.WorkerCreationEventID, p.selected.RunID, p.selected.CreationEventID); e != nil {
		return fmt.Errorf("Program shared reservation authority: %w", errors.Join(ErrTaskConflict, e))
	}
	if !experienceArtifactsUnchangedV1(p.sourcePins) {
		return ErrTaskConflict
	}
	return requireObservedWorkflowVersion(p.child.scope.Workspace, p.cfg, p.script.SubjectVersion)
}

// Reconstruct all exact original data from existing rows/events; parent grant
// /claim and child DB pins are established under the already-held child lock.
func (p *goalDAGProgramApprovalOwnerV1) preflight(ctx context.Context) (retErr error) {
	phase := "parent"
	defer func() {
		if retErr != nil {
			retErr = fmt.Errorf("Program approval %s: %w", phase, retErr)
		}
	}()
	s := p.selected
	child := p.child
	pin, e := p.service.captureGoalDAGPreparationParentV1(ctx, p.parent, p.plan, p.node, s.GrantDigest, s.ClaimDigest)
	if e != nil {
		return e
	}
	p.pin = pin
	if e = p.service.verifyGoalDAGPreparationParentV1(ctx, p.pin, p.plan, p.node, true); e != nil {
		return e
	}
	phase = "child Task"
	current, assigned, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), p.node.TaskID)
	if e != nil || len(assigned) != 0 {
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "prepared row"
	original, prepared, e := goalDAGProgramApprovalPreparedV1(current)
	if e != nil {
		return e
	}
	phase = "attached digest"
	digest, e := canonicaljson.Fingerprint("yifold.goal-dag.attached-task.v1", current)
	if e != nil || digest != s.AttachedTaskDigest || current.Revision != s.TaskRevision || current.WorkflowBinding.WorkflowID != string(s.WorkflowID) {
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "original claim binding"
	binding, e := goalDAGPreparationChildBindingV1(p.plan, p.node, p.pin, original)
	if e != nil || !reflect.DeepEqual(binding, *prepared.WorkflowBinding) {
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "definition artifact"
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, current)
	if e != nil {
		return e
	}
	phase = "reviewed definition"
	def, workerFP, e := goalDAGPreparedDefinitionV1(prepared, raw, child.scope.Config)
	if e != nil || def.Verification == nil {
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "worker config"
	workerCfg, e := workflowConfiguredNode(child.scope.Config, &def, def.Nodes[0])
	if e != nil {
		return e
	}
	phase = "program config"
	cfg, e := workflowConfiguredNode(child.scope.Config, &def, def.Nodes[1])
	if e != nil || cfg.Policy.Exec != "ask" || cfg.Telemetry.Enabled || len(cfg.Verification.Commands) != 1 {
		return errors.Join(ErrTaskConflict, e)
	}
	p.cfg = cfg
	if e = validateMinimalRunConfiguration(cfg); e != nil {
		return e
	}
	if e = validateHookConfiguration(cfg); e != nil {
		return e
	}
	admission, e := runAdmissionStateDir(cfg, child.scope.StateDir, nil)
	if e != nil {
		return e
	}
	if e = enforceAdmissionGate(admission, child.hash, cfg); e != nil {
		return e
	}
	phase = "workflow chain"
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.databaseFiles[1], child.hash, s.WorkflowID, &s.WorkflowHead)
	if e != nil || len(chain.Events) != 4 || chain.Snapshot == nil || chain.Snapshot.GoalDAGClaimIntent == nil || chain.Snapshot.Finished || chain.Snapshot.Paused || chain.Snapshot.ResumeIndex != 1 {
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "created marker"
	c := chain.Snapshot.GoalDAGClaimIntent
	b := current.WorkflowBinding
	d := b.GoalDAGClaim
	a := d.Attachment
	want := workflow.GoalDAGClaimIntentV1{Version: 1, GoalID: string(d.GoalID), GoalRevision: d.GoalRevision, ParentScopeDigest: d.ParentScopeDigest, GraphDigest: d.GraphDigest, GrantDigest: d.GrantDigest, NodeDigest: d.NodeDigest, ClaimDigest: d.ClaimDigest, GoalCriterionID: d.GoalCriterionID, ChildCriterionID: d.ChildCriterionID, ChildTaskID: string(d.ChildTaskID), ChildTaskRevision: d.ChildTaskRevision, PreparedRevision: a.PreparedRevision, PreparedTaskDigest: a.PreparedTaskDigest, BindingDigest: a.BindingDigest, ChildPhysicalScopeDigest: d.ChildPhysicalScopeDigest, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: d.MaxModelRequests, WorkerRunID: a.WorkerRunID, WorkerCreationEventID: a.WorkerCreationEventID, WorkerConfigFingerprint: workerFP}
	md, e := canonicaljson.Fingerprint("yifold.goal-dag.workflow-created-marker.v1", *c)
	if e != nil || *c != want || md != a.CreatedMarkerDigest || a.WorkerConfigFingerprint != workerFP || chain.Events[0].EventHash != a.CreatedEventHash || chain.Events[0].EventID != a.CreatedEventID || !chain.Events[0].OccurredAt.Equal(a.CreatedAt) || chain.Snapshot.SessionID != a.SessionID || workflow.ValidateGoalDAGClaimDefinitionV1(chain.Events[0], raw) != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "attempt links"
	workerAttempts := chain.Snapshot.Attempts[taskWorkerStepID]
	programAttempts := chain.Snapshot.Attempts[taskProgramStepID]
	if len(workerAttempts) != 1 || len(programAttempts) != 1 || workerAttempts[0].State != workflow.StepSucceeded || workerAttempts[0].Terminal == nil || programAttempts[0].State != workflow.StepRunning || programAttempts[0].Terminal != nil || programAttempts[0].RunID != s.RunID || programAttempts[0].CreationEventID != s.CreationEventID || programAttempts[0].ConfigFingerprint != cfg.Fingerprint() {
		return ErrTaskConflict
	}
	p.current, p.chain = current, chain
	phase = "journal pin"
	p.journalPin, e = goalDAGWorkerColdPinV1(child)
	if e != nil {
		return e
	}
	j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, goalDAGWorkerJournalPathV1(child), p.journalPin.db)
	if e != nil {
		return e
	}
	phase = "worker events"
	worker, workerEvents, e := readWorkflowAttempt(ctx, j, child.hash, a.SessionID, workerAttempts[0])
	if e != nil || worker.State != domain.RunCompleted || worker.Workspace != child.scope.Workspace || worker.ParentRunID != "" || worker.PrevRunID != "" || worker.ForkSource != nil || len(worker.Children) != 0 || worker.PendingApproval != nil || worker.PendingOperation != nil || requireFileEditOnlyWorkerAttempt(workerCfg, workerAttempts[0], workerEvents) != nil {
		_ = j.Close()
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "program events"
	program, programEvents, e := readWorkflowAttempt(ctx, j, child.hash, a.SessionID, programAttempts[0])
	if e != nil {
		_ = j.Close()
		return e
	}
	ids, e := j.RunIDs(ctx)
	e = errors.Join(e, j.Close())
	wantIDs := []domain.RunID{worker.ID, program.ID}
	slices.Sort(wantIDs)
	if e != nil || !slices.Equal(ids, wantIDs) || program.PrevRunID != worker.ID || program.ParentRunID != "" || program.ForkSource != nil || len(program.Children) != 0 || program.Workspace != child.scope.Workspace || program.State != domain.RunRunning || program.Phase() != "waiting_approval" {
		return errors.Join(ErrTaskConflict, e)
	}
	p.workerEvents, p.programEvents = workerEvents, programEvents
	if !p.journalPin.unchanged(child) {
		return ErrTaskConflict
	}
	phase = "run artifacts"
	for _, events := range [][]domain.Event{workerEvents, programEvents} {
		if e = checkRunArtifactReferences(events, child.scope.StateDir, child.hash); e != nil {
			return e
		}
		if e = checkFrozenRunContract(events, child.scope.StateDir, child.hash); e != nil {
			return e
		}
	}
	phase = "source artifact pins"
	root := manifestArtifactRoot(child.scope.StateDir, child.hash)
	p.sourcePins, e = experienceArtifactsV1(append(append([]domain.Event{}, workerEvents...), programEvents...), root)
	if e != nil {
		return e
	}
	defSHA := strings.TrimPrefix(current.WorkflowBinding.DefinitionArtifact.SHA256, "sha256:")
	if len(defSHA) != 64 {
		return ErrTaskConflict
	}
	defPath := filepath.Join(root, "sha256", defSHA[:2], defSHA)
	defPin, e := experienceArtifactFileV1(defPath)
	if e != nil || !experienceArtifactHashV1(defPath, defPin) {
		return errors.Join(ErrTaskConflict, e)
	}
	p.sourcePins[defPath] = defPin
	phase = "worker subject"
	subject, e := workflowObservedRunVersion(worker, workerEvents)
	if e != nil || subject != s.SubjectVersion {
		return errors.Join(ErrTaskConflict, e)
	}
	acceptance := def.Verification.Clone()
	p.script = workflowScriptPlan{Version: workflowScriptPlanVersion, Kind: workflowVerifyPlanKind, WorkflowID: string(s.WorkflowID), StepID: taskProgramStepID, Acceptance: &acceptance, SubjectVersion: subject}
	phase = "program plan"
	var started workflow.StepStartedPayload
	var created struct {
		domain.RunCreatedPayload
		TaskRef                  *contract.Ref `json:"task_ref"`
		WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if json.Unmarshal(chain.Events[3].Payload, &started) != nil || json.Unmarshal(programEvents[0].Payload, &created) != nil || created.TaskRef == nil || created.TaskRef.MediaType != goalDAGProgramPlanMediaTypeV1 || created.TaskRef.SHA256 != s.ProgramPlanDigest || started.Input.Ref != s.ProgramPlanDigest || started.Input.SHA != s.ProgramPlanDigest || created.Task != goalDAGProgramTaskV1 || created.WorkflowMaxModelRequests != 0 {
		return ErrTaskConflict
	}
	store := artifact.Store{Root: root}
	// Existing native session linkage creates a bounded previous-Worker card.
	// Do not reject that legitimate immutable artifact or accept an arbitrary one.
	phase = "original prior Worker card"
	var prior contract.Ref
	if json.Unmarshal(created.PriorContextRef, &prior) != nil || prior.MediaType != "text/plain" {
		return ErrTaskConflict
	}
	priorRaw, e := store.OpenBounded(prior, 256*1024)
	if e != nil || !bytes.Equal(priorRaw, contract.Redact([]byte(PriorContextCard(workerEvents)))) {
		return errors.Join(ErrTaskConflict, e)
	}
	phase = "program plan bytes"
	actual, e := store.OpenBounded(*created.TaskRef, workflowScriptPlanMaxBytes)
	expected, ee := contract.EncodeRedactedJSON(p.script)
	if e != nil || ee != nil || !bytes.Equal(actual, expected) {
		return errors.Join(ErrTaskConflict, e, ee)
	}
	// Check native Worker output rather than accept a Workflow's self-reported SHA.
	phase = "worker output"
	deps, e := chain.Snapshot.Dependencies(1)
	if e != nil || len(deps) != 1 || deps[0].StepID != taskWorkerStepID {
		return errors.Join(ErrTaskConflict, e)
	}
	ref := deps[0].Output.Ref
	hex := strings.TrimPrefix(ref, "sha256:")
	if len(hex) != 64 || ref != deps[0].Output.SHA || !validResidentDigest(ref) {
		return ErrTaskConflict
	}
	outputPath := filepath.Join(root, "sha256", hex[:2], hex)
	outputPin, e := experienceArtifactFileV1(outputPath)
	if e != nil || !experienceArtifactHashV1(outputPath, outputPin) {
		return errors.Join(ErrTaskConflict, e)
	}
	p.sourcePins[outputPath] = outputPin
	actual, e = store.OpenBounded(contract.Ref{SHA256: ref, Bytes: outputPin.Size(), MediaType: "application/json"}, 256*1024)
	response := boundWorkflowOutput(worker.LastAssistantMessage, workflowOutputMaxBytes)
	expected, ee = contract.EncodeRedactedJSON(workflowRunOutput{RunID: worker.ID, Response: response, Truncated: response != worker.LastAssistantMessage})
	if e != nil || ee != nil || !bytes.Equal(actual, expected) {
		return errors.Join(ErrTaskConflict, e, ee)
	}
	phase = "fixed commands"
	cmds, e := verificationCommands(cfg.Verification)
	if e != nil || len(cmds) != 1 {
		return errors.Join(ErrTaskConflict, e)
	}
	p.command = cmds[0]
	phase = "Ask"
	if e = p.verifyAsk(program, programEvents, store); e != nil {
		return e
	}
	phase = "current authority"
	return p.authority(ctx)
}

func (p *goalDAGProgramApprovalOwnerV1) verifyAsk(run domain.RunProjection, events []domain.Event, store artifact.Store) error {
	// Initial one-command P0 shape only; no repair of already granted/started or later Ask.
	types := []domain.EventType{domain.EventRunCreated, domain.EventRunStarted, domain.EventTurnOpened, domain.EventVerificationStarted, domain.EventVerificationCommandProposed, domain.EventPolicyDecided, domain.EventApprovalRequested}
	if len(events) != len(types) || run.PendingApproval == nil || run.PendingOperation != nil || run.CurrentTurn == nil || len(run.StartedOperations()) != 0 {
		return ErrWorkflowApprovalStale
	}
	for i, t := range types {
		if events[i].Type != t {
			return ErrWorkflowApprovalStale
		}
	}
	s := p.selected
	ask := events[len(events)-1]
	proposal := events[4]
	policyEvent := events[5]
	turn := *run.CurrentTurn
	if run.PendingApproval.OperationID != s.OperationID || run.PendingApproval.Fingerprint != s.Fingerprint || ask.Seq != s.AskSequence || ask.EventHash != s.AskEventHash || ask.OperationID == nil || *ask.OperationID != s.OperationID || proposal.OperationID == nil || *proposal.OperationID != s.OperationID || policyEvent.OperationID == nil || *policyEvent.OperationID != s.OperationID {
		return ErrWorkflowApprovalStale
	}
	for _, event := range events[2:] {
		if event.TurnID == nil || *event.TurnID != turn {
			return ErrWorkflowApprovalStale
		}
	}
	var start struct {
		VerificationID       string        `json:"verification_id"`
		LastMutationSeq      uint64        `json:"last_mutation_seq"`
		PlanRef              *contract.Ref `json:"plan_ref"`
		CommandsFingerprint  string        `json:"commands_fingerprint"`
		WorkspaceObservation string        `json:"workspace_observation"`
	}
	var prop struct {
		VerificationID string          `json:"verification_id"`
		CommandIndex   int             `json:"command_index"`
		PlanRef        *contract.Ref   `json:"plan_ref"`
		Arguments      json.RawMessage `json:"arguments"`
	}
	var pd struct {
		Effect      string `json:"effect"`
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal(events[3].Payload, &start) != nil || json.Unmarshal(proposal.Payload, &prop) != nil || json.Unmarshal(policyEvent.Payload, &pd) != nil || start.VerificationID == "" || start.LastMutationSeq != 0 || start.WorkspaceObservation != p.script.SubjectVersion || prop.VerificationID != start.VerificationID || prop.CommandIndex != 0 || start.PlanRef == nil || prop.PlanRef == nil || !reflect.DeepEqual(start.PlanRef, prop.PlanRef) || pd.Effect != "ask" || pd.Fingerprint != s.Fingerprint {
		return ErrWorkflowApprovalStale
	}
	spec := contract.VerificationCommandSpec{ID: p.command.ID, Arguments: p.command.Arguments}
	fp, e := contract.FingerprintVerificationCommands([]contract.VerificationCommandSpec{spec})
	if e != nil || fp != start.CommandsFingerprint || !goalDAGApprovalArgumentsEqualV1(prop.Arguments, p.command.Arguments) {
		return ErrWorkflowApprovalStale
	}
	raw, e := store.OpenBounded(*start.PlanRef, workflowScriptPlanMaxBytes)
	if e != nil {
		return e
	}
	want := contract.VerificationPlanSpec{Version: contract.VerificationPlanVersion, VerificationID: start.VerificationID, ConfigFingerprint: p.cfg.Fingerprint(), LastMutationSeq: 0, CommandsFingerprint: fp, Commands: []contract.VerificationCommandSpec{spec}, Acceptance: p.script.Acceptance}
	expected, e := contract.EncodeRedactedJSON(want)
	if e != nil || !bytes.Equal(raw, expected) {
		return ErrWorkflowApprovalStale
	}
	return nil
}
func goalDAGApprovalArgumentsEqualV1(a, b []byte) bool {
	x, e := canonicaljson.Marshal(json.RawMessage(a))
	y, f := canonicaljson.Marshal(json.RawMessage(b))
	return e == nil && f == nil && bytes.Equal(x, y)
}

func (p *goalDAGProgramApprovalOwnerV1) originalJournal(j ports.Journal, started bool) error {
	if p == nil || p.self != p || j == nil {
		return ErrTaskConflict
	}
	original, e := goalDAGWorkerJournalObjectV1(p.child)
	if e != nil || !os.SameFile(original, p.journalPin.db) || original.Mode() != p.journalPin.db.Mode() {
		return errors.Join(ErrTaskConflict, e)
	}
	l, ok := j.(ports.RunLister)
	if !ok {
		return ErrTaskConflict
	}
	ids, e := l.RunIDs(p.ctx)
	want := []domain.RunID{p.workerEvents[0].RunID, p.selected.RunID}
	slices.Sort(want)
	if e != nil || !slices.Equal(ids, want) {
		return ErrTaskConflict
	}
	worker, e := j.Load(p.ctx, p.workerEvents[0].RunID)
	if e != nil || !reflect.DeepEqual(worker, p.workerEvents) {
		return ErrTaskConflict
	}
	program, e := j.Load(p.ctx, p.selected.RunID)
	if e != nil {
		return e
	}
	n := len(p.programEvents)
	if len(program) < n || !reflect.DeepEqual(program[:n], p.programEvents) {
		return ErrWorkflowApprovalStale
	}
	if !started {
		if len(program) != n {
			return ErrWorkflowApprovalStale
		}
		return nil
	}
	if len(program) != n+3 || program[n].Type != domain.EventApprovalGranted || program[n+1].Type != domain.EventPolicyDecided || program[n+2].Type != domain.EventOperationStarted {
		return ErrWorkflowApprovalStale
	}
	for _, ev := range program[n:] {
		if ev.OperationID == nil || *ev.OperationID != p.selected.OperationID {
			return ErrWorkflowApprovalStale
		}
	}
	var grant struct {
		Fingerprint string                      `json:"fingerprint"`
		Credit      *domain.ApprovalWaitGrantV1 `json:"approval_wait_credit_v1"`
	}
	var pd struct {
		Effect      string `json:"effect"`
		Rule        string `json:"rule"`
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal(program[n].Payload, &grant) != nil || grant.Fingerprint != p.selected.Fingerprint || json.Unmarshal(program[n+1].Payload, &pd) != nil || pd.Effect != "allow" || pd.Rule != "approved_once" || pd.Fingerprint != p.selected.Fingerprint {
		return ErrWorkflowApprovalStale
	}
	if p.cfg.Budget.MaxApprovalWaitSeconds != 0 {
		if grant.Credit == nil || grant.Credit.AskSequence != p.selected.AskSequence || grant.Credit.AskEventHash != p.selected.AskEventHash || !grant.Credit.CutoffAt.Equal(p.approvalAt) {
			return ErrWorkflowApprovalStale
		}
	} else if grant.Credit != nil {
		return ErrWorkflowApprovalStale
	}
	run, e := domain.Replay(program)
	if e != nil || run.PendingOperation == nil || run.PendingOperation.ID != p.selected.OperationID || run.PendingOperation.ToolName != "exec_command" || run.PendingOperation.SideEffectClass != "process" || run.PendingOperation.StartedEventHash != program[n+2].EventHash {
		return ErrWorkflowApprovalStale
	}
	return nil
}

func (p *goalDAGProgramApprovalOwnerV1) openBootJournal(workspace, state, hash string, cfg config.Config) (*journalsqlite.Journal, *lock.Lock, error) {
	if p == nil || p.self != p || !p.bootUsed.CompareAndSwap(false, true) || !reflect.DeepEqual(cfg, p.cfg) || workspace != p.child.scope.Workspace || state != p.child.scope.StateDir || hash != p.child.hash || p.lockInfo == nil {
		return nil, nil, ErrTaskConflict
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(state, hash), p.lockInfo)
	if e != nil {
		return nil, nil, e
	}
	fail := func(e error) (*journalsqlite.Journal, *lock.Lock, error) {
		return nil, nil, errors.Join(e, lease.Release())
	}
	if !p.journalPin.unchanged(p.child) {
		return fail(ErrTaskConflict)
	}
	if e = p.authority(p.ctx); e != nil {
		return fail(e)
	}
	j, e := journalsqlite.OpenExistingReadWriteContext(p.ctx, goalDAGWorkerJournalPathV1(p.child), p.journalPin.db)
	if e != nil {
		return fail(e)
	}
	if e = p.originalJournal(j, false); e != nil {
		return fail(errors.Join(e, j.Close()))
	}
	return j, lease, nil
}

type goalDAGProgramApprovalToolsV1 struct {
	agent.ToolRegistry
	owner   *goalDAGProgramApprovalOwnerV1
	journal ports.Journal
}

func (g goalDAGProgramApprovalToolsV1) VerificationEnvironmentReady(ctx context.Context, name string, args json.RawMessage) error {
	if name != "exec_command" || !goalDAGApprovalArgumentsEqualV1(args, g.owner.command.Arguments) {
		return ErrTaskConflict
	}
	if e := g.owner.authority(ctx); e != nil {
		return e
	}
	guard, ok := g.ToolRegistry.(agent.VerificationEnvironmentGuard)
	if !ok {
		return ErrTaskConflict
	}
	return guard.VerificationEnvironmentReady(ctx, name, args)
}
func (g goalDAGProgramApprovalToolsV1) Execute(ctx context.Context, name string, args json.RawMessage) contract.ToolResult {
	p := g.owner
	refuse := func() contract.ToolResult {
		return contract.ToolFailure("goal_dag_approval_scope_changed", "original Program approval scope changed; fixed command not started")
	}
	if name != "exec_command" || !ports.IsFixedVerificationCommand(ctx) || !goalDAGApprovalArgumentsEqualV1(args, p.command.Arguments) || !p.commandUsed.CompareAndSwap(false, true) || ctx.Err() != nil {
		return refuse()
	}
	if p.authority(ctx) != nil || p.originalJournal(g.journal, true) != nil || ctx.Err() != nil {
		return refuse()
	}
	p.commandDelegated.Store(true)
	return g.ToolRegistry.Execute(ctx, name, args)
}

// This sole private approval route accepts a newly explicit human decision.
// The original pending Ask (not a reconstructed launch token) controls identity.
func (service Service) approveGoalDAGProgramV1(ctx context.Context, parentInput TaskScope, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, s goalDAGProgramApprovalSelectionV1, approval ports.Approval, onEvent EventSink) (out goalDAGProgramApprovalOutcomeV1, retErr error) {
	at := time.Now().UTC() // trusted entry clock, before any preflight or lock wait
	if ctx == nil || ctx.Err() != nil || !approval.Approve || approval.Fingerprint == "" || approval.Fingerprint != s.Fingerprint || s.WorkflowHead.Sequence != 4 || s.RunID == "" || s.OperationID == "" || s.AskSequence == 0 || !workflow.IsGoalDAGClaimWorkflowIDV1(s.WorkflowID) {
		return out, ErrWorkflowApprovalStale
	}
	reason, e := validWorkflowReason(approval.Reason)
	if e != nil {
		return out, e
	}
	approval.Reason = reason
	plan, e = plan.Normalize()
	if e != nil {
		return out, e
	}
	node, ok := goalDAGFindNodeV1(plan, item.TaskID)
	if !ok || len(node.DependsOn) != 0 || len(item.DependsOn) != 0 || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID {
		return out, ErrTaskConflict
	}
	parent, e := observeGoalDAGScopeV1(parentInput)
	if e != nil {
		return out, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return out, e
	}
	child, e := goalDAGPreparationObserveChildV1(item.Scope, parent, node)
	if e != nil {
		return out, e
	}
	if e = rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir); e != nil {
		return out, e
	}
	out.WorkflowID, out.RunID = s.WorkflowID, s.RunID
	p := &goalDAGProgramApprovalOwnerV1{service: service, ctx: ctx, parent: parent, child: child, plan: plan, node: node, selected: s, approvalAt: at}
	p.self = p
	wfLock := workflowInstanceLockPath(child.scope.StateDir, child.hash, s.WorkflowID)
	info, e := os.Lstat(wfLock)
	if e != nil {
		return out, e
	}
	wl, e := lock.AcquireExistingPinned(wfLock, info)
	if e != nil {
		return out, e
	}
	defer wl.Release()
	runLock := workspaceLockPath(child.scope.StateDir, child.hash)
	p.lockInfo, e = os.Lstat(runLock)
	if e != nil {
		return out, e
	}
	cl, e := lock.AcquireExistingPinned(runLock, p.lockInfo)
	if e != nil {
		return out, e
	}
	e = p.preflight(ctx)
	e = errors.Join(e, cl.Release())
	if e != nil {
		return out, e
	}
	ctx, cancel := context.WithDeadline(ctx, p.pin.grant.Decision.ExpiresAt)
	defer cancel()
	p.ctx = ctx
	options := ResumeOptions{RunID: s.RunID, Workspace: child.scope.Workspace, StateDir: child.scope.StateDir, Config: p.cfg, Approval: approval, ExpectedApprovalOperationID: s.OperationID, approvalWaitAt: at, verificationSubject: p.script.SubjectVersion, OnEvent: onEvent}
	// Fail expired/stale budgets before mutable Boot; same entry instant is used again by the native drive.
	budget, budgetCancel, _, e := approvalWaitBudgetContext(ctx, p.programEvents, p.cfg, options)
	if e != nil {
		return out, e
	}
	e = budget.Err()
	budgetCancel()
	if e != nil {
		return out, e
	}
	service.goalDAGProgramApprovalBoot = p
	service.NewProvider = func(cfg config.Config) (ports.Provider, error) {
		if !reflect.DeepEqual(cfg, p.cfg) {
			return nil, ErrTaskConflict
		}
		return goalDAGProgramNoTransportV1{}, nil
	}
	boot, e := service.assembleBoot(child.scope.Workspace, child.scope.StateDir, p.cfg, onEvent)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, boot.Close()) }()
	if boot.Gate == nil || boot.Gate.ExecMode != policy.Ask || len(boot.Verification) != 1 || !reflect.DeepEqual(boot.Verification[0], p.command) || !p.bootUsed.Load() {
		return out, ErrTaskConflict
	}
	if e = p.authority(ctx); e != nil {
		return out, e
	}
	if e = p.originalJournal(boot.Journal, false); e != nil {
		return out, e
	}
	boot.Loop.Acceptance = p.script.Acceptance
	boot.Loop.Delegator = nil
	boot.Loop.NoReplayOnInterrupt = true
	zero := uint64(0)
	boot.Loop.WorkflowModelRequestAllowance = &zero
	boot.Loop.Tools = goalDAGProgramApprovalToolsV1{ToolRegistry: boot.Loop.Tools, owner: p, journal: boot.Journal}
	_, runErr := service.driveWorkflowScriptRun(ctx, boot, p.programEvents[0], options, nil)
	out.CommandDelegated = p.commandDelegated.Load()
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	final, e := boot.Journal.Load(observe, s.RunID)
	if e != nil {
		return out, errors.Join(runErr, e)
	}
	if len(final) < len(p.programEvents) || !reflect.DeepEqual(final[:len(p.programEvents)], p.programEvents) {
		return out, errors.Join(runErr, ErrTaskConflict)
	}
	r, e := domain.Replay(final)
	if e != nil {
		return out, errors.Join(runErr, e)
	}
	out.RunObserved = true
	out.RunPhase = r.Phase()
	info, e = goalDAGWorkerJournalObjectV1(child)
	if e != nil || !os.SameFile(info, p.journalPin.db) || info.Mode() != p.journalPin.db.Mode() {
		return out, errors.Join(runErr, ErrTaskConflict, e)
	}
	ids, e := boot.Journal.RunIDs(observe)
	wantIDs := []domain.RunID{p.workerEvents[0].RunID, s.RunID}
	slices.Sort(wantIDs)
	if e != nil || !slices.Equal(ids, wantIDs) {
		return out, errors.Join(runErr, ErrTaskConflict, e)
	}
	worker, e := boot.Journal.Load(observe, p.workerEvents[0].RunID)
	if e != nil || !reflect.DeepEqual(worker, p.workerEvents) {
		return out, errors.Join(runErr, ErrTaskConflict, e)
	}
	for _, event := range final {
		if event.Type == domain.EventModelRequestStarted {
			return out, errors.Join(runErr, ErrTaskConflict)
		}
	}
	if e = checkRunArtifactReferences(final, child.scope.StateDir, child.hash); e != nil {
		return out, errors.Join(runErr, e)
	}
	if e = p.authority(observe); e != nil {
		return out, errors.Join(runErr, e)
	}
	// No Workflow settlement, Program retry, Review or Task acceptance.
	return out, runErr
}
