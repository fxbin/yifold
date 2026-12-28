package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type webFetchFixtureProvider struct {
	raw   json.RawMessage
	calls int
}

func (p *webFetchFixtureProvider) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	if p.calls == 1 {
		call := ports.ToolCall{ID: "fixture-public-read", Name: "web_fetch", Arguments: p.raw}
		if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &call}); err != nil {
			return err
		}
	} else if p.calls > 2 {
		return errors.New("unexpected synthetic extra request")
	}
	return emitTestCompletion(emit)
}

// 同一旧/新真实运行用隔离回环和进程内合成模型验证 Journal，旧路径会悄悄发起一次私网 GET。
func TestWebFetchActualPrivateProposalRejectedWithoutContact(t *testing.T) {
	isolatedWebFetchHome(t)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("synthetic local fixture"))
	}))
	defer server.Close()
	cfg := withTestProvider(config.Defaults())
	cfg.Tools.Web = true
	cfg.Policy.Exec = "deny"
	raw, _ := json.Marshal(map[string]string{"url": server.URL})
	provider := &webFetchFixtureProvider{raw: raw}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	workspace, state := t.TempDir(), t.TempDir()
	run, _ := service.Run(t.Context(), RunOptions{Task: "This fixture must not connect to a private address.", Workspace: workspace, StateDir: state, Config: cfg})
	if run.ID == "" {
		t.Fatal("original operation has no durable Run")
	}
	view, err := service.Inspect(t.Context(), workspace, state, cfg, run.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	deny, started := 0, 0
	for _, event := range view.Events {
		var payload struct {
			Effect   string `json:"effect"`
			ToolName string `json:"tool_name"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if event.Type == domain.EventPolicyDecided && payload.Effect == "deny" {
			deny++
		}
		if event.Type == domain.EventOperationStarted && payload.ToolName == "web_fetch" {
			started++
		}
	}
	if deny != 1 || started != 0 || hits.Load() != 0 {
		t.Fatalf("private read breached: deny=%d started=%d loopback hits=%d", deny, started, hits.Load())
	}
}

// 只在正确策略生效后运行，绝不批准实际公开地址，在 DNS 和网络之前停止。
func TestWebFetchActualConfiguredRunRequiresApproval(t *testing.T) {
	isolatedWebFetchHome(t)
	for _, mode := range []string{"ask", "allow"} {
		t.Run(mode, func(t *testing.T) {
			cfg := withTestProvider(config.Defaults())
			cfg.Tools.Web = true
			cfg.Policy.Exec = mode
			provider := &webFetchFixtureProvider{raw: json.RawMessage(`{"url":"https://public.example/help"}`)}
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
			workspace, state := t.TempDir(), t.TempDir()
			// 先用真实策略验证 Ask，避免夹具误用旧生产时发起外部请求。
			boot, err := service.assembleBoot(workspace, state, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			decision, err := boot.Gate.Decide("web_fetch", provider.raw)
			if closeErr := boot.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if err != nil || decision.Effect != "ask" {
				t.Fatal("test refuses to enter a Run without proved Ask")
			}
			run, err := service.Run(t.Context(), RunOptions{Task: "Inspect one public source only after approval.", Workspace: workspace, StateDir: state, Config: cfg})
			var pending *ports.WaitingApprovalError
			if !errors.As(err, &pending) || pending == nil || run.ID == "" || pending.OperationID == "" || pending.Fingerprint != decision.Fingerprint || pending.Summary != "Read public HTTPS once: https://public.example/help" || provider.calls != 1 {
				t.Fatal("did not reach original explicit approval", err, provider.calls)
			}
			view, err := service.Inspect(t.Context(), workspace, state, cfg, run.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			approvals := 0
			for _, event := range view.Events {
				if event.Type == domain.EventOperationStarted {
					t.Fatal("public read operation started without approval")
				}
				if event.Type == domain.EventApprovalRequested && event.OperationID != nil && *event.OperationID == pending.OperationID {
					approvals++
				}
			}
			if approvals != 1 {
				t.Fatal("wrong pending approval count", approvals)
			}
			// 原审批明确拒绝：不会发 DNS、网络或再次请求模型。
			_, err = service.Resume(t.Context(), ResumeOptions{RunID: run.ID, Workspace: workspace, StateDir: state, Config: cfg, Approval: ports.Approval{Fingerprint: pending.Fingerprint, Approve: false, Reason: "fixture denies external read"}})
			var denied *ports.PolicyDeniedError
			if !errors.As(err, &denied) || provider.calls != 1 {
				t.Fatal("original rejection not applied", err, provider.calls)
			}
			view, err = service.Inspect(t.Context(), workspace, state, cfg, run.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range view.Events {
				if event.Type == domain.EventOperationStarted && event.OperationID != nil && *event.OperationID == pending.OperationID {
					t.Fatal("rejected public read executed")
				}
			}

		})
	}
}

func TestWebFetchHonestConfiguredRegistry(t *testing.T) {
	isolatedWebFetchHome(t)
	for _, enabled := range []bool{false, true} {
		cfg := withTestProvider(config.Defaults())
		cfg.Tools.Web = enabled
		service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return &finalProvider{}, nil }}
		workspace, state := t.TempDir(), t.TempDir()
		boot, err := service.assembleBoot(workspace, state, cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		names := boot.Registry.Names()
		if slices.Contains(names, "web_search") || slices.Contains(names, "web_fetch") != enabled {
			t.Error("unconfigured search exposed, or fetch opt-in not honoured", names)
		}
		if !enabled {
			actual, err := boot.Registry.Fingerprint()
			expected, expectedErr := FrozenToolRegistryFingerprint(cfg.Preset)
			if err != nil || expectedErr != nil || actual != expected {
				t.Fatal("default registry changed", err, expectedErr)
			}
		}
		if err := boot.Close(); err != nil {
			t.Fatal(err)
		}
		diagnostic, err := service.Doctor(t.Context(), workspace, state, cfg)
		if err != nil || slices.Contains(diagnostic.Tools, "web_search") || slices.Contains(diagnostic.Tools, "web_fetch") != enabled {
			t.Fatal("doctor capability differs actual Boot", err, diagnostic.Tools)
		}

	}
}

func isolatedWebFetchHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(key, "")
	}
}
