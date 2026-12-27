// [INPUT]: 用户已明确授权的原生探索阶段，冻结模型、角色、问题与有效预算。
// [OUTPUT]: 每阶段只允许一次实际模型流/下游HTTP，实际用量完整后才回放给Core。
// [POS]: 仅Native明确选材发送，旧CLI/探测/普通Provider完全保持原路径。
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// One stage owns a single stream and one physical transport submission.
// It shares the unchanged Core Journal attempt ID and modelSendTransport intent.
type nativeDiscoveryWire struct {
	stage                     DiscoverySendStage
	protocol, model, question string
	mu                        sync.Mutex
	streamUsed, wireUsed      bool
	attempt                   domain.AttemptID
}

func newNativeDiscoveryWire(stage DiscoverySendStage, protocol, model, question string) *nativeDiscoveryWire {
	return &nativeDiscoveryWire{stage: stage, protocol: protocol, model: model, question: question}
}
func (w *nativeDiscoveryWire) valid(cfg config.Config) bool {
	if w == nil || cfg.Agent == nil || cfg.Preset != config.PresetAssistant || cfg.Agent.ID != w.stage.RoleID || cfg.Provider.Model != w.model || cfg.Provider.Protocol != w.protocol ||
		w.stage.MaxTurns != 1 || w.stage.Tools != 0 || w.stage.EffectiveOutputCap <= 0 || w.stage.EffectiveOutputCap > w.stage.OutputTokenBudget || w.stage.InputTokenBudget <= 0 || w.stage.InputTokenBudget > 24000 || w.stage.EffectiveOutputCap > 4000 || w.question == "" || len(w.question) > AssistantQuestionLimit {
		return false
	}
	if w.stage.RoleID != "discovery-planner" && w.stage.RoleID != "discovery-reviewer" {
		return false
	}
	return cfg.Agent.Fingerprint() == assistant.DiscoveryRole(w.stage.RoleID == "discovery-reviewer").Fingerprint()
}
func (w *nativeDiscoveryWire) requestOK(req ports.ModelRequest) bool {
	if req.Model != w.model || len(req.Tools) != 0 || len(req.Messages) != 2 {
		return false
	}
	system := assistant.DiscoveryRole(w.stage.RoleID == "discovery-reviewer").Instructions
	return reflect.DeepEqual(req.Messages[0], ports.Message{Role: "system", Content: system}) && reflect.DeepEqual(req.Messages[1], ports.Message{Role: "user", Content: w.question})
}

type nativeDiscoveryStrictProvider struct {
	next                  ports.Provider
	wire                  *nativeDiscoveryWire
	inputRate, outputRate float64
}

func (p nativeDiscoveryStrictProvider) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	w := p.wire
	if w == nil || p.next == nil || ctx.Err() != nil || !w.requestOK(req) {
		return ErrTaskConflict
	}
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a.ID == "" || a.RunID == "" || a.RemainingOutput < w.stage.EffectiveOutputCap {
		return ErrTaskConflict
	}
	w.mu.Lock()
	if w.streamUsed {
		w.mu.Unlock()
		return ErrTaskConflict
	}
	w.streamUsed = true
	w.attempt = a.ID
	w.mu.Unlock()
	a.RemainingOutput = w.stage.EffectiveOutputCap
	ctx = ports.WithModelAttempt(ctx, a)
	// Buffer only bounded contract output and a single known actual usage.
	// Nothing unverified is replayed into the Core response; never execute tools.
	var answer strings.Builder
	var usage *ports.Usage
	stop := strictAssistantProbeStops(w.protocol, 2)
	done, rejected := false, false
	if stop == "" {
		return ErrTaskConflict
	}
	streamErr := p.next.Stream(ctx, req, func(e ports.ModelEvent) (err error) {
		defer func() {
			if err != nil {
				rejected = true
			}
		}()
		if done || rejected || len(e.ProtocolBlocks) != 0 {
			return ErrTaskConflict
		}
		switch e.Kind {
		case ports.TextDelta:
			if answer.Len()+len(e.Text) > 2*AssistantQuestionLimit {
				return ErrTaskConflict
			}
			answer.WriteString(e.Text)
		case ports.UsageEvent:
			if e.Usage == nil || usage != nil {
				return ErrTaskConflict
			}
			u := *e.Usage
			if u.PromptTokens <= 0 || u.PromptTokens > w.stage.InputTokenBudget || u.CompletionTokens <= 0 || u.CompletionTokens > w.stage.EffectiveOutputCap || u.TotalTokens-u.CompletionTokens != u.PromptTokens {
				return ErrTaskConflict
			}
			if w.stage.MaxCostUSD > 0 && (p.inputRate <= 0 || p.outputRate <= 0 || !decimalProbeCostFits(u.PromptTokens, u.CompletionTokens, p.inputRate, p.outputRate, w.stage.MaxCostUSD)) {
				return ErrTaskConflict
			}
			usage = &u
		case ports.Done:
			if e.StopReason != stop {
				return ErrTaskConflict
			}
			done = true
		default:
			return ErrTaskConflict
		}
		return nil
	})
	if streamErr != nil || rejected || ctx.Err() != nil || !done || usage == nil || strings.TrimSpace(answer.String()) == "" || string(contract.Redact([]byte(answer.String()))) != answer.String() {
		return errors.New("native discovery response unconfirmed")
	}
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer.String()}); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: usage}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
}

// modelSendTransport observes/records the original attempt and runs the
// selected-plan guard immediately before invoking this downstream transport.
// This additional gate checks actual program-serialized cap and refuses a
// repeated HTTP call; it does not consume the plan guard a second time.
func (w *nativeDiscoveryWire) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.Body == nil {
		return nil, ErrTaskConflict
	}
	sent := false
	defer func() {
		if !sent {
			_ = req.Body.Close()
		}
	}()
	if req.Context().Err() != nil || req.Method != http.MethodPost || req.GetBody == nil || req.ContentLength <= 0 || req.ContentLength > 65536 || req.URL == nil || req.URL.User != nil {
		return nil, ErrTaskConflict
	}
	if req.URL.Scheme != "https" {
		ip := net.ParseIP(req.URL.Hostname())
		if req.URL.Scheme != "http" || ip == nil || !ip.IsLoopback() {
			return nil, ErrTaskConflict
		}
	}
	a, ok := ports.CurrentModelAttempt(req.Context())
	if !ok || a.ID == "" || a.RunID == "" || a.RemainingOutput != w.stage.EffectiveOutputCap {
		return nil, ErrTaskConflict
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, ErrTaskConflict
	}
	raw, err := io.ReadAll(io.LimitReader(body, 65537))
	closeErr := body.Close()
	if err != nil || closeErr != nil || int64(len(raw)) != req.ContentLength || !strictAssistantProbeWireCap(w.protocol, raw, w.stage.EffectiveOutputCap) {
		return nil, ErrTaskConflict
	}
	w.mu.Lock()
	if !w.streamUsed || w.wireUsed || a.ID != w.attempt || req.Context().Err() != nil {
		w.mu.Unlock()
		return nil, ErrTaskConflict
	}
	w.wireUsed = true
	w.mu.Unlock()
	// New direct HTTP/1.1 connection, no proxy or pooled retries. Remote response
	// or provider billing is not inferred from this one local submission.
	next := &http.Transport{DialContext: (&net.Dialer{Timeout: 30 * time.Second}).DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	defer next.CloseIdleConnections()
	sent = true
	return next.RoundTrip(req)
}
