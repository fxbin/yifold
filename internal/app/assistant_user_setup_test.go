package app

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	yaml "gopkg.in/yaml.v3"
)

func assistantUserSetupTestRequest() AssistantUserSetupRequest {
	return AssistantUserSetupRequest{BaseURL: "https://provider.example/v1", Model: "synthetic-model:v1",
		Protocol: config.ProtocolOpenAIChatCompletions, APIKeyEnv: "SYNTHETIC_PROVIDER_API_KEY",
		MaxInputTokens: 8192, MaxOutputTokens: 16384, MaxWallSeconds: 120, MaxCostUSD: .10,
		InputUSDPerMillion: 1, OutputUSDPerMillion: 2}
}

func TestAssistantUserSetupPureTypedConfig(t *testing.T) {
	for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolOpenAIResponses, config.ProtocolAnthropicMessages, config.ProtocolGeminiGenerate} {
		t.Run(protocol, func(t *testing.T) {
			q := assistantUserSetupTestRequest()
			q.Protocol = protocol
			raw, origin, err := assistantUserSetupBody(q)
			if err != nil || origin != "https://provider.example" || !contract.ValidEvidenceDigest(assistantUserSetupConfigDigest(raw)) {
				t.Fatal(origin, err)
			}
			again, _, err := assistantUserSetupBody(q)
			if err != nil || !bytes.Equal(raw, again) {
				t.Fatal("non-deterministic typed bytes")
			}
			var wire map[string]yaml.Node
			if yaml.Unmarshal(raw, &wire) != nil || len(wire) != 4 {
				t.Fatal("unexpected YAML keys", len(wire))
			}
			for _, field := range []string{"version", "provider", "budget", "pricing"} {
				if _, ok := wire[field]; !ok {
					t.Fatal("missing config field", field)
				}
			}
			var p, b, pricing map[string]yaml.Node
			providerNode, budgetNode, pricingNode := wire["provider"], wire["budget"], wire["pricing"]
			if providerNode.Decode(&p) != nil || budgetNode.Decode(&b) != nil || pricingNode.Decode(&pricing) != nil ||
				len(p) != 8 || len(b) != 4 || len(pricing) != 2 {
				t.Fatal("implicit authority or extra connection/budget fields", len(p), len(b), len(pricing))
			}
			var cfg config.Config = config.Defaults()
			if yaml.Unmarshal(raw, &cfg) != nil || cfg.Provider.ID != contract.ProviderIDCustom ||
				cfg.Provider.Admission != config.ProviderAdmissionRequired || cfg.Provider.APIKeyEnv != q.APIKeyEnv ||
				cfg.Provider.Protocol != q.Protocol || cfg.Provider.RequestTimeout != "120s" ||
				cfg.Pricing.InputTokenUSD != 0.000001 || cfg.Pricing.OutputTokenUSD != 0.000002 ||
				cfg.Budget.MaxInputTokens != q.MaxInputTokens || cfg.Budget.MaxOutputTokens != q.MaxOutputTokens {
				t.Fatal("incorrect persisted configuration", err)
			}
			if _, err := AssistantConfig(cfg, PersonalAssistant()); err != nil {
				t.Fatal("cannot use literal config in existing isolated assistant", err)
			}
		})
	}
	q := assistantUserSetupTestRequest()
	// A declared large token ceiling is not a promise that the monetary
	// cap can fund every token; only the existing capped probe must fit.
	q.MaxInputTokens, q.MaxOutputTokens, q.MaxCostUSD = 1_000_000, 1_000_000, .02
	if !ValidAssistantUserSetupRequest(q) {
		t.Fatal("independent token/cost caps improperly conflated")
	}
	q.MaxCostUSD = .001
	if ValidAssistantUserSetupRequest(q) {
		t.Fatal("positive cost cannot fund existing bounded probe")
	}
	q.MaxCostUSD, q.InputUSDPerMillion, q.OutputUSDPerMillion = 0, 0, 0
	if !ValidAssistantUserSetupRequest(q) {
		t.Fatal("zero monetary cap should permit explicit token/time caps")
	}
	for _, raw := range []string{"http://127.0.0.1:1234/v1", "http://[::1]:8080/v1", "https://PROVIDER.example:443/api/v1/", "https://provider.example"} {
		if _, ok := assistantUserSetupOrigin(raw); !ok {
			t.Fatal("legitimate exact endpoint rejected", raw)
		}
	}
}

func TestAssistantUserSetupPureRejectsUnsafeRequest(t *testing.T) {
	base := assistantUserSetupTestRequest()
	for _, url := range []string{
		"http://localhost/v1", "http://example.com/v1", "https://example.com/v1?key=x", "https://user:password@example.com",
		"https://example.com/v1?", "https://example.com/v1#", "https://example.com/../v1", "https://example.com//v1",
		"https://example.com/v1/%2e%2e", "https://example.com/ sk-synthetic-unsafe-secret",
		"https://example.com/sk-synthetic-unsafe-secret", "https://example.com./v1", "https://example.com:0/v1",
		"https://example.com:65536/v1", "https://example.com\\other", "https://example.com/v1\n",
	} {
		t.Run(url, func(t *testing.T) {
			q := base
			q.BaseURL = url
			if body, origin, err := assistantUserSetupBody(q); err == nil || body != nil || origin != "" {
				t.Fatal("unsafe endpoint accepted", url)
			}
		})
	}
	for _, mutate := range []func(*AssistantUserSetupRequest){
		func(q *AssistantUserSetupRequest) { q.Model = "sk-synthetic-unsafe-secret" },
		func(q *AssistantUserSetupRequest) { q.Model = "model with space" },
		func(q *AssistantUserSetupRequest) { q.Protocol = "unknown" },
		func(q *AssistantUserSetupRequest) { q.APIKeyEnv = "API_KEY=synthetic-value" },
		func(q *AssistantUserSetupRequest) { q.APIKeyEnv = "9NOT_ENV" },
		func(q *AssistantUserSetupRequest) { q.MaxInputTokens = 1 },
		func(q *AssistantUserSetupRequest) { q.MaxOutputTokens = 1 },
		func(q *AssistantUserSetupRequest) { q.MaxInputTokens = 1_000_001 },
		func(q *AssistantUserSetupRequest) { q.MaxWallSeconds = 0 },
		func(q *AssistantUserSetupRequest) { q.MaxWallSeconds = 1801 },
		func(q *AssistantUserSetupRequest) { q.MaxCostUSD = -1 },
		func(q *AssistantUserSetupRequest) { q.MaxCostUSD = math.Copysign(0, -1) },
		func(q *AssistantUserSetupRequest) { q.MaxCostUSD = math.Inf(1) },
		func(q *AssistantUserSetupRequest) { q.InputUSDPerMillion = math.NaN() },
		func(q *AssistantUserSetupRequest) { q.OutputUSDPerMillion = math.SmallestNonzeroFloat64 },
		func(q *AssistantUserSetupRequest) { q.OutputUSDPerMillion = 0 },
		func(q *AssistantUserSetupRequest) { q.MaxCostUSD = .0001 },
	} {
		q := base
		mutate(&q)
		if ValidAssistantUserSetupRequest(q) {
			t.Fatal("invalid typed setup accepted")
		}
	}
}

func TestAssistantUserSetupActualLocalPreviewConfirmCold(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("exclusive user config publication requires supported pinned filesystem")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("YIFOLD_HOME", filepath.Join(home, "ignored-synthetic"))
	// Poison only test-process environment values. The initial setup never
	// resolves any of them, never loads live configuration or creates a key file.
	t.Setenv("AGENT_BASE_URL", "https://SYNTHETIC_UNRELATED_ENV.example/v1")
	t.Setenv("AGENT_MODEL", "SYNTHETIC_UNRELATED_ENV_MODEL")
	t.Setenv("SYNTHETIC_PROVIDER_API_KEY", "SYNTHETIC_PRIVATE_FIXTURE_NOT_A_REAL_KEY")
	ctx := t.Context()
	builds := 0
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		builds++
		return nil, errors.New("setup forbidden provider")
	}}
	q := assistantUserSetupTestRequest()
	raw, _, err := assistantUserSetupBody(q)
	if err != nil {
		t.Fatal(err)
	}
	before := todoReminderHistoryAcceptanceTree(t, home)
	now := time.Now().UTC()
	preview, err := s.previewAssistantUserSetup(ctx, q, func() time.Time { return now })
	if err != nil || preview.Status != "reviewable" || preview.ConfigDigest != assistantUserSetupConfigDigest(raw) ||
		!contract.ValidEvidenceDigest(preview.ReviewDigest) || preview.ReviewDigest == preview.ConfigDigest ||
		preview.ReviewedAt == nil || preview.ValidUntil == nil || !preview.ReviewedAt.Equal(now) || !preview.ValidUntil.Equal(now.Add(5*time.Minute)) ||
		preview.EndpointOrigin != "https://provider.example" || preview.Reason != "" {
		t.Fatal(preview, err)
	}
	cold, err := s.ReadAssistantUserSetupStatus(ctx, preview.ConfigDigest)
	if err != nil || cold.Status != "absent" || cold.ConfigDigest != preview.ConfigDigest ||
		!reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, home)) {
		t.Fatal("preview or absent cold read wrote files", cold, err)
	}
	confirm := AssistantUserSetupConfirmRequest{AssistantUserSetupRequest: q, ConfigDigest: preview.ConfigDigest, ReviewDigest: preview.ReviewDigest,
		ReviewedAt: *preview.ReviewedAt, ValidUntil: *preview.ValidUntil, AllowLocalSetup: true}
	for _, mutate := range []func(*AssistantUserSetupConfirmRequest){
		func(c *AssistantUserSetupConfirmRequest) { c.AllowLocalSetup = false },
		func(c *AssistantUserSetupConfirmRequest) { c.Model += "-other" },
		func(c *AssistantUserSetupConfirmRequest) { c.ReviewDigest = "sha256:" + strings.Repeat("a", 64) },
		func(c *AssistantUserSetupConfirmRequest) { c.ValidUntil = c.ValidUntil.Add(time.Nanosecond) },
	} {
		bad := confirm
		mutate(&bad)
		got, err := s.confirmAssistantUserSetup(ctx, bad, func() time.Time { return now.Add(time.Second) })
		if err == nil || got != (AssistantUserSetupReceipt{}) ||
			!reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, home)) {
			t.Fatal("changed confirmation wrote or claimed success", got, err)
		}
	}
	if got, err := s.confirmAssistantUserSetup(ctx, confirm, func() time.Time { return confirm.ValidUntil }); err == nil || got != (AssistantUserSetupReceipt{}) {
		t.Fatal("expired confirmation accepted", got, err)
	}
	calls := 0
	if got, err := s.confirmAssistantUserSetup(ctx, confirm, func() time.Time {
		calls++
		if calls == 1 {
			return now.Add(2 * time.Second)
		}
		return now.Add(time.Second)
	}); err == nil || got != (AssistantUserSetupReceipt{}) || !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, home)) {
		t.Fatal("clock regression within nominal window accepted", got, err)
	}
	created, err := s.confirmAssistantUserSetup(ctx, confirm, func() time.Time { return now.Add(time.Second) })
	if err != nil || created.Status != "created" || created.ConfigDigest != preview.ConfigDigest {
		t.Fatal(created, err)
	}
	target := filepath.Join(home, ".yifold", "config.yaml")
	actual, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(actual, raw) || bytes.Contains(actual, []byte("SYNTHETIC_UNRELATED_ENV")) ||
		bytes.Contains(actual, []byte("SYNTHETIC_PRIVATE_FIXTURE_NOT_A_REAL_KEY")) {
		t.Fatal("actual selected bytes differ", err)
	}
	after := todoReminderHistoryAcceptanceTree(t, home)
	existing, err := s.PreviewAssistantUserSetup(ctx, q)
	if err != nil || existing != (AssistantUserSetupPreview{Status: "blocked", Reason: "existing"}) {
		t.Fatal("existing configuration is not create-only", existing, err)
	}
	if got, err := s.confirmAssistantUserSetup(ctx, confirm, func() time.Time { return now.Add(time.Second) }); err == nil || got != (AssistantUserSetupReceipt{}) {
		t.Fatal("original proof replayed onto existing config", got, err)
	}
	cold, err = s.ReadAssistantUserSetupStatus(ctx, preview.ConfigDigest)
	if err != nil || cold.Status != "matching" || cold.ConfigDigest != preview.ConfigDigest {
		t.Fatal(cold, err)
	}
	otherDigest := assistantUserSetupConfigDigest([]byte("SYNTHETIC_OTHER_EXPECTED_BYTES"))
	cold, err = s.ReadAssistantUserSetupStatus(ctx, otherDigest)
	if err != nil || cold.Status != "other" || cold.ConfigDigest != otherDigest ||
		!reflect.DeepEqual(after, todoReminderHistoryAcceptanceTree(t, home)) || builds != 0 {
		t.Fatal("status exposed/replaced other config or provider", cold, err, builds)
	}
}
