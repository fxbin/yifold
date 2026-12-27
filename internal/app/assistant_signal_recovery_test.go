package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

// 首次进程在读取回调内退出，不执行 defer 或结果保存；恢复必须使用真实落盘回执。
func TestSignalColdRecoveryRetainsBudget(t *testing.T) {
	const interrupted = 73
	args := os.Args
	if len(args) >= 4 && args[len(args)-3] == "--signal-interrupt" {
		cmd := MandateCommand{StateDir: args[len(args)-2], ID: args[len(args)-1], Action: "tick"}
		cmd.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
			os.Exit(interrupted)
			return SourceExcerpt{}, errors.New("unreachable")
		}
		_, err := (Service{}).RunMandate(t.Context(), cmd)
		t.Fatalf("未进入预期中断点: %v", err)
	}

	_, q, original := signalFixture(t)
	q.Checks = 3
	svc := Service{}
	m, err := svc.TrackSignal(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestSignalColdRecoveryRetainsBudget$", "--", "--signal-interrupt", q.StateDir, m.ID)
	output, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != interrupted {
		t.Fatalf("未复现中断: %v: %s", err, output)
	}
	v, err := svc.RunMandate(t.Context(), MandateCommand{Action: "status", StateDir: q.StateDir, ID: m.ID})
	if err != nil || v.Revision != 2 || len(v.History) != 1 || v.History[0].Signal != personal.SignalPending || v.History[0].Status != personal.Unknown || v.Assessment != personal.Unknown || !v.Next.Equal(v.History[0].At.Add(q.Every)) {
		t.Fatal("中断回执或检查预算未保留", v, err)
	}
	pending := v.History[0]
	reads := 0
	cmd := MandateCommand{Action: "tick", StateDir: q.StateDir, ID: m.ID, control: mandateControl(m.Mandate)}
	now := v.Next.Add(-time.Nanosecond)
	apply := func(c MandateCommand) (MandateView, error) {
		return (Service{}).runMandate(t.Context(), c, func() time.Time { return now })
	}
	cmd.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
		reads++
		entry := original
		entry.Text = "报名开放"
		if reads == 2 {
			entry.Text = "报名已满"
		}
		d, err := signalDigest(m.AgentDigest, entry)
		return SourceExcerpt{Entry: entry, Digest: d, ObservedAt: now}, err
	}
	if got, e := apply(cmd); e != nil || got.Checked || got.Revision != v.Revision || reads != 0 || !reflect.DeepEqual(got.History, v.History) {
		t.Fatal("重复读取了中断周期", got, e, reads)
	}
	now = v.Next
	for step := 1; step <= 2; step++ {
		changed, e := apply(cmd)
		if e != nil || reads != step || !changed.Checked || changed.Phase != personal.SignalReview || len(changed.History) != 1+step || changed.History[0] != pending {
			t.Fatal("后续独立周期的额度或记录错误", step, changed, e, reads)
		}
		ack := MandateCommand{Action: "ack", StateDir: q.StateDir, ID: m.ID, Revision: changed.Revision, Confirm: changed.History[step].Digest}
		done, e := apply(ack)
		if e != nil || done.Revision != changed.Revision+1 || done.History[step].Signal != personal.SignalAccepted || done.History[0] != pending || !done.Spec.Until.Equal(m.Spec.Until) {
			t.Fatal("确认改变了历史中断、期限或额度", step, done, e)
		}
		if _, e := apply(ack); e == nil {
			t.Fatal("重复确认", step)
		}
		now = done.Next
		if _, e := apply(cmd); !errors.Is(e, errMandateChanged) || reads != step {
			t.Fatal("旧宿主在确认后仍派发", e, reads)
		}
		cmd.control = mandateControl(done.Mandate)
	}
	for _, at := range []time.Time{now, m.Spec.Until} {
		now = at
		got, e := apply(cmd)
		if e != nil || got.Checked || len(got.History) != 3 || reads != 2 || (got.Phase != "exhausted" && got.Phase != "expired") {
			t.Fatal("超出总额度或期限", got, e, reads)
		}
	}
}

func TestSignalAcknowledgeBoundaries(t *testing.T) {
	for _, mode := range []string{"before_deadline", "at_deadline", "after_deadline", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			_, q, entry := signalFixture(t)
			q.Checks = 1
			svc := Service{}
			m, err := svc.TrackSignal(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			now := m.Created
			run := func(c MandateCommand) (MandateView, error) {
				return svc.runMandate(t.Context(), c, func() time.Time { return now })
			}
			tick := MandateCommand{Action: "tick", ID: m.ID, StateDir: q.StateDir}
			calls := 0
			tick.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
				calls++
				entry.Text = "报名开放"
				d, e := signalDigest(m.AgentDigest, entry)
				return SourceExcerpt{Entry: entry, Digest: d, ObservedAt: now}, e
			}
			pending, err := run(tick)
			if err != nil || pending.Phase != personal.SignalReview || pending.Excerpt == nil || calls != 1 {
				t.Fatal(pending, err)
			}
			ack := MandateCommand{Action: "ack", ID: m.ID, StateDir: q.StateDir, Revision: pending.Revision, Confirm: pending.Excerpt.Digest}
			switch mode {
			case "before_deadline":
				now = m.Spec.Until.Add(-time.Nanosecond)
			case "at_deadline":
				now = m.Spec.Until
			case "after_deadline":
				now = m.Spec.Until.Add(time.Nanosecond)
			case "revoked":
				revoke := ack
				revoke.Action = "revoke"
				v, e := run(revoke)
				if e != nil {
					t.Fatal(e)
				}
				ack.Revision = v.Revision
			}
			status := MandateCommand{Action: "status", StateDir: q.StateDir, ID: m.ID}
			before, err := run(status)
			if err != nil {
				t.Fatal(err)
			}
			v, err := run(ack)
			if mode == "before_deadline" {
				if err != nil || v.Phase != "exhausted" || v.Revision != pending.Revision+1 {
					t.Fatal(v, err)
				}
			} else {
				if err == nil {
					t.Fatal("无效委托仍写入确认", mode, v.Phase, v.Revision)
				}
				after, e := run(status)
				if e != nil || !reflect.DeepEqual(after.Mandate, before.Mandate) {
					t.Fatal("拒绝后委托改变", after, e)
				}
			}
			v, err = run(tick)
			if err != nil || v.Checked || len(v.History) != 1 || calls != 1 {
				t.Fatal("确认或撤销后额外派发", v, err, calls)
			}
		})
	}
}
