// [INPUT]: 用户明确选择的本地工作区、当前普通 Task/Workflow 的完整坐标、完整 Git 提交 SHA-1。
// [OUTPUT]: 复用 App 双采样核验，仅返回与原选择相符的本地候选和真实三 Run 证据。
// [POS]: 仅原生桌面只读入口；不创建候选，不重新执行程序、模型或审批，不推送或验收。

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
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

func (q NativeTaskDeliveryCheckRequest) selection() app.TaskDeliverySelection {
	return app.TaskDeliverySelection{WorkspaceHash: q.WorkspaceHash, TaskID: app.TaskID(q.TaskID),
		TaskRevision: q.TaskRevision, WorkflowID: q.WorkflowID, Sequence: q.Sequence, Head: q.Head}
}

func nativeTaskDeliveryRequestOK(q NativeTaskDeliveryCheckRequest) bool {
	return filepath.IsAbs(q.Workspace) && filepath.Clean(q.Workspace) == q.Workspace && len(q.Workspace) <= 4096 && utf8.ValidString(q.Workspace) &&
		strings.TrimSpace(q.Workspace) == q.Workspace && strings.IndexFunc(q.Workspace, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0 &&
		q.selection().Valid()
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
	if err != nil || ctx.Err() != nil {
		return empty, unavailable
	}
	got, err := service.api.service.CheckTaskDeliveryForSelection(ctx, app.TaskScope(resolved), q.selection())
	if err != nil || ctx.Err() != nil {
		return empty, unavailable
	}
	return got, nil
}
