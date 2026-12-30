package app

import (
	"context"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// FailedReferenceSkillReuseReceipt 是独立的双文档历史失败回执。
// Main 与 Reference 仅证明原 Worker 实际加载并追加的文档证据；
// Program 失败不代表技能普遍失效，也不授予任何后续操作。
type FailedReferenceSkillReuseReceipt struct {
	FailedManualSkillReuseReceipt
	Main      AcceptedHistoricalSkillFileRead `json:"main"`
	Reference AcceptedHistoricalSkillFileRead `json:"reference"`
}

// failedReferenceSkillReuseLoad 使用与验收成功双文档路径完全相同的历史重放验证，
// 不访问当前技能包，不加载任何新内容。主文档摘要沿用原失败回执格式。
func failedReferenceSkillReuseLoad(intent *workflow.ManualSkillStartIntentV1, events []domain.Event) (acceptedManualSkillLoadWitness, AcceptedHistoricalSkillFileRead, AcceptedHistoricalSkillFileRead, error) {
	main, ref, err := acceptedReferenceSkillReuseLoad(intent, events)
	if err != nil {
		return acceptedManualSkillLoadWitness{}, AcceptedHistoricalSkillFileRead{}, AcceptedHistoricalSkillFileRead{}, err
	}
	load := acceptedManualSkillLoadWitness{
		operationID: main.OperationID, succeededSeq: main.SucceededSequence, appendedSeq: main.AppendedSequence,
		succeededHash: main.SucceededEventHash, appendedHash: main.AppendedEventHash,
		packageBytes: main.File.Bytes + ref.File.Bytes,
	}
	return load, main, ref, nil
}

// ReadFailedManualReferenceSkillReuse 仅读取明确选定的原双文档任务及独立程序失败事实。
// 与单文档身份隔离；缺少任一原追加、程序失败证据或冷读一致性时拒绝。
func (service Service) ReadFailedManualReferenceSkillReuse(ctx context.Context, input TaskScope, q FailedManualSkillReuseQuery) (FailedReferenceSkillReuseReceipt, error) {
	var main, ref AcceptedHistoricalSkillFileRead
	base, err := service.readFailedManualSkillReuse(ctx, input, q, true, func(intent *workflow.ManualSkillStartIntentV1, events []domain.Event) (acceptedManualSkillLoadWitness, error) {
		var witness acceptedManualSkillLoadWitness
		var e error
		witness, main, ref, e = failedReferenceSkillReuseLoad(intent, events)
		return witness, e
	})
	if err != nil {
		return FailedReferenceSkillReuseReceipt{}, err
	}
	return FailedReferenceSkillReuseReceipt{FailedManualSkillReuseReceipt: base, Main: main, Reference: ref}, nil
}
