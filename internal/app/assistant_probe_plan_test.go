package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestAssistantProbePlanIsReadOnlyAndExact(t *testing.T) {
	state := filepath.Join(t.TempDir(), "missing-state")
	hits := 0
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		hits++
		return nil, errors.New("no provider must be constructed")
	}}
	ctx := t.Context()
	base := withTestProvider(config.Defaults())
	base.Provider.APIKeyEnv = "SYNTHETIC_PRIVATE_REFERENCE"
	base.Budget.MaxTurns = 2
	base.Budget.MaxInputTokens = 10000
	base.Budget.MaxOutputTokens = 2400
	base.Budget.MaxWallTime = "10m"
	v, err := s.ReviewAssistantProbe(ctx, state, "", &base, "configured")
	if err != nil || v.Status != "reviewable" || v.MaxRequests != 2 || v.PerRequestMaxOutputTokens != 1024 || v.TotalMaxOutputTokens != 2048 || v.PerRequestMaxInputTokens != 4096 || v.TotalMaxInputTokens != 8192 || v.MaxWallSeconds != 180 || v.TotalMaxCostUSD != 0 || v.EndpointOrigin != "https://provider.test" || v.CredentialStatus != "not_checked" || !strings.HasPrefix(v.PreviewDigest, "sha256:") {
		t.Fatal(v, err)
	}
	again, err := s.ReviewAssistantProbe(ctx, state, v.ProbeID, &base, "configured")
	if err != nil || again != v {
		t.Fatal(again, err)
	}
	other, err := s.ReviewAssistantProbe(ctx, state, "", &base, "configured")
	if err != nil || other.ProbeID == v.ProbeID || other.PreviewDigest == v.PreviewDigest {
		t.Fatal(other, err)
	}
	b, err := json.Marshal(v)
	if err != nil || strings.Contains(string(b), base.Provider.APIKeyEnv) || strings.Contains(string(b), "/v1") || strings.Contains(string(b), state) {
		t.Fatal("probe plan leaked private details", err)
	}
	for _, change := range []func(*config.Config){
		func(c *config.Config) { c.Provider.APIKeyEnv = "DIFFERENT_REFERENCE" },
		func(c *config.Config) { c.Provider.BaseURL = "https://provider.test/other" },
		func(c *config.Config) { c.Provider.RequestTimeout = "13s" },
		func(c *config.Config) { c.Budget.MaxInputTokens-- },
		func(c *config.Config) { c.Provider.Admission = config.ProviderAdmissionRequired },
		func(c *config.Config) { c.Budget.MaxWallTime = "9m" },
	} {
		drift := base
		change(&drift)
		current, err := s.ReviewAssistantProbe(ctx, state, v.ProbeID, &drift, "configured")
		if err != nil || current.Status != "reviewable" || current.PreviewDigest == v.PreviewDigest {
			t.Fatal("config drift not bound", current, err)
		}
		if _, err = s.ConfirmAssistantProbe(ctx, state, v.ProbeID, v.PreviewDigest, &drift, "configured"); err == nil {
			t.Fatal("stale confirmation accepted")
		}
	}
	for _, badID := range []string{"../outside", "probe_ABCDEF", "probe_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/", "probe_ＡＡＡＡＡＡＡＡＡＡＡＡＡＡＡＡ"} {
		if _, err = s.ReviewAssistantProbe(ctx, state, badID, &base, "configured"); err == nil {
			t.Fatal("arbitrary probe ID accepted", badID)
		}
	}
	if _, err = s.ConfirmAssistantProbe(ctx, state, "", v.PreviewDigest, &base, "configured"); err == nil {
		t.Fatal("confirmation generated ID")
	}
	if _, err = s.ConfirmAssistantProbe(ctx, state, v.ProbeID, "sha256:bogus", &base, "configured"); err == nil {
		t.Fatal("wrong digest accepted")
	}
	if hits != 0 {
		t.Fatal(hits)
	}
	if _, err = os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("preview or invalid confirm created state", err)
	}
}

func TestAssistantProbePlanBlockedReasonsAndBudget(t *testing.T) {
	state := filepath.Join(t.TempDir(), "missing")
	s := Service{}
	ctx := t.Context()
	for _, reason := range []string{"missing_connector", "invalid_connector"} {
		p, err := s.ReviewAssistantProbe(ctx, state, "", nil, reason)
		if err != nil || p.Status != "blocked" || p.Reason != reason || p.PreviewDigest != "" || p.EndpointOrigin != "" || p.Model != "" {
			t.Fatal(p, err)
		}
	}
	base := withTestProvider(config.Defaults())
	base.Budget.MaxTurns = 2
	base.Budget.MaxInputTokens = 2049
	base.Budget.MaxOutputTokens = 1521
	base.Budget.MaxWallTime = "42s"
	gen := 641
	base.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &gen}
	p, err := s.ReviewAssistantProbe(ctx, state, "", &base, "configured")
	if err != nil || p.Status != "reviewable" || p.PerRequestMaxOutputTokens != 641 || p.TotalMaxOutputTokens != 1282 || p.PerRequestMaxInputTokens != 1024 || p.TotalMaxInputTokens != 2048 || p.MaxWallSeconds != 42 {
		t.Fatal(p, err)
	}
	for _, tc := range []struct {
		name, reason string
		change       func(*config.Config)
	}{
		{"url", "invalid_connector", func(c *config.Config) { c.Provider.BaseURL = "https://user:secret@provider.test/v1" }},
		{"remote-http", "invalid_connector", func(c *config.Config) { c.Provider.BaseURL = "http://provider.test/v1" }},
		{"dns-localhost-http", "invalid_connector", func(c *config.Config) { c.Provider.BaseURL = "http://localhost:8080/v1" }},
		{"query", "invalid_connector", func(c *config.Config) { c.Provider.BaseURL = "https://provider.test/v1?key=private" }},
		{"fragment", "invalid_connector", func(c *config.Config) { c.Provider.BaseURL = "https://provider.test/v1#private" }},
		{"tool-choice", "invalid_connector", func(c *config.Config) { c.Provider.Generation = &config.ProviderGenerationConfig{ToolChoice: "none"} }},
		{"card-limit", "invalid_budget", func(c *config.Config) {
			c.Provider.Generation = nil
			c.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true, MaxOutputTokens: 100}
		}},

		{"model", "invalid_connector", func(c *config.Config) { c.Provider.Model = "x\u202ey" }},
		{"budget", "invalid_budget", func(c *config.Config) { c.Budget.MaxOutputTokens = 1 }},
		{"turns", "invalid_budget", func(c *config.Config) { c.Budget.MaxTurns = 1 }},
		{"wall", "invalid_budget", func(c *config.Config) { c.Budget.MaxWallTime = "900ms" }},
		{"nan", "invalid_budget", func(c *config.Config) { c.Budget.MaxCostUSD = math.NaN() }},
		{"pricing", "pricing_unavailable", func(c *config.Config) {
			c.Budget.MaxCostUSD = .1
			c.Pricing.InputTokenUSD = 0
			c.Pricing.OutputTokenUSD = 0
		}},
		{"cost", "insufficient_budget", func(c *config.Config) {
			c.Budget.MaxCostUSD = .001
			c.Pricing.InputTokenUSD = .001
			c.Pricing.OutputTokenUSD = .001
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.change(&c)
			got, err := s.ReviewAssistantProbe(ctx, state, p.ProbeID, &c, "configured")
			if err != nil || got.Status != "blocked" || got.Reason != tc.reason || got.PreviewDigest != "" {
				t.Fatal(got, err)
			}
			if _, err = s.ConfirmAssistantProbe(ctx, state, got.ProbeID, p.PreviewDigest, &c, "configured"); err == nil {
				t.Fatal("blocked plan allowed send")
			}
		})
	}
	withCost := base
	withCost.Budget.MaxCostUSD = 1
	withCost.Pricing.InputTokenUSD = .00001
	withCost.Pricing.OutputTokenUSD = .00002
	p, err = s.ReviewAssistantProbe(ctx, state, p.ProbeID, &withCost, "configured")
	if err != nil || p.Status != "reviewable" || p.TotalMaxCostUSD != 1 {
		t.Fatal(p, err)
	}
	for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses, config.ProtocolGeminiGenerate} {
		c := base
		c.Provider.Protocol = protocol
		v, err := s.ReviewAssistantProbe(ctx, state, p.ProbeID, &c, "configured")
		if err != nil || v.Protocol != protocol || v.Status != "reviewable" {
			t.Fatal(protocol, v, err)
		}
	}
	for _, endpoint := range []string{"http://127.0.0.1:8080/v1", "http://[::1]:8080/v1"} {
		c := base
		c.Provider.BaseURL = endpoint
		v, err := s.ReviewAssistantProbe(ctx, state, p.ProbeID, &c, "configured")
		if err != nil || v.Status != "reviewable" {
			t.Fatal(endpoint, v, err)
		}
	}
	if _, err = s.ReviewAssistantProbe(ctx, state, p.ProbeID, nil, "configured"); err == nil {
		t.Fatal("inconsistent configured")
	}
	if _, err = s.ReviewAssistantProbe(ctx, state, p.ProbeID, &base, "missing_connector"); err == nil {
		t.Fatal("inconsistent missing")
	}
	if got, err := s.ReviewAssistantProbe(ctx, state, p.ProbeID, nil, "unknown"); err == nil || !reflect.DeepEqual(got, AssistantProbePlan{}) {
		t.Fatal(got, err)
	}
	if _, err = os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("probe plan touched state", err)
	}
}

type orchestrationProbeFake struct {
	hit     int
	noUsage bool
	before  func(int, ports.ModelRequest)
}

func (p *orchestrationProbeFake) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.hit++
	if p.before != nil {
		p.before(p.hit, req)
	}
	var events []ports.ModelEvent
	if p.hit == 1 {
		events = append(events, ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "fixed_probe", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}})
	} else {
		events = append(events, ports.ModelEvent{Kind: ports.TextDelta, Text: "ok"})
	}
	if !p.noUsage {
		events = append(events, ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}})
	}
	stop := "tool_calls"
	if p.hit == 2 {
		stop = "stop"
	}
	events = append(events, ports.ModelEvent{Kind: ports.Done, StopReason: stop})
	for _, e := range events {
		if err := emit(e); err != nil {
			return err
		}
	}
	return nil
}

func TestAssistantProbePlanConfirmClaimsBeforeFactoryAndNeverRepeats(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	base := withTestProvider(config.Defaults())
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	base.Provider.APIKeyEnv = "SYNTHETIC_NEVER_RESOLVED"
	ctx := t.Context()
	var s Service
	var p AssistantProbePlan
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	fake := &orchestrationProbeFake{before: func(leg int, r ports.ModelRequest) {
		status, err := s.ReadAssistantProbeStatus(ctx, state, p.ProbeID)
		if err != nil || status.State != "unconfirmed" || status.ReservedLegs != leg {
			t.Error("leg not durably reserved", status, err)
		}
		raw, err := json.Marshal(r)
		if err != nil || strings.Contains(string(raw), base.Provider.APIKeyEnv) || strings.Contains(string(raw), state) {
			t.Error("private input sent to fake")
		}
		if len(r.Tools) != 1 || r.Tools[0].Name != "contract_probe" {
			t.Error("not the fixed synthetic tool")
		}
	}}
	s = Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		calls.Add(1)
		if c.Preset != config.PresetAssistant || c.Agent == nil || len(c.AssistantAccess) != 0 || c.Tools != (config.ToolsConfig{}) || c.MCP != nil || c.Skills != nil || c.Policy.Write != "deny" || c.Policy.Exec != "deny" {
			t.Error("provider not assembled as isolated assistant")
		}
		receipt, err := s.ReadAssistantProbeStatus(ctx, state, p.ProbeID)
		if err != nil || receipt.State != "unconfirmed" || receipt.PreviewDigest != p.PreviewDigest || receipt.ReservedLegs != 0 {
			t.Error("provider constructed before durable claim", receipt, err)
		}
		close(entered)
		<-release
		return fake, nil
	}}
	var err error
	p, err = s.ReviewAssistantProbe(ctx, state, "", &base, "configured")
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	notStarted, err := s.ReadAssistantProbeStatus(ctx, state, p.ProbeID)
	if err != nil || notStarted.State != "not_started" || notStarted.PreviewDigest != "" {
		t.Fatal(notStarted, err)
	}
	if _, err = os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("status created state")
	}
	type result struct {
		receipt AssistantProbeReceipt
		err     error
	}
	finished := make(chan result, 1)
	go func() {
		r, e := s.ConfirmAssistantProbe(ctx, state, p.ProbeID, p.PreviewDigest, &base, "configured")
		finished <- result{r, e}
	}()
	select {
	case early := <-finished:
		t.Fatal("first confirmation failed before factory", early)
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	duplicate, dupErr := s.ConfirmAssistantProbe(ctx, state, p.ProbeID, p.PreviewDigest, &base, "configured")
	close(release)
	if dupErr == nil {
		t.Fatal("duplicate confirmation accepted", duplicate)
	}
	done := <-finished
	if done.err != nil || done.receipt.State != "completed" || done.receipt.ReservedLegs != 2 || done.receipt.Observation == nil || done.receipt.Observation.Result != "pass" || done.receipt.Observation.RequestCount != 2 || done.receipt.Observation.EvidenceFingerprint == "" || fake.hit != 2 || calls.Load() != 1 {
		t.Fatal(done, fake.hit, calls.Load())
	}
	cold, err := (Service{}).ReadAssistantProbeStatus(ctx, state, p.ProbeID)
	if err != nil || !reflect.DeepEqual(cold, done.receipt) {
		t.Fatal(cold, err)
	}
	if _, err = s.ConfirmAssistantProbe(ctx, state, p.ProbeID, p.PreviewDigest, &base, "configured"); err == nil || calls.Load() != 1 {
		t.Fatal("completed claim repeated")
	}
	base.Provider.RequestTimeout = "87s"
	changed, err := s.ReviewAssistantProbe(ctx, state, p.ProbeID, &base, "configured")
	if err != nil || changed.PreviewDigest == p.PreviewDigest {
		t.Fatal(changed, err)
	}
	if _, err = s.ConfirmAssistantProbe(ctx, state, p.ProbeID, changed.PreviewDigest, &base, "configured"); err == nil || calls.Load() != 1 {
		t.Fatal("changed configuration re-used consumed ID")
	}
}

func TestAssistantProbePlanUnknownNeverRepeats(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	base := withTestProvider(config.Defaults())
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	ctx := t.Context()
	fake := &orchestrationProbeFake{noUsage: true}
	factories := 0
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) { factories++; return fake, nil }}
	p, err := s.ReviewAssistantProbe(ctx, state, "", &base, "configured")
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	r, err := s.ConfirmAssistantProbe(ctx, state, p.ProbeID, p.PreviewDigest, &base, "configured")
	if err != nil || r.State != "unconfirmed" || r.ReservedLegs != 1 || r.Observation != nil || fake.hit != 1 || factories != 1 {
		t.Fatal(r, err, fake.hit, factories)
	}
	cold, err := (Service{}).ReadAssistantProbeStatus(ctx, state, p.ProbeID)
	if err != nil || !reflect.DeepEqual(cold, r) {
		t.Fatal(cold, err)
	}
	if _, err = s.ConfirmAssistantProbe(ctx, state, p.ProbeID, p.PreviewDigest, &base, "configured"); err == nil || fake.hit != 1 || factories != 1 {
		t.Fatal("unknown claim repeated")
	}
}
