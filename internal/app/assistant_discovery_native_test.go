package app

import (
	"context"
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

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func selectedNativeFixture(t *testing.T) (selectedCourseFixture, config.Config, SelectedDiscoveryRunRequest) {
	t.Helper()
	f := setupSelectedCourse(t)
	base := withTestProvider(config.Defaults())
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	base.Provider.Admission = config.ProviderAdmissionOptional
	return f, base, nativeRequestForFixture(t, &f, base)
}

func nativeRequestForFixture(t *testing.T, f *selectedCourseFixture, base config.Config) SelectedDiscoveryRunRequest {
	t.Helper()
	stage, err := discoveryStageConfig(base, false)
	if err != nil {
		t.Fatal(err)
	}
	profile, fp, err := admissionProfile(stage)
	if err != nil {
		t.Fatal(err)
	}
	root, err := assistantRoot(f.scope.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := WorkspaceHash(root, stage)
	if err != nil {
		t.Fatal(err)
	}
	es, err := provider.OpenEvidenceStore(root, hash)
	if err != nil {
		t.Fatal(err)
	}
	ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
		Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved}, Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
	evidence, err := es.Append(&ev)
	if err != nil {
		t.Fatal(err)
	}
	decision := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evidence, Binding: provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: stage.Fingerprint()}, Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic native selected discovery"}
	if _, err = RecordMaintainerProviderAdmission(t.Context(), root, hash, decision, profile.Selection); err != nil {
		t.Fatal(err)
	}
	f.selection.StateDir = ""
	offline, err := f.svc.PreviewSelectedDiscoveryOffline(t.Context(), f.scope.StateDir, f.preview.Input.Trial, f.selection)
	if err != nil {
		t.Fatal(err)
	}
	q := DiscoverySendPlanRequest{Selection: f.selection, Trial: f.preview.Input.Trial, InputDigest: offline.InputDigest, ReviewDigest: offline.ReviewDigest}
	plan, err := f.svc.ReviewSelectedDiscoverySendPlan(t.Context(), f.scope.StateDir, q, &base, "configured")
	if err != nil || plan.Status != "reviewable" {
		t.Fatal(plan, err)
	}
	return SelectedDiscoveryRunRequest{DiscoverySendPlanRequest: q, PlanReviewDigest: plan.PlanReviewDigest, AllowSelectedMemory: true}
}

func TestNativeSelectedDiscoveryConsentExactAndCold(t *testing.T) {
	f, base, q := selectedNativeFixture(t)
	ctx, state := t.Context(), f.scope.StateDir
	loader := func() (*config.Config, string) { return &base, "configured" }
	before := followupStateSnapshot(t, state)
	cold, err := f.svc.ReadNativeDiscoveryStatus(ctx, state, f.preview.ID)
	if err != nil || cold.StudyID != f.preview.ID || cold.InputDigest != q.InputDigest || cold.State != "not_started" || cold.PlanReviewDigest != "" {
		t.Fatal(cold, err)
	}
	for _, edit := range []func(*SelectedDiscoveryRunRequest){
		func(v *SelectedDiscoveryRunRequest) { v.AllowSelectedMemory = false },
		func(v *SelectedDiscoveryRunRequest) { v.PlanReviewDigest = v.InputDigest },
		func(v *SelectedDiscoveryRunRequest) { v.PlanReviewDigest = v.ReviewDigest },
		func(v *SelectedDiscoveryRunRequest) { v.ReviewDigest = v.InputDigest },
		func(v *SelectedDiscoveryRunRequest) { v.Selection.CaseID = f.decoys[2].ID },
		func(v *SelectedDiscoveryRunRequest) { v.Selection.DecisionVersion++ },
	} {
		bad := q
		edit(&bad)
		if _, err = f.svc.confirmSelectedDiscovery(ctx, state, bad, loader); err == nil {
			t.Fatal("inexact/unauthorized native dispatch")
		}
	}
	changed := base
	changed.Provider.RequestTimeout = "31s"
	changedLoader := func() (*config.Config, string) { return &changed, "configured" }
	if _, err = f.svc.confirmSelectedDiscovery(ctx, state, q, changedLoader); err == nil {
		t.Fatal("stale plan accepted after timeout drift")
	}
	if *f.providerHits != 0 || len(f.model.requests) != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("invalid confirmations wrote state or constructed provider")
	}
	result, err := f.svc.confirmSelectedDiscovery(ctx, state, q, loader)
	if err != nil || result.State != "awaiting_choice" || result.StudyID != f.preview.ID || result.InputDigest != q.InputDigest || result.ReviewDigest != q.ReviewDigest || result.PlanReviewDigest != q.PlanReviewDigest || result.ReportDigest == "" || *f.providerHits != 2 || len(f.model.requests) != 2 {
		t.Fatal(result, err, *f.providerHits, len(f.model.requests))
	}
	assertNativeResourceUsage(t, result.Resources, 2, 1, 1)
	rawResources, err := json.Marshal(result.Resources)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range f.preview.Input.Evidence {
		if strings.Contains(string(rawResources), record.Text) || strings.Contains(string(rawResources), record.ID) || record.Source != "" && strings.Contains(string(rawResources), record.Source) {
			t.Fatal("resource summary leaked personal evidence")
		}
	}
	for _, r := range f.model.requests {
		b, err := json.Marshal(r)
		if err != nil || len(r.Tools) != 0 {
			t.Fatal(r, err)
		}
		for _, hidden := range f.decoys {
			if strings.Contains(string(b), hidden.ID) || strings.Contains(string(b), hidden.Text) {
				t.Fatal("unselected evidence sent")
			}
		}
	}
	same, err := f.svc.ReadNativeDiscoveryStatus(ctx, state, f.preview.ID)
	if err != nil || !reflect.DeepEqual(same, result) {
		t.Fatal(same, err)
	}
	if got, err := (Service{}).ReadNativeDiscoveryStatus(ctx, state, f.preview.ID); err == nil && (got.State == "awaiting_choice" || got.Resources != nil) {
		t.Fatal("production cold read credited synthetic model", got)
	}
	if _, err = f.svc.confirmSelectedDiscovery(ctx, state, q, loader); err == nil || len(f.model.requests) != 2 {
		t.Fatal("repeated native dispatch")
	}
}

func TestNativeSelectedDiscoverySecondLegStopsOnConfigDrift(t *testing.T) {
	f, base, q := selectedNativeFixture(t)
	f.model.afterFirst = func() { base.Provider.RequestTimeout = "35s" }
	loader := func() (*config.Config, string) { return &base, "configured" }
	result, err := f.svc.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader)
	if err != nil || result.State == "awaiting_choice" || result.PlanReviewDigest != q.PlanReviewDigest || len(f.model.requests) != 1 {
		t.Fatal(result, err, len(f.model.requests))
	}
	assertNativeResourceUsage(t, result.Resources, 1, 1, 1)
	cold, err := f.svc.ReadNativeDiscoveryStatus(t.Context(), f.scope.StateDir, f.preview.ID)
	if err != nil || !reflect.DeepEqual(cold, result) {
		t.Fatal(cold, err)
	}
	base.Provider.RequestTimeout = config.Defaults().Provider.RequestTimeout
	if _, err = f.svc.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader); err == nil || len(f.model.requests) != 1 {
		t.Fatal("partial claimed study reused")
	}
}

type nativeMissingUsageFixture struct {
	response string
	hits     int
}

func (p *nativeMissingUsageFixture) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.hits++
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: p.response}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}

func TestNativeSelectedDiscoveryMissingFirstUsageStopsAndForeignReceiptNotCredited(t *testing.T) {
	t.Run("missing_usage", func(t *testing.T) {
		f, base, q := selectedNativeFixture(t)
		fake := &nativeMissingUsageFixture{response: f.model.responses[0]}
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) { return fake, nil }}
		loader := func() (*config.Config, string) { return &base, "configured" }
		result, err := s.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader)
		if err != nil || result.State != "stopped" || result.Phase != "proposal_stopped" || fake.hits != 1 || result.ReportDigest != "" {
			t.Fatal(result, err, fake.hits)
		}
		assertNativeResourceUsage(t, result.Resources, 0, 0, 0)
		if _, err = s.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader); err == nil || fake.hits != 1 {
			t.Fatal("unknown usage caused retry")
		}
	})
	t.Run("foreign_legacy", func(t *testing.T) {
		f, base, q := selectedNativeFixture(t)
		req := f.request()
		req.Config = base
		report, err := f.svc.RunDiscovery(t.Context(), req)
		if err != nil || report.Phase != "awaiting_choice" {
			t.Fatal(err)
		}
		result, err := f.svc.ReadNativeDiscoveryStatus(t.Context(), f.scope.StateDir, f.preview.ID)
		if err != nil || result.State != "foreign_receipt" || result.PlanReviewDigest != "" || result.ReviewDigest != "" || result.ReportDigest != "" || result.Resources != nil {
			t.Fatal(result, err)
		}
		loader := func() (*config.Config, string) { return &base, "configured" }
		if _, err = f.svc.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader); err == nil || len(f.model.requests) != 2 {
			t.Fatal("legacy receipt ran again")
		}
	})
}

func TestNativeSelectedDiscoveryPlanRejectsUnsafeEndpointAndInsufficientCost(t *testing.T) {
	f, base, q := selectedNativeFixture(t)
	for _, tc := range []struct {
		edit   func(*config.Config)
		reason string
	}{
		{func(c *config.Config) { c.Provider.BaseURL = "http://provider.test/v1" }, "invalid_connector"},
		{func(c *config.Config) { c.Provider.BaseURL = "http://localhost:9999/v1" }, "invalid_connector"},
		{func(c *config.Config) {
			c.Budget.MaxCostUSD = .000001
			c.Pricing.InputTokenUSD = .001
			c.Pricing.OutputTokenUSD = .001
		}, "invalid_budget"},
	} {
		changed := base
		tc.edit(&changed)
		p, err := f.svc.ReviewSelectedDiscoverySendPlan(t.Context(), f.scope.StateDir, q.DiscoverySendPlanRequest, &changed, "configured")
		if err != nil || p.Status != "blocked" || p.Reason != tc.reason || p.PlanReviewDigest != "" {
			t.Fatal(p, err)
		}
	}
}

func TestNativeSelectedDiscoveryOptionalAdmissionRevocationStopsSecondLeg(t *testing.T) {
	f, base, q := selectedNativeFixture(t)
	f.model.afterFirst = func() {
		cfg, err := discoveryStageConfig(base, false)
		if err != nil {
			t.Fatal(err)
		}
		profile, fp, err := admissionProfile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		root, err := assistantRoot(f.scope.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := WorkspaceHash(root, cfg)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := readProviderAdmissionPartitionPinned(root, hash, fp)
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		head := rows[0]
		d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: head.EvidenceFingerprint, Binding: head.Binding, Decision: provider.DecisionRejected, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic revocation", SupersedesDecisionFingerprint: head.DecisionFingerprint}
		if _, err = RecordMaintainerProviderAdmission(t.Context(), root, hash, d, profile.Selection); err != nil {
			t.Fatal(err)
		}
	}
	loader := func() (*config.Config, string) { return &base, "configured" }
	result, err := f.svc.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader)
	if err != nil || result.State == "awaiting_choice" || result.ReportDigest != "" || len(f.model.requests) != 1 || *f.providerHits != 1 {
		t.Fatal(result, err, len(f.model.requests), *f.providerHits)
	}
	assertNativeResourceUsage(t, result.Resources, 1, 1, 1)
	blocked, err := f.svc.ReviewSelectedDiscoverySendPlan(t.Context(), f.scope.StateDir, q.DiscoverySendPlanRequest, &base, "configured")
	if err != nil || blocked.Status != "blocked" || blocked.AdmissionState != "rejected" {
		t.Fatal(blocked, err)
	}
}

func TestNativeSelectedDiscoveryTwoActualLoopbackRequests(t *testing.T) {
	f := setupSelectedCourse(t)
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ordinal := int(count.Add(1))
		b, err := io.ReadAll(r.Body)
		if err != nil || ordinal > 2 || !strictAssistantProbeWireCap(config.ProtocolOpenAIChatCompletions, b, 2048) {
			t.Error("unexpected physical request or budget", ordinal, err)
			w.WriteHeader(400)
			return
		}
		for _, hidden := range f.decoys {
			if strings.Contains(string(b), hidden.ID) || strings.Contains(string(b), hidden.Text) {
				t.Error("unselected record leaked")
			}
		}
		var body struct {
			Model    string            `json:"model"`
			Messages []ports.Message   `json:"messages"`
			Tools    []json.RawMessage `json:"tools"`
		}
		if json.Unmarshal(b, &body) != nil || len(body.Messages) != 2 || len(body.Tools) != 0 {
			t.Error("unexpected request material")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		data, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"content": f.model.responses[ordinal-1]}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 20 + (ordinal-1)*10, "completion_tokens": 11 + (ordinal-1)*2, "total_tokens": 31 + (ordinal-1)*12}})
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
	}))
	defer server.Close()
	base := assistantProbeLoopbackConfig(t, server.URL, config.ProtocolOpenAIChatCompletions)
	base.Provider.Admission = config.ProviderAdmissionOptional
	q := nativeRequestForFixture(t, &f, base)
	s := Service{}
	loader := func() (*config.Config, string) { return &base, "configured" }
	out, err := s.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader)
	if err != nil || out.State != "awaiting_choice" || out.ReportDigest == "" || count.Load() != 2 {
		t.Fatal(out, err, count.Load())
	}
	if u := out.Resources; u == nil || u.VerifiedStageCount != 2 || len(u.Stages) != 2 || u.TotalInputTokens == nil || *u.TotalInputTokens != 50 || u.TotalOutputTokens == nil || *u.TotalOutputTokens != 24 || u.TotalTokens == nil || *u.TotalTokens != 74 ||
		u.Stages[0].ActualInputTokens == nil || *u.Stages[0].ActualInputTokens != 20 || u.Stages[0].ActualOutputTokens == nil || *u.Stages[0].ActualOutputTokens != 11 ||
		u.Stages[1].ActualInputTokens == nil || *u.Stages[1].ActualInputTokens != 30 || u.Stages[1].ActualOutputTokens == nil || *u.Stages[1].ActualOutputTokens != 13 {
		t.Fatal(u)
	}
	cold, err := (Service{}).ReadNativeDiscoveryStatus(t.Context(), f.scope.StateDir, f.preview.ID)
	if err != nil || !reflect.DeepEqual(cold, out) || count.Load() != 2 {
		t.Fatal(cold, err, count.Load())
	}
	if _, err = s.confirmSelectedDiscovery(t.Context(), f.scope.StateDir, q, loader); err == nil || count.Load() != 2 {
		t.Fatal("native repeated physical send")
	}
	// A lost physical observation must not be converted to zero usage or a
	// complete resource total. The unaffected first stage remains auditable.
	report, err := s.DiscoveryHistory(t.Context(), f.scope.StateDir, f.preview.ID)
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := json.Marshal(report)
	if err != nil || strings.Contains(string(serialized), `"resources"`) || strings.Contains(string(serialized), `"nativeResources"`) || report.Digest != out.ReportDigest {
		t.Fatal("derived resources changed original report", err)
	}
	before := followupStateSnapshot(t, f.scope.StateDir)
	reread, err := s.ReadNativeDiscoveryStatus(t.Context(), f.scope.StateDir, f.preview.ID)
	if err != nil || !reflect.DeepEqual(reread, out) || !reflect.DeepEqual(before, followupStateSnapshot(t, f.scope.StateDir)) {
		t.Fatal("resource cold read mutated originals", reread, err)
	}
	root, err := assistantRoot(f.scope.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	dir, _, err := assistantStorage(root, report.Reviewer.Session)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, modelSendsDir, "*.http.json"))
	if err != nil || len(paths) != 1 {
		t.Fatal(paths, err)
	}
	if err = os.Remove(paths[0]); err != nil {
		t.Fatal(err)
	}
	partial, err := s.ReadNativeDiscoveryStatus(t.Context(), f.scope.StateDir, f.preview.ID)
	if err != nil || partial.State != "unconfirmed" || partial.ReportDigest != "" {
		t.Fatal(partial, err)
	}
	assertNativeResourceUsage(t, partial.Resources, 1, 20, 11)
}

func assertNativeResourceUsage(t *testing.T, r *DiscoveryNativeResources, known, input, output int) {
	t.Helper()
	if r == nil || r.VerifiedStageCount != known || r.CostStatus != "unknown" || len(r.Stages) != 2 {
		t.Fatal(r)
	}
	for i, stage := range r.Stages {
		if stage.Ordinal != i+1 || stage.RoleID != []string{"discovery-planner", "discovery-reviewer"}[i] || stage.InputTokenCap <= 0 || stage.OutputTokenCap <= 0 {
			t.Fatal(stage)
		}
		if i < known {
			if stage.UsageStatus != "verified" || stage.ActualInputTokens == nil || *stage.ActualInputTokens != input || stage.ActualOutputTokens == nil || *stage.ActualOutputTokens != output || stage.ActualTotalTokens == nil || *stage.ActualTotalTokens != input+output || stage.RequestElapsedMS == nil || *stage.RequestElapsedMS < 0 {
				t.Fatal(stage)
			}
		} else if stage.UsageStatus != "unknown" || stage.ActualInputTokens != nil || stage.ActualOutputTokens != nil || stage.ActualTotalTokens != nil || stage.RequestElapsedMS != nil {
			t.Fatal(stage)
		}
	}
	if known == 2 {
		if r.TotalInputTokens == nil || *r.TotalInputTokens != 2*input || r.TotalOutputTokens == nil || *r.TotalOutputTokens != 2*output || r.TotalTokens == nil || *r.TotalTokens != 2*(input+output) {
			t.Fatal(r)
		}
	} else if r.TotalInputTokens != nil || r.TotalOutputTokens != nil || r.TotalTokens != nil {
		t.Fatal("unknown stage totaled as zero", r)
	}
}

func TestNativeSelectedDiscoveryRequestElapsedOnlyKnownClock(t *testing.T) {
	start := time.Now().UTC()
	for _, tc := range []struct {
		end   time.Time
		known bool
		ms    int64
	}{
		{start, true, 0}, {start.Add(137 * time.Millisecond), true, 137}, {start.Add(-time.Second), false, 0}, {time.Time{}, false, 0}, {start.Add(25 * time.Hour), false, 0},
	} {
		got := nativeDiscoveryElapsedMS(start, tc.end)
		if tc.known && (got == nil || *got != tc.ms) || !tc.known && got != nil {
			t.Fatal(tc, got)
		}
	}
	if nativeDiscoveryElapsedMS(time.Time{}, start) != nil {
		t.Fatal("unknown start treated as known")
	}
}
