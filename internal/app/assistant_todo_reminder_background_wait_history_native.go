// [INPUT]: 用户明确原本机提醒委托编号。
// [OUTPUT]: 有界、已核验原后台领取索引及覆盖缺口。
// [POS]: 不读取原待办正文、启动/停止/恢复进程、推断检查或进行模型与网络调用。
package app

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

// A durable launch reservation is historical only. It includes grants which
// never entered the child, and does not prove any process or check happened.
type NativeTodoReminderBackgroundWaitHistoryItem struct {
	Revision   uint64    `json:"revision"`
	WaitID     string    `json:"wait_id"`
	LaunchedAt time.Time `json:"launched_at"`
	Until      time.Time `json:"until"`
	Status     string    `json:"status"`
}

type NativeTodoReminderBackgroundWaitHistory struct {
	MandateID string                                        `json:"mandate_id"`
	Coverage  string                                        `json:"coverage"`
	Items     []NativeTodoReminderBackgroundWaitHistoryItem `json:"items"`
	Gaps      []string                                      `json:"gaps"`
}

func unavailableNativeTodoReminderBackgroundWaitHistory(mandateID string) NativeTodoReminderBackgroundWaitHistory {
	return NativeTodoReminderBackgroundWaitHistory{MandateID: mandateID, Coverage: "unavailable", Items: []NativeTodoReminderBackgroundWaitHistoryItem{}, Gaps: []string{"root_unavailable"}}
}

// ListNativeTodoReminderBackgroundWaitHistory only enumerates the original
// mandate's immutable verified launch slots, including launch-only records.
// Current status is a separate explicit original-triple cold read.
func (Service) ListNativeTodoReminderBackgroundWaitHistory(ctx context.Context, state, mandateID string) (NativeTodoReminderBackgroundWaitHistory, error) {
	if ctx == nil || !personal.ValidMandateID(mandateID) {
		return unavailableNativeTodoReminderBackgroundWaitHistory(""), ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return unavailableNativeTodoReminderBackgroundWaitHistory(mandateID), e
	}
	rows, coverage, gaps, e := listNativeTodoReminderBackgroundWaitHistory(ctx, state, mandateID)
	if e != nil {
		return unavailableNativeTodoReminderBackgroundWaitHistory(mandateID), e
	}
	if e = ctx.Err(); e != nil {
		return unavailableNativeTodoReminderBackgroundWaitHistory(mandateID), e
	}
	return projectNativeTodoReminderBackgroundWaitHistory(mandateID, rows, coverage, gaps), nil
}

func projectNativeTodoReminderBackgroundWaitHistory(mandateID string, rows []nativeTodoReminderBackgroundLaunch, coverage string, gaps []string) NativeTodoReminderBackgroundWaitHistory {
	if !personal.ValidMandateID(mandateID) {
		return unavailableNativeTodoReminderBackgroundWaitHistory("")
	}
	clean, valid := nativeTodoReminderHistoryCoverage(coverage, len(rows), gaps)
	if !valid {
		return unavailableNativeTodoReminderBackgroundWaitHistory(mandateID)
	}
	out := NativeTodoReminderBackgroundWaitHistory{MandateID: mandateID, Coverage: coverage, Items: []NativeTodoReminderBackgroundWaitHistoryItem{}, Gaps: clean}
	seenWait := map[string]bool{}
	seenRev := map[uint64]bool{}
	for _, l := range rows {
		g := l.Grant
		if !nativeTodoReminderBackgroundLaunchValid(l) || g.MandateID != mandateID ||
			!nativeTodoReminderHistoryTime(l.LaunchedAt) || !nativeTodoReminderHistoryTime(g.Until) || seenWait[g.WaitID] || seenRev[g.Revision] {
			return unavailableNativeTodoReminderBackgroundWaitHistory(mandateID)
		}
		seenWait[g.WaitID], seenRev[g.Revision] = true, true
		out.Items = append(out.Items, NativeTodoReminderBackgroundWaitHistoryItem{Revision: g.Revision, WaitID: g.WaitID, LaunchedAt: l.LaunchedAt.UTC(), Until: g.Until.UTC(), Status: "launch_reserved"})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if !a.LaunchedAt.Equal(b.LaunchedAt) {
			return a.LaunchedAt.After(b.LaunchedAt)
		}
		return a.WaitID < b.WaitID
	})
	if len(out.Items) > nativeTodoReminderHistoryOutputLimit {
		out.Items = out.Items[:nativeTodoReminderHistoryOutputLimit]
		out.Coverage = "partial"
		if !slices.Contains(out.Gaps, "output_limit") {
			out.Gaps = append(out.Gaps, "output_limit")
		}
	}
	return out
}
