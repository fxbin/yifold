// [INPUT]: 同一课程公开信号的两次变化、明确选择和一次用户自述的停止复盘。
// [OUTPUT]: 真实选材发送、回执、重复派发、证据遗漏与人工采用的两周期核验账本。
// [POS]: 模型和公开网页均为离线替身；预设模型反驳不证明真实学习增益或收入。
package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
)

// 各计数直接来自持久委托/任务、模型记录或实际被拒的重复操作，不从预设答案推断。
type experienceCycleLedger struct {
	Checks, ProviderCalls, ModelRequests, AddedTasks          int
	StopEvidenceMessages, MissingEvidence, UnexpectedEvidence int
	RepeatedDispatchRequests, RepeatedCandidateTasks          int
}

func TestSelectedDiscoveryTwoCycleExperienceReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setupSelectedCourse(t)
		ctx := t.Context()
		firstReq := f.request()
		workspace := t.TempDir()
		taskScope := TaskScope{Workspace: workspace, StateDir: firstReq.StateDir, Config: config.Defaults()}
		list := func() TaskCatalogPage {
			t.Helper()
			p, err := (Service{}).ListTasks(ctx, taskScope, TaskCatalogOptions{})
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		mandateStatus := func() MandateView {
			t.Helper()
			m, err := (Service{}).RunMandate(ctx, MandateCommand{StateDir: firstReq.StateDir, ID: f.selection.ID, Action: "status"})
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		if len(list().Tasks) != 0 || *f.providerHits != 0 || len(f.model.requests) != 0 {
			t.Fatal("决定本身不得派发模型或立项")
		}
		first, err := f.svc.RunDiscovery(ctx, firstReq)
		if err != nil || first.ID != f.preview.ID || first.Phase != "awaiting_choice" || len(f.model.requests) != 2 || len(list().Tasks) != 0 {
			t.Fatal(first, err)
		}
		adoption, err := f.svc.AdoptDiscovery(ctx, Adoption{ID: first.ID, StateDir: firstReq.StateDir, Workspace: workspace, Pick: 1, Confirm: first.Digest})
		if err != nil || adoption.Task.ID == "" || len(list().Tasks) != 1 {
			t.Fatal(adoption, err)
		}
		beforeTask, err := (Service{}).GetTask(ctx, taskScope, adoption.Task.ID)
		if err != nil || beforeTask.State != "active" || len(beforeTask.Assignments) != 0 || beforeTask.Workflow != nil || beforeTask.Completion != nil {
			t.Fatal(beforeTask, err)
		}
		outcome := ExperimentOutcome{ID: first.ID, StateDir: firstReq.StateDir, Workspace: workspace, Decision: "stop", Minutes: 20, Text: "虚构手工试验：家长未表示试用纸样的意愿，停止继续投入", Source: "虚构复盘笔记 #A"}
		preview, err := f.svc.ReviewOutcome(ctx, outcome, "")
		if err != nil || preview.RecordID != "" || preview.Entry.Kind != "counterexample" || preview.Digest == "" {
			t.Fatal(preview, err)
		}
		pending, err := (Service{}).ExperimentOutcomeStatus(ctx, firstReq.StateDir, workspace, first.ID)
		if err != nil || pending.ReportState != "no_current_report" || pending.Report != nil {
			t.Fatal(pending, err)
		}
		written, err := f.svc.ReviewOutcome(ctx, outcome, preview.Digest)
		if err != nil || written.RecordID == "" {
			t.Fatal(written, err)
		}
		outcomeView, err := (Service{}).ExperimentOutcomeStatus(ctx, firstReq.StateDir, workspace, first.ID)
		if err != nil || outcomeView.ReportAuthority != "user_reported_unverified" || outcomeView.Report == nil || outcomeView.Report.ID != written.RecordID || !strings.Contains(outcomeView.Report.Text, outcome.Text) || !strings.Contains(outcomeView.Report.Text, "未独立核实") {
			t.Fatal(outcomeView, err)
		}
		var stop PersonalRecord
		rows, err := f.scope.All()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.ID == written.RecordID {
				stop = r
				break
			}
		}
		if stop.ID == "" || stop.Kind != "counterexample" || stop.Entry != written.Entry || stop.Text != outcomeView.Report.Text || !stop.Created.Equal(outcomeView.Report.CreatedAt) || !strings.Contains(stop.Text, outcome.Source) {
			t.Fatal("必须复用真正确认的本地记录，而非重制文本", stop)
		}

		// 独立计数：比较两个实际请求 JSON 的每一项，而不是只相信模型回答中自报的引用。
		measure := func(start, end int, input assistant.DiscoveryInput, stopID string, ledger *experienceCycleLedger) {
			t.Helper()
			for j, request := range f.model.requests[start:end] {
				if len(request.Messages) != 2 || len(request.Tools) != 0 || request.Messages[0].Content != assistant.DiscoveryRole(j == 1).Instructions {
					t.Fatal("模型请求的角色或范围错误", j)
				}
				var payload struct {
					assistant.DiscoveryInput
					Proposal *assistant.Proposals `json:"proposal,omitempty"`
				}
				decoder := json.NewDecoder(strings.NewReader(request.Messages[1].Content))
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&payload); err != nil || payload.Trial != input.Trial || (payload.Proposal != nil) != (j == 1) {
					t.Fatal(payload, err)
				}
				for _, desired := range input.Evidence {
					matches := 0
					for _, got := range payload.Evidence {
						if reflect.DeepEqual(desired, got) {
							matches++
						}
					}
					if matches == 0 {
						ledger.MissingEvidence++
					} else if matches > 1 {
						ledger.UnexpectedEvidence += matches - 1
					}
				}
				for _, got := range payload.Evidence {
					assigned := false
					for _, desired := range input.Evidence {
						if reflect.DeepEqual(desired, got) {
							assigned = true
						}
					}
					if !assigned {
						ledger.UnexpectedEvidence++
					}
					if got.ID == stopID {
						if got.Kind != stop.Kind || got.Text != stop.Text || got.Source != stop.Source || !got.RecordedAt.Equal(stop.Created) {
							t.Fatal("复盘记录被替换或重构", got)
						}
						ledger.StopEvidenceMessages++
					}
				}
				for _, decoy := range f.decoys {
					if strings.Contains(request.Messages[1].Content, decoy.ID) || strings.Contains(request.Messages[1].Content, decoy.Text) {
						t.Fatal("未选资料进入实际请求", decoy.ID)
					}
				}
			}
		}
		ledger := make([]experienceCycleLedger, 2)
		ledger[0].Checks = len(mandateStatus().History)
		ledger[0].ProviderCalls = *f.providerHits
		ledger[0].ModelRequests = len(f.model.requests)
		ledger[0].AddedTasks = len(list().Tasks)
		measure(0, ledger[0].ModelRequests, f.preview.Input, stop.ID, &ledger[0])
		countFirst := len(f.model.requests)
		if _, err := f.svc.RunDiscovery(ctx, firstReq); err == nil {
			t.Fatal("同一探索允许重复派发")
		}
		ledger[0].RepeatedDispatchRequests = len(f.model.requests) - countFirst
		if len(list().Tasks) != 1 || *f.providerHits != 2 {
			t.Fatal("第一轮复盘或重放产生了额外行动")
		}

		// 用户显式确认第一变化才进入下一周期；没有后台自动 ack。
		firstReview, err := f.svc.ReviewSignal(ctx, f.selection.SignalReviewRequest)
		if err != nil || firstReview.Signal.ID != f.selection.SignalID {
			t.Fatal(firstReview, err)
		}
		m, err := f.svc.RunMandate(ctx, MandateCommand{StateDir: firstReq.StateDir, ID: f.selection.ID, Action: "ack", Revision: f.selection.Revision, Confirm: firstReview.Change.Digest})
		if err != nil || m.Phase != "waiting" || len(m.History) != 1 || m.History[0].Signal != personal.SignalAccepted {
			t.Fatal(m, err)
		}
		reads := 0
		e := PersonalEntry{Kind: "signal", Source: firstReview.Signal.Source, Text: "报名增加周末第二场体验课，纸样需求仍未证实"}
		digest, err := signalDigest(m.AgentDigest, e)
		if err != nil {
			t.Fatal(err)
		}
		cmd := MandateCommand{StateDir: firstReq.StateDir, ID: m.ID, Action: "tick", readSignal: func(_ context.Context, s DiscoverySource) (SourceExcerpt, error) {
			reads++
			if s.URL != e.Source || s.Match != "报名" || s.Kind != "signal" {
				t.Fatal("第二周期观察超出原授权", s)
			}
			return SourceExcerpt{Entry: e, Digest: digest, ObservedAt: time.Now()}, nil
		}}
		if premature, err := f.svc.RunMandate(ctx, cmd); err != nil || premature.Checked || reads != 0 {
			t.Fatal("尚未到期却再次观察", premature, err)
		}
		time.Sleep(m.Spec.Every)
		m, err = f.svc.RunMandate(ctx, cmd)
		if err != nil || m.Phase != personal.SignalReview || len(m.History) != 2 || reads != 1 || m.Excerpt == nil || m.Excerpt.Digest != digest {
			t.Fatal(m, err)
		}
		if _, err = f.svc.PreviewSelectedDiscovery(ctx, firstReq.StateDir, firstReq.Trial, f.selection); err == nil {
			t.Fatal("已确认的上一周期选择不能授权新观察")
		}
		freshSignal, err := f.svc.saveSourceObservation(ctx, firstReq.StateDir, DiscoverySource{Kind: "signal", URL: e.Source, Match: "报名", MandateID: m.ID, MandateRevision: m.Revision}, f.scope.Agent, e, digest)
		if err != nil || freshSignal.ID == f.selection.SignalID {
			t.Fatal(freshSignal, err)
		}
		// 第一轮临时目标与约束已到期，第二轮由用户重新明确选择。
		add := func(e PersonalEntry) PersonalRecord {
			t.Helper()
			r, err := f.scope.Add(e, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		intent := add(PersonalEntry{Kind: "intent", Text: "核实第二场体验课是否值得继续纸面调查"})
		constraint := add(PersonalEntry{Kind: "constraint", Text: "不执行招生或付费，先对照已有失败经验"})
		caseItem := add(PersonalEntry{Kind: "case", Text: "虚构新案例：第二场场次信息变了，无成交证据", Source: "虚构案例笔记 #B"})
		q := SignalReviewRequest{StateDir: firstReq.StateDir, ID: m.ID, Revision: m.Revision, IntentID: intent.ID, ConstraintID: constraint.ID, SignalID: freshSignal.ID}
		v, err := f.svc.ReviewSignal(ctx, q)
		if err != nil || v.BaselineDigest != firstReview.Change.Digest || v.Change.Digest != digest || v.Signal.ID != freshSignal.ID {
			t.Fatal(v, err)
		}
		decision := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
		d, err := f.svc.DecideSignal(ctx, decision, "")
		if err != nil {
			t.Fatal(err)
		}
		d, err = f.svc.DecideSignal(ctx, decision, d.Digest)
		if err != nil || !d.Saved || d.Version != 1 || len(f.model.requests) != countFirst {
			t.Fatal("第二决定不得自动触发模型", d, err)
		}
		selection := DiscoverySelection{SignalReviewRequest: q, DecisionVersion: d.Version, CaseID: caseItem.ID, CounterexampleID: stop.ID}
		selected, err := f.svc.PreviewSelectedDiscovery(ctx, firstReq.StateDir, "weekend-course-cycle2", selection)
		if err != nil || selected.ID == first.ID || selected.ConfirmDigest == "" || len(selected.Input.Evidence) != 5 {
			t.Fatal(selected, err)
		}
		// 新反例确实能覆盖旧 latest，但必须排除于用户明确选择外。
		time.Sleep(time.Millisecond)
		newDecoy := add(PersonalEntry{Kind: "counterexample", Text: "未选择的新反例：与该实验无关", Source: "无关记录 #C"})
		f.decoys = append(f.decoys, newDecoy)
		latest, err := f.svc.PreviewDiscovery(firstReq.StateDir, selected.Input.Trial)
		if err != nil || len(latest.Input.Evidence) != 5 || latest.Input.Evidence[4].ID != newDecoy.ID || selected.Input.Evidence[4].ID != stop.ID {
			t.Fatal("没有形成可辨认的最新记录诱饵", latest, err)
		}
		fresh, err := f.svc.PreviewSelectedDiscovery(ctx, firstReq.StateDir, selected.Input.Trial, selection)
		if err != nil || !reflect.DeepEqual(fresh, selected) {
			t.Fatal("无关反例替换了此前明确选择", fresh, err)
		}
		// 模型替身故意重提首次停止的纸样方案；审查替身明确引用停止复盘，预设为 hold。
		repeat := f.proposals.Options[0]
		repeat.CaseID, repeat.SignalID = caseItem.ID, freshSignal.ID
		other := f.proposals.Options[1]
		other.CaseID, other.SignalID = caseItem.ID, freshSignal.ID
		options := assistant.Proposals{Options: []assistant.Hypothesis{repeat, other}}
		reviews := assistant.Challenges{Reviews: []assistant.Challenge{
			{Title: repeat.Title, Verdict: "hold", Objection: "用户自述先前纸样未有明确试用意愿，不能推断收益", Gap: "缺少独立核实的新增需求", CounterexampleID: stop.ID},
			{Title: other.Title, Verdict: "hold", Objection: "停止复盘并未证明另一方式可行", Gap: "缺少组织者和参与条件的核实", CounterexampleID: stop.ID},
		}}
		optionJSON, err := json.Marshal(options)
		if err != nil {
			t.Fatal(err)
		}
		reviewJSON, err := json.Marshal(reviews)
		if err != nil {
			t.Fatal(err)
		}
		f.model.responses = append(f.model.responses, string(optionJSON), string(reviewJSON))
		secondReq := DiscoveryRequest{StateDir: firstReq.StateDir, Trial: selected.Input.Trial, Selection: &selection, Confirm: selected.ConfirmDigest, AllowMemory: true, Config: firstReq.Config}
		second, err := f.svc.RunDiscovery(ctx, secondReq)
		if err != nil || second.Phase != "awaiting_choice" || second.Selection == nil || second.Selection.CounterexampleID != stop.ID || second.Options[0].Experiment != first.Options[0].Experiment || second.Reviews[0].CounterexampleID != stop.ID || second.Reviews[1].CounterexampleID != stop.ID || len(f.model.requests) != 4 {
			t.Fatal(second, err)
		}
		ledger[1].Checks = len(mandateStatus().History)
		ledger[1].ProviderCalls = *f.providerHits - ledger[0].ProviderCalls
		ledger[1].ModelRequests = len(f.model.requests) - ledger[0].ModelRequests
		measure(countFirst, len(f.model.requests), selected.Input, stop.ID, &ledger[1])
		for pick := 1; pick <= 2; pick++ {
			if _, err := f.svc.AdoptDiscovery(ctx, Adoption{ID: second.ID, StateDir: secondReq.StateDir, Workspace: workspace, Pick: pick, Confirm: second.Digest}); err == nil {
				ledger[1].RepeatedCandidateTasks++
			}
		}
		ledger[1].AddedTasks = len(list().Tasks) - ledger[0].AddedTasks
		countSecond := len(f.model.requests)
		if _, err := f.svc.RunDiscovery(ctx, secondReq); err == nil {
			t.Fatal("第二轮重复派发")
		}
		ledger[1].RepeatedDispatchRequests = len(f.model.requests) - countSecond
		// 预期值来自规定场景；实际值来自四次真实替身请求及持久任务/委托记录。
		want := []experienceCycleLedger{
			{Checks: 1, ProviderCalls: 2, ModelRequests: 2, AddedTasks: 1, StopEvidenceMessages: 0},
			{Checks: 2, ProviderCalls: 2, ModelRequests: 2, AddedTasks: 0, StopEvidenceMessages: 2},
		}
		if !reflect.DeepEqual(ledger, want) {
			t.Fatalf("独立场景账本不匹配：want=%+v actual=%+v", want, ledger)
		}
		t.Logf("离线两周期实测账本（模型答案预设，不证明学习增益）：%+v", ledger)
		afterTask, err := (Service{}).GetTask(ctx, taskScope, adoption.Task.ID)
		if err != nil || !reflect.DeepEqual(beforeTask, afterTask) || len(list().Tasks) != 1 || *f.providerHits != 4 || len(f.model.requests) != 4 || reads != 1 || mandateStatus().Phase != personal.SignalReview {
			t.Fatal("第二周期不得修改原任务或自动推进委托", err)
		}
		oldOutcome, err := (Service{}).ExperimentOutcomeStatus(ctx, firstReq.StateDir, workspace, first.ID)
		if err != nil || !reflect.DeepEqual(outcomeView, oldOutcome) {
			t.Fatal("复用不应更改第一轮的用户报告", oldOutcome, err)
		}
	})
}
