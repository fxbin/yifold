package desktop

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/credential"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

const fixtureSendPlanRef = "YIFOLD_NATIVE_SEND_PLAN_FIXTURE_KEY"
const fixtureSendPlanEndpoint = "https://provider.test:8443/PRIVATE_FIXTURE_PATH"
const fixtureSendPlanModel = "native-plan-fixture-model"

func TestNativeDiscoverySendPlanDTOPrivacy(t *testing.T) {
	typ := reflect.TypeOf(NativeDiscoverySendPlanRequest{})
	if typ.NumField() != 3 {
		t.Fatal("unexpected send plan input fields", typ)
	}
	for _, name := range []string{"NativeSelectedDiscoveryPreviewRequest", "InputDigest", "ReviewDigest"} {
		if _, ok := typ.FieldByName(name); !ok {
			t.Fatal("missing exact field", name)
		}
	}
	m, ok := reflect.TypeOf((*Service)(nil)).MethodByName("ReviewSelectedDiscoverySendPlanNative")
	if !ok || m.Type.NumIn() != 3 || m.Type.NumOut() != 2 {
		t.Fatal("widened bridge signature")
	}
	for _, forbidden := range []string{"Config", "StateDir", "Workspace", "APIKey", "APIKeyEnv", "CredentialRef", "BaseURL", "Confirm", "ProviderConfig", "Input", "Evidence"} {
		if _, ok := reflect.TypeOf(app.DiscoverySendPlan{}).FieldByName(forbidden); ok {
			t.Fatal("plan leaks config/secret/authority or body", forbidden)
		}
	}
}

func requireNativeDiscoverySendPlanDenied(t *testing.T, svc *Service, q NativeDiscoverySendPlanRequest) {
	t.Helper()
	c, cancel := context.WithCancel(t.Context())
	cancel()
	for _, ctx := range []context.Context{t.Context(), c} {
		v, e := svc.ReviewSelectedDiscoverySendPlanNative(ctx, q)
		if e == nil || !strings.Contains(e.Error(), "原生") || !zeroNativeSignalResult(v) {
			t.Fatal("server reached native send plan", e)
		}
	}
}

func TestNativeDiscoverySendPlanServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-a-directory")
	if e := os.WriteFile(bad, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, bad)
	}
	v := uint64(1)
	q := NativeDiscoverySendPlanRequest{NativeSelectedDiscoveryPreviewRequest: NativeSelectedDiscoveryPreviewRequest{NativeDiscoverySelectionChoicesRequest: NativeDiscoverySelectionChoicesRequest{NativeSignalReviewRequest: NativeSignalReviewRequest{ID: "synthetic", Revision: 1, IntentID: "synthetic", ConstraintID: "synthetic", SignalID: "synthetic"}, DecisionVersion: &v}, Trial: "synthetic", CaseID: "synthetic", CounterexampleID: "synthetic"}, InputDigest: "sha256:" + strings.Repeat("0", 64), ReviewDigest: "sha256:" + strings.Repeat("1", 64)}
	before := nativeSignalTree(t, home)
	requireNativeDiscoverySendPlanDenied(t, &Service{}, q)
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server wrote isolated state")
	}
}

// No real environment credential or model. Only dedicated synthetic names are queried/set;
// known AGENT_* non-secret metadata overrides are blanked to isolate the user config fixture.
func seedNativeDiscoverySendPlan(t *testing.T) (nativeSelectedDiscoveryFixture, NativeDiscoverySendPlanRequest) {
	t.Helper()
	for _, name := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD", fixtureSendPlanRef} {
		t.Setenv(name, "")
	}
	f := seedNativeSelectedDiscovery(t)
	saveNativeSelectedDecision(t, f, f.review, "follow_up", 0, time.Now().Add(30*time.Minute))
	r := nativeSelectedRequest(f, 1)
	selection := app.DiscoverySelection{SignalReviewRequest: app.SignalReviewRequest{ID: r.ID, Revision: r.Revision, IntentID: r.IntentID, ConstraintID: r.ConstraintID, SignalID: r.SignalID}, DecisionVersion: *r.DecisionVersion, CaseID: r.CaseID, CounterexampleID: r.CounterexampleID}
	p, e := (app.Service{}).PreviewSelectedDiscoveryOffline(t.Context(), f.state, r.Trial, selection)
	if e != nil || p.InputDigest == "" || p.ReviewDigest == "" {
		t.Fatal(p, e)
	}
	return f, NativeDiscoverySendPlanRequest{NativeSelectedDiscoveryPreviewRequest: r, InputDigest: p.InputDigest, ReviewDigest: p.ReviewDigest}
}

func nativeDiscoverySendPlanConfig(t *testing.T, f nativeSelectedDiscoveryFixture, admission, endpoint, model string, generation, turns, output int) string {
	t.Helper()
	path, e := config.UserConfigPath()
	if e != nil {
		t.Fatal(e)
	}
	rel, e := filepath.Rel(f.home, path)
	if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("config escaped isolated HOME", e)
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	gen := ""
	if generation != 0 {
		gen = fmt.Sprintf("  generation:\n    max_output_tokens: %d\n", generation)
	}
	text := fmt.Sprintf(`version: 2
provider:
  id: custom
  protocol: openai-chat-completions
  base_url: %q
  model: %q
  api_key_env: %s
  admission: %s
  request_timeout: 30s
  capability:
    tool_calls: true
    streaming_usage: true
    context_window_tokens: 100000
    max_output_tokens: 20000
%sbudget:
  max_turns: %d
  max_input_tokens: 60002
  max_output_tokens: %d
  max_wall_time: 5m
  max_cost_usd: 0.2
pricing:
  input_token_usd: 0.000001
  output_token_usd: 0.000002
`, endpoint, model, fixtureSendPlanRef, admission, gen, turns, output)
	if e = os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}

// Write real local content-addressed evidence and use the existing explicit admission service.
// This is solely synthetic fixture data, not actual probe results or an observation of an external provider.
func admitNativeDiscoverySendPlan(t *testing.T, f nativeSelectedDiscoveryFixture, path string) (string, string, provider.ProviderAdmissionDecision) {
	t.Helper()
	base, e := config.LoadAssistantBase(path)
	if e != nil {
		t.Fatal(e)
	}
	base.Budget.MaxInputTokens /= 2
	base.Budget.MaxOutputTokens /= 2
	base.Budget.MaxCostUSD /= 2
	base.Budget.MaxTurns = 1
	root := filepath.Join(f.state, "assistant-v1")
	hash, e := app.WorkspaceHash(root, config.Defaults())
	if e != nil {
		t.Fatal(e)
	}
	evidenceStore, e := provider.OpenEvidenceStore(root, hash)
	if e != nil {
		t.Fatal(e)
	}
	var result provider.ProviderAdmissionDecision
	seen := map[string]bool{}
	for _, review := range []bool{false, true} {
		cfg, e := app.AssistantConfig(base, assistant.DiscoveryRole(review))
		if e != nil {
			t.Fatal(e)
		}
		profile, e := provider.ResolveResolvedProfile(provider.ResolvedFacts{Selection: provider.SelectionFacts{ProviderID: cfg.Provider.ID, Model: cfg.Provider.Model, BaseURL: cfg.Provider.BaseURL, Protocol: cfg.Provider.Protocol}, Capability: config.ProviderCapabilityDeclaration(cfg), Generation: config.ProviderGenerationDeclaration(cfg), CredentialRef: cfg.Provider.APIKeyEnv})
		if e != nil {
			t.Fatal(e)
		}
		fp, e := profile.Fingerprint()
		if e != nil {
			t.Fatal(e)
		}
		if seen[fp] {
			continue
		}
		seen[fp] = true
		// Old (but structurally valid) evidence is not automatically expired by the existing gate.
		ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion, Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved}, Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC().Add(-24 * time.Hour)}
		ef, e := evidenceStore.Append(&ev)
		if e != nil {
			t.Fatal(e)
		}
		receipt, e := (app.Service{}).ConfirmProviderAdmission(t.Context(), app.ConfirmProviderAdmissionOptions{Workspace: root, StateDir: root, Config: cfg, ConfigFingerprint: cfg.Fingerprint(), RequestProfileFingerprint: fp, EvidenceFingerprint: ef, Reason: "synthetic offline plan fixture only"})
		if e != nil {
			t.Fatal(e)
		}
		store, e := provider.OpenDecisionStoreReadOnly(root, hash)
		if e != nil {
			t.Fatal(e)
		}
		partition, e := store.ListPartition(fp)
		if e != nil || len(partition) != 1 || partition[0].DecisionFingerprint != receipt {
			t.Fatal("missing actual local admission", e)
		}
		result = partition[0]
	}
	if len(seen) != 1 {
		t.Fatal("fixture unexpectedly has separate provider profiles")
	}
	return root, hash, result
}

func TestNativeDiscoverySendPlanPrivacy(t *testing.T) {
	f, q := seedNativeDiscoverySendPlan(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	before := nativeSignalTree(t, f.home)
	if !nativeAttentionEnabled {
		requireNativeDiscoverySendPlanDenied(t, svc, q)
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("server side effect")
		}
		return
	}
	noChange := func() {
		t.Helper()
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 || os.Getenv(fixtureSendPlanRef) != "" {
			t.Fatal("plan touched state, credential env or provider")
		}
	}
	read := func() app.DiscoverySendPlan {
		t.Helper()
		v, e := svc.ReviewSelectedDiscoverySendPlanNative(ctx, q)
		if e != nil {
			t.Fatal(e)
		}
		if v.ID != "study_"+strings.TrimPrefix(q.InputDigest, "sha256:") || v.MandateID != q.ID || v.Revision != q.Revision || v.DecisionVersion != *q.DecisionVersion || v.InputDigest != q.InputDigest || v.ReviewDigest != q.ReviewDigest || v.CredentialStatus != "not_checked" {
			t.Fatal("plan scope mismatch", v)
		}
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		for _, forbidden := range []string{fixtureSendPlanRef, "PRIVATE_FIXTURE_PATH", "PRIVATE_FAKE_CREDENTIAL_CONTENT", f.home, f.caseRow.Text, f.caseRow.Source, "confirm_digest"} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatal("unexpected endpoint path/credential/selected body exposure", forbidden)
			}
		}
		noChange()
		return v
	}
	blocked := func(configured bool) app.DiscoverySendPlan {
		t.Helper()
		v := read()
		if v.Status != "blocked" || v.ConnectorConfigured != configured || v.Reason == "" || v.PlanReviewDigest != "" {
			t.Fatal("not blocked", v)
		}
		return v
	}
	missing := blocked(false)
	if missing.Reason != "missing_connector" {
		t.Fatal(missing)
	}
	// Even valid-looking env metadata does not substitute for an explicit user config file.
	t.Setenv("AGENT_BASE_URL", fixtureSendPlanEndpoint)
	t.Setenv("AGENT_MODEL", fixtureSendPlanModel)
	missing = blocked(false)
	if missing.Reason != "missing_connector" {
		t.Fatal(missing)
	}
	t.Setenv("AGENT_BASE_URL", "")
	t.Setenv("AGENT_MODEL", "")
	path := nativeDiscoverySendPlanConfig(t, f, "required", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 10001)
	// The new actual-dispatch review must fit its conservative complete
	// two-role cap at configured prices, not merely show a nonzero cost field.
	affordable, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(strings.Replace(string(affordable), "max_cost_usd: 0.2", "max_cost_usd: 0.02", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	before = nativeSignalTree(t, f.home)
	if low := blocked(true); low.Reason != "invalid_budget" {
		t.Fatal("insufficient full budget was not blocked", low)
	}
	if err = os.WriteFile(path, affordable, 0600); err != nil {
		t.Fatal(err)
	}
	before = nativeSignalTree(t, f.home)
	unadmitted := blocked(true)
	if unadmitted.AdmissionMode != "required" || unadmitted.AdmissionState != "missing" || unadmitted.Reason != "admission_required" {
		t.Fatal(unadmitted)
	}
	// Invalid/missing local credentials do not make static plan verification read credentials or probe.
	keys, e := credential.UserKeysPath()
	if e != nil || filepath.Dir(keys) != filepath.Dir(path) {
		t.Fatal("unexpected isolated key path", e)
	}
	if e = os.WriteFile(keys, []byte("PRIVATE_FAKE_CREDENTIAL_CONTENT\n"), 0600); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	blocked(true)
	path = nativeDiscoverySendPlanConfig(t, f, "optional", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 10001)
	before = nativeSignalTree(t, f.home)
	optional := blocked(true)
	if optional.AdmissionMode != "optional" || optional.AdmissionState != "missing" || optional.Reason != "admission_required" {
		t.Fatal(optional)
	}
	path = nativeDiscoverySendPlanConfig(t, f, "required", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 10001)
	root, hash, head := admitNativeDiscoverySendPlan(t, f, path)
	before = nativeSignalTree(t, f.home)
	ready := read()
	endpoint, e := contract.BaseURLIdentityDigest(fixtureSendPlanEndpoint)
	if e != nil || ready.Status != "reviewable" || !ready.ConnectorConfigured || ready.ProviderID != "custom" || ready.Model != fixtureSendPlanModel || ready.Protocol != config.ProtocolOpenAIChatCompletions || ready.EndpointOrigin != "https://provider.test:8443" || ready.EndpointDigest != endpoint || ready.AdmissionMode != "required" || ready.AdmissionState != "admitted" || !contract.ValidEvidenceDigest(ready.PlanReviewDigest) || ready.PlanReviewDigest == q.InputDigest || ready.PlanReviewDigest == q.ReviewDigest {
		t.Fatal("admitted plan projection mismatch", ready, e)
	}
	cli, e := (app.Service{}).PreviewSelectedDiscovery(ctx, f.state, q.Trial, app.DiscoverySelection{SignalReviewRequest: app.SignalReviewRequest{ID: q.ID, Revision: q.Revision, IntentID: q.IntentID, ConstraintID: q.ConstraintID, SignalID: q.SignalID}, DecisionVersion: *q.DecisionVersion, CaseID: q.CaseID, CounterexampleID: q.CounterexampleID})
	if e != nil || ready.PlanReviewDigest == cli.ConfirmDigest {
		t.Fatal("static plan digest is not domain-separated from explicit CLI sender", e)
	}
	// Parse JSON to independently assert the public, actual derived budgets after halves and caps.
	raw, e := json.Marshal(ready)
	if e != nil {
		t.Fatal(e)
	}
	var public struct {
		Stages []struct {
			RoleID       string          `json:"role_id"`
			MaxTurns     int             `json:"max_turns"`
			InputBudget  int             `json:"input_token_budget"`
			OutputBudget int             `json:"output_token_budget"`
			Generation   *int            `json:"generation_max_output_tokens"`
			Effective    int             `json:"effective_output_cap"`
			Wall         string          `json:"max_wall_time"`
			Cost         float64         `json:"max_cost_usd"`
			Tools        json.RawMessage `json:"tools"`
		} `json:"stages"`
		InputTotal     int     `json:"total_input_token_budget"`
		OutputTotal    int     `json:"total_output_token_budget"`
		EffectiveTotal int     `json:"total_effective_output_cap"`
		Wall           string  `json:"outer_max_wall_time"`
		Cost           float64 `json:"total_max_cost_usd"`
	}
	if e = json.Unmarshal(raw, &public); e != nil {
		t.Fatal(e)
	}
	if len(public.Stages) != 2 || public.InputTotal != 48000 || public.OutputTotal != 8000 || public.EffectiveTotal != 3200 || public.Wall != "5m0s" || public.Cost != 0.2 {
		t.Fatal("aggregate bounds mismatch", string(raw))
	}
	for i, s := range public.Stages {
		role := assistant.DiscoveryRole(i == 1)
		if s.RoleID != role.ID || s.MaxTurns != 1 || s.InputBudget != 24000 || s.OutputBudget != 4000 || s.Generation == nil || *s.Generation != 1600 || s.Effective != 1600 || s.Wall != "3m0s" || s.Cost != 0.1 || (string(s.Tools) != "[]" && string(s.Tools) != "0" && string(s.Tools) != "false") {
			t.Fatal("actual tool-free per-role plan mismatch", string(raw))
		}
	}
	cold := nativeSignalTestBridge(t, &calls)
	r, e := cold.ReviewSelectedDiscoverySendPlanNative(ctx, q)
	if e != nil || !reflect.DeepEqual(r, ready) {
		t.Fatal("cold static review drift", r, e)
	}
	noChange()
	// Config changes invalidate the admission binding; budget-only change still requires a new plan digest.
	path = nativeDiscoverySendPlanConfig(t, f, "required", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 3001)
	before = nativeSignalTree(t, f.home)
	clamped := read()
	if clamped.Status != "reviewable" || clamped.PlanReviewDigest == ready.PlanReviewDigest || clamped.TotalOutputTokenBudget != 3000 || clamped.TotalEffectiveOutputCap != 3000 || len(clamped.Stages) != 2 {
		t.Fatal("remaining output bound not reflected", clamped)
	}
	for _, stage := range clamped.Stages {
		if stage.GenerationMaxOutputTokens != 1600 || stage.OutputTokenBudget != 1500 || stage.EffectiveOutputCap != 1500 {
			t.Fatal("wire-bound minimum mismatch", stage)
		}
	}
	path = nativeDiscoverySendPlanConfig(t, f, "required", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 8001)
	before = nativeSignalTree(t, f.home)
	// Explicit time budget drift (request path unchanged, same binding); read must show newly bounded stages rather than stale digest.
	content, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	content = []byte(strings.Replace(string(content), "max_wall_time: 5m", "max_wall_time: 2m", 1))
	if e = os.WriteFile(path, content, 0600); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	changed := read()
	if changed.Status != "reviewable" || changed.PlanReviewDigest == ready.PlanReviewDigest {
		t.Fatal("plan digest ignored current budget drift", changed)
	}
	// Optional is reviewable only because the same actual chain head is already admitted.
	nativeDiscoverySendPlanConfig(t, f, "optional", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 10001)
	before = nativeSignalTree(t, f.home)
	optionalAdmitted := read()
	if optionalAdmitted.Status != "reviewable" || optionalAdmitted.AdmissionMode != "optional" || optionalAdmitted.AdmissionState != "admitted" || optionalAdmitted.PlanReviewDigest == ready.PlanReviewDigest {
		t.Fatal("admitted optional plan mismatch", optionalAdmitted)
	}
	// With an admitted separate profile and no explicit generation cap, the core transport remaining budget still supplies the bound.
	noGenerationPath := nativeDiscoverySendPlanConfig(t, f, "required", fixtureSendPlanEndpoint, fixtureSendPlanModel, 0, 9, 10001)
	admitNativeDiscoverySendPlan(t, f, noGenerationPath)
	before = nativeSignalTree(t, f.home)
	noGeneration := read()
	if noGeneration.Status != "reviewable" || noGeneration.TotalEffectiveOutputCap != 8000 || len(noGeneration.Stages) != 2 {
		t.Fatal("configured-absent generation cannot invent an unbounded cap", noGeneration)
	}
	for _, stage := range noGeneration.Stages {
		if stage.GenerationMaxOutputTokens != 0 || stage.EffectiveOutputCap != 4000 {
			t.Fatal("remaining budget cap omitted", stage)
		}
	}
	// Provider model/endpoint drift invalidates the actual local admission; no fallback to any old provider.
	for _, change := range []struct{ endpoint, model string }{{fixtureSendPlanEndpoint, "drifted-synthetic-model"}, {"https://other-provider.test/v2", fixtureSendPlanModel}} {
		nativeDiscoverySendPlanConfig(t, f, "required", change.endpoint, change.model, 1600, 9, 10001)
		before = nativeSignalTree(t, f.home)
		blocked(true)
	}
	// Return to original config; append an actual rejected superseding chain head.
	path = nativeDiscoverySendPlanConfig(t, f, "required", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 10001)
	store, e := provider.OpenDecisionStore(root, hash)
	if e != nil {
		t.Fatal(e)
	}
	reject := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: head.EvidenceFingerprint, Binding: head.Binding, Decision: provider.DecisionRejected, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic revocation fixture", SupersedesDecisionFingerprint: head.DecisionFingerprint}
	if _, e = store.Append(&reject); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	rejected := blocked(true)
	if rejected.AdmissionState != "rejected" {
		t.Fatal("superseded decision not rejected", rejected)
	}
	for _, edit := range []func(*NativeDiscoverySendPlanRequest){func(r *NativeDiscoverySendPlanRequest) { r.InputDigest = "sha256:" + strings.Repeat("0", 64) }, func(r *NativeDiscoverySendPlanRequest) { r.ReviewDigest = "sha256:" + strings.Repeat("0", 64) }, func(r *NativeDiscoverySendPlanRequest) { r.ReviewDigest = r.InputDigest }, func(r *NativeDiscoverySendPlanRequest) { r.Trial += "-changed" }, func(r *NativeDiscoverySendPlanRequest) { r.CaseID = f.newCase.ID }, func(r *NativeDiscoverySendPlanRequest) { r.CounterexampleID = f.newCounter.ID }, func(r *NativeDiscoverySendPlanRequest) { r.DecisionVersion = nil }, func(r *NativeDiscoverySendPlanRequest) { r.Revision++ }} {
		bad := q
		edit(&bad)
		if v, e := svc.ReviewSelectedDiscoverySendPlanNative(ctx, bad); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("stale offline material authorized", v, e)
		}
		noChange()
	}
	c, cancel := context.WithCancel(ctx)
	cancel()
	if v, e := svc.ReviewSelectedDiscoverySendPlanNative(c, q); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("cancelled plan accepted", e)
	}
	noChange()
	if _, e = f.scope.Close(f.caseRow.ID, true); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	if v, e := svc.ReviewSelectedDiscoverySendPlanNative(ctx, q); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("withdrawn selection authorized", v, e)
	}
	noChange()
}

func TestNativeDiscoverySendPlanInvalidConnector(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	f, q := seedNativeDiscoverySendPlan(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	// A link at the documented user configuration path cannot borrow its destination.
	path := nativeDiscoverySendPlanConfig(t, f, "required", fixtureSendPlanEndpoint, fixtureSendPlanModel, 1600, 9, 10001)
	alt := filepath.Join(f.home, "synthetic-config.yaml")
	if err := os.Rename(path, alt); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alt, path); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	// nativeSignalTree does not follow symlinks; only inspect the known synthetic target, then restore.
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		old, err := os.ReadFile(alt)
		if err != nil {
			t.Fatal(err)
		}
		v, err := svc.ReviewSelectedDiscoverySendPlanNative(t.Context(), q)
		actual, readErr := os.ReadFile(alt)
		if err != nil || readErr != nil || v.Status != "blocked" || v.Reason != "invalid_connector" || v.ConnectorConfigured || !reflect.DeepEqual(old, actual) || calls.Load() != 0 {
			t.Fatal("linked user config accepted or modified", v, err)
		}
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(alt, path); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, endpoint     string
		gen, turns, output int
		configured         bool
	}{{"invalid URL", "https://user:pass@provider.test/v1", 1600, 9, 10001, false}, {"generation beyond capability", fixtureSendPlanEndpoint, 20001, 9, 10001, false}, {"negative generation", fixtureSendPlanEndpoint, -1, 9, 10001, false}, {"omitted generation without admission", fixtureSendPlanEndpoint, 0, 9, 10001, true}, {"clamped generation without admission", fixtureSendPlanEndpoint, 1600, 9, 3001, true}, {"not enough turns", fixtureSendPlanEndpoint, 1600, 1, 10001, true}} {
		t.Run(tc.name, func(t *testing.T) {
			nativeDiscoverySendPlanConfig(t, f, "required", tc.endpoint, fixtureSendPlanModel, tc.gen, tc.turns, tc.output)
			before := nativeSignalTree(t, f.home)
			v, e := svc.ReviewSelectedDiscoverySendPlanNative(t.Context(), q)
			if e != nil || v.Status != "blocked" || v.ConnectorConfigured != tc.configured || v.Reason == "" || v.PlanReviewDigest != "" || v.CredentialStatus != "not_checked" {
				t.Fatal("invalid connector unexpectedly reviewable", v, e)
			}
			if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
				t.Fatal("invalid connector caused side effect")
			}
		})
	}
}
