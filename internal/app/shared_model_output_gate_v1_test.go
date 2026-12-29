//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/adapters/provider/openaicompat"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB191SharedOutputWireCaps(t *testing.T) {
	for _, tc := range []struct {
		protocol, raw string
		ok            bool
	}{
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":8,"stream":true}`, true},
		{config.ProtocolAnthropicMessages, `{"model":"fixture","max_tokens":8,"stream":true}`, true},
		{config.ProtocolOpenAIResponses, `{"model":"fixture","max_output_tokens":8,"stream":true}`, true},
		{config.ProtocolGeminiGenerate, `{"generationConfig":{"maxOutputTokens":8}}`, true},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":16,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":4,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":0,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":-8,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","Max_Tokens":8,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":8,"max_tokens":8,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":8,"max_completion_tokens":16,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"foreign","max_tokens":8,"stream":true}`, false},
		{config.ProtocolOpenAIChatCompletions, `{"model":"fixture","max_tokens":8}`, false},
		{config.ProtocolGeminiGenerate, `{"generationConfig":{"maxOutputTokens":8,"max_tokens":16}}`, false},
		{config.ProtocolGeminiGenerate, `{"generationConfig":{"maxOutputTokens":8,"maxOutputTokens":8}}`, false},
		{config.ProtocolGeminiGenerate, `{"generationConfig":{"MaxOutputTokens":8}}`, false},
		{config.ProtocolGeminiGenerate, `{"generation_config":{"maxOutputTokens":8}}`, false},
		{config.ProtocolGeminiGenerate, `{"generationConfig":{"maxOutputTokens":8},"max_tokens":16}`, false},
	} {
		if e := validateSharedModelOutputWireV1(tc.protocol, "fixture", 8, []byte(tc.raw)); (e == nil) != tc.ok {
			t.Fatalf("protocol %s expected %t: %v", tc.protocol, tc.ok, e)
		}
	}
}

// In-memory parent-head CAS fixture ONLY; no production B190 authority.
type b191Parent struct {
	mu          sync.Mutex
	identity    sharedModelOutputParentIdentityV1
	head        contract.SharedModelOutputBudgetHeadV1
	failAdvance bool
	members     map[string]b191ParentMember
}
type b191ParentMember struct {
	p     contract.SharedModelOutputParticipantV1
	state string
	pin   os.FileInfo
}

func (p *b191Parent) verifySharedOutputMemberV1(ctx context.Context, id sharedModelOutputParentIdentityV1, m contract.SharedModelOutputParticipantV1, state string, pin os.FileInfo) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	original, ok := p.members[m.ID]
	if ctx.Err() != nil || id != p.identity || !ok || original.p != m || state != original.state || pin == nil || !os.SameFile(original.pin, pin) || pin.Mode() != original.pin.Mode() {
		return ErrTaskConflict
	}
	return nil
}

func (p *b191Parent) verifySharedOutputHeadV1(ctx context.Context, id sharedModelOutputParentIdentityV1, head contract.SharedModelOutputBudgetHeadV1) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || id != p.identity || head != p.head {
		return ErrTaskConflict
	}
	return nil
}
func (p *b191Parent) advanceSharedOutputHeadV1(ctx context.Context, id sharedModelOutputParentIdentityV1, old contract.SharedModelOutputBudgetHeadV1, r workflowsqlite.SharedModelOutputLedgerReceiptV1) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || p.failAdvance || id != p.identity || old != p.head || !r.Confirmed || r.Attempted.PrevHash != old.Hash || r.Head.Hash != r.Attempted.EventHash {
		return ErrTaskConflict
	}
	p.head = r.Head
	return nil
}

type b191Member struct {
	p           contract.SharedModelOutputParticipantV1
	cfg         config.Config
	state, path string
	pin         os.FileInfo
	attempt     domain.AttemptID
	turn        domain.TurnID
	head        domain.Event
}
type b191Fixture struct {
	mu                     sync.Mutex
	root, path, parentTask string
	pin                    workflowsqlite.SharedModelOutputLedgerPinV1
	review                 contract.SharedModelOutputBudgetReviewV1
	members                []b191Member
	parent                 *b191Parent
	owner                  *sharedModelOutputGateV1
}

func b191Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func b191Int(v int) *int         { return &v }
func b191New(t *testing.T, base string, wrongNative ...int) *b191Fixture {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	parentDir := filepath.Join(root, "parent")
	if e = os.Mkdir(parentDir, 0700); e != nil {
		t.Fatal(e)
	}
	ownerPin, e := os.Lstat(parentDir)
	if e != nil {
		t.Fatal(e)
	}
	f := &b191Fixture{root: root, parentTask: domain.NewID("task")}
	f.review = contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: b191Digest("a"), ReviewedPlanDigest: b191Digest("b"), GrantDigest: b191Digest("c"), TotalOutput: 64, ReviewerReserve: 16, AllowDownsize: true}
	for i := 0; i < 5; i++ {
		cfg := withTestProvider(config.Defaults())
		cfg.Provider.BaseURL = base
		cfg.Provider.Model = fmt.Sprintf("fixture-%d", i)
		cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
		cfg.Provider.APIKeyEnv = ""
		cfg.Provider.Capability.MaxOutputTokens = 32
		cfg.Provider.Capability.ContextWindowTokens = 4096
		generation := 16
		if i == 0 {
			generation = 32
		}
		cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: b191Int(generation)}
		cfg.Budget.MaxOutputTokens = 64
		cfg.Context.MaxPromptTokens = 32
		role := contract.SharedModelOutputWorkerV1
		if i == 3 {
			role = contract.SharedModelOutputReviewerV1
		}
		p := contract.SharedModelOutputParticipantV1{ID: b191Digest(string(rune('1' + i))), Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: b191Digest("a"), PhysicalScopeDigest: b191Digest(string(rune('a' + i))), ConfigFingerprint: cfg.Fingerprint(), MaxRequestOutput: 32, MinRequestOutput: 1}
		state := filepath.Join(root, fmt.Sprintf("state-%d", i))
		if e = os.Mkdir(state, 0700); e != nil {
			t.Fatal(e)
		}
		m := b191Member{p: p, cfg: cfg, state: state, path: filepath.Join(state, "runs.db"), attempt: domain.NewAttemptID(), turn: domain.NewTurnID()}
		j, e := journalsqlite.Open(m.path)
		if e != nil {
			t.Fatal(e)
		}
		add := func(d domain.EventDraft) {
			d.RunID = p.RunID
			d.WorkspaceHash = p.WorkspaceHash
			m.head, e = j.Append(t.Context(), m.head.Seq, d)
			if e != nil {
				t.Fatal(e)
			}
		}
		body, _ := json.Marshal(map[string]string{"task": "isolated synthetic output gate", "workspace": "/synthetic/isolated", "session_id": domain.NewID("session"), "config_fingerprint": p.ConfigFingerprint})
		add(domain.EventDraft{Type: domain.EventRunCreated, EventID: p.CreationEventID, Payload: body})
		add(domain.EventDraft{Type: domain.EventRunStarted})
		add(domain.EventDraft{Type: domain.EventTurnOpened, TurnID: &m.turn, Payload: json.RawMessage(`{"turn":1}`)})
		model := cfg.Provider.Model
		if len(wrongNative) > 0 && wrongNative[0] == i {
			model = "foreign-native-model"
		}
		startedBody, _ := json.Marshal(map[string]string{"provider": providerKindForProtocol(cfg.Provider.Protocol), "model": model})
		add(domain.EventDraft{Type: domain.EventModelRequestStarted, TurnID: &m.turn, AttemptID: &m.attempt, Payload: startedBody})
		if e = j.Close(); e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(m.path, 0600); e != nil {
			t.Fatal(e)
		}
		m.pin, e = os.Lstat(m.path)
		if e != nil {
			t.Fatal(e)
		}
		f.members = append(f.members, m)
		f.review.Participants = append(f.review.Participants, p)
	}
	name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(f.parentTask, f.review.OwnerScopeDigest)
	if e != nil {
		t.Fatal(e)
	}
	f.path = filepath.Join(parentDir, name)
	pin, head, e := workflowsqlite.CreateSharedModelOutputLedgerV1(t.Context(), f.path, ownerPin, f.parentTask, f.review, f.sources)
	if e != nil {
		t.Fatal(e)
	}
	f.pin = pin
	// Historical charged24 is a synthetic native journal fixture, not a physical
	// call. Actual current Worker/Reviewer transport is separately measured.
	initial, e := workflowsqlite.ReserveSharedModelOutputLedgerV1(t.Context(), f.path, pin, f.parentTask, f.review, head, f.sources, f.members[0].p.ID, 32)
	if e != nil || !initial.Confirmed {
		t.Fatal(initial, e)
	}
	f.finish(t, 0, `{"text":"historical","usage":{"prompt_tokens":1,"completion_tokens":24,"total_tokens":25}}`)
	initial, e = workflowsqlite.SettleSharedModelOutputLedgerV1(t.Context(), f.path, pin, f.parentTask, f.review, initial.Head, f.sources, f.members[0].attempt)
	if e != nil || !initial.Confirmed {
		t.Fatal(initial, e)
	}
	digest, _ := f.review.Digest()
	id := sharedModelOutputParentIdentityV1{ParentTaskID: f.parentTask, OwnerScopeDigest: f.review.OwnerScopeDigest, ReviewDigest: digest, LedgerPath: f.path, Pin: f.pin}
	members := map[string]b191ParentMember{}
	for _, m := range f.members {
		pin, e := os.Lstat(m.state)
		if e != nil {
			t.Fatal(e)
		}
		members[m.p.ID] = b191ParentMember{p: m.p, state: m.state, pin: pin}
	}
	f.parent = &b191Parent{identity: id, head: initial.Head, members: members}
	f.owner, e = newSharedModelOutputGateV1(t.Context(), f.path, f.parentTask, f.pin, f.review, initial.Head, f.sources, f.parent)
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func (f *b191Fixture) sources(ctx context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []workflowsqlite.SharedModelOutputLedgerSourceV1
	for _, m := range f.members {
		j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, m.path, m.pin)
		if e != nil {
			return nil, e
		}
		ev, e := j.Load(ctx, m.p.RunID)
		e = errors.Join(e, j.Close())
		if e != nil {
			return nil, e
		}
		after, e := os.Lstat(m.path)
		if e != nil || !os.SameFile(after, m.pin) || after.Mode() != m.pin.Mode() || after.Size() != m.pin.Size() || !after.ModTime().Equal(m.pin.ModTime()) {
			return nil, ErrTaskConflict
		}
		out = append(out, workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: m.p.ID, PhysicalScopeDigest: m.p.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourcePresentV1, Events: ev})
	}
	return out, nil
}
func (f *b191Fixture) finish(t *testing.T, i int, raw string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	m := &f.members[i]
	j, e := journalsqlite.Open(m.path)
	if e != nil {
		t.Fatal(e)
	}
	m.head, e = j.AppendExactHead(t.Context(), m.head.Seq, m.head.EventHash, domain.EventDraft{RunID: m.p.RunID, WorkspaceHash: m.p.WorkspaceHash, Type: domain.EventModelResponseFinished, TurnID: &m.turn, AttemptID: &m.attempt, Payload: json.RawMessage(raw)})
	e = errors.Join(e, j.Close())
	if e != nil {
		t.Fatal(e)
	}
	m.pin, e = os.Lstat(m.path)
	if e != nil {
		t.Fatal(e)
	}
}
func (f *b191Fixture) context(ctx context.Context, i int) context.Context {
	m := f.members[i]
	return ports.WithModelAttempt(ctx, ports.ModelAttempt{RunID: m.p.RunID, ID: m.attempt, RemainingOutput: 64})
}

type b191RoundTripFunc func(*http.Request) (*http.Response, error)

func (f b191RoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestB191SharedOutputActualBodyDivergence(t *testing.T) {
	f := b191New(t, "https://fixture.invalid")
	ctx := f.context(t.Context(), 1)
	p, e := f.owner.reserveV1(ctx, f.members[1].p.ID, f.members[1].state, f.members[1].cfg)
	if e != nil {
		t.Fatal(e)
	}
	clamped, e := p.clampedContextV1(ctx)
	if e != nil {
		t.Fatal(e)
	}
	var hits atomic.Int32
	next := b191RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		_ = req.Body.Close()
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("fixture"))}, nil
	})
	tr, e := p.transportV1(modelSendTransport{stateDir: p.stateDir, protocol: p.protocol, next: next})
	if e != nil {
		t.Fatal(e)
	}
	good := `{"model":"fixture-1","max_tokens":16,"stream":true}`
	bad := `{"model":"fixture-1","max_tokens":99,"stream":true}`
	req, e := http.NewRequestWithContext(clamped, http.MethodPost, p.endpoint, strings.NewReader(good))
	if e != nil {
		t.Fatal(e)
	}
	req.Body = io.NopCloser(strings.NewReader(bad)) // GetBody still returns the reviewed-looking cap16
	if res, e := tr.RoundTrip(req); e == nil {
		if res != nil && res.Body != nil {
			_ = res.Body.Close()
		}
		t.Errorf("divergent actual POST body accepted")
	}
	if hits.Load() != 0 {
		t.Fatalf("physical downstream was reached %d times", hits.Load())
	}
	if _, e = os.Lstat(filepath.Join(p.stateDir, modelSendsDir)); !os.IsNotExist(e) {
		t.Fatal("malformed physical request initialized send intent scope", e)
	}
}

type b191StreamResult struct {
	i      int
	permit *sharedModelOutputPermitV1
	ctx    context.Context
	usage  *ports.Usage
	done   bool
	err    error
}

func b191Stream(ctx context.Context, f *b191Fixture, i int, network http.RoundTripper) b191StreamResult {
	out := b191StreamResult{i: i}
	m := f.members[i]
	ctx = f.context(ctx, i)
	p, e := f.owner.reserveV1(ctx, m.p.ID, m.state, m.cfg)
	out.permit = p
	if e != nil {
		out.err = e
		return out
	}
	clamped, e := p.clampedContextV1(ctx)
	out.ctx = clamped
	if e != nil {
		out.err = e
		return out
	}
	tr, e := p.transportV1(modelSendTransport{stateDir: m.state, protocol: p.protocol, next: network})
	if e != nil {
		out.err = e
		return out
	}
	client := openaicompat.Client{BaseURL: m.cfg.Provider.BaseURL, DisableRetry: true, Generation: &openaicompat.GenerationOptions{MaxOutputTokens: *m.cfg.Provider.Generation.MaxOutputTokens}, HTTPClient: &http.Client{Transport: tr, CheckRedirect: refuseBuilderRedirect}}
	out.err = client.Stream(clamped, ports.ModelRequest{Model: m.cfg.Provider.Model, Messages: []ports.Message{{Role: "user", Content: "synthetic local fixture only"}}}, func(ev ports.ModelEvent) error {
		if ev.Kind == ports.UsageEvent && ev.Usage != nil {
			v := *ev.Usage
			out.usage = &v
		}
		if ev.Kind == ports.Done {
			out.done = true
		}
		return nil
	})
	return out
}
func b191PersistResponse(t *testing.T, f *b191Fixture, x b191StreamResult) {
	t.Helper()
	payload := map[string]any{"text": "synthetic local response"}
	if x.usage == nil {
		payload["usage_estimated"] = true
		payload["usage"] = ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}
	} else {
		payload["usage"] = x.usage
	}
	raw, e := json.Marshal(payload)
	if e != nil {
		t.Fatal(e)
	}
	f.finish(t, x.i, string(raw))
}

func TestB191SharedOutputNativeJournalTLSOverlap(t *testing.T) {
	// Actual native adapter + loopback TLS only. No external endpoint or key.
	// We persist its normalized response into the native Journal fixture, not
	// through a production Core hook (deliberately not wired in this batch).
	type observed struct {
		model string
		cap   int
	}
	arrivals := make(chan observed, 3)
	release := make(chan struct{})
	var hit atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var req struct {
			Model string `json:"model"`
			Max   int    `json:"max_tokens"`
		}
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Max <= 0 {
			http.Error(w, "fixture mismatch", 400)
			return
		}
		hit.Add(1)
		arrivals <- observed{req.Model, req.Max}
		if req.Model != "fixture-3" {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"synthetic\"},\"finish_reason\":null}]}\n\n")
		if req.Max == 8 {
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		} else {
			used := 12
			if req.Model == "fixture-3" {
				used = 17
			}
			fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":%d,\"total_tokens\":%d}}\n\n", used, used+1)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	f := b191New(t, server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	outcomes := make(chan b191StreamResult, 2)
	for _, i := range []int{1, 2} {
		go func(i int) { outcomes <- b191Stream(ctx, f, i, server.Client().Transport) }(i)
	}
	got := []observed{}
	for i := 0; i < 2; i++ {
		select {
		case a := <-arrivals:
			got = append(got, a)
		case x := <-outcomes:
			t.Fatal("native physical request did not arrive", x.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if got[0].model == got[1].model || got[0].cap+got[1].cap != 24 || !((got[0].cap == 16 && got[1].cap == 8) || (got[0].cap == 8 && got[1].cap == 16)) {
		t.Fatal("actual wire caps", got)
	}
	// Both physical TLS handlers are parked, proving overlap. Native Started
	// and exact parent CAS receipts plus exclusive send intents already exist.
	f.owner.mu.Lock()
	head := f.owner.head
	f.owner.mu.Unlock()
	cold, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, f.path, f.pin, f.parentTask, f.review, head, f.sources)
	if e != nil || len(cold.Events) != 4 || cold.Snapshot.WorkerCharged != 48 || cold.Snapshot.ReviewerAvailable != 16 {
		t.Fatal(cold, e)
	}
	for _, i := range []int{1, 2} {
		names, e := filepath.Glob(filepath.Join(f.members[i].state, modelSendsDir, "*.intent.json"))
		if e != nil || len(names) != 1 {
			t.Fatal("intent missing before TLS response release", names, e)
		}
	}
	close(release)
	a, b := <-outcomes, <-outcomes
	for _, x := range []b191StreamResult{a, b} {
		if x.err != nil || !x.done || x.permit == nil {
			t.Fatal("native adapter fixture", x.err, x.done)
		}
	}
	// Reviewer cap16 remains physically available before either worker refund.
	reviewer := b191Stream(ctx, f, 3, server.Client().Transport)
	if reviewer.err != nil || !reviewer.done || reviewer.permit.clamped.RemainingOutput != 16 {
		t.Fatal("Reviewer protected physical wire", reviewer.err)
	}
	r := <-arrivals
	if r.model != "fixture-3" || r.cap != 16 || hit.Load() != 3 {
		t.Fatal(r, hit.Load())
	}
	for _, x := range []b191StreamResult{a, b} {
		// HTTP200 and adapter Done without committed native response is insufficient.
		if _, e = x.permit.settleV1(x.ctx); e == nil {
			t.Fatal("noncommitted response refunded")
		}
		b191PersistResponse(t, f, x)
		receipt, e := x.permit.settleV1(x.ctx)
		if x.usage == nil {
			if !errors.Is(e, contract.ErrSharedModelOutputUnknownUsageV1) || receipt.Attempted.EventHash != "" {
				t.Fatal("estimated unknown charged full", receipt, e)
			}
		} else {
			if e != nil || !receipt.Confirmed || receipt.Attempted.ActualOutput != 12 {
				t.Fatal("positive exact same attempt refund", receipt, e)
			}
		}
	}
	f.owner.mu.Lock()
	head = f.owner.head
	f.owner.mu.Unlock()
	cold, e = workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, f.path, f.pin, f.parentTask, f.review, head, f.sources)
	if e != nil || cold.Snapshot.WorkerCharged != 44 || cold.Snapshot.ReviewerCharged != 16 || cold.Snapshot.WorkerAvailable != 4 {
		t.Fatal(cold, e)
	}
	b191PersistResponse(t, f, reviewer)
	breach, e := reviewer.permit.settleV1(reviewer.ctx)
	if !errors.Is(e, contract.ErrSharedModelOutputExhaustedV1) || !breach.Confirmed || breach.Attempted.Kind != contract.SharedModelOutputBreachV1 || breach.Attempted.ActualOutput != 17 {
		t.Fatal("durably recorded breach HOLD", breach, e)
	}
	if p, e := f.owner.reserveV1(f.context(ctx, 4), f.members[4].p.ID, f.members[4].state, f.members[4].cfg); e == nil || p != nil {
		t.Fatal("new send after breach")
	}
	if hit.Load() != 3 {
		t.Fatal("unexpected physical resend")
	}
}

func TestB191SharedOutputParentPublishLossAndNoRetry(t *testing.T) {
	f := b191New(t, "https://fixture.invalid")
	ctx := f.context(t.Context(), 1)
	f.owner.mu.Lock()
	old := f.owner.head
	f.owner.mu.Unlock()
	cold, e := workflowsqlite.ReadSharedModelOutputLedgerV1(t.Context(), f.path, f.pin, f.parentTask, f.review, old, f.sources)
	if e != nil {
		t.Fatal(e)
	}
	sources, e := f.sources(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	var native []contract.SharedModelOutputRunSourceV1
	for _, s := range sources {
		native = append(native, contract.SharedModelOutputRunSourceV1{ParticipantID: s.ParticipantID, PhysicalScopeDigest: s.PhysicalScopeDigest, Events: s.Events})
	}
	candidate, e := contract.ReserveSharedModelOutputV1(f.review, cold.Events, old, native, f.members[1].p.ID, 16)
	if e != nil {
		t.Fatal(e)
	}
	f.parent.mu.Lock()
	f.parent.failAdvance = true
	f.parent.mu.Unlock()
	if p, e := f.owner.reserveV1(ctx, f.members[1].p.ID, f.members[1].state, f.members[1].cfg); e == nil || p != nil {
		t.Fatal("lost parent publish returned transport permit")
	}
	f.owner.mu.Lock()
	held := f.owner.held
	head := f.owner.head
	f.owner.mu.Unlock()
	if !held || head != old {
		t.Fatal("unknown parent publication not held", held, head)
	}
	exact := contract.SharedModelOutputBudgetHeadV1{Sequence: candidate.Sequence, Hash: candidate.EventHash}
	recorded, e := workflowsqlite.ReadSharedModelOutputLedgerV1(t.Context(), f.path, f.pin, f.parentTask, f.review, exact, f.sources)
	if e != nil || len(recorded.Events) != 3 || recorded.Snapshot.WorkerCharged != 40 {
		t.Fatal("original reservation must stay burned", recorded, e)
	}
	if _, e = os.Lstat(filepath.Join(f.members[1].state, modelSendsDir)); !os.IsNotExist(e) {
		t.Fatal("unconfirmed parent minted send dir", e)
	}
	for _, i := range []int{1, 2} {
		if p, e := f.owner.reserveV1(f.context(t.Context(), i), f.members[i].p.ID, f.members[i].state, f.members[i].cfg); e == nil || p != nil {
			t.Fatal("held owner retried")
		}
	}
}

func TestB191SharedOutputOneUseAndReceiptTamper(t *testing.T) {
	f := b191New(t, "https://fixture.invalid")
	ctx := f.context(t.Context(), 1)
	p, e := f.owner.reserveV1(ctx, f.members[1].p.ID, f.members[1].state, f.members[1].cfg)
	if e != nil {
		t.Fatal(e)
	}
	clamped, e := p.clampedContextV1(ctx)
	if e != nil {
		t.Fatal(e)
	}
	var hits atomic.Int32
	next := b191RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		_ = r.Body.Close()
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("local fake"))}, nil
	})
	tr, e := p.transportV1(modelSendTransport{stateDir: p.stateDir, protocol: p.protocol, next: next})
	if e != nil {
		t.Fatal(e)
	}
	send := func() error {
		r, e := http.NewRequestWithContext(clamped, http.MethodPost, p.endpoint, strings.NewReader(`{"model":"fixture-1","max_tokens":16,"stream":true}`))
		if e != nil {
			return e
		}
		res, e := tr.RoundTrip(r)
		if res != nil && res.Body != nil {
			_ = res.Body.Close()
		}
		return e
	}
	if e = send(); e != nil {
		t.Fatal(e)
	}
	if e = send(); e == nil || hits.Load() != 1 {
		t.Fatal("same physical attempt replayed", e, hits.Load())
	}
	f.finish(t, 1, `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	names, e := filepath.Glob(filepath.Join(p.stateDir, modelSendsDir, "*.http.json"))
	if e != nil || len(names) != 1 {
		t.Fatal(names, e)
	}
	if e = os.Chmod(names[0], 0644); e != nil {
		t.Fatal(e)
	}
	if r, e := p.settleV1(clamped); e == nil || r.Attempted.EventHash != "" {
		t.Fatal("tampered wire source credited", r, e)
	}
	f.owner.mu.Lock()
	head := f.owner.head
	f.owner.mu.Unlock()
	cold, e := workflowsqlite.ReadSharedModelOutputLedgerV1(t.Context(), f.path, f.pin, f.parentTask, f.review, head, f.sources)
	if e != nil || cold.Snapshot.WorkerCharged != 40 {
		t.Fatal("tampered original retained full", cold, e)
	}
}

func TestB191SharedOutputExactNativeMemberBinding(t *testing.T) {
	for _, kind := range []string{"wrong native model", "foreign state root"} {
		t.Run(kind, func(t *testing.T) {
			var wrong []int
			if kind == "wrong native model" {
				wrong = []int{1}
			}
			f := b191New(t, "https://fixture.invalid", wrong...)
			ctx := f.context(t.Context(), 1)
			state := f.members[1].state
			if kind == "foreign state root" {
				state = f.members[2].state
			}
			f.owner.mu.Lock()
			old := f.owner.head
			f.owner.mu.Unlock()
			if p, e := f.owner.reserveV1(ctx, f.members[1].p.ID, state, f.members[1].cfg); e == nil || p != nil {
				t.Fatal("foreign original model or member state root admitted")
			}
			cold, e := workflowsqlite.ReadSharedModelOutputLedgerV1(t.Context(), f.path, f.pin, f.parentTask, f.review, old, f.sources)
			if e != nil || len(cold.Events) != 2 || cold.Snapshot.WorkerCharged != 24 {
				t.Fatal("invalid original changed budget", cold, e)
			}
		})
	}
}
