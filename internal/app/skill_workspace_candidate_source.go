// [INPUT]: 明确选定的当前单文件候选与原已人工验收任务标准。
// [OUTPUT]: 原实际创建、程序标准通过、独立完整读取与当前包身份的同一性证据。
// [POS]: 可选的历史核对，不证明行为/效果，不授予采用、执行或模型权限。
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// WorkspaceSkillCandidateSourceQuery 不接受调用者指定 Run、文件路径或原文。
type WorkspaceSkillCandidateSourceQuery struct {
	WorkspaceSkillCandidateInstallSelection
	SourceTaskID       TaskID `json:"source_task_id"`
	SourceTaskRevision uint64 `json:"source_task_revision"`
	SourceCriterionID  string `json:"source_criterion_id"`
}

func skillCandidateSourceIdentifier(value string) bool {
	return contract.ValidAcceptanceIdentifier(value) && string(contract.Redact([]byte(value))) == value
}

func (q WorkspaceSkillCandidateSourceQuery) Valid() bool {
	return q.WorkspaceSkillCandidateInstallSelection.Valid() && q.PackageFiles == 1 && q.PackageBytes <= skills.SkillMaxInstructionsBytes &&
		taskDeliverySelectionTaskID.MatchString(string(q.SourceTaskID)) && q.SourceTaskRevision > 0 && q.SourceTaskRevision <= taskDeliverySelectionMaxJSInteger &&
		skillCandidateSourceIdentifier(q.SourceCriterionID)
}

// WorkspaceSkillCandidateSourceReview 只给出原事实坐标；不返回技能、标准或工具输出正文。
type WorkspaceSkillCandidateSourceReview struct {
	WorkspaceSkillCandidateInstallSelection
	ReviewOnly            bool                  `json:"review_only"`
	Source                AcceptedTaskCriterion `json:"source"`
	WorkerRunID           domain.RunID          `json:"worker_run_id"`
	ProgramRunID          domain.RunID          `json:"program_run_id"`
	ProgramEvidenceSHA256 string                `json:"program_evidence_sha256"`
	CheckIDs              []string              `json:"check_ids"`
	SkillSHA256           string                `json:"skill_sha256"`
	WorkerPatchSequence   uint64                `json:"worker_patch_sequence"`
	WorkerPatchEventHash  string                `json:"worker_patch_event_hash"`
	ReviewReadSequence    uint64                `json:"review_read_sequence"`
	ReviewReadEventHash   string                `json:"review_read_event_hash"`
}

// ReviewWorkspaceSkillCandidateSource 核对明确选择的普通已验收作者任务与当前候选。
// 只使用原冻结的工作流、三次 Run 和程序证据；当前配置不重新解释历史验收。
func (service Service) ReviewWorkspaceSkillCandidateSource(ctx context.Context, input TaskScope, q WorkspaceSkillCandidateSourceQuery) (WorkspaceSkillCandidateSourceReview, error) {
	var zero WorkspaceSkillCandidateSourceReview
	if ctx == nil || ctx.Err() != nil || !q.Valid() {
		return zero, ErrTaskUnverified
	}
	workspace, wi, err := reviewedSkillPhysicalDirectory(input.Workspace)
	if err != nil || workspace != input.Workspace {
		return zero, ErrTaskUnverified
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil || scope.Workspace != workspace || hash != q.WorkspaceHash {
		return zero, ErrTaskUnverified
	}
	state, si, err := reviewedSkillPhysicalDirectory(scope.StateDir)
	if err != nil || state != scope.StateDir {
		return zero, ErrTaskUnverified
	}
	current := func() bool {
		return ctx.Err() == nil && reviewedSkillSameDirectory(workspace, wi) && reviewedSkillSameDirectory(state, si)
	}
	checkPackage := func() bool {
		if !current() {
			return false
		}
		fresh, err := service.ReviewWorkspaceSkillCandidate(ctx, workspace, scope.Config, q.Name)
		return err == nil && q.matchesReview(fresh) && current()
	}
	if !checkPackage() {
		return zero, ErrTaskUnverified
	}
	return service.readWorkspaceSkillCandidateSourceEvidence(ctx, scope, state, hash, q, current, checkPackage)
}

// Historical evidence replay shared by the current-candidate and historical transfer queries.
// The caller provides the exact scope check and its independently appropriate final check.
func (service Service) readWorkspaceSkillCandidateSourceEvidence(ctx context.Context, scope TaskScope, state, hash string, q WorkspaceSkillCandidateSourceQuery, current, finish func() bool) (WorkspaceSkillCandidateSourceReview, error) {
	var zero WorkspaceSkillCandidateSourceReview
	core, err := service.readCandidateSourceCore(ctx, scope, state, hash, q, current)
	if err != nil {
		return zero, err
	}
	defer core.release()
	view, source, ids, histories, checks := core.view, core.source, core.ids, core.histories, core.checks

	path := "candidate-skill/" + q.Name + "/SKILL.md"
	patch, sha, ok := candidateSourceWorkerPatch(histories[0], path, q.PackageBytes)
	if !ok {
		return zero, ErrTaskUnverified
	}
	read, ok := candidateSourceReviewRead(histories[2], path, sha, q.PackageBytes)
	if !ok || read.Seq >= source.ReviewSequence || read.EventHash == source.ReviewEventHash {
		return zero, ErrTaskUnverified
	}
	portable, err := skills.ReviewedSingleFileSkillPackageDigest(q.Name, sha, q.PackageBytes)
	if err != nil || portable != q.PackageDigest {
		return zero, ErrTaskUnverified
	}
	// 复核原已验收事实及当前包，不能把先后两份不同观察拼成一个回执。
	fresh, err := service.GetTask(ctx, scope, q.SourceTaskID)
	if err != nil || !reflect.DeepEqual(view, fresh) || !finish() {
		return zero, ErrTaskUnverified
	}
	return WorkspaceSkillCandidateSourceReview{
		WorkspaceSkillCandidateInstallSelection: q.WorkspaceSkillCandidateInstallSelection, ReviewOnly: true,
		Source: source, WorkerRunID: ids[0], ProgramRunID: ids[1], ProgramEvidenceSHA256: core.programSHA, CheckIDs: checks,
		SkillSHA256: sha, WorkerPatchSequence: patch.Seq, WorkerPatchEventHash: patch.EventHash, ReviewReadSequence: read.Seq, ReviewReadEventHash: read.EventHash,
	}, nil
}

type candidateSourceCore struct {
	view       TaskView
	source     AcceptedTaskCriterion
	ids        []domain.RunID
	histories  [3][]domain.Event
	programSHA string
	checks     []string
	release    func()
}

func (service Service) readCandidateSourceCore(ctx context.Context, scope TaskScope, state, hash string, q WorkspaceSkillCandidateSourceQuery, current func() bool) (candidateSourceCore, error) {
	var zero candidateSourceCore
	view, err := service.GetTask(ctx, scope, q.SourceTaskID)
	if err != nil || !candidateSourceOrdinary(view, q) {
		return zero, ErrTaskUnverified
	}
	source, ok := projectAcceptedTaskCriterion(view, q.SourceCriterionID)
	if !ok || !candidateAcceptedSourceValid(source, q) {
		return zero, ErrTaskUnverified
	}
	snapshot, err := readTaskWorkflowSnapshot(ctx, state, hash, view.Task)
	if err != nil || snapshot.LastSeq != view.Workflow.Sequence || !snapshot.Finished || snapshot.FinishState != workflow.RunStateCompleted ||
		snapshot.HostLaunch != nil || snapshot.GoalWorkerMemoryIntent != nil || snapshot.ManualSkillStartIntent != nil {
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
	retain := false
	defer func() {
		if !retain {
			_ = journal.Close()
		}
	}()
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
		if err != nil || run.State != domain.RunCompleted || checkRunArtifactReferences(events, state, hash) != nil {
			return zero, ErrTaskUnverified
		}
		runs[i], histories[i] = run, events
	}
	reviewTail := histories[2][len(histories[2])-1]
	if string(ids[2]) != source.ReviewRunID || source.ReviewSequence != reviewTail.Seq || source.ReviewEventHash != reviewTail.EventHash {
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
	checks, ok := candidateSourcePassedChecks(*definition.Verification, evidence, q.SourceCriterionID)
	if !ok {
		return zero, ErrTaskUnverified
	}
	if review, err := verifiedWorkflowReview(runs[2], histories[2], histories[0], evidenceInput); err != nil || review == nil {
		return zero, ErrTaskUnverified
	}
	retain = true
	return candidateSourceCore{view: view, source: source, ids: ids, histories: histories, programSHA: programRef.SHA256, checks: checks, release: func() { _ = journal.Close() }}, nil
}

// 仅已完成且人为单独验收的原普通限额四步作者任务；不从其它特殊来源推导资格。
func candidateSourceOrdinary(v TaskView, q WorkspaceSkillCandidateSourceQuery) bool {
	b, w := v.WorkflowBinding, v.Workflow
	if v.ID != q.SourceTaskID || v.Revision != q.SourceTaskRevision || v.WorkspaceHash != q.WorkspaceHash || v.State != task.Completed || v.Completion == nil || len(v.Assignments) != 0 ||
		v.Definition.IssueSource != nil || v.WorkerDecisionThroughReviewAcceptance != nil || b == nil || w == nil || !b.Attached ||
		b.WorkflowID != limitedReviewedWorkflowID(*b) || b.PlanMode != "" || b.ReworkAttempts != 0 || b.MaxModelRequests == 0 ||
		!contract.ValidEvidenceDigest(b.ReviewedPlanDigest) || b.PreparedGoalSequenceDigest != "" || b.GoalSequenceDigest != "" ||
		b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil || b.GoalParallelBatch != nil ||
		w.TaskID != string(v.ID) || w.TaskState != string(task.Completed) || w.WorkspaceHash != q.WorkspaceHash || w.WorkflowID != b.WorkflowID ||
		w.Authorization != workflow.TaskWorkflowAuthorization || w.PlanMode != "" || w.HostLaunch != nil || w.Paused || w.ReviewedManualReferenceSkillSelectedV1 || w.ReviewedManualSkillSelectedV1 ||
		w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || !w.Finished || w.FinishState != workflow.RunStateCompleted ||
		w.ResumeIndex != -1 || len(w.Steps) != 4 || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed ||
		w.Verification.Evaluation.AcceptanceDigest != v.Definition.AcceptanceDigest {
		return false
	}
	report := w.Verification
	if report.ResearchProvenance != nil || report.BatchResearchProvenance != nil || report.BatchSecondResearchProvenance != nil ||
		report.WorkerRunID == "" || report.ProgramRunID == "" || report.ReviewRunID == "" ||
		report.WorkerRunID == report.ProgramRunID || report.WorkerRunID == report.ReviewRunID || report.ProgramRunID == report.ReviewRunID {
		return false
	}
	ids := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	runs := []domain.RunID{report.WorkerRunID, report.ProgramRunID, report.ReviewRunID, ""}
	for i, step := range w.Steps {
		if step.ID != ids[i] || step.Kind != kinds[i] || step.State != string(workflow.StepSucceeded) || step.RunID != runs[i] {
			return false
		}
		if i < 3 && len(step.Attempts) != 1 {
			return false
		}
	}
	return true
}

func candidateAcceptedSourceValid(s AcceptedTaskCriterion, q WorkspaceSkillCandidateSourceQuery) bool {
	return s.WorkspaceHash == q.WorkspaceHash && s.TaskID == q.SourceTaskID && s.TaskRevision == q.SourceTaskRevision &&
		s.CriterionID == q.SourceCriterionID && s.ReviewRunID != "" && s.ReviewSequence > 0 && s.ReviewSequence <= taskDeliverySelectionMaxJSInteger &&
		contract.ValidEvidenceDigest("sha256:"+s.ReviewEventHash) && contract.ValidEvidenceDigest(s.AcceptanceDigest) && contract.ValidEvidenceDigest(s.EvidenceSHA256)
}

func candidateSourcePassedChecks(acceptance contract.AcceptanceContract, evidence *contract.AcceptanceEvidence, criterionID string) ([]string, bool) {
	if evidence == nil || evidence.AcceptanceDigest != acceptance.Digest || evidence.Conclusion != contract.ConclusionPassed {
		return nil, false
	}
	for _, criterion := range acceptance.Criteria {
		if criterion.ID != criterionID || !criterion.Required {
			continue
		}
		for _, row := range evidence.Criteria {
			if row.CriterionID != criterionID || !row.Required || row.Status != contract.CheckPassed || len(row.Checks) == 0 ||
				len(row.Checks) != len(criterion.Checks) || len(row.Checks) > contract.MaxAcceptanceChecks {
				continue
			}
			checks := make([]string, len(criterion.Checks))
			seen := map[string]bool{}
			for i, check := range row.Checks {
				if check.CheckID != criterion.Checks[i] || check.Status != contract.CheckPassed || !skillCandidateSourceIdentifier(check.CheckID) || seen[check.CheckID] {
					return nil, false
				}
				seen[check.CheckID] = true
				checks[i] = check.CheckID
			}
			return checks, true
		}
	}
	return nil, false
}

type candidateSourceOperation struct {
	proposed, started, succeeded, appended domain.Event
	result                                 contract.ToolResult
}

func candidateSourceOperationAt(events []domain.Event, start domain.Event, name string) (candidateSourceOperation, bool) {
	var op candidateSourceOperation
	if start.OperationID == nil || start.TurnID == nil {
		return op, false
	}
	for _, e := range events {
		if e.OperationID == nil || *e.OperationID != *start.OperationID {
			continue
		}
		var target *domain.Event
		switch e.Type {
		case domain.EventToolCallProposed:
			target = &op.proposed
		case domain.EventOperationStarted:
			target = &op.started
		case domain.EventOperationSucceeded:
			target = &op.succeeded
		case domain.EventToolResultAppended:
			target = &op.appended
		case domain.EventOperationReconciled, domain.EventOperationFailed, domain.EventOperationCancelled:
			return op, false
		default:
			continue
		}
		if target.Seq != 0 || e.TurnID == nil || *e.TurnID != *start.TurnID || e.RunID != start.RunID {
			return op, false
		}
		*target = e
	}
	if op.proposed.Seq == 0 || op.proposed.Seq >= op.started.Seq || op.started.Seq != start.Seq ||
		op.started.Seq >= op.succeeded.Seq || op.succeeded.Seq >= op.appended.Seq ||
		op.succeeded.Seq > taskDeliverySelectionMaxJSInteger || !contract.ValidEvidenceDigest("sha256:"+op.succeeded.EventHash) {
		return op, false
	}
	var success struct {
		ToolName    string              `json:"tool_name"`
		Result      contract.ToolResult `json:"result"`
		HookActions []json.RawMessage   `json:"hook_actions"`
	}
	var appended contract.ToolResult
	if json.Unmarshal(op.succeeded.Payload, &success) != nil || success.ToolName != name || !success.Result.OK || success.Result.Code != "ok" || success.Result.Truncated ||
		len(success.HookActions) != 0 || json.Unmarshal(op.appended.Payload, &appended) != nil || !reflect.DeepEqual(success.Result, appended) {
		return op, false
	}
	op.result = success.Result
	return op, true
}

type candidateSourceStart struct {
	ToolName        string `json:"tool_name"`
	SideEffectClass string `json:"side_effect_class"`
	PlannedPath     string `json:"planned_path"`
	PlannedBefore   string `json:"planned_before"`
	PlannedAfter    string `json:"planned_after"`
}

func candidateSourceWorkerPatch(events []domain.Event, path string, bytes int64) (domain.Event, string, bool) {
	var start domain.Event
	for _, e := range events {
		if e.Type == domain.EventOperationReconciled {
			return domain.Event{}, "", false
		}
		if e.Type == domain.EventOperationStarted {
			// 首版不接受其它实际工具操作、重复写入或过程副作用。
			if start.Seq != 0 {
				return domain.Event{}, "", false
			}
			start = e
		}
	}
	var planned candidateSourceStart
	if start.Seq == 0 || json.Unmarshal(start.Payload, &planned) != nil || planned.ToolName != "apply_patch" ||
		planned.SideEffectClass != "workspace" || planned.PlannedPath != path || planned.PlannedBefore != "absent" || !contract.ValidEvidenceDigest(planned.PlannedAfter) {
		return domain.Event{}, "", false
	}
	op, ok := candidateSourceOperationAt(events, start, "apply_patch")
	if !ok {
		return domain.Event{}, "", false
	}
	var proposal struct {
		ToolName  string `json:"tool_name"`
		Arguments struct {
			Path           string            `json:"path"`
			Mode           string            `json:"mode"`
			ExpectedSHA256 string            `json:"expected_sha256"`
			Content        *string           `json:"content"`
			Replacements   []json.RawMessage `json:"replacements"`
		} `json:"arguments"`
	}
	var result struct {
		Path       string `json:"path"`
		BeforeHash string `json:"before_hash"`
		AfterHash  string `json:"after_hash"`
	}
	if json.Unmarshal(op.proposed.Payload, &proposal) != nil || proposal.ToolName != "apply_patch" || proposal.Arguments.Path != path ||
		proposal.Arguments.Mode != "create" || proposal.Arguments.ExpectedSHA256 != "absent" || proposal.Arguments.Content == nil ||
		len(proposal.Arguments.Replacements) != 0 || int64(len(*proposal.Arguments.Content)) != bytes ||
		fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(*proposal.Arguments.Content))) != planned.PlannedAfter ||
		json.Unmarshal(op.result.Data, &result) != nil || result.Path != path || result.BeforeHash != "absent" || result.AfterHash != planned.PlannedAfter ||
		op.result.Bytes != bytes || op.result.SHA256 != planned.PlannedAfter {
		return domain.Event{}, "", false
	}
	return op.succeeded, planned.PlannedAfter, true
}

func candidateSourceReviewRead(events []domain.Event, path, sha string, bytes int64) (domain.Event, bool) {
	var found domain.Event
	for _, e := range events {
		if e.Type == domain.EventOperationReconciled {
			return domain.Event{}, false
		}
		if e.Type != domain.EventOperationStarted {
			continue
		}
		var start candidateSourceStart
		if json.Unmarshal(e.Payload, &start) != nil || (start.SideEffectClass != "" && start.SideEffectClass != "none") {
			return domain.Event{}, false
		}
		if start.ToolName != "read_file" {
			continue
		}
		op, ok := candidateSourceOperationAt(events, e, "read_file")
		if !ok {
			return domain.Event{}, false
		}
		var args struct {
			ToolName  string `json:"tool_name"`
			Arguments struct {
				Path string `json:"path"`
			} `json:"arguments"`
		}
		if json.Unmarshal(op.proposed.Payload, &args) != nil || args.ToolName != "read_file" {
			return domain.Event{}, false
		}
		if args.Arguments.Path != path {
			continue
		}
		var read struct {
			Path       string `json:"path"`
			Content    string `json:"content"`
			Offset     int64  `json:"offset"`
			TotalBytes int64  `json:"total_bytes"`
		}
		if found.Seq != 0 || json.Unmarshal(op.result.Data, &read) != nil || read.Path != path || read.Offset != 0 ||
			read.TotalBytes != bytes || int64(len(read.Content)) != bytes || op.result.Bytes != bytes || op.result.SHA256 != sha ||
			fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(read.Content))) != sha {
			return domain.Event{}, false
		}
		found = op.succeeded
	}
	return found, found.Seq != 0
}
