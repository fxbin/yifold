// loop_async_delegate.go 实现异步委派在 Agent Loop 内的停靠、终态吸收与
// 下轮交付：父 Loop 在模型无更多工具调用但存在非终态异步子时不终态化、
// 不发模型请求，停靠等待子完成信号或 steering；子完成事实由应用层回写父
// Journal，本 Loop 仅在安全点经 resync 吸收并按 steering 事件合同持久化
// 一次性交付标记。停靠期间不追加自身事件，外部事实只经 resyncProjection
// 进入投影，保持串行单写入者合同。
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// steeringKindSteer 是用户补充指导的既有 steering 种类。
const steeringKindSteer = "steer"

// steeringKindSubagentResult 标记一次异步子终态摘要的下轮交付，复用
// steering_input_submitted/consumed 事件合同；消息重建按该种类选择注入前缀。
const steeringKindSubagentResult = "subagent_result"

// asyncChildResultInputIDPrefix 是子结果交付标记的幂等标识前缀。
const asyncChildResultInputIDPrefix = "subagent-result-"

// asyncChildResultMessagePrefix 是注入下一次模型请求的子结果摘要前缀。
const asyncChildResultMessagePrefix = "[异步子任务完成报告]\n"

// asyncChildSummaryMaxBytes 限制单次交付给父上下文的子终态摘要长度。
const asyncChildSummaryMaxBytes = 2048

// asyncParkSteeringPollInterval 是停靠期间探测 steering 到达的周期；停靠
// 只探测收件箱长度、不取走值，消费统一由安全点完成，避免停靠吞掉投递。
const asyncParkSteeringPollInterval = 20 * time.Millisecond

// asyncChildWriterBlockedCode 是停靠期间拒绝父侧副作用工具的专用失败码。
const asyncChildWriterBlockedCode = "async_child_writer_active"

// asyncChildResultInputID 构造子结果交付标记的幂等标识。
func asyncChildResultInputID(childRunID string) string {
	return asyncChildResultInputIDPrefix + childRunID
}

// AsyncChildSet 登记本进程内活跃异步子运行的完成信号；Launch 登记新子，
// Settle 关闭并移除已完成子，Done 供父 Loop 停靠等待。父 Loop（读）与子
// goroutine（收束写）并发访问，以互斥锁保护。登记表只承载进程内运行时
// 事实，不写 Journal；跨进程重建依赖父投影与显式恢复门禁。
type AsyncChildSet struct {
	mu      sync.Mutex
	signals map[string]chan struct{}
}

// NewAsyncChildSet 创建空的异步子完成信号登记表。
func NewAsyncChildSet() *AsyncChildSet {
	return &AsyncChildSet{signals: make(map[string]chan struct{})}
}

// Launch 登记一个新异步子并返回其完成信号通道。
func (set *AsyncChildSet) Launch(childRunID string) chan struct{} {
	set.mu.Lock()
	defer set.mu.Unlock()
	signal := make(chan struct{})
	set.signals[childRunID] = signal
	return signal
}

// Settle 关闭并移除子的完成信号；重复收束幂等。
func (set *AsyncChildSet) Settle(childRunID string) {
	set.mu.Lock()
	defer set.mu.Unlock()
	if signal, exists := set.signals[childRunID]; exists {
		delete(set.signals, childRunID)
		close(signal)
	}
}

// Done 返回子的完成信号；子不在登记表（已收束或从未在本进程启动）时缺席。
func (set *AsyncChildSet) Done(childRunID string) (<-chan struct{}, bool) {
	set.mu.Lock()
	defer set.mu.Unlock()
	signal, exists := set.signals[childRunID]
	return signal, exists
}

// pendingAsyncChildIDs 返回投影中尚未完成（delegated）的子身份，按字典序
// 排序保证确定性。
func pendingAsyncChildIDs(projection *domain.RunProjection) []string {
	pending := make([]string, 0, len(projection.Children))
	for childID, record := range projection.Children {
		if record.State == "delegated" {
			pending = append(pending, childID)
		}
	}
	sort.Strings(pending)
	return pending
}

// asyncChildStillPending 报告指定子身份在投影中是否仍处于已委派未完成状态，
// 与 pendingAsyncChildIDs 同口径：停靠缺少活跃信号时据此区分「子刚在本进程
// 内收束」与「子确实没有存活 runner」。
func asyncChildStillPending(projection *domain.RunProjection, childRunID string) bool {
	record, exists := projection.Children[childRunID]
	return exists && record.State == "delegated"
}

// absorbSettledAsyncChild 在父读到「无存活信号」时重新同步投影并判定该子是否
// 已经收束：子运行完成时先把完成事实写进父 Journal，随后才关闭完成信号，
// 父在这两步之间读到信号缺失时，投影尚未吸收终态事实。重新同步后仍为非终态
// 的子才是真正没有存活 runner（进程重启遗留或同步审批暂停子）。
func (loop *Loop) absorbSettledAsyncChild(ctx context.Context, projection *domain.RunProjection, childRunID string) (bool, error) {
	if err := loop.resyncProjection(ctx, projection); err != nil {
		return false, err
	}
	return !asyncChildStillPending(projection, childRunID), nil
}

// asyncChildDelivery 是一次待交付的子终态摘要。
type asyncChildDelivery struct {
	childRunID string
	outcome    string
}

// undeliveredCompletedChildren 返回已完成且尚未持久化交付标记的子身份，
// 交付去重以 steering 消费幂等标识为准，进程内与 resume 回放共用同一口径。
func (loop *Loop) undeliveredCompletedChildren(projection *domain.RunProjection) []asyncChildDelivery {
	consumed := steeringConsumedIDs(loop.steeringConsumed)
	deliveries := make([]asyncChildDelivery, 0, len(projection.Children))
	for childID, record := range projection.Children {
		if record.State != "completed" {
			continue
		}
		if _, done := consumed[asyncChildResultInputID(childID)]; done {
			continue
		}
		deliveries = append(deliveries, asyncChildDelivery{childRunID: childID, outcome: record.Outcome})
	}
	sort.Slice(deliveries, func(i, j int) bool { return deliveries[i].childRunID < deliveries[j].childRunID })
	return deliveries
}

// asyncChildWriterActive 再同步投影并报告是否存在非终态子；停靠期间父侧
// 副作用类工具据此失败关闭，只读工具与 steering 不受限。
func (loop *Loop) asyncChildWriterActive(ctx context.Context, projection *domain.RunProjection) (bool, error) {
	if err := loop.resyncProjection(ctx, projection); err != nil {
		return false, err
	}
	return len(pendingAsyncChildIDs(projection)) > 0, nil
}

// refuseParentSideEffectWhileChildActive 在异步子活跃期间拒绝父侧副作用类
// 工具调用：按策略拒绝路径的审计形状落盘（提议 → 决策 → 操作失败 → 模型
// 可见结果），操作从未启动，模型可在剩余轮次内改用只读方案或等待子收束。
func (loop *Loop) refuseParentSideEffectWhileChildActive(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, operationID domain.OperationID, call ports.ToolCall) (contract.ToolResult, error) {
	result := contract.ToolFailure(asyncChildWriterBlockedCode, "an async child run is still active; parent side-effect tools stay closed until it settles (read-only tools and steering remain available)")
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventOperationFailed, TurnID: &turnID, OperationID: &operationID, Payload: mustJSON(operationPayload{ToolName: call.Name, Result: result})}); err != nil {
		return contract.ToolResult{}, err
	}
	if err := loop.appendToolResult(ctx, projection, input, turnID, operationID, result); err != nil {
		return contract.ToolResult{}, err
	}
	if err := loop.currentOperationFailureGuard(ctx, input.RunID); err != nil {
		return result, err
	}
	return result, nil
}

// deliverCompletedAsyncChildren 在安全点吸收外部完成事实并把尚未交付的子
// 终态摘要作为有界用户侧消息注入下一次模型请求；交付以 steering 事件的
// submitted/consumed 对持久化，幂等标识进入消费去重表，resume 回放不重复注入。
func (loop *Loop) deliverCompletedAsyncChildren(ctx context.Context, projection *domain.RunProjection, input RunInput, messages []ports.Message) ([]ports.Message, error) {
	if err := loop.resyncProjection(ctx, projection); err != nil {
		return messages, err
	}
	deliveries := loop.undeliveredCompletedChildren(projection)
	if len(deliveries) == 0 {
		return messages, nil
	}
	// Parent history is the recovery authority. A submission can already be
	// durable even when the following consumption append returned an error.
	events, err := loop.Journal.Load(ctx, input.RunID)
	if err != nil {
		return messages, fmt.Errorf("load async child delivery history: %w", err)
	}
	current, err := domain.Replay(events)
	if err != nil {
		return messages, fmt.Errorf("verify async child delivery history: %w", err)
	}
	if current.ID != projection.ID || current.WorkspaceHash != input.WorkspaceHash || current.LastSeq < projection.LastSeq {
		return messages, errors.New("async child delivery history changed")
	}
	for _, delivery := range deliveries {
		child := current.Children[delivery.childRunID]
		if child.State != "completed" || child.Outcome != delivery.outcome {
			return messages, errors.New("async child completion changed")
		}
		inputID := asyncChildResultInputID(delivery.childRunID)
		contentRef, err := pendingAsyncChildSubmission(events, inputID, delivery)
		if err != nil {
			return messages, err
		}
		fresh := contentRef == nil
		if fresh {
			summary, err := loop.asyncChildSummary(ctx, input.RunID, input.WorkspaceHash, delivery.childRunID, delivery.outcome)
			if err != nil {
				return messages, err
			}
			contentRef, err = loop.storeAsyncChildSummary(summary)
			if err != nil {
				return messages, err
			}
		}
		// Live delivery and recovery both use the actual redacted artifact, not
		// the newly synthesized summary or a new child-journal observation.
		summary, err := loop.readAsyncChildDeliveryContent(contentRef, delivery)
		if err != nil {
			return messages, err
		}
		if fresh {
			if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventSteeringInputSubmitted, Payload: mustJSON(steeringInputPayload{
				InputID: inputID, ContentRef: contentRef, Kind: steeringKindSubagentResult,
			})}); err != nil {
				return messages, err
			}
		}
		if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventSteeringInputConsumed, Payload: mustJSON(steeringConsumedPayload{
			InputID: inputID, ContentRef: contentRef, Outcome: "applied", Kind: steeringKindSubagentResult,
		})}); err != nil {
			return messages, err
		}
		messages = append(messages, ports.Message{Role: "user", Content: asyncChildResultMessagePrefix + summary})
		if loop.steeringConsumed == nil {
			loop.steeringConsumed = map[string]struct{}{}
		}
		loop.steeringConsumed[inputID] = struct{}{}
	}
	return messages, nil
}

// pendingAsyncChildSubmission returns the single original submission for a
// not-yet-consumed deterministic child input. Other kinds or multiple records
// with the same identity are ambiguous, never an invitation to regenerate.
func pendingAsyncChildSubmission(events []domain.Event, inputID string, delivery asyncChildDelivery) (*contract.Ref, error) {
	var found *contract.Ref
	completed := false
	for _, event := range events {
		switch event.Type {
		case domain.EventSubagentDelegated, domain.EventSubagentCompleted:
			var fact struct {
				ChildRunID string `json:"child_run_id"`
				Outcome    string `json:"outcome"`
			}
			if err := json.Unmarshal(event.Payload, &fact); err != nil {
				return nil, fmt.Errorf("decode async child completion: %w", err)
			}
			if fact.ChildRunID == delivery.childRunID {
				completed = event.Type == domain.EventSubagentCompleted && fact.Outcome == delivery.outcome
			}
		case domain.EventSteeringInputSubmitted, domain.EventSteeringInputConsumed:
			var payload struct {
				InputID    string          `json:"input_id"`
				Kind       string          `json:"kind"`
				ContentRef json.RawMessage `json:"content_ref"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return nil, fmt.Errorf("decode async child delivery history: %w", err)
			}
			if payload.InputID != inputID {
				continue
			}
			if !completed || event.Type != domain.EventSteeringInputSubmitted || found != nil || payload.Kind != steeringKindSubagentResult {
				return nil, errors.New("ambiguous async child delivery history")
			}
			ref, err := decodeAsyncChildSubmissionRef(payload.ContentRef)
			if err != nil {
				return nil, err
			}
			found = ref
		}
	}
	return found, nil
}

// A pending submission must retain the full original reference. Reject unknown,
// omitted or duplicate nested fields rather than silently normalizing them into
// a different reference when appending the consumption fact.
func decodeAsyncChildSubmissionRef(raw json.RawMessage) (*contract.Ref, error) {
	invalid := errors.New("invalid async child submission artifact reference")
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, invalid
	}
	fields := map[string]bool{"sha256": false, "bytes": false, "media_type": false, "truncated_preview": false}
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		seen, known := fields[key]
		if err != nil || !ok || !known || seen {
			return nil, invalid
		}
		fields[key] = true
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil || bytes.Equal(value, []byte("null")) {
			return nil, invalid
		}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, invalid
	}
	for _, seen := range fields {
		if !seen {
			return nil, invalid
		}
	}
	var ref contract.Ref
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, invalid
	}
	return &ref, nil
}

// readAsyncChildDeliveryContent validates the frozen artifact reference and its
// exact child/outcome prefix. The bounded read allows expansion from redaction
// of a truncated summary but never an unbounded submitted artifact.
func (loop *Loop) readAsyncChildDeliveryContent(ref *contract.Ref, delivery asyncChildDelivery) (string, error) {
	prefix := "child_run_id: " + delivery.childRunID + "\noutcome: " + delivery.outcome
	limit := int64(len(prefix) + len("\nsummary: ") + 4*asyncChildSummaryMaxBytes)
	if loop.Artifacts == nil || ref == nil || !contract.ValidEvidenceDigest(ref.SHA256) || ref.MediaType != "text/plain" || ref.Bytes < int64(len(prefix)) || ref.Bytes > limit {
		return "", errors.New("invalid async child delivery artifact reference")
	}
	content, err := loop.Artifacts.OpenBounded(*ref, limit)
	if err != nil {
		return "", fmt.Errorf("read async child delivery artifact: %w", err)
	}
	text := string(content)
	if int64(len(content)) != ref.Bytes || !utf8.Valid(content) || (text != prefix && !strings.HasPrefix(text, prefix+"\nsummary: ")) {
		return "", errors.New("async child delivery artifact does not match completion")
	}
	return text, nil
}

// storeAsyncChildSummary 把交付摘要脱敏落制品并返回引用；制品库不可用时
// 失败关闭，不得把摘要内联进事件。
func (loop *Loop) storeAsyncChildSummary(summary string) (*contract.Ref, error) {
	if loop.Artifacts == nil {
		return nil, errors.New("artifact store is required to deliver async child results")
	}
	ref, err := loop.Artifacts.Put([]byte(summary), "text/plain")
	if err != nil {
		return nil, fmt.Errorf("store async child summary: %w", err)
	}
	return &ref, nil
}

// asyncChildSummary 只读回放子运行 Journal 提取有界终态摘要：completed 取
// 最终回复，failed 取失败说明，cancelled 只报告终态；子历史缺失或损坏失败
// 关闭，不猜测子结果。
func (loop *Loop) asyncChildSummary(ctx context.Context, parentRunID domain.RunID, workspaceHash, childRunID, outcome string) (string, error) {
	events, err := loop.Journal.Load(ctx, domain.RunID(childRunID))
	if err != nil {
		return "", fmt.Errorf("load async child %s for delivery: %w", childRunID, err)
	}
	if len(events) == 0 {
		return "", errors.New("async child delivery journal is missing")
	}
	child, err := domain.Replay(events)
	if err != nil {
		return "", fmt.Errorf("replay async child for delivery: %w", err)
	}
	if child.ID != domain.RunID(childRunID) || child.ID == parentRunID || child.ParentRunID != parentRunID || child.WorkspaceHash != workspaceHash {
		return "", errors.New("async child delivery journal identity does not match")
	}
	// The parent's notification is not an independent proof that the source
	// Journal is still intact. Recheck the actual terminal and the same outcome
	// convention used when the application records completion.
	var expectedOutcome string
	var expectedTerminal domain.EventType
	switch child.State {
	case domain.RunCompleted:
		expectedOutcome, expectedTerminal = "ok", domain.EventRunCompleted
	case domain.RunFailed:
		expectedOutcome, expectedTerminal = "failed", domain.EventRunFailed
	case domain.RunCancelled:
		expectedOutcome, expectedTerminal = "cancelled", domain.EventRunCancelled
	default:
		return "", errors.New("async child delivery journal is not terminal")
	}
	if outcome != expectedOutcome {
		return "", errors.New("async child delivery outcome does not match journal terminal")
	}
	// Some read-only telemetry is valid after a terminal transition. Select
	// only the unique terminal fact of the replayed state, not a prior detail
	// from a different terminal kind or the last unrelated telemetry event.
	var terminal *domain.Event
	for i := range events {
		if events[i].Type != expectedTerminal {
			continue
		}
		if terminal != nil {
			return "", errors.New("async child delivery terminal is ambiguous")
		}
		terminal = &events[i]
	}
	if terminal == nil {
		return "", errors.New("async child delivery terminal is missing")
	}
	detail := ""
	switch expectedTerminal {
	case domain.EventRunCompleted:
		var payload struct {
			FinalResponse string `json:"final_response"`
		}
		if err := json.Unmarshal(terminal.Payload, &payload); err != nil {
			return "", fmt.Errorf("decode async child completion: %w", err)
		}
		detail = payload.FinalResponse
	case domain.EventRunFailed:
		var payload struct {
			Error      string `json:"error"`
			ErrorClass string `json:"error_class"`
		}
		if err := json.Unmarshal(terminal.Payload, &payload); err != nil {
			return "", fmt.Errorf("decode async child failure: %w", err)
		}
		if payload.Error != "" {
			detail = payload.Error
			if payload.ErrorClass != "" {
				detail += " (" + payload.ErrorClass + ")"
			}
		}
	}
	summary := "child_run_id: " + childRunID + "\noutcome: " + outcome
	if strings.TrimSpace(detail) != "" {
		summary += "\nsummary: " + truncateUTF8(detail, asyncChildSummaryMaxBytes)
	}
	return summary, nil
}

// truncateUTF8 按字节上限截断并保持 UTF-8 边界完整。
func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := text[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// parkForPendingAsyncChildren 在父模型无更多工具调用但异步子事实未收束时
// 停靠：先把模型说明作为助手消息落盘并以 continue 关闭当前轮次（run 不
// 终态化、不发模型请求），再等待全部非终态子完成或 steering 到达；仅有
// 未交付完成子时不停靠等待，直接回到安全点交付。读到无活跃信号时先再同步
// 投影：子已收束按已吸收处理，只有重新同步后仍是非终态的子（进程重启遗留
// 或同步审批暂停子）才失败关闭并引导显式恢复。返回 true 表示需要回到安全点
// 继续；false 表示无异步子事实，按既有流程收尾。
func (loop *Loop) parkForPendingAsyncChildren(ctx context.Context, projection *domain.RunProjection, input RunInput, turnID domain.TurnID, assistantText string) (bool, error) {
	if err := loop.resyncProjection(ctx, projection); err != nil {
		return false, err
	}
	pending := pendingAsyncChildIDs(projection)
	if len(pending) == 0 && len(loop.undeliveredCompletedChildren(projection)) == 0 {
		return false, nil
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventAssistantMessageAppended, TurnID: &turnID, Payload: mustJSON(domain.AssistantMessagePayload{Text: assistantText})}); err != nil {
		return false, err
	}
	if err := loop.append(ctx, projection, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventTurnClosed, TurnID: &turnID, Payload: mustJSON(domain.TurnClosedPayload{Outcome: "continue"})}); err != nil {
		return false, err
	}
	if len(pending) == 0 {
		return true, nil
	}
	steeringTicker := time.NewTicker(asyncParkSteeringPollInterval)
	defer steeringTicker.Stop()
	for {
		current := pendingAsyncChildIDs(projection)
		if len(current) == 0 {
			return true, nil
		}
		var waitOn <-chan struct{}
		for _, childID := range current {
			signal, live := loop.AsyncChildren.Done(childID)
			if !live {
				// 子可能刚在本进程内收束：完成事实已落盘父 Journal，但本函数
				// 的投影只在再同步时吸收外部事实，仍把该子记作已委派未完成。
				// 先再同步投影再判断：该子已收束就回到安全点交付其结果，只有
				// 仍未收束的子才按「无存活 runner」失败关闭。
				absorbed, err := loop.absorbSettledAsyncChild(ctx, projection, childID)
				if err != nil {
					return false, err
				}
				if !absorbed {
					return false, fmt.Errorf("async child run %s has no live runner; finish it explicitly (resume the child run, or resume %s --abort-run) before the parent can continue", childID, childID)
				}
				return true, nil
			}
			if waitOn == nil {
				waitOn = signal
			}
		}
		// steering 只做到达探测，值仍留在收件箱由安全点统一消费与持久化。
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-steeringTicker.C:
			if len(loop.steeringInbox) > 0 {
				return true, nil
			}
		case <-waitOn:
			if err := loop.resyncProjection(ctx, projection); err != nil {
				return false, err
			}
		}
	}
}

// asyncAdvanceRequired 报告恢复现场是否存在必须先推进的异步子事实：非终态
// 子，或已完成但尚未交付的子。供最终响应恢复入口避免在子事实未吸收前直接
// 终态化运行。
func asyncAdvanceRequired(projection *domain.RunProjection, events []domain.Event) bool {
	delivered := make(map[string]struct{})
	for _, event := range events {
		if event.Type != domain.EventSteeringInputConsumed {
			continue
		}
		var payload struct {
			InputID string `json:"input_id"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil && strings.HasPrefix(payload.InputID, asyncChildResultInputIDPrefix) {
			delivered[payload.InputID] = struct{}{}
		}
	}
	for childID, record := range projection.Children {
		if record.State == "delegated" {
			return true
		}
		if record.State == "completed" {
			if _, done := delivered[asyncChildResultInputID(childID)]; !done {
				return true
			}
		}
	}
	return false
}
