package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

const nativeMemoryChatFixtureText = "我偏好简洁明确的结论"

func nativeChatWithMemoryAdoptedFixture(t *testing.T) (string, PersonalRecord, string) {
	t.Helper()
	// Run the actual preceding native self-statement adoption path, not an
	// invented memory proof or manually labelled test-only conversation.
	s, _, state, first, calls := nativeChatMemoryTestFixture(t, "organizer", nativeMemoryChatFixtureText+"。", "不要把此模型回答当成用户资料")
	q := nativeChatMemoryTestRequest(t, s, state, first)
	p, e := s.PreviewNativePersonalChatMemory(t.Context(), state, q)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	receipt, e := s.ConfirmNativePersonalChatMemory(t.Context(), state, nativeChatMemoryTestConfirm(t, p))
	if e != nil || receipt.State != "applied" || calls.Load() != 1 {
		t.Fatal(receipt, e, calls.Load())
	}
	scope, seed, e := nativePersonalMemoryScope(state, "organizer")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = scope.Add(PersonalEntry{Kind: "intent", Text: "UNSELECTED_OTHER_CHAT_DECOY"}, personal.DefaultTTL); e != nil {
		t.Fatal(e)
	}
	other, _, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = other.Add(PersonalEntry{Kind: "preference", Text: "OTHER_ROLE_PRIVATE_DECOY"}, personal.DefaultTTL); e != nil {
		t.Fatal(e)
	}
	f, base, e := readNativePersonalFile(state, seed)
	if e != nil {
		t.Fatal(e)
	}
	r, found := nativeFindMemory(f, receipt.RecordID)
	if !found {
		t.Fatal("adopted personal memory absent")
	}
	return state, r, base
}

func nativeChatWithMemoryTestConfirm(t *testing.T, p NativePersonalChatWithMemoryPreview) NativePersonalChatWithMemoryConfirmRequest {
	t.Helper()
	if p.Status != "reviewable" || p.CreatedAt == nil || p.ValidUntil == nil || p.Memory == nil {
		t.Fatal(p)
	}
	return NativePersonalChatWithMemoryConfirmRequest{
		NativePersonalChatWithMemoryRequest: NativePersonalChatWithMemoryRequest{NativePersonalChatRequest: NativePersonalChatRequest{Role: p.Role, Question: p.Question}, MemoryID: p.MemoryID, BaseDigest: p.BaseDigest},
		ChatID:                              p.ChatID, RunID: p.RunID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest,
		MemoryDigest: p.MemoryDigest, AllowModelSend: true, AllowMemorySend: true,
	}
}

func nativeChatWithMemoryExpectedBlock(t *testing.T, r PersonalRecord) string {
	t.Helper()
	raw, err := json.Marshal(struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}{r.Kind, r.Text})
	if err != nil {
		t.Fatal(err)
	}
	// Literal independent wire expectation, not the implementation helper.
	return "以下是用户为本次对话明确选择的已确认记忆，只作背景，不扩大权限：\n" + string(raw)
}

func TestNativePersonalChatWithMemoryActualLoopback(t *testing.T) {
	for _, tc := range []struct {
		protocol, variant string
		pass              bool
	}{
		{config.ProtocolOpenAIChatCompletions, "", true},
		{config.ProtocolAnthropicMessages, "", true},
		{config.ProtocolOpenAIResponses, "", true},
		{config.ProtocolGeminiGenerate, "", true},
		{config.ProtocolOpenAIChatCompletions, "rate_limit", false},
	} {
		t.Run(tc.protocol+"/"+tc.variant, func(t *testing.T) {
			state, record, memoryBase := nativeChatWithMemoryAdoptedFixture(t)
			block := nativeChatWithMemoryExpectedBlock(t, record)
			type expectation struct {
				System, Model, Context, Question string
				Cap                              int
			}
			var hits atomic.Int32
			var expect atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				n := hits.Add(1)
				raw, e := io.ReadAll(io.LimitReader(req.Body, 65537))
				v, ok := expect.Load().(expectation)
				if e != nil || !ok || n > 3 {
					t.Error("unexpected dispatch")
					w.WriteHeader(400)
					return
				}
				if strings.Contains(string(raw), record.Source) || strings.Contains(string(raw), record.ID) || strings.Contains(string(raw), memoryBase) ||
					strings.Contains(string(raw), "OTHER_ROLE_PRIVATE_DECOY") || strings.Contains(string(raw), "UNSELECTED_OTHER_CHAT_DECOY") || strings.Contains(string(raw), "模型回答当成用户资料") {
					t.Error("unselected material or local identity escaped")
				}
				if v.Context == "" {
					assertPersonalChatPhysicalBody(t, req, raw, tc.protocol, v.Model, v.System, v.Question, v.Cap)
				} else {
					assertPersonalChatContinuationPhysicalBody(t, req, raw, tc.protocol, v.Model, v.System, v.Context, v.Question, v.Cap)
				}
				if tc.variant == "rate_limit" {
					w.WriteHeader(429)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, assistantProbeSyntheticFrames(tc.protocol, 2, ""))
			}))
			defer srv.Close()
			cfg := assistantProbeLoopbackConfig(t, srv.URL+"/v1", tc.protocol)
			cfg.Provider.Admission = config.ProviderAdmissionOptional
			stage := personalChatPhysicalAdmissionFixture(t, state, cfg, "organizer")
			loader := func() (*config.Config, string) { return &cfg, "configured" }
			s := Service{}
			ctx := t.Context()
			q := NativePersonalChatWithMemoryRequest{NativePersonalChatRequest: NativePersonalChatRequest{Role: "organizer", Question: "请给我本周的一个复习建议"}, MemoryID: record.ID, BaseDigest: memoryBase}
			before := followupStateSnapshot(t, state)
			p, e := s.previewNativePersonalChatWithMemory(ctx, state, q, loader)
			if e != nil || p.Status != "reviewable" || p.Memory == nil || p.MemoryID != record.ID || p.BaseDigest != memoryBase ||
				p.Memory.ID != record.ID || p.Memory.Text != record.Text || p.Memory.Kind != record.Kind || p.Memory.Source != record.Source ||
				!p.Memory.CreatedAt.Equal(record.Created) || !p.Memory.ExpiresAt.Equal(*record.Expires) || p.MemoryText != block ||
				p.MemoryDigest == "" || p.MemoryDigest == p.ReviewDigest || p.MemoryDigest == p.BaseDigest || p.MaxRequests != 1 || p.MaxOutputTokens > 4000 || hits.Load() != 0 {
				t.Fatal(p, e, hits.Load())
			}
			confirm := nativeChatWithMemoryTestConfirm(t, p)
			for _, mutate := range []func(*NativePersonalChatWithMemoryConfirmRequest){
				func(v *NativePersonalChatWithMemoryConfirmRequest) { v.AllowModelSend = false },
				func(v *NativePersonalChatWithMemoryConfirmRequest) { v.AllowMemorySend = false },
				func(v *NativePersonalChatWithMemoryConfirmRequest) { v.MemoryDigest = v.ReviewDigest },
				func(v *NativePersonalChatWithMemoryConfirmRequest) { v.BaseDigest = v.MemoryDigest },
				func(v *NativePersonalChatWithMemoryConfirmRequest) { v.MemoryID = domain.NewID("item") },
				func(v *NativePersonalChatWithMemoryConfirmRequest) { v.Question += "修改" },
			} {
				bad := confirm
				mutate(&bad)
				if _, e = s.confirmNativePersonalChatWithMemory(ctx, state, bad, loader); e == nil || hits.Load() != 0 {
					t.Fatal("tampered permission dispatched", e)
				}
			}
			// Old first-turn confirmation must not accept the memory-specific proof.
			old := NativePersonalChatConfirmRequest{NativePersonalChatRequest: q.NativePersonalChatRequest, ChatID: p.ChatID, RunID: p.RunID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowModelSend: true}
			if _, e = s.confirmNativePersonalChat(ctx, state, old, loader); e == nil {
				t.Fatal("memory proof reused as old consent")
			}
			if hits.Load() != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("preview or deny changed state or model")
			}
			expect.Store(expectation{System: stage.Agent.Instructions, Model: stage.Provider.Model, Context: block, Question: q.Question, Cap: p.MaxOutputTokens})
			r, e := s.confirmNativePersonalChatWithMemory(ctx, state, confirm, loader)
			if e != nil || hits.Load() != 1 || r.ChatID != p.ChatID || r.RunID != p.RunID || r.MemoryID != record.ID || r.MemoryDigest != p.MemoryDigest || r.ReviewDigest != p.ReviewDigest {
				t.Fatal(r, e, hits.Load())
			}
			if tc.pass {
				if r.Status != "completed" || r.Verification != "physical" || r.Question != q.Question || r.Answer != "ok" || r.Usage == nil || r.Usage.TotalTokens != r.Usage.PromptTokens+r.Usage.CompletionTokens {
					t.Fatal(r)
				}
			} else if r.Status != "unconfirmed" || r.Answer != "" || r.Usage != nil {
				t.Fatal("unknown became success", r)
			}
			root, e := assistantRoot(state)
			if e != nil {
				t.Fatal(e)
			}
			dir, _, e := assistantStorage(root, p.ChatID)
			if e != nil {
				t.Fatal(e)
			}
			intentPaths, e := filepath.Glob(filepath.Join(dir, modelSendsDir, "*.intent.json"))
			if e != nil || len(intentPaths) != 1 {
				t.Fatal(intentPaths, e)
			}
			intentRaw, e := os.ReadFile(intentPaths[0])
			var intent modelSendIntent
			if e != nil || json.Unmarshal(intentRaw, &intent) != nil || string(intent.Run) != p.RunID || intent.PersonalContextDigest != p.MemoryDigest {
				t.Fatal("physical intent did not bind selected context", intent, e)
			}
			if tc.pass && tc.protocol == config.ProtocolOpenAIChatCompletions {
				// Alter only the canonical context proof in the isolated physical-send intent.
				intent.PersonalContextDigest = p.BaseDigest
				bad, e := json.Marshal(intent)
				if e != nil || os.WriteFile(intentPaths[0], bad, 0600) != nil {
					t.Fatal("fixture edit", e)
				}
				changed, e := s.ReadNativePersonalChatStatus(ctx, state, p.ChatID)
				if e != nil || changed.Status != "unconfirmed" || changed.Answer != "" || changed.Usage != nil || hits.Load() != 1 {
					t.Fatal(changed, e)
				}
				if e = os.WriteFile(intentPaths[0], intentRaw, 0600); e != nil {
					t.Fatal(e)
				}
				restored, e := s.ReadNativePersonalChatStatus(ctx, state, p.ChatID)
				if e != nil || !reflect.DeepEqual(restored, r) || hits.Load() != 1 {
					t.Fatal(restored, e)
				}
			}
			if _, e = s.confirmNativePersonalChatWithMemory(ctx, state, confirm, loader); e == nil || hits.Load() != 1 {
				t.Fatal("memory dispatch replayed")
			}
			scope, _, e := nativePersonalMemoryScope(state, "organizer")
			if e != nil {
				t.Fatal(e)
			}
			if _, e = scope.Close(record.ID, true); e != nil {
				t.Fatal(e)
			}
			cold, e := s.ReadNativePersonalChatStatus(ctx, state, p.ChatID)
			if e != nil || !reflect.DeepEqual(cold, r) || hits.Load() != 1 {
				t.Fatal("cold receipt depended on live memory/replayed", cold, r, e)
			}
			// For a memory-assisted first turn, ordinary new chats and explicit
			// continuation retain their old behavior, not a persistent memory grant.
			if tc.pass && tc.protocol == config.ProtocolOpenAIChatCompletions {
				plain := NativePersonalChatRequest{Role: "organizer", Question: "一个不带资料的新问题"}
				pp, e := s.previewNativePersonalChat(ctx, state, plain, loader)
				if e != nil || pp.Status != "reviewable" {
					t.Fatal(pp, e)
				}
				expect.Store(expectation{System: stage.Agent.Instructions, Model: stage.Provider.Model, Question: plain.Question, Cap: pp.MaxOutputTokens})
				ordinary, e := s.confirmNativePersonalChat(ctx, state, NativePersonalChatConfirmRequest{plain, pp.ChatID, pp.RunID, *pp.CreatedAt, *pp.ValidUntil, pp.ReviewDigest, true}, loader)
				if e != nil || ordinary.Status != "completed" || ordinary.MemoryID != "" || ordinary.MemoryDigest != "" || hits.Load() != 2 {
					t.Fatal(ordinary, e, hits.Load())
				}
				conv, e := s.ReadNativePersonalChatConversation(ctx, state, r.ChatID)
				if e != nil || conv.Status != "verified" || len(conv.Turns) != 1 || conv.Turns[0].RunID != r.RunID {
					t.Fatal(conv, e)
				}
				next := NativePersonalChatContinuationRequest{ChatID: r.ChatID, TailRunID: r.RunID, Question: "下一条普通续问"}
				np, e := s.previewNativePersonalChatContinuation(ctx, state, next, loader)
				if e != nil || np.Status != "reviewable" || strings.Contains(np.HistoryText, nativeMemoryChatFixtureText) || strings.Contains(np.HistoryText, "明确选择的已确认记忆") {
					t.Fatal(np, e)
				}
				expect.Store(expectation{System: stage.Agent.Instructions, Model: stage.Provider.Model, Context: np.HistoryText, Question: next.Question, Cap: np.MaxOutputTokens})
				nr, e := s.confirmNativePersonalChatContinuation(ctx, state, NativePersonalChatContinuationConfirmRequest{next, np.RunID, np.HistoryDigest, np.ReviewDigest, *np.CreatedAt, *np.ValidUntil, true, true}, loader)
				if e != nil || nr.Status != "completed" || nr.MemoryID != "" || nr.MemoryDigest != "" || hits.Load() != 3 {
					t.Fatal(nr, e, hits.Load())
				}
			}
		})
	}
}

func TestNativePersonalChatWithMemorySelectionDrift(t *testing.T) {
	for _, mode := range []string{"role", "withdraw", "rewrite", "base", "expire", "config", "admission"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			state := t.TempDir()
			cfg := admissionFixtureConfig()
			nativeChatTestAdmission(t, state, cfg, "organizer")
			var calls atomic.Int64
			s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				calls.Add(1)
				return nil, ErrTaskConflict
			}}
			scope, seed, e := nativePersonalMemoryScope(state, "organizer")
			if e != nil {
				t.Fatal(e)
			}
			ttl := personal.DefaultTTL
			if mode == "expire" {
				ttl = 500 * time.Millisecond
			}
			record, e := scope.Add(PersonalEntry{Kind: "preference", Text: "我偏好简洁"}, ttl)
			if e != nil {
				t.Fatal(e)
			}
			_, base, e := readNativePersonalFile(state, seed)
			if e != nil {
				t.Fatal(e)
			}
			q := NativePersonalChatWithMemoryRequest{NativePersonalChatRequest: NativePersonalChatRequest{Role: "organizer", Question: "请给一个建议"}, MemoryID: record.ID, BaseDigest: base}
			loader := func() (*config.Config, string) { return &cfg, "configured" }
			p, e := s.previewNativePersonalChatWithMemory(ctx, state, q, loader)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			c := nativeChatWithMemoryTestConfirm(t, p)
			switch mode {
			case "role":
				q.Role, c.Role = "explorer", "explorer"
			case "withdraw":
				if _, e = scope.Close(record.ID, true); e != nil {
					t.Fatal(e)
				}
			case "rewrite":
				pr, e := scope.CorrectMemory(ctx, record.ID, "我偏好详细", "")
				if e != nil {
					t.Fatal(e)
				}
				if _, e = scope.CorrectMemory(ctx, record.ID, "我偏好详细", pr.Digest); e != nil {
					t.Fatal(e)
				}
			case "base":
				if _, e = scope.Add(PersonalEntry{Kind: "intent", Text: "独立记录"}, personal.DefaultTTL); e != nil {
					t.Fatal(e)
				}
			case "expire":
				time.Sleep(time.Until(*record.Expires) + 5*time.Millisecond)
			case "config":
				cfg.Provider.RequestTimeout = "21s"
			case "admission":
				execution, e := nativePersonalChatExecution(cfg, q.Role)
				if e != nil {
					t.Fatal(e)
				}
				root, e := assistantRoot(state)
				if e != nil {
					t.Fatal(e)
				}
				hash, e := WorkspaceHash(root, execution)
				if e != nil {
					t.Fatal(e)
				}
				profile, fp, e := admissionProfile(execution)
				if e != nil {
					t.Fatal(e)
				}
				rows, e := readProviderAdmissionPartitionPinned(root, hash, fp)
				if e != nil {
					t.Fatal(e)
				}
				head, e := provider.ResolveChainHead(rows)
				if e != nil || head == nil {
					t.Fatal(head, e)
				}
				decision := *head
				decision.DecisionFingerprint, decision.SupersedesDecisionFingerprint = "", head.DecisionFingerprint
				decision.Decision, decision.DecidedAt, decision.Reason = provider.DecisionRejected, time.Now().UTC(), "synthetic admission revocation"
				if _, e = RecordMaintainerProviderAdmission(ctx, root, hash, decision, profile.Selection); e != nil {
					t.Fatal(e)
				}
			}
			before := followupStateSnapshot(t, state)
			blocked, e := s.previewNativePersonalChatWithMemory(ctx, state, q, loader)
			if mode == "config" {
				if e != nil || blocked.Status != "reviewable" || blocked.ReviewDigest == p.ReviewDigest {
					t.Fatal(blocked, e)
				}
			} else {
				reason := "memory_unavailable"
				if mode == "admission" {
					reason = "admission_required"
				}
				if e != nil || blocked.Status != "blocked" || blocked.Reason != reason || blocked.MemoryID != q.MemoryID || blocked.BaseDigest != q.BaseDigest || blocked.Memory != nil || blocked.MemoryText != "" || blocked.MemoryDigest != "" || blocked.ReviewDigest != "" || blocked.ChatID != "" || blocked.RunID != "" || blocked.ValidUntil != nil || blocked.CreatedAt != nil {
					t.Fatal(blocked, e)
				}
			}
			if _, e = s.confirmNativePersonalChatWithMemory(ctx, state, c, loader); e == nil || calls.Load() != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("changed memory dispatched/wrote", e)
			}
		})
	}
}

func TestNativePersonalChatWithMemoryFinalDispatchGuard(t *testing.T) {
	// Acquire the existing private role lock after preview. Current state is
	// readable and the claim can be consumed, but the final physical authorization
	// must fail under actual lock contention, before one loopback HTTP request.
	state, record, base := nativeChatWithMemoryAdoptedFixture(t)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		t.Error("request was dispatched without final memory lock")
		w.WriteHeader(500)
	}))
	defer server.Close()
	cfg := assistantProbeLoopbackConfig(t, server.URL+"/v1", config.ProtocolOpenAIChatCompletions)
	cfg.Provider.Admission = config.ProviderAdmissionOptional
	stage := personalChatPhysicalAdmissionFixture(t, state, cfg, "organizer")
	s, ctx := Service{}, t.Context()
	loader := func() (*config.Config, string) { return &cfg, "configured" }
	q := NativePersonalChatWithMemoryRequest{NativePersonalChatRequest: NativePersonalChatRequest{Role: "organizer", Question: "仅此合成问题"}, MemoryID: record.ID, BaseDigest: base}
	p, e := s.previewNativePersonalChatWithMemory(ctx, state, q, loader)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	c := nativeChatWithMemoryTestConfirm(t, p)
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	_, seed, e := nativePersonalMemoryScope(state, q.Role)
	if e != nil {
		t.Fatal(e)
	}
	held, e := lock.AcquireExisting(filepath.Join(root, seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.confirmNativePersonalChatWithMemory(ctx, state, c, loader)
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if e != nil || r.Status != "unconfirmed" || r.ChatID != p.ChatID || r.RunID != p.RunID || r.MemoryID != record.ID || r.MemoryDigest != p.MemoryDigest || r.Answer != "" || r.Usage != nil || hits.Load() != 0 {
		t.Fatal(r, e, hits.Load())
	}
	cold, e := s.ReadNativePersonalChatStatus(ctx, state, p.ChatID)
	if e != nil || !reflect.DeepEqual(cold, r) || hits.Load() != 0 {
		t.Fatal(cold, r, e)
	}
	if _, e = s.confirmNativePersonalChatWithMemory(ctx, state, c, loader); e == nil || hits.Load() != 0 {
		t.Fatal("consumed unknown replayed")
	}
	dir, _, e := assistantStorage(root, p.ChatID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Resume(ctx, ResumeOptions{RunID: domain.RunID(p.RunID), Workspace: root, StateDir: dir, Config: stage}); e == nil || hits.Load() != 0 {
		t.Fatal("generic resume bypassed one-shot native memory consent", e)
	}
}

// Change the selected record after the durable model-send intent exists but
// before its physical dispatch, using only the local synthetic fixture clock.
func TestNativePersonalChatWithMemoryWithdrawAfterIntent(t *testing.T) {
	state, record, base := nativeChatWithMemoryAdoptedFixture(t)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		t.Error("late withdrawn memory dispatched")
		w.WriteHeader(500)
	}))
	defer server.Close()
	cfg := assistantProbeLoopbackConfig(t, server.URL+"/v1", config.ProtocolOpenAIChatCompletions)
	cfg.Provider.Admission = config.ProviderAdmissionOptional
	personalChatPhysicalAdmissionFixture(t, state, cfg, "organizer")
	ctx := t.Context()
	s := Service{}
	scope, _, err := nativePersonalMemoryScope(state, "organizer")
	if err != nil {
		t.Fatal(err)
	}
	var target string
	var changed atomic.Bool
	loader := func() (*config.Config, string) {
		if target != "" && !changed.Load() {
			paths, e := filepath.Glob(filepath.Join(target, modelSendsDir, "*.intent.json"))
			if e != nil {
				t.Error(e)
			}
			if len(paths) == 1 && changed.CompareAndSwap(false, true) {
				if _, e := scope.Close(record.ID, true); e != nil {
					t.Error(e)
				}
			}
		}
		return &cfg, "configured"
	}
	q := NativePersonalChatWithMemoryRequest{NativePersonalChatRequest: NativePersonalChatRequest{Role: "organizer", Question: "仅本次明确问题"}, MemoryID: record.ID, BaseDigest: base}
	p, err := s.previewNativePersonalChatWithMemory(ctx, state, q, loader)
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	root, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	target, _, err = assistantStorage(root, p.ChatID)
	if err != nil {
		t.Fatal(err)
	}
	confirm := nativeChatWithMemoryTestConfirm(t, p)
	r, err := s.confirmNativePersonalChatWithMemory(ctx, state, confirm, loader)
	if err != nil || !changed.Load() || hits.Load() != 0 || r.Status != "unconfirmed" || r.ChatID != p.ChatID || r.RunID != p.RunID || r.MemoryID != record.ID || r.MemoryDigest != p.MemoryDigest || r.Answer != "" || r.Usage != nil {
		t.Fatal("late withdrawal dispatch check", r, err, changed.Load(), hits.Load())
	}
	if _, err = s.confirmNativePersonalChatWithMemory(ctx, state, confirm, loader); err == nil || hits.Load() != 0 {
		t.Fatal("unknown replay", err)
	}
	cold, err := s.ReadNativePersonalChatStatus(ctx, state, p.ChatID)
	if err != nil || !reflect.DeepEqual(cold, r) || hits.Load() != 0 {
		t.Fatal(cold, err)
	}
}
