//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

// AcceptedRunExperienceSelectionV1 显式选择已完成原 Task、原三阶 Run 及当前 Workflow 链头。
// 只接受历史验收证据，不表示当前项目文件已重新验证。
type AcceptedRunExperienceSelectionV1 struct {
	RunExperiencePreviewSelectionV1
	Workflow     memory.RunExperienceWorkflowRefV1
	WorkerRunID  domain.RunID
	ProgramRunID domain.RunID
}

func experienceWorkflowRefPathV1(root, digest string) (string, error) {
	raw := strings.TrimPrefix(digest, "sha256:")
	if len(raw) != 64 || digest != "sha256:"+raw || strings.ToLower(raw) != raw {
		return "", ErrRunExperiencePreviewV1
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return "", ErrRunExperiencePreviewV1
	}
	return filepath.Join(root, "sha256", raw[:2], raw), nil
}

// 单次冻结所有原链实际解引用的内容。StepIO 没有长度字段，原 Ref 有则按原长度核验。
func experienceWorkflowPinRefV1(pins map[string]os.FileInfo, root, digest string, bytes *int64) error {
	path, err := experienceWorkflowRefPathV1(root, digest)
	if err != nil {
		return err
	}
	info, err := experienceArtifactFileV1(path)
	if err != nil || (bytes != nil && *bytes != info.Size()) || !experienceArtifactHashV1(path, info) {
		return ErrRunExperiencePreviewV1
	}
	if prior, ok := pins[path]; ok {
		if !sameExperienceFileV1(prior, info) {
			return ErrRunExperiencePreviewV1
		}
		return nil
	}
	var total int64 = info.Size()
	for _, p := range pins {
		total += p.Size()
	}
	if len(pins) >= memory.RunExperienceMaxEvidenceRefsV1 || total > 128<<20 {
		return ErrRunExperiencePreviewV1
	}
	pins[path] = info
	return nil
}

func experienceWorkflowPinIOV1(pins map[string]os.FileInfo, root string, ref workflow.StepIO) error {
	if ref.Ref == "" && ref.SHA == "" {
		return nil
	}
	if ref.Ref == "" || ref.Ref != ref.SHA {
		return ErrRunExperiencePreviewV1
	}
	return experienceWorkflowPinRefV1(pins, root, ref.Ref, nil)
}

func experienceWorkflowMergePinsV1(dst, src map[string]os.FileInfo) error {
	var total int64
	for _, p := range dst {
		total += p.Size()
	}
	for path, pin := range src {
		if prior, ok := dst[path]; ok {
			if !sameExperienceFileV1(prior, pin) {
				return ErrRunExperiencePreviewV1
			}
			continue
		}
		total += pin.Size()
		if len(dst) >= memory.RunExperienceMaxEvidenceRefsV1 || total > 128<<20 {
			return ErrRunExperiencePreviewV1
		}
		dst[path] = pin
	}
	return nil
}

// 原制品的完整类型化 JSON 必须等价于原内容：不接受重复键、未知扩展或别名。
// 旧读取器负责既有业务合同，这里只在已固定选中制品上约束原编码。
func experienceWorkflowArtifactTypedV1(root, digest string, typed any, limit int64) bool {
	store := artifact.Store{Root: root}
	body, err := store.OpenBounded(contract.Ref{SHA256: digest}, limit)
	if err != nil {
		return false
	}
	original, err := canonicaljson.Marshal(json.RawMessage(body))
	if err != nil {
		return false
	}
	projected, err := canonicaljson.Marshal(typed)
	return err == nil && bytes.Equal(original, projected)
}

// 已持久化报告按其原 JSON 合同比较，避免把 omitempty 下的 nil/空切片差异误判为事实。
// 不重写内容、不放宽任何非空字段或摘要。
func sameExperienceWorkflowReportV1(a, b WorkflowVerificationReport) bool {
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && bytes.Equal(x, y)
}

// 可信 Program 终态已经由原 runResultFromEvents 核验全部冻结命令的实际成功。
// 这里另以这些命令的唯一真实检查 ID 重算标准，不能用报告自己的声称作输入。
func experienceProgramChecksV1(plan contract.VerificationPlanSpec, acceptance contract.AcceptanceContract, evidence contract.AcceptanceEvidence) bool {
	if plan.Acceptance == nil || plan.Acceptance.Validate() != nil || !reflect.DeepEqual(*plan.Acceptance, acceptance) || len(plan.Commands) == 0 || evidence.AcceptanceDigest != acceptance.Digest || plan.VerificationID == "" || plan.VerificationID != evidence.Source.VerificationID {
		return false
	}
	actual, err := contract.FingerprintVerificationCommands(plan.Commands)
	if err != nil || actual != plan.CommandsFingerprint || actual != evidence.Source.CommandsFingerprint {
		return false
	}
	seen := map[string]bool{}
	results := make([]contract.AcceptanceCheckResult, 0, len(plan.Commands))
	for _, command := range plan.Commands {
		if !contract.ValidAcceptanceIdentifier(command.ID) || seen[command.ID] {
			return false
		}
		seen[command.ID] = true
		results = append(results, contract.AcceptanceCheckResult{CheckID: command.ID, Executed: true, Passed: true})
	}
	criteria, coverage, conclusion := contract.EvaluateAcceptance(acceptance, results)
	return reflect.DeepEqual(criteria, evidence.Criteria) && coverage == evidence.Coverage && conclusion == evidence.Conclusion
}

func experienceProgramPlanV1(events []domain.Event, run domain.RunProjection, state, hash string, input workflowVerificationInputs) bool {
	if input.ProgramEvidence == nil || input.ProgramRef == nil {
		return false
	}
	body, err := readLatestVerificationPlan(events, run.LastVerificationSeq, state, hash)
	if err != nil || len(body) == 0 {
		return false
	}
	var plan contract.VerificationPlanSpec
	if json.Unmarshal(body, &plan) != nil {
		return false
	}
	raw, err := canonicaljson.Marshal(json.RawMessage(body))
	if err != nil {
		return false
	}
	typed, err := canonicaljson.Marshal(plan)
	if err != nil || !bytes.Equal(raw, typed) || !experienceProgramChecksV1(plan, input.Acceptance, *input.ProgramEvidence) {
		return false
	}
	return experienceWorkflowArtifactTypedV1(manifestArtifactRoot(state, hash), input.ProgramRef.SHA256, *input.ProgramEvidence, 10<<20)
}

// narrowAcceptedWorkflowV1 不将专用团队、周期、Goal、跨批次或人工技能模式降为普通验收。
func narrowAcceptedWorkflowV1(row task.Task) bool {
	b := row.WorkflowBinding
	// Only the original ordinary row schema is eligible; future schemas fail
	// closed without a compile-time dependency on their optional fields.
	return row.SchemaVersion == task.SchemaVersion && row.ValidateSchema() == nil && row.State == task.Completed && row.Completion != nil && len(row.Progress.Remaining) == 0 && row.Definition.IssueSource == nil && row.GoalAggregateAcceptance == nil && row.WorkerDecisionThroughReviewAcceptance == nil &&
		b != nil && b.Attached && b.PlanMode == "" && b.ReviewedPlanDigest == "" && b.RecurringSeriesID == "" && b.RecurringSlotIndex == 0 && b.GoalSequenceDigest == "" && b.PreparedGoalSequenceDigest == "" &&
		b.GoalParallelBatch == nil && b.DecisionDelivery == nil && b.DecisionThroughReview == nil && b.DecisionThroughReviewBounded == nil && !legacyTaskMemorySourceExcluded(b) && validateTaskWorkflowBinding(row) == nil
}

// 只确认原独立 Reviewer 实际没有变更或非文件工具启动；拒绝动态/委派/命令路径。
func experienceIndependentReviewV1(run domain.RunProjection, events []domain.Event) bool {
	if run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil || run.SessionID != "" || run.LastMutationSeq != 0 || len(run.Children) != 0 {
		return false
	}
	for _, e := range events {
		switch e.Type {
		case domain.EventOperationStarted, domain.EventToolCallProposed:
			var p struct {
				ToolName   string `json:"tool_name"`
				SideEffect string `json:"side_effect_class"`
			}
			if json.Unmarshal(e.Payload, &p) != nil {
				return false
			}
			switch p.ToolName {
			case "list_files", "read_file", "search_text":
			default:
				return false
			}
			if e.Type == domain.EventOperationStarted && p.SideEffect != string(contract.SideEffectNone) {
				return false
			}
		case domain.EventSubagentDelegated, domain.EventVerificationCommandProposed, domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1:
			return false
		}
	}
	return true
}

// acceptedRunCriterionColdV1 为同次已核查的原验收事实和冷文件 pin。
// 仅供组合根内部复用；不是授权或可长期缓存的证明，调用后须重新核验当前针脚。
type acceptedRunCriterionColdV1 struct {
	scope                memory.RunExperienceScopeV1
	source               memory.RunExperienceSourceV1
	evidence             memory.RunExperienceAcceptedEvidenceV1
	criterion            AcceptedTaskCriterion
	run                  domain.RunProjection
	events               []domain.Event
	dbPins, artifactPins map[string]os.FileInfo
}

func (f acceptedRunCriterionColdV1) unchanged(ctx context.Context, current TaskScope) bool {
	if ctx == nil || ctx.Err() != nil || len(f.dbPins) != 3 {
		return false
	}
	again, err := ResolveRunExperienceProjectScopeV1(current)
	if err != nil || !reflect.DeepEqual(f.scope, again) || !experienceArtifactsUnchangedV1(f.artifactPins) {
		return false
	}
	for path, pin := range f.dbPins {
		if !experienceFileUnchangedV1(path, pin) {
			return false
		}
	}
	return ctx.Err() == nil
}

// readAcceptedRunCriterionColdV1 只核验原普通历史人工验收；不读取候选记忆，不授予后续执行。
func readAcceptedRunCriterionColdV1(ctx context.Context, current TaskScope, q AcceptedRunExperienceSelectionV1) (acceptedRunCriterionColdV1, error) {
	return readAcceptedRunCriterionWithSelectedColdV1(ctx, current, q, nil)
}
func readAcceptedRunCriterionWithSelectedColdV1(ctx context.Context, current TaskScope, q AcceptedRunExperienceSelectionV1, selected *verifiedProcedureSelectedSourceV1) (acceptedRunCriterionColdV1, error) {
	var zero acceptedRunCriterionColdV1
	fail := func() (acceptedRunCriterionColdV1, error) { return zero, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || q.TaskID == "" || q.CurrentTaskRevision == 0 || q.CriterionID == "" || q.RunID == "" || q.WorkerRunID == "" || q.ProgramRunID == "" || q.RunID == q.WorkerRunID || q.RunID == q.ProgramRunID || q.WorkerRunID == q.ProgramRunID || q.Workflow.WorkflowID == "" || q.Workflow.Sequence == 0 {
		return fail()
	}
	scope, err := ResolveRunExperienceProjectScopeV1(current)
	if err != nil || !reflect.DeepEqual(scope, q.Scope) {
		return fail()
	}
	hash, state := scope.WorkspaceHash, current.StateDir
	root := manifestArtifactRoot(state, hash)
	taskPath := current.databasePath(hash)
	journalPath := filepath.Join(filepath.Dir(taskPath), "runs.db")
	workflowPath := workflowDBPath(state, hash)
	taskPin, err := experienceColdFileV1(taskPath)
	if err != nil {
		return fail()
	}
	journalPin, err := experienceColdFileV1(journalPath)
	if err != nil {
		return fail()
	}
	workflowPin, err := experienceColdFileV1(workflowPath)
	if err != nil {
		return fail()
	}
	if selected != nil && selected.require(ctx, current, q, workflowPin) != nil {
		return fail()
	}
	row, assignments, err := tasksqlite.ReadColdTask(ctx, taskPath, q.TaskID)
	if err != nil || row.ID != q.TaskID || row.Revision != q.CurrentTaskRevision || row.WorkspaceHash != hash || len(assignments) != 0 || !narrowAcceptedWorkflowV1(row) || row.WorkflowBinding.WorkflowID != q.Workflow.WorkflowID || row.Completion.RunID != q.RunID {
		return fail()
	}
	rawHash := strings.TrimPrefix(q.Workflow.EventHash, "sha256:")
	if q.Workflow.EventHash != "sha256:"+rawHash {
		return fail()
	}
	chain, err := workflowsqlite.ReadColdWorkflowChainV1(ctx, workflowPath, workflowPin, hash, workflow.ID(q.Workflow.WorkflowID), &workflowsqlite.ColdWorkflowHeadV1{Sequence: q.Workflow.Sequence, EventHash: rawHash})
	if err != nil || chain.Snapshot == nil {
		return fail()
	}
	snap := chain.Snapshot
	if validateTaskWorkflowSnapshot(row, snap) != nil || !snap.Finished || snap.FinishState != workflow.RunStateCompleted || snap.Definition == nil || snap.GoalWorkerMemoryIntent != nil || snap.ManualSkillStartIntent != nil || snap.HostLaunch != nil || snap.LastRetry != nil || len(snap.Steps) != 3 || len(snap.Attempts) != 3 {
		return fail()
	}
	// 专属保留检查由独立冻结的冷存储入口提供；不可从原普通链推断无占用。
	if selected == nil {
		if workflowsqlite.RequireColdNoTaskParallelDecisionReservationsV1(ctx, workflowPath, workflowPin, hash, []domain.RunID{q.WorkerRunID, q.ProgramRunID, q.RunID}) != nil {
			return fail()
		}
	}

	pins := map[string]os.FileInfo{}
	defRef := snap.Definition.Artifact
	if experienceWorkflowPinRefV1(pins, root, defRef.SHA256, &defRef.Bytes) != nil || experienceWorkflowPinIOV1(pins, root, snap.Task) != nil {
		return fail()
	}
	definition, err := verificationBoundDefinition(state, hash, snap)
	if err != nil || validateTaskWorkflowDefinition(row, &definition) != nil || definition.Verification == nil || len(definition.Nodes) != 3 || !experienceWorkflowArtifactTypedV1(root, defRef.SHA256, definition, workflow.MaxDefinitionArtifactBytes) {
		return fail()
	}
	ids := []domain.RunID{q.WorkerRunID, q.ProgramRunID, q.RunID}
	steps := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview}
	var tries [3]workflow.Attempt
	for i, id := range steps {
		a := snap.Attempts[id]
		if len(a) != 1 || a[0].RunID != ids[i] || a[0].Number != 1 || a[0].State != workflow.StepSucceeded || a[0].Terminal == nil || snap.Steps[i].ID != id || snap.Steps[i].State != workflow.StepSucceeded || snap.Kinds[id] != kinds[i] || snap.StepRuns[id] != string(ids[i]) || definition.Nodes[i].ID != id || definition.Nodes[i].Kind != kinds[i] {
			return fail()
		}
		tries[i] = a[0]
		if experienceWorkflowPinIOV1(pins, root, snap.Steps[i].Input) != nil || experienceWorkflowPinIOV1(pins, root, snap.Steps[i].Output) != nil || experienceWorkflowPinIOV1(pins, root, a[0].Output) != nil {
			return fail()
		}
	}
	j, err := journalsqlite.OpenBuilderJoinColdV1(ctx, journalPath, journalPin)
	if err != nil {
		return fail()
	}
	defer j.Close()
	nativeReader := newWorkflowAttemptEvidenceReader(j, hash)
	var runs [3]domain.RunProjection
	var histories [3][]domain.Event
	// 冷读取只接受三条已选原链，即使报告声称其他来源也不会读取。
	reader := func(ctx context.Context, session string, a workflow.Attempt) (domain.RunProjection, []domain.Event, error) {
		for i, known := range tries {
			if a.RunID == known.RunID && reflect.DeepEqual(a, known) && session == builderAgentAttemptSession(snap, steps[i], kinds[i]) {
				return nativeReader(ctx, session, a)
			}
		}
		return domain.RunProjection{}, nil, ErrRunExperiencePreviewV1
	}
	execution := workflowExecution{stateDir: state, workspaceHash: hash, definition: &definition}
	var outputs [3]workflowRunOutput
	for i, a := range tries {
		r, e, err := reader(ctx, builderAgentAttemptSession(snap, steps[i], kinds[i]), a)
		if err != nil || r.Workspace != current.Workspace || r.ParentRunID != "" || rejectTaskParallelDecisionDeliveryMediaV1(e) != nil {
			return fail()
		}
		runPins, err := experienceArtifactsV1(e, root)
		if err != nil || experienceWorkflowMergePinsV1(pins, runPins) != nil || checkRunArtifactReferences(e, state, hash) != nil {
			return fail()
		}
		frozen, err := readFrozenRunConfig(e, state, hash)
		var cfg contract.FrozenRunConfig
		if err != nil || len(frozen) == 0 || json.Unmarshal(frozen, &cfg) != nil || (i < 2 && cfg.Projection.Preset != config.PresetCoding) || (i == 2 && (cfg.Projection.Preset != config.PresetReadOnly || cfg.Projection.Policy.Write != "deny" || cfg.Projection.Policy.Exec != "deny" || cfg.Projection.Verification.Commands != 0)) {
			return fail()
		}
		runs[i], histories[i] = r, e
		if a.Output.Ref == "" {
			return fail()
		}
		data, err := execution.readWorkflowDependencies([]workflow.Dependency{{Output: a.Output}})
		if err != nil || len(data) != 1 || data[0].RunID != a.RunID || !experienceWorkflowArtifactTypedV1(root, a.Output.Ref, data[0], 8*workflowOutputMaxBytes) {
			return fail()
		}
		outputs[i] = data[0]
		if report := outputs[i].Verification; report != nil {
			for _, entry := range report.Coverage.Entries {
				if entry.EvidenceRef != nil {
					ref := entry.EvidenceRef
					if experienceWorkflowPinRefV1(pins, root, ref.SHA256, &ref.Bytes) != nil {
						return fail()
					}
				}
			}
		}
	}
	if experienceAnchorV1(histories[2][len(histories[2])-1]) != q.Head {
		return fail()
	}
	// 复用原输出/覆盖核验，再以原 Program 和独立 Review 证据重算整个报告。
	var reports [3]*WorkflowVerificationReport
	for i, a := range tries {
		report, err := execution.checkWorkflowAttemptOutput(ctx, reader, snap, &definition, kinds[i], a)
		if err != nil {
			return fail()
		}
		reports[i] = report
	}
	if reports[0] != nil || reports[1] == nil || reports[2] == nil || reports[2].Evaluation.Verdict != contract.VerdictPassed {
		return fail()
	}
	programResult, err := runResultFromEvents(histories[1], runs[1], state, hash)
	if err != nil || !programResult.Evidence.Trusted {
		return fail()
	}
	programAttempts, err := experienceAttemptsV1(histories[1])
	if err != nil || len(programAttempts) != 0 {
		return fail()
	}
	version, err := workflowObservedRunVersion(runs[0], histories[0])
	if err != nil {
		return fail()
	}
	input := workflowVerificationInputs{Acceptance: *definition.Verification, WorkerRunID: ids[0], ProgramRunID: ids[1], WorkspaceVersion: version}
	input.ProgramEvidence, input.ProgramRef, err = execution.workflowProgramEvidence(runs[1], histories[1], input)
	if err != nil || !experienceProgramPlanV1(histories[1], runs[1], state, hash, input) {
		return fail()
	}
	rebuilt, err := buildWorkflowVerificationReport(input)
	if err != nil || !sameExperienceWorkflowReportV1(rebuilt, *reports[1]) {
		return fail()
	}
	if !experienceIndependentReviewV1(runs[2], histories[2]) {
		return fail()
	}
	input.ReviewRunID = ids[2]
	findings, err := verifiedWorkflowReview(runs[2], histories[2], histories[0], input)
	if err != nil || findings == nil {
		return fail()
	}
	input.Findings = *findings
	for _, entry := range reports[2].Coverage.Entries {
		if entry.ObjectID == workflowReviewCoverageID {
			if input.ReviewRef != nil || entry.EvidenceRef == nil {
				return fail()
			}
			input.ReviewRef = entry.EvidenceRef
		}
	}
	if input.ReviewRef == nil {
		return fail()
	}
	// 复算出的独立审查回执也必须与原完整类型编码一致。
	receipt := workflowReviewReceipt{RunID: ids[2], Terminal: *tries[2].Terminal, SubjectVersion: version, Findings: *findings}
	if !experienceWorkflowArtifactTypedV1(root, input.ReviewRef.SHA256, receipt, 10<<20) {
		return fail()
	}
	rebuilt, err = buildWorkflowVerificationReport(input)
	if err != nil || !sameExperienceWorkflowReportV1(rebuilt, *reports[2]) {
		return fail()
	}
	view := workflowViewFromSnapshot(snap)
	view.Verification = reports[2]
	taskView := TaskView{Task: row, Workflow: &view}
	evidence, err := taskWorkflowCompletion(taskView, state)
	if err != nil || !evidence.Equal(*row.Completion) {
		return fail()
	}
	accepted, ok := projectAcceptedTaskCriterion(taskView, q.CriterionID)
	if !ok || accepted.ReviewRunID != string(q.RunID) || accepted.ReviewSequence != q.Head.EventSeq || "sha256:"+accepted.ReviewEventHash != q.Head.EventHash {
		return fail()
	}
	var criterion *contract.AcceptanceCriterion
	for i := range definition.Verification.Criteria {
		c := &definition.Verification.Criteria[i]
		if c.ID == q.CriterionID {
			if criterion != nil {
				return fail()
			}
			criterion = c
		}
	}
	if criterion == nil {
		return fail()
	}
	criterionDigest, err := canonicaljson.Fingerprint("yifold.run-experience.accepted-criterion.v1", struct {
		Acceptance string
		Criterion  contract.AcceptanceCriterion
	}{accepted.AcceptanceDigest, *criterion})
	if err != nil {
		return fail()
	}
	taskRef := memory.RunExperienceTaskRefV1{TaskID: string(row.ID), TaskRevision: row.Revision}
	source := memory.RunExperienceSourceV1{RunID: string(q.RunID), Task: &taskRef, Workflow: &q.Workflow, Created: experienceAnchorV1(histories[2][0]), Head: q.Head}
	proof := memory.RunExperienceAcceptedEvidenceV1{WorkspaceHash: hash, Task: taskRef, Workflow: q.Workflow, ReviewHead: q.Head, CriterionDigest: criterionDigest, AcceptanceDigest: accepted.AcceptanceDigest, EvidenceSHA256: accepted.EvidenceSHA256}
	if err = j.Close(); err != nil {
		return fail()
	}
	facts := acceptedRunCriterionColdV1{scope: scope, source: source, evidence: proof, criterion: accepted, run: runs[2], events: histories[2], dbPins: map[string]os.FileInfo{taskPath: taskPin, journalPath: journalPin, workflowPath: workflowPin}, artifactPins: pins}
	if !facts.unchanged(ctx, current) || selected != nil && selected.require(ctx, current, q, workflowPin) != nil {
		return fail()
	}
	return facts, nil
}

// PreviewAcceptedRunExperienceV1 在独立历史验收核验后，另核对已捕获的有效候选。
// 不打开通用 mode=ro WAL，不启动、续跑、验收或写候选。
func (Service) PreviewAcceptedRunExperienceV1(ctx context.Context, current TaskScope, q AcceptedRunExperienceSelectionV1) (RunExperiencePreviewV1, error) {
	var zero RunExperiencePreviewV1
	fail := func() (RunExperiencePreviewV1, error) { return zero, ErrRunExperiencePreviewV1 }
	facts, err := readAcceptedRunCriterionColdV1(ctx, current, q)
	if err != nil {
		return fail()
	}
	state, hash := current.StateDir, facts.scope.WorkspaceHash
	candidate, memoryPin, err := experienceCandidateV1(ctx, state, hash, facts.run, facts.events)
	if err != nil {
		return fail()
	}
	attempts, err := experienceAttemptsV1(facts.events)
	if err != nil {
		return fail()
	}
	x, err := memory.NewRunExperienceV1(facts.scope, facts.source, candidate, &facts.evidence, attempts)
	if err != nil {
		return fail()
	}
	counts, err := x.CountsV1()
	if err != nil || !facts.unchanged(ctx, current) || !experienceFileUnchangedV1(memoryDBPath(state, hash), memoryPin) || !candidate.ExpiresAt.After(time.Now().UTC()) {
		return fail()
	}
	return RunExperiencePreviewV1{Experience: x, Counts: counts, ReviewOnly: true, AcceptanceEvidence: "verified_historical", UsageEvidence: "unavailable", TransportEvidence: "unavailable"}, nil
}
