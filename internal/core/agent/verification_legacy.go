// [INPUT]: 已通过回放的脚本化运行 Journal。
// [OUTPUT]: 阻止旧版本对账关闭轮次后遗留的未结算验证重新派发。
// [POS]: 仅识别历史事实，不修补、不执行、不改写日志。

package agent

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fxbin/yifold/internal/domain"
)

// ErrLegacyVerificationUnfinished 表示旧版本已记下对账并关闭轮次，却没有结算原验证。
var ErrLegacyVerificationUnfinished = errors.New("legacy verification was reconciled and closed without a terminal verification record; inspect the original run and explicitly abort if needed; no command was replayed")

type legacyVerification struct {
	turn       domain.TurnID
	id         string
	reconciled bool
	closed     bool
	finished   bool
}

type legacyVerificationOperation struct {
	verification *legacyVerification
	started      bool
}

// rejectLegacyClosedVerification 只认旧固定验证对账的确切遗留形状。后续新轮次
// 的验证不能结算此历史；原轮次合法补到 finished 时仍按既有恢复规则处理。
func rejectLegacyClosedVerification(events []domain.Event) error {
	byTurn := make(map[domain.TurnID][]*legacyVerification)
	operations := make(map[domain.OperationID]*legacyVerificationOperation)
	var history []*legacyVerification
	for _, event := range events {
		if event.TurnID == nil {
			continue
		}
		turn := *event.TurnID
		records := byTurn[turn]
		var current *legacyVerification
		if len(records) > 0 {
			current = records[len(records)-1]
		}
		switch event.Type {
		case domain.EventVerificationStarted:
			var payload struct {
				ID string `json:"verification_id"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode verification start for legacy recovery: %w", err)
			}
			record := &legacyVerification{turn: turn, id: payload.ID}
			byTurn[turn] = append(records, record)
			history = append(history, record)
		case domain.EventVerificationCommandProposed:
			if current == nil || current.finished || event.OperationID == nil {
				continue
			}
			var payload struct {
				ID string `json:"verification_id"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode verification proposal for legacy recovery: %w", err)
			}
			if current.id != "" && current.id != payload.ID {
				continue
			}
			operations[*event.OperationID] = &legacyVerificationOperation{verification: current}
		case domain.EventOperationStarted:
			if event.OperationID != nil {
				if record := operations[*event.OperationID]; record != nil && record.verification.turn == turn {
					record.started = true
				}
			}
		case domain.EventOperationReconciled:
			if event.OperationID == nil {
				continue
			}
			record := operations[*event.OperationID]
			if record == nil || record.verification.turn != turn || !record.started {
				continue
			}
			var payload struct {
				Verdict string `json:"verdict"`
			}
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode verification reconciliation for legacy recovery: %w", err)
			}
			switch payload.Verdict {
			case "applied_success", "applied_failure", "not_applied":
				record.verification.reconciled = true
			}
		case domain.EventTurnClosed:
			var payload domain.TurnClosedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode closed turn for legacy recovery: %w", err)
			}
			if payload.Outcome != "continue" {
				continue
			}
			// 原对账已严格绑定实际固定命令。该轮关闭即无法安全续原验证，
			// 不因关闭事件的可选 operation_id 缺失或异常而许可重派。
			for _, record := range records {
				if record.reconciled && !record.finished {
					record.closed = true
				}
			}
		case domain.EventVerificationFinished:
			var payload domain.VerificationFinishedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return fmt.Errorf("decode verification finish for legacy recovery: %w", err)
			}
			// 缺旧 verification_id 时与原回放规则一致，结算同轮最近一次验证。
			for i := len(records) - 1; i >= 0; i-- {
				record := records[i]
				if payload.VerificationID == "" || record.id == "" || record.id == payload.VerificationID {
					record.finished = true
					break
				}
			}
		}
	}
	for _, record := range history {
		if record.closed && !record.finished {
			return ErrLegacyVerificationUnfinished
		}
	}
	return nil
}
