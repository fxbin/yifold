// [INPUT]: 原生探索已冻结的两阶段上限及原 Journal / wire 证据。
// [OUTPUT]: 仅实际已核验的每轮用量、当地记录耗时与完整双阶段总量。
// [POS]: 只读派生，无新账本、无当前费率回推、无正文或运行身份投影。

package app

import (
	"context"
	"time"
)

// DiscoveryNativeStageResources separates reviewed caps from observed usage.
// An unknown stage has no token counts or duration; even if a failed
// business parse followed a completed model response, only the independently
// verified actual usage is credited, not success of the business stage.
type DiscoveryNativeStageResources struct {
	RoleID             string `json:"role_id"`
	Ordinal            int    `json:"ordinal"`
	InputTokenCap      int    `json:"input_token_cap"`
	OutputTokenCap     int    `json:"output_token_cap"`
	UsageStatus        string `json:"usage_status"`
	ActualInputTokens  *int   `json:"actual_input_tokens,omitempty"`
	ActualOutputTokens *int   `json:"actual_output_tokens,omitempty"`
	ActualTotalTokens  *int   `json:"actual_total_tokens,omitempty"`
	RequestElapsedMS   *int64 `json:"request_elapsed_ms,omitempty"`
}

// DiscoveryNativeResources is not a billing statement. Historical pricing
// was not frozen in the native receipt, so costs remain explicitly unknown.
type DiscoveryNativeResources struct {
	Stages             []DiscoveryNativeStageResources `json:"stages"`
	VerifiedStageCount int                             `json:"verified_stage_count"`
	TotalInputTokens   *int                            `json:"total_input_tokens,omitempty"`
	TotalOutputTokens  *int                            `json:"total_output_tokens,omitempty"`
	TotalTokens        *int                            `json:"total_tokens,omitempty"`
	CostStatus         string                          `json:"cost_status"`
}

// Only the recorded local request-to-response time is used. A zero duration
// is a legitimate observed tick, unlike an absent/reversed/outlying clock.
func nativeDiscoveryElapsedMS(start, finish time.Time) *int64 {
	if start.IsZero() || finish.IsZero() || finish.Before(start) {
		return nil
	}
	dur := finish.Sub(start)
	if dur > 24*time.Hour {
		return nil
	}
	ms := dur.Milliseconds()
	return &ms
}

func (s Service) nativeDiscoveryResources(ctx context.Context, state string, r DiscoveryReceipt) *DiscoveryNativeResources {
	n := r.Native
	if n == nil || verifyNativeDiscoveryReceipt(r) != nil || n.Planner.Synthetic && s.NewProvider == nil || ctx.Err() != nil {
		return nil
	}
	out := &DiscoveryNativeResources{Stages: make([]DiscoveryNativeStageResources, 0, 2), CostStatus: "unknown"}
	proofs := [2]discoveryNativeStageProof{n.Planner, n.Reviewer}
	refs := [2]DiscoveryRun{r.Planner, r.Reviewer}
	for i, p := range proofs {
		current := DiscoveryNativeStageResources{RoleID: p.RoleID, Ordinal: i + 1, InputTokenCap: p.InputCap, OutputTokenCap: p.OutputCap, UsageStatus: "unknown"}
		if validNativeDiscoveryRef(refs[i], p) {
			j, err := s.readNativeDiscoveryStageProof(ctx, state, refs[i], p, s.NewProvider != nil)
			if err == nil {
				current.UsageStatus = "verified"
				current.ActualInputTokens, current.ActualOutputTokens, current.ActualTotalTokens = &j.usage.PromptTokens, &j.usage.CompletionTokens, &j.usage.TotalTokens
				current.RequestElapsedMS = nativeDiscoveryElapsedMS(j.started.OccurredAt, j.finished.OccurredAt)
				out.VerifiedStageCount++
			}
		}
		out.Stages = append(out.Stages, current)
	}
	if ctx.Err() != nil {
		return nil
	}
	if out.VerifiedStageCount == 2 {
		a, b := out.Stages[0], out.Stages[1]
		// Both independent stage usage proofs are necessarily positive and
		// within the original native side-session caps.
		in, outTokens, total := *a.ActualInputTokens+*b.ActualInputTokens, *a.ActualOutputTokens+*b.ActualOutputTokens, *a.ActualTotalTokens+*b.ActualTotalTokens
		out.TotalInputTokens, out.TotalOutputTokens, out.TotalTokens = &in, &outTokens, &total
	}
	return out
}
