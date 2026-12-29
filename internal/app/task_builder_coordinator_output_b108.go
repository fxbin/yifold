// 原一次 Coordinator 请求的显式输出预算；零值保持原 4000 上限。
package app

import (
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const taskCoordinatorLegacyOutputCapV1 = 4000
const taskCoordinatorExplicitOutputCapV1 = 16384

func taskCoordinatorOutputOptionValidV1(requested int) bool {
	return requested == 0 || requested >= taskCoordinatorLegacyOutputCapV1 && requested <= taskCoordinatorExplicitOutputCapV1
}

// taskCoordinatorHistoricalOutputValidV1 只根据原审阅中的选择与实际冻结上限核对，
// 不读取当前配置，不把缺失选择解释为新预算。
func taskCoordinatorHistoricalOutputValidV1(requested, actual int) bool {
	if requested == 0 {
		return actual >= 1 && actual <= taskCoordinatorLegacyOutputCapV1
	}
	return taskCoordinatorOutputOptionValidV1(requested) && actual == requested
}

// taskCoordinatorOutputCapV1 供原预算审阅复用。调用者仍须校验完整配置、
// 固定输入/价格/时间预算及准入。旧缺省沿用原 min；显式新预算不许静默缩减。
func taskCoordinatorOutputCapV1(cfg config.Config, card contract.ProviderCapabilityCard, prompt, requested int) (int, error) {
	if !taskCoordinatorOutputOptionValidV1(requested) || cfg.Budget.MaxOutputTokens < 1 || prompt < 1 {
		return 0, ErrTaskConflict
	}
	output := min(cfg.Budget.MaxOutputTokens, taskCoordinatorLegacyOutputCapV1)
	if requested == 0 {
		if card.MaxOutputTokens > 0 {
			output = min(output, card.MaxOutputTokens)
		}
	} else {
		output = requested
		// 扩大一次请求输出上限必须能对照已声明的能力边界；还须为完整
		// 原提示预算保留上下文空间（减法避免和的整数溢出）。
		if output > cfg.Budget.MaxOutputTokens || card.MaxOutputTokens <= 0 ||
			output > card.MaxOutputTokens || card.ContextWindowTokens <= 0 ||
			output > card.ContextWindowTokens || prompt > card.ContextWindowTokens-output {
			return 0, ErrTaskConflict
		}
	}
	if g := cfg.Provider.Generation; g != nil {
		if g.ToolChoice != "" && g.ToolChoice != "none" && g.ToolChoice != "auto" {
			return 0, ErrTaskConflict
		}
		if g.MaxOutputTokens != nil {
			if requested != 0 && output > *g.MaxOutputTokens {
				return 0, ErrTaskConflict
			}
			output = min(output, *g.MaxOutputTokens)
		}
	}
	if output < 1 || card.ValidateBudget(prompt, output) != nil {
		return 0, ErrTaskConflict
	}
	return output, nil
}
