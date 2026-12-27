// [INPUT]: 原本机交付候选与用户明确另行指定的一批有界管理包。
// [OUTPUT]: 原App权威双采样候选回执，含本机管理包集的精确摘要。
// [POS]: 不改变原任务验收、提交、技能加载、启停、模型或远端权限。
package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeTaskDeliveryManagedSkillsRequest 不允许调用者指定忽略路径或原选中技能。
type NativeTaskDeliveryManagedSkillsRequest struct {
	NativeTaskDeliveryCheckRequest
	Companions []app.TaskDeliveryManagedSkillCompanion `json:"companions"`
}

func nativeTaskDeliveryManagedSkillsRequestOK(q NativeTaskDeliveryManagedSkillsRequest) bool {
	return nativeTaskDeliveryRequestOK(q.NativeTaskDeliveryCheckRequest) && strings.HasPrefix(q.WorkflowID, "wf_reviewed_limit_") && app.ValidTaskDeliveryManagedSkillCompanions(q.Companions)
}

// UnmarshalJSON 严格区分旧七字段和新八字段；每个附带包的启用状态必须明确。
func (q *NativeTaskDeliveryManagedSkillsRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("附带技能交付核对需要原候选及明确的其它本机管理包")
	fields := []string{"workspace", "workspace_hash", "task_id", "task_revision", "workflow_id", "sequence", "head", "companions"}
	if len(raw) > 16384 || nativeGoalMemoryStartExactJSON(raw, fields) != nil {
		return invalid
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return invalid
	}
	var rows []json.RawMessage
	if json.Unmarshal(object["companions"], &rows) != nil || len(rows) == 0 || len(rows) > 7 {
		return invalid
	}
	companions := make([]app.TaskDeliveryManagedSkillCompanion, len(rows))
	for i, row := range rows {
		if nativeGoalMemoryStartExactJSON(row, []string{"name", "package_digest", "package_files", "package_bytes", "enabled"}) != nil ||
			json.Unmarshal(row, &companions[i]) != nil {
			return invalid
		}
	}
	delete(object, "companions")
	// 复用旧七字段本身的严格校验；上层已拒绝重复和额外字段。
	body, err := json.Marshal(object)
	var original NativeTaskDeliveryCheckRequest
	if err != nil || json.Unmarshal(body, &original) != nil {
		return invalid
	}
	got := NativeTaskDeliveryManagedSkillsRequest{NativeTaskDeliveryCheckRequest: original, Companions: companions}
	if !nativeTaskDeliveryManagedSkillsRequestOK(got) {
		return invalid
	}
	*q = got
	return nil
}

func nativeTaskDeliveryManagedSkillsResultOK(q NativeTaskDeliveryManagedSkillsRequest, v app.TaskDeliveryCheck) bool {
	return v.WorkspaceHash == q.WorkspaceHash && string(v.TaskID) == q.TaskID && v.TaskRevision == q.TaskRevision && v.WorkflowID == q.WorkflowID && v.Sequence == q.Sequence && v.Head == q.Head &&
		v.Phase == "waiting_human" && v.Projection == "reviewed_manual_skills_v2" && v.Omitted == 0 && v.ManagedSkillCount == 1+len(q.Companions) &&
		contract.ValidEvidenceDigest(v.ManagedSkillSetDigest) && v.IssueSourceDigest == "" && v.RecurringSeriesID == "" && v.RecurringSlotIndex == 0 && v.ReworkAttemptsUsed == 0
}

// NativeTaskDeliveryManagedSkillsAvailable 仅表示原生本机入口可用，不查询状态。
func (service *Service) NativeTaskDeliveryManagedSkillsAvailable(ctx context.Context) bool {
	return service.NativeTaskDeliveryCheckAvailable(ctx)
}

// CheckTaskDeliveryManagedSkillsNative 不退化为旧单包核对或其它远端候选入口。
func (service *Service) CheckTaskDeliveryManagedSkillsNative(ctx context.Context, q NativeTaskDeliveryManagedSkillsRequest) (app.TaskDeliveryCheck, error) {
	var empty app.TaskDeliveryCheck
	if !service.NativeTaskDeliveryManagedSkillsAvailable(ctx) || !nativeTaskDeliveryManagedSkillsRequestOK(q) {
		return empty, errInvalid("仅原生桌面可明确附带本机管理包核对交付候选")
	}
	ctx, cancel := context.WithTimeout(ctx, nativeTaskDeliveryTimeout)
	defer cancel()
	fail := errInvalid("原任务、本机候选或指定管理包身份未核实；未验收或重试")
	canonical, err := filepath.EvalSymlinks(q.Workspace)
	if err != nil || canonical != q.Workspace {
		return empty, fail
	}
	before, err := os.Lstat(canonical)
	if err != nil || !before.IsDir() {
		return empty, fail
	}
	current := func() bool {
		after, err := os.Lstat(canonical)
		return ctx.Err() == nil && err == nil && after.IsDir() && os.SameFile(before, after)
	}
	scope, _, err := desktopWorkflowScope(q.Workspace, "")
	if err != nil || scope.Workspace != canonical || !current() {
		return empty, fail
	}
	got, err := service.api.service.CheckTaskDeliveryForManagedSkills(ctx, app.TaskScope(scope), q.selection(), q.Companions)
	if err != nil || !current() || !nativeTaskDeliveryManagedSkillsResultOK(q, got) {
		return empty, fail
	}
	return got, nil
}
