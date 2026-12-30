// [INPUT]: exact original selected ordinary Task and independently confirmed Program failure.
// [OUTPUT]: historical identity and one direct failed required check, never current compatibility or cause.
package app

import (
	"context"
	"encoding/json"
	"reflect"

	verifyview "github.com/fxbin/yifold/internal/app/internal/verification"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

type FailedManualSkillReuseQuery AcceptedManualSkillReuseQuery

func (q FailedManualSkillReuseQuery) Valid() bool { return AcceptedManualSkillReuseQuery(q).Valid() }

type FailedManualSkillReuseReceipt struct {
	HistoricalOnly                  bool               `json:"historical_only"`
	ReviewOnly                      bool               `json:"review_only"`
	TaskNotAccepted                 bool               `json:"task_not_accepted"`
	IndependentReviewNotStarted     bool               `json:"independent_review_not_started"`
	EffectNotMeasured               bool               `json:"effect_not_measured"`
	CurrentCompatibilityNotVerified bool               `json:"current_compatibility_not_verified"`
	CausalUnfitnessNotEstablished   bool               `json:"causal_unfitness_not_established"`
	WorkspaceHash                   string             `json:"workspace_hash"`
	TaskID                          TaskID             `json:"task_id"`
	TaskRevision                    uint64             `json:"task_revision"`
	CriterionID                     string             `json:"criterion_id"`
	AcceptanceDigest                string             `json:"acceptance_digest"`
	WorkflowID                      string             `json:"workflow_id"`
	WorkflowSequence                uint64             `json:"workflow_sequence"`
	Name                            string             `json:"name"`
	PackageDigest                   string             `json:"package_digest"`
	PackageBytes                    int64              `json:"package_bytes"`
	SkillSHA256                     string             `json:"skill_sha256"`
	ContentDigest                   string             `json:"content_digest"`
	SourceDigest                    string             `json:"source_digest"`
	WorkerRunID                     domain.RunID       `json:"worker_run_id"`
	ProgramRunID                    domain.RunID       `json:"program_run_id"`
	WorkerTerminalSequence          uint64             `json:"worker_terminal_sequence"`
	WorkerTerminalEventHash         string             `json:"worker_terminal_event_hash"`
	ProgramTerminalSequence         uint64             `json:"program_terminal_sequence"`
	ProgramTerminalEventHash        string             `json:"program_terminal_event_hash"`
	LoadOperationID                 domain.OperationID `json:"load_operation_id"`
	LoadSucceededSequence           uint64             `json:"load_succeeded_sequence"`
	LoadSucceededEventHash          string             `json:"load_succeeded_event_hash"`
	LoadAppendedSequence            uint64             `json:"load_appended_sequence"`
	LoadAppendedEventHash           string             `json:"load_appended_event_hash"`
	FailedCheckID                   string             `json:"failed_check_id"`
	FindingID                       string             `json:"finding_id"`
	FailedOperationID               domain.OperationID `json:"failed_operation_id"`
	FailedSequence                  uint64             `json:"failed_sequence"`
	FailedEventHash                 string             `json:"failed_event_hash"`
	FailedResultSHA256              string             `json:"failed_result_sha256"`
	ExitCode                        int                `json:"exit_code"`
}

const failedManualSkillReuseMaxEvents = 20000

// This new narrow historical path does not reinterpret any accepted evidence.
// Only the original active unaccepted finite Task with one terminal Worker,
// one direct failed Program and an unstarted Review/accept can match.
func failedManualSkillReuseOrdinary(v TaskView, q FailedManualSkillReuseQuery) bool {
	return failedManualSkillReuseOrdinaryMode(v, q, false)
}

// 两种原创建标记互斥；历史单文档路径不尝试双文档回退。
func failedManualSkillReuseOrdinaryMode(v TaskView, q FailedManualSkillReuseQuery, reference bool) bool {
	b, w := v.WorkflowBinding, v.Workflow
	if v.ID != q.TaskID || v.Revision != q.TaskRevision || v.WorkspaceHash != q.WorkspaceHash || v.State != task.Active || v.Completion != nil || len(v.Assignments) != 0 ||
		v.Definition.IssueSource != nil || v.WorkerDecisionThroughReviewAcceptance != nil || b == nil || w == nil || !b.Attached || w.ReviewedManualSkillSelectedV1 == reference || w.ReviewedManualReferenceSkillSelectedV1 != reference ||
		b.WorkflowID != limitedReviewedWorkflowID(*b) || b.PlanMode != "" || b.ReworkAttempts != 0 || b.MaxModelRequests == 0 || b.MaxModelRequests > taskDeliverySelectionMaxJSInteger ||
		b.AuthorizedRevision == 0 || b.AuthorizedRevision > taskDeliverySelectionMaxJSInteger-2 || v.Revision != b.AuthorizedRevision+2 ||
		!contract.ValidEvidenceDigest(b.ReviewedPlanDigest) || !contract.ValidEvidenceDigest(b.DefinitionArtifact.SHA256) || !contract.ValidEvidenceDigest(b.ConfigFingerprint) ||
		b.PreparedGoalSequenceDigest != "" || b.GoalSequenceDigest != "" || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil || b.GoalParallelBatch != nil ||
		w.TaskID != string(v.ID) || w.TaskState != string(task.Active) || w.WorkspaceHash != q.WorkspaceHash || w.WorkflowID != b.WorkflowID || w.ConfigFingerprint != b.ConfigFingerprint ||
		w.Authorization != workflow.TaskWorkflowAuthorization || w.PlanMode != "" || w.HostLaunch != nil || w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || w.LastRetry != nil || len(w.RetryTargets) != 0 ||
		!w.Finished || w.FinishState != workflow.RunStateFailed || w.ResumeIndex != workflowVerificationProgram || len(w.Steps) != 4 || w.Verification == nil ||
		w.Verification.Evaluation.Verdict != contract.VerdictFailed || w.Verification.Evaluation.AcceptanceDigest != v.Definition.AcceptanceDigest {
		return false
	}
	r := w.Verification
	if r.ResearchProvenance != nil || r.BatchResearchProvenance != nil || r.BatchSecondResearchProvenance != nil || r.WorkerRunID == "" || r.ProgramRunID == "" || r.WorkerRunID == r.ProgramRunID || r.ReviewRunID != "" {
		return false
	}
	ids := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	runs := []domain.RunID{r.WorkerRunID, r.ProgramRunID, "", ""}
	states := []workflow.StepState{workflow.StepSucceeded, workflow.StepFailed, workflow.StepPending, workflow.StepPending}
	for i, s := range w.Steps {
		if s.ID != ids[i] || s.Kind != kinds[i] || s.State != string(states[i]) || s.RunID != runs[i] {
			return false
		}
		if i < 2 {
			if len(s.Attempts) != 1 || s.Attempts[0].Number != 1 || s.Attempts[0].RunID != runs[i] || s.Attempts[0].State != states[i] || s.Attempts[0].Terminal == nil {
				return false
			}
		} else if len(s.Attempts) != 0 {
			return false
		}
	}
	return true
}

// MVP excludes incomplete/denied/reconciled/opaque/retired execution.
// The Program must be a single fixed verification operation with direct
// failure, no model/dynamic tool proposals. No human-actor claim is emitted
// for the historical fixed-script approval (its legacy grant omits actor).
func failedManualSkillReuseHistory(events []domain.Event, program bool) bool {
	if len(events) == 0 || len(events) > failedManualSkillReuseMaxEvents || events[0].Type != domain.EventRunCreated || events[len(events)-1].Type != domain.EventRunCompleted {
		return false
	}
	starts, failures, proposals, verifyStarts, verifyEnds := 0, 0, 0, 0, 0
	for _, e := range events {
		switch e.Type {
		case domain.EventOperationReconciled, domain.EventOperationCancelled, domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1, domain.EventModelRequestFailed:
			return false
		case domain.EventModelRequestStarted, domain.EventModelResponseFinished, domain.EventToolCallProposed:
			if program {
				return false
			}
		case domain.EventOperationSucceeded:
			if program {
				return false
			}
		case domain.EventOperationFailed:
			if !program {
				return false
			}
			failures++
		case domain.EventVerificationCommandProposed:
			if !program {
				return false
			}
			proposals++
		case domain.EventVerificationStarted:
			if program {
				verifyStarts++
			}
		case domain.EventVerificationFinished:
			if program {
				verifyEnds++
			}
		case domain.EventOperationStarted:
			starts++
			var fact struct {
				ToolName        string `json:"tool_name"`
				SideEffectClass string `json:"side_effect_class"`
				MutationBarrier bool   `json:"mutation_barrier"`
				PlannedPath     string `json:"planned_path"`
				PlannedAfter    string `json:"planned_after"`
			}
			if json.Unmarshal(e.Payload, &fact) != nil || fact.ToolName == "" {
				return false
			}
			if program {
				if fact.ToolName != "exec_command" || fact.SideEffectClass != string(contract.SideEffectProcess) || fact.MutationBarrier {
					return false
				}
			} else {
				switch fact.SideEffectClass {
				case string(contract.SideEffectNone):
					if fact.MutationBarrier {
						return false
					}
				case string(contract.SideEffectWorkspace):
					if fact.ToolName != "apply_patch" || fact.PlannedPath == "" || !contract.ValidEvidenceDigest(fact.PlannedAfter) {
						return false
					}
				default:
					return false
				}
			}
		}
	}
	return !program || (starts == 1 && failures == 1 && proposals == 1 && verifyStarts == 1 && verifyEnds == 1)
}

// Require the actual original proposal→ask policy→Ask→Grant→allow once→start→
// failure chronology and exact fingerprint in the original operation. Legacy
// Program grants may omit actor; no actor or additional authority is inferred.
func failedManualSkillProgramApproval(events []domain.Event, terminal domain.Event) bool {
	if terminal.Type != domain.EventOperationFailed || terminal.OperationID == nil || terminal.TurnID == nil || !reuseComparisonEventHash(terminal) {
		return false
	}
	var proposal, askPolicy, ask, grant, allowPolicy, start domain.Event
	fingerprint := ""
	for _, e := range events {
		if e.OperationID == nil || *e.OperationID != *terminal.OperationID {
			continue
		}
		if e.RunID != terminal.RunID || e.WorkspaceHash != terminal.WorkspaceHash || e.TurnID == nil || *e.TurnID != *terminal.TurnID || !reuseComparisonEventHash(e) {
			return false
		}
		assign := func(dst *domain.Event) bool {
			if dst.Seq != 0 {
				return false
			}
			*dst = e
			return true
		}
		switch e.Type {
		case domain.EventVerificationCommandProposed:
			if !assign(&proposal) {
				return false
			}
		case domain.EventPolicyDecided:
			if reuseComparisonPolicy(e, terminal, "ask", "verification_process_execution", "") {
				if !assign(&askPolicy) {
					return false
				}
			} else if reuseComparisonPolicy(e, terminal, "allow", "approved_once", "") {
				if !assign(&allowPolicy) {
					return false
				}
			} else {
				return false
			}
		case domain.EventApprovalRequested:
			var p struct {
				Fingerprint string `json:"fingerprint"`
			}
			if !assign(&ask) || json.Unmarshal(e.Payload, &p) != nil || !contract.ValidEvidenceDigest(p.Fingerprint) {
				return false
			}
			fingerprint = p.Fingerprint
		case domain.EventApprovalGranted:
			var p struct {
				Fingerprint string `json:"fingerprint"`
				Actor       string `json:"actor"`
			}
			if !assign(&grant) || json.Unmarshal(e.Payload, &p) != nil || p.Fingerprint != fingerprint || (p.Actor != "" && p.Actor != "user") {
				return false
			}
		case domain.EventOperationStarted:
			if !assign(&start) {
				return false
			}
		case domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1, domain.EventOperationCancelled, domain.EventOperationReconciled:
			return false
		}
	}
	return proposal.Seq > 0 && proposal.Seq < askPolicy.Seq && askPolicy.Seq < ask.Seq && ask.Seq < grant.Seq && grant.Seq < allowPolicy.Seq && allowPolicy.Seq < start.Seq && start.Seq < terminal.Seq &&
		reuseComparisonPolicy(askPolicy, terminal, "ask", "verification_process_execution", fingerprint) && reuseComparisonPolicy(allowPolicy, terminal, "allow", "approved_once", fingerprint)
}

type failedManualSkillProgramWitness struct {
	checkID, findingID, resultSHA string
	terminal                      domain.Event
	exitCode                      int
}

func failedManualSkillProgramProof(state, hash string, wid workflow.ID, worker, program domain.RunProjection, workerEvents, events []domain.Event, acceptance contract.AcceptanceContract, criterion string, report *WorkflowVerificationReport) (failedManualSkillProgramWitness, error) {
	var z failedManualSkillProgramWitness
	if report == nil || worker.State != domain.RunCompleted || program.State != domain.RunCompleted || program.VerificationSucceeded || worker.ID == program.ID || program.LastVerificationSeq < 2 || program.LastVerificationSeq >= uint64(len(events)) || !failedManualSkillReuseHistory(events, true) {
		return z, ErrTaskUnverified
	}
	version, e := workflowObservedRunVersion(worker, workerEvents)
	if e != nil || version == "" {
		return z, ErrTaskUnverified
	}
	// Prove original RunCreated is the fixed verify plan linked to this
	// Workflow, node, frozen criterion and exact Worker subject.
	var created struct {
		TaskRef          *contract.Ref `json:"task_ref"`
		MaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if json.Unmarshal(events[0].Payload, &created) != nil || created.MaxModelRequests != 0 || created.TaskRef == nil || created.TaskRef.MediaType != workflowScriptPlanMediaType {
		return z, ErrTaskUnverified
	}
	store := artifact.Store{Root: manifestArtifactRoot(state, hash)}
	raw, e := store.OpenBounded(*created.TaskRef, workflowScriptPlanMaxBytes)
	var plan workflowScriptPlan
	if e != nil || int64(len(raw)) != created.TaskRef.Bytes || contract.DecodeToolArguments(raw, &plan) != nil || plan.Kind != workflowVerifyPlanKind || plan.WorkflowID != string(wid) || plan.StepID != taskProgramStepID || plan.SubjectVersion != version || plan.Acceptance == nil || !reflect.DeepEqual(*plan.Acceptance, acceptance) {
		return z, ErrTaskUnverified
	}
	if calls, e := plan.calls(); e != nil || len(calls) != 0 {
		return z, ErrTaskUnverified
	}
	finishIndex := int(program.LastVerificationSeq - 1)
	finishEvent := events[finishIndex]
	var finish domain.VerificationFinishedPayload
	if finishEvent.Type != domain.EventVerificationFinished || finishEvent.TurnID == nil || json.Unmarshal(finishEvent.Payload, &finish) != nil || finish.OK {
		return z, ErrTaskUnverified
	}
	start, ok := verifyview.FindStart(events, finishIndex, *finishEvent.TurnID, finish.VerificationID)
	if !ok || start.PlanRef == nil {
		return z, ErrTaskUnverified
	}
	command, ok := workflowFailedCommandOf(events[:finishIndex], *finishEvent.TurnID)
	if !ok || command.VerificationID != finish.VerificationID || command.PlanRef == nil || command.PlanRef.SHA256 != start.PlanRef.SHA256 || !failedManualSkillProgramApproval(events, command.terminal) {
		return z, ErrTaskUnverified
	}
	check, args, e := workflowBoundFailedCheck(&store, program, start, acceptance, command)
	if e != nil || check == "" {
		return z, ErrTaskUnverified
	}
	ref, exit, e := workflowProgramExitReceipt(&store, command.terminal, args)
	if e != nil || ref == nil || !contract.ValidEvidenceDigest(ref.SHA256) || !reuseComparisonEventHash(command.terminal) {
		return z, ErrTaskUnverified
	}
	// A capped/truncated result is not the complete direct witness promised
	// by this specific negative review. Internal args/stdout/stderr stay private.
	var terminalResult struct {
		Result contract.ToolResult `json:"result"`
	}
	var out struct {
		OutputCapped bool `json:"output_capped"`
	}
	if json.Unmarshal(command.terminal.Payload, &terminalResult) != nil || terminalResult.Result.Truncated || json.Unmarshal(terminalResult.Result.Data, &out) != nil || out.OutputCapped {
		return z, ErrTaskUnverified
	}
	input := workflowVerificationInputs{Acceptance: acceptance, WorkerRunID: worker.ID, ProgramRunID: program.ID, WorkspaceVersion: version, ProgramError: "program verification has no sufficient terminal evidence"}
	execution := workflowExecution{stateDir: state, workspaceHash: hash}
	findings, e := execution.workflowProgramFailureFindings(program, events, input)
	if e != nil || len(findings) == 0 {
		return z, ErrTaskUnverified
	}
	input.Findings.Confirmed = findings
	rebuilt, e := buildWorkflowVerificationReport(input)
	if e != nil {
		return z, ErrTaskUnverified
	}
	gotDigest, e := workflowVerificationDigest(&rebuilt)
	wantDigest, we := workflowVerificationDigest(report)
	if e != nil || we != nil || gotDigest != wantDigest {
		return z, ErrTaskUnverified
	}
	findingID := ""
	for _, f := range findings {
		if f.CriterionID == criterion {
			if findingID != "" || f.TargetID != string(worker.ID) || f.Category != workflowProgramFailureCategory || f.Status != contract.FindingConfirmed || len(f.EvidenceRefs) != 1 || f.EvidenceRefs[0].SHA256 != ref.SHA256 {
				return z, ErrTaskUnverified
			}
			findingID = f.ID
		}
	}
	if findingID == "" {
		return z, ErrTaskUnverified
	}
	return failedManualSkillProgramWitness{checkID: check, findingID: findingID, resultSHA: ref.SHA256, terminal: command.terminal, exitCode: exit}, nil
}

// ReadFailedManualSkillReuse proves an actual prior selected load and
// independently verified negative fixed check. Never reads current skills,
// provider settings or target file contents; never grants execution authority.
func (service Service) ReadFailedManualSkillReuse(ctx context.Context, input TaskScope, q FailedManualSkillReuseQuery) (FailedManualSkillReuseReceipt, error) {
	return service.readFailedManualSkillReuse(ctx, input, q, false, acceptedManualSkillReuseLoad)
}

// 共用原任务、冻结工作流、程序失败及冷读复核边界。加载回调仅重放历史。
func (service Service) readFailedManualSkillReuse(ctx context.Context, input TaskScope, q FailedManualSkillReuseQuery, reference bool, loadWitness func(*workflow.ManualSkillStartIntentV1, []domain.Event) (acceptedManualSkillLoadWitness, error)) (FailedManualSkillReuseReceipt, error) {
	var z FailedManualSkillReuseReceipt
	if ctx == nil || ctx.Err() != nil || !q.Valid() || input.Workspace == "" || input.StateDir == "" || loadWitness == nil {
		return z, ErrTaskUnverified
	}
	workspace, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || workspace != input.Workspace {
		return z, ErrTaskUnverified
	}
	state, si, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || state != input.StateDir {
		return z, ErrTaskUnverified
	}
	input.Config = config.Defaults()
	scope, hash, e := taskMemoryScope(input)
	if e != nil || scope.Workspace != workspace || scope.StateDir != state || hash != q.WorkspaceHash {
		return z, ErrTaskUnverified
	}
	current := func() bool {
		return ctx.Err() == nil && reviewedSkillSameDirectory(workspace, wi) && reviewedSkillSameDirectory(state, si)
	}
	if !current() {
		return z, ErrTaskUnverified
	}
	view, e := service.GetTask(ctx, scope, q.TaskID)
	if e != nil || !failedManualSkillReuseOrdinaryMode(view, q, reference) {
		return z, ErrTaskUnverified
	}
	report := view.Workflow.Verification
	snap, e := readTaskWorkflowSnapshot(ctx, state, hash, view.Task)
	if e != nil || snap.LastSeq != view.Workflow.Sequence || snap.LastSeq == 0 || snap.LastSeq > taskDeliverySelectionMaxJSInteger || string(snap.WorkflowID) != view.Workflow.WorkflowID || snap.SessionID != view.Workflow.SessionID ||
		!snap.Finished || snap.FinishState != workflow.RunStateFailed || snap.ResumeIndex != workflowVerificationProgram || snap.Paused || snap.LastRetry != nil || len(snap.RequiresReconcile) != 0 || snap.HostLaunch != nil || snap.GoalWorkerMemoryIntent != nil || snap.ManualSkillStartIntent == nil {
		return z, ErrTaskUnverified
	}
	intent := snap.ManualSkillStartIntent
	if intent.HasReference() != reference || intent.Name != q.Name || intent.PackageDigest != q.PackageDigest || intent.PreparedRevision != view.WorkflowBinding.AuthorizedRevision+1 || intent.PreparedRevision >= q.TaskRevision || !contract.ValidEvidenceDigest(intent.ReviewDigest) {
		return z, ErrTaskUnverified
	}
	def, e := verificationBoundDefinition(state, hash, snap)
	if e != nil || validateTaskWorkflowDefinition(view.Task, &def) != nil || def.Verification == nil || def.Verification.Digest != view.Definition.AcceptanceDigest {
		return z, ErrTaskUnverified
	}
	journal, e := openReadOnlyJournalContext(ctx, state, hash)
	if e != nil {
		return z, ErrTaskUnverified
	}
	defer journal.Close()
	if !current() {
		return z, ErrTaskUnverified
	}
	ids := []domain.RunID{report.WorkerRunID, report.ProgramRunID}
	steps := []string{taskWorkerStepID, taskProgramStepID}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify}
	states := []workflow.StepState{workflow.StepSucceeded, workflow.StepFailed}
	if len(snap.Attempts[taskReviewStepID]) != 0 || len(snap.Attempts["accept"]) != 0 {
		return z, ErrTaskUnverified
	}
	var runs [2]domain.RunProjection
	var histories [2][]domain.Event
	for i, step := range steps {
		if !current() || snap.Kinds[step] != kinds[i] || len(snap.Attempts[step]) != 1 {
			return z, ErrTaskUnverified
		}
		attempt := snap.Attempts[step][0]
		if attempt.Number != 1 || attempt.RunID != ids[i] || attempt.State != states[i] || attempt.Terminal == nil {
			return z, ErrTaskUnverified
		}
		r, events, e := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(snap.SessionID, kinds[i]), attempt)
		if e != nil || r.State != domain.RunCompleted || r.PendingApproval != nil || r.PendingOperation != nil || r.ParentRunID != "" || len(r.Children) != 0 || !failedManualSkillReuseHistory(events, i == 1) || checkRunArtifactReferences(events, state, hash) != nil || checkFrozenRunContract(events, state, hash) != nil {
			return z, ErrTaskUnverified
		}
		if i == 0 && verifyManualSkillRecordedAttempt(state, hash, snap, step, attempt, events) != nil {
			return z, ErrTaskUnverified
		}
		runs[i], histories[i] = r, events
	}
	load, e := loadWitness(intent, histories[0])
	if e != nil {
		return z, ErrTaskUnverified
	}
	failure, e := failedManualSkillProgramProof(state, hash, snap.WorkflowID, runs[0], runs[1], histories[0], histories[1], *def.Verification, q.CriterionID, report)
	if e != nil {
		return z, ErrTaskUnverified
	}
	wt, pt := histories[0][len(histories[0])-1], histories[1][len(histories[1])-1]
	if !reuseComparisonEventHash(wt) || !reuseComparisonEventHash(pt) {
		return z, ErrTaskUnverified
	}
	fresh, e := service.GetTask(ctx, scope, q.TaskID)
	if e != nil || !reflect.DeepEqual(view, fresh) || !current() {
		return z, ErrTaskUnverified
	}
	freshSnap, e := readTaskWorkflowSnapshot(ctx, state, hash, fresh.Task)
	if e != nil || !reflect.DeepEqual(snap, freshSnap) {
		return z, ErrTaskUnverified
	}
	for i, step := range steps {
		_, events, e := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(snap.SessionID, kinds[i]), snap.Attempts[step][0])
		if e != nil || !reflect.DeepEqual(histories[i], events) || checkRunArtifactReferences(events, state, hash) != nil || !current() {
			return z, ErrTaskUnverified
		}
	}
	return FailedManualSkillReuseReceipt{HistoricalOnly: true, ReviewOnly: true, TaskNotAccepted: true, IndependentReviewNotStarted: true, EffectNotMeasured: true, CurrentCompatibilityNotVerified: true, CausalUnfitnessNotEstablished: true,
		WorkspaceHash: hash, TaskID: q.TaskID, TaskRevision: q.TaskRevision, CriterionID: q.CriterionID, AcceptanceDigest: def.Verification.Digest, WorkflowID: string(snap.WorkflowID), WorkflowSequence: snap.LastSeq,
		Name: intent.Name, PackageDigest: intent.PackageDigest, PackageBytes: load.packageBytes, SkillSHA256: intent.SkillSHA256, ContentDigest: intent.ContentDigest, SourceDigest: intent.SourceDigest,
		WorkerRunID: ids[0], ProgramRunID: ids[1], WorkerTerminalSequence: wt.Seq, WorkerTerminalEventHash: wt.EventHash, ProgramTerminalSequence: pt.Seq, ProgramTerminalEventHash: pt.EventHash,
		LoadOperationID: load.operationID, LoadSucceededSequence: load.succeededSeq, LoadSucceededEventHash: load.succeededHash, LoadAppendedSequence: load.appendedSeq, LoadAppendedEventHash: load.appendedHash,
		FailedCheckID: failure.checkID, FindingID: failure.findingID, FailedOperationID: *failure.terminal.OperationID, FailedSequence: failure.terminal.Seq, FailedEventHash: failure.terminal.EventHash, FailedResultSHA256: failure.resultSHA, ExitCode: failure.exitCode}, nil
}
