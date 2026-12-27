// 原生历史参考首启仅使用用户明确选择的两份有界交接和一个标准。
// 预览无执行；确认通过现有控制器执行专属 App 入口，不回退普通启动。
package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativeGoalWorkerMemoryStartRequest struct {
	Workspace          string `json:"workspace"`
	Handoff            string `json:"handoff"`
	PredecessorHandoff string `json:"predecessor_handoff"`
	CriterionID        string `json:"criterion_id"`
}

type NativeGoalWorkerMemoryStartConfirmRequest struct {
	NativeGoalWorkerMemoryStartRequest
	WorkspaceHash      string `json:"workspace_hash"`
	TaskID             string `json:"task_id"`
	PreparedRevision   uint64 `json:"prepared_revision"`
	WorkflowID         string `json:"workflow_id"`
	DefinitionRevision uint64 `json:"definition_revision"`
	SequenceDigest     string `json:"sequence_digest"`
	ReferenceDigest    string `json:"reference_digest"`
	MaterialSHA256     string `json:"material_sha256"`
	ReviewDigest       string `json:"review_digest"`
	AllowMemorySend    bool   `json:"allow_memory_send"`
	AllowModelSend     bool   `json:"allow_model_send"`
}

type NativeGoalWorkerMemoryStartAck struct {
	Status             string `json:"status"`
	WorkspaceHash      string `json:"workspace_hash"`
	TaskID             string `json:"task_id"`
	PreparedRevision   uint64 `json:"prepared_revision"`
	WorkflowID         string `json:"workflow_id"`
	DefinitionRevision uint64 `json:"definition_revision"`
	SequenceDigest     string `json:"sequence_digest"`
	ReferenceDigest    string `json:"reference_digest"`
	MaterialSHA256     string `json:"material_sha256"`
	ReviewDigest       string `json:"review_digest"`
	ErrorCode          string `json:"error_code,omitempty"`
}

var nativeGoalMemoryTaskID = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var nativeGoalMemoryWorkflowID = regexp.MustCompile(`^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func nativeGoalMemoryWorkflowOK(id string) bool {
	const prefix = "wf_reviewed_limit_"
	return nativeGoalMemoryWorkflowID.MatchString(id) ||
		(strings.HasPrefix(id, prefix) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(id, prefix)))
}

func nativeGoalMemoryJSONOK(s string) bool {
	return len(s) > 0 && len(s) <= app.GoalHandoffMaxBytes && utf8.ValidString(s) &&
		strings.HasPrefix(strings.TrimSpace(s), "{") && json.Valid([]byte(s))
}

func nativeGoalMemoryStartRequestOK(q NativeGoalWorkerMemoryStartRequest) bool {
	return filepath.IsAbs(q.Workspace) && filepath.Clean(q.Workspace) == q.Workspace &&
		len(q.Workspace) <= 4096 && utf8.ValidString(q.Workspace) && strings.TrimSpace(q.Workspace) == q.Workspace &&
		strings.IndexFunc(q.Workspace, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0 &&
		nativeGoalMemoryJSONOK(q.Handoff) && nativeGoalMemoryJSONOK(q.PredecessorHandoff) && q.Handoff != q.PredecessorHandoff &&
		contract.ValidAcceptanceIdentifier(q.CriterionID)
}

func nativeGoalMemoryStartConfirmOK(q NativeGoalWorkerMemoryStartConfirmRequest) bool {
	return nativeGoalMemoryStartRequestOK(q.NativeGoalWorkerMemoryStartRequest) && q.AllowMemorySend && q.AllowModelSend &&
		nativeGoalMemoryTaskID.MatchString(q.TaskID) && nativeGoalMemoryWorkflowOK(q.WorkflowID) &&
		q.PreparedRevision >= 2 && q.PreparedRevision <= 1<<53-1 && q.DefinitionRevision > 0 && q.DefinitionRevision <= 1<<53-1 &&
		contract.ValidEvidenceDigest(q.WorkspaceHash) && contract.ValidEvidenceDigest(q.SequenceDigest) &&
		contract.ValidEvidenceDigest(q.ReferenceDigest) && contract.ValidEvidenceDigest(q.MaterialSHA256) && contract.ValidEvidenceDigest(q.ReviewDigest)
}

// 解码仅接受确切字段；JSON 重复键、别名、null、未知或缺项均不可进入执行。
func nativeGoalMemoryStartExactJSON(raw []byte, fields []string) error {
	invalid := errInvalid("历史参考首启需要明确原交接和精确字段")
	if len(raw) > 256*1024 || !utf8.Valid(raw) {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return invalid
	}
	seen := make(map[string]bool, len(fields))
	for _, key := range fields {
		seen[key] = false
	}
	count := 0
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		visited, exists := seen[key]
		if err != nil || !ok || !exists || visited {
			return invalid
		}
		seen[key] = true
		count++
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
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
	return nil
}

func (q *NativeGoalWorkerMemoryStartRequest) UnmarshalJSON(raw []byte) error {
	if err := nativeGoalMemoryStartExactJSON(raw, []string{"workspace", "handoff", "predecessor_handoff", "criterion_id"}); err != nil {
		return err
	}
	type plain NativeGoalWorkerMemoryStartRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativeGoalMemoryStartRequestOK(NativeGoalWorkerMemoryStartRequest(decoded)) {
		return errInvalid("历史参考首启请求无法核对")
	}
	*q = NativeGoalWorkerMemoryStartRequest(decoded)
	return nil
}

func (q *NativeGoalWorkerMemoryStartConfirmRequest) UnmarshalJSON(raw []byte) error {
	if err := nativeGoalMemoryStartExactJSON(raw, []string{
		"workspace", "handoff", "predecessor_handoff", "criterion_id", "workspace_hash", "task_id", "prepared_revision",
		"workflow_id", "definition_revision", "sequence_digest", "reference_digest", "material_sha256", "review_digest", "allow_memory_send", "allow_model_send",
	}); err != nil {
		return err
	}
	// 禁止内嵌请求自定义 UnmarshalJSON 吞掉确认字段。
	type base NativeGoalWorkerMemoryStartRequest
	var decoded struct {
		base
		WorkspaceHash      string `json:"workspace_hash"`
		TaskID             string `json:"task_id"`
		PreparedRevision   uint64 `json:"prepared_revision"`
		WorkflowID         string `json:"workflow_id"`
		DefinitionRevision uint64 `json:"definition_revision"`
		SequenceDigest     string `json:"sequence_digest"`
		ReferenceDigest    string `json:"reference_digest"`
		MaterialSHA256     string `json:"material_sha256"`
		ReviewDigest       string `json:"review_digest"`
		AllowMemorySend    bool   `json:"allow_memory_send"`
		AllowModelSend     bool   `json:"allow_model_send"`
	}
	if json.Unmarshal(raw, &decoded) != nil {
		return errInvalid("历史参考确认请求无法核对")
	}
	actual := NativeGoalWorkerMemoryStartConfirmRequest{NativeGoalWorkerMemoryStartRequest: NativeGoalWorkerMemoryStartRequest(decoded.base),
		WorkspaceHash: decoded.WorkspaceHash, TaskID: decoded.TaskID, PreparedRevision: decoded.PreparedRevision,
		WorkflowID: decoded.WorkflowID, DefinitionRevision: decoded.DefinitionRevision, SequenceDigest: decoded.SequenceDigest,
		ReferenceDigest: decoded.ReferenceDigest, MaterialSHA256: decoded.MaterialSHA256, ReviewDigest: decoded.ReviewDigest,
		AllowMemorySend: decoded.AllowMemorySend, AllowModelSend: decoded.AllowModelSend}
	if !nativeGoalMemoryStartConfirmOK(actual) {
		return errInvalid("历史参考确认请求无法核对")
	}
	*q = actual
	return nil
}

// 本机领取用真实解析后的目录及原准备身份；不含可变文件、摘要或来源标准。
// 己确认的原身份始终保留（即使调用结果未知），不因导航、取消连接或后台收束释放。
type nativeGoalMemoryStartOwner struct {
	workspace, state, task, workflow string
	revision, definition             uint64
}

type nativeSpecialStartKind uint8

const (
	nativeHistoryStart nativeSpecialStartKind = iota + 1
	nativeManualSkillStart
)

// 历史参考、手动技能与普通首启共享同一原准备身份；各自保留失败关闭语义。
type nativeGoalMemoryStartClaims struct {
	mu       sync.Mutex
	consumed map[nativeGoalMemoryStartOwner]nativeSpecialStartKind
	ordinary map[nativeGoalMemoryStartOwner]bool
}

func nativeGoalMemoryOwner(scope app.WorkflowScope, taskID, workflowID string, revision, definition uint64) nativeGoalMemoryStartOwner {
	state := scope.StateDir
	if resolved, err := filepath.EvalSymlinks(state); err == nil {
		state = resolved
	}
	return nativeGoalMemoryStartOwner{scope.Workspace, state, taskID, workflowID, revision, definition}
}

func (c *nativeGoalMemoryStartClaims) consume(owner nativeGoalMemoryStartOwner) error {
	return c.consumeSpecial(owner, nativeHistoryStart)
}

func (c *nativeGoalMemoryStartClaims) consumeManualSkill(owner nativeGoalMemoryStartOwner) error {
	return c.consumeSpecial(owner, nativeManualSkillStart)
}

func nativeSpecialStartUnconfirmed(kind nativeSpecialStartKind) error {
	if kind == nativeManualSkillStart {
		return app.ErrManualSkillFirstDispatchUnconfirmed
	}
	return app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed
}

func (c *nativeGoalMemoryStartClaims) consumeSpecial(owner nativeGoalMemoryStartOwner, kind nativeSpecialStartKind) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, claimed := c.consumed[owner]; claimed || c.ordinary[owner] || len(c.consumed) >= 1024 {
		return nativeSpecialStartUnconfirmed(kind)
	}
	if c.consumed == nil {
		c.consumed = make(map[nativeGoalMemoryStartOwner]nativeSpecialStartKind)
	}
	c.consumed[owner] = kind
	return nil
}

func (c *nativeGoalMemoryStartClaims) beginOrdinary(owner nativeGoalMemoryStartOwner) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if kind, claimed := c.consumed[owner]; claimed {
		return nativeSpecialStartUnconfirmed(kind)
	}
	if c.ordinary[owner] {
		return app.ErrTaskConflict
	}
	if c.ordinary == nil {
		c.ordinary = make(map[nativeGoalMemoryStartOwner]bool)
	}
	c.ordinary[owner] = true
	return nil
}

func (c *nativeGoalMemoryStartClaims) endOrdinary(owner nativeGoalMemoryStartOwner) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.ordinary, owner)
}

func (service *Service) NativeGoalWorkerMemoryStartAvailable(ctx context.Context) bool {
	return nativeGoalWorkerMemoryReceiptEnabled && service != nil && service.api != nil && service.api.controller != nil && ctx != nil && ctx.Err() == nil
}

func (service *Service) PreviewGoalWorkerMemoryStartNative(ctx context.Context, q NativeGoalWorkerMemoryStartRequest) (app.GoalWorkerMemoryStartReview, error) {
	var empty app.GoalWorkerMemoryStartReview
	if !service.NativeGoalWorkerMemoryStartAvailable(ctx) || !nativeGoalMemoryStartRequestOK(q) {
		return empty, errInvalid("仅原生桌面可核对明确历史参考首启")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	scope, _, err := desktopWorkflowScope(q.Workspace, "")
	if err != nil {
		return empty, errInvalid("历史参考首启原工作区无法核对")
	}
	review, err := service.api.service.ReviewPreparedGoalWorkerMemoryStart(ctx, app.TaskScope(scope), []byte(q.Handoff), []byte(q.PredecessorHandoff), q.CriterionID)
	if err != nil || ctx.Err() != nil {
		return empty, errInvalid("历史参考首启审阅无法核实，请检查原交接和准备记录")
	}
	return review, nil
}

func nativeGoalMemoryReviewMatches(q NativeGoalWorkerMemoryStartConfirmRequest, review app.GoalWorkerMemoryStartReview) bool {
	r := review.Reference
	return review.ReviewOnly && review.WorkspaceHash == q.WorkspaceHash && review.ReviewDigest == q.ReviewDigest &&
		string(r.TargetTaskID) == q.TaskID && string(r.TargetWorkflowID) == q.WorkflowID && r.TargetPreparedRevision == q.PreparedRevision &&
		r.TargetPlan.DefinitionRevision == q.DefinitionRevision && r.Lineage.CurrentSequenceDigest == q.SequenceDigest &&
		r.Digest == q.ReferenceDigest && review.MaterialSHA256 == q.MaterialSHA256 && r.CriterionID == q.CriterionID
}

func nativeGoalMemoryStartAck(q NativeGoalWorkerMemoryStartConfirmRequest, status, errorCode string) NativeGoalWorkerMemoryStartAck {
	return NativeGoalWorkerMemoryStartAck{Status: status, WorkspaceHash: q.WorkspaceHash, TaskID: q.TaskID, PreparedRevision: q.PreparedRevision,
		WorkflowID: q.WorkflowID, DefinitionRevision: q.DefinitionRevision, SequenceDigest: q.SequenceDigest,
		ReferenceDigest: q.ReferenceDigest, MaterialSHA256: q.MaterialSHA256, ReviewDigest: q.ReviewDigest, ErrorCode: errorCode}
}

// newNativeGoalWorkerMemoryStartStream 为这一次专属启动构建原桌面事件出口。
func newNativeGoalWorkerMemoryStartStream(controller *RunController, scope runScope, cancel context.CancelFunc, workflowID string) *desktopRunStream {
	stream := newDesktopRunStream(controller, scope, cancel, workflowID, "")
	stream.suppressCompletionHooks = true
	return stream
}

// Confirm 只进入一次专属首启；连接取消不取消后台，任何失去确切回执的情形均不允许重试。
func (service *Service) ConfirmGoalWorkerMemoryStartNative(ctx context.Context, q NativeGoalWorkerMemoryStartConfirmRequest) (NativeGoalWorkerMemoryStartAck, error) {
	var empty NativeGoalWorkerMemoryStartAck
	if !service.NativeGoalWorkerMemoryStartAvailable(ctx) || !nativeGoalMemoryStartConfirmOK(q) {
		return empty, errInvalid("原历史参考首启、明确发送许可或原准备身份无法核对")
	}
	api := service.api
	scope, origin, err := desktopWorkflowScope(q.Workspace, "")
	if err != nil {
		return empty, errInvalid("历史参考首启原工作区无法核对")
	}
	reviewCtx, stopReview := context.WithTimeout(ctx, 30*time.Second)
	review, err := api.service.ReviewPreparedGoalWorkerMemoryStart(reviewCtx, app.TaskScope(scope), []byte(q.Handoff), []byte(q.PredecessorHandoff), q.CriterionID)
	stopReview()
	if err != nil || ctx.Err() != nil || !nativeGoalMemoryReviewMatches(q, review) {
		return empty, errInvalid("原历史参考审阅已变化或不可核实，请勿重复启动")
	}
	runCtx, cancel, err := api.controller.runContext()
	if err != nil {
		return empty, err
	}
	owner := nativeGoalMemoryOwner(scope, q.TaskID, q.WorkflowID, q.PreparedRevision, q.DefinitionRevision)
	if err := api.goalMemoryStart.consume(owner); err != nil {
		cancel()
		return nativeGoalMemoryStartAck(q, "unconfirmed", CodeGoalWorkerMemoryFirstDispatchUnconfirmed), nil
	}
	result := make(chan NativeGoalWorkerMemoryStartAck, 1)
	if err := api.controller.launch(func() {
		defer cancel()
		stream := newNativeGoalWorkerMemoryStartStream(api.controller, runScope{origin, scope.StateDir, scope.Config}, cancel, q.WorkflowID)
		view, runErr := api.service.StartPreparedGoalWorkerMemory(runCtx, app.TaskScope(scope), []byte(q.Handoff), []byte(q.PredecessorHandoff), q.CriterionID, q.ReviewDigest, stream.forward)
		stream.close()
		code := ""
		if runErr != nil {
			code = MapError(runErr).Code
		}
		// 仅原已挂接实例的同任务回执能称为本次调用已返回；不返回大视图或原始错误。
		b := view.WorkflowBinding
		if string(view.ID) != q.TaskID || view.WorkspaceHash != q.WorkspaceHash || view.Revision <= q.PreparedRevision ||
			b == nil || !b.Attached || b.WorkflowID != q.WorkflowID || b.DefinitionRevision != q.DefinitionRevision ||
			b.GoalSequenceDigest != q.SequenceDigest {
			result <- nativeGoalMemoryStartAck(q, "unconfirmed", CodeGoalWorkerMemoryFirstDispatchUnconfirmed)
			return
		}
		result <- nativeGoalMemoryStartAck(q, "returned", code)
	}); err != nil {
		cancel()
		return nativeGoalMemoryStartAck(q, "unconfirmed", CodeGoalWorkerMemoryFirstDispatchUnconfirmed), nil
	}
	select {
	case ack := <-result:
		return ack, nil
	case <-ctx.Done():
		return nativeGoalMemoryStartAck(q, "unconfirmed", CodeGoalWorkerMemoryFirstDispatchUnconfirmed), nil
	}
}
