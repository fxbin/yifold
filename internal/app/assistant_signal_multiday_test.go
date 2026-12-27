package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

// 多日测试使用隔离资料根，延长的是测试记录的有效期，不修改生产时钟或用户授权。
func signalMultidayFixture(t *testing.T) (PersonalScope, SignalRequest, PersonalEntry) {
	t.Helper()
	s, q, entry := signalFixture(t)
	if _, err := s.Close(q.RecordID, true); err != nil {
		t.Fatal(err)
	}
	r, err := s.Add(entry, 10*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	q.RecordID, q.Every, q.Duration, q.Checks = r.ID, 12*time.Hour, 7*24*time.Hour, 4
	return s, q, entry
}

// 四个模拟自然日与第八日到期边界：真实本地持久化、模拟时钟及公开内容，不发外部请求。
func TestSignalMultidayAcceptance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, q, original := signalMultidayFixture(t)
		ctx := t.Context()
		intent, err := s.Add(PersonalEntry{Kind: "intent", Text: "寻找适合自己的线下课程"}, 10*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		constraint, err := s.Add(PersonalEntry{Kind: "constraint", Text: "仅核对条件，不报名或付款"}, 10*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		m, err := (Service{}).TrackSignal(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		start := m.Created
		advance := func(d time.Duration) {
			t.Helper()
			target := start.Add(d)
			if wait := time.Until(target); wait > 0 {
				time.Sleep(wait)
			}
			if !time.Now().Equal(target) {
				t.Fatal("模拟时钟偏离", time.Now(), target)
			}
		}
		cmd := MandateCommand{Action: "tick", StateDir: s.StateDir, ID: m.ID, control: mandateControl(m.Mandate)}
		state := MandateCommand{Action: "status", StateDir: s.StateDir, ID: m.ID}
		run := func(c MandateCommand) (MandateView, error) {
			return (Service{}).RunMandate(ctx, c)
		}
		cold := func() MandateView {
			t.Helper()
			v, err := run(state)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		tick := func() MandateView {
			t.Helper()
			v, err := run(cmd)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		checkNoRead := func(phase string, expected MandateView, count int) {
			t.Helper()
			v := tick()
			if v.Checked || v.Excerpt != nil || v.Phase != phase || !reflect.DeepEqual(v.Mandate, expected.Mandate) || len(v.History) != count {
				t.Fatal("非到期检查改变持久状态", phase, v)
			}
			if again := cold(); !reflect.DeepEqual(again.Mandate, expected.Mandate) {
				t.Fatal("冷读持久状态不一致", again)
			}
		}
		changed := original
		changed.Text = "报名已经开放，请人工核对适用条件"
		digest, err := signalDigest(m.AgentDigest, changed)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		cmd.readSignal = func(_ context.Context, src DiscoverySource) (SourceExcerpt, error) {
			calls++
			if src.URL != q.URL || src.Match != q.Match || src.Kind != "signal" || src.Export != nil || src.MandateID != "" {
				t.Fatal("请求超出公开来源授权", src)
			}
			v := cold()
			if len(v.History) != calls || v.History[calls-1].Signal != personal.SignalPending || v.History[calls-1].Status != personal.Unknown || v.Assessment != personal.Unknown {
				t.Fatal("请求前未真实预留一次额度", v)
			}
			switch calls {
			case 1:
				return SourceExcerpt{Entry: original, Digest: m.Spec.Signal.Baseline, ObservedAt: time.Now()}, nil
			case 2, 4:
				return SourceExcerpt{Entry: changed, Digest: digest, ObservedAt: time.Now()}, nil
			case 3:
				return SourceExcerpt{}, errors.New("合成来源不可用")
			default:
				t.Fatal("超出预算或重复派发", calls)
			}
			return SourceExcerpt{}, errors.New("unreachable")
		}
		// Day 1: 内容不变，确认未触发记忆写入。
		initialRows, err := s.All()
		if err != nil {
			t.Fatal(err)
		}
		same := tick()
		if !same.Checked || same.Excerpt != nil || same.History[0].Signal != personal.SignalSame || same.Assessment != personal.Clear || calls != 1 || !same.Next.Equal(start.Add(q.Every)) {
			t.Fatal(same, calls)
		}
		checkNoRead("waiting", same, 1)
		advance(6 * time.Hour)
		pause := MandateCommand{Action: "pause", StateDir: s.StateDir, ID: m.ID, Revision: cold().Revision}
		paused, err := run(pause)
		if err != nil || paused.Phase != "paused" {
			t.Fatal(paused, err)
		}
		old := cmd
		cmd.control = mandateControl(paused.Mandate)
		// Day 2: 跳过多个检查间隔，不补跑暂停期间的任务。
		advance(36 * time.Hour)
		checkNoRead("paused", paused, 1)
		if calls != 1 {
			t.Fatal("暂停期间仍然读取")
		}
		resume := pause
		resume.Action, resume.Revision = "resume", paused.Revision
		resumed, err := run(resume)
		if err != nil || resumed.Phase != "due" {
			t.Fatal(resumed, err)
		}
		if _, err = run(old); !errors.Is(err, errMandateChanged) {
			t.Fatal("旧宿主仍具备授权", err)
		}
		cmd.control = mandateControl(resumed.Mandate)
		change := tick()
		if !change.Checked || change.Excerpt == nil || change.Excerpt.Digest != digest || change.Phase != personal.SignalReview || calls != 2 || len(change.History) != 2 || !change.History[1].At.Equal(start.Add(36*time.Hour)) || !change.Next.Equal(start.Add(48*time.Hour)) {
			t.Fatal("错过的周期被补派或变化未待审", change, calls)
		}
		rows, err := s.All()
		if err != nil || !reflect.DeepEqual(rows, initialRows) {
			t.Fatal("未获人工确认就写入了资料", err)
		}
		advance(36*time.Hour + time.Second)
		src := DiscoverySource{Kind: "signal", URL: q.URL, Match: q.Match, MandateID: m.ID, MandateRevision: change.Revision}
		newRecord, err := (Service{}).saveSourceObservation(ctx, s.StateDir, src, s.Agent, changed, digest)
		if err != nil || newRecord.ID == q.RecordID {
			t.Fatal(newRecord, err)
		}
		req := SignalReviewRequest{StateDir: s.StateDir, ID: m.ID, Revision: change.Revision, IntentID: intent.ID, ConstraintID: constraint.ID, SignalID: newRecord.ID}
		review, err := (Service{}).ReviewSignal(ctx, req)
		if err != nil || !reflect.DeepEqual(review.Intent, intent) || review.Constraint == nil || !reflect.DeepEqual(*review.Constraint, constraint) || !reflect.DeepEqual(review.Signal, newRecord) || review.Original.ID != q.RecordID || review.Original.Entry != original || review.Signal.Entry != changed || review.BaselineDigest != m.Spec.Signal.Baseline || review.Change != change.History[1] || review.Assessment != "insufficient_evidence" || review.NextCheck == "" || newRecord.Created.Before(review.Change.At) {
			t.Fatal("未确切绑定人工选择的证据", review, err)
		}
		// Day 3: 待审状态必须跨过下一次计划检查而继续冻结。
		advance(50 * time.Hour)
		checkNoRead(personal.SignalReview, change, 2)
		ack := MandateCommand{Action: "ack", StateDir: s.StateDir, ID: m.ID, Revision: change.Revision, Confirm: digest}
		bad := ack
		bad.Confirm = m.Spec.Signal.Baseline
		if _, err = run(bad); err == nil {
			t.Fatal("错误摘要被确认")
		}
		bad = ack
		bad.Revision--
		if _, err = run(bad); err == nil {
			t.Fatal("过期修订被确认")
		}
		accepted, err := run(ack)
		if err != nil || accepted.History[1].Signal != personal.SignalAccepted || len(accepted.History) != 2 || !accepted.Spec.Until.Equal(m.Spec.Until) {
			t.Fatal(accepted, err)
		}
		if _, err = run(ack); err == nil {
			t.Fatal("确认回放")
		}
		if _, err = run(cmd); !errors.Is(err, errMandateChanged) {
			t.Fatal("确认后旧宿主仍被授权", err)
		}
		cmd.control = mandateControl(accepted.Mandate)
		advance(60 * time.Hour)
		unavailable := tick()
		if !unavailable.Checked || unavailable.Excerpt != nil || len(unavailable.History) != 3 || unavailable.History[2].Signal != personal.SignalUnavailable || unavailable.History[2].Digest != digest || unavailable.Assessment != personal.Unknown || calls != 3 {
			t.Fatal("失败覆盖了已确认基准或发生重试", unavailable, calls)
		}
		checkNoRead("waiting", unavailable, 3)
		// Day 4: 已确认后的相同信号不再次提醒，次数耗尽后无派发。
		advance(84 * time.Hour)
		final := tick()
		if !final.Checked || final.Excerpt != nil || len(final.History) != 4 || final.History[3].Signal != personal.SignalSame || final.History[3].Digest != digest || final.Phase != "exhausted" || calls != 4 {
			t.Fatal(final, calls)
		}
		advance(6 * 24 * time.Hour)
		checkNoRead("exhausted", final, 4)
		advance(7 * 24 * time.Hour)
		checkNoRead("expired", final, 4)
		if calls != 4 {
			t.Fatal("超出预算", calls)
		}
		rows, err = s.All()
		if err != nil || len(rows) != len(initialRows)+1 {
			t.Fatal("未确认变化之外出现额外资料", len(rows), err)
		}
	})
}

func TestSignalMultidayRevocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, q, _ := signalMultidayFixture(t)
		ctx := t.Context()
		m, err := (Service{}).TrackSignal(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		cmd := MandateCommand{Action: "tick", ID: m.ID, StateDir: s.StateDir, control: mandateControl(m.Mandate), readSignal: func(context.Context, DiscoverySource) (SourceExcerpt, error) {
			calls++
			return SourceExcerpt{}, errors.New("合成不可用")
		}}
		v, err := (Service{}).RunMandate(ctx, cmd)
		if err != nil || !v.Checked || calls != 1 || len(v.History) != 1 {
			t.Fatal(v, err)
		}
		time.Sleep(3 * 24 * time.Hour)
		revoke := MandateCommand{Action: "revoke", ID: m.ID, StateDir: s.StateDir, Revision: v.Revision}
		revoked, err := (Service{}).RunMandate(ctx, revoke)
		if err != nil || revoked.Phase != "revoked" || len(revoked.History) >= q.Checks {
			t.Fatal(revoked, err)
		}
		if _, err = (Service{}).RunMandate(ctx, cmd); !errors.Is(err, errMandateChanged) {
			t.Fatal("撤销后旧宿主未失效", err)
		}
		cmd.control = mandateControl(revoked.Mandate)
		newHost, err := (Service{}).RunMandate(ctx, cmd)
		if err != nil || newHost.Phase != "revoked" || newHost.Checked || calls != 1 {
			t.Fatal(newHost, calls, err)
		}
		revoke.Action, revoke.Revision = "resume", revoked.Revision
		if _, err = (Service{}).RunMandate(ctx, revoke); err == nil {
			t.Fatal("已撤销委托恢复")
		}
		if got, err := (Service{}).RunMandate(ctx, MandateCommand{Action: "status", ID: m.ID, StateDir: s.StateDir}); err != nil || !reflect.DeepEqual(got.Mandate, revoked.Mandate) {
			t.Fatal(got, err)
		}
	})
}

// 模拟第三日由真实子进程退出，另一个进程冷读保留 pending；不是连续运行三天或整机重启。
func TestSignalMultidayChildExit(t *testing.T) {
	const marker = "--signal-multiday-exit"
	const interrupted = 73
	args := os.Args
	if len(args) >= 5 && args[len(args)-4] == marker {
		at, err := time.Parse(time.RFC3339Nano, args[len(args)-1])
		if err != nil {
			t.Fatal(err)
		}
		cmd := MandateCommand{Action: "tick", StateDir: args[len(args)-3], ID: args[len(args)-2], readSignal: func(context.Context, DiscoverySource) (SourceExcerpt, error) {
			os.Exit(interrupted)
			return SourceExcerpt{}, errors.New("unreachable")
		}}
		_, err = (Service{}).runMandate(t.Context(), cmd, func() time.Time { return at })
		t.Fatalf("未进入真实退出点: %v", err)
	}
	_, q, entry := signalMultidayFixture(t)
	q.Checks = 3
	m, err := (Service{}).TrackSignal(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	now := m.Created
	calls := 0
	cmd := MandateCommand{Action: "tick", StateDir: q.StateDir, ID: m.ID, control: mandateControl(m.Mandate), readSignal: func(context.Context, DiscoverySource) (SourceExcerpt, error) {
		calls++
		return SourceExcerpt{Entry: entry, Digest: m.Spec.Signal.Baseline, ObservedAt: now}, nil
	}}
	run := func(c MandateCommand) (MandateView, error) {
		return (Service{}).runMandate(t.Context(), c, func() time.Time { return now })
	}
	first, err := run(cmd)
	if err != nil || len(first.History) != 1 || calls != 1 {
		t.Fatal(first, err)
	}
	now = m.Created.Add(60 * time.Hour)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, exe, "-test.run=^TestSignalMultidayChildExit$", "--", marker, q.StateDir, m.ID, now.Format(time.RFC3339Nano))
	output, err := child.CombinedOutput()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != interrupted {
		t.Fatalf("未复现真实子进程退出: %v %s", err, output)
	}
	pending, err := run(MandateCommand{Action: "status", StateDir: q.StateDir, ID: m.ID})
	if err != nil || len(pending.History) != 2 || pending.History[0] != first.History[0] || pending.History[1].Signal != personal.SignalPending || pending.History[1].Status != personal.Unknown || pending.Assessment != personal.Unknown || !pending.History[1].At.Equal(now) || !pending.Next.Equal(now.Add(q.Every)) {
		t.Fatal("跨多个周期的预留状态不正确", pending, err)
	}
	now = pending.Next.Add(-time.Nanosecond)
	if got, e := run(cmd); e != nil || got.Checked || calls != 1 || !reflect.DeepEqual(got.Mandate, pending.Mandate) {
		t.Fatal("进程退出后补派同周期", got, e, calls)
	}
	now = pending.Next
	final, err := run(cmd)
	if err != nil || calls != 2 || len(final.History) != 3 || final.History[1] != pending.History[1] || final.Phase != "exhausted" {
		t.Fatal("下一周期或总预算错误", final, err, calls)
	}
	now = m.Spec.Until
	if got, e := run(cmd); e != nil || got.Checked || got.Phase != "expired" || calls != 2 {
		t.Fatal(got, e, calls)
	}
}
