package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 内置四协议必须在实际发送前看到选定资料的最后拒绝。构造和持久预留可以发生，但不出网或重派。
func TestSelectedDiscoveryGuardStopsPhysicalSend(t *testing.T) {
	for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolGeminiGenerate, config.ProtocolOpenAIResponses} {
		t.Run(protocol, func(t *testing.T) {
			state := t.TempDir()
			var calls, guards atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer server.Close()
			t.Setenv("YIFOLD_SELECTION_GUARD_FIXTURE", "fixture-not-a-real-key")
			cfg := config.Defaults()
			cfg.Preset = config.PresetAssistant
			cfg.Provider.BaseURL = server.URL
			cfg.Provider.Protocol = protocol
			cfg.Provider.Model = "fake"
			cfg.Provider.APIKeyEnv = "YIFOLD_SELECTION_GUARD_FIXTURE"
			cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
			svc := Service{selectedDiscoveryGuard: func(_ context.Context) error {
				guards.Add(1)
				files, err := filepath.Glob(filepath.Join(state, modelSendsDir, "*.intent.json"))
				if err != nil || len(files) != 1 {
					t.Fatal("最后检查必须在持久发送意图之后", files, err)
				}
				return errors.New("selected decision withdrawn")
			}}
			ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: 17})
			for range 2 {
				p, err := svc.withModelState(state).provider(cfg, t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				if err = p.Stream(ctx, ports.ModelRequest{Model: "fake", Messages: []ports.Message{{Role: "user", Content: "fixture-selected"}}}, func(ports.ModelEvent) error { return nil }); err == nil {
					t.Fatal("revoked selected send accepted")
				}
			}
			if calls.Load() != 0 || guards.Load() != 1 {
				t.Fatal("physical send or retry", calls.Load(), guards.Load())
			}
			files, err := os.ReadDir(filepath.Join(state, modelSendsDir))
			if err != nil || len(files) != 1 {
				t.Fatal("拒绝后不得伪造响应头或删除预留", files, err)
			}
		})
	}
}
