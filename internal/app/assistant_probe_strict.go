// [INPUT]: 已明确确认并独占领取的用户级合成探测，固定合成工具与两程预算。
// [OUTPUT]: 每程独占物理意图、已知用量和严格合同证据，无用户材料或原始模型文本。
// [POS]: Native assistant probe 专属，普通 CLI 探测语义不变。
package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"reflect"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const assistantProbePrompt = "Call the contract_probe tool once with value set to 7, then reply with the single word: ok."
const assistantProbeSystem = "This is a protocol conformance check. First response: emit only the contract_probe tool call with value 7, no visible text. After the tool result, output exactly ok (lowercase, no punctuation or whitespace)."
const assistantProbeSchema = `{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"]}`
const assistantProbeDescription = "No-op probe tool used by YiFold to verify the function-call round trip."

type assistantProbeLegKey struct{}
type assistantProbeWireLeg struct {
	ordinal int
	attempt domain.AttemptID
}

type strictAssistantProbeWire struct {
	mu         sync.Mutex
	next       http.RoundTripper
	record     func(int, domain.AttemptID) error
	protocol   string
	cap, count int
}

// 单个专属 transport，在每次真正向底层交付 HTTP 前核对协议输出上限并落盘 ordinal。
// 仅证实本机下游提交，不推断远端收到、执行或计费。
func (w *strictAssistantProbeWire) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.Body == nil {
		return nil, ErrTaskConflict
	}
	sent := false
	defer func() {
		if !sent {
			_ = req.Body.Close()
		}
	}()
	if req.Context().Err() != nil || req.Method != http.MethodPost || req.GetBody == nil || req.ContentLength <= 0 || req.ContentLength > 16384 {
		return nil, ErrTaskConflict
	}
	leg, ok := req.Context().Value(assistantProbeLegKey{}).(assistantProbeWireLeg)
	attempt, has := ports.CurrentModelAttempt(req.Context())
	if !ok || !has || leg.attempt != attempt.ID || attempt.ID == "" || attempt.RunID != "" || attempt.RemainingOutput != w.cap {
		return nil, ErrTaskConflict
	}
	body, e := req.GetBody()
	if e != nil {
		return nil, ErrTaskConflict
	}
	raw, e := io.ReadAll(io.LimitReader(body, 16385))
	closeErr := body.Close()
	if e != nil || closeErr != nil || int64(len(raw)) != req.ContentLength || !strictAssistantProbeWireCap(w.protocol, raw, w.cap) {
		return nil, ErrTaskConflict
	}
	w.mu.Lock()
	if leg.ordinal != w.count+1 || leg.ordinal < 1 || leg.ordinal > 2 || w.record == nil || w.next == nil {
		w.mu.Unlock()
		return nil, ErrTaskConflict
	}
	if e = w.record(leg.ordinal, attempt.ID); e != nil {
		w.mu.Unlock()
		return nil, ErrTaskConflict
	}
	if req.Context().Err() != nil {
		w.mu.Unlock()
		return nil, ErrTaskConflict
	}
	w.count++
	w.mu.Unlock()
	sent = true
	return w.next.RoundTrip(req)
}

func (w *strictAssistantProbeWire) physicalCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.count
}

func strictAssistantProbeWireCap(protocol string, raw []byte, cap int) bool {
	var payload struct {
		MaxTokens        int `json:"max_tokens"`
		MaxOutputTokens  int `json:"max_output_tokens"`
		GenerationConfig *struct {
			MaxOutputTokens int `json:"maxOutputTokens"`
		} `json:"generationConfig"`
	}
	if cap <= 0 || json.Unmarshal(raw, &payload) != nil {
		return false
	}
	switch protocol {
	case config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages:
		return payload.MaxTokens == cap
	case config.ProtocolOpenAIResponses:
		return payload.MaxOutputTokens == cap
	case config.ProtocolGeminiGenerate:
		return payload.GenerationConfig != nil && payload.GenerationConfig.MaxOutputTokens == cap
	default:
		return false
	}
}

type strictAssistantProbeProvider struct {
	client    ports.Provider
	plan      AssistantProbePlan
	first     *ports.ToolCall
	attempted int
	legs      []AssistantProbeLeg
	// Synthetic injected Provider only exists in isolated App tests; it has no HTTP transport.
	fixtureRecord func(int, domain.AttemptID) error
	fixtureCount  int
}

func strictAssistantProbeJSON(raw json.RawMessage, expected string) bool {
	var b bytes.Buffer
	return len(raw) > 0 && len(raw) <= 1024 && json.Compact(&b, raw) == nil && b.String() == expected
}
func strictAssistantProbeCall(call *ports.ToolCall) bool {
	if call == nil || call.Name != "contract_probe" || !strictAssistantProbeJSON(call.Arguments, `{"value":7}`) || len(call.ID) < 1 || len(call.ID) > 128 {
		return false
	}
	for _, c := range call.ID {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func strictAssistantProbeStops(protocol string, leg int) string {
	switch protocol {
	case config.ProtocolOpenAIChatCompletions:
		if leg == 1 {
			return "tool_calls"
		}
		return "stop"
	case config.ProtocolAnthropicMessages:
		if leg == 1 {
			return "tool_use"
		}
		return "end_turn"
	case config.ProtocolOpenAIResponses:
		return "completed"
	case config.ProtocolGeminiGenerate:
		return "STOP"
	}
	return ""
}
func (p *strictAssistantProbeProvider) requestOK(req ports.ModelRequest, leg int) bool {
	if req.Model != p.plan.Model || len(req.Tools) != 1 || len(req.Messages) != 2*leg-1 {
		return false
	}
	t := req.Tools[0]
	if t.Name != "contract_probe" || t.Description != assistantProbeDescription || !strictAssistantProbeJSON(t.Parameters, assistantProbeSchema) {
		return false
	}
	if !reflect.DeepEqual(req.Messages[0], ports.Message{Role: "user", Content: assistantProbePrompt}) {
		return false
	}
	if leg == 1 {
		return true
	}
	if p.first == nil {
		return false
	}
	a, r := req.Messages[1], req.Messages[2]
	return a.Role == "assistant" && a.Content == "" && a.ToolCallID == "" && len(a.ProtocolBlocks) == 0 && len(a.ToolCalls) == 1 && strictAssistantProbeCall(&a.ToolCalls[0]) && a.ToolCalls[0].ID == p.first.ID && reflect.DeepEqual(r, ports.Message{Role: "tool", ToolCallID: p.first.ID, Content: providerProbeToolResult})
}

// 仅在整程完整验证后回放给通用证据构造器，第一程不完整时绝不触发第二程。
// 工具只为固定无副作用回送，不执行任何工具。
func (p *strictAssistantProbeProvider) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.attempted++
	leg := p.attempted
	if leg > 2 || ctx.Err() != nil || !p.requestOK(req, leg) || p.client == nil || strictAssistantProbeStops(p.plan.Protocol, leg) == "" {
		return ErrTaskConflict
	}
	a, ok := ports.CurrentModelAttempt(ctx)
	cap := p.plan.PerRequestMaxOutputTokens
	if !ok || a.ID == "" || a.RunID != "" || cap <= 0 || a.RemainingOutput < cap {
		return ErrTaskConflict
	}
	a.RemainingOutput = cap
	ctx = ports.WithModelAttempt(ctx, a)
	ctx = context.WithValue(ctx, assistantProbeLegKey{}, assistantProbeWireLeg{leg, a.ID})
	if p.fixtureRecord != nil {
		if p.fixtureRecord(leg, a.ID) != nil {
			return ErrTaskConflict
		}
		p.fixtureCount++
	}
	req.Messages = append([]ports.Message{{Role: "system", Content: assistantProbeSystem}}, req.Messages...)
	var call *ports.ToolCall
	var usage *ports.Usage
	done := false
	var txt string
	expectedStop := strictAssistantProbeStops(p.plan.Protocol, leg)
	rejected := false
	streamErr := p.client.Stream(ctx, req, func(e ports.ModelEvent) (eventErr error) {
		defer func() {
			if eventErr != nil {
				rejected = true
			}
		}()
		if rejected || done || len(e.ProtocolBlocks) != 0 {
			return ErrTaskConflict
		}
		switch e.Kind {
		case ports.TextDelta:
			if len(txt)+len(e.Text) > 16 || leg == 1 && e.Text != "" {
				return ErrTaskConflict
			}
			txt += e.Text
		case ports.ToolCallEvent:
			if leg != 1 || call != nil || !strictAssistantProbeCall(e.ToolCall) {
				return ErrTaskConflict
			}
			c := *e.ToolCall
			c.Arguments = append(json.RawMessage(nil), c.Arguments...)
			call = &c
		case ports.UsageEvent:
			if usage != nil || e.Usage == nil {
				return ErrTaskConflict
			}
			u := *e.Usage
			if u.PromptTokens <= 0 || u.PromptTokens > p.plan.PerRequestMaxInputTokens || u.CompletionTokens <= 0 || u.CompletionTokens > cap || u.TotalTokens-u.CompletionTokens != u.PromptTokens {
				return ErrTaskConflict
			}
			usage = &u
		case ports.Done:
			if e.StopReason != expectedStop {
				return ErrTaskConflict
			}
			done = true
		default:
			return ErrTaskConflict
		}
		return nil
	})
	if usage != nil {
		p.legs = append(p.legs, AssistantProbeLeg{Request: leg, InputTokens: usage.PromptTokens, OutputTokens: usage.CompletionTokens, TotalTokens: usage.TotalTokens, UsageKnown: true})
	}
	if rejected || streamErr != nil || ctx.Err() != nil || !done || usage == nil || leg == 1 && (call == nil || txt != "") || leg == 2 && (call != nil || txt != "ok") {
		return ErrTaskConflict
	}
	if leg == 1 {
		p.first = call
		if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}); err != nil {
			return err
		}
	} else if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: txt}); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: usage}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: expectedStop})
}

// runStrictAssistantProbe 只能由已持久领取的确认流程调用。四协议原工厂均 DisableRetry；
// 专属新连接与拒重定向保证 adapter 到下游最多两次，不复用连接，不用隐式代理。
func (service Service) runStrictAssistantProbe(ctx context.Context, root string, base config.Config, plan AssistantProbePlan, recordLeg func(int, domain.AttemptID) error) (AssistantProbeObservation, error) {
	observation := AssistantProbeObservation{Result: ProviderProbeInconclusive, Legs: []AssistantProbeLeg{}}
	if plan.Status != "reviewable" || plan.MaxRequests != 2 || plan.PerRequestMaxOutputTokens <= 0 || plan.PerRequestMaxOutputTokens > 1024 || plan.TotalMaxOutputTokens != 2*plan.PerRequestMaxOutputTokens || plan.PerRequestMaxInputTokens <= 0 || plan.PerRequestMaxInputTokens > 4096 || plan.TotalMaxInputTokens != 2*plan.PerRequestMaxInputTokens || plan.MaxWallSeconds <= 0 || plan.MaxWallSeconds > 180 || recordLeg == nil {
		return observation, ErrTaskConflict
	}
	if base.Provider.Model != plan.Model || base.Provider.Protocol != plan.Protocol || base.Preset != config.PresetAssistant {
		return observation, ErrTaskConflict
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(plan.MaxWallSeconds)*time.Second)
	defer cancel()
	// Do not let an existing transport or HTTP2 reused stream retry a non-idempotent probe.
	next := &http.Transport{DialContext: (&net.Dialer{Timeout: 30 * time.Second}).DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	defer next.CloseIdleConnections()
	wire := &strictAssistantProbeWire{next: next, record: recordLeg, protocol: plan.Protocol, cap: plan.PerRequestMaxOutputTokens}
	guard := &strictAssistantProbeProvider{plan: plan, legs: []AssistantProbeLeg{}}
	options := CheckProviderOptions{Config: base, Workspace: root, StateDir: root, ProbeTools: true}
	result, e := service.checkProviderWithFactory(ctx, options, func(cfg config.Config, workspace string) (ports.Provider, error) {
		if ctx.Err() != nil {
			return nil, ErrTaskConflict
		}
		if service.NewProvider != nil {
			// Tests explicitly install an isolated fake; no actual credential or network assembly.
			client, err := service.NewProvider(cfg)
			if err != nil || client == nil {
				return nil, ErrTaskConflict
			}
			guard.client = client
			guard.fixtureRecord = recordLeg
			return guard, nil
		}
		client, err := service.providerWithCredentialPolicy(cfg, workspace, refuseBuilderRedirect, false, false, nil, modelSendTransport{stateDir: root, protocol: plan.Protocol, next: wire}, "", false, assistantProbeCredential)
		if err != nil || client == nil {
			return nil, ErrTaskConflict
		}
		guard.client = client
		return guard, nil
	})
	observation.RequestCount = wire.physicalCount() + guard.fixtureCount
	observation.Legs = guard.legs
	if e != nil {
		return observation, errors.New("assistant probe result unconfirmed")
	}
	// Failed/partial responses cannot imply that a charged request was absent. Only strict success returns verified evidence.
	if result.Result == ProviderProbePass && result.ToolRoundtrip == ToolRoundtripOK && result.UsageStreamed && observation.RequestCount == 2 && len(guard.legs) == 2 && result.EvidenceFingerprint != "" {
		observation.Result = ProviderProbePass
		observation.EvidenceFingerprint = result.EvidenceFingerprint
		return observation, nil
	}
	if observation.RequestCount > 0 {
		return observation, errors.New("assistant probe result unconfirmed")
	}
	observation.Result = ProviderProbeFail
	return observation, nil
}
