package app

import (
	"fmt"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// 声明的模型输出上限是单次请求边界；Loop 按累计预算扣减已结算用量。
// 仅已有明确、已知且有效的生成上限才允许累计预算超过模型单次上限。
// 未显式指定生成上限或能力未声明时保留既有能力卡对照语义。
func validateBootProviderBudgetB163(card contract.ProviderCapabilityCard, cfg config.Config) error {
	output := cfg.Budget.MaxOutputTokens
	if generation := cfg.Provider.Generation; generation != nil && generation.MaxOutputTokens != nil {
		cap := *generation.MaxOutputTokens
		// programmatic Config 也须保持和配置加载阶段相同的声明边界。
		if cap <= 0 {
			return fmt.Errorf("provider.generation.max_output_tokens %d must be a positive integer", cap)
		}
		if card.MaxOutputTokens > 0 {
			if cap > card.MaxOutputTokens {
				return fmt.Errorf("provider.generation.max_output_tokens %d exceeds declared provider capability limit %d", cap, card.MaxOutputTokens)
			}
			output = min(output, cap)
		}
	}
	return card.ValidateBudget(cfg.Context.MaxPromptTokens, output)
}
