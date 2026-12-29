package agent

import (
	"errors"
	"fmt"
	"slices"

	"github.com/fxbin/yifold/internal/ports"
)

// readOnlyBudgetCue 在实际请求的宿主系统消息副本上追加动态额度，不改基础历史。
// 这是建议而不是策略，原工具目录、逐次准入和持久预算不变。
func (loop *Loop) readOnlyBudgetCue(messages []ports.Message, usedTurns int, usedRequests uint64) ([]ports.Message, error) {
	if !loop.ExplicitReadOnlyBudgetCue {
		return messages, nil
	}
	if len(messages) == 0 || messages[0].Role != "system" || usedTurns < 0 || usedTurns >= loop.MaxTurns ||
		loop.MaxToolCalls <= 0 || !loop.startedOperationsKnown || loop.startedOperations < 0 {
		return nil, errors.New("invalid read-only budget cue state")
	}
	turns := loop.MaxTurns - usedTurns
	requests := uint64(turns)
	if limit := loop.WorkflowModelRequestAllowance; limit != nil {
		if usedRequests >= *limit {
			return nil, errors.New("no remaining model request for read-only budget cue")
		}
		requests = min(requests, *limit-usedRequests)
	}
	starts := max(0, loop.MaxToolCalls-loop.startedOperations)
	cue := fmt.Sprintf("\n[Host read-only budget] remaining model turns=%d; remaining model requests=%d; remaining tool starts=%d. Model turns and requests include this request. Tool starts count attempted executions, including failed ones. Reserve the final request for your answer, not tools. Use directly named paths first; avoid speculative or repeated reads. Never exceed the remaining tool starts in a batch. If this is your last model request or no tool starts remain, request no tools. Report observed evidence and state any gaps; do not guess. This is guidance only, not additional permission.", turns, requests, starts)
	out := slices.Clone(messages)
	out[0].Content += cue
	return out, nil
}
