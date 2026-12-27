package agent

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

// TestRejectLegacyClosedVerificationShapes 仅分类合成事件形状，不声称这些
// 元素经过 Journal 追加或完整 domain.Replay。实际持久化和副作用由 App/E2E 验证。
func TestRejectLegacyClosedVerificationShapes(t *testing.T) {
	oldTurn, otherTurn := domain.TurnID("old-turn"), domain.TurnID("another-turn")
	oldOp, otherOp := domain.OperationID("old-op"), domain.OperationID("other-op")
	ev := func(typ domain.EventType, turn *domain.TurnID, op *domain.OperationID, payload string) domain.Event {
		return domain.Event{Type: typ, TurnID: turn, OperationID: op, Payload: json.RawMessage(payload)}
	}
	legacy := func(verdict, outcome string, closeOp *domain.OperationID, withMetadata bool) []domain.Event {
		reconcile := `{"verdict":"` + verdict + `"}`
		if withMetadata {
			reconcile = `{"verdict":"` + verdict + `","actor":"human","note":"fixture","evidence":"fixture-proof"}`
		}
		return []domain.Event{
			ev(domain.EventVerificationStarted, &oldTurn, nil, `{"verification_id":"old-verification"}`),
			ev(domain.EventVerificationCommandProposed, &oldTurn, &oldOp,
				`{"verification_id":"old-verification","command_index":0,"arguments":{"argv":["fixture"]}}`),
			ev(domain.EventOperationStarted, &oldTurn, &oldOp,
				`{"tool_name":"exec_command","side_effect_class":"process"}`),
			ev(domain.EventOperationReconciled, &oldTurn, &oldOp, reconcile),
			ev(domain.EventToolResultAppended, &oldTurn, &oldOp,
				`{"ok":true,"code":"reconciled_applied_success"}`),
			ev(domain.EventTurnClosed, &oldTurn, closeOp, `{"outcome":"`+outcome+`"}`),
		}
	}
	base := legacy("applied_success", "continue", &oldOp, true)
	appendEvents := func(events []domain.Event, extra ...domain.Event) []domain.Event {
		return append(slices.Clone(events), extra...)
	}
	finish := func(turn *domain.TurnID, payload string) domain.Event {
		return ev(domain.EventVerificationFinished, turn, nil, payload)
	}
	resumed := ev(domain.EventRunResumed, nil, nil,
		`{"invocation":"fixture-resume","from_seq":6,"workspace_observation":"fixture-observation"}`)

	// 普通工具即使名称为 exec_command，也没有固定验证命令提议身份。
	ordinary := slices.Clone(base[1:])
	ordinary[0] = ev(domain.EventToolCallProposed, &oldTurn, &oldOp,
		`{"call_id":"ordinary-call","tool_name":"exec_command","arguments":{"argv":["fixture"]}}`)

	// 正常验证完成后关闭 final，随后是否补 RunCompleted 仍由原恢复器决定。
	finishedBeforeClose := appendEvents(base[:len(base)-1],
		finish(&oldTurn, `{"verification_id":"old-verification","ok":true}`),
		ev(domain.EventTurnClosed, &oldTurn, nil, `{"outcome":"final"}`))

	cases := []struct {
		name   string
		events []domain.Event
		block  bool
	}{
		{"原已对账且关闭但尚未恢复", base, true},
		{"已写旧恢复事件", appendEvents(base, resumed), true},
		{"旧版缺actor和evidence", legacy("applied_success", "continue", &oldOp, false), true},
		{"旧关闭事件缺operation_id", legacy("applied_success", "continue", nil, false), true},
		// 这不是确切旧版写入后缀，而是异常形状；同轮原未结算验证仍不得重派。
		{"异常关闭事件携其他operation_id", legacy("applied_success", "continue", &otherOp, true), true},
		{"对账为失败但未结算验证", legacy("applied_failure", "continue", &oldOp, true), true},
		{"对账为未生效但未结算验证", legacy("not_applied", "continue", &oldOp, true), true},
		{"后续新轮次开始不洗掉旧记录", appendEvents(base, resumed,
			ev(domain.EventTurnOpened, &otherTurn, nil, `{}`),
			ev(domain.EventVerificationStarted, &otherTurn, nil, `{"verification_id":"new-verification"}`)), true},
		{"后续新轮次验证完成不洗掉旧记录", appendEvents(base, resumed,
			ev(domain.EventTurnOpened, &otherTurn, nil, `{}`),
			ev(domain.EventVerificationStarted, &otherTurn, nil, `{"verification_id":"new-verification"}`),
			finish(&otherTurn, `{"verification_id":"new-verification","ok":true}`),
			ev(domain.EventTurnClosed, &otherTurn, nil, `{"outcome":"final"}`)), true},
		{"不同轮次即使同验证ID也不能结算旧轮次", appendEvents(base,
			finish(&otherTurn, `{"verification_id":"old-verification","ok":true}`)), true},
		{"原轮次错误验证ID仍缺原终态", appendEvents(base,
			finish(&oldTurn, `{"verification_id":"other-verification","ok":true}`)), true},
		{"原验证合法晚到的精确终态", appendEvents(base,
			finish(&oldTurn, `{"verification_id":"old-verification","ok":false}`)), false},
		{"旧验证终态可省略验证ID", appendEvents(base,
			finish(&oldTurn, `{"ok":true}`)), false},
		{"已完成验证正常关闭final", finishedBeforeClose, false},
		{"原轮次仍打开供新版本结算", base[:len(base)-1], false},
		{"普通工具对账", ordinary, false},
		{"显式abort关闭失败", legacy("abort_run", "failed", &oldOp, true), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := rejectLegacyClosedVerification(tc.events)
			if tc.block {
				if !errors.Is(err, ErrLegacyVerificationUnfinished) {
					t.Fatalf("旧遗留验证未被明确阻挡: %v", err)
				}
			} else if err != nil {
				t.Fatalf("非目标历史被误挡: %v", err)
			}
		})
	}
}
