//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b217bFixture(t *testing.T) *b212Fixture {
	t.Helper()
	f := goalDAGPreviewFixture(t, 2)
	for _, i := range f.items {
		if e := os.Chmod(i.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	preview, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	a, r := b206Intent(t, f, preview, time.Hour, func(context.Context, goalDAGParentActivationReviewV1) error { return nil })
	out, e := f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest)
	if e != nil || !out.Confirmed {
		t.Fatal(e)
	}
	b := &b212Fixture{f: f, a: a, activation: out, pins: map[task.ID]os.FileInfo{}, cfg: map[string]config.Config{}}
	m := out.Current.GoalDAGParentAuthority.Mandate
	review := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 65536, ReviewerReserve: 16384, AllowDownsize: true}
	members := []task.GoalDAGParentSharedOutputMemberV1{}
	for i, n := range m.Graph.Nodes {
		nd, _ := n.Digest()
		for j, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			id := b191Digest(string(rune('1' + i*2 + j)))
			cfg := withTestProvider(config.Defaults())
			cfg.Provider.Model = fmt.Sprintf("offline-%d-%d", i, j)
			cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
			cfg.Provider.APIKeyEnv = ""
			cfg.Provider.Capability.MaxOutputTokens = 32768
			cfg.Provider.Capability.ContextWindowTokens = 65536
			cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: b191Int(16384)}
			cfg.Budget.MaxOutputTokens = 65536
			cfg.Context.MaxPromptTokens = 4096
			b.cfg[id] = cfg
			cap := n.MaxModelRequests - 1
			if j == 1 {
				cap = 1
			}
			review.Participants = append(review.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: n.WorkspaceHash, PhysicalScopeDigest: n.PhysicalScopeDigest, ConfigFingerprint: cfg.Fingerprint(), MaxRequestOutput: 16384, MinRequestOutput: 1})
			members = append(members, task.GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: n.TaskID, NodeDigest: nd, NativeCoordinateDigest: b191Digest(string(rune('a' + i*2 + j))), MaxModelRequests: cap})
		}
	}
	sort.Slice(review.Participants, func(i, j int) bool { return review.Participants[i].ID < review.Participants[j].ID })
	sort.Slice(members, func(i, j int) bool { return members[i].ParticipantID < members[j].ParticipantID })
	b.intent, e = f.svc.newGoalDAGParentBudgetIntentV1(t.Context(), a, out, review, members, 30*time.Minute, func(context.Context, goalDAGParentBudgetReviewV1) error { b.calls++; return nil }, func(_ context.Context, id task.ID) (os.FileInfo, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.pins[id], nil
	})
	if e != nil {
		t.Fatal(e)
	}
	b.review, e = b.intent.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return b
}

type b217bSource struct {
	p     contract.SharedModelOutputParticipantV1
	a     ports.ModelAttempt
	child goalDAGObservedScopeV1
}

func b217bStart(t *testing.T, b *b212Fixture, o *goalDAGParentBudgetOwnerV1, id task.ID) b217bSource {
	t.Helper()
	var p contract.SharedModelOutputParticipantV1
	for i, m := range o.mandate.Members {
		if m.TaskID == id && o.mandate.Review.Participants[i].Role == contract.SharedModelOutputWorkerV1 {
			p = o.mandate.Review.Participants[i]
			break
		}
	}
	if p.ID == "" {
		t.Fatal("missing original Worker")
	}
	b.claim(t, o, id)
	child, ok := o.child(id)
	if !ok {
		t.Fatal("child")
	}
	path := goalDAGWorkerJournalPathV1(child)
	j, e := journalsqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	turn, attempt := domain.NewTurnID(), domain.NewAttemptID()
	raw, _ := json.Marshal(map[string]string{"task": "synthetic original member", "workspace": child.scope.Workspace, "session_id": domain.NewID("session"), "config_fingerprint": p.ConfigFingerprint})
	cfg := b.cfg[p.ID]
	model, _ := json.Marshal(map[string]string{"provider": providerKindForProtocol(cfg.Provider.Protocol), "model": cfg.Provider.Model})
	for i, d := range []domain.EventDraft{{Type: domain.EventRunCreated, EventID: p.CreationEventID, Payload: raw}, {Type: domain.EventRunStarted}, {Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)}, {Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: model}} {
		d.RunID = p.RunID
		d.WorkspaceHash = p.WorkspaceHash
		if _, e = j.Append(t.Context(), uint64(i), d); e != nil {
			t.Fatal(e)
		}
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	b.mu.Lock()
	b.pins[id] = pin
	b.mu.Unlock()
	return b217bSource{p: p, a: ports.ModelAttempt{RunID: p.RunID, ID: attempt, RemainingOutput: 65536}, child: child}
}
func TestSharedOutputMutationOrderB217bOriginalOverlap(t *testing.T) {
	b := b217bFixture(t)
	o := b.issue(t, nil)
	nodes := o.intent.row.GoalDAGParentAuthority.Mandate.Graph.Nodes
	s1 := b217bStart(t, b, o, nodes[0].TaskID)
	s2 := b217bStart(t, b, o, nodes[1].TaskID)
	row := *o.current.Load()
	v, e := task.ReadGoalDAGParentSharedOutputV1(row)
	if e != nil {
		t.Fatal(e)
	}
	gate, e := newSharedModelOutputGateV1(t.Context(), o.ledgerPath, string(row.ID), o.identity.Pin, o.mandate.Review, *v.Head, o.sources, o)
	if e != nil {
		t.Fatal(e)
	}
	ctx1 := ports.WithModelAttempt(t.Context(), s1.a)
	ctx2 := ports.WithModelAttempt(t.Context(), s2.a)
	p1, e := gate.reserveV1(ctx1, s1.p.ID, s1.child.scope.StateDir, b.cfg[s1.p.ID])
	if e != nil || p1 == nil {
		t.Fatal(e)
	}
	clamped1, e := p1.clampedContextV1(ctx1)
	if e != nil {
		t.Fatal(e)
	}
	p1.used.Store(true) // Guard-only synthetic probe: no HTTP/intent/transport.
	parentHeld := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	var p2 *sharedModelOutputPermitV1
	o.checkpoint = func(phase string) error {
		if phase == goalDAGBudgetBeforePublishV1 {
			close(parentHeld)
			<-release
		}
		return nil
	}
	go func() {
		var e error
		p2, e = gate.reserveV1(ctx2, s2.p.ID, s2.child.scope.StateDir, b.cfg[s2.p.ID])
		done <- e
	}()
	select {
	case <-parentHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("no parent mutation")
	}
	// Actual parent lease held, but the second mutation owns gate.mu first.
	guardDone := make(chan error, 1)
	started := make(chan struct{})
	go func() { close(started); guardDone <- p1.checkPhysicalV1(clamped1) }()
	<-started
	select {
	case e := <-guardDone:
		close(release)
		<-done
		t.Fatalf("guard bypassed serial mutation: %v", e)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	secondErr := <-done
	guardErr := <-guardDone
	if guardErr != nil || secondErr != nil || p2 == nil {
		t.Fatalf("original overlapping guard or reserve false HOLD: guard=%v second=%v parentHeld=%v gateHeld=%v", guardErr, secondErr, o.held.Load(), gate.held)
	}
	// An explicitly externally held parent context is refused before gate entry.
	if e = o.withParentMutationV1(ctx2, func(c context.Context) error {
		if _, e := gate.reserveV1(c, s2.p.ID, s2.child.scope.StateDir, b.cfg[s2.p.ID]); e == nil {
			t.Error("nested parent mutation accepted")
		}
		if e = p1.checkPhysicalV1(ports.WithModelAttempt(c, p1.clamped)); e == nil {
			t.Error("parent lease carried into physical guard")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	clamped2, e := p2.clampedContextV1(ctx2)
	if e != nil {
		t.Fatal(e)
	}
	p2.used.Store(true)
	if e = p2.checkPhysicalV1(clamped2); e != nil {
		t.Fatal(e)
	}
	l, e := lock.AcquireExistingPinned(o.parentPath(), o.intent.activation.locker)
	if e != nil {
		t.Fatal("parent lease not released", e)
	}
	_ = l.Release()
}

type b217bOptionalParent struct {
	*b191Parent
	gate   *sharedModelOutputGateV1
	calls  atomic.Int32
	active atomic.Bool
	lose   bool
}

func (p *b217bOptionalParent) permitsSharedOutputMutationEntryV1(ctx context.Context) bool {
	return ctx != nil && ctx.Err() == nil && !p.active.Load()
}
func (p *b217bOptionalParent) withSharedOutputMutationV1(ctx context.Context, fn func(context.Context) error) error {
	if p.gate == nil || p.gate.mu.TryLock() {
		if p.gate != nil {
			p.gate.mu.Unlock()
		}
		return errSharedModelOutputGateHoldV1
	}
	if !p.active.CompareAndSwap(false, true) {
		return errSharedModelOutputGateHoldV1
	}
	defer p.active.Store(false)
	p.calls.Add(1)
	e := fn(ctx)
	if e == nil && p.lose {
		return errSharedModelOutputGateHoldV1
	}
	return e
}
func TestSharedOutputMutationOrderB217bOptionalSettlementAndAckLoss(t *testing.T) {
	for _, lose := range []bool{false, true} {
		t.Run(fmt.Sprint(lose), func(t *testing.T) {
			var parent *b217bOptionalParent
			var physical atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				physical.Add(1)
				if parent.active.Load() {
					t.Error("parent mutation active across local synthetic HTTP")
				}
				if r.Header.Get("Authorization") != "" {
					t.Error("credential unexpectedly used")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"synthetic\"},\"finish_reason\":null}]}\n\n")
				fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":12,\"total_tokens\":13}}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer server.Close()
			f := b191New(t, server.URL)
			parent = &b217bOptionalParent{b191Parent: f.parent, lose: lose}
			g, e := newSharedModelOutputGateV1(t.Context(), f.path, f.parentTask, f.pin, f.review, f.parent.head, f.sources, parent)
			if e != nil {
				t.Fatal(e)
			}
			parent.gate = g
			f.owner = g
			m := f.members[1]
			ctx := f.context(t.Context(), 1)
			if lose {
				p, e := g.reserveV1(ctx, m.p.ID, m.state, m.cfg)
				if e == nil || p != nil || !g.held || physical.Load() != 0 || parent.calls.Load() != 1 {
					t.Fatal("post-publication wrapper loss exposed original permit", e)
				}
				head := f.parent.head
				read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(t.Context(), f.path, f.pin, f.parentTask, f.review, head, f.sources)
				if e != nil || read.Snapshot.PendingReservations != 1 {
					t.Fatal("original charged event missing", e)
				}
				return
			}
			x := b191Stream(t.Context(), f, 1, server.Client().Transport)
			if x.err != nil || !x.done || physical.Load() != 1 || parent.calls.Load() != 1 || parent.active.Load() {
				t.Fatal("explicit reserve or physical guard", x.err)
			}
			b191PersistResponse(t, f, x)
			r, e := x.permit.settleV1(x.ctx)
			if e != nil || !r.Confirmed || parent.calls.Load() != 2 || parent.active.Load() {
				t.Fatal("optional settle did not follow gate lock", e)
			}
		})
	}
}
