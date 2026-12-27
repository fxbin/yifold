package app

import (
	"context"
	"slices"
	"sort"
	"time"
)

// NativePersonalChatHistoryItem 只表明本机已核对的首轮领取证明，不代表运行或结果。
type NativePersonalChatHistoryItem struct {
	ChatID     string    `json:"chat_id"`
	Role       string    `json:"role"`
	FirstRunID string    `json:"first_run_id"`
	CreatedAt  time.Time `json:"created_at"`
	Status     string    `json:"status"`
}

// NativePersonalChatHistory 只列出本次覆盖内可核对的领取身份。正文及结算须按原号另行查询。
type NativePersonalChatHistory struct {
	Coverage string                          `json:"coverage"`
	Items    []NativePersonalChatHistoryItem `json:"items"`
	Gaps     []string                        `json:"gaps"`
}

const nativePersonalChatHistoryOutputLimit = 24

// ListNativePersonalChatHistory 不打开对话 Journal，不发送或续问模型，不创建状态。
func (s Service) ListNativePersonalChatHistory(ctx context.Context, state string) (NativePersonalChatHistory, error) {
	rows, coverage, gaps, err := listNativePersonalChatHistoryClaims(ctx, state)
	if err != nil {
		return unavailableNativePersonalChatHistory(), err
	}
	if err = ctx.Err(); err != nil {
		return unavailableNativePersonalChatHistory(), err
	}
	return projectNativePersonalChatHistory(rows, coverage, gaps, s.NewProvider != nil, time.Now().UTC()), nil
}

func unavailableNativePersonalChatHistory() NativePersonalChatHistory {
	return NativePersonalChatHistory{
		Coverage: "unavailable",
		Items:    []NativePersonalChatHistoryItem{},
		Gaps:     []string{"root_unavailable"},
	}
}

func validNativePersonalChatHistoryGap(g string) bool {
	switch g {
	case "root_unavailable", "root_limit", "candidate_limit", "candidate_unverified", "changed", "output_limit":
		return true
	default:
		return false
	}
}

func projectNativePersonalChatHistory(rows []nativePersonalChatClaim, coverage string, gaps []string, allowSynthetic bool, now time.Time) NativePersonalChatHistory {
	out := NativePersonalChatHistory{Coverage: coverage, Items: []NativePersonalChatHistoryItem{}, Gaps: []string{}}
	for _, gap := range gaps {
		if !validNativePersonalChatHistoryGap(gap) {
			return unavailableNativePersonalChatHistory()
		}
		if !slices.Contains(out.Gaps, gap) {
			out.Gaps = append(out.Gaps, gap)
		}
	}
	switch coverage {
	case "unavailable":
		if len(rows) != 0 || len(out.Gaps) == 0 {
			return unavailableNativePersonalChatHistory()
		}
		return out
	case "complete":
		if len(out.Gaps) != 0 {
			return unavailableNativePersonalChatHistory()
		}
	case "partial":
		if len(out.Gaps) == 0 {
			return unavailableNativePersonalChatHistory()
		}
	default:
		return unavailableNativePersonalChatHistory()
	}
	if len(rows) > 128 || now.IsZero() {
		return unavailableNativePersonalChatHistory()
	}
	partial := func(g string) {
		out.Coverage = "partial"
		if !slices.Contains(out.Gaps, g) {
			out.Gaps = append(out.Gaps, g)
		}
	}
	seenChat, seenRun := map[string]bool{}, map[string]bool{}
	for _, c := range rows {
		runID := string(c.RunID)
		created := c.CreatedAt.UTC()
		if !assistantSessionID.MatchString(c.ChatID) || !nativePersonalChatRunID.MatchString(runID) ||
			(c.Role != "organizer" && c.Role != "explorer") ||
			created.IsZero() || created.Year() < 1 || created.Year() > 9999 || created.After(now) ||
			!c.ValidUntil.Equal(created.Add(5*time.Minute)) ||
			seenChat[c.ChatID] || seenRun[runID] {
			return unavailableNativePersonalChatHistory()
		}
		seenChat[c.ChatID], seenRun[runID] = true, true
		if c.Synthetic && !allowSynthetic {
			partial("candidate_unverified")
			continue
		}
		out.Items = append(out.Items, NativePersonalChatHistoryItem{
			ChatID: c.ChatID, Role: c.Role, FirstRunID: runID, CreatedAt: created, Status: "claimed",
		})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ChatID < b.ChatID
	})
	if len(out.Items) > nativePersonalChatHistoryOutputLimit {
		out.Items = out.Items[:nativePersonalChatHistoryOutputLimit]
		partial("output_limit")
	}
	return out
}
