// [INPUT]: 原生桌面用户明确要求核对本机后台公开信号领取索引。
// [OUTPUT]: 仅已核对的原三坐标、有界时间及覆盖缺口。
// [POS]: 不读取公开网页、不查询进程、不恢复或重新启动。
package desktop

import (
	"context"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeSignalBackgroundHistoryOK(v app.NativeSignalBackgroundWatchHistory) bool {
	if v.Items == nil || v.Gaps == nil || len(v.Items) > 24 {
		return false
	}
	gaps := map[string]bool{}
	for _, g := range v.Gaps {
		switch g {
		case "root_unavailable", "root_limit", "candidate_limit", "candidate_unverified", "changed", "output_limit":
		default:
			return false
		}
		if gaps[g] {
			return false
		}
		gaps[g] = true
	}
	switch v.Coverage {
	case "complete":
		if len(v.Gaps) != 0 {
			return false
		}
	case "partial":
		if len(v.Gaps) == 0 {
			return false
		}
	case "unavailable":
		if len(v.Items) != 0 || len(v.Gaps) == 0 {
			return false
		}
	default:
		return false
	}
	type slot struct {
		mandate  string
		revision uint64
	}
	seenWatch := map[string]bool{}
	seenSlot := map[slot]bool{}
	for i, row := range v.Items {
		key := slot{row.MandateID, row.Revision}
		if row.Status != "launch_reserved" || !nativeSignalBackgroundStatusOK(app.NativeSignalBackgroundWatchStatusRequest{MandateID: row.MandateID, Revision: row.Revision, WatchID: row.WatchID}) ||
			row.LaunchedAt.IsZero() || row.Until.IsZero() || row.LaunchedAt.Location() != time.UTC || row.Until.Location() != time.UTC ||
			row.LaunchedAt.Year() < 1 || row.LaunchedAt.Year() > 9999 || row.Until.Year() < 1 || row.Until.Year() > 9999 ||
			!row.LaunchedAt.Before(row.Until) || row.Until.After(row.LaunchedAt.Add(24*time.Hour)) || seenWatch[row.WatchID] || seenSlot[key] {
			return false
		}
		if i > 0 {
			prior := v.Items[i-1]
			if prior.LaunchedAt.Before(row.LaunchedAt) || prior.LaunchedAt.Equal(row.LaunchedAt) && prior.WatchID >= row.WatchID {
				return false
			}
		}
		seenWatch[row.WatchID], seenSlot[key] = true, true
	}
	return true
}

// ListSignalBackgroundWatchHistoryNative 只读取耐久领取索引；用户另按原三坐标冷读。
func (service *Service) ListSignalBackgroundWatchHistoryNative(ctx context.Context) (app.NativeSignalBackgroundWatchHistory, error) {
	var empty app.NativeSignalBackgroundWatchHistory
	if !service.NativeSignalBackgroundWatchAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可核对后台公开信号领取索引")
	}
	v, e := service.api.service.ListNativeSignalBackgroundWatchHistory(ctx, "")
	if e != nil || ctx.Err() != nil || !nativeSignalBackgroundHistoryOK(v) {
		return empty, errInvalid("原后台公开信号领取索引暂无法核对；不要据此判断没有原记录")
	}
	return v, nil
}
