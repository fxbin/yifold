package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/ports"
)

func nativeContinuationFixture(t *testing.T, answer func(int) string) (Service, config.Config, string, NativePersonalChatView, *int) {
	t.Helper()
	state := t.TempDir()
	base := admissionFixtureConfig()
	role := "organizer"
	nativeChatTestAdmission(t, state, base, role)
	calls := new(int)
	s := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		return nativeChatTestProvider(func(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			*calls++
			if cfg.Agent.ID != role || len(req.Tools) != 0 || req.Messages[0].Content != cfg.Agent.Instructions {
				t.Fatal("role changed")
			}
			if *calls == 1 && len(req.Messages) != 2 {
				t.Fatal("first context injected", req)
			}
			if *calls > 1 && len(req.Messages) != 3 {
				t.Fatal("continuation context missing/extra", req)
			}
			if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer(*calls)}); e != nil {
				return e
			}
			if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 50, CompletionTokens: 10, TotalTokens: 60}}); e != nil {
				return e
			}
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		}), nil
	}}
	q := NativePersonalChatRequest{Role: role, Question: "first synthetic question"}
	loader := func() (*config.Config, string) { return &base, "configured" }
	p, e := s.previewNativePersonalChat(t.Context(), state, q, loader)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	r, e := s.confirmNativePersonalChat(t.Context(), state, NativePersonalChatConfirmRequest{q, p.ChatID, p.RunID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest, true}, loader)
	if e != nil || r.Status != "completed" {
		t.Fatal(r, e)
	}
	return s, base, state, r, calls
}

func TestNativePersonalChatContinuationFullHistoryCap(t *testing.T) {
	s, base, state, first, calls := nativeContinuationFixture(t, func(n int) string { return fmt.Sprintf("fixture reply %d", n) })
	ctx := t.Context()
	loader := func() (*config.Config, string) { return &base, "configured" }
	tail := first.RunID
	for i := 1; i <= 4; i++ {
		history, e := s.ReadNativePersonalChatConversation(ctx, state, first.ChatID)
		if e != nil || history.Status != "verified" || history.TailRunID != tail || len(history.Turns) != i {
			t.Fatal(history, e)
		}
		q := NativePersonalChatContinuationRequest{ChatID: first.ChatID, TailRunID: tail, Question: fmt.Sprintf("synthetic next question %d", i)}
		before := followupStateSnapshot(t, state)
		p, e := s.previewNativePersonalChatContinuation(ctx, state, q, loader)
		if e != nil || p.Status != "reviewable" || p.HistoryTurns != i || p.HistoryDigest != history.HistoryDigest || p.MaxOutputTokens > 4000 || p.RunID == tail {
			t.Fatal(p, e)
		}
		prefix := agent.SessionContextBlock("")
		if !strings.HasPrefix(p.HistoryText, prefix) {
			t.Fatal("missing Core prefix")
		}
		var actual struct {
			History []struct{ Question, Answer string }
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(p.HistoryText, prefix)), &actual) != nil || len(actual.History) != i {
			t.Fatal(actual)
		}
		for j, row := range actual.History {
			if row.Question != history.Turns[j].Question || row.Answer != history.Turns[j].Answer {
				t.Fatal("history changed", row)
			}
		}
		c := NativePersonalChatContinuationConfirmRequest{q, p.RunID, p.HistoryDigest, p.ReviewDigest, *p.CreatedAt, *p.ValidUntil, true, true}
		for _, edit := range []func(*NativePersonalChatContinuationConfirmRequest){
			func(v *NativePersonalChatContinuationConfirmRequest) { v.AllowHistorySend = false }, func(v *NativePersonalChatContinuationConfirmRequest) { v.AllowModelSend = false }, func(v *NativePersonalChatContinuationConfirmRequest) { v.HistoryDigest = v.ReviewDigest }, func(v *NativePersonalChatContinuationConfirmRequest) { v.Question += " altered" }, func(v *NativePersonalChatContinuationConfirmRequest) { v.RunID = "run_1_AAAAAAAAAAAAAAAAAAAAAA" },
		} {
			bad := c
			edit(&bad)
			if _, e = s.confirmNativePersonalChatContinuation(ctx, state, bad, loader); e == nil {
				t.Fatal("tampered consent")
			}
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || *calls != i {
			t.Fatal("preview or malformed claim wrote")
		}
		r, e := s.confirmNativePersonalChatContinuation(ctx, state, c, loader)
		if e != nil || r.Status != "completed" || r.RunID != p.RunID || r.PreviousRunID != tail || r.HistoryDigest != p.HistoryDigest || r.Question != q.Question || *calls != i+1 {
			t.Fatal(r, e, *calls)
		}
		cold, e := s.ReadNativePersonalChatTurnStatus(ctx, state, first.ChatID, p.RunID)
		if e != nil || !reflect.DeepEqual(cold, r) {
			t.Fatal(cold, e)
		}
		if _, e = s.confirmNativePersonalChatContinuation(ctx, state, c, loader); e == nil || *calls != i+1 {
			t.Fatal("old tail replay")
		}
		tail = p.RunID
	}
	final, e := s.ReadNativePersonalChatConversation(ctx, state, first.ChatID)
	if e != nil || final.Status != "blocked" || final.Reason != "history_limit" || len(final.Turns) != 5 || final.TailRunID != "" || final.HistoryDigest != "" {
		t.Fatal(final, e)
	}
	p, e := s.previewNativePersonalChatContinuation(ctx, state, NativePersonalChatContinuationRequest{first.ChatID, tail, "sixth"}, loader)
	if e != nil || p.Status != "blocked" || p.Reason != "history_limit" || p.ReviewDigest != "" {
		t.Fatal(p, e)
	}
	root, e := s.ReadNativePersonalChatStatus(ctx, state, first.ChatID)
	if e != nil || !reflect.DeepEqual(root, first) || *calls != 5 {
		t.Fatal(root, e, *calls)
	}
}

func TestNativePersonalChatContinuationConfigAndHistoryBounds(t *testing.T) {
	for _, mode := range []string{"drift", "history_limit"} {
		t.Run(mode, func(t *testing.T) {
			s, base, state, first, calls := nativeContinuationFixture(t, func(n int) string {
				if mode == "history_limit" {
					return strings.Repeat("x", nativePersonalChatHistoryLimit)
				}
				return "fixture reply"
			})
			ctx := t.Context()
			if mode == "drift" {
				base.Provider.RequestTimeout = "17s"
			}
			p, e := s.previewNativePersonalChatContinuation(ctx, state, NativePersonalChatContinuationRequest{first.ChatID, first.RunID, "next"}, func() (*config.Config, string) { return &base, "configured" })
			want := "config_drift"
			if mode == "history_limit" {
				want = "history_limit"
			}
			if e != nil || p.Status != "blocked" || p.Reason != want || p.ReviewDigest != "" || p.HistoryText != "" || *calls != 1 {
				t.Fatal(p, e, *calls)
			}
		})
	}
}

func TestNativePersonalChatContinuationOldCLITailDoesNotBecomeNative(t *testing.T) {
	s, base, state, first, calls := nativeContinuationFixture(t, func(n int) string { return "fixture reply" })
	ctx := t.Context()
	execution, e := nativePersonalChatExecution(base, first.Role)
	if e != nil {
		t.Fatal(e)
	}
	legacy := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		return nativeChatTestProvider(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "private ordinary cli answer"}); e != nil {
				return e
			}
			if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 10, CompletionTokens: 10, TotalTokens: 20}}); e != nil {
				return e
			}
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		}), nil
	}}
	ordinary, e := legacy.AskAssistant(ctx, AssistantScope{StateDir: state, Config: execution}, AssistantMessage{SessionID: first.ChatID, Text: "private ordinary cli question"})
	if e != nil {
		t.Fatal(ordinary, e)
	}
	history, e := s.ReadNativePersonalChatConversation(ctx, state, first.ChatID)
	if e != nil || history.Status != "blocked" || history.Reason != "history_invalid" || len(history.Turns) != 1 || history.TailRunID != "" {
		t.Fatal(history, e)
	}
	raw, e := json.Marshal(history)
	if e != nil || strings.Contains(string(raw), "private ordinary cli") {
		t.Fatal("legacy leaked")
	}
	firstCold, e := s.ReadNativePersonalChatStatus(ctx, state, first.ChatID)
	if e != nil || !reflect.DeepEqual(firstCold, first) {
		t.Fatal(firstCold, e)
	}
	p, e := s.previewNativePersonalChatContinuation(ctx, state, NativePersonalChatContinuationRequest{first.ChatID, string(ordinary.ID), "new"}, func() (*config.Config, string) { return &base, "configured" })
	if e != nil || p.Status != "blocked" || p.Reason != "history_invalid" || *calls != 1 {
		t.Fatal(p, e, *calls)
	}
}

func TestNativePersonalChatContinuationClaimUnknownBlocksAnotherTurn(t *testing.T) {
	s, base, state, first, _ := nativeContinuationFixture(t, func(n int) string { return "first reply" })
	calls := 0
	s.NewProvider = func(config.Config) (ports.Provider, error) {
		return nativeChatTestProvider(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			calls++
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		}), nil
	}
	ctx := t.Context()
	loader := func() (*config.Config, string) { return &base, "configured" }
	q := NativePersonalChatContinuationRequest{first.ChatID, first.RunID, "new question"}
	p, e := s.previewNativePersonalChatContinuation(ctx, state, q, loader)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	c := NativePersonalChatContinuationConfirmRequest{q, p.RunID, p.HistoryDigest, p.ReviewDigest, *p.CreatedAt, *p.ValidUntil, true, true}
	r, e := s.confirmNativePersonalChatContinuation(ctx, state, c, loader)
	if e != nil || r.Status != "unconfirmed" || r.Answer != "" || r.Usage != nil || calls != 1 {
		t.Fatal(r, e, calls)
	}
	cold, e := s.ReadNativePersonalChatTurnStatus(ctx, state, first.ChatID, p.RunID)
	if e != nil || cold.Status != "unconfirmed" || cold.RunID != p.RunID {
		t.Fatal(cold, e)
	}
	history, e := s.ReadNativePersonalChatConversation(ctx, state, first.ChatID)
	if e != nil || history.Status != "blocked" || history.Reason != "continuation_claimed" || len(history.Turns) != 1 {
		t.Fatal(history, e)
	}
	another, e := s.previewNativePersonalChatContinuation(ctx, state, q, loader)
	if e != nil || another.Status != "blocked" || another.Reason != "continuation_claimed" || another.ReviewDigest != "" {
		t.Fatal(another, e)
	}
	if _, e = s.confirmNativePersonalChatContinuation(ctx, state, c, loader); e == nil || calls != 1 {
		t.Fatal("unknown replay")
	}
}
