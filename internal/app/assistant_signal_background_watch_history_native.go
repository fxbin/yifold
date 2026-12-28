// [INPUT]: 用户明确读取当前本机后台公开信号领取历史。
// [OUTPUT]: 有界全局原三坐标索引与覆盖缺口。
// [POS]: 不推断子进程活跃、检查或结算；不读取来源正文或访问网络。
package app

import (
	"context"
	"slices"
	"sort"
	"time"
)

// 每行仅表示原后台领取已核对，含尚未进入子进程的历史领取。
type NativeSignalBackgroundWatchHistoryItem struct {
	MandateID  string    `json:"mandate_id"`
	Revision   uint64    `json:"revision"`
	WatchID    string    `json:"watch_id"`
	LaunchedAt time.Time `json:"launched_at"`
	Until      time.Time `json:"until"`
	Status     string    `json:"status"`
}

type NativeSignalBackgroundWatchHistory struct {
	Coverage string                                   `json:"coverage"`
	Items    []NativeSignalBackgroundWatchHistoryItem `json:"items"`
	Gaps     []string                                 `json:"gaps"`
}

func unavailableNativeSignalBackgroundWatchHistory() NativeSignalBackgroundWatchHistory {
	return NativeSignalBackgroundWatchHistory{Coverage: "unavailable", Items: []NativeSignalBackgroundWatchHistoryItem{}, Gaps: []string{"root_unavailable"}}
}

// ListNativeSignalBackgroundWatchHistory 是明确的只读查找入口，不自动冷读所列原号。
func (Service) ListNativeSignalBackgroundWatchHistory(ctx context.Context, state string) (NativeSignalBackgroundWatchHistory, error) {
	if ctx == nil {
		return unavailableNativeSignalBackgroundWatchHistory(), ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return unavailableNativeSignalBackgroundWatchHistory(), e
	}
	rows, coverage, gaps, e := listNativeSignalBackgroundWatchHistory(ctx, state)
	if e != nil {
		return unavailableNativeSignalBackgroundWatchHistory(), e
	}
	if e = ctx.Err(); e != nil {
		return unavailableNativeSignalBackgroundWatchHistory(), e
	}
	return projectNativeSignalBackgroundWatchHistory(rows, coverage, gaps), nil
}

func projectNativeSignalBackgroundWatchHistory(rows []nativeSignalBackgroundWatchLaunch, coverage string, gaps []string) NativeSignalBackgroundWatchHistory {
	clean, valid := nativeTodoReminderHistoryCoverage(coverage, len(rows), gaps)
	if !valid {
		return unavailableNativeSignalBackgroundWatchHistory()
	}
	out := NativeSignalBackgroundWatchHistory{Coverage: coverage, Items: []NativeSignalBackgroundWatchHistoryItem{}, Gaps: clean}
	type originalRevision struct {
		id       string
		revision uint64
	}
	seenWatch, seenOriginal := map[string]bool{}, map[originalRevision]bool{}
	for _, l := range rows {
		g := l.Grant
		original := originalRevision{id: g.MandateID, revision: g.Revision}
		if !nativeSignalBackgroundWatchLaunchValid(l) || !nativeTodoReminderHistoryTime(l.LaunchedAt) ||
			!nativeTodoReminderHistoryTime(g.Until) || seenWatch[g.WatchID] || seenOriginal[original] {
			return unavailableNativeSignalBackgroundWatchHistory()
		}
		seenWatch[g.WatchID], seenOriginal[original] = true, true
		out.Items = append(out.Items, NativeSignalBackgroundWatchHistoryItem{MandateID: g.MandateID, Revision: g.Revision, WatchID: g.WatchID,
			LaunchedAt: l.LaunchedAt.UTC(), Until: g.Until.UTC(), Status: "launch_reserved"})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if !a.LaunchedAt.Equal(b.LaunchedAt) {
			return a.LaunchedAt.After(b.LaunchedAt)
		}
		return a.WatchID < b.WatchID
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
