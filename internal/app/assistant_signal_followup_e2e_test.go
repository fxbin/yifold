// [INPUT]: 隔离角色记忆、公开信号替身及用户逐项确认的本地待办。
// [OUTPUT]: 非软件场景的信号核对、事件级决定、待办预览、持久回执及防重复验证。
// [POS]: 不运行模型或访问网络；App 使用真实委托、个人资料和回执存储。
package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func followupStateSnapshot(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	files := map[string][32]byte{}
	err := filepath.WalkDir(dir, func(path string, de fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if de.IsDir() {
			files[path] = [32]byte{}
			return nil
		}
		data, err := os.ReadFile(path)
		if err == nil {
			files[path] = sha256.Sum256(data)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestSignalFollowupOfflineCourseLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		scope, track, e := signalFixture(t)
		models, sourceReads := 0, 0
		svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			models++
			return nil, errors.New("this local scenario must not call a model")
		}}
		organizerRole, err := organizer()
		if err != nil {
			t.Fatal(err)
		}
		todos := PersonalScope{StateDir: scope.StateDir, Agent: organizerRole, Category: "todo"}
		other, err := todos.Add(PersonalEntry{Text: "已有待办：归还图书"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		intent, err := scope.Add(PersonalEntry{Kind: "intent", Text: "周末找一节适合自己的体验课"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		constraint, err := scope.Add(PersonalEntry{Kind: "constraint", Text: "只花四十五分钟核实公开信息，不报名、不付费"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		m, err := svc.TrackSignal(ctx, track)
		if err != nil {
			t.Fatal(err)
		}
		e.Text = "报名已开放周末体验课，参加条件尚待核实"
		digest, err := signalDigest(m.AgentDigest, e)
		if err != nil {
			t.Fatal(err)
		}
		tick := MandateCommand{StateDir: scope.StateDir, ID: m.ID, Action: "tick", readSignal: func(_ context.Context, q DiscoverySource) (SourceExcerpt, error) {
			sourceReads++
			if q.URL != track.URL || q.Match != track.Match || q.Kind != "signal" {
				t.Fatal("观察超出原委托范围", q)
			}
			return SourceExcerpt{Entry: e, Digest: digest, ObservedAt: time.Now()}, nil
		}}
		m, err = svc.RunMandate(ctx, tick)
		if err != nil || m.Phase != personal.SignalReview || m.Excerpt == nil || m.Excerpt.Entry != e || len(m.History) != 1 || sourceReads != 1 {
			t.Fatal(m, err)
		}
		if again, err := svc.RunMandate(ctx, tick); err != nil || again.Checked || sourceReads != 1 {
			t.Fatal("待审变化期间不应重复检查", again, err)
		}
		time.Sleep(time.Second)
		signal, err := svc.saveSourceObservation(ctx, scope.StateDir, DiscoverySource{Kind: "signal", URL: track.URL, Match: track.Match, MandateID: m.ID, MandateRevision: m.Revision}, scope.Agent, e, digest)
		if err != nil || signal.ID == track.RecordID {
			t.Fatal(signal, err)
		}
		q := SignalReviewRequest{StateDir: scope.StateDir, ID: m.ID, Revision: m.Revision, IntentID: intent.ID, ConstraintID: constraint.ID, SignalID: signal.ID}
		v, err := svc.ReviewSignal(ctx, q)
		if err != nil || v.Intent.ID != intent.ID || v.Constraint == nil || v.Constraint.ID != constraint.ID || v.Signal.ID != signal.ID || v.Assessment != "insufficient_evidence" {
			t.Fatal(v, err)
		}
		until := time.Now().Add(45 * time.Minute)
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: until}
		request := SignalFollowupRequest{SignalReviewRequest: q, DecisionVersion: 1, Text: "人工核对周末体验课的公开参加条件，不报名、不付费", Due: time.Now().Add(20 * time.Minute)}
		before := followupStateSnapshot(t, scope.StateDir)
		if _, err = svc.PrepareSignalFollowup(ctx, request, ""); err == nil {
			t.Fatal("缺少明确决定也可创建待办预览")
		}
		decision, err := svc.DecideSignal(ctx, d, "")
		if err != nil || decision.Saved || decision.Version != 1 {
			t.Fatal(decision, err)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("决定预览或未授权的待办改变了状态")
		}
		decision, err = svc.DecideSignal(ctx, d, decision.Digest)
		if err != nil || !decision.Saved {
			t.Fatal(decision, err)
		}
		status, err := (Service{}).SignalDecisionStatus(ctx, q)
		if err != nil || status.State != "active" || status.Choice != "follow_up" || status.Version != 1 || !status.Until.Equal(until) {
			t.Fatal(status, err)
		}
		rows, err := todos.All()
		if err != nil || !reflect.DeepEqual(rows, []PersonalRecord{other}) || models != 0 {
			t.Fatal("记录决定不应自动执行或创建待办", err)
		}
		before = followupStateSnapshot(t, scope.StateDir)
		preview, err := svc.PrepareSignalFollowup(ctx, request, "")
		if err != nil || preview.ID == "" || preview.Digest == "" || preview.State != "preview" || preview.TodoID != "" || preview.DecisionVersion != 1 || !preview.Due.Equal(request.Due) {
			t.Fatal(preview, err)
		}
		for _, amend := range []func(*SignalFollowupRequest){
			func(x *SignalFollowupRequest) { x.DecisionVersion++ },
			func(x *SignalFollowupRequest) { x.SignalID = track.RecordID },
			func(x *SignalFollowupRequest) { x.Text = "不同的后续动作" },
			func(x *SignalFollowupRequest) { x.Due = x.Due.Add(time.Minute) },
		} {
			bad := request
			amend(&bad)
			if _, err := svc.PrepareSignalFollowup(ctx, bad, preview.Digest); err == nil {
				t.Fatal("确认可被换成不同决定、文字或截止时间", bad)
			}
		}
		if _, err = svc.PrepareSignalFollowup(ctx, request, decision.Digest); err == nil {
			t.Fatal("事件决定确认摘要不能作为待办授权")
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("待办预览或无效确认改变了状态")
		}
		created, err := svc.PrepareSignalFollowup(ctx, request, preview.Digest)
		if err != nil || created.State != "created" || created.ID != preview.ID || created.Digest != preview.Digest || created.TodoID == "" || created.DecisionVersion != 1 || !created.Due.Equal(request.Due) {
			t.Fatal(created, err)
		}
		cold, err := (Service{}).SignalFollowupStatus(ctx, scope.StateDir, created.ID)
		if err != nil || cold.State != "created" || cold.TodoID != created.TodoID || cold.ID != created.ID || cold.Digest != created.Digest || cold.DecisionVersion != 1 || !cold.Due.Equal(request.Due) || cold.Text != "" || cold.TodoStatus != "open" {
			t.Fatal(cold, err)
		}
		rows, err = todos.All()
		if err != nil || len(rows) != 2 {
			t.Fatal(rows, err)
		}
		found := map[string]PersonalRecord{}
		for _, r := range rows {
			found[r.ID] = r
		}
		if !reflect.DeepEqual(found[other.ID], other) || found[created.TodoID].Text != request.Text || found[created.TodoID].At == nil || !found[created.TodoID].At.Equal(request.Due) || found[created.TodoID].Closed != nil {
			t.Fatal("本地待办必须严格按确认内容创建，原待办不变", rows)
		}
		dir, file, err := todos.locate()
		if err != nil {
			t.Fatal(err)
		}
		unchanged := followupStateSnapshot(t, scope.StateDir)
		receiptPath := filepath.Join(dir, created.ID+".json")
		raw, err := os.ReadFile(receiptPath)
		if err != nil || strings.Contains(string(raw), request.Text) || strings.Contains(string(raw), e.Text) || strings.Contains(string(raw), intent.Text) || strings.Contains(string(raw), constraint.Text) || strings.Contains(string(raw), track.URL) {
			t.Fatal("回执不能重复保存用户正文或公开摘录", err)
		}
		delete(unchanged, filepath.Join(dir, file.name()))
		delete(unchanged, receiptPath)
		delete(before, filepath.Join(dir, file.name()))
		if !reflect.DeepEqual(before, unchanged) {
			t.Fatal("待办确认不得修改已有委托、角色记忆或决定，也不得增加其他状态")
		}
		after := followupStateSnapshot(t, scope.StateDir)
		if repeat, err := svc.PrepareSignalFollowup(ctx, request, preview.Digest); err == nil {
			t.Fatal("重放确认必须拒绝", repeat)
		}
		if !reflect.DeepEqual(after, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("重放改变了状态")
		}
		// 旧决定到期后不产生第二条待办；此前真实写入不应被无声撤销。
		time.Sleep(45 * time.Minute)
		request.Text = "再次核对该课程"
		request.Due = time.Now().Add(10 * time.Minute)
		if _, err := svc.PrepareSignalFollowup(ctx, request, ""); err == nil {
			t.Fatal("过期决定仍能新建待办候选")
		}
		if latest, err := todos.All(); err != nil || !reflect.DeepEqual(rows, latest) || sourceReads != 1 || models != 0 {
			t.Fatal("确认后仍不允许自动检查、模型派发或新增待办", err)
		}
		if latest, err := svc.RunMandate(ctx, MandateCommand{StateDir: scope.StateDir, ID: m.ID, Action: "status"}); err != nil || latest.Revision != m.Revision || len(latest.History) != 1 || latest.Phase != personal.SignalReview {
			t.Fatal("跟进不得替用户推进监测基准", latest, err)
		}
	})
}

// 用户选择延期并不授权跟进；同一用户改为 follow_up 后，仍需新的具体待办确认。
func TestSignalFollowupOfflineWithdrawnOrExpiredEvidence(t *testing.T) {
	for _, expire := range []bool{false, true} {
		name := "withdrawn"
		if expire {
			name = "expired"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				scope, q := decisionFixture(t)
				ctx := t.Context()
				svc := Service{}
				d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "defer", Until: time.Now().Add(50 * time.Minute)}
				commit := func() SignalDecisionPreview {
					t.Helper()
					p, err := svc.DecideSignal(ctx, d, "")
					if err != nil || p.Saved {
						t.Fatal(p, err)
					}
					v, err := svc.DecideSignal(ctx, d, p.Digest)
					if err != nil || !v.Saved {
						t.Fatal(v, err)
					}
					return v
				}
				deferred := commit()
				request := SignalFollowupRequest{SignalReviewRequest: q, DecisionVersion: deferred.Version, Text: "人工查看课程公开条件", Due: time.Now().Add(10 * time.Minute)}
				before := followupStateSnapshot(t, scope.StateDir)
				if _, err := svc.PrepareSignalFollowup(ctx, request, ""); err == nil {
					t.Fatal("defer 被当成 follow_up")
				}
				if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
					t.Fatal("拒绝不同决定时改变了状态")
				}
				d.ExpectedVersion, d.Choice = deferred.Version, "follow_up"
				followed := commit()
				request.DecisionVersion = followed.Version
				p, err := svc.PrepareSignalFollowup(ctx, request, "")
				if err != nil || p.State != "preview" || p.Digest == "" {
					t.Fatal(p, err)
				}
				if expire {
					time.Sleep(time.Hour)
				} else if _, err := scope.Close(q.SignalID, true); err != nil {
					t.Fatal(err)
				}
				before = followupStateSnapshot(t, scope.StateDir)
				if _, err := svc.PrepareSignalFollowup(ctx, request, p.Digest); err == nil {
					t.Fatal("所选证据失效后仍可用旧摘要创建待办")
				}
				if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
					t.Fatal("失效证据的旧确认改变了状态")
				}
				role, err := organizer()
				if err != nil {
					t.Fatal(err)
				}
				rows, err := (PersonalScope{StateDir: scope.StateDir, Agent: role, Category: "todo"}).All()
				if err != nil || len(rows) != 0 {
					t.Fatal("失效证据不应创建待办", rows, err)
				}
			})
		})
	}
}
