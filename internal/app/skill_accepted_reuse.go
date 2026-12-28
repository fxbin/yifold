// [INPUT]: explicitly selected original accepted Task, criterion and exact reviewed skill identity.
// [OUTPUT]: historical first Worker load and independent accepted criterion evidence, not current skill state.
// [POS]: read-only Journal replay; no model, tool execution, package lookup, permission or efficacy claim.
package app

import (
	"context"
	"encoding/json"
	"os"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// AcceptedManualSkillReuseQuery is an exact original Task and reviewed package selection.
// No caller-selected Run, operation, artifact path or current skill body is accepted.
type AcceptedManualSkillReuseQuery struct {
	WorkspaceHash string `json:"workspace_hash"`
	TaskID        TaskID `json:"task_id"`
	TaskRevision  uint64 `json:"task_revision"`
	CriterionID   string `json:"criterion_id"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
}

func (q AcceptedManualSkillReuseQuery) Valid() bool {
	return contract.ValidEvidenceDigest(q.WorkspaceHash) && taskDeliverySelectionTaskID.MatchString(string(q.TaskID)) && q.TaskRevision > 0 && q.TaskRevision <= taskDeliverySelectionMaxJSInteger &&
		skillCandidateSourceIdentifier(q.CriterionID) && ValidReviewedWorkspaceSkillName(q.Name) && contract.ValidEvidenceDigest(q.PackageDigest)
}

// AcceptedManualSkillReuseReceipt proves that a selected exact package was
// actually loaded and admitted into the original Worker history and that the
// original independent criterion passed and its Task was explicitly accepted.
// It is not a causal, wire-delivery, current-package or future-safety proof.
type AcceptedManualSkillReuseReceipt struct {
	HistoricalOnly         bool                  `json:"historical_only"`
	EffectNotMeasured      bool                  `json:"effect_not_measured"`
	Source                 AcceptedTaskCriterion `json:"source"`
	WorkflowID             workflow.ID           `json:"workflow_id"`
	WorkflowSequence       uint64                `json:"workflow_sequence"`
	Name                   string                `json:"name"`
	PackageDigest          string                `json:"package_digest"`
	PackageBytes           int64                 `json:"package_bytes"`
	SkillSHA256            string                `json:"skill_sha256"`
	ContentDigest          string                `json:"content_digest"`
	SourceDigest           string                `json:"source_digest"`
	WorkerRunID            domain.RunID          `json:"worker_run_id"`
	ProgramRunID           domain.RunID          `json:"program_run_id"`
	ProgramEvidenceSHA256  string                `json:"program_evidence_sha256"`
	CheckIDs               []string              `json:"check_ids"`
	LoadOperationID        domain.OperationID    `json:"load_operation_id"`
	LoadSucceededSequence  uint64                `json:"load_succeeded_sequence"`
	LoadSucceededEventHash string                `json:"load_succeeded_event_hash"`
	LoadAppendedSequence   uint64                `json:"load_appended_sequence"`
	LoadAppendedEventHash  string                `json:"load_appended_event_hash"`
}

// acceptedManualSkillReuseOrdinary selects only the existing finite four-step
// manual-skill ordinary Task. Its historical config need not still be active.
func acceptedManualSkillReuseOrdinary(v TaskView, q AcceptedManualSkillReuseQuery) bool {
	return acceptedManualSkillReuseOrdinaryMode(v, q, false)
}

func acceptedManualSkillReuseOrdinaryMode(v TaskView, q AcceptedManualSkillReuseQuery, reference bool) bool {
	b, w := v.WorkflowBinding, v.Workflow
	if v.ID != q.TaskID || v.Revision != q.TaskRevision || v.WorkspaceHash != q.WorkspaceHash || v.State != task.Completed || v.Completion == nil || len(v.Assignments) != 0 ||
		v.Definition.IssueSource != nil || v.WorkerDecisionThroughReviewAcceptance != nil || b == nil || w == nil || !b.Attached || w.ReviewedManualSkillSelectedV1 == reference || w.ReviewedManualReferenceSkillSelectedV1 != reference ||
		b.WorkflowID != limitedReviewedWorkflowID(*b) || b.PlanMode != "" || b.ReworkAttempts != 0 || b.MaxModelRequests == 0 || b.MaxModelRequests > taskDeliverySelectionMaxJSInteger ||
		!contract.ValidEvidenceDigest(b.ReviewedPlanDigest) || !contract.ValidEvidenceDigest(b.DefinitionArtifact.SHA256) || !contract.ValidEvidenceDigest(b.ConfigFingerprint) ||
		b.PreparedGoalSequenceDigest != "" || b.GoalSequenceDigest != "" || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil || b.GoalParallelBatch != nil ||
		w.TaskID != string(v.ID) || w.TaskState != string(task.Completed) || w.WorkspaceHash != q.WorkspaceHash || w.WorkflowID != b.WorkflowID || w.ConfigFingerprint != b.ConfigFingerprint ||
		w.Authorization != workflow.TaskWorkflowAuthorization || w.PlanMode != "" || w.HostLaunch != nil || w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 ||
		!w.Finished || w.FinishState != workflow.RunStateCompleted || w.ResumeIndex != -1 || len(w.Steps) != 4 || w.Verification == nil ||
		w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Verification.Evaluation.AcceptanceDigest != v.Definition.AcceptanceDigest {
		return false
	}
	report := w.Verification
	if report.ResearchProvenance != nil || report.BatchResearchProvenance != nil || report.BatchSecondResearchProvenance != nil || report.WorkerRunID == "" || report.ProgramRunID == "" || report.ReviewRunID == "" ||
		report.WorkerRunID == report.ProgramRunID || report.WorkerRunID == report.ReviewRunID || report.ProgramRunID == report.ReviewRunID {
		return false
	}
	ids := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	runs := []domain.RunID{report.WorkerRunID, report.ProgramRunID, report.ReviewRunID, ""}
	for i, step := range w.Steps {
		if step.ID != ids[i] || step.Kind != kinds[i] || step.State != string(workflow.StepSucceeded) || step.RunID != runs[i] || i < 3 && len(step.Attempts) != 1 {
			return false
		}
	}
	return true
}

type acceptedManualSkillLoadWitness struct {
	operationID                 domain.OperationID
	succeededSeq, appendedSeq   uint64
	succeededHash, appendedHash string
	packageBytes                int64
}

// acceptedManualSkillReuseLoad uses the actual historical acceptance reducer
// and a loader that always refuses. A selection, proposal, or operation success
// without the matching successful ToolResultAppended cannot establish loading.
// Preserve the first successful accepted result, not a count of repeated reads.
func acceptedManualSkillReuseLoad(intent *workflow.ManualSkillStartIntentV1, events []domain.Event) (acceptedManualSkillLoadWitness, error) {
	var zero acceptedManualSkillLoadWitness
	if intent == nil || intent.HasReference() || len(events) == 0 || events[0].Type != domain.EventRunCreated || events[0].RunID == "" {
		return zero, ErrTaskUnverified
	}
	source := &skills.Skill{}
	pin := skills.ReviewedManualPin{Name: intent.Name, SHA256: intent.SkillSHA256, SourceDigest: intent.SourceDigest, ContentDigest: intent.ContentDigest}
	if err := source.BindReviewedManual(pin, func(context.Context) (contract.SkillContent, error) {
		return contract.SkillContent{}, ErrTaskUnverified
	}); err != nil {
		return zero, ErrTaskUnverified
	}
	h := skills.NewHistory(source)
	if h.BeginReplay(events) != nil {
		return zero, ErrTaskUnverified
	}
	var witness acceptedManualSkillLoadWitness
	for _, event := range events {
		if event.RunID != events[0].RunID || h.ReplayEvent(event) != nil {
			return zero, ErrTaskUnverified
		}
		if witness.appendedSeq != 0 || event.Type != domain.EventToolResultAppended {
			continue
		}
		for _, content := range source.ActiveSkills() {
			if content.Name != intent.Name {
				continue
			}
			if verifyManualSkillContent(intent, content) != nil || event.OperationID == nil || *event.OperationID == "" || event.TurnID == nil ||
				event.Seq > taskDeliverySelectionMaxJSInteger || !contract.ValidEvidenceDigest("sha256:"+event.EventHash) {
				return zero, ErrTaskUnverified
			}
			pkg, err := skills.ReviewedSingleFileSkillPackageDigest(intent.Name, content.SHA256, content.Resources[0].Bytes)
			if err != nil || pkg != intent.PackageDigest {
				return zero, ErrTaskUnverified
			}
			var start domain.Event
			for _, e := range events {
				if e.Type == domain.EventOperationStarted && e.OperationID != nil && *e.OperationID == *event.OperationID {
					if start.Seq != 0 {
						return zero, ErrTaskUnverified
					}
					start = e
				}
			}
			var planned candidateSourceStart
			if start.Seq == 0 || json.Unmarshal(start.Payload, &planned) != nil || planned.ToolName != "skill" || (planned.SideEffectClass != "" && planned.SideEffectClass != "none") {
				return zero, ErrTaskUnverified
			}
			op, ok := candidateSourceOperationAt(events, start, "skill")
			if !ok || op.appended.Seq != event.Seq || op.appended.EventHash != event.EventHash {
				return zero, ErrTaskUnverified
			}
			witness = acceptedManualSkillLoadWitness{operationID: *event.OperationID, succeededSeq: op.succeeded.Seq, succeededHash: op.succeeded.EventHash, appendedSeq: event.Seq, appendedHash: event.EventHash, packageBytes: content.Resources[0].Bytes}
		}
	}
	if witness.appendedSeq == 0 {
		return zero, ErrTaskUnverified
	}
	return witness, nil
}

// ReadAcceptedManualSkillReuse reads the original accepted Task and its
// immutable three Runs twice at the Task boundary. It never reads or requires
// the currently installed or candidate skill, nor reinterprets the original
// acceptance with current settings.
func (service Service) ReadAcceptedManualSkillReuse(ctx context.Context, input TaskScope, q AcceptedManualSkillReuseQuery) (AcceptedManualSkillReuseReceipt, error) {
	return service.readAcceptedManualSkillReuse(ctx, input, q, false, acceptedManualSkillReuseLoad)
}

// readAcceptedManualSkillReuse shares the exact original Task/Program/Review
// proof. The caller must select the existing single or separate reference
// intent before loading any Worker history; there is no fallback.
func (service Service) readAcceptedManualSkillReuse(ctx context.Context, input TaskScope, q AcceptedManualSkillReuseQuery, reference bool, loadWitness func(*workflow.ManualSkillStartIntentV1, []domain.Event) (acceptedManualSkillLoadWitness, error)) (AcceptedManualSkillReuseReceipt, error) {
	var zero AcceptedManualSkillReuseReceipt
	if ctx == nil || ctx.Err() != nil || !q.Valid() || input.Workspace == "" || input.StateDir == "" {
		return zero, ErrTaskUnverified
	}
	workspace, wi, err := reviewedSkillPhysicalDirectory(input.Workspace)
	if err != nil || workspace != input.Workspace {
		return zero, ErrTaskUnverified
	}
	// Require explicit physical roots; aliases must not acquire historical scope.
	state, si, err := reviewedSkillPhysicalDirectory(input.StateDir)
	if err != nil || state != input.StateDir {
		return zero, ErrTaskUnverified
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil || scope.Workspace != workspace || scope.StateDir != state || hash != q.WorkspaceHash {
		return zero, ErrTaskUnverified
	}
	current := func() bool {
		if ctx.Err() != nil || !reviewedSkillSameDirectory(workspace, wi) || !reviewedSkillSameDirectory(state, si) {
			return false
		}
		if !reference {
			return true
		}
		// The new cold reference route requires literal physical components,
		// not a same-inode case alias on case-insensitive filesystems.
		w, e := acceptedJoinLiteralDirectoryV1(workspace)
		s, se := acceptedJoinLiteralDirectoryV1(state)
		return e == nil && se == nil && os.SameFile(wi, w) && os.SameFile(si, s)
	}
	if !current() {
		return zero, ErrTaskUnverified
	}
	view, err := service.GetTask(ctx, scope, q.TaskID)
	if err != nil || !acceptedManualSkillReuseOrdinaryMode(view, q, reference) {
		return zero, ErrTaskUnverified
	}
	source, ok := projectAcceptedTaskCriterion(view, q.CriterionID)
	if !ok || source.WorkspaceHash != hash || source.TaskID != q.TaskID || source.TaskRevision != q.TaskRevision || source.CriterionID != q.CriterionID || source.ReviewRunID == "" ||
		source.ReviewSequence == 0 || source.ReviewSequence > taskDeliverySelectionMaxJSInteger || !contract.ValidEvidenceDigest("sha256:"+source.ReviewEventHash) ||
		!contract.ValidEvidenceDigest(source.AcceptanceDigest) || !contract.ValidEvidenceDigest(source.EvidenceSHA256) {
		return zero, ErrTaskUnverified
	}
	snapshot, err := readTaskWorkflowSnapshot(ctx, state, hash, view.Task)
	if err != nil || snapshot.LastSeq != view.Workflow.Sequence || snapshot.LastSeq == 0 || snapshot.LastSeq > taskDeliverySelectionMaxJSInteger || string(snapshot.WorkflowID) != view.Workflow.WorkflowID ||
		snapshot.SessionID != view.Workflow.SessionID || !snapshot.Finished || snapshot.FinishState != workflow.RunStateCompleted || snapshot.HostLaunch != nil ||
		snapshot.GoalWorkerMemoryIntent != nil || snapshot.ManualSkillStartIntent == nil {
		return zero, ErrTaskUnverified
	}
	intent := snapshot.ManualSkillStartIntent
	if intent.HasReference() != reference || intent.Name != q.Name || intent.PackageDigest != q.PackageDigest || intent.PreparedRevision != view.WorkflowBinding.AuthorizedRevision+1 ||
		intent.PreparedRevision >= q.TaskRevision || !contract.ValidEvidenceDigest(intent.ReviewDigest) {
		return zero, ErrTaskUnverified
	}
	definition, err := verificationBoundDefinition(state, hash, snapshot)
	if err != nil || validateTaskWorkflowDefinition(view.Task, &definition) != nil || definition.Verification == nil || definition.Verification.Digest != source.AcceptanceDigest {
		return zero, ErrTaskUnverified
	}
	report := view.Workflow.Verification
	ids := []domain.RunID{report.WorkerRunID, report.ProgramRunID, report.ReviewRunID}
	steps := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview}
	if !current() {
		return zero, ErrTaskUnverified
	}
	journal, err := openReadOnlyJournalContext(ctx, state, hash)
	if err != nil {
		return zero, ErrTaskUnverified
	}
	defer journal.Close()
	var runs [3]domain.RunProjection
	var histories [3][]domain.Event
	for i, step := range steps {
		if snapshot.Kinds[step] != kinds[i] || len(snapshot.Attempts[step]) != 1 || !current() {
			return zero, ErrTaskUnverified
		}
		attempt := snapshot.Attempts[step][0]
		if attempt.Number != 1 || attempt.RunID != ids[i] || attempt.State != workflow.StepSucceeded || attempt.Terminal == nil {
			return zero, ErrTaskUnverified
		}
		run, events, err := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(snapshot.SessionID, kinds[i]), attempt)
		if err != nil || run.State != domain.RunCompleted || len(events) == 0 || checkRunArtifactReferences(events, state, hash) != nil {
			return zero, ErrTaskUnverified
		}
		if i == 0 && verifyManualSkillRecordedAttempt(state, hash, snapshot, step, attempt, events) != nil {
			return zero, ErrTaskUnverified
		}
		runs[i], histories[i] = run, events
	}
	tail := histories[2][len(histories[2])-1]
	if string(ids[2]) != source.ReviewRunID || source.ReviewSequence != tail.Seq || source.ReviewEventHash != tail.EventHash {
		return zero, ErrTaskUnverified
	}
	version, err := workflowObservedRunVersion(runs[0], histories[0])
	if err != nil {
		return zero, ErrTaskUnverified
	}
	evidenceInput := workflowVerificationInputs{Acceptance: *definition.Verification, WorkerRunID: ids[0], ProgramRunID: ids[1], ReviewRunID: ids[2], WorkspaceVersion: version}
	execution := workflowExecution{stateDir: state, workspaceHash: hash}
	evidence, programRef, err := execution.workflowProgramEvidence(runs[1], histories[1], evidenceInput)
	if err != nil || evidence == nil || programRef == nil || !contract.ValidEvidenceDigest(programRef.SHA256) {
		return zero, ErrTaskUnverified
	}
	checks, ok := candidateSourcePassedChecks(*definition.Verification, evidence, q.CriterionID)
	if !ok {
		return zero, ErrTaskUnverified
	}
	if review, err := verifiedWorkflowReview(runs[2], histories[2], histories[0], evidenceInput); err != nil || review == nil {
		return zero, ErrTaskUnverified
	}
	load, err := loadWitness(intent, histories[0])
	if err != nil {
		return zero, ErrTaskUnverified
	}
	fresh, err := service.GetTask(ctx, scope, q.TaskID)
	if err != nil || !reflect.DeepEqual(view, fresh) || !current() {
		return zero, ErrTaskUnverified
	}
	return AcceptedManualSkillReuseReceipt{HistoricalOnly: true, EffectNotMeasured: true, Source: source, WorkflowID: snapshot.WorkflowID, WorkflowSequence: snapshot.LastSeq,
		Name: intent.Name, PackageDigest: intent.PackageDigest, PackageBytes: load.packageBytes, SkillSHA256: intent.SkillSHA256, ContentDigest: intent.ContentDigest, SourceDigest: intent.SourceDigest,
		WorkerRunID: ids[0], ProgramRunID: ids[1], ProgramEvidenceSHA256: programRef.SHA256, CheckIDs: checks, LoadOperationID: load.operationID,
		LoadSucceededSequence: load.succeededSeq, LoadSucceededEventHash: load.succeededHash, LoadAppendedSequence: load.appendedSeq, LoadAppendedEventHash: load.appendedHash}, nil
}
