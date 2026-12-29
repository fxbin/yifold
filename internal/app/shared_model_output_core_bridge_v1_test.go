//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

type b202Member struct {
	p                      contract.SharedModelOutputParticipantV1
	cfg                    config.Config
	state, path, workspace string
	pin, statePin          os.FileInfo
	j                      *journalsqlite.Journal
	loop                   *agent.Loop
	bridge                 *sharedModelOutputCoreBridgeV1
}
type b202Fixture struct {
	root, parent, path string
	review             contract.SharedModelOutputBudgetReviewV1
	pin                workflowsqlite.SharedModelOutputLedgerPinV1
	members            []*b202Member
	parentGate         *b191Parent
	owner              *sharedModelOutputGateV1
}

func (f *b202Fixture) sources(ctx context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
	out := []workflowsqlite.SharedModelOutputLedgerSourceV1{}
	for _, m := range f.members {
		before, e := os.Lstat(m.path)
		state, e2 := projectVerificationPairPrivateDir(m.state)
		if e != nil || e2 != nil || !os.SameFile(before, m.pin) || before.Mode() != m.pin.Mode() || !os.SameFile(state, m.statePin) {
			return nil, ErrTaskConflict
		}
		ids, e := m.j.RunIDs(ctx)
		if e != nil || len(ids) != 1 || ids[0] != m.p.RunID {
			return nil, ErrTaskConflict
		}
		events, e := m.j.Load(ctx, m.p.RunID)
		after, e2 := os.Lstat(m.path)
		if e != nil || e2 != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
			return nil, ErrTaskConflict
		}
		out = append(out, workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: m.p.ID, PhysicalScopeDigest: m.p.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourcePresentV1, Events: events})
	}
	return out, nil
}
func b202New(t *testing.T, server *httptest.Server) *b202Fixture {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	parentDir := filepath.Join(root, "parent")
	if e = os.Mkdir(parentDir, 0700); e != nil {
		t.Fatal(e)
	}
	parentPin, e := os.Lstat(parentDir)
	if e != nil {
		t.Fatal(e)
	}
	f := &b202Fixture{root: root, parent: domain.NewID("task"), review: contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: b191Digest("a"), ReviewedPlanDigest: b191Digest("b"), GrantDigest: b191Digest("c"), TotalOutput: 64, ReviewerReserve: 16, AllowDownsize: true}}
	for i := 0; i < 4; i++ {
		cfg := withTestProvider(config.Defaults())
		cfg.Provider.BaseURL = server.URL
		cfg.Provider.Model = fmt.Sprintf("fixture-%d", i)
		cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
		cfg.Provider.APIKeyEnv = ""
		cfg.Provider.Capability.MaxOutputTokens = 32
		cfg.Provider.Capability.ContextWindowTokens = 4096
		gen := 16
		if i == 0 {
			gen = 32
		}
		cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: b191Int(gen)}
		cfg.Budget.MaxOutputTokens = 64
		cfg.Context.MaxPromptTokens = 32
		role := contract.SharedModelOutputWorkerV1
		if i == 3 {
			role = contract.SharedModelOutputReviewerV1
		}
		p := contract.SharedModelOutputParticipantV1{ID: b191Digest(string(rune('1' + i))), Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: b191Digest(string(rune('a' + i))), PhysicalScopeDigest: b191Digest(string(rune('b' + i))), ConfigFingerprint: cfg.Fingerprint(), MaxRequestOutput: 32, MinRequestOutput: 1}
		m := &b202Member{p: p, cfg: cfg, state: filepath.Join(root, fmt.Sprintf("state-%d", i)), workspace: filepath.Join(root, fmt.Sprintf("work-%d", i))}
		m.path = filepath.Join(m.state, "runs.db")
		for _, dir := range []string{m.state, m.workspace} {
			if e = os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
		}
		if e = os.WriteFile(filepath.Join(m.workspace, "marker.txt"), []byte("original\n"), 0600); e != nil {
			t.Fatal(e)
		}
		m.j, e = journalsqlite.Open(m.path)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { _ = m.j.Close() })
		if e = os.Chmod(m.path, 0600); e != nil {
			t.Fatal(e)
		}
		m.pin, e = os.Lstat(m.path)
		if e != nil {
			t.Fatal(e)
		}
		m.statePin, e = os.Lstat(m.state)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(map[string]string{"task": "synthetic Core shared output", "workspace": m.workspace, "session_id": domain.NewID("session"), "config_fingerprint": p.ConfigFingerprint})
		for j, d := range []domain.EventDraft{{Type: domain.EventRunCreated, EventID: p.CreationEventID, Payload: raw}, {Type: domain.EventRunStarted}} {
			d.RunID = p.RunID
			d.WorkspaceHash = p.WorkspaceHash
			if _, e = m.j.Append(t.Context(), uint64(j), d); e != nil {
				t.Fatal(e)
			}
		}
		f.members = append(f.members, m)
		f.review.Participants = append(f.review.Participants, p)
	}
	// Original history charged24 is a fixture, not a physical model request.
	m := f.members[0]
	turn, attempt := domain.NewTurnID(), domain.NewAttemptID()
	started, _ := json.Marshal(map[string]string{"provider": providerKindForProtocol(m.cfg.Provider.Protocol), "model": m.cfg.Provider.Model})
	for j, d := range []domain.EventDraft{{Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)}, {Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: started}} {
		d.RunID = m.p.RunID
		d.WorkspaceHash = m.p.WorkspaceHash
		if _, e = m.j.Append(t.Context(), uint64(j+2), d); e != nil {
			t.Fatal(e)
		}
	}
	name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(f.parent, f.review.OwnerScopeDigest)
	if e != nil {
		t.Fatal(e)
	}
	f.path = filepath.Join(parentDir, name)
	pin, head, e := workflowsqlite.CreateSharedModelOutputLedgerV1(t.Context(), f.path, parentPin, f.parent, f.review, f.sources)
	if e != nil {
		t.Fatal(e)
	}
	f.pin = pin
	receipt, e := workflowsqlite.ReserveSharedModelOutputLedgerV1(t.Context(), f.path, pin, f.parent, f.review, head, f.sources, m.p.ID, 32)
	if e != nil || !receipt.Confirmed {
		t.Fatal(e)
	}
	_, e = m.j.Append(t.Context(), 4, domain.EventDraft{Type: domain.EventModelResponseFinished, RunID: m.p.RunID, WorkspaceHash: m.p.WorkspaceHash, TurnID: &turn, AttemptID: &attempt, Payload: json.RawMessage(`{"text":"historical synthetic","usage":{"prompt_tokens":1,"completion_tokens":24,"total_tokens":25}}`)})
	if e != nil {
		t.Fatal(e)
	}
	receipt, e = workflowsqlite.SettleSharedModelOutputLedgerV1(t.Context(), f.path, pin, f.parent, f.review, receipt.Head, f.sources, attempt)
	if e != nil || !receipt.Confirmed {
		t.Fatal(e)
	}
	digest, _ := f.review.Digest()
	members := map[string]b191ParentMember{}
	for _, m := range f.members {
		members[m.p.ID] = b191ParentMember{p: m.p, state: m.state, pin: m.statePin}
	}
	f.parentGate = &b191Parent{identity: sharedModelOutputParentIdentityV1{ParentTaskID: f.parent, OwnerScopeDigest: f.review.OwnerScopeDigest, ReviewDigest: digest, LedgerPath: f.path, Pin: pin}, head: receipt.Head, members: members}
	f.owner, e = newSharedModelOutputGateV1(t.Context(), f.path, f.parent, pin, f.review, receipt.Head, f.sources, f.parentGate)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	for _, m := range f.members[1:] {
		m.bridge, e = newSharedModelOutputCoreBridgeV1(t.Context(), f.owner, m.p.ID, m.state, m.cfg, roots)
		if e != nil {
			t.Fatal("bridge", e)
		}
		workspace, e := tools.NewWorkspace(m.workspace, nil, 4096, 100, 4096)
		if e != nil {
			t.Fatal(e)
		}
		registry, e := tools.NewRegistry(tools.ReadFile{Workspace: workspace})
		if e != nil {
			t.Fatal(e)
		}
		gate, e := policy.New("deny", "deny", nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		limit := uint64(2)
		m.loop = &agent.Loop{Journal: m.j, Provider: m.bridge, SharedModelOutputHostV1: m.bridge, Tools: registry, Gate: gate, VerificationWorkspace: workspace, Model: m.cfg.Provider.Model, ProviderKind: providerKindForProtocol(m.cfg.Provider.Protocol), ConfigFingerprint: m.p.ConfigFingerprint, MaxOutputTokens: 64, MaxTurns: 2, WorkflowModelRequestAllowance: &limit}
	}
	return f
}
func (f *b202Fixture) run(ctx context.Context, i int) error {
	m := f.members[i]
	_, e := m.loop.Run(ctx, agent.RunInput{RunID: m.p.RunID, WorkspaceHash: m.p.WorkspaceHash, Task: "synthetic Core shared output"})
	return e
}
func (f *b202Fixture) read(t *testing.T) workflowsqlite.SharedModelOutputLedgerReadV1 {
	t.Helper()
	f.owner.mu.Lock()
	defer f.owner.mu.Unlock()
	x, e := f.owner.readCurrentLockedV1(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	return x
}
func TestB202NativeCoreSharedOutputOverlap(t *testing.T) {
	type arrival struct {
		model string
		cap   int
	}
	arrivals := make(chan arrival, 4)
	release := make(chan struct{})
	var once sync.Once
	unlock := func() { once.Do(func() { close(release) }) }
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Model string `json:"model"`
			Cap   int    `json:"max_tokens"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "bad fixture", 400)
			return
		}
		arrivals <- arrival{q.Model, q.Cap}
		if q.Model != "fixture-3" {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"synthetic\"},\"finish_reason\":null}]}\n\n")
		if q.Cap == 8 {
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		} else {
			used := 12
			if q.Model == "fixture-3" {
				used = 16
			}
			fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":%d,\"total_tokens\":%d}}\n\n", used, used+1)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	defer unlock()
	f := b202New(t, srv)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// Both original Started commits exist before either reservation. No blocking
	// native fixture writer behind a cold immutable WAL-incompatible reader.
	ready := make(chan struct{}, 2)
	goGate := make(chan struct{})
	for _, m := range f.members[1:3] {
		m.loop.OnEvent = func(e domain.Event) {
			if e.Type == domain.EventModelRequestStarted {
				ready <- struct{}{}
				<-goGate
			}
		}
	}
	type outcome struct {
		i int
		e error
	}
	done := make(chan outcome, 2)
	for i := 1; i <= 2; i++ {
		go func(i int) { done <- outcome{i, f.run(ctx, i)} }(i)
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("no native start", ctx.Err())
		}
	}
	close(goGate)
	got := []arrival{}
	for range 2 {
		select {
		case a := <-arrivals:
			got = append(got, a)
		case <-ctx.Done():
			t.Fatal("no two physical sends", ctx.Err())
		}
	}
	caps := []int{got[0].cap, got[1].cap}
	sort.Ints(caps)
	if !reflect.DeepEqual(caps, []int{8, 16}) {
		t.Fatalf("actual shared wire caps wrong: %v", caps)
	}
	read := f.read(t)
	if read.Snapshot.WorkerCharged != 48 || read.Snapshot.WorkerAvailable != 0 || read.Snapshot.ReviewerAvailable != 16 || read.Snapshot.PendingReservations != 2 {
		t.Fatalf("pre-release exact ledger %+v", read.Snapshot)
	}
	for _, m := range f.members[1:3] {
		ev, e := m.j.Load(t.Context(), m.p.RunID)
		if e != nil || ev[len(ev)-1].Type != domain.EventModelRequestStarted {
			t.Fatal("no original started", e)
		}
		if ev[len(ev)-1].AttemptID == nil {
			t.Fatal("missing attempt")
		}
		stem := fmt.Sprintf("%x", sha256.Sum256([]byte(*ev[len(ev)-1].AttemptID)))
		raw, e := os.ReadFile(filepath.Join(m.state, modelSendsDir, stem+".intent.json"))
		var intent modelSendIntent
		if e != nil || json.Unmarshal(raw, &intent) != nil || intent.Run != m.p.RunID || intent.Attempt != *ev[len(ev)-1].AttemptID || intent.Remaining <= 0 {
			t.Fatal("original physical intent not durable before release", e)
		}
		var found bool
		for _, r := range read.Events {
			if r.AttemptID == intent.Attempt && r.Kind == contract.SharedModelOutputReservationV1 && r.ReservedOutput == uint64(intent.Remaining) {
				found = true
			}
		}
		if !found {
			t.Fatal("physical intent lacks original durable reservation")
		}

	}
	// Reviewer can independently use its protected floor while both Workers are
	// still physically waiting. No in-memory result accounting can fake this.
	if e := f.run(ctx, 3); e != nil {
		t.Fatal("reviewer failed", e)
	}
	select {
	case a := <-arrivals:
		if a.model != "fixture-3" || a.cap != 16 {
			t.Fatal(a)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	unlock()
	for range 2 {
		x := <-done
		m := f.members[x.i]
		model := m.cfg.Provider.Model
		small := got[0].model == model && got[0].cap == 8 || got[1].model == model && got[1].cap == 8
		if small != errors.Is(x.e, agent.ErrSharedModelOutputHoldV1) || (!small && x.e != nil) {
			t.Fatalf("outcome %s %v", model, x.e)
		}
		ev, e := m.j.Load(t.Context(), m.p.RunID)
		if e != nil {
			t.Fatal(e)
		}
		n := 0
		for _, v := range ev {
			if v.Type == domain.EventModelRequestStarted {
				n++
			}
			if v.Type == domain.EventOperationStarted {
				t.Fatal("unknown response caused effect")
			}
		}
		if n != 1 {
			t.Fatal("unexpected resend", n)
		}
		if small && ev[len(ev)-1].Type != domain.EventModelRequestStarted {
			t.Fatal("missing unresolved original Started (required usage absent)", ev[len(ev)-1].Type)
		}
	}
	read = f.read(t)
	if read.Snapshot.WorkerCharged != 44 || read.Snapshot.ReviewerCharged != 16 || read.Snapshot.PendingReservations != 1 || read.Snapshot.SettledReservations != 3 {
		t.Fatalf("final exact ledger %+v", read.Snapshot)
	}
	for _, m := range f.members[1:] {
		b, e := os.ReadFile(filepath.Join(m.workspace, "marker.txt"))
		if e != nil || string(b) != "original\n" {
			t.Fatal("source effect", e)
		}
	}
	select {
	case a := <-arrivals:
		t.Fatal("unexpected physical retry", a)
	default:
	}
	t.Logf("two native Core physical overlaps with original durable reservations, wire caps=%v reviewer16, unknown holds8 / known12 refund4", caps)
}

func TestB202NativeBridgeRejectsForeignAndUnreserved(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	f := b202New(t, srv)
	m := f.members[1]
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	before := f.read(t)
	for _, kind := range []string{"foreign-member-root", "credential", "wrong-model", "non-loopback", "no-roots"} {
		t.Run(kind, func(t *testing.T) {
			cfg := m.cfg
			state := m.state
			pool := roots
			switch kind {
			case "foreign-member-root":
				state = f.members[2].state
			case "credential":
				cfg.Provider.APIKeyEnv = "SYNTHETIC_NEVER_RESOLVE"
			case "wrong-model":
				cfg.Provider.Model = "foreign"
			case "non-loopback":
				cfg.Provider.BaseURL = "https://example.invalid:443"
			case "no-roots":
				pool = nil
			}
			if b, e := newSharedModelOutputCoreBridgeV1(t.Context(), f.owner, m.p.ID, state, cfg, pool); e == nil || b != nil {
				t.Fatal("invalid bridge accepted", kind)
			}
		})
	}
	turn, attempt := domain.NewTurnID(), domain.NewAttemptID()
	a := ports.ModelAttempt{RunID: m.p.RunID, ID: attempt, RemainingOutput: 64}
	ctx := ports.WithModelAttempt(t.Context(), a)
	if e := m.bridge.Stream(ctx, ports.ModelRequest{Model: m.cfg.Provider.Model}, func(ports.ModelEvent) error { return nil }); e == nil {
		t.Fatal("stream without reservation")
	}
	payload, _ := json.Marshal(map[string]string{"provider": providerKindForProtocol(m.cfg.Provider.Protocol), "model": m.cfg.Provider.Model})
	var native domain.Event
	for j, d := range []domain.EventDraft{{Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)}, {Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: payload}} {
		d.RunID = m.p.RunID
		d.WorkspaceHash = m.p.WorkspaceHash
		var e error
		native, e = m.j.Append(t.Context(), uint64(j+2), d)
		if e != nil {
			t.Fatal(e)
		}
	}
	wrong := native
	wrong.EventHash = "foreign"
	if cap, e := m.bridge.PrepareOriginalModelAttemptV1(ctx, a, wrong); e == nil || cap != 0 {
		t.Fatal("foreign native source accepted")
	}
	if cap, e := m.bridge.PrepareOriginalModelAttemptV1(ctx, a, native); e == nil || cap != 0 {
		t.Fatal("held member retried")
	}
	if e := m.bridge.Stream(ctx, ports.ModelRequest{Model: m.cfg.Provider.Model}, func(ports.ModelEvent) error { return nil }); e == nil {
		t.Fatal("held member physically sent")
	}
	after := f.read(t)
	if !reflect.DeepEqual(before, after) || hits.Load() != 0 {
		t.Fatal("invalid bridge mutated ledger or network", hits.Load())
	}
}
