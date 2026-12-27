// [INPUT]: 用户明确选择的本地工作区、当前普通 Task/Workflow 的完整坐标、完整 Git 提交 SHA-1。
// [OUTPUT]: 复用 App 双采样核验，仅返回与原选择相符的本地候选和真实三 Run 证据。
// [POS]: 仅原生桌面只读入口；不创建候选，不重新执行程序、模型或审批，不推送或验收。

package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeTaskDeliveryCheckRequest 只接受当前显式选中的普通任务及完整本地候选。
// 不暴露 CLI 的 projected-base、Issue、state_dir 或其他执行选项。
type NativeTaskDeliveryCheckRequest struct {
	Workspace     string `json:"workspace"`
	WorkspaceHash string `json:"workspace_hash"`
	TaskID        string `json:"task_id"`
	TaskRevision  uint64 `json:"task_revision"`
	WorkflowID    string `json:"workflow_id"`
	Sequence      uint64 `json:"sequence"`
	Head          string `json:"head"`
}

// UnmarshalJSON 在 Wails 原始参数边界拒绝未知、重复或大小写不同的字段，不能
// 让被静默忽略的 state_dir、Issue 或执行选项伪装成已被接纳的正确请求。
func (q *NativeTaskDeliveryCheckRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("本地候选核对需要七项精确选择")
	if len(raw) > 16384 {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	begin, err := d.Token()
	if err != nil || begin != json.Delim('{') {
		return invalid
	}
	fields := map[string]bool{"workspace": false, "workspace_hash": false, "task_id": false, "task_revision": false, "workflow_id": false, "sequence": false, "head": false}
	count := 0
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		seen, exists := fields[name]
		if err != nil || !ok || !exists || seen {
			return invalid
		}
		fields[name] = true
		count++
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return invalid
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || count != len(fields) {
		return invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return invalid
	}
	type request NativeTaskDeliveryCheckRequest
	var decoded request
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return invalid
	}
	actual := NativeTaskDeliveryCheckRequest(decoded)
	if !nativeTaskDeliveryRequestOK(actual) {
		return invalid
	}
	*q = actual
	return nil
}

const nativeTaskDeliveryTimeout = 30 * time.Second
const nativeTaskDeliveryMaxJSInteger uint64 = 1<<53 - 1

var nativeTaskDeliveryTaskID = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var nativeTaskDeliveryWorkflowID = regexp.MustCompile(`^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var nativeTaskDeliveryOID = regexp.MustCompile(`^[0-9a-f]{40}$`)

func nativeTaskDeliveryWorkflowIDOK(id string) bool {
	const limited = "wf_reviewed_limit_"
	return nativeTaskDeliveryWorkflowID.MatchString(id) ||
		(strings.HasPrefix(id, limited) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(id, limited)))
}
func nativeTaskDeliveryOIDOK(s string) bool {
	return nativeTaskDeliveryOID.MatchString(s) && strings.Trim(s, "0") != ""
}
func nativeTaskDeliveryRequestOK(q NativeTaskDeliveryCheckRequest) bool {
	return filepath.IsAbs(q.Workspace) && filepath.Clean(q.Workspace) == q.Workspace && len(q.Workspace) <= 4096 && utf8.ValidString(q.Workspace) &&
		strings.TrimSpace(q.Workspace) == q.Workspace && strings.IndexFunc(q.Workspace, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0 &&
		contract.ValidEvidenceDigest(q.WorkspaceHash) && nativeTaskDeliveryTaskID.MatchString(q.TaskID) && nativeTaskDeliveryWorkflowIDOK(q.WorkflowID) &&
		q.TaskRevision > 0 && q.TaskRevision <= nativeTaskDeliveryMaxJSInteger && q.Sequence > 0 && q.Sequence <= nativeTaskDeliveryMaxJSInteger &&
		nativeTaskDeliveryOIDOK(q.Head)
}

// nativeTaskDeliverySelectionOK 仅收窄已由 App 冷核的普通线性任务投影，不重造
// 任何运行或验收事实。保留原普通已准备 Goal 子任务及两种真实交付前门。
func nativeTaskDeliverySelectionOK(q NativeTaskDeliveryCheckRequest, v app.TaskView, configFingerprint string) bool {
	b, w := v.WorkflowBinding, v.Workflow
	if string(v.ID) != q.TaskID || v.Revision != q.TaskRevision || v.WorkspaceHash != q.WorkspaceHash ||
		v.State != task.Active || v.Completion != nil || len(v.Assignments) != 0 || v.Definition.IssueSource != nil ||
		v.WorkerDecisionThroughReviewAcceptance != nil || b == nil || w == nil || !b.Attached ||
		!nativeTaskDeliveryWorkflowIDOK(b.WorkflowID) || b.WorkflowID != q.WorkflowID || b.PlanMode != "" ||
		b.PreparedGoalSequenceDigest != "" || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil || b.GoalParallelBatch != nil ||
		b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 ||
		w.WorkflowID != q.WorkflowID || w.TaskID != q.TaskID || w.WorkspaceHash != q.WorkspaceHash || w.Sequence != q.Sequence ||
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

// nativeTaskDeliveryResultOK 把 App 原双核验回执精确绑定到用户提交前的同一
// Task/Workflow/报告，而不以新查询替代原选择。这里只比对摘要，不暴露报告正文。
func nativeTaskDeliveryResultOK(q NativeTaskDeliveryCheckRequest, v app.TaskView, got app.TaskDeliveryCheck) bool {
	b, w := v.WorkflowBinding, v.Workflow
	report := w.Verification
	review, ok := report.Scope.Object("review")
	if !ok || got.TaskID != v.ID || got.TaskRevision != q.TaskRevision || got.WorkflowID != q.WorkflowID || got.Sequence != q.Sequence ||
		got.Phase != w.Phase || got.WorkspaceHash != q.WorkspaceHash || got.ConfigFingerprint != b.ConfigFingerprint ||
		got.DefinitionSHA256 != b.DefinitionArtifact.SHA256 || got.ReviewedPlanDigest != b.ReviewedPlanDigest ||
		got.WorkerRunID != report.WorkerRunID || got.ProgramRunID != report.ProgramRunID || got.ReviewRunID != report.ReviewRunID ||
		got.Head != q.Head || !nativeTaskDeliveryOIDOK(got.Tree) || !nativeTaskDeliveryOIDOK(got.Parent) || got.Observation != review.Version ||
		got.Files <= 0 || got.Files > 2049 || got.Bytes < 0 || got.Bytes > 16<<20 ||
		got.Projection != "" || got.Omitted != 0 || got.IssueSourceDigest != "" || got.RecurringSeriesID != "" || got.RecurringSlotIndex != 0 ||
		got.ReworkAttemptsUsed < 0 || got.ReworkAttemptsUsed > b.ReworkAttempts {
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

// NativeTaskDeliveryCheckAvailable 只报告原生入口是否存在，不读取配置、状态或工作区。
func (service *Service) NativeTaskDeliveryCheckAvailable(ctx context.Context) bool {
	return nativeTaskDeliveryEnabled && service != nil && service.api != nil && ctx != nil && ctx.Err() == nil
}

// CheckTaskDeliveryNative 仅明确点击后读取选定工作区、同一 Task 和完整提交。
// App 仍权威执行两次本地候选+冻结验证证据核对；此桥不创建任何 Git/Task/Run 写入。
func (service *Service) CheckTaskDeliveryNative(ctx context.Context, q NativeTaskDeliveryCheckRequest) (app.TaskDeliveryCheck, error) {
	var empty app.TaskDeliveryCheck
	if !service.NativeTaskDeliveryCheckAvailable(ctx) {
		return empty, errInvalid("仅本机原生桌面可核对任务交付候选")
	}
	if !nativeTaskDeliveryRequestOK(q) {
		return empty, errInvalid("请核对原任务、工作流版本及完整本地提交 SHA")
	}
	ctx, cancel := context.WithTimeout(ctx, nativeTaskDeliveryTimeout)
	defer cancel()
	unavailable := errInvalid("本次本地候选或已核任务证据无法确认，请重新核对原任务与提交")
	resolved, _, err := desktopWorkflowScope(q.Workspace, "")
	if err != nil || resolved.Config.Preset != config.PresetCoding || ctx.Err() != nil {
		return empty, unavailable
	}
	scope := app.TaskScope(resolved)
	v, err := service.api.service.GetTask(ctx, scope, app.TaskID(q.TaskID))
	if err != nil || ctx.Err() != nil || !nativeTaskDeliverySelectionOK(q, v, scope.Config.Fingerprint()) {
		return empty, unavailable
	}
	got, err := service.api.service.CheckTaskDelivery(ctx, scope, app.TaskID(q.TaskID), q.Head, q.Sequence)
	if err != nil || ctx.Err() != nil || !nativeTaskDeliveryResultOK(q, v, got) {
		return empty, unavailable
	}
	return got, nil
}
