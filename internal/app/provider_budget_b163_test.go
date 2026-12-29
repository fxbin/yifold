package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b163Int(v int) *int { return &v }

func b163RunConfig() config.Config {
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.Capability.MaxOutputTokens = 32768
	cfg.Provider.Capability.ContextWindowTokens = 65536
	cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: b163Int(32768)}
	cfg.Budget.MaxOutputTokens = 131072
	cfg.Context.MaxPromptTokens = 16000
	return cfg
}

func TestB163SeparateOutputBudget(t *testing.T) {
	for _, tc := range []struct {
		name               string
		total, cap, prompt int
		generation         *int
		ok                 bool
	}{
		{"cumulative above model cap", 131072, 32768, 16000, b163Int(32768), true},
		{"smaller cumulative", 1024, 32768, 16000, b163Int(32768), true},
		{"no explicit generation old rejection", 131072, 32768, 16000, nil, false},
		{"no explicit generation old pass", 32768, 32768, 16000, nil, true},
		{"generation exceeds capability despite smaller total", 1024, 32768, 16000, b163Int(32769), false},
		{"zero generation", 131072, 32768, 16000, b163Int(0), false},
		{"negative generation", 131072, 32768, 16000, b163Int(-1), false},
		{"unknown output cap old declaration", 131072, 0, 16000, nil, true},
		{"unknown output cap explicit", 131072, 0, 16000, b163Int(32768), true},
		{"context unchanged", 131072, 32768, 65537, b163Int(32768), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := b163RunConfig()
			cfg.Budget.MaxOutputTokens = tc.total
			cfg.Provider.Capability.MaxOutputTokens = tc.cap
			cfg.Context.MaxPromptTokens = tc.prompt
			cfg.Provider.Generation.MaxOutputTokens = tc.generation
			before := cfg.Fingerprint()
			card, e := resolveRunProviderCard(cfg)
			if (e == nil) != tc.ok {
				t.Fatalf("card result=%v expected pass=%t", e, tc.ok)
			}
			if e == nil && card.MaxOutputTokens != tc.cap {
				t.Fatal("provider declaration changed")
			}
			if cfg.Fingerprint() != before || cfg.Budget.MaxOutputTokens != tc.total {
				t.Fatal("mutated original frozen configuration")
			}
		})
	}
	cfg := b163RunConfig()
	if _, e := resolveProviderCard(cfg); e == nil {
		t.Fatal("legacy single request preflight was broadened")
	}
	cfg.Provider.Capability = nil
	if _, e := resolveRunProviderCard(cfg); e == nil {
		t.Fatal("missing capability accepted")
	}
}

type b163Transport func(*http.Request) (*http.Response, error)

func (f b163Transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestB163FourProtocolWireLimits(t *testing.T) {
	for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses, config.ProtocolGeminiGenerate} {
		t.Run(protocol, func(t *testing.T) {
			cfg := b163RunConfig()
			cfg.Provider.Protocol = protocol
			if _, e := resolveRunProviderCard(cfg); e != nil {
				t.Fatal(e)
			}
			for _, remaining := range []int{131072, 98304, 65536, 32768, 17} {
				want := min(remaining, 32768)
				calls := 0
				tr := b163Transport(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Header.Get("Authorization") != "" || r.Header.Get("x-api-key") != "" || r.Header.Get("x-goog-api-key") != "" {
						t.Fatal("synthetic transport carried credential")
					}
					var body struct {
						Max        int `json:"max_tokens"`
						Output     int `json:"max_output_tokens"`
						Generation struct {
							Max int `json:"maxOutputTokens"`
						} `json:"generationConfig"`
					}
					if json.NewDecoder(r.Body).Decode(&body) != nil || body.Max+body.Output+body.Generation.Max != want {
						t.Fatalf("wire cap %v want=%d", body, want)
					}
					return nil, errors.New("synthetic transport stopped before network")
				})
				provider, e := (Service{}).providerWithSelectedReviewedRequestPolicyV1(cfg, "", nil, false, true, nil, tr, "", false)
				if e != nil {
					t.Fatal(e)
				}
				ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: remaining})
				e = provider.Stream(ctx, ports.ModelRequest{Model: cfg.Provider.Model, Messages: []ports.Message{{Role: "user", Content: "synthetic budget"}}}, func(ports.ModelEvent) error { return nil })
				if e == nil || calls != 1 {
					t.Fatalf("expected exactly one bounded transport attempt, got %d err=%v", calls, e)
				}
			}
		})
	}
}

type b163CumulativeProvider struct {
	t         *testing.T
	remaining []int
	chunks    []int
	final     bool
}

func (p *b163CumulativeProvider) Stream(ctx context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	i := len(p.remaining)
	if i >= len(p.chunks) {
		p.t.Fatal("unexpected extra model request")
	}
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a.ID == "" || a.RunID == "" {
		p.t.Fatal("no durable model attempt")
	}
	p.remaining = append(p.remaining, a.RemainingOutput)
	stop := "tool_calls"
	if p.final && i == len(p.chunks)-1 {
		stop = "stop"
		if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "synthetic done"}); e != nil {
			return e
		}
	} else {
		if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: fmt.Sprintf("read-%d", i), Name: "read_file", Arguments: json.RawMessage(`{"path":"marker.txt"}`)}}); e != nil {
			return e
		}
	}
	n := p.chunks[i]
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: n, TotalTokens: n + 1}}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
}

func TestB163CumulativeRunNeverExpandsWireBudget(t *testing.T) {
	for _, final := range []bool{true, false} {
		t.Run(fmt.Sprint(final), func(t *testing.T) {
			cfg := b163RunConfig()
			cfg.Budget.MaxTurns = 8
			cfg.Context.AutoCompact = false
			p := &b163CumulativeProvider{t: t, chunks: []int{32768, 32768, 32768, 32768}, final: final}
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return p, nil }}
			workspace := t.TempDir()
			state := t.TempDir()
			if e := os.WriteFile(filepath.Join(workspace, "marker.txt"), []byte("synthetic"), 0600); e != nil {
				t.Fatal(e)
			}
			_, e := svc.Run(t.Context(), RunOptions{Task: "synthetic cumulative run", Workspace: workspace, StateDir: state, Config: cfg})
			if (e == nil) != final {
				t.Fatalf("result=%v final=%t", e, final)
			}
			if !reflect.DeepEqual(p.remaining, []int{131072, 98304, 65536, 32768}) {
				t.Fatalf("cumulative allowance drift %v", p.remaining)
			}
		})
	}
}

func TestB163DoctorMatchesRunBudget(t *testing.T) {
	cfg := b163RunConfig()
	cfg.Provider.APIKeyEnv = "YIFOLD_B163_SYNTHETIC_EMPTY_KEY"
	t.Setenv(cfg.Provider.APIKeyEnv, "")
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("Doctor constructed a model provider")
		return nil, errors.New("unexpected provider")
	}}
	report, e := svc.Doctor(t.Context(), t.TempDir(), t.TempDir(), cfg)
	if e != nil || !report.ConfigValid || report.ProviderCard == nil || report.ProviderCardError != "" || report.ProviderCard.MaxOutputTokens != 32768 || report.ConfigFingerprint != cfg.Fingerprint() {
		t.Fatalf("Doctor disagrees with actual Run budget: %v / %q", e, report.ProviderCardError)
	}
	cfg.Provider.Generation = nil
	report, e = svc.Doctor(t.Context(), t.TempDir(), t.TempDir(), cfg)
	if e != nil || report.ProviderCard != nil || report.ProviderCardError == "" || report.Ready {
		t.Fatalf("old Doctor capability rejection lost: %v / %q", e, report.ProviderCardError)
	}
}
