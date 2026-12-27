package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativeChatMemoryTestFixture(t *testing.T, role, question, answer string) (Service, config.Config, string, NativePersonalChatView, *atomic.Int64) {
	t.Helper()
	state := t.TempDir()
	base := admissionFixtureConfig()
	nativeChatTestAdmission(t, state, base, role)
	calls := new(atomic.Int64)
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		return nativeChatTestProvider(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			calls.Add(1)
			if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer}); e != nil {
				return e
			}
			if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 50, CompletionTokens: 10, TotalTokens: 60}}); e != nil {
				return e
			}
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		}), nil
	}}
	loader := func() (*config.Config, string) { return &base, "configured" }
	q := NativePersonalChatRequest{Role: role, Question: question}
	p, e := s.previewNativePersonalChat(t.Context(), state, q, loader)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	r, e := s.confirmNativePersonalChat(t.Context(), state, NativePersonalChatConfirmRequest{q, p.ChatID, p.RunID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest, true}, loader)
	if e != nil || r.Status != "completed" || calls.Load() != 1 {
		t.Fatal(r, e, calls.Load())
	}
	return s, base, state, r, calls
}

func nativeChatMemoryTestRequest(t *testing.T, s Service, state string, first NativePersonalChatView) NativePersonalChatMemoryRequest {
	t.Helper()
	v, e := s.ReadNativePersonalChatConversation(t.Context(), state, first.ChatID)
	if e != nil || v.Status != "verified" {
		t.Fatal(v, e)
	}
	return NativePersonalChatMemoryRequest{ChatID: v.ChatID, RunID: first.RunID, Role: v.Role, HistoryDigest: v.HistoryDigest}
}

func nativeChatMemoryTestConfirm(t *testing.T, p NativePersonalChatMemoryPreview) NativePersonalChatMemoryConfirmRequest {
	t.Helper()
	if p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || p.Candidate == nil {
		t.Fatal(p)
	}
	return NativePersonalChatMemoryConfirmRequest{p.NativePersonalChatMemoryRequest, p.BaseDigest, p.RecordID, p.ReviewDigest, *p.ReviewedAt, *p.ValidUntil, true}
}

func assertNativeChatMemoryBlocked(t *testing.T, p NativePersonalChatMemoryPreview, reason string) {
	t.Helper()
	if p.Status != "blocked" || p.Reason != reason || p.BaseDigest != "" || p.RecordID != "" || p.ReviewDigest != "" || p.ReviewedAt != nil || p.ValidUntil != nil || p.Candidate != nil {
		t.Fatal(p)
	}
}

func TestNativePersonalChatMemoryStatementStrict(t *testing.T) {
	q := NativePersonalChatMemoryRequest{ChatID: domain.NewID("chat"), RunID: string(domain.NewRunID()), Role: "organizer"}
	for _, tc := range []struct {
		text, kind, want string
	}{
		{"  我偏好简短总结。 ", "preference", "我偏好简短总结"},
		{"我的目标是学习汉语！", "intent", "我的目标是学习汉语"},
		{"我的限制是每周一次;", "constraint", "我的限制是每周一次"},
		{"我希望每周复习，但考试期间暂停", "intent", "我希望每周复习，但考试期间暂停"},
		{"我更喜欢纸笔!", "preference", "我更喜欢纸笔"},
		{"我习惯早起；", "preference", "我习惯早起"},
		{"我偏好 简短总结 。", "preference", "我偏好 简短总结"},
		{"帮我推断偏好", "", ""},
		{"我偏好线上？", "", ""},
		{"我偏好线上?", "", ""},
		{"我偏好线上。请不要保存", "", ""},
		{"假如我是虚构角色：我偏好线上", "", ""},
		{"我希望学习。我只能周日。", "", ""},
		{"我偏好线上。。", "", ""},
		{"我偏好简短\t总结", "", ""},
		{"我偏好简短\n总结", "", ""},
		{"我偏好\u202e简短", "", ""},
		{"我偏好线上！后续仍要核对", "", ""},
		{"“我偏好线上”", "", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			e, ok := nativePersonalChatMemoryStatement(q, tc.text)
			if tc.kind == "" {
				if ok {
					t.Fatal("ambiguous statement accepted", e)
				}
				return
			}
			if !ok || e.Kind != tc.kind || e.Text != tc.want || e.Source != "用户自述 "+q.ChatID+" / "+q.RunID {
				t.Fatal(e, ok)
			}
		})
	}
}

func TestNativePersonalChatMemorySelectedRunAndColdReceipt(t *testing.T) {
	s, base, state, first, calls := nativeChatMemoryTestFixture(t, "organizer", "  我偏好简洁的书面总结。 ", "我希望把模型回答误存为记忆")
	ctx := t.Context()
	initial := nativeChatMemoryTestRequest(t, s, state, first)
	next := NativePersonalChatContinuationRequest{ChatID: first.ChatID, TailRunID: first.RunID, Question: "我希望每周复习！"}
	loader := func() (*config.Config, string) { return &base, "configured" }
	cp, e := s.previewNativePersonalChatContinuation(ctx, state, next, loader)
	if e != nil || cp.Status != "reviewable" {
		t.Fatal(cp, e)
	}
	c, e := s.confirmNativePersonalChatContinuation(ctx, state, NativePersonalChatContinuationConfirmRequest{next, cp.RunID, cp.HistoryDigest, cp.ReviewDigest, *cp.CreatedAt, *cp.ValidUntil, true, true}, loader)
	if e != nil || c.Status != "completed" || calls.Load() != 2 {
		t.Fatal(c, e, calls.Load())
	}
	q := nativeChatMemoryTestRequest(t, s, state, first)
	if q.HistoryDigest == initial.HistoryDigest {
		t.Fatal("tail advancement did not change history")
	}
	other, _, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = other.Add(PersonalEntry{Kind: "preference", Text: "其他角色独立资料"}, personal.DefaultTTL); e != nil {
		t.Fatal(e)
	}
	otherBefore, e := other.All()
	if e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	stale, e := s.PreviewNativePersonalChatMemory(ctx, state, initial)
	if e != nil {
		t.Fatal(e)
	}
	assertNativeChatMemoryBlocked(t, stale, "history_invalid")
	p, e := s.PreviewNativePersonalChatMemory(ctx, state, q)
	if e != nil || p.Status != "reviewable" || p.Candidate == nil || p.Candidate.Kind != "preference" || p.Candidate.Text != "我偏好简洁的书面总结" || p.Candidate.Source != "用户自述 "+q.ChatID+" / "+q.RunID || p.Candidate.TTLHours != 720 || p.Candidate.ExpiresAt != nil || !p.ValidUntil.Equal(p.ReviewedAt.Add(5*time.Minute)) {
		t.Fatal(p, e)
	}
	raw, e := json.Marshal(p)
	if e != nil || strings.Contains(string(raw), "模型回答误存") || strings.Contains(string(raw), "每周复习") || strings.Contains(string(raw), "其他角色独立资料") || strings.Contains(string(raw), state) {
		t.Fatal("preview leaked unrelated content", string(raw), e)
	}
	confirm := nativeChatMemoryTestConfirm(t, p)
	for _, edit := range []func(*NativePersonalChatMemoryConfirmRequest){
		func(v *NativePersonalChatMemoryConfirmRequest) { v.AllowMemorySave = false },
		func(v *NativePersonalChatMemoryConfirmRequest) { v.Role = "explorer" },
		func(v *NativePersonalChatMemoryConfirmRequest) { v.RunID = cp.RunID },
		func(v *NativePersonalChatMemoryConfirmRequest) { v.HistoryDigest = initial.HistoryDigest },
		func(v *NativePersonalChatMemoryConfirmRequest) { v.BaseDigest = p.ReviewDigest },
		func(v *NativePersonalChatMemoryConfirmRequest) { v.ReviewDigest = p.BaseDigest },
		func(v *NativePersonalChatMemoryConfirmRequest) { v.RecordID = domain.NewID("item") },
		func(v *NativePersonalChatMemoryConfirmRequest) {
			v.ReviewedAt = v.ReviewedAt.Add(time.Second)
			v.ValidUntil = v.ValidUntil.Add(time.Second)
		},
	} {
		bad := confirm
		edit(&bad)
		if _, e = s.ConfirmNativePersonalChatMemory(ctx, state, bad); e == nil {
			t.Fatal("tampered confirmation accepted")
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || calls.Load() != 2 {
		t.Fatal("preview or denial wrote state/constructed model")
	}
	r, e := s.ConfirmNativePersonalChatMemory(ctx, state, confirm)
	if e != nil || r.State != "applied" || r.RecordID != p.RecordID || r.BaseDigest != p.BaseDigest || r.ReviewDigest != p.ReviewDigest || r.NativePersonalChatMemoryRequest != q || r.NewDigest == "" || r.NewDigest == r.BaseDigest || r.CreatedAt == nil || r.ExpiresAt == nil || !r.ExpiresAt.Equal(r.CreatedAt.Add(personal.DefaultTTL)) {
		t.Fatal(r, e)
	}
	list, e := s.ListPersonalMemory(ctx, state, q.Role)
	if e != nil || list.BaseDigest != r.NewDigest || len(list.Items) != 1 || list.Items[0].ID != r.RecordID {
		t.Fatal(list, e)
	}
	detail, e := s.ReadPersonalMemoryDetail(ctx, state, PersonalMemoryDetailRequest{Role: q.Role, BaseDigest: list.BaseDigest, ID: r.RecordID})
	if e != nil || detail.Record.Text != p.Candidate.Text || detail.Record.Source != p.Candidate.Source || detail.Record.Kind != p.Candidate.Kind || !detail.Record.CreatedAt.Equal(*r.CreatedAt) || !detail.Record.ExpiresAt.Equal(*r.ExpiresAt) {
		t.Fatal(detail, e)
	}
	after, e := other.All()
	if e != nil || !reflect.DeepEqual(otherBefore, after) {
		t.Fatal("other role changed", e)
	}
	scope, _, e := nativePersonalMemoryScope(state, q.Role)
	if e != nil {
		t.Fatal(e)
	}
	candidates, e := s.MemoryCandidates(ctx, scope, q.ChatID)
	if e != nil || len(candidates) != 1 || candidates[0].Run != cp.RunID {
		t.Fatal("CLI reviewed dedup not preserved", candidates, e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.ConfirmNativePersonalChatMemory(ctx, state, confirm); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("duplicate confirmation wrote")
	}
	if _, e = scope.Close(r.RecordID, true); e != nil {
		t.Fatal(e)
	}
	p, e = s.PreviewNativePersonalChatMemory(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	assertNativeChatMemoryBlocked(t, p, "already_reviewed")
	if calls.Load() != 2 {
		t.Fatal("unexpected model call")
	}
}

func TestNativePersonalChatMemoryBlocksAnswerAndHistoricSource(t *testing.T) {
	for _, tc := range []struct{ question, reason string }{
		{"帮我概括偏好", "not_statement"},
		{"我偏好线上。这个只是举例，不代表自己", "not_statement"},
		{"我更喜欢纸笔。", "already_reviewed"},
	} {
		t.Run(tc.reason+tc.question, func(t *testing.T) {
			s, _, state, first, calls := nativeChatMemoryTestFixture(t, "explorer", tc.question, "我偏好把回答保存")
			q := nativeChatMemoryTestRequest(t, s, state, first)
			if tc.reason == "already_reviewed" {
				scope, _, e := nativePersonalMemoryScope(state, q.Role)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = scope.Add(PersonalEntry{Kind: "preference", Text: "旧自述", Source: "用户自述 " + q.ChatID + " / " + q.RunID}, time.Nanosecond); e != nil {
					t.Fatal(e)
				}
				time.Sleep(time.Millisecond)
			}
			before := followupStateSnapshot(t, state)
			p, e := s.PreviewNativePersonalChatMemory(t.Context(), state, q)
			if e != nil {
				t.Fatal(e)
			}
			assertNativeChatMemoryBlocked(t, p, tc.reason)
			q.Role = "organizer"
			p, e = s.PreviewNativePersonalChatMemory(t.Context(), state, q)
			if e != nil {
				t.Fatal(e)
			}
			assertNativeChatMemoryBlocked(t, p, "role_drift")
			if calls.Load() != 1 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("blocked preview wrote or built model")
			}
		})
	}
}

func TestNativePersonalChatMemoryExpiryLockAndOldCLITail(t *testing.T) {
	s, base, state, first, calls := nativeChatMemoryTestFixture(t, "organizer", "我的预算是100元", "fixture reply")
	ctx := t.Context()
	q := nativeChatMemoryTestRequest(t, s, state, first)
	old := time.Now().UTC().Add(-nativeChatMemoryReviewTTL)
	expired, e := s.prepareNativeChatMemory(ctx, state, q, domain.NewID("item"), old, old)
	if e != nil || expired.preview.Status != "reviewable" {
		t.Fatal(expired.preview, e)
	}
	before := followupStateSnapshot(t, state)
	if _, e = s.ConfirmNativePersonalChatMemory(ctx, state, nativeChatMemoryTestConfirm(t, expired.preview)); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("expired valid proof accepted")
	}
	p, e := s.PreviewNativePersonalChatMemory(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	confirm := nativeChatMemoryTestConfirm(t, p)
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	dir, hash, e := assistantStorage(root, q.ChatID)
	if e != nil {
		t.Fatal(e)
	}
	held, e := lock.AcquireExisting(workspaceLockPath(dir, hash))
	if e != nil {
		t.Fatal(e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.ConfirmNativePersonalChatMemory(ctx, state, confirm); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("busy workspace lock allowed memory write")
	}
	if e = held.Release(); e != nil {
		t.Fatal(e)
	}
	_, seed, e := nativePersonalMemoryScope(state, q.Role)
	if e != nil {
		t.Fatal(e)
	}
	held, e = lock.AcquirePrivate(filepath.Join(root, seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	before = followupStateSnapshot(t, state)
	r, e := s.ConfirmNativePersonalChatMemory(ctx, state, confirm)
	if e != nil || r.State != "unconfirmed" || r.RecordID != p.RecordID || r.ReviewDigest != p.ReviewDigest || r.BaseDigest != p.BaseDigest || r.NativePersonalChatMemoryRequest != q || r.NewDigest != "" || r.CreatedAt != nil || r.ExpiresAt != nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("unknown must retain original proof without invented success", r, e)
	}
	if e = held.Release(); e != nil {
		t.Fatal(e)
	}
	// Legacy CLI appends to the same session under its normal run lock.
	// Even its fully completed turn cannot become a new native chain.
	cfg, e := nativePersonalChatExecution(base, first.Role)
	if e != nil {
		t.Fatal(e)
	}
	legacy, e := s.AskAssistant(ctx, AssistantScope{StateDir: state, Config: cfg}, AssistantMessage{SessionID: first.ChatID, Text: "我希望旧CLI自述"})
	if e != nil || legacy.ID == "" || legacy.SessionID != first.ChatID {
		t.Fatal(legacy, e)
	}
	before = followupStateSnapshot(t, state)
	r, e = s.ConfirmNativePersonalChatMemory(ctx, state, confirm)
	if e == nil {
		t.Fatal("mixed old CLI tail reused proof", r)
	}
	// SQLite 的旧 mode=ro 连接在首次冷读时允许创建/更新准确的
	// WAL/SHM 侧车；不允许写主数据库、claim、记忆或其他任何路径。
	after := followupStateSnapshot(t, state)
	for _, name := range []string{"runs.db-wal", "runs.db-shm"} {
		path := filepath.Join(filepath.Dir(workspaceLockPath(dir, hash)), name)
		delete(before, path)
		delete(after, path)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("mixed-chain rejected but authoritative fixture changed")
	}
	history, e := s.AssistantHistory(ctx, state, first.ChatID)
	if e != nil || len(history) != 2 || string(history[0].RunID) != first.RunID || history[0].Question != first.Question || history[0].State != domain.RunCompleted || history[1].RunID != legacy.ID || history[1].Question != "我希望旧CLI自述" || history[1].State != domain.RunCompleted {
		t.Fatal("original logical journal runs changed", history, e)
	}
	p, e = s.PreviewNativePersonalChatMemory(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	assertNativeChatMemoryBlocked(t, p, "history_invalid")
	v, e := s.ReadNativePersonalChatConversation(ctx, state, first.ChatID)
	if e != nil || v.Status != "blocked" || v.Reason != "history_invalid" {
		t.Fatal("unexpected actual mixed CLI chain", v.Status, v.Reason, e)
	}
	last, e := s.AssistantHistory(ctx, state, first.ChatID)
	if e != nil || !reflect.DeepEqual(history, last) {
		t.Fatal("repeated read changed original logical journal", e)
	}
	latest := followupStateSnapshot(t, state)
	for _, name := range []string{"runs.db-wal", "runs.db-shm"} {
		delete(latest, filepath.Join(filepath.Dir(workspaceLockPath(dir, hash)), name))
	}
	if !reflect.DeepEqual(before, latest) {
		t.Fatal("blocked preview changed authoritative fixture")
	}
	if calls.Load() != 2 {
		t.Fatal("unexpected model call", calls.Load())
	}
}

func TestNativePersonalChatMemoryConcurrentAndCASDrift(t *testing.T) {
	s, _, state, first, calls := nativeChatMemoryTestFixture(t, "organizer", "我习惯周末阅读", "fixture reply")
	ctx := t.Context()
	q := nativeChatMemoryTestRequest(t, s, state, first)
	old, e := s.PreviewNativePersonalChatMemory(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	scope, _, e := nativePersonalMemoryScope(state, q.Role)
	if e != nil {
		t.Fatal(e)
	}
	other, e := scope.Add(PersonalEntry{Kind: "intent", Text: "原独立资料"}, personal.DefaultTTL)
	if e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	if _, e = s.ConfirmNativePersonalChatMemory(ctx, state, nativeChatMemoryTestConfirm(t, old)); e == nil || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("stale memory CAS")
	}
	p, e := s.PreviewNativePersonalChatMemory(ctx, state, q)
	if e != nil {
		t.Fatal(e)
	}
	confirm := nativeChatMemoryTestConfirm(t, p)
	type result struct {
		r   NativePersonalChatMemoryReceipt
		err error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			r, e := s.ConfirmNativePersonalChatMemory(ctx, state, confirm)
			results <- result{r, e}
		}()
	}
	wg.Wait()
	close(results)
	applied := 0
	for got := range results {
		if got.err == nil && got.r.State == "applied" {
			applied++
			if got.r.RecordID != p.RecordID {
				t.Fatal(got)
			}
		} else if got.err == nil && got.r.State != "unconfirmed" {
			t.Fatal(got)
		}
	}
	rows, e := scope.All()
	if e != nil || len(rows) != 2 || applied != 1 || !reflect.DeepEqual(rows[0], other) || rows[1].ID != p.RecordID || calls.Load() != 1 {
		t.Fatal("wrong concurrent or CAS result", applied, rows, e, calls.Load())
	}
}
