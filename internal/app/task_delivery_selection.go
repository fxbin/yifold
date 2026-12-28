// [INPUT]: 用户明确选择的普通本地 Task/Workflow 完整坐标与候选 Git SHA-1。
// [OUTPUT]: App 对原选定任务、原工作流证据及双采样候选的一致性核验。
// [POS]: 仅只读核对，不创建授权、任务验收或交付候选；不接触特殊任务模式。

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// TaskDeliverySelection 定位由调用者明确选择的普通本地任务和完整提交。
// 不接受 Issue、周期或专属并行模式的附加授权。
type TaskDeliverySelection struct {
	WorkspaceHash string
	TaskID        TaskID
	TaskRevision  uint64
	WorkflowID    string
	Sequence      uint64
	Head          string
}

// taskDeliveryExpectedSelection is the host's original cold-observed choice,
// never a request field. A nonnil expectation with nil intent requires an
// ordinary unmarked workflow; nil expectation leaves older CLI callers alone.
type taskDeliveryExpectedSelection struct {
	intent           *workflow.ManualSkillStartIntentV1
	companions       []TaskDeliveryManagedSkillCompanion
	managedSetDigest string // 实际两次原Runtime采样和App核对后的本次摘要
}

const reviewedManualDeliveryProjectionV1 = "reviewed_manual_skill_v1"
const reviewedManualDeliveryProjectionV2 = "reviewed_manual_skills_v2"

func (expected taskDeliveryExpectedSelection) projection() string {
	if expected.intent != nil {
		if len(expected.companions) != 0 {
			return reviewedManualDeliveryProjectionV2
		}
		return reviewedManualDeliveryProjectionV1
	}
	return ""
}

const taskDeliverySelectionMaxJSInteger uint64 = 1<<53 - 1

var taskDeliverySelectionTaskID = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var taskDeliverySelectionWorkflowID = regexp.MustCompile(`^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var taskDeliverySelectionOID = regexp.MustCompile(`^[0-9a-f]{40}$`)

func taskDeliverySelectionWorkflowIDOK(id string) bool {
	const limited = "wf_reviewed_limit_"
	return taskDeliverySelectionWorkflowID.MatchString(id) ||
		(strings.HasPrefix(id, limited) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(id, limited)))
}
func taskDeliverySelectionOIDOK(s string) bool {
	return taskDeliverySelectionOID.MatchString(s) && strings.Trim(s, "0") != ""
}

// Valid 检查明确选择坐标的封闭形状；格式本身不是验收或授权。
func (q TaskDeliverySelection) Valid() bool {
	return contract.ValidEvidenceDigest(q.WorkspaceHash) && taskDeliverySelectionTaskID.MatchString(string(q.TaskID)) &&
		taskDeliverySelectionWorkflowIDOK(q.WorkflowID) && q.TaskRevision > 0 && q.TaskRevision <= taskDeliverySelectionMaxJSInteger &&
		q.Sequence > 0 && q.Sequence <= taskDeliverySelectionMaxJSInteger && taskDeliverySelectionOIDOK(q.Head)
}

// MatchesTaskDeliverySelection 仅收窄已由 App 冷核的普通线性任务投影，不重造
// 任何运行或验收事实。保留原普通已准备 Goal 子任务及两种真实交付前门。
func MatchesTaskDeliverySelection(q TaskDeliverySelection, v TaskView, configFingerprint string) bool {
	b, w := v.WorkflowBinding, v.Workflow
	if !q.Valid() || v.ID != q.TaskID || v.Revision != q.TaskRevision || v.WorkspaceHash != q.WorkspaceHash ||
		v.State != task.Active || v.Completion != nil || len(v.Assignments) != 0 || v.Definition.IssueSource != nil ||
		v.WorkerDecisionThroughReviewAcceptance != nil || b == nil || w == nil || !b.Attached ||
		!taskDeliverySelectionWorkflowIDOK(b.WorkflowID) || b.WorkflowID != q.WorkflowID || b.PlanMode != "" ||
		b.PreparedGoalSequenceDigest != "" || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil || b.GoalParallelBatch != nil ||
		b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 ||
		w.WorkflowID != q.WorkflowID || w.TaskID != string(q.TaskID) || w.WorkspaceHash != q.WorkspaceHash || w.Sequence != q.Sequence ||
		w.TaskState != string(task.Active) || w.PlanMode != "" || w.ParallelV2 != nil || w.ParallelBatchV1 != nil || w.ParallelBatchSecondV2 != nil ||
		w.Authorization != workflow.TaskWorkflowAuthorization || w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 ||
		!contract.ValidEvidenceDigest(configFingerprint) || b.ConfigFingerprint != configFingerprint || w.ConfigFingerprint != configFingerprint ||
		w.Definition == nil || string(w.Definition.ID) != b.DefinitionID || w.Definition.Revision != b.DefinitionRevision ||
		w.Definition.Artifact != b.DefinitionArtifact || !contract.ValidEvidenceDigest(w.Definition.Artifact.SHA256) {
		return false
	}
	if b.ReviewedPlanDigest == "" {
		if b.ReworkAttempts < 0 || !w.Finished || w.Phase != workflow.RunStateCompleted || w.FinishState != workflow.RunStateCompleted || w.ResumeIndex != -1 || len(w.Steps) != 3 {
			return false
		}
	} else if !contract.ValidEvidenceDigest(b.ReviewedPlanDigest) || b.ReworkAttempts != 0 || w.Finished ||
		w.Phase != "waiting_human" || w.ResumeIndex != 3 || len(w.Steps) != 4 ||
		w.Steps[3].ID != "accept" || w.Steps[3].State != "pending" || len(w.Steps[3].Attempts) != 0 {
		return false
	}
	report := w.Verification
	if report == nil || report.Evaluation.Verdict != contract.VerdictPassed ||
		report.Evaluation.AcceptanceDigest != v.Definition.AcceptanceDigest ||
		report.ResearchProvenance != nil || report.BatchResearchProvenance != nil || report.BatchSecondResearchProvenance != nil ||
		report.WorkerRunID == "" || report.ProgramRunID == "" || report.ReviewRunID == "" ||
		report.WorkerRunID == report.ProgramRunID || report.WorkerRunID == report.ReviewRunID || report.ProgramRunID == report.ReviewRunID ||
		len(report.Coverage.Entries) != 2 {
		return false
	}
	// App 已核相应真实 attempts；原投影也必须实际对应同三 Run。
	if w.Steps[0].RunID != report.WorkerRunID || w.Steps[1].RunID != report.ProgramRunID || w.Steps[2].RunID != report.ReviewRunID {
		return false
	}
	for _, step := range w.Steps[:3] {
		if step.State != string(workflow.StepSucceeded) {
			return false
		}
	}
	review, ok := report.Scope.Object("review")
	return ok && contract.ValidEvidenceDigest(review.Version)
}

// matchesTaskDeliverySelectionResult 把 App 原双核验回执精确绑定到用户提交前的同一
// Task/Workflow/报告，而不以新查询替代原选择。这里只比对摘要，不暴露报告正文。
func matchesTaskDeliverySelectionResult(q TaskDeliverySelection, v TaskView, got TaskDeliveryCheck, expected taskDeliveryExpectedSelection) bool {
	b, w := v.WorkflowBinding, v.Workflow
	report := w.Verification
	review, ok := report.Scope.Object("review")
	if !ok || got.TaskID != v.ID || got.TaskRevision != q.TaskRevision || got.WorkflowID != q.WorkflowID || got.Sequence != q.Sequence ||
		got.Phase != w.Phase || got.WorkspaceHash != q.WorkspaceHash || got.ConfigFingerprint != b.ConfigFingerprint ||
		got.DefinitionSHA256 != b.DefinitionArtifact.SHA256 || got.ReviewedPlanDigest != b.ReviewedPlanDigest ||
		got.WorkerRunID != report.WorkerRunID || got.ProgramRunID != report.ProgramRunID || got.ReviewRunID != report.ReviewRunID ||
		got.Head != q.Head || !taskDeliverySelectionOIDOK(got.Tree) || !taskDeliverySelectionOIDOK(got.Parent) || got.Observation != review.Version ||
		got.Files <= 0 || got.Files > 2049 || got.Bytes < 0 || got.Bytes > 16<<20 ||
		got.Projection != expected.projection() || w.ReviewedManualReferenceSkillSelectedV1 || w.ReviewedManualSkillSelectedV1 != (expected.intent != nil) || got.Omitted != 0 || got.IssueSourceDigest != "" || got.RecurringSeriesID != "" || got.RecurringSlotIndex != 0 ||
		got.ReworkAttemptsUsed < 0 || got.ReworkAttemptsUsed > b.ReworkAttempts {
		return false
	}
	if len(expected.companions) == 0 {
		if got.ManagedSkillCount != 0 || got.ManagedSkillSetDigest != "" {
			return false
		}
	} else if expected.intent == nil || !managedCompanionsExcludeSelected(expected.intent.Name, expected.companions) || got.ManagedSkillCount != 1+len(expected.companions) || !contract.ValidEvidenceDigest(expected.managedSetDigest) || got.ManagedSkillSetDigest != expected.managedSetDigest {
		return false
	}
	count := 0
	for _, entry := range report.Coverage.Entries {
		if entry.Status != contract.CoverageCompleted || entry.EvidenceRef == nil || entry.EvidenceRef.Bytes <= 0 ||
			!contract.ValidEvidenceDigest(entry.EvidenceRef.SHA256) || entry.SubjectVersion != review.Version {
			return false
		}
		switch entry.ObjectID {
		case "program":
			if entry.EvidenceRef.SHA256 != got.ProgramEvidenceSHA256 {
				return false
			}
			count |= 1
		case "review":
			if entry.EvidenceRef.SHA256 != got.ReviewEvidenceSHA256 {
				return false
			}
			count |= 2
		default:
			return false
		}
	}
	raw, err := json.Marshal(report)
	return count == 3 && err == nil && got.VerificationDigest == fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

// CheckTaskDeliveryForSelection 冷读原选择，收窄至普通线性工作流后调用既有双采样
// 交付核对；最终结果须与最初已核快照完全一致。旧 CLI 的候选核对接口保持原语义。
func (service Service) CheckTaskDeliveryForSelection(ctx context.Context, scope TaskScope, q TaskDeliverySelection) (TaskDeliveryCheck, error) {
	return service.checkTaskDeliveryForSelection(ctx, scope, q, nil)
}

// CheckTaskDeliveryForManagedSkills 只在原明确选中一个手动技能的普通工作流上另行核对明确附带管理包，
// 不用附带包启动、授权或代替原选中技能。旧单包入口保持原语义。
func (service Service) CheckTaskDeliveryForManagedSkills(ctx context.Context, scope TaskScope, q TaskDeliverySelection, companions []TaskDeliveryManagedSkillCompanion) (TaskDeliveryCheck, error) {
	if !strings.HasPrefix(q.WorkflowID, limitedReviewedPrefix) || !ValidTaskDeliveryManagedSkillCompanions(companions) {
		return TaskDeliveryCheck{}, ErrTaskConflict
	}
	return service.checkTaskDeliveryForSelection(ctx, scope, q, append([]TaskDeliveryManagedSkillCompanion(nil), companions...))
}

func (service Service) checkTaskDeliveryForSelection(ctx context.Context, scope TaskScope, q TaskDeliverySelection, companions []TaskDeliveryManagedSkillCompanion) (TaskDeliveryCheck, error) {
	var empty TaskDeliveryCheck
	if ctx == nil || !q.Valid() || scope.Config.Preset != config.PresetCoding {
		return empty, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	scope, hash, err := scope.resolve()
	if err != nil || hash != q.WorkspaceHash {
		return empty, ErrTaskConflict
	}
	v, err := service.GetTask(ctx, scope, q.TaskID)
	if err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !MatchesTaskDeliverySelection(q, v, scope.Config.Fingerprint()) {
		return empty, ErrTaskConflict
	}
	snapshot, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, v.Task)
	if err != nil {
		return empty, err
	}
	expected, err := nativeTaskDeliveryExpectedSelection(q, v, scope, hash, snapshot)
	if err != nil {
		return empty, err
	}
	if len(companions) != 0 {
		if expected.intent == nil || !managedCompanionsExcludeSelected(expected.intent.Name, companions) {
			return empty, ErrTaskConflict
		}
		expected.companions = companions
	}
	got, err := service.checkTaskDeliveryWithExpectedSelection(ctx, scope, q.TaskID, q.Head, "", q.Sequence, nil, &expected)
	if err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !matchesTaskDeliverySelectionResult(q, v, got, expected) {
		return empty, ErrTaskConflict
	}
	return got, nil
}

// nativeTaskDeliveryExpectedSelection binds the native observation to the
// authoritative cold snapshot, not the optional presentation flag alone.
func nativeTaskDeliveryExpectedSelection(q TaskDeliverySelection, v TaskView, scope TaskScope, hash string, snapshot *workflow.Snapshot) (taskDeliveryExpectedSelection, error) {
	var empty taskDeliveryExpectedSelection
	w, b := v.Workflow, v.WorkflowBinding
	if snapshot == nil || w == nil || b == nil || snapshot.TaskID != string(q.TaskID) || snapshot.WorkspaceHash != hash || hash != q.WorkspaceHash ||
		string(snapshot.WorkflowID) != q.WorkflowID || snapshot.LastSeq != q.Sequence || snapshot.SessionID != w.SessionID ||
		snapshot.Definition == nil || w.Definition == nil || *snapshot.Definition != *w.Definition || snapshot.ConfigFingerprint != b.ConfigFingerprint ||
		w.ReviewedManualReferenceSkillSelectedV1 || snapshot.ManualSkillStartIntent != nil && snapshot.ManualSkillStartIntent.HasReference() || w.ReviewedManualSkillSelectedV1 != (snapshot.ManualSkillStartIntent != nil) {
		return empty, ErrTaskConflict
	}
	intent := snapshot.ManualSkillStartIntent
	if intent == nil {
		return empty, nil
	}
	opts := PreparedTaskFirstStartOptions{Revision: intent.PreparedRevision, WorkflowID: snapshot.WorkflowID, DefinitionRevision: b.DefinitionRevision}
	if snapshot.GoalWorkerMemoryIntent != nil || snapshot.HostLaunch != nil || w.Phase != "waiting_human" ||
		!manualSkillOrdinaryBinding(v, scope, hash, opts, true) {
		return empty, ErrTaskConflict
	}
	frozen := *intent
	return taskDeliveryExpectedSelection{intent: &frozen}, nil
}
