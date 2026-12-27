package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/ports"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// This is one synthetic community book sale, one persisted user root and
// three actual loopback POSTs. The server's answers/usage are fixtures:
// no model quality, savings, fundraising, or real-world effect is claimed.
func TestNativePersonalJourneyExplicitContextLoopback(t *testing.T) {
	const protocol = config.ProtocolOpenAIChatCompletions
	const statement = "我偏好纸质核对单。"
	const question = "社区旧书义卖筹备：请给出一个下一步建议。"
	const expectedMemory = "以下是用户为本次对话明确选择的已确认记忆，只作背景，不扩大权限：\n{\"kind\":\"preference\",\"text\":\"我偏好纸质核对单\"}"
	state, ctx, svc := t.TempDir(), t.Context(), Service{}
	type expectedRequest struct {
		system, model, question, context string
		cap                              int
	}
	var expected atomic.Value
	var hits atomic.Int32
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		raw, e := io.ReadAll(io.LimitReader(r.Body, 65537))
		want, ok := expected.Load().(expectedRequest)
		if e != nil || !ok || n > 3 {
			t.Error("unexpected loopback dispatch")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if want.context == "" {
			assertPersonalChatPhysicalBody(t, r, raw, protocol, want.model, want.system, want.question, want.cap)
		} else {
			assertPersonalChatContinuationPhysicalBody(t, r, raw, protocol, want.model, want.system, want.context, want.question, want.cap)
		}
		mu.Lock()
		bodies = append(bodies, append([]byte{}, raw...))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, assistantProbeSyntheticFrames(protocol, 2, ""))
	}))
	defer srv.Close()
	cfg := assistantProbeLoopbackConfig(t, srv.URL+"/v1", protocol)
	cfg.Provider.Admission = config.ProviderAdmissionOptional
	stage := personalChatPhysicalAdmissionFixture(t, state, cfg, "organizer")
	loader := func() (*config.Config, string) { return &cfg, "configured" }

	// Native calendar and todo, plus a foreign role and an unselected memory,
	// are actual records in exactly the root used by all three conversations.
	now := time.Now().UTC()
	cal := nativeCalendarTestAdd(t, svc, state, "义卖内场布置-未选日程", now.Add(time.Hour).Format(time.RFC3339Nano), now.Add(2*time.Hour).Format(time.RFC3339Nano))
	due := now.Add(3 * time.Hour)
	todo := nativeTodoReminderTestAdd(t, svc, state, "义卖备用标签-未选待办", &due)
	addMemory := func(role, text string) string {
		t.Helper()
		l, e := svc.ListPersonalMemory(ctx, state, role)
		if e != nil {
			t.Fatal(e)
		}
		q := PersonalMemoryChangeRequest{Role: role, BaseDigest: l.BaseDigest, Action: "add", Kind: "preference", Text: text, TTLHours: 720}
		p, e := svc.PreviewPersonalMemoryChange(ctx, state, q)
		if e != nil {
			t.Fatal(e)
		}
		r, e := svc.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest)
		if e != nil || r.State != "applied" || r.RecordID == "" {
			t.Fatal(r, e)
		}
		return r.RecordID
	}
	decoySame := addMemory("organizer", "义卖内部颜色-未选同角色记忆")
	decoyOther := addMemory("explorer", "义卖地点草稿-其他角色记忆")
	calendarBefore, e := svc.ListNativePersonalCalendar(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	todosBefore, e := svc.ListNativePersonalTodos(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	explorerBefore, e := svc.ListPersonalMemory(ctx, state, "explorer")
	if e != nil {
		t.Fatal(e)
	}

	runPlain := func(text string, wantCalls int32) NativePersonalChatView {
		t.Helper()
		q := NativePersonalChatRequest{Role: "organizer", Question: text}
		p, e := svc.previewNativePersonalChat(ctx, state, q, loader)
		if e != nil || p.Status != "reviewable" || p.CreatedAt == nil || p.ValidUntil == nil || p.MaxRequests != 1 || p.MaxOutputTokens <= 0 || p.MaxOutputTokens > 4000 || hits.Load() != wantCalls-1 {
			t.Fatal(p, e, hits.Load())
		}
		c := NativePersonalChatConfirmRequest{NativePersonalChatRequest: q, ChatID: p.ChatID, RunID: p.RunID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowModelSend: true}
		denied := c
		denied.AllowModelSend = false
		if _, e = svc.confirmNativePersonalChat(ctx, state, denied, loader); e == nil || hits.Load() != wantCalls-1 {
			t.Fatal("consent omitted", e)
		}
		expected.Store(expectedRequest{system: stage.Agent.Instructions, model: stage.Provider.Model, question: text, cap: p.MaxOutputTokens})
		r, e := svc.confirmNativePersonalChat(ctx, state, c, loader)
		if e != nil || r.Status != "completed" || r.Verification != "physical" || r.Answer != "ok" || r.Usage == nil ||
			r.Usage.PromptTokens <= 0 || r.Usage.CompletionTokens <= 0 || r.Usage.TotalTokens != r.Usage.PromptTokens+r.Usage.CompletionTokens ||
			r.ChatID != p.ChatID || r.RunID != p.RunID || r.Question != text || r.MemoryID != "" || hits.Load() != wantCalls {
			t.Fatal(r, e, hits.Load())
		}
		if _, e = svc.confirmNativePersonalChat(ctx, state, c, loader); e == nil || hits.Load() != wantCalls {
			t.Fatal("plain replay dispatched", e)
		}
		cold, e := svc.ReadNativePersonalChatStatus(ctx, state, r.ChatID)
		if e != nil || !reflect.DeepEqual(cold, r) || hits.Load() != wantCalls {
			t.Fatal(cold, e)
		}
		return r
	}

	first := runPlain(statement, 1)
	mq := nativeChatMemoryTestRequest(t, svc, state, first)
	p, e := svc.PreviewNativePersonalChatMemory(ctx, state, mq)
	if e != nil || p.Status != "reviewable" || p.Candidate == nil || p.Candidate.Text != "我偏好纸质核对单" || p.Candidate.Kind != "preference" || hits.Load() != 1 {
		t.Fatal(p, e)
	}
	r, e := svc.ConfirmNativePersonalChatMemory(ctx, state, nativeChatMemoryTestConfirm(t, p))
	if e != nil || r.State != "applied" || r.RecordID != p.RecordID || hits.Load() != 1 {
		t.Fatal(r, e)
	}
	again, e := svc.PreviewNativePersonalChatMemory(ctx, state, mq)
	if e != nil || again.Status != "blocked" || again.Reason != "already_reviewed" || hits.Load() != 1 {
		t.Fatal(again, e)
	}

	// A/B are independent new first turns with the SAME user question, same
	// role, provider, admission and configured budget, not a continuation.
	a := runPlain(question, 2)
	organizerBefore, e := svc.ListPersonalMemory(ctx, state, "organizer")
	if e != nil {
		t.Fatal(e)
	}
	memoryRequest := NativePersonalChatWithMemoryRequest{NativePersonalChatRequest: NativePersonalChatRequest{Role: "organizer", Question: question}, MemoryID: r.RecordID, BaseDigest: organizerBefore.BaseDigest}
	bp, e := svc.previewNativePersonalChatWithMemory(ctx, state, memoryRequest, loader)
	if e != nil || bp.Status != "reviewable" || bp.Memory == nil || bp.Memory.ID != r.RecordID || bp.Memory.Kind != "preference" || bp.Memory.Text != "我偏好纸质核对单" || bp.MemoryText != expectedMemory || hits.Load() != 2 {
		t.Fatal(bp, e)
	}
	bc := nativeChatWithMemoryTestConfirm(t, bp)
	denied := bc
	denied.AllowMemorySend = false
	if _, e = svc.confirmNativePersonalChatWithMemory(ctx, state, denied, loader); e == nil || hits.Load() != 2 {
		t.Fatal("implicit memory dispatch", e)
	}
	foreign := memoryRequest
	foreign.MemoryID = decoyOther
	blocked, e := svc.previewNativePersonalChatWithMemory(ctx, state, foreign, loader)
	if e != nil || blocked.Status != "blocked" || blocked.Reason != "memory_unavailable" || blocked.Memory != nil || blocked.MemoryText != "" || hits.Load() != 2 {
		t.Fatal(blocked, e)
	}
	expected.Store(expectedRequest{system: stage.Agent.Instructions, model: stage.Provider.Model, question: question, context: expectedMemory, cap: bp.MaxOutputTokens})
	b, e := svc.confirmNativePersonalChatWithMemory(ctx, state, bc, loader)
	if e != nil || b.Status != "completed" || b.Verification != "physical" || b.Question != a.Question || b.Answer != "ok" || b.Usage == nil ||
		b.Usage.PromptTokens <= 0 || b.Usage.CompletionTokens <= 0 || b.Usage.TotalTokens != b.Usage.PromptTokens+b.Usage.CompletionTokens || b.MemoryID != r.RecordID || b.MemoryDigest != bp.MemoryDigest || b.ChatID == a.ChatID || hits.Load() != 3 {
		t.Fatal(b, e)
	}
	if _, e = svc.confirmNativePersonalChatWithMemory(ctx, state, bc, loader); e == nil || hits.Load() != 3 {
		t.Fatal("memory replay dispatched", e)
	}
	cold, e := svc.ReadNativePersonalChatStatus(ctx, state, b.ChatID)
	if e != nil || !reflect.DeepEqual(cold, b) || hits.Load() != 3 {
		t.Fatal(cold, e)
	}
	mu.Lock()
	wire := append([][]byte{}, bodies...)
	mu.Unlock()
	if len(wire) != 3 {
		t.Fatal("wrong model request count", len(wire))
	}
	for i, raw := range wire {
		for _, secret := range []string{cal.ID, cal.Text, todo.ID, todo.Text, decoySame, decoyOther,
			"义卖内部颜色-未选同角色记忆", "义卖地点草稿-其他角色记忆", r.RecordID, bp.Memory.Source, organizerBefore.BaseDigest} {
			if secret != "" && strings.Contains(string(raw), secret) {
				t.Fatal("unselected/local field sent", i, secret)
			}
		}
	}
	var pa, pb map[string]any
	if json.Unmarshal(wire[1], &pa) != nil || json.Unmarshal(wire[2], &pb) != nil {
		t.Fatal("invalid A/B wire")
	}
	am, aok := pa["messages"].([]any)
	bm, bok := pb["messages"].([]any)
	if !aok || !bok || len(am) != 2 || len(bm) != 3 || !reflect.DeepEqual(bm[1], map[string]any{"role": "user", "content": expectedMemory}) {
		t.Fatal("not a single exact added message", am, bm)
	}
	// Full parsed outgoing body differs only by the one chosen user memory
	// message: no other prompts, tool, model or budget changed.
	pb["messages"] = []any{bm[0], bm[2]}
	if !reflect.DeepEqual(pa, pb) {
		t.Fatal("more than one controlled variable on wire")
	}

	calendarAfter, e := svc.ListNativePersonalCalendar(ctx, state)
	if e != nil || !reflect.DeepEqual(calendarBefore, calendarAfter) {
		t.Fatal("chat changed schedule", e)
	}
	todosAfter, e := svc.ListNativePersonalTodos(ctx, state)
	if e != nil || !reflect.DeepEqual(todosBefore, todosAfter) {
		t.Fatal("chat changed todo", e)
	}
	explorerAfter, e := svc.ListPersonalMemory(ctx, state, "explorer")
	if e != nil || !reflect.DeepEqual(explorerBefore, explorerAfter) {
		t.Fatal("chat changed other role", e)
	}
	organizerAfter, e := svc.ListPersonalMemory(ctx, state, "organizer")
	if e != nil || !reflect.DeepEqual(organizerBefore, organizerAfter) {
		t.Fatal("chat implicitly wrote memory", e)
	}
	history, e := svc.ListNativePersonalChatHistory(ctx, state)
	if e != nil || history.Coverage != "complete" || len(history.Items) != 3 {
		t.Fatal(history, e)
	}
	if !contract.ValidEvidenceDigest(bp.MemoryDigest) {
		t.Fatal("memory proof missing")
	}
	t.Logf("synthetic journey: loopback requests=%d (self-statement=1/no-memory A=1/selected-memory B=1), replay sends=0, A/B messages=%d/%d, request bytes=%d/%d, fixture usage=%d/%d tokens; unchanged agenda, todo and roles", hits.Load(), len(am), len(bm), len(wire[1]), len(wire[2]), a.Usage.TotalTokens, b.Usage.TotalTokens)
}

// Same fictional journey, a separate state root with synctest virtual dates.
// The public source reader and the proposal/challenge provider are explicit
// offline substitutes; no server, participant, purchase or external task.
func TestNativePersonalJourneySignalFollowupAndExperience(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		model := &discoveryFixture{}
		factoryCalls, sourceReads := 0, 0
		s := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
			factoryCalls++
			if cfg.Budget.MaxTurns != 1 || len(cfg.AssistantAccess) != 0 || cfg.Policy.Exec != "deny" || cfg.Policy.Write != "deny" {
				return nil, errors.New("unexpected model authority")
			}
			return model, nil
		}}
		// The first observation is five seconds before a fixed virtual UTC
		// midnight (not elapsed real time).
		begin := time.Date(2000, 1, 1, 23, 59, 55, 0, time.UTC)
		time.Sleep(time.Until(begin))
		if !time.Now().Equal(begin) {
			t.Fatal("virtual clock", time.Now())
		}
		add := func(kind, text, source string) string {
			t.Helper()
			l, e := s.ListPersonalMemory(ctx, state, "explorer")
			if e != nil {
				t.Fatal(e)
			}
			q := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: l.BaseDigest, Action: "add", Kind: kind, Text: text, Source: source, TTLHours: 720}
			p, e := s.PreviewPersonalMemoryChange(ctx, state, q)
			if e != nil {
				t.Fatal(e)
			}
			r, e := s.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest)
			if e != nil || r.State != "applied" || r.RecordID == "" {
				t.Fatal(r, e)
			}
			return r.RecordID
		}
		intent := add("intent", "筹备社区旧书义卖的一份纸质核对单", "")
		constraint := add("constraint", "只做纸面核对，不联系外人、不收款、不报名", "")
		caseID := add("case", "虚构案例：书目登记曾出现重复条目", "虚构纸面笔记 A")
		initialCounter := add("counterexample", "虚构反例：浏览书目不代表承诺捐赠", "虚构纸面笔记 B")
		decoy := add("case", "未选择的合成私有案例", "虚构纸面笔记 C")
		const sourceURL = "https://example.org/synthetic-book-sale"
		const prefix = "义卖公告"
		public := NativePublicSourceRequest{URL: sourceURL, Match: prefix, Kind: "signal", AllowPublicRead: true}
		content := prefix + " 尚未公布核对条件"
		reader := func(_ context.Context, url string) ([]byte, error) {
			sourceReads++
			if url != sourceURL || sourceReads > 9 {
				t.Fatal("unexpected synthetic source call", url, sourceReads)
			}
			return []byte(content), nil
		}
		p, e := previewNativePublicSource(ctx, state, public, reader)
		if e != nil || p.Status != "reviewable" || sourceReads != 1 {
			t.Fatal(p, e)
		}
		capture := NativePublicSourceConfirmRequest{NativePublicSourceRequest: public, BaseDigest: p.BaseDigest, SourceDigest: p.SourceDigest, ReviewDigest: p.ReviewDigest}
		initial, e := confirmNativePublicSource(ctx, state, capture, reader)
		if e != nil || initial.State != "applied" || sourceReads != 2 {
			t.Fatal(initial, e)
		}
		if _, e = confirmNativePublicSource(ctx, state, capture, reader); e == nil || sourceReads != 2 {
			t.Fatal("capture replay")
		}
		qTrack := NativeSignalTrackRequest{BaseDigest: initial.NewDigest, RecordID: initial.RecordID, Title: "虚构义卖条件观察", Match: prefix, EveryMinutes: 15, DurationHours: 48, Checks: 3}
		tp, e := s.PreviewNativeSignalTrack(ctx, state, qTrack)
		if e != nil || tp.Status != "reviewable" || tp.CreatedAt == nil || tp.ValidUntil == nil || tp.Until == nil || sourceReads != 2 {
			t.Fatal(tp, e)
		}
		track, e := s.ConfirmNativeSignalTrack(ctx, state, NativeSignalTrackConfirmRequest{NativeSignalTrackRequest: qTrack, MandateID: tp.MandateID, CreatedAt: *tp.CreatedAt, Until: *tp.Until, ValidUntil: *tp.ValidUntil, ReviewDigest: tp.ReviewDigest})
		if e != nil || track.Status != "created" || track.ChecksPerformed == nil || *track.ChecksPerformed != 0 || sourceReads != 2 {
			t.Fatal(track, e)
		}
		// Two native changes, each with two independently confirmed reads;
		// no data capture or decision is automatic.
		change := func(v NativeSignalTrackView, text string, count int) (NativeSignalTrackView, NativeSignalChangeSourceReceipt) {
			t.Helper()
			content = text
			check := NativeSignalTrackCheckRequest{MandateID: v.MandateID, Revision: v.Revision, AllowPublicRead: true}
			tick, e := checkNativeSignalTrack(ctx, state, check, time.Now, reader)
			if e != nil || tick.Status != "applied" || tick.View == nil || tick.View.LastCheck == nil || tick.View.LastCheck.Result != personal.SignalChanged || sourceReads != count-2 {
				t.Fatal(tick, e, sourceReads)
			}
			if _, e = checkNativeSignalTrack(ctx, state, check, time.Now, reader); e == nil || sourceReads != count-2 {
				t.Fatal("old tick replay")
			}
			req := NativeSignalChangeSourceRequest{MandateID: v.MandateID, Revision: tick.NewRevision, ChangeDigest: tick.View.LastCheck.Digest, AllowPublicRead: true}
			cp, e := previewNativeSignalChangeSource(ctx, state, req, reader)
			if e != nil || cp.Status != "reviewable" || cp.Excerpt != text || sourceReads != count-1 {
				t.Fatal(cp, e)
			}
			cc := NativeSignalChangeSourceConfirmRequest{NativeSignalChangeSourceRequest: req, BaseDigest: cp.BaseDigest, ReviewDigest: cp.ReviewDigest}
			r, e := confirmNativeSignalChangeSource(ctx, state, cc, reader)
			if e != nil || r.State != "applied" || r.RecordID == initial.RecordID || sourceReads != count {
				t.Fatal(r, e)
			}
			if _, e = confirmNativeSignalChangeSource(ctx, state, cc, reader); e == nil || sourceReads != count {
				t.Fatal("change capture replay")
			}
			return *tick.View, r
		}
		decide := func(v NativeSignalTrackView, c NativeSignalChangeSourceReceipt) (SignalReviewRequest, SignalDecisionPreview) {
			t.Helper()
			q := SignalReviewRequest{StateDir: state, ID: v.MandateID, Revision: v.Revision, IntentID: intent, ConstraintID: constraint, SignalID: c.RecordID}
			review, e := s.ReviewSignal(ctx, q)
			if e != nil || review.Signal.ID != c.RecordID || review.Intent.ID != intent || review.Constraint == nil || review.Constraint.ID != constraint {
				t.Fatal(review, e)
			}
			d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(time.Hour)}
			dp, e := s.DecideSignal(ctx, d, "")
			if e != nil || dp.Saved {
				t.Fatal(dp, e)
			}
			dp, e = s.DecideSignal(ctx, d, dp.Digest)
			if e != nil || !dp.Saved {
				t.Fatal(dp, e)
			}
			return q, dp
		}
		ack := func(v NativeSignalTrackView, c NativeSignalChangeSourceReceipt) NativeSignalTrackView {
			t.Helper()
			q := NativeSignalBaselineRequest{MandateID: v.MandateID, Revision: v.Revision, ChangeDigest: c.ChangeDigest, SignalID: c.RecordID}
			p, e := s.PreviewNativeSignalBaseline(ctx, state, q)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeSignalBaseline(ctx, state, NativeSignalBaselineConfirmRequest{NativeSignalBaselineRequest: q, BaseDigest: p.BaseDigest, ReviewDigest: p.ReviewDigest})
			if e != nil || r.Status != "applied" || r.View == nil || r.View.LastCheck.Result != personal.SignalAccepted {
				t.Fatal(r, e)
			}
			return *r.View
		}
		v1, c1 := change(track, prefix+" 已公布第一版登记条件", 5)
		review1, d1 := decide(v1, c1)
		followup := SignalFollowupRequest{SignalReviewRequest: review1, DecisionVersion: d1.Version, Text: "核对虚构义卖纸质登记条件", Due: time.Now().Add(10 * time.Second)}
		fp, e := s.PrepareSignalFollowup(ctx, followup, "")
		if e != nil || fp.State != "preview" || fp.TodoID != "" || factoryCalls != 0 {
			t.Fatal(fp, e)
		}
		f, e := s.PrepareSignalFollowup(ctx, followup, fp.Digest)
		if e != nil || f.State != "created" || f.TodoID == "" {
			t.Fatal(f, e)
		}
		if _, e = s.PrepareSignalFollowup(ctx, followup, fp.Digest); e == nil {
			t.Fatal("duplicate followup")
		}
		todos, e := s.ListNativePersonalTodos(ctx, state)
		if e != nil || len(todos.Items) != 1 || todos.Items[0].ID != f.TodoID || todos.Items[0].State != "open" {
			t.Fatal(todos, e)
		}
		rp, e := s.PreviewNativeTodoReminder(ctx, state, NativeTodoReminderRequest{BaseDigest: todos.BaseDigest, RecordID: f.TodoID, DurationHours: 1})
		if e != nil || rp.Status != "reviewable" || rp.Record == nil || rp.Record.ID != f.TodoID {
			t.Fatal(rp, e)
		}
		armed, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(rp))
		if e != nil || armed.State != "armed" || armed.RecordID != f.TodoID {
			t.Fatal(armed, e)
		}
		wp, e := s.PreviewNativeTodoReminderWait(ctx, state, NativeTodoReminderWaitRequest{MandateID: armed.MandateID, Revision: armed.Revision, DurationMinutes: 1})
		if e != nil || wp.Status != "reviewable" || wp.RecordID != f.TodoID {
			t.Fatal(wp, e)
		}
		wait, e := s.StartNativeTodoReminderWait(ctx, state, nativeTodoReminderWaitTestStart(wp))
		if e != nil || wait.Status != "ended" || wait.Reason != "created" || wait.Result == nil || wait.Result.RecordID != f.TodoID || wait.Result.ReminderCreatedAt == nil ||
			!wait.Result.ReminderCreatedAt.After(f.Due) || time.Now().UTC().Day() != 2 || factoryCalls != 0 || sourceReads != 5 {
			t.Fatal(wait, e, time.Now())
		}
		ap := nativeTodoReminderAckTestPreview(t, s, state, *wait.Result, time.Now)
		ar, e := s.ConfirmNativeTodoReminderAck(ctx, state, nativeTodoReminderAckTestConfirm(ap))
		if e != nil || ar.Status != "applied" || ar.ReminderID != wait.Result.ReminderID {
			t.Fatal(ar, e)
		}
		fc, e := s.SignalFollowupStatus(ctx, state, f.ID)
		if e != nil || fc.TodoID != f.TodoID || fc.TodoStatus != "open" {
			t.Fatal("ack completed original todo", fc, e)
		}
		todo, e := s.ReadNativePersonalTodoStatus(ctx, state, f.TodoID)
		if e != nil || todo.Status != "found" || todo.Record == nil || todo.Record.State != "open" {
			t.Fatal(todo, e)
		}
		complete, e := s.PreviewNativeTodoComplete(ctx, state, NativeTodoCompleteRequest{BaseDigest: todo.BaseDigest, RecordID: f.TodoID})
		if e != nil || complete.Status != "reviewable" {
			t.Fatal(complete, e)
		}
		done, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: NativeTodoCompleteRequest{BaseDigest: complete.BaseDigest, RecordID: f.TodoID}, ReviewedAt: *complete.ReviewedAt, ValidUntil: *complete.ValidUntil, ReviewDigest: complete.ReviewDigest})
		if e != nil || done.Status != "applied" || done.Record == nil || done.Record.State != "closed" {
			t.Fatal(done, e)
		}
		fc, e = s.SignalFollowupStatus(ctx, state, f.ID)
		if e != nil || fc.TodoID != f.TodoID || fc.TodoStatus != "closed" {
			t.Fatal(fc, e)
		}

		// New cross-feature seam: native-origin public signal + exact
		// selected decision now enters the existing native experiment path.
		// A second model cycle explicitly selects the original saved outcome
		// ID rather than recreating the counterexample or selecting latest.
		scope, _, e := nativePersonalMemoryScope(state, "explorer")
		if e != nil {
			t.Fatal(e)
		}
		base := withTestProvider(config.Defaults())
		base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
		base.Provider.Admission = config.ProviderAdmissionOptional
		loader := func() (*config.Config, string) { return &base, "configured" }
		const trial = "synthetic-book-sale"
		experiment := func(review SignalReviewRequest, d SignalDecisionPreview, counter string) DiscoveryNativeRunView {
			t.Helper()
			selection := DiscoverySelection{SignalReviewRequest: review, DecisionVersion: d.Version, CaseID: caseID, CounterexampleID: counter}
			preview, e := s.PreviewSelectedDiscovery(ctx, state, trial, selection)
			if e != nil || len(preview.Input.Evidence) != 5 {
				t.Fatal(preview, e)
			}
			proposals := assistant.Proposals{Options: []assistant.Hypothesis{
				{Title: "纸面书目去重", Customer: "虚构义卖操作者", Claim: "纸面去重可能减少重复条目", Experiment: "仅在假书目纸面核对", Success: "有明确纸面差异", Stop: "没有可核对差异", CaseID: caseID, SignalID: review.SignalID},
				{Title: "纸面登记条件", Customer: "虚构义卖操作者", Claim: "参加条件可能存在遗漏", Experiment: "仅制作本人核对单", Success: "发现明确缺口", Stop: "未发现缺口", CaseID: caseID, SignalID: review.SignalID},
			}}
			challenges := assistant.Challenges{Reviews: []assistant.Challenge{
				{Title: proposals.Options[0].Title, Verdict: "test", Objection: "需要纸面证据", Gap: "尚无实际外部观察", CounterexampleID: counter},
				{Title: proposals.Options[1].Title, Verdict: "hold", Objection: "虚构观察不构成真实需求", Gap: "缺真实证据", CounterexampleID: counter},
			}}
			a, _ := json.Marshal(proposals)
			b, _ := json.Marshal(challenges)
			start := len(model.requests)
			model.responses = append(model.responses, string(a), string(b))
			var req SelectedDiscoveryRunRequest
			if start == 0 {
				fixture := selectedCourseFixture{svc: s, scope: scope, selection: selection, preview: preview}
				req = nativeRequestForFixture(t, &fixture, base)
			} else {
				// Reuse the same already admitted synthetic profile; the
				// second selection needs a fresh send proof, not a new
				// maintainer admission decision.
				selection.StateDir = ""
				offline, er := s.PreviewSelectedDiscoveryOffline(ctx, state, trial, selection)
				if er != nil {
					t.Fatal(offline, er)
				}
				planRequest := DiscoverySendPlanRequest{Selection: selection, Trial: trial, InputDigest: offline.InputDigest, ReviewDigest: offline.ReviewDigest}
				plan, er := s.ReviewSelectedDiscoverySendPlan(ctx, state, planRequest, &base, "configured")
				if er != nil || plan.Status != "reviewable" {
					t.Fatal(plan, er)
				}
				req = SelectedDiscoveryRunRequest{DiscoverySendPlanRequest: planRequest, PlanReviewDigest: plan.PlanReviewDigest, AllowSelectedMemory: true}
			}
			result, e := s.confirmSelectedDiscovery(ctx, state, req, loader)
			if e != nil || result.State != "awaiting_choice" || len(model.requests) != start+2 {
				t.Fatal(result, e, len(model.requests))
			}
			for _, request := range model.requests[start:] {
				if len(request.Tools) != 0 || len(request.Messages) != 2 {
					t.Fatal("unexpected tool or message")
				}
				var payload struct {
					assistant.DiscoveryInput
					Proposal *assistant.Proposals `json:"proposal,omitempty"`
				}
				if e = json.Unmarshal([]byte(request.Messages[1].Content), &payload); e != nil || !reflect.DeepEqual(payload.Evidence, preview.Input.Evidence) {
					t.Fatal("actual sent evidence differs from reviewed", e)
				}
				count := 0
				for _, ev := range payload.Evidence {
					if ev.ID == counter {
						count++
					}
					if ev.ID == decoy || ev.ID == f.TodoID || ev.ID == wait.Result.ReminderID {
						t.Fatal("unexpected personal scope")
					}
				}
				if count != 1 {
					t.Fatal("counterexample not sent exactly once", count)
				}
			}
			if _, e = s.confirmSelectedDiscovery(ctx, state, req, loader); e == nil || len(model.requests) != start+2 {
				t.Fatal("duplicate model request")
			}
			return result
		}
		first := experiment(review1, d1, initialCounter)
		report, e := s.ReviewDiscoveryReport(ctx, state, first.StudyID)
		if e != nil || report.Phase != "awaiting_choice" {
			t.Fatal(report, e)
		}
		workspace := t.TempDir()
		aq := DiscoveryAdoptionRequest{StateDir: state, Workspace: workspace, ID: first.StudyID, ReportDigest: report.ReportDigest, Pick: 1, ExpectedRevision: report.ChoiceRevision}
		adoptP, e := s.PreviewDiscoveryAdoption(ctx, aq)
		if e != nil {
			t.Fatal(adoptP, e)
		}
		adopted, e := s.ConfirmDiscoveryAdoption(ctx, aq, adoptP.ConfirmDigest)
		if e != nil || adopted.State != "created" || adopted.TaskID == "" {
			t.Fatal(adopted, e)
		}
		outcome, e := s.NativeExperimentOutcomeStatus(ctx, state, workspace, first.StudyID)
		if e != nil || outcome.ReportState != "no_current_report" || outcome.TaskID != adopted.TaskID {
			t.Fatal(outcome, e)
		}
		oq := ExperimentOutcomeReviewRequest{ExperimentOutcome: ExperimentOutcome{ID: first.StudyID, StateDir: state, Workspace: workspace, Decision: "stop", Text: "虚构纸面核对：没有可验证的去重改善，停止追加投入", Source: "虚构义卖复盘卡", Minutes: 10}, ReportDigest: outcome.ReportDigest, TaskID: outcome.TaskID, ExpectedTaskRevision: outcome.TaskRevision}
		op, e := s.PreviewExperimentOutcomeReview(ctx, oq)
		if e != nil || op.EntryKind != "counterexample" {
			t.Fatal(op, e)
		}
		saved, e := s.ConfirmExperimentOutcomeReview(ctx, oq, op.ConfirmDigest)
		if e != nil || saved.Report == nil || saved.Report.ID != saved.SavedRecordID || saved.ReportAuthority != "user_reported_unverified" || saved.TaskRevision != outcome.TaskRevision {
			t.Fatal(saved, e)
		}
		v1 = ack(v1, c1)
		time.Sleep(time.Until(*v1.NextAt))
		v2, c2 := change(v1, prefix+" 已公布第二版登记条件", 8)
		review2, d2 := decide(v2, c2)
		second := experiment(review2, d2, saved.SavedRecordID)
		if second.StudyID == first.StudyID || len(model.requests) != 4 || factoryCalls != 4 {
			t.Fatal(second, factoryCalls, len(model.requests))
		}
		reviewed, e := s.ReviewDiscoveryReport(ctx, state, second.StudyID)
		if e != nil || reviewed.Phase != "awaiting_choice" {
			t.Fatal(reviewed, e)
		}
		// User chooses not to create a second task.
		dismiss, e := s.ChooseDiscovery(ctx, DiscoveryChoiceRequest{StateDir: state, ID: second.StudyID, Action: "dismiss", Reason: "not_now", Confirm: reviewed.ReportDigest, ExpectedRevision: reviewed.ChoiceRevision})
		if e != nil || dismiss.Phase != "dismissed" {
			t.Fatal(dismiss, e)
		}
		v2 = ack(v2, c2)

		// Subsequent unchanged content requires only one explicit check.
		// No new local todo, reminder or experiment task should appear.
		time.Sleep(time.Until(*v2.NextAt))
		final, e := checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{MandateID: v2.MandateID, Revision: v2.Revision, AllowPublicRead: true}, time.Now, reader)
		if e != nil || final.Status != "applied" || final.View == nil || final.View.LastCheck.Result != personal.SignalSame || final.View.ChecksPerformed == nil || *final.View.ChecksPerformed != 3 || sourceReads != 9 || factoryCalls != 4 {
			t.Fatal(final, e)
		}
		after, e := s.ListNativePersonalTodos(ctx, state)
		if e != nil || len(after.Items) != 1 || after.Items[0].ID != f.TodoID || after.Items[0].State != "closed" {
			t.Fatal(after, e)
		}
		reminders := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
		rr, e := reminders.All()
		if e != nil || len(rr) != 1 || rr[0].ID != wait.Result.ReminderID || rr[0].Closed == nil {
			t.Fatal(rr, e)
		}
		attention, e := s.Attention(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		for _, item := range attention.Agenda {
			if item.ID == f.TodoID || item.ID == wait.Result.ReminderID {
				t.Fatal("resolved item still requires attention")
			}
		}
		taskScope := TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}
		tasks, e := s.ListTasks(ctx, taskScope, TaskCatalogOptions{})
		if e != nil || len(tasks.Tasks) != 1 {
			t.Fatal(tasks, e)
		}
		cold, e := s.NativeExperimentOutcomeStatus(ctx, state, workspace, first.StudyID)
		if e != nil || cold.Report == nil || cold.Report.ID != saved.SavedRecordID || cold.ReportAuthority != "user_reported_unverified" {
			t.Fatal(cold, e)
		}
		t.Logf("virtual synthetic native journey: source calls=%d (initial=2, changed tick/capture=3 each, same=1), model substitute requests=%d/2 cycles, exact original followup todo=%d, acknowledged reminder=%d, adopted experiment=%d, second-day resolved agenda rows=0, duplicate sends=0", sourceReads, len(model.requests), len(after.Items), len(rr), len(tasks.Tasks))
	})
}
