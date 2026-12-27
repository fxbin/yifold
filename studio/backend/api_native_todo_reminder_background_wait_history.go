// [INPUT]: 原生桌面明确输入的原本机提醒委托编号。
// [OUTPUT]: 该原授权下有界持久后台领取索引及覆盖缺口。
// [POS]: 复用已有原生 Mac/Linux 能力判定和 App 只读边界，不启动或查询进程。
package desktop

import (
	"context"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeTodoReminderBackgroundHistoryOK(v app.NativeTodoReminderBackgroundWaitHistory, id string) bool {
	if v.MandateID != id || v.Items == nil || v.Gaps == nil || len(v.Items) > 24 {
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
	waits := map[string]bool{}
	revs := map[uint64]bool{}
	for i, row := range v.Items {
		if row.Status != "launch_reserved" || !nativeTodoReminderWaitID.MatchString(row.WaitID) || !nativeTodoReminderRevisionOK(id, row.Revision) || row.Revision > 1<<53-3 ||
			row.LaunchedAt.IsZero() || row.Until.IsZero() || row.LaunchedAt.Location() != time.UTC || row.Until.Location() != time.UTC || row.LaunchedAt.Year() < 1 || row.LaunchedAt.Year() > 9999 || row.Until.Year() < 1 || row.Until.Year() > 9999 || !row.LaunchedAt.Before(row.Until) ||
			row.Until.After(row.LaunchedAt.Add(24*time.Hour)) || waits[row.WaitID] || revs[row.Revision] {
			return false
		}
		if i > 0 {
			prior := v.Items[i-1]
			if prior.LaunchedAt.Before(row.LaunchedAt) || prior.LaunchedAt.Equal(row.LaunchedAt) && prior.WaitID >= row.WaitID {
				return false
			}
		}
		waits[row.WaitID], revs[row.Revision] = true, true
	}
	return true
}

// ListPersonalTodoReminderBackgroundWaitHistoryNative 仅按原授权索引
// 耐久领取；选择后仍须用户明确冷读原三字段，不表示进程正在运行。
func (service *Service) ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx context.Context, id string) (app.NativeTodoReminderBackgroundWaitHistory, error) {
	var empty app.NativeTodoReminderBackgroundWaitHistory
	if !service.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可核对本机后台提醒索引")
	}
	if !nativeSignalMandateID.MatchString(id) {
		return empty, errInvalid("原本机提醒委托编号无效")
	}
	v, e := service.api.service.ListNativeTodoReminderBackgroundWaitHistory(ctx, "", id)
	if e != nil || ctx.Err() != nil || !nativeTodoReminderBackgroundHistoryOK(v, id) {
		return empty, errInvalid("本机后台提醒领取索引暂无法核对；不要据此判断没有原记录")
	}
	return v, nil
}
