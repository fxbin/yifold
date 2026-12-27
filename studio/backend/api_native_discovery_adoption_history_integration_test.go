// [INPUT]: 隔离真实两轮原生探索及两工作区立项、用户复盘与真实非立项阶段。
// [OUTPUT]: 新控制器冷读原工作区 metadata-only 历史索引，再明确按编号核对原报告/复盘。
// [POS]: 仅合成环回和进程内替身，索引本身不构造模型、不执行或写入。
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Two genuine native-adopted studies in distinct physical workspaces; no new model requests for history or recovery.
func TestNativeDiscoveryAdoptionHistoryTwoWorkspaceRecovery(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	f, q := seedNativeDiscoverySendPlan(t)
	ctx := t.Context()
	var count atomic.Int32
	var expected atomic.Value
	expected.Store(q)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := expected.Load().(NativeDiscoverySendPlanRequest)
		leg := int(count.Add(1))
		raw, e := io.ReadAll(r.Body)
		var wire struct {
			Messages  []struct{ Role, Content string }
			MaxTokens int `json:"max_tokens"`
			Tools     []json.RawMessage
		}
		if e != nil || json.Unmarshal(raw, &wire) != nil || len(wire.Messages) != 2 || wire.Messages[1].Role != "user" || wire.MaxTokens != 1024 || len(wire.Tools) != 0 || leg > 4 {
			t.Error("unexpected actual bounded request", leg, e)
			w.WriteHeader(500)
			return
		}
		var input assistant.DiscoveryInput
		if json.Unmarshal([]byte(wire.Messages[1].Content), &input) != nil || input.Trial != request.Trial || len(input.Evidence) != 5 {
			t.Error("unexpected selected material", leg)
			w.WriteHeader(500)
			return
		}
		ids := map[string]string{"intent": request.IntentID, "constraint": request.ConstraintID, "signal": request.SignalID, "case": request.CaseID, "counterexample": request.CounterexampleID}
		for _, row := range input.Evidence {
			if ids[row.Kind] != row.ID || ids[row.Kind] == "" {
				t.Error("unselected material entered actual request", leg, row.Kind)
				w.WriteHeader(500)
				return
			}
			delete(ids, row.Kind)
			if leg >= 3 && row.Kind == "counterexample" && (!strings.Contains(row.Text, "用户复盘（自述，未独立核实）") || !strings.Contains(row.Text, "第二位未预约") || !strings.Contains(row.Text, "合成纸面核验 #1") || !strings.Contains(row.Source, "实验 study_")) {
				t.Error("new explicit self-reported counterexample provenance missing")
				w.WriteHeader(500)
				return
			}
		}
		if len(ids) != 0 || strings.Contains(string(raw), f.foreignCase.Text) || strings.Contains(string(raw), f.newCase.Text) || strings.Contains(string(raw), f.foreignCounter.Text) || strings.Contains(string(raw), f.newCounter.Text) {
			t.Error("material scope leak", leg)
			w.WriteHeader(500)
			return
		}
		var proposals assistant.Proposals
		var challenges assistant.Challenges
		for i, name := range []string{"合成访谈", "合成样品"} {
			proposals.Options = append(proposals.Options, assistant.Hypothesis{Title: name, Customer: "虚构客户", Claim: "假设" + name, Experiment: "纸面核验" + name, Success: "愿意付费", Stop: "没有意愿", CaseID: request.CaseID, SignalID: request.SignalID})
			challenges.Reviews = append(challenges.Reviews, assistant.Challenge{Title: name, Verdict: []string{"test", "hold"}[i], Objection: "合成反例", Gap: "证据待人工核实", CounterexampleID: request.CounterexampleID})
		}
		var answer []byte
		if leg%2 == 1 {
			answer, _ = json.Marshal(proposals)
		} else {
			answer, _ = json.Marshal(challenges)
		}
		quoted, _ := json.Marshal(string(answer))
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, `data: {"choices":[{"delta":{"content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":70,"total_tokens":190}}`+"\n\ndata: [DONE]\n\n", quoted)
	}))
	defer server.Close()
	configPath := nativeDiscoverySendPlanConfig(t, f, "required", server.URL+"/v1", "synthetic-two-cycle", 1024, 2, 10000)
	t.Setenv(fixtureSendPlanRef, "synthetic-two-cycle-key")
	_, _, _ = admitNativeDiscoverySendPlan(t, f, configPath)
	api := NewAPI(app.Service{}, nil, nil)
	defer api.controller.Shutdown(time.Second)
	svc := NewService(api)
	legacyFixture := nativeDiscoveryFixture{nativeSignalFixture: f.nativeSignalFixture, scope: f.scope}
	workspaceA, workspaceB := nativeAdoptionWorkspaces(t, legacyFixture)
	marker := filepath.Join(workspaceA, "fixture.txt")
	markerBytes, e := os.ReadFile(marker)
	if e != nil {
		t.Fatal(e)
	}
	// Actual native report, explicit manual adoption, and explicit outcome.
	runCycle := func(workspace string, q NativeDiscoverySendPlanRequest, wantCalls, wantTasks int, outcomeDecision, observation, source string) (app.DiscoveryNativeRunView, app.DiscoveryAdoptionView, app.ExperimentOutcomeNativeView) {
		t.Helper()
		expected.Store(q)
		before := nativeSignalTree(t, f.home)
		plan, e := svc.ReviewSelectedDiscoverySendPlanNative(ctx, q)
		if e != nil || plan.Status != "reviewable" || plan.PlanReviewDigest == "" || int(count.Load()) != wantCalls-2 || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
			t.Fatal(plan, e)
		}
		req := NativeSelectedDiscoveryRunRequest{NativeDiscoverySendPlanRequest: q, PlanReviewDigest: plan.PlanReviewDigest, AllowSelectedMemory: true}
		result, e := svc.ConfirmSelectedDiscoveryRunNative(ctx, req)
		if e != nil || result.State != "awaiting_choice" || result.ReportDigest == "" || int(count.Load()) != wantCalls {
			t.Fatal(result, e, count.Load())
		}
		resources := result.Resources
		if resources == nil || resources.VerifiedStageCount != 2 || resources.CostStatus != "unknown" || resources.TotalInputTokens == nil || *resources.TotalInputTokens != 240 || resources.TotalOutputTokens == nil || *resources.TotalOutputTokens != 140 || resources.TotalTokens == nil || *resources.TotalTokens != 380 {
			t.Fatal("actual local usage summary not verified", resources)
		}
		report, e := svc.ReadDiscoveryReportNative(ctx, plan.ID)
		if e != nil || report.ReportDigest != result.ReportDigest || len(report.Options) != 2 || len(report.Reviews) != 2 || report.Reviews[0].Verdict != "test" || report.Reviews[1].Verdict != "hold" {
			t.Fatal(report, e)
		}
		if _, e = svc.ConfirmSelectedDiscoveryRunNative(ctx, req); e == nil || int(count.Load()) != wantCalls {
			t.Fatal("replayed same send", e)
		}
		nativeAdoptionTaskCatalog(t, f.state, workspace, wantTasks-1)
		rev := report.ChoiceRevision
		chosen := NativeDiscoveryAdoptionRequest{ID: report.ID, Workspace: workspace, Pick: 1, ExpectedRevision: &rev, ReportDigest: report.ReportDigest}
		before = nativeSignalTree(t, f.home)
		bad := chosen
		bad.Pick = 2
		if _, e = svc.PreviewDiscoveryAdoptionNative(ctx, bad); e == nil {
			t.Fatal("hold adopted")
		}
		preview, e := svc.PreviewDiscoveryAdoptionNative(ctx, chosen)
		if e != nil || preview.ConfirmDigest == "" || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
			t.Fatal(preview, e)
		}
		if _, e = svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: chosen, Confirm: report.ReportDigest}); e == nil {
			t.Fatal("report digest is not adoption authority")
		}
		adopted, e := svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: chosen, Confirm: preview.ConfirmDigest})
		if e != nil || adopted.State != "created" || adopted.TaskID == "" || adopted.TaskState != "active" || adopted.TaskRevision != 1 {
			t.Fatal(adopted, e)
		}
		nativeAdoptionTaskCatalog(t, f.state, workspace, wantTasks)
		adoptionStatus, e := svc.ReadDiscoveryAdoptionStatusNative(ctx, NativeDiscoveryAdoptionStatusRequest{ID: report.ID, Workspace: workspace})
		if e != nil || adoptionStatus.TaskID != adopted.TaskID || adoptionStatus.TaskRevision != adopted.TaskRevision {
			t.Fatal(adoptionStatus, e)
		}
		empty := ""
		taskRevision := adopted.TaskRevision
		review := NativeDiscoveryOutcomeReviewRequest{ID: report.ID, Workspace: workspace, ReportDigest: adopted.ReportDigest, TaskID: string(adopted.TaskID), ExpectedTaskRevision: &taskRevision, ExpectedReportID: &empty, Decision: outcomeDecision, Minutes: 17, Text: observation, Source: source}
		before = nativeSignalTree(t, f.home)
		outcomePreview, e := svc.PreviewDiscoveryOutcomeNative(ctx, review)
		if e != nil || outcomePreview.ConfirmDigest == "" || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
			t.Fatal(outcomePreview, e)
		}
		outcome, e := svc.ConfirmDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: review, Confirm: outcomePreview.ConfirmDigest})
		if e != nil || outcome.Report == nil || outcome.SavedRecordID == "" || outcome.Report.ID != outcome.SavedRecordID || outcome.ReportAuthority != "user_reported_unverified" || outcome.TaskRevision != adopted.TaskRevision || outcome.TaskState != "active" {
			t.Fatal(outcome, e)
		}
		nativeOutcomeOnlyMemoryChanged(t, legacyFixture, before)
		nativeAdoptionTaskCatalog(t, f.state, workspace, wantTasks)
		read, e := svc.ReadDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeStatusRequest{ID: report.ID, Workspace: workspace})
		if e != nil || read.Report == nil || read.Report.ID != outcome.SavedRecordID || read.TaskID != adopted.TaskID || int(count.Load()) != wantCalls {
			t.Fatal(read, e)
		}
		return result, adopted, outcome
	}
	first, firstTask, firstOutcome := runCycle(workspaceA, q, 2, 1, "stop", "第二位未预约；尚无购买证据", "合成纸面核验 #1")
	if firstOutcome.Report.Kind != "counterexample" {
		t.Fatal(firstOutcome)
	}
	// No automatic memory application: user explicitly selects the new record
	// for a distinct named trial under the same still-valid follow-up decision.
	second := q.NativeSelectedDiscoveryPreviewRequest
	second.Trial = "native-history-two-workspaces-second"
	second.CounterexampleID = firstOutcome.SavedRecordID
	before := nativeSignalTree(t, f.home)
	choices, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, second.NativeDiscoverySelectionChoicesRequest)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, item := range choices.Counterexamples {
		if item.ID == second.CounterexampleID {
			found = true
		}
	}
	if !found {
		t.Fatal("new counterexample unavailable to explicit selection")
	}
	selected, e := svc.PreviewSelectedDiscoveryNative(ctx, second)
	if e != nil || selected.ID == first.StudyID || selected.InputDigest == q.InputDigest || selected.ReviewDigest == q.ReviewDigest || len(selected.Input.Evidence) != 5 || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || count.Load() != 2 {
		t.Fatal(selected, e)
	}
	secondQ := NativeDiscoverySendPlanRequest{NativeSelectedDiscoveryPreviewRequest: second, InputDigest: selected.InputDigest, ReviewDigest: selected.ReviewDigest}
	secondResult, secondTask, secondOutcome := runCycle(workspaceB, secondQ, 4, 1, "continue", "只有询问，仍无付款", "合成纸面核验 #2")
	if secondResult.StudyID == first.StudyID || secondResult.PlanReviewDigest == first.PlanReviewDigest || secondTask.TaskID == firstTask.TaskID || secondOutcome.SavedRecordID == firstOutcome.SavedRecordID || secondOutcome.Report.Kind != "signal" {
		t.Fatal("two trials not independent")
	}
	old, e := svc.ReadDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeStatusRequest{ID: first.StudyID, Workspace: workspaceA})
	if e != nil || old.Report == nil || old.Report.ID != firstOutcome.SavedRecordID || old.Report.Kind != "counterexample" || old.TaskID != firstTask.TaskID {
		t.Fatal(old, e)
	}
	current, e := os.ReadFile(marker)
	if e != nil || !reflect.DeepEqual(markerBytes, current) || count.Load() != 4 {
		t.Fatal("unexpected actual workspace change or physical work", e, count.Load())
	}
	// 另外用真实既有 App 持久化路径建立非立项历史，进程内替身各两腿，
	// 不构造/猜测任何已立项回执；HTTP仍严格原4。
	var nonAdoptedCalls atomic.Int32
	runUnadopted := func(trial string) app.DiscoveryReport {
		t.Helper()
		selection := app.DiscoverySelection{SignalReviewRequest: app.SignalReviewRequest{StateDir: f.state, ID: q.ID, Revision: q.Revision, IntentID: q.IntentID, SignalID: q.SignalID, ConstraintID: q.ConstraintID}, DecisionVersion: *q.DecisionVersion, CaseID: q.CaseID, CounterexampleID: q.CounterexampleID}
		preview, e := (app.Service{}).PreviewSelectedDiscovery(ctx, f.state, trial, selection)
		if e != nil || preview.ConfirmDigest == "" {
			t.Fatal("unadopted fixture exact preview", e)
		}
		var p assistant.Proposals
		var c assistant.Challenges
		for i, title := range []string{"非立项合成甲", "非立项合成乙"} {
			p.Options = append(p.Options, assistant.Hypothesis{Title: title, Customer: "合成对象", Claim: "假设" + title, Experiment: "合成小试" + title, Success: "收到确认", Stop: "无证据停止", CaseID: q.CaseID, SignalID: q.SignalID})
			c.Reviews = append(c.Reviews, assistant.Challenge{Title: title, Verdict: []string{"test", "hold"}[i], Objection: "不等于交易", Gap: "原证据不足", CounterexampleID: q.CounterexampleID})
		}
		proposals, e := json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		challenges, e := json.Marshal(c)
		if e != nil {
			t.Fatal(e)
		}
		mocked := &nativeDiscoveryFixtureProvider{responses: []string{string(proposals), string(challenges)}}
		ss := app.Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
			nonAdoptedCalls.Add(1)
			if cfg.Budget.MaxTurns != 1 || len(cfg.AssistantAccess) != 0 || cfg.Policy.Write != "deny" || cfg.Policy.Exec != "deny" {
				return nil, errors.New("unexpected in-process fixture authority")
			}
			return mocked, nil
		}}
		cfg := config.Defaults()
		cfg.Provider.BaseURL = "http://127.0.0.1:1/v1"
		cfg.Provider.Model = "synthetic-non-adopted"
		cfg.Provider.APIKeyEnv = "YIFOLD_HISTORY_FIXTURE_UNUSED_KEY"
		t.Setenv(cfg.Provider.APIKeyEnv, "")
		cfg.Provider.Admission = config.ProviderAdmissionOptional
		cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
		r, e := ss.RunDiscovery(ctx, app.DiscoveryRequest{StateDir: f.state, Trial: trial, Confirm: preview.ConfirmDigest, AllowMemory: true, Config: cfg, Selection: &selection})
		if e != nil || r.Phase != "awaiting_choice" || r.Digest == "" || mocked.calls.Load() != 2 {
			t.Fatal("non-adopted fixture actual run incomplete", e)
		}
		return r
	}
	awaiting := runUnadopted("native-history-actual-awaiting")
	dismissCandidate := runUnadopted("native-history-actual-dismissed")
	revision := dismissCandidate.ChoiceRevision
	dismissed, e := svc.ChooseDiscoveryNative(ctx, NativeDiscoveryChoiceRequest{ID: dismissCandidate.ID, Action: "dismiss", Reason: "not_now", ExpectedRevision: &revision, Confirm: dismissCandidate.Digest})
	if e != nil || dismissed.Phase != "dismissed" {
		t.Fatal("actual dismissed history missing", e)
	}
	pendingCandidate := runUnadopted("native-history-actual-adopting")
	revision = pendingCandidate.ChoiceRevision
	attempt := NativeDiscoveryAdoptionRequest{ID: pendingCandidate.ID, Workspace: workspaceA, Pick: 1, ExpectedRevision: &revision, ReportDigest: pendingCandidate.Digest}
	pendingReview, e := svc.PreviewDiscoveryAdoptionNative(ctx, attempt)
	if e != nil || pendingReview.ConfirmDigest == "" {
		t.Fatal("actual pending candidate preview missing", e)
	}
	hash := pendingReview.WorkspaceHash
	if runtime.GOOS == "windows" {
		hash = strings.ReplaceAll(hash, ":", "_")
	}
	lease, e := lock.Acquire(filepath.Join(f.state, "workspaces", hash, "run.lock"))
	if e != nil {
		t.Fatal(e)
	}
	pending, pendingErr := svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: attempt, Confirm: pendingReview.ConfirmDigest})
	if err := lease.Release(); err != nil {
		t.Fatal(err)
	}
	if pendingErr != nil || pending.State != "pending" || pending.TaskID != "" {
		t.Fatal("real pending adopting reservation not reproduced", pending, pendingErr)
	}
	pendingReport, e := svc.ReadDiscoveryReportNative(ctx, pendingCandidate.ID)
	if e != nil || pendingReport.Phase != "adopting" {
		t.Fatal("actual adopting history missing", e)
	}
	if count.Load() != 4 || nonAdoptedCalls.Load() != 6 {
		t.Fatal("actual original HTTP/in-process budgets changed")
	}

	// New separate actual controller after all explicit actions have settled,
	// same physical state, no in-memory selected report ID list.
	api.controller.Shutdown(time.Second)
	server.Close()
	var forbiddenConstructs atomic.Int32
	cold := nativeSignalTestBridge(t, &forbiddenConstructs)
	if !cold.NativeDiscoveryAdoptionHistoryAvailable(ctx) {
		t.Fatal("native adoption history unavailable")
	}
	svcApp := app.Service{}
	nativeAdoptionTaskCatalog(t, f.state, workspaceA, 1)
	nativeAdoptionTaskCatalog(t, f.state, workspaceB, 1)
	expectedA, e := svcApp.GetTask(ctx, app.TaskScope{StateDir: f.state, Workspace: workspaceA, Config: config.Defaults()}, firstTask.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	expectedB, e := svcApp.GetTask(ctx, app.TaskScope{StateDir: f.state, Workspace: workspaceB, Config: config.Defaults()}, secondTask.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	tree := nativeSignalTree(t, f.home)
	unchanged := func() {
		t.Helper()
		if !reflect.DeepEqual(tree, nativeSignalTree(t, f.home)) || forbiddenConstructs.Load() != 0 || count.Load() != 4 || nonAdoptedCalls.Load() != 6 {
			t.Fatal("history/read created new state, read model or dispatched work")
		}
	}
	expectedRow := func(a app.DiscoveryAdoptionView, task app.TaskView) app.DiscoveryAdoptionHistoryEntry {
		return app.DiscoveryAdoptionHistoryEntry{StudyID: a.ID, TaskID: a.TaskID, Pick: a.Pick, ChoiceRevision: a.ChoiceRevision, ReportDigest: a.ReportDigest, Title: "合成访谈", TaskRevision: task.Revision, TaskState: string(task.State)}
	}
	qA, qB := NativeDiscoveryAdoptionHistoryRequest{Workspace: workspaceA}, NativeDiscoveryAdoptionHistoryRequest{Workspace: workspaceB}
	verify := func(q NativeDiscoveryAdoptionHistoryRequest, want app.DiscoveryAdoptionHistoryEntry) app.DiscoveryAdoptionHistory {
		t.Helper()
		got, e := cold.ListDiscoveryAdoptionHistoryNative(ctx, q)
		hash, e2 := app.WorkspaceHash(q.Workspace, config.Defaults())
		if e != nil || e2 != nil || got.Workspace != q.Workspace || got.WorkspaceHash != hash || got.Coverage != "complete" || len(got.Gaps) != 0 || !reflect.DeepEqual(got.Entries, []app.DiscoveryAdoptionHistoryEntry{want}) {
			t.Fatal("actual cold workspace-bound adopted index differs", got, e, e2)
		}
		direct, e := svcApp.ListDiscoveryAdoptionHistory(ctx, f.state, q.Workspace)
		if e != nil || !reflect.DeepEqual(direct, got) {
			t.Fatal("actual native/direct App adoption histories differ", e)
		}
		raw, e := json.Marshal(got)
		if e != nil {
			t.Fatal(e)
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(raw, &envelope) != nil || len(envelope) != 5 {
			t.Fatal("metadata-only index shape differs")
		}
		for _, key := range []string{"workspace", "workspace_hash", "coverage", "entries", "gaps"} {
			if _, ok := envelope[key]; !ok {
				t.Fatal("missing actual index field", key)
			}
		}
		var rows []map[string]json.RawMessage
		if json.Unmarshal(envelope["entries"], &rows) != nil || len(rows) != 1 || len(rows[0]) != 8 {
			t.Fatal("actual metadata-only index row shape differs")
		}
		for _, key := range []string{"study_id", "task_id", "pick", "choice_revision", "report_digest", "title", "task_revision", "task_state"} {
			if _, ok := rows[0][key]; !ok {
				t.Fatal("missing actual row field", key)
			}
		}
		for _, hidden := range []string{f.state, f.intent.Text, f.constraint.Text, f.signal.Text, f.foreign.Text, f.newCase.Text, f.newCounter.Text, "第二位未预约", "合成纸面核验", "只有询问", "synthetic-two-cycle-key", awaiting.ID, dismissed.ID, pendingReport.ID} {
			if hidden != "" && strings.Contains(string(raw), hidden) {
				t.Fatal("index leaked private detail/non-adopted identity")
			}
		}
		unchanged()
		return got
	}
	firstList := verify(qA, expectedRow(firstTask, expectedA))
	secondList := verify(qB, expectedRow(secondTask, expectedB))
	if strings.Contains(fmt.Sprint(firstList), secondTask.ID) || strings.Contains(fmt.Sprint(secondList), firstTask.ID) || strings.Contains(fmt.Sprint(firstList), string(secondTask.TaskID)) || strings.Contains(fmt.Sprint(secondList), string(firstTask.TaskID)) {
		t.Fatal("foreign workspace adopted Task leaked")
	}
	// Then separately and explicitly follow the exact original row ID to the
	// existing historical report, then separately its original outcome.
	for _, x := range []struct {
		q       NativeDiscoveryAdoptionHistoryRequest
		row     app.DiscoveryAdoptionHistoryEntry
		outcome app.ExperimentOutcomeNativeView
	}{
		{qA, firstList.Entries[0], firstOutcome}, {qB, secondList.Entries[0], secondOutcome},
	} {
		report, e := cold.ReadDiscoveryReportNative(ctx, x.row.StudyID)
		if e != nil || report.Phase != "adopted" || report.Eligibility != "historical" || report.ReportDigest != x.row.ReportDigest || report.ChoiceRevision != x.row.ChoiceRevision || report.Options[x.row.Pick-1].Title != x.row.Title {
			t.Fatal("explicit exact original historical report missing", e)
		}
		outcome, e := cold.ReadDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeStatusRequest{ID: x.row.StudyID, Workspace: x.q.Workspace})
		if e != nil || outcome.Report == nil || outcome.Report.ID != x.outcome.SavedRecordID || outcome.ReportAuthority != "user_reported_unverified" || outcome.TaskID != x.row.TaskID || outcome.TaskRevision != x.row.TaskRevision || outcome.TaskState != x.row.TaskState {
			t.Fatal("explicit exact original user outcome missing", e)
		}
		unchanged()
	}
	if v, e := cold.ReadDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeStatusRequest{ID: firstList.Entries[0].StudyID, Workspace: workspaceB}); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("cross-workspace original outcome incorrectly read")
	}
	for _, bad := range []string{`{}`, `{"workspace":null}`, `{"workspace":""}`, `{"workspace":"relative"}`, `{"workspace":"/one","workspace":"/two"}`, `{"workspace":"/one","state_dir":"/leak"}`, `{"workspace":"/one","limit":1}`} {
		var q NativeDiscoveryAdoptionHistoryRequest
		if json.Unmarshal([]byte(bad), &q) == nil {
			t.Fatal("history request accepted malformed shape", bad)
		}
	}
	for _, path := range []string{"", "relative", filepath.Join(f.home, "missing")} {
		v, e := cold.ListDiscoveryAdoptionHistoryNative(ctx, NativeDiscoveryAdoptionHistoryRequest{Workspace: path})
		if e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("invalid workspace returned history", e)
		}
		unchanged()
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if cold.NativeDiscoveryAdoptionHistoryAvailable(canceled) {
		t.Fatal("canceled native history claimed available")
	}
	if v, e := cold.ListDiscoveryAdoptionHistoryNative(canceled, qA); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("canceled history observed state", e)
	}
	unchanged()
	// Current real Task revision/state changes independently through its
	// existing explicit App command. History shows latest exact metadata,
	// not an old adoption's revision mistaken for current task state.
	paused, e := svcApp.PauseTask(ctx, app.TaskScope{StateDir: f.state, Workspace: workspaceA, Config: config.Defaults()}, expectedA.ID, expectedA.Revision)
	if e != nil || string(paused.State) != "paused" || paused.Revision <= expectedA.Revision {
		t.Fatal("fixture explicit actual task pause failed", e)
	}
	expectedA, e = svcApp.GetTask(ctx, app.TaskScope{StateDir: f.state, Workspace: workspaceA, Config: config.Defaults()}, firstTask.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	tree = nativeSignalTree(t, f.home)
	verify(qA, expectedRow(firstTask, expectedA))
	verify(qB, expectedRow(secondTask, expectedB))
	// A real corruption of a prior verified report in the test-owned state
	// must not claim an adopted row from mere filename or fabricate absence.
	receipt := filepath.Join(f.state, "assistant-v1", firstTask.ID+".json")
	raw, e := os.ReadFile(receipt)
	if e != nil {
		t.Fatal("actual original receipt missing", e)
	}
	if e = os.WriteFile(receipt, []byte("corrupt isolated adopted receipt"), 0600); e != nil {
		t.Fatal(e)
	}
	tree = nativeSignalTree(t, f.home)
	partial, e := cold.ListDiscoveryAdoptionHistoryNative(ctx, qA)
	if e != nil || partial.Coverage != "partial" || len(partial.Entries) != 0 || len(partial.Gaps) == 0 {
		t.Fatal("corrupt original adopted row was guessed or hidden", partial, e)
	}
	encoded, e := json.Marshal(partial)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(encoded), firstTask.ID) || strings.Contains(string(encoded), "corrupt isolated") || strings.Contains(string(encoded), receipt) {
		t.Fatal("corrupt row leaked unverified identity/path/body")
	}
	unchanged()
	if e = os.WriteFile(receipt, raw, 0600); e != nil {
		t.Fatal(e)
	}
	tree = nativeSignalTree(t, f.home)
	verify(qA, expectedRow(firstTask, expectedA))
	verify(qB, expectedRow(secondTask, expectedB))
	nativeAdoptionTaskCatalog(t, f.state, workspaceA, 1)
	nativeAdoptionTaskCatalog(t, f.state, workspaceB, 1)
	unchanged()
	t.Log("actual native history recovered two genuine original selected adopted experiments across fresh controller, exact independent workspaces/metadata and current Task; actual awaiting/dismissed/adopting omitted, corrupt partial then restore; explicit report/outcome only; 4 physical substituted HTTP + 6 independently persisted in-process synth calls for nonadopted, zero additional calls/writes during history/recovery")
}

// The scanner must distinguish an actual absent root from a broken or
// bounded root, without creating a new directory, model, record or Task.
func TestNativeDiscoveryAdoptionHistoryPhysicalRootCoverage(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	home := temporarySignalHome(t)
	state := app.DefaultStateDir()
	workspace := filepath.Join(home, "new-workspace")
	if e := os.Mkdir(workspace, 0700); e != nil {
		t.Fatal(e)
	}
	canonical, e := filepath.EvalSymlinks(workspace)
	if e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int32
	cold := nativeSignalTestBridge(t, &calls)
	q := NativeDiscoveryAdoptionHistoryRequest{Workspace: canonical}
	root := filepath.Join(state, "assistant-v1")
	baseline := nativeSignalTree(t, home)
	check := func(coverage string) {
		t.Helper()
		got, e := cold.ListDiscoveryAdoptionHistoryNative(t.Context(), q)
		if e != nil || got.Coverage != coverage || got.Workspace != canonical || len(got.Entries) != 0 || got.Entries == nil || got.Gaps == nil || (len(got.Gaps) == 0) != (coverage == "complete") {
			t.Fatal("actual physical root coverage wrong", got, e)
		}
		if !reflect.DeepEqual(baseline, nativeSignalTree(t, home)) || calls.Load() != 0 {
			t.Fatal("history read altered isolated root or constructed provider")
		}
	}
	if _, e = os.Lstat(root); !os.IsNotExist(e) {
		t.Fatal("fixture assistant root should absent", e)
	}
	check("complete")
	if _, e = os.Lstat(root); !os.IsNotExist(e) {
		t.Fatal("empty history created root", e)
	}
	if e = os.MkdirAll(state, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(root, []byte("invalid root fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	baseline = nativeSignalTree(t, home)
	check("unavailable")
	if e = os.Remove(root); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	// Adversarial names with unreadable-as-receipt bytes are unverified,
	// never invented adopted rows. More than the bounded scan limits forces
	// incomplete coverage, and no payload should appear in user response.
	for i := 1; i <= 129; i++ {
		name := fmt.Sprintf("study_%064x.json", i)
		if e = os.WriteFile(filepath.Join(root, name), []byte("unverified fixture content"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	baseline = nativeSignalTree(t, home)
	check("partial")
}
