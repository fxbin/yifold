package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
)

// TaskStageModelBudgetsV1 为普通审阅任务的 Worker 与独立审查分别冻结逻辑请求上限，不可互借。
// 它不是 Token 预算、成本预算或执行授权。缺省时仍沿用原共享请求限额。
type TaskStageModelBudgetsV1 struct {
	Worker uint64 `json:"worker"`
	Review uint64 `json:"review"`
}

// TotalModelRequests 限于 JSON 可精确表示的安全整数，拒绝零值和溢出。
func (b TaskStageModelBudgetsV1) TotalModelRequests() (uint64, error) {
	const max = uint64(1<<53 - 1)
	if b.Worker == 0 || b.Review == 0 || b.Worker > max || b.Review > max-b.Worker {
		return 0, errors.New("stage model budgets require two positive non-overflowing request limits")
	}
	return b.Worker + b.Review, nil
}

// StageModelRequestLimitV1 从已经冻结的定义读取当前阶段请求上限。
// partitioned=false 仍使用旧的共享请求扣减；固定 Program/Accept 没有模型请求配额。
func (d Definition) StageModelRequestLimitV1(stepID string) (limit uint64, partitioned bool, err error) {
	if d.StageModelBudgets == nil {
		return d.MaxModelRequests, false, nil
	}
	if err = d.Validate(); err != nil {
		return 0, true, err
	}
	switch stepID {
	case "worker":
		return d.StageModelBudgets.Worker, true, nil
	case "review":
		return d.StageModelBudgets.Review, true, nil
	case "program", "accept":
		return 0, true, nil
	default:
		return 0, true, errors.New("unknown reviewed stage for model budget")
	}
}

// ValidateStageModelBudgetArtifactV1 binds an explicit partition to the exact
// native redacted definition body. The caller independently checks definition
// identity and semantic validation. Historical absence stays compatible;
// explicit null, alias, duplicate or noncanonical members cannot downgrade it.
func ValidateStageModelBudgetArtifactV1(raw []byte, typed Definition) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return errors.New("damaged definition member framing")
	}
	present := false
	for name := range fields {
		if strings.EqualFold(name, "stage_model_budgets") {
			present = true
		}
	}
	if !present && typed.StageModelBudgets == nil {
		return nil
	}
	encoded, err := json.Marshal(typed)
	if !present || typed.StageModelBudgets == nil || err != nil || !bytes.Equal(contract.RedactJSON(encoded), raw) {
		return errors.New("noncanonical stage model budgets definition artifact")
	}
	return nil
}
