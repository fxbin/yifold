// [INPUT]: 已核原本机提醒授权索引、同一观察时刻与固定组织角色待办。
// [OUTPUT]: 有界到期定位行；无法核对的原授权或待办另标覆盖缺口。
// [POS]: 不启动等待、取得执行锁、创建提醒、结算回执或调用模型。

package app

import (
	"context"
	"os"
	"reflect"
	"slices"
	"sort"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

const (
	nativeTodoReminderAttentionLimit   = 24
	nativeTodoReminderAttentionAuthGap = "本机提醒授权暂无法完整核对"
	nativeTodoReminderAttentionTodoGap = "已到期提醒授权的原待办暂无法核对"
	nativeTodoReminderAttentionCapGap  = "到期本机提醒授权仅展示前 24 项"
)

func nativeTodoReminderAttentionGap(v *AttentionView, gap string) {
	if !slices.Contains(v.Gaps, gap) {
		v.Gaps = append(v.Gaps, gap)
	}
}

// nativeTodoReminderAttentionRecord 校验一份固定角色分区中的原记录。已知
// 关闭是静默结束定位的理由；其余不匹配不能被解释为未到期或可执行。
func nativeTodoReminderAttentionRecord(file personalFile, c nativeTodoReminderCheckpoint, now time.Time) (PersonalRecord, string) {
	if file.Agent != c.RoleDigest || file.Category != contract.CapabilityTodo {
		return PersonalRecord{}, "unknown"
	}
	r, found := nativeTodoReminderFind(file, c.RecordID)
	if !found {
		return PersonalRecord{}, "unknown"
	}
	if r.Closed != nil {
		return PersonalRecord{}, "closed"
	}
	digest, err := nativeTodoReminderRecordDigest(r)
	if err != nil || !nativeTodoOpenRecord(r) || digest != c.RecordDigest || r.At == nil || !r.At.Equal(c.DueAt) ||
		r.Created.After(c.CreatedAt) || r.Created.After(now) || !nativeSourceText(r.Text, 1024) {
		return PersonalRecord{}, "unknown"
	}
	return r, "open"
}

// attentionNativeTodoReminders 只在原授权仍处于 armed、严格超过原截止且在
// 授权期限内时核对原待办。一次分区读取，允许无关记录发生变化，选中
// 记录的完整身份不得变化。到期定位不表示当前可执行、尚未尝试或已创建。
func attentionNativeTodoReminders(ctx context.Context, state, path string, before os.FileInfo, now time.Time, reminders []nativeTodoReminderCheckpoint, v *AttentionView) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var due []nativeTodoReminderCheckpoint
	for _, c := range reminders {
		if c.State != "armed" || nativeTodoReminderPhase(c, now) != "due" {
			continue
		}
		if !nativeTodoReminderCheckpointValid(c) {
			nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
			continue
		}
		due = append(due, c)
	}
	if len(due) == 0 {
		return nil
	}
	// The initial root identity was captured before the bounded authorization
	// scan. Verify the root actually opened here, not only its path string.
	actualPath, err := assistantRoot(state)
	canonical, canonicalErr := canonicalNativePersonalRoot(path)
	if err != nil || canonicalErr != nil || actualPath != path || before == nil || !before.IsDir() {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
		return nil
	}
	root, info, err := openAssistantProbeRoot(path)
	if err != nil {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
		return nil
	}
	closed := false
	defer func() {
		if !closed {
			_ = root.Close()
		}
	}()
	current := func() bool {
		return os.SameFile(before, info) && nativePersonalRootCurrent(root, path, canonical, info)
	}
	rootDigest, err := nativeTodoReminderRootDigest(canonical)
	if err != nil || !current() {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
		return nil
	}
	seed, file, base, absent, err := nativeTodoRead(ctx, state)
	if e := ctx.Err(); e != nil {
		return e
	}
	if !current() {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
		return nil
	}
	if err != nil || absent || seed.Agent != file.Agent || file.Category != contract.CapabilityTodo {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionTodoGap)
		return nil
	}
	// Check the actual read's root and partition digest, not the base digest
	// recorded when authorization was created. Unrelated todo additions must
	// not hide an otherwise unchanged selected original.
	actualBase, err := nativePersonalBaseDigest(canonical, file, false)
	if err != nil || actualBase != base {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionTodoGap)
		return nil
	}
	type candidate struct {
		row   AttentionItem
		claim nativeTodoReminderCheckpoint
	}
	checked := make([]candidate, 0, len(due))
	seen := make(map[string]bool)
	for _, c := range due {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.RootDigest != rootDigest || c.RoleDigest != seed.Agent || seen[c.MandateID] {
			nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
			continue
		}
		seen[c.MandateID] = true
		r, recordState := nativeTodoReminderAttentionRecord(file, c, now)
		if recordState == "closed" {
			continue
		}
		if recordState != "open" {
			nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionTodoGap)
			continue
		}
		// After the todo snapshot, observe the same original checkpoint again.
		// A newly pending/paused/revoked/created checkpoint must not be promoted
		// from the earlier armed snapshot. This read acquires no execution lock.
		latest, ok, err := readNativeTodoReminder(ctx, state, c.MandateID)
		if e := ctx.Err(); e != nil {
			return e
		}
		if err != nil || !ok || !reflect.DeepEqual(latest, c) {
			nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
			continue
		}
		checked = append(checked, candidate{
			row: AttentionItem{
				ID: "native-todo-reminder-" + c.MandateID, Title: r.Text, Status: "due",
				Detail: "原授权已到核对时间 · 原截止 " + c.DueAt.Local().Format(time.RFC3339) + " · 请手动核对原编号",
			},
			claim: c,
		})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !current() {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
		return nil
	}
	// During the bounded checkpoint replay the todo partition could have
	// changed. One final pinned read of the same role and category lets us
	// verify just the selected original rows again. Unrelated append is OK;
	// this remains an observation, never an atomic execution permission.
	if len(checked) != 0 {
		last, err := readNativePersonalPinned(root, canonical, seed)
		if e := ctx.Err(); e != nil {
			return e
		}
		if !current() {
			nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
			return nil
		}
		if err != nil || last.absent {
			nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionTodoGap)
			return nil
		}
		checked = slices.DeleteFunc(checked, func(item candidate) bool {
			r, status := nativeTodoReminderAttentionRecord(last.file, item.claim, now)
			if status == "closed" {
				return true
			}
			if status != "open" || r.Text != item.row.Title {
				nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionTodoGap)
				return true
			}
			return false
		})
	}
	closed = true
	if err := root.Close(); err != nil {
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionAuthGap)
		return nil
	}
	// Earlier due dates first; tied dates use the exact original ID. No
	// permission or duplicate dispatch is derived from this order.
	sort.Slice(checked, func(i, j int) bool {
		if !checked[i].claim.DueAt.Equal(checked[j].claim.DueAt) {
			return checked[i].claim.DueAt.Before(checked[j].claim.DueAt)
		}
		return checked[i].row.ID < checked[j].row.ID
	})
	if len(checked) > nativeTodoReminderAttentionLimit {
		checked = checked[:nativeTodoReminderAttentionLimit]
		nativeTodoReminderAttentionGap(v, nativeTodoReminderAttentionCapGap)
	}
	for _, item := range checked {
		v.Mandates = append(v.Mandates, item.row)
	}
	return nil
}
