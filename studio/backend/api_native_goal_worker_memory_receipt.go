// [INPUT]: 原生工作台当前明确选择的本机工作区、Run 和创建事件锚。
// [OUTPUT]: App 已核历史参考元数据的同 scope 回执，不返回参考原文或当前记忆授权。
// [POS]: 只读原生绑定；不支持 HTTP 服务，不构造 Provider，不创建或继续 Run。

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// NativeGoalWorkerMemoryReceiptRequest 只定位原工作区同一 Run 的原创建事件。
// 不接受状态目录、参考制品路径、候选 ID、正文或任何执行选项。
type NativeGoalWorkerMemoryReceiptRequest struct {
	Workspace         string `json:"workspace"`
	WorkspaceHash     string `json:"workspace_hash"`
	RunID             string `json:"run_id"`
	CreationSeq       uint64 `json:"creation_seq"`
	CreationEventHash string `json:"creation_event_hash"`
}

var nativeGoalWorkerMemoryReceiptRunID = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// nativeGoalWorkerMemoryReceiptRequestOK 在解析任何工作区/配置前封闭格式。
func nativeGoalWorkerMemoryReceiptRequestOK(q NativeGoalWorkerMemoryReceiptRequest) bool {
	return filepath.IsAbs(q.Workspace) && filepath.Clean(q.Workspace) == q.Workspace &&
		len(q.Workspace) <= 4096 && utf8.ValidString(q.Workspace) && strings.TrimSpace(q.Workspace) == q.Workspace &&
		strings.IndexFunc(q.Workspace, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0 &&
		contract.ValidEvidenceDigest(q.WorkspaceHash) && nativeGoalWorkerMemoryReceiptRunID.MatchString(q.RunID) &&
		q.CreationSeq == 1 && contract.ValidEvidenceDigest("sha256:"+q.CreationEventHash)
}

// UnmarshalJSON 在原始绑定参数边界拒绝额外、重复、缺少、大小写不同的字段。
func (q *NativeGoalWorkerMemoryReceiptRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("历史参考回执需要五项精确定位")
	if len(raw) > 16384 || !utf8.Valid(raw) {
		return invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	begin, err := decoder.Token()
	if err != nil || begin != json.Delim('{') {
		return invalid
	}
	fields := map[string]bool{"workspace": false, "workspace_hash": false, "run_id": false, "creation_seq": false, "creation_event_hash": false}
	count := 0
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		seen, exists := fields[name]
		if err != nil || !ok || !exists || seen {
			return invalid
		}
		fields[name] = true
		count++
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return invalid
		}
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || count != len(fields) {
		return invalid
	}
	if _, err := decoder.Token(); err != io.EOF {
		return invalid
	}
	type request NativeGoalWorkerMemoryReceiptRequest
	var decoded request
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return invalid
	}
	actual := NativeGoalWorkerMemoryReceiptRequest(decoded)
	if !nativeGoalWorkerMemoryReceiptRequestOK(actual) {
		return invalid
	}
	*q = actual
	return nil
}

func nativeGoalWorkerMemoryReceiptResultOK(q NativeGoalWorkerMemoryReceiptRequest, view app.GoalWorkerMemoryReceipt) bool {
	return view.WorkspaceHash == q.WorkspaceHash && string(view.RunID) == q.RunID &&
		view.CreationSeq == q.CreationSeq && view.CreationEventHash == q.CreationEventHash &&
		((view.Status == "recorded" && view.Reference != nil) || (view.Status == "not_applicable" && view.Reference == nil))
}

// NativeGoalWorkerMemoryReceiptAvailable 仅表示本机平台绑定可用；不读取磁盘或配置。
func (service *Service) NativeGoalWorkerMemoryReceiptAvailable(ctx context.Context) bool {
	return nativeGoalWorkerMemoryReceiptEnabled && service != nil && service.api != nil && ctx != nil && ctx.Err() == nil
}

// ReadGoalWorkerMemoryReceiptNative 通过当前默认状态和 App 权威核验返回历史记录。
// App 返回元数据，不重审当前候选、不派发、不读取指定路径或原始材料供前端。
func (service *Service) ReadGoalWorkerMemoryReceiptNative(ctx context.Context, q NativeGoalWorkerMemoryReceiptRequest) (app.GoalWorkerMemoryReceipt, error) {
	var empty app.GoalWorkerMemoryReceipt
	if !service.NativeGoalWorkerMemoryReceiptAvailable(ctx) {
		return empty, errInvalid("仅本机原生桌面可读取历史参考回执")
	}
	if !nativeGoalWorkerMemoryReceiptRequestOK(q) {
		return empty, errInvalid("请核对原工作区、运行和创建事件")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	unavailable := errInvalid("本次历史参考回执无法核实，请重新核对原运行")
	resolved, _, err := desktopWorkflowScope(q.Workspace, "")
	if err != nil || ctx.Err() != nil {
		return empty, unavailable
	}
	got, err := service.api.service.ReadGoalWorkerMemoryReceipt(ctx, app.TaskScope(resolved), app.GoalWorkerMemoryReceiptQuery{
		WorkspaceHash: q.WorkspaceHash, RunID: domain.RunID(q.RunID),
		CreationSeq: q.CreationSeq, CreationEventHash: q.CreationEventHash,
	})
	if err != nil || ctx.Err() != nil || !nativeGoalWorkerMemoryReceiptResultOK(q, got) {
		return empty, unavailable
	}
	return got, nil
}
