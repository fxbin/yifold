package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func backgroundWaitTestPreview(t *testing.T, s Service, state string, armed NativeTodoReminderView, clock func() time.Time) (NativeTodoReminderBackgroundWaitPreview, NativeTodoReminderBackgroundWaitStartRequest) {
	t.Helper()
	p, e := s.previewNativeTodoReminderBackgroundWait(t.Context(), state, NativeTodoReminderWaitRequest{MandateID: armed.MandateID, Revision: armed.Revision, DurationMinutes: 1}, clock)
	if e != nil || p.Mode != "background" || p.Status != "reviewable" || p.CreatedAt == nil || p.ValidUntil == nil || p.Until == nil || p.DueAt == nil || p.MandateUntil == nil || p.RecordID != armed.RecordID || p.ReminderID != armed.ReminderID || !p.DueAt.Equal(*armed.DueAt) {
		t.Fatal(p, e)
	}
	return p, NativeTodoReminderBackgroundWaitStartRequest{NativeTodoReminderWaitRequest: p.NativeTodoReminderWaitRequest, WaitID: p.WaitID, ReviewDigest: p.ReviewDigest, Mode: p.Mode, CreatedAt: *p.CreatedAt, Until: *p.Until, ValidUntil: *p.ValidUntil, AllowBackgroundLocalReminder: true}
}
func backgroundWaitTestRead(t *testing.T, s Service, state string, p NativeTodoReminderBackgroundWaitPreview, status string) NativeTodoReminderBackgroundWaitView {
	t.Helper()
	v, e := s.ReadNativeTodoReminderBackgroundWaitStatus(t.Context(), state, NativeTodoReminderBackgroundWaitStatusRequest{MandateID: p.MandateID, Revision: p.Revision, WaitID: p.WaitID})
	if e != nil || v.Status != status || v.MandateID != p.MandateID || v.Revision != p.Revision || v.WaitID != p.WaitID {
		t.Fatal(v, e, status)
	}
	if status != "not_found" && status != "unconfirmed" {
		if v.Mode != "background" || v.ReviewDigest != p.ReviewDigest || v.RecordID != p.RecordID || v.ReminderID != p.ReminderID || v.DueAt == nil || !v.DueAt.Equal(*p.DueAt) || v.Until == nil || !v.Until.Equal(*p.Until) || v.LaunchedAt == nil {
			t.Fatal(v)
		}
	} else if v.Mode != "" || v.ReviewDigest != "" || v.LaunchedAt != nil || v.StartedAt != nil || v.Result != nil || v.CheckAttempted != nil {
		t.Fatal("未知/不存在输出未经核实字段", v)
	}
	return v
}

func TestNativeTodoReminderBackgroundWaitExactProofAndOneCheck(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("physical detached scope unavailable")
	}
	s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	clock := func() time.Time { return now }
	before := followupStateSnapshot(t, state)
	p, c := backgroundWaitTestPreview(t, s, state, armed, clock)
	front := nativeTodoReminderWaitTestPreview(t, s, state, armed, clock)
	plan, e := prepareNativeTodoReminderWait(ctx, state, p.NativeTodoReminderWaitRequest, p.WaitID, *p.CreatedAt, now)
	if e != nil || plan.grant.ReviewDigest == p.ReviewDigest {
		t.Fatal("后台摘要与前台相同", e)
	}
	raw, e := json.Marshal(p)
	if e != nil || strings.Contains(string(raw), plan.grant.ReviewDigest) {
		t.Fatal("返回前台内部核对摘要")
	}
	backgroundWaitTestRead(t, s, state, p, "not_found")
	for _, edit := range []func(*NativeTodoReminderBackgroundWaitStartRequest){
		func(q *NativeTodoReminderBackgroundWaitStartRequest) { q.Mode = "foreground" },
		func(q *NativeTodoReminderBackgroundWaitStartRequest) { q.AllowBackgroundLocalReminder = false },
		func(q *NativeTodoReminderBackgroundWaitStartRequest) { q.ReviewDigest = plan.grant.ReviewDigest },
		func(q *NativeTodoReminderBackgroundWaitStartRequest) { q.WaitID = domain.NewID("wait") },
		func(q *NativeTodoReminderBackgroundWaitStartRequest) { q.Until = q.Until.Add(time.Nanosecond) },
	} {
		bad := c
		edit(&bad)
		if _, e := s.claimNativeTodoReminderBackgroundWait(ctx, state, bad, clock); e == nil {
			t.Fatal("未经明确后台核对的许可被领取")
		}
	}
	frontWrong := NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: p.NativeTodoReminderWaitRequest, WaitID: p.WaitID, CreatedAt: *p.CreatedAt, Until: *p.Until, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalReminder: true}
	rejectWait := func(context.Context, time.Duration) error { t.Fatal("拒绝分支实际开始等待"); return nil }
	if _, e = s.startNativeTodoReminderWait(ctx, state, frontWrong, clock, rejectWait); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("后台摘要可升级为前台或错误确认写入", e)
	}
	nativeCalendarAssertKeys(t, p, "mandate_id", "revision", "duration_minutes", "status", "wait_id", "record_id", "reminder_id", "review_digest", "due_at", "mandate_until", "created_at", "until", "valid_until", "mode")
	launch, e := s.claimNativeTodoReminderBackgroundWait(ctx, state, c, clock)
	if e != nil || launch.Mode != "background" || launch.ReviewDigest != p.ReviewDigest || !reflect.DeepEqual(launch.Grant, plan.grant) {
		t.Fatal(e)
	}
	v := backgroundWaitTestRead(t, s, state, p, "launch_reserved")
	if v.StartedAt != nil || v.Result != nil || v.CheckAttempted != nil || v.EndedAt != nil {
		t.Fatal("领取被误报为现场或已检查", v)
	}
	frozen := followupStateSnapshot(t, state)
	if _, e = s.claimNativeTodoReminderBackgroundWait(ctx, state, c, clock); e == nil {
		t.Fatal("同号再次领取")
	}
	if _, e = s.previewNativeTodoReminderBackgroundWait(ctx, state, p.NativeTodoReminderWaitRequest, clock); e == nil {
		t.Fatal("同修订新后台许可被预览")
	}
	if _, e = s.previewNativeTodoReminderWait(ctx, state, p.NativeTodoReminderWaitRequest, clock); e == nil {
		t.Fatal("领取后新前台许可被预览")
	}
	if _, e = s.startNativeTodoReminderWait(ctx, state, nativeTodoReminderWaitTestStart(front), clock, rejectWait); e == nil {
		t.Fatal("先前的前台许可仍被领取")
	}
	if _, e = s.serveNativeTodoReminderBackgroundWait(ctx, state, p.MandateID, p.Revision, p.WaitID, plan.grant.ReviewDigest, launch.LaunchDigest, clock, rejectWait); e == nil {
		t.Fatal("错误外摘要领子进程")
	}
	if !reflect.DeepEqual(frozen, followupStateSnapshot(t, state)) {
		t.Fatal("领取后的拒绝路径写入")
	}
	mismatch, e := s.ReadNativeTodoReminderBackgroundWaitStatus(ctx, state, NativeTodoReminderBackgroundWaitStatusRequest{MandateID: p.MandateID, Revision: p.Revision, WaitID: domain.NewID("wait")})
	if e != nil || mismatch.Status != "unconfirmed" || mismatch.RecordID != "" || mismatch.ReviewDigest != "" {
		t.Fatal(mismatch, e)
	}
	todo := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
	todoBefore, e := todo.All()
	if e != nil {
		t.Fatal(e)
	}
	reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
	calls := 0
	sleep := func(_ context.Context, d time.Duration) error {
		calls++
		v := backgroundWaitTestRead(t, s, state, p, "wait_claimed")
		oldCold, oldErr := s.ReadNativeTodoReminderWaitStatus(ctx, state, p.WaitID)
		if oldErr != nil || oldCold != nativeTodoReminderWaitUnknown(p.WaitID) {
			t.Fatal("旧前台冷读泄露后台内部摘要/状态", oldCold, oldErr)
		}
		if v.StartedAt == nil || v.Result != nil || v.CheckAttempted != nil || v.EndedAt != nil {
			t.Fatal(v)
		}
		raw, e := json.Marshal(v)
		if e != nil || strings.Contains(string(raw), plan.grant.ReviewDigest) {
			t.Fatal("冷读公开内部摘要")
		}
		if rows, e := reminders.All(); e != nil || len(rows) != 0 {
			t.Fatal("未严格逾期便出现提醒", rows, e)
		}
		switch calls {
		case 1:
			now = due
		case 2:
			if d != time.Nanosecond {
				t.Fatal(d)
			}
			now = due.Add(time.Nanosecond)
		default:
			t.Fatal("多次等待")
		}
		return nil
	}
	result, e := s.serveNativeTodoReminderBackgroundWait(ctx, state, p.MandateID, p.Revision, p.WaitID, p.ReviewDigest, launch.LaunchDigest, clock, sleep)
	if e != nil || result.Status != "ended" || result.Reason != "created" || calls != 2 {
		t.Fatal(result, e, calls)
	}
	v = backgroundWaitTestRead(t, s, state, p, "ended")
	oldCold, oldErr := s.ReadNativeTodoReminderWaitStatus(ctx, state, p.WaitID)
	if oldErr != nil || oldCold != nativeTodoReminderWaitUnknown(p.WaitID) {
		t.Fatal("旧前台冷读误作后台结果", oldCold, oldErr)
	}
	if v.EndedAt == nil || v.CheckAttempted == nil || !*v.CheckAttempted || v.Result == nil || v.Result.State != "created" || v.Result.ReminderID != armed.ReminderID || v.Result.Revision != armed.Revision+2 || v.Result.ReminderCreatedAt == nil || !v.Result.ReminderCreatedAt.Equal(due.Add(time.Nanosecond)) {
		t.Fatal(v)
	}
	if rows, e := reminders.All(); e != nil || len(rows) != 1 || rows[0].ID != armed.ReminderID {
		t.Fatal(rows, e)
	}
	if after, e := todo.All(); e != nil || !reflect.DeepEqual(after, todoBefore) {
		t.Fatal("后台改变原待办", e)
	}
	finished := followupStateSnapshot(t, state)
	if _, e = s.serveNativeTodoReminderBackgroundWait(ctx, state, p.MandateID, p.Revision, p.WaitID, p.ReviewDigest, launch.LaunchDigest, clock, rejectWait); e == nil || !reflect.DeepEqual(finished, followupStateSnapshot(t, state)) {
		t.Fatal("子进程重放或冷读改变原资料", e)
	}
}

func TestNativeTodoReminderBackgroundWaitConsumedWithoutInnerAndManualCheck(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("physical detached scope unavailable")
	}
	s, state, armed, due := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	clock := func() time.Time { return now }
	p, c := backgroundWaitTestPreview(t, s, state, armed, clock)
	launch, e := s.claimNativeTodoReminderBackgroundWait(ctx, state, c, clock)
	if e != nil {
		t.Fatal(e)
	}
	// 模拟领取后未进入 B30 循环，不冒充 OS 进程中断。
	h, e := consumeNativeTodoReminderBackgroundLaunch(ctx, state, p.MandateID, p.Revision, p.WaitID, p.ReviewDigest, launch.LaunchDigest, clock)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	v := backgroundWaitTestRead(t, s, state, p, "child_claimed")
	if v.StartedAt != nil || v.EndedAt != nil || v.CheckAttempted != nil || v.Result != nil {
		t.Fatal(v)
	}
	frozen := followupStateSnapshot(t, state)
	if _, e = s.serveNativeTodoReminderBackgroundWait(ctx, state, p.MandateID, p.Revision, p.WaitID, p.ReviewDigest, launch.LaunchDigest, clock, func(context.Context, time.Duration) error { t.Fatal("重复执行"); return nil }); e == nil || !reflect.DeepEqual(frozen, followupStateSnapshot(t, state)) {
		t.Fatal("已领取的子进程可重派", e)
	}
	// 旧用户明确一次检查仍独立；后台领取不获得或撤销该原授权。
	now = due.Add(time.Nanosecond)
	manual, e := s.checkNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: p.MandateID, Revision: p.Revision, AllowLocalReminder: true}, clock)
	if e != nil || manual.State != "created" || manual.ReminderID != armed.ReminderID {
		t.Fatal(manual, e)
	}
	v = backgroundWaitTestRead(t, s, state, p, "child_claimed")
	if v.CheckAttempted != nil || v.Result != nil {
		t.Fatal("其他原检查被误作后台自己的结果", v)
	}
}

func TestNativeTodoReminderBackgroundWaitOriginalControlStops(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("physical detached scope unavailable")
	}
	s, state, armed, _ := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	clock := func() time.Time { return now }
	p, c := backgroundWaitTestPreview(t, s, state, armed, clock)
	launch, e := s.claimNativeTodoReminderBackgroundWait(ctx, state, c, clock)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	result, e := s.serveNativeTodoReminderBackgroundWait(ctx, state, p.MandateID, p.Revision, p.WaitID, p.ReviewDigest, launch.LaunchDigest, clock, func(context.Context, time.Duration) error {
		calls++
		if calls != 1 {
			t.Fatal("未停止")
		}
		now = now.Add(time.Nanosecond)
		v, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{MandateID: armed.MandateID, Revision: armed.Revision, Action: "pause"}, clock)
		if e != nil || v.State != "paused" {
			t.Fatal(v, e)
		}
		return nil
	})
	if e != nil || result.Status != "ended" || result.Reason != "mandate_changed" || calls != 1 {
		t.Fatal(result, e)
	}
	v := backgroundWaitTestRead(t, s, state, p, "ended")
	if v.CheckAttempted == nil || *v.CheckAttempted || v.Result != nil || v.Reason != "mandate_changed" {
		t.Fatal(v)
	}
	if rows, e := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder).All(); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
}

func TestNativeTodoReminderBackgroundWaitKeepsEarlierForegroundCold(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("physical detached scope unavailable")
	}
	s, state, armed, _ := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	clock := func() time.Time { return now }
	front := nativeTodoReminderWaitTestPreview(t, s, state, armed, clock)
	active, cancel := context.WithCancel(ctx)
	defer cancel()
	stopped, e := s.startNativeTodoReminderWait(active, state, nativeTodoReminderWaitTestStart(front), clock, func(context.Context, time.Duration) error { cancel(); return context.Canceled })
	if e != nil || stopped.Status != "ended" || stopped.Reason != "stopped" || stopped.CheckAttempted == nil || *stopped.CheckAttempted {
		t.Fatal(stopped, e)
	}
	before, e := s.ReadNativeTodoReminderWaitStatus(ctx, state, front.WaitID)
	if e != nil || !reflect.DeepEqual(stopped, before) {
		t.Fatal(before, e)
	}
	p, c := backgroundWaitTestPreview(t, s, state, armed, clock)
	if front.WaitID == p.WaitID {
		t.Fatal("同一等待编号")
	}
	if _, e = s.claimNativeTodoReminderBackgroundWait(ctx, state, c, clock); e != nil {
		t.Fatal(e)
	}
	after, e := s.ReadNativeTodoReminderWaitStatus(ctx, state, front.WaitID)
	if e != nil || !reflect.DeepEqual(stopped, after) {
		t.Fatal("不同旧前台记录被覆盖或隐藏", after, e)
	}
	rows, e := s.ListNativeTodoReminderWaitHistory(ctx, state, armed.MandateID)
	if e != nil || len(rows.Items) != 1 || rows.Items[0].WaitID != front.WaitID || rows.Items[0].Status != "claimed" {
		t.Fatal(rows, e)
	}
	wire, e := json.Marshal(rows)
	if e != nil || strings.Contains(string(wire), front.ReviewDigest) || strings.Contains(string(wire), p.ReviewDigest) {
		t.Fatal("历史索引泄漏核对摘要")
	}
}
