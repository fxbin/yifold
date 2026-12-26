// [INPUT]: 发布者独立核对的公开仓库全名、仓库编号和 CI 工作流编号。
// [OUTPUT]: 提供 Issue 来源与 PR 复核共享的固定身份。
// [POS]: 零值表示尚未绑定。禁止从待核验材料或运行环境推断身份。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package contract

const (
	// GitHubRepository 是发布目标，不代表已完成远程登记。
	GitHubRepository = "fxbin/yifold"
	// GitHubRepositoryID 为零时拒绝创建带外部来源的任务和访问远端。
	GitHubRepositoryID uint64 = 0
	// GitHubWorkflowID 为零时拒绝依赖固定工作流身份的观察。
	GitHubWorkflowID uint64 = 0
)
