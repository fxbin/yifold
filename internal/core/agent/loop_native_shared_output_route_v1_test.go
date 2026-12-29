package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type b238Fixture struct {
	loop      *Loop
	input     RunInput
	provider  *scriptedProvider
	route     domain.GoalDAGSharedOutputRouteV1
	admission domain.GoalDAGSharedOutputAdmissionV1
	events    []domain.Event
	target    string
}

func b238Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func b238New(t *testing.T, paired bool) *b238Fixture {
	return b238NewMode(t, paired, false)
}
func b238NewMode(t *testing.T, paired, combined bool) *b238Fixture {
	t.Helper()
	loop, input, _, provider, target := checkpointFixture(t, [][]ports.ModelEvent{b199FinalEvents()}, false, "synthetic marked shared Reviewer")
	at := time.Now().UTC().Add(-time.Second)
	d := b238Digest
	input.WorkspaceHash = d("1")
	input.SessionID = domain.NewID("session")
	r := domain.GoalDAGSharedOutputRouteV1{
		Version: 1, SelectedMode: domain.GoalDAGSharedOutputOnlyModeV1, SelectionDigest: d("2"), GoalID: "goal_b238", GoalRevision: 3, ParentScopeDigest: d("3"), ParentMandateDigest: d("4"), GraphDigest: d("5"), NodeDigest: d("6"), ClaimDigest: d("7"), ClaimSequence: 4, ClaimEventHash: d("8"), ObservedParentSequence: 5, ObservedParentRevision: 9, ObservedParentHead: d("9"), RosterDigest: d("a"), AnchorWorkerCoordinateDigest: d("b"), NativeCoordinateDigest: d("c"), SharedOutputMandateDigest: d("d"), SharedOutputReviewDigest: d("e"), SharedOutputPinDigest: d("f"), TaskID: "task_b238", TaskRevision: 3, ChildPhysicalScopeDigest: d("a"), AttachedTaskDigest: d("2"), ReviewedPlanDigest: d("3"), WorkflowID: "wf_goal_dag_claim_v1_" + strings.Repeat("7", 64), WorkflowCreatedHash: d("4"), StepStartedHash: d("5"), ParticipantID: d("6"), Role: domain.GoalDAGSharedOutputReviewerRoleV1, MemberRunID: input.RunID, MemberCreationEventID: domain.NewID("evt"), SessionID: input.SessionID, WorkspaceHash: input.WorkspaceHash, ConfigFingerprint: d("7"), ToolManifestDigest: d("8"), MaxModelRequests: 1, MinRequestOutput: 1, MaxRequestOutput: 8, ParentAcceptedAt: at.Add(-time.Minute), PreparedAt: at.Add(-time.Second), ExpiresAt: at.Add(time.Hour),
	}
	if combined {
		r.SelectedMode = domain.GoalDAGSharedOutputCombinedModeV1
		r.ScopedGrantDigest = d("b")
		r.ClaimSequence = 6
		r.ObservedParentSequence = 7
		r.ObservedParentRevision = 11
	}
	if r.Validate() != nil {
		t.Fatal("invalid native route fixture")
	}
	j, e := sqlite.Open(filepath.Join(t.TempDir(), "journal.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = j.Close() })
	first, e := j.Append(t.Context(), 0, domain.EventDraft{EventID: r.MemberCreationEventID, RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, OccurredAt: at, Type: domain.EventRunCreated, Payload: mustJSON(map[string]any{"task": input.Task, "workspace": "/fixture", "session_id": input.SessionID, "config_fingerprint": r.ConfigFingerprint, "task_ref": map[string]any{"sha256": d("a"), "media_type": "application/vnd.yifold.workflow-run+json", "bytes": 1}, "config_ref": map[string]any{"sha256": d("b"), "media_type": "application/json", "bytes": 1}, "workflow_max_model_requests": r.MaxModelRequests, domain.GoalDAGSharedOutputRouteFieldV1: r})})
	if e != nil {
		t.Fatal(e)
	}
	rd, e := r.Digest()
	if e != nil {
		t.Fatal(e)
	}
	a := domain.GoalDAGSharedOutputAdmissionV1{Version: 1, RouteDigest: rd, CreationSequence: 1, CreationEventHash: "sha256:" + first.EventHash, ParentSequence: r.ObservedParentSequence, ParentRevision: r.ObservedParentRevision, ParentHead: r.ObservedParentHead, BudgetHeadSequence: 0, BudgetHeadHash: d("c"), AdmittedAt: at.Add(time.Millisecond)}
	events := []domain.Event{first}
	if paired {
		second, e := j.Append(t.Context(), 1, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, OccurredAt: a.AdmittedAt, Type: domain.EventRunStarted, Payload: mustJSON(map[string]any{"invocation": "fixture", domain.GoalDAGSharedOutputAdmissionFieldV1: a})})
		if e != nil {
			t.Fatal(e)
		}
		events = append(events, second)
	}
	p, e := domain.Replay(events)
	_, _, ok := p.GoalDAGSharedOutputFactsV1()
	if e != nil || !p.GoalDAGSharedOutputSelectedV1() || ok != paired {
		t.Fatal("valid original durable marker", e)
	}
	loop.Journal = j
	loop.ConfigFingerprint = r.ConfigFingerprint
	loop.WorkflowModelRequestAllowance = &r.MaxModelRequests
	loop.MaxOutputTokens = 16
	return &b238Fixture{loop, input, provider, r, a, events, target}
}
func TestNativeSharedOutputB238NilHostPhysical(t *testing.T) {
	f := b238New(t, true)
	hooks := 0
	f.loop.Hooks = []HookRule{{Event: HookEventUserPromptSubmit, Enabled: true, Actions: []HookAction{{Kind: HookActionQueueFollowup, Content: "synthetic hook"}}}}
	f.loop.OnHookActions = func(HookEvent, []HookAction) { hooks++ }
	_, e := f.loop.Run(t.Context(), f.input)
	got, le := f.loop.Journal.Load(t.Context(), f.input.RunID)
	if !errors.Is(e, ErrSharedModelOutputHoldV1) || len(f.provider.requests) != 0 || !reflect.DeepEqual(got, f.events) || le != nil || hooks != 0 {
		t.Fatalf("valid selected marker without host: physical fake requests=%d, events=%d, err=%v", len(f.provider.requests), len(got), e)
	}
}

type b238BoundHost struct {
	*b199Host
	fixture                                    *b238Fixture
	transport                                  *b199Provider
	verifies                                   int
	deny                                       error
	dropReserve, dropStream, dropAfterResponse bool
	swapJournal                                ports.Journal
}

func (h *b238BoundHost) VerifyNativeSharedOutputAdmissionV1(ctx context.Context, r domain.GoalDAGSharedOutputRouteV1, a domain.GoalDAGSharedOutputAdmissionV1, created, started domain.Event, provider ports.Provider) error {
	h.verifies++
	ev, e := h.journal.Load(ctx, r.MemberRunID)
	if e != nil || provider != h || r != h.fixture.route || a != h.fixture.admission || !reflect.DeepEqual(ev, h.fixture.events) || !reflect.DeepEqual(created, ev[0]) || !reflect.DeepEqual(started, ev[1]) {
		h.t.Fatal("host did not receive exact original pair", e)
	}
	if h.swapJournal != nil {
		h.fixture.loop.Journal = h.swapJournal
	}
	return h.deny
}
func (h *b238BoundHost) PrepareOriginalModelAttemptV1(ctx context.Context, a ports.ModelAttempt, e domain.Event) (int, error) {
	cap, err := h.b199Host.PrepareOriginalModelAttemptV1(ctx, a, e)
	if h.dropReserve {
		h.fixture.loop.SharedModelOutputHostV1 = nil
	}
	return cap, err
}
func (h *b238BoundHost) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	e := h.transport.Stream(ctx, r, emit)
	if h.dropStream || h.dropAfterResponse {
		h.fixture.loop.SharedModelOutputHostV1 = nil
	}
	return e
}
func b238Bind(t *testing.T, f *b238Fixture) *b238BoundHost {
	t.Helper()
	reserve := &b199Host{t: t, journal: f.loop.Journal, dir: t.TempDir(), cap: 8}
	h := &b238BoundHost{b199Host: reserve, fixture: f, transport: &b199Provider{t: t, host: reserve, next: f.provider}}
	f.loop.SharedModelOutputHostV1 = h
	f.loop.Provider = h
	return h
}
func TestNativeSharedOutputB238ExactBoundHost(t *testing.T) {
	f := b238New(t, true)
	h := b238Bind(t, f)
	if _, e := f.loop.Run(t.Context(), f.input); e != nil {
		t.Fatal(e)
	}
	ev, e := f.loop.Journal.Load(t.Context(), f.input.RunID)
	if e != nil || h.verifies != 1 || h.before != 1 || h.after != 1 || h.transport.calls != 1 || len(f.provider.requests) != 1 || countEvent(ev, domain.EventModelRequestStarted) != 1 || countEvent(ev, domain.EventModelResponseFinished) != 1 || ev[len(ev)-1].Type != domain.EventRunCompleted {
		t.Fatal("exact host reserve/physical/settle", e, h.verifies, h.before, h.after, h.transport.calls)
	}
	if _, e = f.loop.Run(t.Context(), f.input); !errors.Is(e, ErrSharedModelOutputHoldV1) || h.transport.calls != 1 {
		t.Fatal("native replay sent again", e)
	}
}
func TestNativeSharedOutputB238WrongHostOrAdmission(t *testing.T) {
	for _, name := range []string{"old_host", "wrong_provider", "typed_nil_host", "deny", "partial", "wrong_session", "wrong_config", "wrong_role_cap", "wrong_task"} {
		t.Run(name, func(t *testing.T) {
			f := b238New(t, name != "partial")
			h := b238Bind(t, f)
			verify := 0
			switch name {
			case "old_host":
				f.loop.SharedModelOutputHostV1 = h.b199Host
			case "wrong_provider":
				f.loop.Provider = f.provider
			case "typed_nil_host":
				f.loop.SharedModelOutputHostV1 = (*b238BoundHost)(nil)
			case "deny":
				h.deny = errors.New("synthetic hold")
				verify = 1
			case "wrong_session":
				f.input.SessionID = "different"
			case "wrong_config":
				f.loop.ConfigFingerprint = b238Digest("9")
			case "wrong_role_cap":
				x := uint64(2)
				f.loop.WorkflowModelRequestAllowance = &x
			case "wrong_task":
				f.input.Task = "different"
			}
			_, e := f.loop.Run(t.Context(), f.input)
			ev, le := f.loop.Journal.Load(t.Context(), f.input.RunID)
			if !errors.Is(e, ErrSharedModelOutputHoldV1) || le != nil || !reflect.DeepEqual(ev, f.events) || h.verifies != verify || h.before != 0 || h.after != 0 || h.transport.calls != 0 || len(f.provider.requests) != 0 {
				t.Fatal("invalid host exposed original Run", e, h.verifies, h.before, h.transport.calls)
			}
		})
	}
}
func TestNativeSharedOutputB238NoFallbackAfterReservation(t *testing.T) {
	for _, name := range []string{"over_role_cap", "drop_reserve", "drop_error", "drop_response"} {
		t.Run(name, func(t *testing.T) {
			f := b238New(t, true)
			h := b238Bind(t, f)
			before, e := os.ReadFile(f.target)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch name {
			case "over_role_cap":
				h.cap = 9
			case "drop_reserve":
				h.dropReserve = true
			case "drop_error":
				h.dropStream = true
				h.transport.cancel = cancel
			case "drop_response":
				h.dropAfterResponse = true
				f.provider.scripts = [][]ports.ModelEvent{b199PatchEvents()}
			}
			_, e = f.loop.Run(ctx, f.input)
			ev, le := f.loop.Journal.Load(t.Context(), f.input.RunID)
			wantPhysical, wantResponse := 0, 0
			if name == "drop_error" || name == "drop_response" {
				wantPhysical = 1
			}
			if name == "drop_response" {
				wantResponse = 1
			}
			after, readErr := os.ReadFile(f.target)
			if !errors.Is(e, ErrSharedModelOutputHoldV1) || le != nil || readErr != nil || !reflect.DeepEqual(before, after) || h.before != 1 || h.after != 0 || h.transport.calls != wantPhysical || countEvent(ev, domain.EventModelRequestStarted) != 1 || countEvent(ev, domain.EventModelResponseFinished) != wantResponse || countEvent(ev, domain.EventModelRequestFailed) != 0 || countEvent(ev, domain.EventRunCancelled) != 0 || countEvent(ev, domain.EventToolCallProposed) != 0 {
				t.Fatal("native hold was downgraded", e, h.before, h.after, h.transport.calls)
			}
		})
	}
}
func TestNativeSharedOutputB238GenericEntriesHoldWithoutHost(t *testing.T) {
	for _, name := range []string{"resume", "script", "bounded", "bounded_script"} {
		t.Run(name, func(t *testing.T) {
			f := b238New(t, true)
			begin := func(context.Context, ports.BoundedApprovalPendingV1, func(domain.BoundedApprovalGrantedPayloadV1, time.Time) error) error {
				t.Fatal("native marker reached generic approval callback")
				return nil
			}
			var e error
			switch name {
			case "resume":
				_, e = f.loop.Resume(t.Context(), f.input, ports.Approval{})
			case "script":
				_, e = f.loop.RunScriptedToolPlan(t.Context(), f.input, ports.Approval{}, nil)
			case "bounded":
				_, e = f.loop.ResumeBoundedApprovalV1(t.Context(), f.input, begin)
			case "bounded_script":
				_, e = f.loop.ResumeScriptedBoundedApprovalV1(t.Context(), f.input, begin)
			}
			ev, le := f.loop.Journal.Load(t.Context(), f.input.RunID)
			if !errors.Is(e, ErrSharedModelOutputHoldV1) || le != nil || !reflect.DeepEqual(ev, f.events) || len(f.provider.requests) != 0 {
				t.Fatal("generic path accepted selected marker", e)
			}
		})
	}
}

func TestNativeSharedOutputB238CombinedReviewerFactualOnly(t *testing.T) {
	f := b238NewMode(t, true, true)
	h := b238Bind(t, f)
	_, e := f.loop.Run(t.Context(), f.input)
	ev, le := f.loop.Journal.Load(t.Context(), f.input.RunID)
	if !errors.Is(e, ErrSharedModelOutputHoldV1) || le != nil || !reflect.DeepEqual(ev, f.events) || h.verifies != 0 || h.transport.calls != 0 {
		t.Fatal("combined factual marker became executable", e)
	}
}

func TestNativeSharedOutputB238CopiedJournalIsNotOriginal(t *testing.T) {
	f := b238New(t, true)
	h := b238Bind(t, f)
	clone, e := sqlite.Open(filepath.Join(t.TempDir(), "copy.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer clone.Close()
	for i, ev := range f.events {
		got, e := clone.Append(t.Context(), uint64(i), domain.EventDraft{EventID: ev.EventID, RunID: ev.RunID, WorkspaceHash: ev.WorkspaceHash, OccurredAt: ev.OccurredAt, Type: ev.Type, Payload: ev.Payload})
		if e != nil || !reflect.DeepEqual(got, ev) {
			t.Fatal("not exact fixture copy", e)
		}
	}
	h.swapJournal = clone
	_, e = f.loop.Run(t.Context(), f.input)
	orig, oe := h.journal.Load(t.Context(), f.input.RunID)
	copied, ce := clone.Load(t.Context(), f.input.RunID)
	if !errors.Is(e, ErrSharedModelOutputHoldV1) || oe != nil || ce != nil || !reflect.DeepEqual(orig, f.events) || !reflect.DeepEqual(copied, f.events) || h.verifies != 1 || h.before != 0 || h.transport.calls != 0 {
		t.Fatal("copied journal became original authority", e)
	}
}
