package desktop

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
)

// Two explicitly authorized trials of the same valid follow-up decision.
// Real local HTTP loopback only; no external model or actual business work.
func TestNativeSelectedDiscoveryTwoCycleExplicitExperience(t *testing.T) {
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
	workspace, _ := nativeAdoptionWorkspaces(t, legacyFixture)
	marker := filepath.Join(workspace, "fixture.txt")
	markerBytes, e := os.ReadFile(marker)
	if e != nil {
		t.Fatal(e)
	}
	// Actual native report, explicit manual adoption, and explicit outcome.
	runCycle := func(q NativeDiscoverySendPlanRequest, wantCalls, wantTasks int, outcomeDecision, observation, source string) (app.DiscoveryNativeRunView, app.DiscoveryAdoptionView, app.ExperimentOutcomeNativeView) {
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
	first, firstTask, firstOutcome := runCycle(q, 2, 1, "stop", "第二位未预约；尚无购买证据", "合成纸面核验 #1")
	if firstOutcome.Report.Kind != "counterexample" {
		t.Fatal(firstOutcome)
	}
	// No automatic memory application: user explicitly selects the new record
	// for a distinct named trial under the same still-valid follow-up decision.
	second := q.NativeSelectedDiscoveryPreviewRequest
	second.Trial = "native-two-cycle-explicit-second"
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
	secondResult, secondTask, secondOutcome := runCycle(secondQ, 4, 2, "continue", "只有询问，仍无付款", "合成纸面核验 #2")
	if secondResult.StudyID == first.StudyID || secondResult.PlanReviewDigest == first.PlanReviewDigest || secondTask.TaskID == firstTask.TaskID || secondOutcome.SavedRecordID == firstOutcome.SavedRecordID || secondOutcome.Report.Kind != "signal" {
		t.Fatal("two trials not independent")
	}
	old, e := svc.ReadDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeStatusRequest{ID: first.StudyID, Workspace: workspace})
	if e != nil || old.Report == nil || old.Report.ID != firstOutcome.SavedRecordID || old.Report.Kind != "counterexample" || old.TaskID != firstTask.TaskID {
		t.Fatal(old, e)
	}
	current, e := os.ReadFile(marker)
	if e != nil || !reflect.DeepEqual(markerBytes, current) || count.Load() != 4 {
		t.Fatal("unexpected actual workspace change or physical work", e, count.Load())
	}
}
