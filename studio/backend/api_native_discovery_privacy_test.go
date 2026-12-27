package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

type nativeDiscoveryFixtureProvider struct {
	responses []string
	calls     atomic.Int32
}

func (p *nativeDiscoveryFixtureProvider) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	i := int(p.calls.Add(1)) - 1
	if i >= len(p.responses) || len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[0].Content != assistant.DiscoveryRole(i == 1).Instructions {
		return errors.New("unexpected synthetic provider request")
	}
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: p.responses[i]}); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}

type nativeDiscoveryFixture struct {
	nativeSignalFixture
	report        app.DiscoveryReport
	scope         app.PersonalScope
	caseID        string
	provider      *nativeDiscoveryFixtureProvider
	constructions *atomic.Int32
}

// 通过真实本地明确选材和两个离线 Provider 回执生成 Journal；所有资料均为隔离合成内容。
func seedNativeDiscovery(t *testing.T, incomplete bool) nativeDiscoveryFixture {
	t.Helper()
	f := nativeDiscoveryFixture{nativeSignalFixture: seedNativeSignal(t), constructions: &atomic.Int32{}}
	d, err := app.SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	f.scope = app.PersonalScope{StateDir: f.state, Agent: d, Category: "memory"}
	add := func(e app.PersonalEntry) app.PersonalRecord {
		t.Helper()
		r, err := f.scope.Add(e, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	caseItem := add(app.PersonalEntry{Kind: "case", Text: "合成案例：有家长询问资料，未证实成交", Source: "合成笔记1"})
	counter := add(app.PersonalEntry{Kind: "counterexample", Text: "合成反例：浏览不等于购买", Source: "合成笔记2"})
	f.caseID = caseItem.ID
	review := app.SignalReviewRequest{StateDir: f.state, ID: f.review.ID, Revision: f.review.Revision, IntentID: f.review.IntentID, SignalID: f.review.SignalID, ConstraintID: f.review.ConstraintID}
	svc := app.Service{}
	decision := app.SignalDecisionRequest{SignalReviewRequest: review, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
	choose, err := svc.DecideSignal(t.Context(), decision, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.DecideSignal(t.Context(), decision, choose.Digest)
	if err != nil || !saved.Saved || saved.Version != 1 {
		t.Fatal(saved, err)
	}
	review.StateDir = ""
	selection := app.DiscoverySelection{SignalReviewRequest: review, DecisionVersion: saved.Version, CaseID: caseItem.ID, CounterexampleID: counter.ID}
	// 明确选材不会被较新的无关记录取代。
	add(app.PersonalEntry{Kind: "intent", Text: "PRIVATE_UNSELECTED_DISCOVERY_FIXTURE"})
	preview, err := svc.PreviewSelectedDiscovery(t.Context(), f.state, "native-discovery-fixture", selection)
	if err != nil || preview.ConfirmDigest == "" || len(preview.Input.Evidence) != 5 {
		t.Fatal(preview, err)
	}
	var p assistant.Proposals
	var c assistant.Challenges
	for i, title := range []string{"合成人工核对", "合成纸样核对"} {
		p.Options = append(p.Options, assistant.Hypothesis{Title: title, Customer: "合成对象", Claim: title + "可能有需求", Experiment: "仅进行" + title, Success: "收到明确需要证据", Stop: "缺少证据即停止", CaseID: caseItem.ID, SignalID: f.signal.ID})
		c.Reviews = append(c.Reviews, assistant.Challenge{Title: title, Verdict: []string{"test", "hold"}[i], Objection: "点击非购买", Gap: "缺少成交观察", CounterexampleID: counter.ID})
	}
	options, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	reviews, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if incomplete {
		reviews = []byte("{\"reviews\":[]}")
	}
	f.provider = &nativeDiscoveryFixtureProvider{responses: []string{string(options), string(reviews)}}
	fake := app.Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		f.constructions.Add(1)
		if cfg.Budget.MaxTurns != 1 || len(cfg.AssistantAccess) != 0 || cfg.Policy.Exec != "deny" || cfg.Policy.Write != "deny" {
			return nil, errors.New("unexpected model authority")
		}
		return f.provider, nil
	}}
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "https://provider.test/v1"
	cfg.Provider.Model = "test-model"
	cfg.Provider.APIKeyEnv = "YIFOLD_NATIVE_DISCOVERY_FIXTURE_KEY"
	t.Setenv(cfg.Provider.APIKeyEnv, "")
	cfg.Provider.Admission = config.ProviderAdmissionOptional
	cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
	_, err = fake.RunDiscovery(t.Context(), app.DiscoveryRequest{StateDir: f.state, Trial: preview.Input.Trial, Confirm: preview.ConfirmDigest, AllowMemory: true, Config: cfg, Selection: &selection})
	if (err != nil) != incomplete || f.provider.calls.Load() != 2 || f.constructions.Load() != 2 {
		t.Fatal("unexpected fixture outcome", incomplete, err, f.provider.calls.Load(), f.constructions.Load())
	}
	f.report, err = (app.Service{}).DiscoveryHistory(t.Context(), f.state, preview.ID)
	if err != nil {
		t.Fatal(err)
	}
	if incomplete {
		if f.report.Phase != "challenge_stopped" || f.report.Digest != "" {
			t.Fatal("not a genuine incomplete report", f.report)
		}
	} else if f.report.Phase != "awaiting_choice" || f.report.Digest == "" || f.report.ChoiceRevision != 0 || len(f.report.Input.Evidence) != 5 || len(f.report.Options) != 2 || len(f.report.Reviews) != 2 || f.report.Selection == nil || f.report.SelectionConfirm == "" {
		t.Fatal("incomplete successful fixture", f.report)
	}
	return f
}

func TestNativeDiscoveryDTOPrivacy(t *testing.T) {
	typ := reflect.TypeOf(NativeDiscoveryChoiceRequest{})
	names := []string{"ID", "Action", "Reason", "ExpectedRevision", "Confirm"}
	if typ.NumField() != len(names) {
		t.Fatal("unexpected discovery request field count")
	}
	for _, name := range names {
		if _, ok := typ.FieldByName(name); !ok {
			t.Fatal("missing exact request field", name)
		}
	}
	rev, _ := typ.FieldByName("ExpectedRevision")
	if rev.Type != reflect.TypeOf((*uint64)(nil)) {
		t.Fatal("explicit zero version unavailable")
	}
	for _, name := range []string{"ReadDiscoveryReportNative", "ChooseDiscoveryNative"} {
		m, ok := reflect.TypeOf((*Service)(nil)).MethodByName(name)
		if !ok || m.Type.NumIn() != 3 || m.Type.NumOut() != 2 {
			t.Fatal("unexpected native signature", name)
		}
	}
	// 历史展示投影不得附带会话、配置、选择授权或任务内部识别信息。
	for _, name := range []string{"DiscoveryReceipt", "Planner", "Reviewer", "Selection", "SelectionConfirm", "InputDigest", "TaskID", "Pick", "WorkspaceHash", "Config", "Session", "StateDir", "Raw"} {
		if _, ok := reflect.TypeOf(app.DiscoveryReviewView{}).FieldByName(name); ok {
			t.Fatal("internal detail exposed", name)
		}
	}
}

func requireNativeDiscoveryDenied(t *testing.T, svc *Service, id, digest string) {
	t.Helper()
	version := uint64(0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// server 门禁须优先于取消及 App 状态。
	for _, qctx := range []context.Context{t.Context(), ctx} {
		if got, err := svc.ReadDiscoveryReportNative(qctx, id); err == nil || !strings.Contains(err.Error(), "原生") || !zeroNativeSignalResult(got) {
			t.Fatal("server report disclosed", err)
		}
		if got, err := svc.ChooseDiscoveryNative(qctx, NativeDiscoveryChoiceRequest{ID: id, Action: "dismiss", Reason: "not_now", ExpectedRevision: &version, Confirm: digest}); err == nil || !strings.Contains(err.Error(), "原生") || !zeroNativeSignalResult(got) {
			t.Fatal("server choice entered App", err)
		}
	}
}

func TestNativeDiscoveryServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	path := filepath.Join(home, "not-a-directory")
	if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, path)
	}
	before := nativeSignalTree(t, home)
	requireNativeDiscoveryDenied(t, &Service{}, "study_"+strings.Repeat("0", 64), "sha256:"+strings.Repeat("0", 64))
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server modified isolated home")
	}
}

func assertDiscoveryNativeEvidence(t *testing.T, f nativeDiscoveryFixture, v app.DiscoveryReviewView) {
	t.Helper()
	if v.ID != f.report.ID || !reflect.DeepEqual(v.Input, f.report.Input) || !reflect.DeepEqual(v.Options, f.report.Options) || !reflect.DeepEqual(v.Reviews, f.report.Reviews) {
		t.Fatal("native report evidence differs from actual journal")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{f.foreign.Text, "PRIVATE_UNSELECTED_DISCOVERY_FIXTURE", f.report.Planner.Session, f.report.Reviewer.Session, f.report.Planner.Config, f.report.Reviewer.Config, f.report.SelectionConfirm, f.state} {
		if hidden != "" && strings.Contains(string(raw), hidden) {
			t.Fatal("internal or unrelated data disclosed")
		}
	}
}

func TestNativeDiscoveryChoicePrivacy(t *testing.T) {
	f := seedNativeDiscovery(t, false)
	var providerCalls atomic.Int32
	svc := nativeSignalTestBridge(t, &providerCalls)
	ctx := t.Context()
	before := nativeSignalTree(t, f.home)
	if !nativeAttentionEnabled {
		requireNativeDiscoveryDenied(t, svc, f.report.ID, f.report.Digest)
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || providerCalls.Load() != 0 {
			t.Fatal("server side effect")
		}
		return
	}
	noChange := func(expected map[string]nativeSignalTestFile) {
		t.Helper()
		if !reflect.DeepEqual(expected, nativeSignalTree(t, f.home)) || providerCalls.Load() != 0 || f.provider.calls.Load() != 2 || f.constructions.Load() != 2 {
			t.Fatal("read/rejected choice changed state or dispatched model")
		}
	}
	changedOnlyReceipt := func(old map[string]nativeSignalTestFile) map[string]nativeSignalTestFile {
		t.Helper()
		after := nativeSignalTree(t, f.home)
		rel, err := filepath.Rel(f.home, filepath.Join(f.state, "assistant-v1", f.report.ID+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if len(old) != len(after) || old[rel] == after[rel] {
			t.Fatal("choice did not update exactly one existing receipt")
		}
		for p, value := range old {
			if p != rel && after[p] != value {
				t.Fatal("choice changed unrelated state", p)
			}
		}
		if providerCalls.Load() != 0 || f.provider.calls.Load() != 2 || f.constructions.Load() != 2 {
			t.Fatal("choice dispatched model")
		}
		return after
	}
	current, err := svc.ReadDiscoveryReportNative(ctx, f.report.ID)
	if err != nil || current.Phase != "awaiting_choice" || current.ReportDigest != f.report.Digest || current.ChoiceRevision != 0 || current.ChoiceReason != "" || current.Eligibility != "current" || !current.CanDismiss || current.CanReopen {
		t.Fatal(current, err)
	}
	assertDiscoveryNativeEvidence(t, f, current)
	noChange(before)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for _, id := range []string{"", "../outside", "study_" + strings.Repeat("0", 64)} {
		if got, err := svc.ReadDiscoveryReportNative(ctx, id); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("unknown report disclosed", err)
		}
	}
	if got, err := svc.ReadDiscoveryReportNative(cancelled, f.report.ID); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("canceled read disclosed", err)
	}
	revision := uint64(0)
	dismiss := NativeDiscoveryChoiceRequest{ID: f.report.ID, Action: "dismiss", Reason: "not_now", ExpectedRevision: &revision, Confirm: current.ReportDigest}
	for _, mutate := range []func(*NativeDiscoveryChoiceRequest){
		func(q *NativeDiscoveryChoiceRequest) { q.ExpectedRevision = nil },
		func(q *NativeDiscoveryChoiceRequest) { v := uint64(1); q.ExpectedRevision = &v },
		func(q *NativeDiscoveryChoiceRequest) { q.Confirm = "" },
		func(q *NativeDiscoveryChoiceRequest) { q.Confirm = "sha256:" + strings.Repeat("0", 64) },
		func(q *NativeDiscoveryChoiceRequest) { q.Action = "adopt" },
		func(q *NativeDiscoveryChoiceRequest) { q.Action = "reopen"; q.Reason = "" },
		func(q *NativeDiscoveryChoiceRequest) { q.Reason = "free text" },
		func(q *NativeDiscoveryChoiceRequest) { q.Reason = "" },
		func(q *NativeDiscoveryChoiceRequest) { q.ID = "" },
		func(q *NativeDiscoveryChoiceRequest) { q.ID = "../outside" },
		func(q *NativeDiscoveryChoiceRequest) { q.ID = "study_" + strings.Repeat("0", 64) },
	} {
		bad := dismiss
		mutate(&bad)
		if got, err := svc.ChooseDiscoveryNative(ctx, bad); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("invalid choice returned result", err)
		}
		noChange(before)
	}
	if got, err := svc.ChooseDiscoveryNative(cancelled, dismiss); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("cancelled choice", err)
	}
	noChange(before)
	dismissed, err := svc.ChooseDiscoveryNative(ctx, dismiss)
	if err != nil || dismissed.Phase != "dismissed" || dismissed.ChoiceRevision != 1 || dismissed.ChoiceReason != "not_now" || dismissed.ReportDigest == "" || dismissed.ReportDigest == current.ReportDigest || dismissed.Eligibility != "current" || dismissed.CanDismiss || !dismissed.CanReopen {
		t.Fatal(dismissed, err)
	}
	assertDiscoveryNativeEvidence(t, f, dismissed)
	after := changedOnlyReceipt(before)
	cold := nativeSignalTestBridge(t, &providerCalls)
	if got, err := cold.ReadDiscoveryReportNative(ctx, f.report.ID); err != nil || !reflect.DeepEqual(got, dismissed) {
		t.Fatal("cold dismissed report differs", err)
	}
	if got, err := cold.ChooseDiscoveryNative(ctx, dismiss); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("dismiss replay", err)
	}
	noChange(after)
	rev1 := uint64(1)
	reopen := NativeDiscoveryChoiceRequest{ID: f.report.ID, Action: "reopen", ExpectedRevision: &rev1, Confirm: dismissed.ReportDigest}
	stale := reopen
	stale.Confirm = current.ReportDigest
	if got, err := cold.ChooseDiscoveryNative(ctx, stale); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("old confirm reopened", err)
	}
	noChange(after)
	reopened, err := cold.ChooseDiscoveryNative(ctx, reopen)
	if err != nil || reopened.Phase != "awaiting_choice" || reopened.ChoiceRevision != 2 || reopened.ChoiceReason != "" || reopened.ReportDigest == "" || reopened.ReportDigest == dismissed.ReportDigest || reopened.ReportDigest == current.ReportDigest || reopened.Eligibility != "current" || !reopened.CanDismiss || reopened.CanReopen {
		t.Fatal(reopened, err)
	}
	assertDiscoveryNativeEvidence(t, f, reopened)
	afterReopen := changedOnlyReceipt(after)
	if got, err := cold.ChooseDiscoveryNative(ctx, reopen); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("reopen replay", err)
	}
	noChange(afterReopen)
	// 失效明确证据不会抹去历史；仍可搁置而不能重新打开。
	if _, err = f.scope.Close(f.caseID, true); err != nil {
		t.Fatal(err)
	}
	afterRemove := nativeSignalTree(t, f.home)
	review, err := cold.ReadDiscoveryReportNative(ctx, f.report.ID)
	if err != nil || review.Eligibility != "stale" || !review.CanDismiss || review.CanReopen || review.ReportDigest != reopened.ReportDigest {
		t.Fatal(review, err)
	}
	assertDiscoveryNativeEvidence(t, f, review)
	noChange(afterRemove)
	rev2 := uint64(2)
	staleDismiss := NativeDiscoveryChoiceRequest{ID: f.report.ID, Action: "dismiss", Reason: "mistaken", ExpectedRevision: &rev2, Confirm: review.ReportDigest}
	held, err := cold.ChooseDiscoveryNative(ctx, staleDismiss)
	if err != nil || held.Phase != "dismissed" || held.ChoiceRevision != 3 || held.Eligibility != "stale" || held.CanReopen || held.CanDismiss {
		t.Fatal(held, err)
	}
	afterHeld := changedOnlyReceipt(afterRemove)
	rev3 := uint64(3)
	if got, err := cold.ChooseDiscoveryNative(ctx, NativeDiscoveryChoiceRequest{ID: f.report.ID, Action: "reopen", ExpectedRevision: &rev3, Confirm: held.ReportDigest}); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("stale evidence reopened", err)
	}
	noChange(afterHeld)
}

func TestNativeDiscoveryIncompletePrivacy(t *testing.T) {
	f := seedNativeDiscovery(t, true)
	var providerCalls atomic.Int32
	svc := nativeSignalTestBridge(t, &providerCalls)
	before := nativeSignalTree(t, f.home)
	if !nativeAttentionEnabled {
		requireNativeDiscoveryDenied(t, svc, f.report.ID, "sha256:"+strings.Repeat("0", 64))
	} else {
		v, err := svc.ReadDiscoveryReportNative(t.Context(), f.report.ID)
		if err != nil || v.ID != f.report.ID || v.Phase != "challenge_stopped" || v.Eligibility != "incomplete" || v.ReportDigest != "" || v.CanDismiss || v.CanReopen || len(v.Input.Evidence) != 0 || len(v.Options) != 0 || len(v.Reviews) != 0 {
			t.Fatal("incomplete report fabricated or exposed", v, err)
		}
		zero := uint64(0)
		if got, err := svc.ChooseDiscoveryNative(t.Context(), NativeDiscoveryChoiceRequest{ID: f.report.ID, Action: "dismiss", Reason: "not_now", ExpectedRevision: &zero, Confirm: "sha256:" + strings.Repeat("0", 64)}); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("incomplete report accepted", err)
		}
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || providerCalls.Load() != 0 || f.provider.calls.Load() != 2 || f.constructions.Load() != 2 {
		t.Fatal("incomplete read/choice side effects")
	}
}
