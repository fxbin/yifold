// [INPUT]: 一次虚构的周末体验课变化、明确 follow_up 决定和五条用户选定资料。
// [OUTPUT]: 精确材料授权、独立提案与反驳、手工立项和未核实的停止复盘。
// [POS]: 真实 App 持久存储 + 离线信号及模型替身。无真实网络、模型或业务执行。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

type selectedCourseFixture struct {
	svc          Service
	scope        PersonalScope
	selection    DiscoverySelection
	preview      DiscoveryPreview
	latest       DiscoveryPreview
	model        *discoveryFixture
	providerHits *int
	decoys       []PersonalRecord
	proposals    assistant.Proposals
	decision     SignalDecisionRequest
}

func setupSelectedCourse(t *testing.T) selectedCourseFixture {
	t.Helper()
	ctx := t.Context()
	scope, track, source := signalFixture(t)
	providers := 0
	model := &discoveryFixture{}
	svc := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		providers++
		if cfg.Budget.MaxTurns != 1 || len(cfg.AssistantAccess) != 0 || cfg.Policy.Exec != "deny" || cfg.Policy.Write != "deny" {
			return nil, errors.New("unexpected model authority")
		}
		return model, nil
	}}
	add := func(e PersonalEntry) PersonalRecord {
		t.Helper()
		r, err := scope.Add(e, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	intent := add(PersonalEntry{Kind: "intent", Text: "寻找周末少儿语言体验课的低成本需求"})
	constraint := add(PersonalEntry{Kind: "constraint", Text: "只做三十分钟纸面实验，不收款、不开课、不联系外人"})
	caseItem := add(PersonalEntry{Kind: "case", Text: "虚构案例：家长曾问是否有试听材料，尚无成交", Source: "虚构案例笔记 #1"})
	counterexample := add(PersonalEntry{Kind: "counterexample", Text: "虚构反例：浏览量不等于家长愿意预约", Source: "虚构观察笔记 #2"})
	m, err := svc.TrackSignal(ctx, track)
	if err != nil {
		t.Fatal(err)
	}
	source.Text = "报名已开放周末体验课，是否适用尚待核实"
	digest, err := signalDigest(m.AgentDigest, source)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	m, err = svc.RunMandate(ctx, MandateCommand{StateDir: scope.StateDir, ID: m.ID, Action: "tick", readSignal: func(_ context.Context, s DiscoverySource) (SourceExcerpt, error) {
		reads++
		if s.URL != track.URL || s.Match != track.Match || s.Kind != "signal" {
			t.Fatal("信号读取超出委托范围", s)
		}
		return SourceExcerpt{Entry: source, Digest: digest, ObservedAt: time.Now()}, nil
	}})
	if err != nil || m.Phase != personal.SignalReview || len(m.History) != 1 || reads != 1 {
		t.Fatal(m, err)
	}
	signal, err := svc.saveSourceObservation(ctx, scope.StateDir, DiscoverySource{Kind: "signal", URL: track.URL, Match: track.Match, MandateID: m.ID, MandateRevision: m.Revision}, scope.Agent, source, digest)
	if err != nil || signal.ID == track.RecordID {
		t.Fatal(signal, err)
	}
	q := SignalReviewRequest{StateDir: scope.StateDir, ID: m.ID, Revision: m.Revision, IntentID: intent.ID, SignalID: signal.ID, ConstraintID: constraint.ID}
	v, err := svc.ReviewSignal(ctx, q)
	if err != nil || v.Intent.ID != intent.ID || v.Signal.ID != signal.ID || v.Constraint == nil || v.Constraint.ID != constraint.ID {
		t.Fatal(v, err)
	}
	d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
	p, err := svc.DecideSignal(ctx, d, "")
	if err != nil {
		t.Fatal(err)
	}
	p, err = svc.DecideSignal(ctx, d, p.Digest)
	if err != nil || !p.Saved || p.Version != 1 || providers != 0 {
		t.Fatal(p, err)
	}
	s := DiscoverySelection{SignalReviewRequest: q, DecisionVersion: p.Version, CaseID: caseItem.ID, CounterexampleID: counterexample.ID}
	chosen := []PersonalRecord{intent, constraint, caseItem, signal, counterexample}
	// 确认其他材料确实更新，但不能覆盖此前明确选定的范围。
	time.Sleep(time.Millisecond)
	var decoys []PersonalRecord
	for _, kind := range assistant.DiscoveryKinds() {
		decoys = append(decoys, add(PersonalEntry{Kind: kind, Text: "未选择的新材料-" + kind, Source: "诱饵来源-" + kind}))
	}
	decoys = append(decoys, add(PersonalEntry{Kind: "background", Text: "未选择的私有背景"}))
	organizerRole, err := organizer()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := (PersonalScope{StateDir: scope.StateDir, Agent: organizerRole, Category: "memory"}).Add(PersonalEntry{Kind: "intent", Text: "另一个角色的私有资料"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	decoys = append(decoys, foreign)
	before := followupStateSnapshot(t, scope.StateDir)
	preview, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "weekend-course", s)
	if err != nil || preview.ID == "" || preview.Digest == "" || preview.ConfirmDigest == "" || preview.Digest == preview.ConfirmDigest || len(preview.Input.Evidence) != 5 || len(preview.Missing) != 0 {
		t.Fatal(preview, err)
	}
	for i, r := range chosen {
		got := preview.Input.Evidence[i]
		if got.ID != r.ID || got.Kind != r.Kind || got.Text != r.Text || got.Source != r.Source || !got.RecordedAt.Equal(r.Created) {
			t.Fatal("不是精确选定资料", got, r.ID)
		}
	}
	latest, err := svc.PreviewDiscovery(scope.StateDir, "weekend-course")
	if err != nil || latest.Digest == preview.Digest || len(latest.Input.Evidence) != 5 {
		t.Fatal(latest, err)
	}
	for i, r := range decoys[:5] {
		if latest.Input.Evidence[i].ID != r.ID {
			t.Fatal("夹具没有真正覆盖 latest 选择", latest.Input.Evidence[i])
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) || providers != 0 {
		t.Fatal("精确预览产生了副作用")
	}
	proposals := assistant.Proposals{Options: []assistant.Hypothesis{
		{Title: "试听纸样", Customer: "家长", Claim: "家长需要先核对试听内容", Experiment: "在纸面列出试听材料供人工对照", Success: "有明确试用意愿", Stop: "没有试用意愿", CaseID: caseItem.ID, SignalID: signal.ID},
		{Title: "条件问卷", Customer: "课程组织者", Claim: "组织者需要收集参加条件", Experiment: "制作仅供本人审阅的纸面问卷", Success: "出现明确条件缺口", Stop: "没有可验证信息", CaseID: caseItem.ID, SignalID: signal.ID},
	}}
	challenges := assistant.Challenges{Reviews: []assistant.Challenge{
		{Title: proposals.Options[0].Title, Verdict: "test", Objection: "浏览不能证明试用意愿", Gap: "需要人工观察而非推断", CounterexampleID: counterexample.ID},
		{Title: proposals.Options[1].Title, Verdict: "hold", Objection: "资料缺少组织者陈述", Gap: "缺少参与条件证据", CounterexampleID: counterexample.ID},
	}}
	options, err := json.Marshal(proposals)
	if err != nil {
		t.Fatal(err)
	}
	reviews, err := json.Marshal(challenges)
	if err != nil {
		t.Fatal(err)
	}
	model.responses = []string{string(options), string(reviews)}
	return selectedCourseFixture{svc: svc, scope: scope, selection: s, preview: preview, latest: latest, model: model, providerHits: &providers, decoys: decoys, proposals: proposals, decision: d}
}

func (f selectedCourseFixture) request() DiscoveryRequest {
	return DiscoveryRequest{StateDir: f.scope.StateDir, Trial: f.preview.Input.Trial, Selection: &f.selection, Confirm: f.preview.ConfirmDigest, AllowMemory: true, Config: withTestProvider(config.Defaults())}
}

func TestSelectedDiscoveryExactCourseLifecycle(t *testing.T) {
	f := setupSelectedCourse(t)
	ctx := t.Context()
	req := f.request()
	before := followupStateSnapshot(t, req.StateDir)
	for _, amend := range []func(*DiscoveryRequest){
		func(q *DiscoveryRequest) { q.Confirm = f.preview.Digest },
		func(q *DiscoveryRequest) { q.Confirm = f.latest.Digest },
		func(q *DiscoveryRequest) { q.AllowMemory = false },
		func(q *DiscoveryRequest) { q.Selection = nil },
		func(q *DiscoveryRequest) { s := *q.Selection; s.DecisionVersion++; q.Selection = &s },
		func(q *DiscoveryRequest) { s := *q.Selection; s.CaseID = f.decoys[2].ID; q.Selection = &s },
		func(q *DiscoveryRequest) { s := *q.Selection; s.ConstraintID = ""; q.Selection = &s },
	} {
		bad := req
		amend(&bad)
		if _, err := f.svc.RunDiscovery(ctx, bad); err == nil {
			t.Fatal("旧确认、未授权读取或选择替换获准")
		}
	}
	if *f.providerHits != 0 || len(f.model.requests) != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, req.StateDir)) {
		t.Fatal("拒绝路径建立了模型或改变了状态")
	}
	// 预览后又有不相关的新记录。已确认的精确记录仍应独立有效。
	later, err := f.scope.Add(PersonalEntry{Kind: "case", Text: "确认后产生的无关新案例", Source: "另一份笔记"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.decoys = append(f.decoys, later)
	fresh, err := f.svc.PreviewSelectedDiscovery(ctx, req.StateDir, req.Trial, f.selection)
	if err != nil || fresh.ConfirmDigest != f.preview.ConfirmDigest || fresh.Digest != f.preview.Digest {
		t.Fatal("无关资料不得重写明确范围", fresh, err)
	}
	workspace := t.TempDir()
	taskScope := TaskScope{Workspace: workspace, StateDir: req.StateDir, Config: config.Defaults()}
	assertNoTask := func() {
		t.Helper()
		v, err := (Service{}).ListTasks(ctx, taskScope, TaskCatalogOptions{})
		if err != nil || len(v.Tasks) != 0 {
			t.Fatal("未经采用不得创建任务", v, err)
		}
	}
	assertNoTask()
	report, err := f.svc.RunDiscovery(ctx, req)
	if err != nil || report.Phase != "awaiting_choice" || report.ID != f.preview.ID || report.InputDigest != f.preview.Digest || report.Selection == nil || report.SelectionConfirm != f.preview.ConfirmDigest || report.Planner.Session == report.Reviewer.Session || report.Planner.ID == report.Reviewer.ID || *f.providerHits != 2 || len(f.model.requests) != 2 {
		t.Fatal(report, err)
	}
	persistedSelection := f.selection
	persistedSelection.StateDir = ""
	if !reflect.DeepEqual(*report.Selection, persistedSelection) || !reflect.DeepEqual(report.Input, f.preview.Input) || report.Digest == "" || report.Digest == report.InputDigest {
		t.Fatal("报告没有绑定选定决定、精确资料与实际双角色回执", report)
	}
	for i, r := range f.model.requests {
		if len(r.Tools) != 0 || len(r.Messages) != 2 || r.Messages[0].Content != assistant.DiscoveryRole(i == 1).Instructions {
			t.Fatal("模型获得了多余角色、工具或历史", i)
		}
		var input struct {
			assistant.DiscoveryInput
			Proposal *assistant.Proposals `json:"proposal,omitempty"`
		}
		dec := json.NewDecoder(strings.NewReader(r.Messages[1].Content))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&input); err != nil || !reflect.DeepEqual(input.DiscoveryInput, f.preview.Input) || (input.Proposal != nil) != (i == 1) || i == 1 && !reflect.DeepEqual(*input.Proposal, f.proposals) {
			t.Fatal("不是确切五条资料及按角色需要的提案", i, err)
		}
		for _, hidden := range f.decoys {
			if strings.Contains(r.Messages[1].Content, hidden.Text) || strings.Contains(r.Messages[1].Content, hidden.ID) {
				t.Fatal("模型收到未授权资料", hidden.ID)
			}
		}
	}
	assertNoTask()
	cold, err := (Service{}).DiscoveryHistory(ctx, req.StateDir, report.ID)
	if err != nil || !reflect.DeepEqual(cold, report) {
		t.Fatal("冷读报告漂移", err)
	}

	// 即使错误回执重新获得规范的外层摘要，也不得用其他信号替换实际冻结输入。
	receiptName := report.ID + ".json"
	err = withAssistantState(req.StateDir, receiptName, true, func(root *os.Root) error {
		original := report.DiscoveryReceipt
		defer func() {
			if restoreErr := saveCheckpoint(root, receiptName, original); restoreErr != nil {
				t.Error("无法还原隔离回执", restoreErr)
			}
		}()
		for _, amend := range []func(*DiscoveryReceipt){
			func(r *DiscoveryReceipt) {
				wrong := *r.Selection
				wrong.SignalID = f.decoys[3].ID
				r.Selection = &wrong
			},
			func(r *DiscoveryReceipt) { r.Selection = nil },
		} {
			bad := original
			amend(&bad)
			if err := saveCheckpoint(root, receiptName, bad); err != nil {
				return err
			}
			if v, err := (Service{}).DiscoveryHistory(ctx, req.StateDir, report.ID); !errors.Is(err, ErrStateCorrupt) || v.Digest != "" {
				t.Fatal("跨绑定回执未拒绝", v, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if restored, err := (Service{}).DiscoveryHistory(ctx, req.StateDir, report.ID); err != nil || !reflect.DeepEqual(restored, report) {
		t.Fatal("隔离损坏回执验收后没有恢复原状态", err)
	}
	legacyReportDigest, err := canonicaljson.Fingerprint("assistant-report-v1", struct {
		Input             string
		Planner, Reviewer DiscoveryRun
		Options           assistant.Proposals
		Reviews           assistant.Challenges
	}{report.InputDigest, report.Planner, report.Reviewer, report.Proposals, report.Challenges})
	if err != nil || legacyReportDigest == report.Digest {
		t.Fatal("明确选择未与原普通报告摘要区分", err)
	}
	if _, err := f.svc.RunDiscovery(ctx, req); err == nil || len(f.model.requests) != 2 {
		t.Fatal("重复探索派发")
	}
	a := Adoption{ID: report.ID, StateDir: req.StateDir, Workspace: workspace, Pick: 2, Confirm: report.Digest}
	if _, err := f.svc.AdoptDiscovery(ctx, a); err == nil {
		t.Fatal("被 hold 的候选获准")
	}
	a.Pick, a.Confirm = 1, f.preview.ConfirmDigest
	if _, err := f.svc.AdoptDiscovery(ctx, a); err == nil {
		t.Fatal("材料确认代替采用确认")
	}
	a.Confirm = legacyReportDigest
	if _, err := f.svc.AdoptDiscovery(ctx, a); err == nil {
		t.Fatal("普通报告摘要不得代替明确选择的采用确认")
	}
	assertNoTask()
	a.Confirm = report.Digest
	adopted, err := f.svc.AdoptDiscovery(ctx, a)
	if err != nil || adopted.StudyID != report.ID || adopted.Task.ID == "" || adopted.Task.WorkflowBinding != nil || len(adopted.Plan.Definition.Nodes) != 2 {
		t.Fatal(adopted, err)
	}
	if _, err := f.svc.AdoptDiscovery(ctx, a); err == nil {
		t.Fatal("重复采用")
	}
	beforeTask, err := (Service{}).GetTask(ctx, taskScope, adopted.Task.ID)
	if err != nil || beforeTask.State != "active" || len(beforeTask.Assignments) != 0 || beforeTask.Workflow != nil || beforeTask.Completion != nil {
		t.Fatal("立项不得执行工作", beforeTask, err)
	}
	items, err := (Service{}).ListTasks(ctx, taskScope, TaskCatalogOptions{})
	if err != nil || len(items.Tasks) != 1 || items.Tasks[0].ID != adopted.Task.ID || items.Tasks[0].LatestRun != nil || items.Tasks[0].WorkflowID != "" {
		t.Fatal(items, err)
	}
	outcome := ExperimentOutcome{ID: report.ID, StateDir: req.StateDir, Workspace: workspace, Decision: "stop", Text: "模拟观察：两份纸面样品均未得到明确试用意愿", Source: "虚构纸面复盘笔记 #3", Minutes: 20}
	observed, err := f.svc.ReviewOutcome(ctx, outcome, "")
	if err != nil || observed.Digest == "" || observed.RecordID != "" || observed.Entry.Kind != "counterexample" {
		t.Fatal(observed, err)
	}
	missing, err := (Service{}).ExperimentOutcomeStatus(ctx, req.StateDir, workspace, report.ID)
	if err != nil || missing.ReportState != "no_current_report" || missing.Report != nil {
		t.Fatal(missing, err)
	}
	if _, err := f.svc.ReviewOutcome(ctx, outcome, report.Digest); err == nil {
		t.Fatal("报告摘要代替复盘确认")
	}
	written, err := f.svc.ReviewOutcome(ctx, outcome, observed.Digest)
	if err != nil || written.RecordID == "" {
		t.Fatal(written, err)
	}
	stopped, err := (Service{}).ExperimentOutcomeStatus(ctx, req.StateDir, workspace, report.ID)
	if err != nil || stopped.ReportState != "reported" || stopped.ReportAuthority != "user_reported_unverified" || stopped.Report == nil || stopped.Report.Kind != "counterexample" || stopped.Report.ID != written.RecordID || !strings.Contains(stopped.Report.Text, outcome.Text) || !strings.Contains(stopped.Report.Text, outcome.Source) || !strings.Contains(stopped.Report.Text, "未独立核实") {
		t.Fatal(stopped, err)
	}
	afterTask, err := (Service{}).GetTask(ctx, taskScope, adopted.Task.ID)
	if err != nil || !reflect.DeepEqual(beforeTask, afterTask) || len(f.model.requests) != 2 || *f.providerHits != 2 {
		t.Fatal("停止复盘不能自动改变任务验收或启动模型", err)
	}
	mandate, err := (Service{}).RunMandate(ctx, MandateCommand{StateDir: req.StateDir, ID: f.selection.ID, Action: "status"})
	if err != nil || mandate.Revision != f.selection.Revision || mandate.Phase != personal.SignalReview || len(mandate.History) != 1 {
		t.Fatal("探索未获授权推进委托", mandate, err)
	}
}

type selectedCourseProviderAfter struct {
	ports.Provider
	after func()
}

func (p selectedCourseProviderAfter) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	err := p.Provider.Stream(ctx, req, emit)
	if err == nil {
		p.after()
	}
	return err
}

func TestSelectedDiscoveryOfflineRevocationGates(t *testing.T) {
	for _, point := range []string{"before-evidence", "before-decision", "constructor-decision", "constructor-evidence", "between-decision", "reviewer-decision", "after-evidence", "after-decision"} {
		t.Run(point, func(t *testing.T) {
			f := setupSelectedCourse(t)
			ctx := t.Context()
			req := f.request()
			forget := func() {
				t.Helper()
				if _, err := f.scope.Close(f.selection.CaseID, true); err != nil {
					t.Fatal(err)
				}
			}
			withdraw := func() {
				t.Helper()
				d := f.decision
				d.Choice, d.ExpectedVersion, d.Until = "withdraw", f.selection.DecisionVersion, time.Time{}
				p, err := f.svc.DecideSignal(ctx, d, "")
				if err != nil {
					t.Fatal(err)
				}
				if v, err := f.svc.DecideSignal(ctx, d, p.Digest); err != nil || !v.Saved {
					t.Fatal("用户不能撤回探索决定", v, err)
				}
			}
			switch point {
			case "before-evidence":
				forget()
			case "before-decision":
				withdraw()
			case "constructor-decision", "constructor-evidence":
				// 撤回位于 App 预检之后、模型 Stream 之前，必须拦截真实请求。
				original := f.svc.NewProvider
				f.svc.NewProvider = func(c config.Config) (ports.Provider, error) {
					p, err := original(c)
					if err == nil && *f.providerHits == 1 {
						if point == "constructor-decision" {
							withdraw()
						} else {
							forget()
						}
					}
					return p, err
				}
			case "between-decision":
				f.model.afterFirst = withdraw
			case "reviewer-decision":
				original := f.svc.NewProvider
				f.svc.NewProvider = func(c config.Config) (ports.Provider, error) {
					p, err := original(c)
					if err == nil && *f.providerHits == 2 {
						p = selectedCourseProviderAfter{Provider: p, after: withdraw}
					}
					return p, err
				}
			}
			before := followupStateSnapshot(t, req.StateDir)
			report, err := f.svc.RunDiscovery(ctx, req)
			workspace := t.TempDir()
			if strings.HasPrefix(point, "before-") {
				if err == nil || *f.providerHits != 0 || len(f.model.requests) != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, req.StateDir)) {
					t.Fatal("资料或决定失效后仍建立模型/改变状态", report, err)
				}
			} else if strings.HasPrefix(point, "constructor-") || point == "between-decision" || point == "reviewer-decision" {
				wantProvider, wantStream := 1, 0
				if point == "between-decision" {
					wantStream = 1
				} else if point == "reviewer-decision" {
					wantProvider, wantStream = 2, 2
				}
				if err == nil || *f.providerHits != wantProvider || len(f.model.requests) != wantStream {
					t.Fatalf("撤回时点 %s 不应继续派发：provider=%d stream=%d err=%v", point, *f.providerHits, len(f.model.requests), err)
				}
				cold, err := (Service{}).DiscoveryHistory(ctx, req.StateDir, f.preview.ID)
				if err != nil || cold.Digest != "" || cold.Phase == "awaiting_choice" || wantProvider == 1 && cold.Reviewer.ID != "" {
					t.Fatal("已中断探索不得产生可采用报告", cold, err)
				}
				if _, err := f.svc.RunDiscovery(ctx, req); err == nil || *f.providerHits != wantProvider || len(f.model.requests) != wantStream {
					t.Fatal("已撤回的部分探索重复派发")
				}
			} else {
				if err != nil || report.Phase != "awaiting_choice" || *f.providerHits != 2 {
					t.Fatal(report, err)
				}
				if point == "after-evidence" {
					forget()
				} else {
					withdraw()
				}
				cold, err := (Service{}).DiscoveryHistory(ctx, req.StateDir, report.ID)
				if err != nil || !reflect.DeepEqual(cold, report) {
					t.Fatal("撤回只阻止新动作，不应伪造或删除历史报告", err)
				}
				if _, err := f.svc.AdoptDiscovery(ctx, Adoption{ID: report.ID, StateDir: req.StateDir, Workspace: workspace, Pick: 1, Confirm: report.Digest}); err == nil || *f.providerHits != 2 {
					t.Fatal("失效选择仍能采用候选")
				}
			}
			items, err := (Service{}).ListTasks(ctx, TaskScope{Workspace: workspace, StateDir: req.StateDir, Config: config.Defaults()}, TaskCatalogOptions{})
			if err != nil || len(items.Tasks) != 0 {
				t.Fatal("撤回未授权的探索创建了任务", items, err)
			}
		})
	}
}
