package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func TestDiscoverySendPlanReadOnlyAndBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		hits := 0
		svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			hits++
			return nil, errors.New("must not construct provider")
		}}
		offline, err := svc.PreviewSelectedDiscoveryOffline(ctx, scope.StateDir, "send-plan", q)
		if err != nil {
			t.Fatal(err)
		}
		req := DiscoverySendPlanRequest{Selection: q, Trial: "send-plan", InputDigest: offline.InputDigest, ReviewDigest: offline.ReviewDigest}
		before := followupStateSnapshot(t, scope.StateDir)
		for _, reason := range []string{"missing_connector", "invalid_connector"} {
			p, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, nil, reason)
			if err != nil || p.Status != "blocked" || p.Reason != reason || p.ConnectorConfigured || p.PlanReviewDigest != "" || p.Stages == nil || len(p.Stages) != 0 || p.CredentialStatus != "not_checked" {
				t.Fatal(p, err)
			}
		}
		base := withTestProvider(config.Defaults())
		base.Provider.Admission = config.ProviderAdmissionRequired
		for _, edit := range []func(*config.Config){
			func(c *config.Config) { c.Provider.BaseURL = "https://account:password@provider.test/v1" },
			func(c *config.Config) { c.Provider.BaseURL = "https://provider.test/v1?secret=value" },
			func(c *config.Config) { c.Provider.Model = "bad\u202evalue" },
		} {
			bad := base
			edit(&bad)
			p, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &bad, "configured")
			if err != nil || p.Status != "blocked" || p.Reason != "invalid_connector" || p.PlanReviewDigest != "" || p.Model != "" || p.EndpointOrigin != "" {
				t.Fatal(p, err)
			}
		}
		bad := base
		bad.Budget.MaxTurns = 1
		p, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &bad, "configured")
		if err != nil || p.Status != "blocked" || p.Reason != "invalid_budget" {
			t.Fatal(p, err)
		}
		bad = base
		bad.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true, MaxOutputTokens: 1200}
		p, err = svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &bad, "configured")
		if err != nil || p.Status != "blocked" || p.Reason != "invalid_budget" || len(p.Stages) != 0 {
			t.Fatal("wire cap beyond declared capability", p, err)
		}
		p, err = svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &base, "configured")
		if err != nil || p.Status != "blocked" || p.Reason != "admission_required" || p.AdmissionState != "missing" || !p.ConnectorConfigured || p.EndpointOrigin != "https://provider.test" || len(p.Stages) != 2 || p.TotalOutputTokenBudget != 8000 || p.TotalEffectiveOutputCap != 8000 {
			t.Fatal(p, err)
		}
		optional := base
		optional.Provider.Admission = config.ProviderAdmissionOptional
		if v, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &optional, "configured"); err != nil || v.AdmissionMode != "optional" || v.AdmissionState != "missing" || v.Status != "blocked" {
			t.Fatal(v, err)
		}
		bad = base
		bad.Budget.MaxCostUSD = math.NaN()
		if v, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &bad, "configured"); err != nil || v.Reason != "invalid_budget" {
			t.Fatal(v, err)
		}
		for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses, config.ProtocolGeminiGenerate} {
			c := base
			c.Provider.Protocol = protocol
			limit := 1234
			c.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &limit}
			v, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &c, "configured")
			if err != nil || v.Protocol != protocol || v.Reason != "admission_required" || v.TotalEffectiveOutputCap != 2468 || len(v.Stages) != 2 {
				t.Fatal(protocol, v, err)
			}
		}
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "/v1") || strings.Contains(string(raw), base.Provider.APIKeyEnv) || strings.Contains(string(raw), scope.StateDir) {
			t.Fatal("private connector details leaked")
		}
		badReq := req
		badReq.ReviewDigest = offline.InputDigest
		if p, err = svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, badReq, &base, "configured"); err == nil || !reflect.DeepEqual(p, DiscoverySendPlan{}) {
			t.Fatal(p, err)
		}
		if hits != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("read-only plan constructed provider or wrote state")
		}
	})
}

func TestDiscoverySendPlanEffectiveBudgetAndAdmissionBinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		hits := 0
		svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			hits++
			return nil, errors.New("must not construct provider")
		}}
		offline, err := svc.PreviewSelectedDiscoveryOffline(ctx, scope.StateDir, "budget", q)
		if err != nil {
			t.Fatal(err)
		}
		req := DiscoverySendPlanRequest{Selection: q, Trial: "budget", InputDigest: offline.InputDigest, ReviewDigest: offline.ReviewDigest}
		base := withTestProvider(config.Defaults())
		base.Provider.Admission = config.ProviderAdmissionRequired
		cap := 1500
		base.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &cap}
		base.Budget.MaxCostUSD = 2
		base.Pricing.InputTokenUSD, base.Pricing.OutputTokenUSD = 0.000002, 0.000003
		stage, err := discoveryStageConfig(base, false)
		if err != nil {
			t.Fatal(err)
		}
		profile, fp, err := admissionProfile(stage)
		if err != nil {
			t.Fatal(err)
		}
		root, err := assistantRoot(scope.StateDir)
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
		evidence := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
			Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripSkipped, ModelRevisionState: provider.StateNotObserved},
			Outcome:      provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
		evidenceFP, err := es.Append(&evidence)
		if err != nil {
			t.Fatal(err)
		}
		ds, err := provider.OpenDecisionStore(root, hash)
		if err != nil {
			t.Fatal(err)
		}
		appendHead := func(decision, supersedes string) string {
			t.Helper()
			time.Sleep(time.Second)
			d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evidenceFP, Binding: provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: stage.Fingerprint()}, Decision: decision, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic local fixture", SupersedesDecisionFingerprint: supersedes}
			got, err := ds.Append(&d)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		head := appendHead(provider.DecisionAdmitted, "")
		before := followupStateSnapshot(t, scope.StateDir)
		p, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &base, "configured")
		if err != nil || p.Status != "reviewable" || p.AdmissionState != "admitted" || p.PlanReviewDigest == "" || p.PlanReviewDigest == offline.ReviewDigest || p.TotalInputTokenBudget != 48000 || p.TotalOutputTokenBudget != 8000 || p.TotalEffectiveOutputCap != 3000 || p.TotalMaxCostUSD != 2 || len(p.Stages) != 2 {
			t.Fatal(p, err)
		}
		for i, stage := range p.Stages {
			if stage.RoleID != []string{"discovery-planner", "discovery-reviewer"}[i] || stage.MaxTurns != 1 || stage.InputTokenBudget != 24000 || stage.OutputTokenBudget != 4000 || stage.EffectiveOutputCap != 1500 || stage.GenerationMaxOutputTokens != 1500 || stage.Tools != 0 || stage.MaxCostUSD != 1 {
				t.Fatal(stage)
			}
		}
		fresh, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &base, "configured")
		if err != nil || !reflect.DeepEqual(fresh, p) {
			t.Fatal(fresh, err)
		}
		ordinary, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, req.Trial, q)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(p)
		if err != nil || strings.Contains(string(raw), ordinary.ConfirmDigest) || strings.Contains(string(raw), evidenceFP) || strings.Contains(string(raw), head) {
			t.Fatal("send-plan exposes raw token/evidence internals", err)
		}
		if _, err = svc.RunDiscovery(ctx, DiscoveryRequest{StateDir: scope.StateDir, Trial: req.Trial, Confirm: p.PlanReviewDigest, AllowMemory: true, Selection: &q, Config: base}); err == nil || hits != 0 {
			t.Fatal("static plan digest became send authority", err, hits)
		}
		smaller := base
		smaller.Budget.MaxOutputTokens = 2500
		next, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &smaller, "configured")
		if err != nil || next.Status != "reviewable" || next.TotalEffectiveOutputCap != 2500 || next.PlanReviewDigest == p.PlanReviewDigest {
			t.Fatal(next, err)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("preflight changed persisted state")
		}
		changed := base
		limit := 1000
		changed.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &limit}
		blocked, err := svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &changed, "configured")
		if err != nil || blocked.Status != "blocked" || blocked.AdmissionState != "missing" || blocked.TotalEffectiveOutputCap != 2000 {
			t.Fatal(blocked, err)
		}
		changedStage, err := discoveryStageConfig(changed, false)
		if err != nil {
			t.Fatal(err)
		}
		_, changedFP, err := admissionProfile(changedStage)
		if err != nil || changedFP == fp {
			t.Fatal(changedFP, err)
		}
		d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evidenceFP, Binding: provider.AdmissionBinding{RequestProfileFingerprint: changedFP, ConfigFingerprint: changedStage.Fingerprint()}, Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic changed generation"}
		if _, err = ds.Append(&d); err != nil {
			t.Fatal(err)
		}
		next, err = svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &changed, "configured")
		if err != nil || next.Status != "reviewable" || next.TotalEffectiveOutputCap != 2000 || next.PlanReviewDigest == p.PlanReviewDigest {
			t.Fatal(next, err)
		}
		head = appendHead(provider.DecisionAdmitted, head)
		next, err = svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &base, "configured")
		if err != nil || next.Status != "reviewable" || next.PlanReviewDigest == p.PlanReviewDigest {
			t.Fatal("admission identity not bound", next, err)
		}
		head = appendHead(provider.DecisionRejected, head)
		blocked, err = svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &base, "configured")
		if err != nil || blocked.Status != "blocked" || blocked.Reason != "admission_required" || blocked.AdmissionState != "rejected" || blocked.PlanReviewDigest != "" || hits != 0 {
			t.Fatal(blocked, err)
		}
		appendHead(provider.DecisionAdmitted, head)
		// Damage only the isolated synthetic evidence file, not the real user library.
		files := 0
		if err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() && filepath.Base(filepath.Dir(path)) == "evidence" && strings.Contains(entry.Name(), strings.TrimPrefix(evidenceFP, "sha256:")) {
				files++
				return os.WriteFile(path, []byte("invalid synthetic admission evidence"), 0600)
			}
			return nil
		}); err != nil || files != 1 {
			t.Fatal(files, err)
		}
		blocked, err = svc.ReviewSelectedDiscoverySendPlan(ctx, scope.StateDir, req, &base, "configured")
		if err != nil || blocked.Status != "blocked" || blocked.Reason != "admission_invalid" || blocked.AdmissionState != "invalid" || blocked.PlanReviewDigest != "" {
			t.Fatal(blocked, err)
		}
	})
}
