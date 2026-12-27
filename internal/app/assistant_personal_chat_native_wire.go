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
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// nativePersonalChatWire is independent of the old discovery role gate. It allows precisely one stream and one downstream HTTP request for the original first turn.
type nativePersonalChatWire struct {
	claim                   nativePersonalChatClaim
	base, system, question  string
	priorBlock, priorDigest string
	mu                      sync.Mutex
	streamUsed, wireUsed    bool
	attempt                 domain.AttemptID
	dispatchGuard           func(context.Context) error
}

func newNativePersonalChatWire(c nativePersonalChatClaim, base, system, question string) *nativePersonalChatWire {
	return &nativePersonalChatWire{claim: c, base: base, system: system, question: question}
}
func (w *nativePersonalChatWire) valid(cfg config.Config) bool {
	if w == nil || cfg.Agent == nil || cfg.Agent.ID != w.claim.Role || cfg.Agent.Instructions != w.system || cfg.Agent.Fingerprint() != w.claim.AgentDigest || cfg.Fingerprint() != w.claim.ConfigFingerprint || cfg.Preset != config.PresetAssistant || len(cfg.AssistantAccess) != 0 || cfg.Budget.MaxTurns != 1 || cfg.Provider.Model != w.claim.Model || cfg.Provider.Protocol != w.claim.Protocol || cfg.Provider.BaseURL != w.base {
		return false
	}
	d, e := nativePersonalChatRole(w.claim.Role)
	if e != nil || d.Fingerprint() != cfg.Agent.Fingerprint() {
		return false
	}
	if w.claim.Memory != nil {
		if w.dispatchGuard == nil || w.priorBlock == "" || w.priorDigest != w.claim.Memory.ContextDigest {
			return false
		}
		prefix := agent.PersonalMemoryContextBlock("")
		if !strings.HasPrefix(w.priorBlock, prefix) {
			return false
		}
		pd, e := nativePersonalChatMemoryContextDigest(strings.TrimPrefix(w.priorBlock, prefix))
		if e != nil || pd != w.priorDigest {
			return false
		}
	} else if w.dispatchGuard != nil {
		return false
	} else if w.priorBlock != "" {
		prefix := agent.SessionContextBlock("")
		if !strings.HasPrefix(w.priorBlock, prefix) {
			return false
		}
		pd, e := nativePersonalChatPriorDigest(strings.TrimPrefix(w.priorBlock, prefix))
		if e != nil || pd != w.priorDigest {
			return false
		}
	} else if w.priorDigest != "" {
		return false
	}
	q, e := nativePersonalChatQuestionDigest(w.question)
	return e == nil && q == w.claim.QuestionDigest && nativePersonalChatText(w.question, AssistantQuestionLimit) && w.claim.MaxInputTokens > 0 && w.claim.MaxInputTokens <= 24000 && w.claim.MaxPromptTokens > 0 && w.claim.MaxPromptTokens <= w.claim.MaxInputTokens && w.claim.MaxOutputTokens > 0 && w.claim.MaxOutputTokens <= 4000
}
func (w *nativePersonalChatWire) requestOK(req ports.ModelRequest) bool {
	expected := []ports.Message{{Role: "system", Content: w.system}}
	if w.priorBlock != "" {
		expected = append(expected, ports.Message{Role: "user", Content: w.priorBlock})
	}
	expected = append(expected, ports.Message{Role: "user", Content: w.question})
	return req.Model == w.claim.Model && len(req.Tools) == 0 && reflect.DeepEqual(req.Messages, expected)
}

type nativePersonalChatStrictProvider struct {
	next                  ports.Provider
	wire                  *nativePersonalChatWire
	guard                 func(context.Context) error
	inputRate, outputRate float64
}

func validNativePersonalChatUsage(c nativePersonalChatClaim, u ports.Usage) bool {
	return u.PromptTokens > 0 && u.PromptTokens <= c.MaxPromptTokens && u.PromptTokens <= c.MaxInputTokens && u.CompletionTokens > 0 && u.CompletionTokens <= c.MaxOutputTokens && u.TotalTokens-u.CompletionTokens == u.PromptTokens
}

func (p nativePersonalChatStrictProvider) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	w := p.wire
	if w == nil || p.next == nil || p.guard == nil || ctx.Err() != nil || !w.requestOK(req) {
		return ErrTaskConflict
	}
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a.ID == "" || a.RunID != w.claim.RunID || a.RemainingOutput < w.claim.MaxOutputTokens {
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
	if e := p.guard(ctx); e != nil {
		return e
	}
	a.RemainingOutput = w.claim.MaxOutputTokens
	ctx = ports.WithModelAttempt(ctx, a)
	var answer strings.Builder
	var usage *ports.Usage
	stop := strictAssistantProbeStops(w.claim.Protocol, 2)
	if stop == "" {
		return ErrTaskConflict
	}
	done, rejected := false, false
	if w.claim.Memory != nil && w.claim.Synthetic {
		if w.dispatchGuard == nil {
			return ErrTaskConflict
		}
		if e := w.dispatchGuard(ctx); e != nil {
			return e
		}
		now := time.Now().UTC()
		if !now.Before(w.claim.ValidUntil) || !now.Before(w.claim.Memory.ExpiresAt) || ctx.Err() != nil {
			return ErrTaskConflict
		}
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
			if answer.Len()+len(e.Text) > nativePersonalChatAnswerLimit {
				return ErrTaskConflict
			}
			answer.WriteString(e.Text)
		case ports.UsageEvent:
			if e.Usage == nil || usage != nil || !validNativePersonalChatUsage(w.claim, *e.Usage) {
				return ErrTaskConflict
			}
			u := *e.Usage
			if w.claim.MaxCostUSD > 0 && (p.inputRate <= 0 || p.outputRate <= 0 || !decimalProbeCostFits(u.PromptTokens, u.CompletionTokens, p.inputRate, p.outputRate, w.claim.MaxCostUSD)) {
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
	if streamErr != nil || rejected || ctx.Err() != nil || !done || usage == nil || !nativePersonalChatText(answer.String(), nativePersonalChatAnswerLimit) {
		return errors.New("native personal chat response unconfirmed")
	}
	if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer.String()}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: usage}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
}

func nativePersonalChatKnownKeys(v map[string]any, allowed ...string) bool {
	for k := range v {
		if !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}
func nativePersonalChatNoTools(v map[string]any) bool {
	if t, ok := v["tools"]; ok {
		list, isList := t.([]any)
		if !isList || len(list) != 0 {
			return false
		}
	}
	if choice, ok := v["tool_choice"]; ok {
		if choice == "auto" || choice == "none" {
			return true
		}
		if m, ok := choice.(map[string]any); ok && len(m) == 1 && (m["type"] == "auto" || m["type"] == "none") {
			return true
		}
		return false
	}
	return true
}

// wireBodyOK independently verifies the actual program-serialized content,
// including the two exact messages, no tool blocks, and the effective cap.
func (w *nativePersonalChatWire) wireBodyOK(raw []byte) bool {
	if len(raw) == 0 || len(raw) > 65536 || !strictAssistantProbeWireCap(w.claim.Protocol, raw, w.claim.MaxOutputTokens) {
		return false
	}
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil || !nativePersonalChatNoTools(v) {
		return false
	}
	sys, user := w.system, w.question
	switch w.claim.Protocol {
	case config.ProtocolOpenAIChatCompletions:
		expected := []any{map[string]any{"role": "system", "content": sys}}
		if w.priorBlock != "" {
			expected = append(expected, map[string]any{"role": "user", "content": w.priorBlock})
		}
		expected = append(expected, map[string]any{"role": "user", "content": user})
		return nativePersonalChatKnownKeys(v, "model", "messages", "tools", "stream", "stream_options", "max_tokens", "temperature", "top_p", "reasoning_effort", "tool_choice") && v["model"] == w.claim.Model && v["stream"] == true && reflect.DeepEqual(v["messages"], expected) && reflect.DeepEqual(v["stream_options"], map[string]any{"include_usage": true})
	case config.ProtocolOpenAIResponses:
		expected := []any{map[string]any{"type": "message", "role": "system", "content": sys}}
		if w.priorBlock != "" {
			expected = append(expected, map[string]any{"type": "message", "role": "user", "content": w.priorBlock})
		}
		expected = append(expected, map[string]any{"type": "message", "role": "user", "content": user})
		return nativePersonalChatKnownKeys(v, "model", "input", "tools", "stream", "max_output_tokens", "temperature", "top_p", "tool_choice") && v["model"] == w.claim.Model && v["stream"] == true && reflect.DeepEqual(v["input"], expected)
	case config.ProtocolAnthropicMessages:
		expected := []any{}
		if w.priorBlock != "" {
			expected = append(expected, map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": w.priorBlock}}})
		}
		expected = append(expected, map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": user}}})
		return nativePersonalChatKnownKeys(v, "model", "max_tokens", "messages", "system", "tools", "stream", "temperature", "top_p", "tool_choice") && v["model"] == w.claim.Model && v["stream"] == true && v["system"] == sys && reflect.DeepEqual(v["messages"], expected)
	case config.ProtocolGeminiGenerate:
		expected := []any{}
		if w.priorBlock != "" {
			expected = append(expected, map[string]any{"role": "user", "parts": []any{map[string]any{"text": w.priorBlock}}})
		}
		expected = append(expected, map[string]any{"role": "user", "parts": []any{map[string]any{"text": user}}})
		system := map[string]any{"role": "system", "parts": []any{map[string]any{"text": sys}}}
		generation, ok := v["generationConfig"].(map[string]any)
		return ok && nativePersonalChatKnownKeys(generation, "maxOutputTokens", "temperature", "topP") && nativePersonalChatKnownKeys(v, "contents", "tools", "generationConfig", "systemInstruction") && reflect.DeepEqual(v["contents"], expected) && reflect.DeepEqual(v["systemInstruction"], system)
	}
	return false
}
func (w *nativePersonalChatWire) endpoint() string {
	u, e := url.Parse(strings.TrimRight(w.base, "/"))
	if e != nil {
		return ""
	}
	path := strings.TrimRight(u.Path, "/")
	switch w.claim.Protocol {
	case config.ProtocolOpenAIChatCompletions:
		u.Path = path + "/chat/completions"
	case config.ProtocolOpenAIResponses:
		u.Path = path + "/v1/responses"
	case config.ProtocolAnthropicMessages:
		u.Path = path + "/v1/messages"
	case config.ProtocolGeminiGenerate:
		u.Path = path + "/v1beta/models/" + url.PathEscape(w.claim.Model) + ":streamGenerateContent"
		u.RawQuery = "alt=sse"
	default:
		return ""
	}
	return u.String()
}

// RoundTrip is only reached after the durable model intent and the explicit
// admission/claim guard. The transport is a new direct HTTP/1.1 connection.
func (w *nativePersonalChatWire) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.Body == nil {
		return nil, ErrTaskConflict
	}
	sent := false
	defer func() {
		if !sent {
			_ = req.Body.Close()
		}
	}()
	if req.Context().Err() != nil || req.Method != http.MethodPost || req.URL == nil || req.URL.User != nil || req.URL.String() != w.endpoint() || req.GetBody == nil || req.ContentLength <= 0 || req.ContentLength > 65536 {
		return nil, ErrTaskConflict
	}
	if req.URL.Scheme != "https" {
		ip := net.ParseIP(req.URL.Hostname())
		if req.URL.Scheme != "http" || ip == nil || !ip.IsLoopback() {
			return nil, ErrTaskConflict
		}
	}
	a, ok := ports.CurrentModelAttempt(req.Context())
	if !ok || a.ID == "" || a.RunID != w.claim.RunID || a.RemainingOutput != w.claim.MaxOutputTokens {
		return nil, ErrTaskConflict
	}
	body, e := req.GetBody()
	if e != nil {
		return nil, ErrTaskConflict
	}
	raw, e := io.ReadAll(io.LimitReader(body, 65537))
	closeErr := body.Close()
	if e != nil || closeErr != nil || int64(len(raw)) != req.ContentLength || !w.wireBodyOK(raw) {
		return nil, ErrTaskConflict
	}
	w.mu.Lock()
	if !w.streamUsed || w.wireUsed || a.ID != w.attempt || req.Context().Err() != nil {
		w.mu.Unlock()
		return nil, ErrTaskConflict
	}
	w.wireUsed = true
	w.mu.Unlock()
	next := &http.Transport{DialContext: (&net.Dialer{Timeout: 30 * time.Second}).DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	defer next.CloseIdleConnections()
	// Send the exact bytes just checked and hashed by the outer model intent;
	// never trust a differing live Body or allow the transport to replay it.
	if e := req.Body.Close(); e != nil {
		return nil, ErrTaskConflict
	}
	checked := req.Clone(req.Context())
	checked.Body = io.NopCloser(bytes.NewReader(raw))
	checked.GetBody = nil
	// 最终核对是本次明确选材许可的线性化点，不持资料锁跨HTTP响应。
	if w.claim.Memory != nil {
		if w.dispatchGuard == nil {
			return nil, ErrTaskConflict
		}
		if e := w.dispatchGuard(checked.Context()); e != nil {
			_ = checked.Body.Close()
			return nil, e
		}
		now := time.Now().UTC()
		if !now.Before(w.claim.ValidUntil) || !now.Before(w.claim.Memory.ExpiresAt) || checked.Context().Err() != nil {
			_ = checked.Body.Close()
			return nil, ErrTaskConflict
		}
	}
	sent = true
	return next.RoundTrip(checked)
}
