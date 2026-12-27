package app

import (
	"context"
	"encoding/json"
	"errors"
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

type nativeChatTestProvider func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (p nativeChatTestProvider) Stream(ctx context.Context, q ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return p(ctx, q, emit)
}

func nativeChatTestAdmission(t *testing.T, state string, base config.Config, role string) {
	t.Helper()
	cfg, e := nativePersonalChatExecution(base, role)
	if e != nil {
		t.Fatal(e)
	}
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(root, 0700); e != nil {
		t.Fatal(e)
	}
	profile, fp, e := admissionProfile(cfg)
	if e != nil {
		t.Fatal(e)
	}
	hash, e := WorkspaceHash(root, cfg)
	if e != nil {
		t.Fatal(e)
	}
	es, e := provider.OpenEvidenceStore(root, hash)
	if e != nil {
		t.Fatal(e)
	}
	ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion, Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved}, Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
	evidence, e := es.Append(&ev)
	if e != nil {
		t.Fatal(e)
	}
	decision := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evidence, Binding: provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: cfg.Fingerprint()}, Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic native personal chat"}
	if _, e = RecordMaintainerProviderAdmission(t.Context(), root, hash, decision, profile.Selection); e != nil {
		t.Fatal(e)
	}
}

func TestNativePersonalChatSyntheticExactAndConsent(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	base := admissionFixtureConfig()
	q := NativePersonalChatRequest{Role: "organizer", Question: "  synthetic question\n\tnext line "}
	loader := func() (*config.Config, string) { return &base, "configured" }
	hits, calls := 0, 0
	s := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		hits++
		if cfg.Agent.ID != q.Role || cfg.Budget.MaxTurns != 1 || len(cfg.AssistantAccess) != 0 {
			t.Fatal("unsafe plan")
		}
		return nativeChatTestProvider(func(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			calls++
			if len(r.Messages) != 2 || r.Messages[0].Content != cfg.Agent.Instructions || r.Messages[1].Content != q.Question || len(r.Tools) != 0 || r.Model != base.Provider.Model {
				t.Fatal("unexpected request", r)
			}
			if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "synthetic answer"}); e != nil {
				return e
			}
			if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30}}); e != nil {
				return e
			}
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		}), nil
	}}
	blocked, e := s.previewNativePersonalChat(ctx, state, q, func() (*config.Config, string) { return nil, "missing_connector" })
	if e != nil || blocked.Status != "blocked" || blocked.Reason != "missing_connector" || blocked.ReviewDigest != "" || hits != 0 {
		t.Fatal(blocked, e)
	}
	nativeChatTestAdmission(t, state, base, q.Role)
	before := followupStateSnapshot(t, state)
	p, e := s.previewNativePersonalChat(ctx, state, q, loader)
	if e != nil || p.Status != "reviewable" || p.CreatedAt == nil || p.ValidUntil == nil || p.RunID == "" || p.ChatID == "" || p.MaxRequests != 1 || p.MaxOutputTokens > 4000 || p.Question != q.Question || hits != 0 {
		t.Fatal(p, e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("preview wrote")
	}
	req := NativePersonalChatConfirmRequest{NativePersonalChatRequest: q, ChatID: p.ChatID, RunID: p.RunID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowModelSend: true}
	for _, edit := range []func(*NativePersonalChatConfirmRequest){func(c *NativePersonalChatConfirmRequest) { c.AllowModelSend = false }, func(c *NativePersonalChatConfirmRequest) { c.Question += "!" }, func(c *NativePersonalChatConfirmRequest) { c.RunID = "run_123_AAAAAAAAAAAAAAAAAAAAAA" }, func(c *NativePersonalChatConfirmRequest) { c.Role = "explorer" }} {
		bad := req
		edit(&bad)
		if _, e = s.confirmNativePersonalChat(ctx, state, bad, loader); e == nil {
			t.Fatal("tampered accepted")
		}
	}
	drift := base
	drift.Provider.RequestTimeout = "21s"
	if _, e = s.confirmNativePersonalChat(ctx, state, req, func() (*config.Config, string) { return &drift, "configured" }); e == nil {
		t.Fatal("operational timeout drift accepted")
	}
	if hits != 0 || calls != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("denied case wrote/provider built")
	}
	r, e := s.confirmNativePersonalChat(ctx, state, req, loader)
	if e != nil || r.Status != "completed" || r.ChatID != p.ChatID || r.RunID != p.RunID || r.Question != q.Question || r.Answer != "synthetic answer" || r.Verification != "synthetic" || r.Usage == nil || r.Usage.TotalTokens != 30 || hits != 1 || calls != 1 {
		t.Fatal(r, e, hits, calls)
	}
	cold, e := s.ReadNativePersonalChatStatus(ctx, state, p.ChatID)
	if e != nil || !reflect.DeepEqual(r, cold) {
		t.Fatal(cold, e)
	}
	if _, e = s.confirmNativePersonalChat(ctx, state, req, loader); e == nil || hits != 1 {
		t.Fatal("replay")
	}
	prod, e := (Service{}).ReadNativePersonalChatStatus(ctx, state, p.ChatID)
	if e != nil || prod.Status != "unconfirmed" || prod.Answer != "" || prod.Usage != nil {
		t.Fatal(prod, e)
	}
	js, e := json.Marshal(p)
	if e != nil || strings.Contains(string(js), base.Provider.APIKeyEnv) || strings.Contains(string(js), state) {
		t.Fatal("leaked private preview")
	}
}

func TestNativePersonalChatUnknownMissingUsageAndTool(t *testing.T) {
	for _, mode := range []string{"missing_usage", "tool", "error"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			state := t.TempDir()
			base := admissionFixtureConfig()
			q := NativePersonalChatRequest{Role: "explorer", Question: "synthetic question"}
			nativeChatTestAdmission(t, state, base, q.Role)
			calls := 0
			s := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
				return nativeChatTestProvider(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
					calls++
					if mode == "error" {
						return errors.New("synthetic error")
					}
					if mode == "tool" {
						return emit(ports.ModelEvent{Kind: ports.ToolCallEvent})
					}
					if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "not confirmed"}); e != nil {
						return e
					}
					return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
				}), nil
			}}
			loader := func() (*config.Config, string) { return &base, "configured" }
			p, e := s.previewNativePersonalChat(ctx, state, q, loader)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			c := NativePersonalChatConfirmRequest{q, p.ChatID, p.RunID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest, true}
			r, e := s.confirmNativePersonalChat(ctx, state, c, loader)
			if e != nil || r.Status != "unconfirmed" || r.Answer != "" || r.Usage != nil || calls != 1 {
				t.Fatal(r, e, calls)
			}
			if _, e = s.confirmNativePersonalChat(ctx, state, c, loader); e == nil || calls != 1 {
				t.Fatal("replay")
			}
		})
	}
}

func TestNativePersonalChatNoAdmissionAndExpiredProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		state := filepath.Join(t.TempDir(), "missing")
		base := admissionFixtureConfig()
		loader := func() (*config.Config, string) { return &base, "configured" }
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			t.Fatal("provider constructed without valid send")
			return nil, nil
		}}
		q := NativePersonalChatRequest{Role: "organizer", Question: "fixture"}
		p, e := s.previewNativePersonalChat(ctx, state, q, loader)
		if e != nil || p.Status != "blocked" || p.Reason != "admission_required" || p.AdmissionState != "missing" || p.ReviewDigest != "" || p.CreatedAt != nil || p.ChatID != "" || p.RunID != "" {
			t.Fatal(p, e)
		}
		if _, e = os.Stat(state); !os.IsNotExist(e) {
			t.Fatal("preview created root", e)
		}
		for _, question := range []string{" ", "bad\x00control", "unsafe\u202Econtrol", strings.Repeat("一", 2731)} {
			if _, e = s.previewNativePersonalChat(ctx, state, NativePersonalChatRequest{Role: q.Role, Question: question}, loader); e == nil {
				t.Fatal("invalid question accepted")
			}
		}
		if _, e = s.previewNativePersonalChat(ctx, state, NativePersonalChatRequest{Role: "custom", Question: "fixture"}, loader); e == nil {
			t.Fatal("custom identity")
		}
		nativeChatTestAdmission(t, state, base, q.Role)
		p, e = s.previewNativePersonalChat(ctx, state, q, loader)
		if e != nil || p.Status != "reviewable" {
			t.Fatal(p, e)
		}
		old := followupStateSnapshot(t, state)
		confirm := NativePersonalChatConfirmRequest{q, p.ChatID, p.RunID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest, true}
		time.Sleep(5 * time.Minute)
		if _, e = s.confirmNativePersonalChat(ctx, state, confirm, loader); e == nil {
			t.Fatal("expired approval")
		}
		if !reflect.DeepEqual(old, followupStateSnapshot(t, state)) {
			t.Fatal("expired proof wrote")
		}
	})
}

func TestNativePersonalChatCancelAndUsageCaps(t *testing.T) {
	for _, mode := range []string{"cancelled", "output_cap", "estimated_missing", "wrong_stop"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			state := t.TempDir()
			base := admissionFixtureConfig()
			q := NativePersonalChatRequest{Role: "explorer", Question: "synthetic cancel fixture"}
			nativeChatTestAdmission(t, state, base, q.Role)
			calls := 0
			s := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
				return nativeChatTestProvider(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
					calls++
					if mode == "cancelled" {
						cancel()
					}
					if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "unverified fixture"}); e != nil {
						return e
					}
					u := ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}
					if mode == "output_cap" {
						u.CompletionTokens = 4001
						u.TotalTokens = 4002
					}
					if mode == "estimated_missing" {
						u.CompletionTokens = 0
						u.TotalTokens = 1
					}
					if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &u}); e != nil {
						return e
					}
					stop := "stop"
					if mode == "wrong_stop" {
						stop = "length"
					}
					return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
				}), nil
			}}
			loader := func() (*config.Config, string) { return &base, "configured" }
			p, e := s.previewNativePersonalChat(ctx, state, q, loader)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			c := NativePersonalChatConfirmRequest{q, p.ChatID, p.RunID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest, true}
			r, e := s.confirmNativePersonalChat(ctx, state, c, loader)
			if e != nil || r.Status != "unconfirmed" || r.Answer != "" || r.Usage != nil || calls != 1 {
				t.Fatal(r, e, calls)
			}
			cold, e := s.ReadNativePersonalChatStatus(t.Context(), state, p.ChatID)
			if e != nil || cold.Status != "unconfirmed" || cold.Answer != "" || cold.Usage != nil {
				t.Fatal(cold, e)
			}
			if _, e = s.confirmNativePersonalChat(t.Context(), state, c, loader); e == nil || calls != 1 {
				t.Fatal("lost/cancelled replay")
			}
		})
	}
}

func TestNativePersonalChatWirePayloadRejectsExtraSources(t *testing.T) {
	for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolOpenAIResponses, config.ProtocolAnthropicMessages, config.ProtocolGeminiGenerate} {
		t.Run(protocol, func(t *testing.T) {
			w := newNativePersonalChatWire(nativePersonalChatClaim{Protocol: protocol, Model: "fixture", MaxOutputTokens: 7}, "https://example.test", "role exact", "question exact")
			var payload map[string]any
			switch protocol {
			case config.ProtocolOpenAIChatCompletions:
				payload = map[string]any{"model": "fixture", "stream": true, "stream_options": map[string]any{"include_usage": true}, "max_tokens": 7, "messages": []any{map[string]any{"role": "system", "content": "role exact"}, map[string]any{"role": "user", "content": "question exact"}}}
			case config.ProtocolOpenAIResponses:
				payload = map[string]any{"model": "fixture", "stream": true, "max_output_tokens": 7, "input": []any{map[string]any{"type": "message", "role": "system", "content": "role exact"}, map[string]any{"type": "message", "role": "user", "content": "question exact"}}}
			case config.ProtocolAnthropicMessages:
				payload = map[string]any{"model": "fixture", "stream": true, "max_tokens": 7, "system": "role exact", "messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "question exact"}}}}}
			case config.ProtocolGeminiGenerate:
				payload = map[string]any{"generationConfig": map[string]any{"maxOutputTokens": 7}, "systemInstruction": map[string]any{"role": "system", "parts": []any{map[string]any{"text": "role exact"}}}, "contents": []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "question exact"}}}}}
			}
			raw, e := json.Marshal(payload)
			if e != nil || !w.wireBodyOK(raw) {
				t.Fatal("valid fixture rejected", e)
			}
			for key, val := range map[string]any{"tools": []any{map[string]any{"function": "fixture"}}, "previous_response_id": "private", "extra": "fixture"} {
				bad := map[string]any{}
				for k, v := range payload {
					bad[k] = v
				}
				bad[key] = val
				raw, e = json.Marshal(bad)
				if e != nil || w.wireBodyOK(raw) {
					t.Fatal("extra payload accepted", key)
				}
			}
			if protocol == config.ProtocolGeminiGenerate {
				payload["contents"] = append(payload["contents"].([]any), map[string]any{"role": "user", "parts": []any{map[string]any{"text": "extra memory"}}})
			} else if protocol == config.ProtocolOpenAIResponses {
				payload["input"] = append(payload["input"].([]any), map[string]any{"type": "message", "role": "user", "content": "extra memory"})
			} else {
				payload["messages"] = append(payload["messages"].([]any), map[string]any{"role": "user", "content": "extra memory"})
			}
			raw, e = json.Marshal(payload)
			if e != nil || w.wireBodyOK(raw) {
				t.Fatal("extra message accepted")
			}
		})
	}
}
