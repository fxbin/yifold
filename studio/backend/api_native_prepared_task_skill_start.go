// [INPUT]: 本机原已准备任务坐标、用户明确选定的 native 手动技能名称及审阅身份。
// [OUTPUT]: 只读原包审阅与一次专属确认；回执仅绑定原 Task/Worker 观察。
// [POS]: 不安装、启用或执行未选技能，不回退普通首启，不传递原文或扩大既有权限。
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type NativePreparedTaskSkillStartRequest struct {
	Workspace          string `json:"workspace"`
	WorkspaceHash      string `json:"workspace_hash"`
	TaskID             string `json:"task_id"`
	PreparedRevision   uint64 `json:"prepared_revision"`
	WorkflowID         string `json:"workflow_id"`
	DefinitionRevision uint64 `json:"definition_revision"`
	Name               string `json:"name"`
}

type NativePreparedTaskSkillStartConfirmRequest struct {
	NativePreparedTaskSkillStartRequest
	PackageDigest  string `json:"package_digest"`
	SkillSHA256    string `json:"skill_sha256"`
	ContentDigest  string `json:"content_digest"`
	SourceDigest   string `json:"source_digest"`
	ReviewDigest   string `json:"review_digest"`
	AllowSkillSend bool   `json:"allow_skill_send"`
	AllowModelSend bool   `json:"allow_model_send"`
}

type NativePreparedTaskSkillStartAck struct {
	Status             string `json:"status"`
	WorkspaceHash      string `json:"workspace_hash"`
	TaskID             string `json:"task_id"`
	PreparedRevision   uint64 `json:"prepared_revision"`
	WorkflowID         string `json:"workflow_id"`
	DefinitionRevision uint64 `json:"definition_revision"`
	Name               string `json:"name"`
	PackageDigest      string `json:"package_digest"`
	SkillSHA256        string `json:"skill_sha256"`
	ContentDigest      string `json:"content_digest"`
	SourceDigest       string `json:"source_digest"`
	ReviewDigest       string `json:"review_digest"`
	ErrorCode          string `json:"error_code,omitempty"`
}

func nativePreparedTaskSkillStartRequestOK(q NativePreparedTaskSkillStartRequest) bool {
	const limited = "wf_reviewed_limit_"
	return filepath.IsAbs(q.Workspace) && filepath.Clean(q.Workspace) == q.Workspace && len(q.Workspace) <= 4096 &&
		utf8.ValidString(q.Workspace) && strings.TrimSpace(q.Workspace) == q.Workspace &&
		strings.IndexFunc(q.Workspace, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0 &&
		contract.ValidEvidenceDigest(q.WorkspaceHash) && nativeGoalMemoryTaskID.MatchString(q.TaskID) &&
		strings.HasPrefix(q.WorkflowID, limited) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(q.WorkflowID, limited)) &&
		q.PreparedRevision >= 2 && q.PreparedRevision <= 1<<53-1 && q.DefinitionRevision > 0 && q.DefinitionRevision <= 1<<53-1 &&
		app.ValidReviewedWorkspaceSkillName(q.Name)
}

func nativePreparedTaskSkillStartConfirmOK(q NativePreparedTaskSkillStartConfirmRequest) bool {
	return nativePreparedTaskSkillStartRequestOK(q.NativePreparedTaskSkillStartRequest) && q.AllowSkillSend && q.AllowModelSend &&
		contract.ValidEvidenceDigest(q.PackageDigest) && contract.ValidEvidenceDigest(q.SkillSHA256) &&
		contract.ValidEvidenceDigest(q.ContentDigest) && contract.ValidEvidenceDigest(q.SourceDigest) && contract.ValidEvidenceDigest(q.ReviewDigest)
}

func nativePreparedTaskSkillStartExactJSON(raw []byte, fields []string) error {
	if len(raw) > 16*1024 || nativeGoalMemoryStartExactJSON(raw, fields) != nil {
		return errInvalid("受审技能首启需要明确原选择及精确字段")
	}
	return nil
}

func (q *NativePreparedTaskSkillStartRequest) UnmarshalJSON(raw []byte) error {
	if err := nativePreparedTaskSkillStartExactJSON(raw, []string{"workspace", "workspace_hash", "task_id", "prepared_revision", "workflow_id", "definition_revision", "name"}); err != nil {
		return err
	}
	type plain NativePreparedTaskSkillStartRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativePreparedTaskSkillStartRequestOK(NativePreparedTaskSkillStartRequest(decoded)) {
		return errInvalid("受审技能首启审阅请求无法核对")
	}
	*q = NativePreparedTaskSkillStartRequest(decoded)
	return nil
}

func (q *NativePreparedTaskSkillStartConfirmRequest) UnmarshalJSON(raw []byte) error {
	if err := nativePreparedTaskSkillStartExactJSON(raw, []string{"workspace", "workspace_hash", "task_id", "prepared_revision", "workflow_id", "definition_revision", "name",
		"package_digest", "skill_sha256", "content_digest", "source_digest", "review_digest", "allow_skill_send", "allow_model_send"}); err != nil {
		return err
	}
	// 禁止内嵌请求自身的 UnmarshalJSON 吞掉明确确认字段。
	type base NativePreparedTaskSkillStartRequest
	var decoded struct {
		base
		PackageDigest  string `json:"package_digest"`
		SkillSHA256    string `json:"skill_sha256"`
		ContentDigest  string `json:"content_digest"`
		SourceDigest   string `json:"source_digest"`
		ReviewDigest   string `json:"review_digest"`
		AllowSkillSend bool   `json:"allow_skill_send"`
		AllowModelSend bool   `json:"allow_model_send"`
	}
	if json.Unmarshal(raw, &decoded) != nil {
		return errInvalid("受审技能首启确认请求无法核对")
	}
	actual := NativePreparedTaskSkillStartConfirmRequest{NativePreparedTaskSkillStartRequest: NativePreparedTaskSkillStartRequest(decoded.base),
		PackageDigest: decoded.PackageDigest, SkillSHA256: decoded.SkillSHA256, ContentDigest: decoded.ContentDigest, SourceDigest: decoded.SourceDigest, ReviewDigest: decoded.ReviewDigest,
		AllowSkillSend: decoded.AllowSkillSend, AllowModelSend: decoded.AllowModelSend}
	if !nativePreparedTaskSkillStartConfirmOK(actual) {
		return errInvalid("受审技能首启确认请求无法核对")
	}
	*q = actual
	return nil
}

func (q NativePreparedTaskSkillStartRequest) options() app.PreparedTaskFirstStartOptions {
	return app.PreparedTaskFirstStartOptions{Revision: q.PreparedRevision, WorkflowID: app.WorkflowID(q.WorkflowID), DefinitionRevision: q.DefinitionRevision}
}

func nativePreparedTaskSkillReviewMatches(q NativePreparedTaskSkillStartRequest, report app.PreparedTaskSkillStartReview, packageDigest string) bool {
	return report.ReviewOnly && report.WorkspaceHash == q.WorkspaceHash && string(report.TaskID) == q.TaskID &&
		report.PreparedRevision == q.PreparedRevision && string(report.WorkflowID) == q.WorkflowID && report.DefinitionRevision == q.DefinitionRevision &&
		report.Name == q.Name && report.PackageDigest == packageDigest && report.PackageFiles == 1 && report.PackageBytes > 0 &&
		report.ReviewedTaskRevision+1 == q.PreparedRevision && report.MaxModelRequests > 0 && report.MaxModelRequests <= 1<<53-1 &&
		contract.ValidEvidenceDigest(report.ReviewDigest) && contract.ValidEvidenceDigest(report.SkillSHA256) &&
		contract.ValidEvidenceDigest(report.ContentDigest) && contract.ValidEvidenceDigest(report.SourceDigest)
}

func nativePreparedTaskSkillConfirmMatches(q NativePreparedTaskSkillStartConfirmRequest, report app.PreparedTaskSkillStartReview) bool {
	return nativePreparedTaskSkillReviewMatches(q.NativePreparedTaskSkillStartRequest, report, q.PackageDigest) &&
		report.SkillSHA256 == q.SkillSHA256 && report.ContentDigest == q.ContentDigest &&
		report.SourceDigest == q.SourceDigest && report.ReviewDigest == q.ReviewDigest
}

func nativePreparedTaskSkillAck(q NativePreparedTaskSkillStartConfirmRequest, status, code string) NativePreparedTaskSkillStartAck {
	return NativePreparedTaskSkillStartAck{Status: status, WorkspaceHash: q.WorkspaceHash, TaskID: q.TaskID, PreparedRevision: q.PreparedRevision,
		WorkflowID: q.WorkflowID, DefinitionRevision: q.DefinitionRevision, Name: q.Name, PackageDigest: q.PackageDigest, SkillSHA256: q.SkillSHA256,
		ContentDigest: q.ContentDigest, SourceDigest: q.SourceDigest, ReviewDigest: q.ReviewDigest, ErrorCode: code}
}

// nativePreparedTaskSkillReturned recognizes only the original attached task
// with an actually cold-observed original first Worker. An attach conflict can
// return someone else's current view; such a view is never a launch receipt.
func nativePreparedTaskSkillReturned(q NativePreparedTaskSkillStartConfirmRequest, review app.PreparedTaskSkillStartReview, view app.TaskView, runErr error) bool {
	if errors.Is(runErr, app.ErrManualSkillFirstDispatchUnconfirmed) || errors.Is(runErr, app.ErrTaskConflict) ||
		errors.Is(runErr, app.ErrStateCorrupt) || errors.Is(runErr, app.ErrWorkflowAttemptUnconfirmed) {
		return false
	}
	b, w := view.WorkflowBinding, view.Workflow
	if string(view.ID) != q.TaskID || view.WorkspaceHash != q.WorkspaceHash || view.Revision != q.PreparedRevision+1 || view.State != "active" ||
		view.Completion != nil || len(view.Assignments) != 0 || view.Definition.IssueSource != nil || view.Definition.AcceptanceDigest != review.AcceptanceDigest ||
		b == nil || !b.Attached || b.WorkflowID != q.WorkflowID || b.DefinitionRevision != q.DefinitionRevision || b.AuthorizedRevision != review.ReviewedTaskRevision ||
		b.ReviewedPlanDigest != review.ReviewedPlanDigest || b.DefinitionArtifact.SHA256 != review.DefinitionSHA256 ||
		b.ConfigFingerprint != review.ConfigFingerprint || b.MaxModelRequests != review.MaxModelRequests || b.PlanMode != "" || b.GoalSequenceDigest != "" ||
		b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || w == nil || !w.ReviewedManualSkillSelectedV1 ||
		w.TaskID != q.TaskID || w.WorkspaceHash != q.WorkspaceHash || w.WorkflowID != q.WorkflowID || w.Sequence <= 1 || w.TaskState != "active" ||
		w.Definition == nil || string(w.Definition.ID) != b.DefinitionID || w.Definition.Revision != q.DefinitionRevision ||
		w.Definition.Artifact != b.DefinitionArtifact || w.ConfigFingerprint != b.ConfigFingerprint || w.PlanMode != "" || w.HostLaunch != nil || len(w.Steps) != 4 {
		return false
	}
	worker := w.Steps[0]
	if worker.ID != "worker" || worker.Kind != "execute" || !nativeGoalWorkerMemoryReceiptRunID.MatchString(string(worker.RunID)) || worker.RunPhase == "" ||
		worker.RunPhase == "binding_unconfirmed" || len(worker.Attempts) != 1 {
		return false
	}
	attempt := worker.Attempts[0]
	return attempt.Number == 1 && attempt.RunID == worker.RunID && attempt.CreationEventID != "" && attempt.StartedSeq > 1 && attempt.StartedSeq <= w.Sequence
}

// Resolve exactly the existing native desktop scope. The App repeats its
// canonical outside-workspace check when reviewing and starting the original.
func nativePreparedTaskSkillStartScope(q NativePreparedTaskSkillStartRequest) (app.WorkflowScope, string, error) {
	var empty app.WorkflowScope
	scope, origin, err := desktopWorkflowScope(q.Workspace, "")
	if err != nil || scope.Workspace != q.Workspace || scope.Config.Preset != config.PresetCoding || scope.Config.Skills == nil || !scope.Config.Skills.Enabled ||
		scope.Config.Tools.DelegateAsync || scope.Config.MCP != nil || len(scope.Config.Hooks) != 0 {
		return empty, "", errInvalid("受审技能首启原工作区及配置无法核对")
	}
	scope.StateDir, err = filepath.EvalSymlinks(scope.StateDir)
	if err != nil {
		return empty, "", errInvalid("受审技能首启原状态目录无法核对")
	}
	relative, err := filepath.Rel(scope.Workspace, scope.StateDir)
	if err != nil || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
		return empty, "", errInvalid("受审技能首启原状态目录无法核对")
	}
	hash, err := app.WorkspaceHash(scope.Workspace, scope.Config)
	if err != nil || hash != q.WorkspaceHash {
		return empty, "", errInvalid("受审技能首启原工作区身份无法核对")
	}
	return scope, origin, nil
}

func (service *Service) NativePreparedTaskSkillStartAvailable(ctx context.Context) bool {
	return nativeGoalWorkerMemoryReceiptEnabled && service != nil && service.api != nil && service.api.controller != nil && ctx != nil && ctx.Err() == nil
}

func (service *Service) PreviewPreparedTaskSkillStartNative(ctx context.Context, q NativePreparedTaskSkillStartRequest) (app.PreparedTaskSkillStartReview, error) {
	var empty app.PreparedTaskSkillStartReview
	if !service.NativePreparedTaskSkillStartAvailable(ctx) || !nativePreparedTaskSkillStartRequestOK(q) {
		return empty, errInvalid("仅原生桌面可审阅明确的原受审技能首启")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	scope, _, err := nativePreparedTaskSkillStartScope(q)
	if err != nil || ctx.Err() != nil {
		return empty, errInvalid("受审技能首启原工作区无法核对")
	}
	// 先核明确原准备记录，避免错误任务坐标触发所选包正文读取。
	anchor := app.PreparedTaskBindingAnchor{TaskID: app.TaskID(q.TaskID), TaskRevision: q.PreparedRevision, WorkflowID: app.WorkflowID(q.WorkflowID), DefinitionRevision: q.DefinitionRevision}
	prepared, err := service.api.service.ReadPreparedTaskBinding(ctx, app.TaskScope(scope), anchor)
	if err != nil || prepared.Status != "verified" || prepared.Facts == nil || prepared.Facts.PreparedTaskBindingAnchor != anchor ||
		prepared.Facts.InstanceObservation != "not_observed" || !prepared.Facts.ConfigMatches || prepared.Facts.MaxModelRequests == 0 || ctx.Err() != nil {
		return empty, errInvalid("受审技能首启原准备记录无法核对")
	}
	state, err := service.api.service.ReadReviewedWorkspaceSkill(ctx, scope.Workspace, q.Name)
	if err != nil || !state.Enabled || state.Name != q.Name || state.PackageFiles != 1 || !contract.ValidEvidenceDigest(state.PackageDigest) || ctx.Err() != nil {
		return empty, errInvalid("原工作区已启用的受审技能包无法核对")
	}
	review, err := service.api.service.ReviewPreparedTaskSkillStart(ctx, app.TaskScope(scope), app.TaskID(q.TaskID), q.options(), q.Name, state.PackageDigest)
	if err != nil || ctx.Err() != nil || !nativePreparedTaskSkillReviewMatches(q, review, state.PackageDigest) {
		return empty, errInvalid("原技能首启审阅无法核实，请检查原包和准备记录")
	}
	return review, nil
}

func (service *Service) ConfirmPreparedTaskSkillStartNative(ctx context.Context, q NativePreparedTaskSkillStartConfirmRequest) (NativePreparedTaskSkillStartAck, error) {
	var empty NativePreparedTaskSkillStartAck
	if !service.NativePreparedTaskSkillStartAvailable(ctx) || !nativePreparedTaskSkillStartConfirmOK(q) {
		return empty, errInvalid("原受审技能首启、明确发送许可或原准备身份无法核对")
	}
	api := service.api
	scope, origin, err := nativePreparedTaskSkillStartScope(q.NativePreparedTaskSkillStartRequest)
	if err != nil || ctx.Err() != nil {
		return empty, errInvalid("受审技能首启原工作区无法核对")
	}
	reviewCtx, stopReview := context.WithTimeout(ctx, 30*time.Second)
	review, err := api.service.ReviewPreparedTaskSkillStart(reviewCtx, app.TaskScope(scope), app.TaskID(q.TaskID), q.options(), q.Name, q.PackageDigest)
	stopReview()
	if err != nil || ctx.Err() != nil || !nativePreparedTaskSkillConfirmMatches(q, review) {
		return empty, errInvalid("原受审技能首启审阅已变化或不可核实，请勿重复启动")
	}
	runCtx, cancel, err := api.controller.runContext()
	if err != nil {
		return empty, err
	}
	owner := nativeGoalMemoryOwner(scope, q.TaskID, q.WorkflowID, q.PreparedRevision, q.DefinitionRevision)
	unknown := nativePreparedTaskSkillAck(q, "unconfirmed", CodeManualSkillFirstDispatchUnconfirmed)
	if err := api.goalMemoryStart.consumeManualSkill(owner); err != nil {
		cancel()
		return unknown, nil
	}
	result := make(chan NativePreparedTaskSkillStartAck, 1)
	if err := api.controller.launch(func() {
		defer cancel()
		stream := newDesktopRunStream(api.controller, runScope{origin, scope.StateDir, scope.Config}, cancel, q.WorkflowID, "")
		stream.suppressCompletionHooks = true
		options := q.options()
		options.OnEvent = stream.forward
		view, runErr := api.service.StartPreparedTaskWithReviewedSkill(runCtx, app.TaskScope(scope), app.TaskID(q.TaskID), options, q.Name, q.PackageDigest, q.ReviewDigest)
		stream.close()
		if !nativePreparedTaskSkillReturned(q, review, view, runErr) {
			result <- unknown
			return
		}
		code := ""
		if runErr != nil {
			code = MapError(runErr).Code
		}
		result <- nativePreparedTaskSkillAck(q, "returned", code)
	}); err != nil {
		cancel()
		return unknown, nil
	}
	select {
	case ack := <-result:
		return ack, nil
	case <-ctx.Done():
		return unknown, nil
	}
}
