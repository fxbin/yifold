//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

var errGoalDAGNativeScopedInitialAskHoldV1 = errors.New("original scoped selected initial Ask unconfirmed; no retry or dispatch")

// Private synthetic-only factory; no generic service provider, credential
// resolution, network route, Boot or authority is constructed in this slice.
type goalDAGScopedNativeInitialAskFactoryV1 func(config.Config) (ports.Provider, error)
type goalDAGScopedNativeInitialAskCheckpointV1 func(string, uint64) error

type goalDAGScopedNativeInitialAskOutcomeV1 struct {
	ReviewOnly, AskConfirmed bool
	AttemptConfirmed         bool
	Birth                    goalDAGScopedBirthPublishResultV1
	RunID                    domain.RunID
	AskHead                  journalsqlite.GoalDAGNativeSelectedAskHeadV1
	AttemptHead              journalsqlite.GoalDAGNativeSelectedAskHeadV1
}

type goalDAGScopedNativeInitialAskRequestV1 struct {
	self         *goalDAGScopedNativeInitialAskRequestV1
	original     *goalDAGParentScopedOwnerV1
	out          *goalDAGScopedNativeInitialAskOutcomeV1
	factory      goalDAGScopedNativeInitialAskFactoryV1
	wireReview   *goalDAGNativeInitialWireReviewV1
	checkpoint   goalDAGScopedNativeInitialAskCheckpointV1
	session      *goalDAGScopedNativeInitialAskSessionV1
	dual         *goalDAGScopedNativeDualInitialAskV1
	attemptMode  bool
	credentialed *goalDAGScopedNativeCredentialedAskReviewV1
}

type goalDAGScopedNativeInitialAskSessionV1 struct {
	self          *goalDAGScopedNativeInitialAskSessionV1
	service       Service
	request       *goalDAGScopedNativeInitialAskRequestV1
	original      *goalDAGParentScopedOwnerV1
	owner         *goalDAGNativeScopedRuntimeOwnerV1
	member        *goalDAGNativeScopedRuntimeMemberV1
	child         *goalDAGNativeSelectedChildFactsV1
	state         *goalDAGScopedNativeAttachedChildFactsV1
	deadline      time.Time
	active        atomic.Bool
	workflowLease *goalDAGNativeSelectedWorkflowLeaseV1
	childLease    *lock.Lock
	hot           *journalsqlite.GoalDAGNativeSelectedHotJournalV1
	journal       *goalDAGScopedNativeInitialAskJournalV1
	wire          *goalDAGNativeInitialWireV1
	attempt       *goalDAGScopedNativeAttemptPhaseV1
	closed        bool
	coldPin       journalsqlite.GoalDAGNativeSelectedBirthPinV1
	ask           journalsqlite.GoalDAGNativeSelectedAskObservationV1
}

func (s Service) observeOriginalNativeScopedInitialAskV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, factory goalDAGScopedNativeInitialAskFactoryV1, checkpoint goalDAGScopedNativeInitialAskCheckpointV1) (goalDAGScopedNativeInitialAskOutcomeV1, error) {
	return s.observeOriginalNativeScopedInitialAskModeV1(ctx, o, factory, nil, checkpoint)
}
func (s Service) observeOriginalNativeScopedInitialAskLoopbackV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, review *goalDAGNativeInitialWireReviewV1, checkpoint goalDAGScopedNativeInitialAskCheckpointV1) (goalDAGScopedNativeInitialAskOutcomeV1, error) {
	return s.observeOriginalNativeScopedInitialAskModeV1(ctx, o, nil, review, checkpoint)
}
func (s Service) observeOriginalNativeScopedInitialAskModeV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, factory goalDAGScopedNativeInitialAskFactoryV1, review *goalDAGNativeInitialWireReviewV1, checkpoint goalDAGScopedNativeInitialAskCheckpointV1) (goalDAGScopedNativeInitialAskOutcomeV1, error) {
	return s.observeOriginalNativeScopedAskPhaseV1(ctx, o, factory, review, checkpoint, false)
}
func (s Service) observeOriginalNativeScopedAskPhaseV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, factory goalDAGScopedNativeInitialAskFactoryV1, review *goalDAGNativeInitialWireReviewV1, checkpoint goalDAGScopedNativeInitialAskCheckpointV1, attempt bool) (out goalDAGScopedNativeInitialAskOutcomeV1, err error) {
	out.ReviewOnly = true
	if o == nil || (factory == nil) == (review == nil) || attempt && (factory == nil || review != nil) || s.preflightNativeScopedInitialAskConfigV1(ctx, o, review) != nil {
		return out, ErrTaskConflict
	}
	return s.observeOriginalNativeScopedAskRequestV1(ctx, o, factory, review, checkpoint, attempt, nil)
}
func (s Service) observeOriginalNativeScopedAskRequestV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, factory goalDAGScopedNativeInitialAskFactoryV1, review *goalDAGNativeInitialWireReviewV1, checkpoint goalDAGScopedNativeInitialAskCheckpointV1, attempt bool, credentialed *goalDAGScopedNativeCredentialedAskReviewV1) (out goalDAGScopedNativeInitialAskOutcomeV1, err error) {
	out.ReviewOnly = true
	if o == nil || (factory == nil) == (review == nil) || attempt && (factory == nil || review != nil) || credentialed != nil && (attempt || factory != nil || credentialed.original != o || !credentialed.confirmed.Load() || credentialed.fixture == nil || credentialed.fixture.review != review) {
		return out, ErrTaskConflict
	}
	q := &goalDAGScopedNativeInitialAskRequestV1{original: o, out: &out, factory: factory, wireReview: review, checkpoint: checkpoint, attemptMode: attempt, credentialed: credentialed}
	q.self = q
	defer func() {
		if q.session != nil && q.session.wire != nil {
			err = errors.Join(err, q.session.wire.close())
			if err != nil {
				out.AskConfirmed = false
			}
		}
	}()
	r := &goalDAGScopedRuntimeOwnerRequestV1{original: o, initialAsk: q, observe: func(ctx context.Context, h *goalDAGNativeScopedRuntimeOwnerV1) error {
		return s.runNativeScopedInitialAskV1(ctx, h, q)
	}}
	r.self = r
	out.Birth, err = s.claimPrepareAttachBindBirthPublishNativeScopedCohortInlineV1(ctx, o, nil, r)
	if err != nil {
		out.AskConfirmed = false
		out.AttemptConfirmed = false
		out.AttemptHead = journalsqlite.GoalDAGNativeSelectedAskHeadV1{}
	}
	return out, err
}

// Reject an unsupported original selected member or reviewed configuration
// before the existing inline routine spends any native parent claim. No
// provider or mode is selected here; derive from the original saved plan.
func (s Service) preflightNativeScopedInitialAskConfigV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, wire *goalDAGNativeInitialWireReviewV1) error {
	return s.preflightNativeScopedInitialAskMemberConfigV1(ctx, o, wire, 0)
}
func (s Service) preflightNativeScopedInitialAskMemberConfigV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, wire *goalDAGNativeInitialWireReviewV1, index int) error {
	return s.preflightNativeScopedInitialAskMemberModeV1(ctx, o, wire, index, false)
}
func (s Service) preflightNativeScopedInitialAskMemberModeV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, wire *goalDAGNativeInitialWireReviewV1, index int, credentialed bool) error {
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.held.Load() || o.claimUsed.Load() || !o.cohortBirthReviewedV1() || o.intent == nil || o.intent.activation == nil {
		return ErrTaskConflict
	}
	members := o.intent.review.Roster.Members
	if len(members) != 2 || index < 0 || index >= 2 {
		return ErrTaskConflict
	}
	m := members[index]
	if m.PatchLeaf == nil || m.PatchLeaf.Mode != "create" || m.PatchLeaf.InitialPreimage != "absent" {
		return ErrTaskConflict
	}
	a := o.intent.activation
	if wire != nil {
		v, e := task.ReadGoalDAGParentCapacityV1(o.current)
		if e != nil || v.WindowV2 != nil || !goalDAGNativeInitialWireAbsentV1(a.parent.scope.StateDir, a.parent.roots.files[1]) {
			return ErrTaskConflict
		}
		for _, c := range a.children {
			if !goalDAGNativeInitialWireAbsentV1(c.scope.StateDir, c.roots.files[1]) {
				return ErrTaskConflict
			}
		}
	}
	n, ok := goalDAGFindNodeV1(a.review.Graph, task.ID(m.Subject.TaskID))
	if !ok {
		return ErrTaskConflict
	}
	for j, it := range a.items {
		if it.TaskID != n.TaskID {
			continue
		}
		c := a.children[j]
		fp, manifest, e := goalDAGParentScopedWorkerCoordinatesV1(ctx, c, n)
		if e != nil || fp != m.Subject.ConfigFingerprint || manifest != m.Subject.ToolManifestDigest {
			return ErrTaskConflict
		}
		ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(c.scope.StateDir, c.hash), c.hash, workflow.DefinitionID(n.Definition.ID))
		if e != nil || ref.Revision != n.Definition.Revision || !reflect.DeepEqual(ref.Artifact, n.Definition.Artifact) {
			return ErrTaskConflict
		}
		def, e := readWorkflowDefinitionArtifact(c.scope.StateDir, c.hash, ref)
		if e != nil || len(def.Nodes) != 4 {
			return ErrTaskConflict
		}
		cfg, e := workflowConfiguredNode(c.scope.Config, &def, def.Nodes[0])
		if e != nil || cfg.Fingerprint() != fp {
			return ErrTaskConflict
		}
		if wire != nil && !wire.valid(cfg) || (cfg.Provider.APIKeyEnv == goalDAGNativeInitialFixtureRefV1) != credentialed || credentialed && (wire == nil || index != 0) {
			return ErrTaskConflict
		}
		return nativeScopedInitialAskConfigCompatibleV1(cfg)
	}
	return ErrTaskConflict
}
func nativeScopedInitialAskConfigCompatibleV1(cfg config.Config) error {
	if !cfg.Tools.FileEditOnly || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "deny" || cfg.Context.AutoCompact || cfg.Context.AdaptiveProtectedPrefix || cfg.Budget.MaxApprovalWaitSeconds != 0 || cfg.Budget.MaxOutputTokens <= 0 || len(cfg.Verification.Commands) != 0 || cfg.Verification.AutoAfterPatch || (cfg.Context.DecisionCheckpoint != nil && cfg.Context.DecisionCheckpoint.Enabled) {
		return ErrTaskConflict
	}
	card, e := resolveRunProviderCard(cfg)
	if e != nil || !card.StreamingUsage || len(card.StopReasons) == 0 {
		return ErrTaskConflict
	}
	return nil
}

// Only one exact original sorted member has a new Journal phase. The sibling
// stays the original cold pair. No other original attachment facts are changed.
func goalDAGScopedInitialAskJournalCurrentV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, c *goalDAGNativeSelectedChildFactsV1, st *goalDAGScopedNativeAttachedChildFactsV1, index int, x *goalDAGScopedNativeInitialAskSessionV1) error {
	if x == nil {
		return goalDAGScopedBirthJournalCurrentV1(ctx, c, st)
	}
	if x.request == nil {
		return ErrTaskConflict
	}
	if x.request.dual == nil && index != 0 {
		return goalDAGScopedBirthJournalCurrentV1(ctx, c, st)
	}
	if x.request.dual != nil && (x.request.attemptMode || x.attempt != nil) {
		return ErrTaskConflict
	}
	if x.self != x || x.original != p.scopedOwner || x.owner == nil || index < 0 || index >= len(x.owner.members) || x.owner.proof != p || x.child != c || x.state != st || x.member != x.owner.members[index] || st.birth == nil || !st.birth.confirmed {
		return ErrTaskConflict
	}
	if x.attempt != nil {
		if x.request.dual != nil || !x.request.attemptMode || index != 0 {
			return ErrTaskConflict
		}
		if x.attempt.transferred {
			return x.attempt.current(ctx)
		}
	}
	if x.closed {
		if x.active.Load() || x.hot != nil || x.coldPin.File == nil || x.ask.Ask.Seq != 8 || x.ask.ModelRequests != 1 {
			return ErrTaskConflict
		}
		actual, e := journalsqlite.ReadColdGoalDAGNativeSelectedAskV1(ctx, goalDAGWorkerJournalPathV1(c.child), st.birth.pin, x.coldPin, st.birth.fact.Events, st.birth.fact.Route, journalsqlite.GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: x.ask.Ask.EventHash})
		if e != nil || !reflect.DeepEqual(actual, x.ask) {
			return errors.Join(ErrTaskConflict, e)
		}
		return nil
	}
	if x.hot == nil {
		return goalDAGScopedBirthJournalCurrentV1(ctx, c, st)
	}
	if x.requireLease(ctx) != nil {
		return ErrTaskConflict
	}
	if e := x.hot.RequireCurrentV1(ctx); e != nil {
		return e
	}
	events, e := x.hot.Load(ctx, st.birth.fact.Route.WorkerRunID)
	if e != nil || len(events) < 2 || len(events) > 8 || !reflect.DeepEqual(events[:2], st.birth.fact.Events[:]) {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

func (x *goalDAGScopedNativeInitialAskSessionV1) requireLease(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || x == nil || x.self != x || !x.active.Load() || x.original == nil || x.original.held.Load() || !time.Now().Before(x.deadline) || x.child == nil || x.workflowLease == nil || x.childLease == nil {
		return ErrTaskConflict
	}
	// No parent lock and no recursive hot Journal call from this B339 callback.
	return errors.Join(x.workflowLease.Require(ctx), x.childLease.RequireExistingPinned(x.child.lockPath(), x.child.locker), x.child.child.recheck())
}
func (x *goalDAGScopedNativeInitialAskSessionV1) observe(stage string, seq uint64) error {
	if x.request.checkpoint != nil {
		return x.request.checkpoint(stage, seq)
	}
	return nil
}
func (x *goalDAGScopedNativeInitialAskSessionV1) wireCurrent() bool {
	if x.request.wireReview == nil {
		return x.wire == nil
	}
	r := x.owner.source
	v, e := task.ReadGoalDAGParentCapacityV1(r.current)
	if e != nil || v.WindowV2 != nil {
		return false
	}
	a := x.original.intent.activation
	if !goalDAGNativeInitialWireAbsentV1(a.parent.scope.StateDir, a.parent.roots.files[1]) {
		return false
	}
	for _, c := range a.children {
		if c.hash == x.child.child.hash && x.wire != nil {
			if !x.wire.current() {
				return false
			}
			continue
		}
		if !goalDAGNativeInitialWireAbsentV1(c.scope.StateDir, c.roots.files[1]) {
			return false
		}
	}
	return true
}
func (x *goalDAGScopedNativeInitialAskSessionV1) check(ctx context.Context) error {
	if x == nil || x.request == nil {
		return ErrTaskConflict
	}
	if x.request.dual != nil {
		if x.request.attemptMode || x.attempt != nil || x.request.credentialed != nil {
			return ErrTaskConflict
		}
		return x.request.dual.check(ctx, x)
	}
	if x.requireLease(ctx) != nil || x.owner == nil || x.owner.source == nil || !x.wireCurrent() {
		return ErrTaskConflict
	}
	h := x.owner
	r := h.source
	p := h.proof
	if e := x.service.goalDAGScopedParentBirthCurrentCheckedV1(ctx, p, nil, x, r.prior, r.current, &r.birth); e != nil {
		return e
	}
	prior, roster, _, n, e := p.metadata()
	if e != nil || !reflect.DeepEqual(prior, r.prior) {
		return ErrTaskConflict
	}
	if e = x.service.recheckNativeScopedAttachmentChildrenWithInitialAskV1(ctx, p, h.req.states, prior, roster, r.birth.PriorParentHead, n, x); e != nil {
		return e
	}
	if e = x.service.recheckNativeScopedBirthArtifactsV1(ctx, p, h.req); e != nil {
		return e
	}
	if x.request.credentialed != nil && x.checkCredentialedReviewV1(ctx) != nil {
		return ErrTaskConflict
	}
	return x.service.goalDAGScopedParentBirthCurrentCheckedV1(ctx, p, nil, x, r.prior, r.current, &r.birth)
}

// Core candidate checks arm precisely one append on the original hot adapter.
// The same wrapper object is used by the host and Core; there is no raw Journal
// accessor, generic Append, fabricated acknowledgement, or retry.
type goalDAGScopedNativeInitialAskJournalV1 struct {
	mu      sync.Mutex
	hot     *journalsqlite.GoalDAGNativeSelectedHotJournalV1
	session *goalDAGScopedNativeInitialAskSessionV1
	armed   *domain.EventDraft
	seq     uint64
	hash    string
	held    bool
}

func (j *goalDAGScopedNativeInitialAskJournalV1) arm(seq uint64, hash string, d *domain.EventDraft) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.held || j.armed != nil || d == nil {
		return ErrTaskConflict
	}
	j.seq, j.hash, j.armed = seq, hash, d
	return nil
}
func (j *goalDAGScopedNativeInitialAskJournalV1) AppendExactHead(ctx context.Context, seq uint64, hash string, d domain.EventDraft) (domain.Event, error) {
	j.mu.Lock()
	if j.held || j.armed == nil || seq != j.seq || hash != j.hash || !reflect.DeepEqual(*j.armed, d) {
		j.held = true
		j.mu.Unlock()
		return domain.Event{}, ErrTaskConflict
	}
	j.armed = nil
	j.mu.Unlock()
	ev, e := j.hot.AppendExactHead(ctx, seq, hash, d)
	if e == nil {
		e = j.session.observe("after_exact_append", ev.Seq)
	}
	if e != nil {
		j.mu.Lock()
		j.held = true
		j.mu.Unlock()
		if j.session.request.dual != nil {
			j.session.request.dual.fail()
		}
		return domain.Event{}, e
	}
	return ev, nil
}
func (j *goalDAGScopedNativeInitialAskJournalV1) Append(context.Context, uint64, domain.EventDraft) (domain.Event, error) {
	j.mu.Lock()
	j.held = true
	j.mu.Unlock()
	return domain.Event{}, ErrTaskConflict
}
func (j *goalDAGScopedNativeInitialAskJournalV1) Load(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
	j.mu.Lock()
	held := j.held
	j.mu.Unlock()
	if held {
		return nil, ErrTaskConflict
	}
	return j.hot.Load(ctx, id)
}
func (j *goalDAGScopedNativeInitialAskJournalV1) NonTerminalRuns(context.Context, string) ([]domain.RunProjection, error) {
	return nil, ErrTaskConflict
}
func (j *goalDAGScopedNativeInitialAskJournalV1) Check(ctx context.Context) error {
	return j.hot.RequireCurrentV1(ctx)
}

// Same original host object is the only Provider presented to B333; next is
// the explicitly injected synthetic fixture. Nothing here grants a patch.
type goalDAGScopedNativeInitialAskHostV1 struct {
	mu                    sync.Mutex
	self                  *goalDAGScopedNativeInitialAskHostV1
	session               *goalDAGScopedNativeInitialAskSessionV1
	route                 domain.GoalDAGPermissionRouteV1
	admission             domain.GoalDAGPermissionAdmissionV1
	registry              *tools.Registry
	gate                  *policy.Gate
	loop                  *agent.Loop
	next                  ports.Provider
	begun, admitted, sent bool
	expected              *ports.ModelRequest
	attempt               domain.AttemptID
}

func (h *goalDAGScopedNativeInitialAskHostV1) exact(ctx context.Context, f agent.NativeSelectedInitialAskFactsV1) error {
	if h == nil || h.self != h || h.session == nil || h.loop == nil || h.next == nil || f.Journal != h.session.journal || f.Registry != h.registry || f.Gate != h.gate || f.Provider != h || h.loop.Provider != h || h.loop.Journal != h.session.journal || h.loop.Tools != h.registry || h.loop.Gate != h.gate || h.loop.Model != f.Model || h.loop.MaxOutputTokens != f.MaxOutputTokens || !reflect.DeepEqual(f.Route, h.route) || !reflect.DeepEqual(f.Admission, h.admission) {
		return ErrTaskConflict
	}
	if e := h.session.check(ctx); e != nil {
		return e
	}
	got, e := h.session.journal.Load(ctx, h.route.WorkerRunID)
	if e != nil || !reflect.DeepEqual(got, f.Events) || len(got) < 2 || !reflect.DeepEqual(got[:2], h.session.state.birth.fact.Events[:]) || h.session.wire != nil && len(got) >= 5 && !h.session.wire.confirmed() {
		return errors.Join(ErrTaskConflict, e)
	}
	fp, e := h.registry.Fingerprint()
	if e != nil || fp != h.route.ToolManifestDigest || h.loop.ConfigFingerprint != h.route.ConfigFingerprint || len(h.gate.ToolConstraints) != 1 {
		return ErrTaskConflict
	}
	if _, ok := h.gate.ToolConstraints[0].(fileEditOnlyConstraint); !ok {
		return ErrTaskConflict
	}
	return nil
}
func (h *goalDAGScopedNativeInitialAskHostV1) BeginNativeSelectedInitialAskV1(ctx context.Context, f agent.NativeSelectedInitialAskFactsV1) (time.Time, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.begun || f.Phase != agent.NativeSelectedInitialAskBeginV1 || len(f.Events) != 2 || h.exact(ctx, f) != nil {
		return time.Time{}, ErrTaskConflict
	}
	h.begun = true
	return h.session.deadline, nil
}
func (h *goalDAGScopedNativeInitialAskHostV1) CheckNativeSelectedInitialAskV1(ctx context.Context, f agent.NativeSelectedInitialAskFactsV1) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.begun || h.exact(ctx, f) != nil {
		return ErrTaskConflict
	}
	tail := f.Events[len(f.Events)-1]
	switch f.Phase {
	case agent.NativeSelectedInitialAskReadyV1, agent.NativeSelectedInitialAskAfterAppendV1:
		if f.Candidate != nil || f.Request != nil {
			return ErrTaskConflict
		}
	case agent.NativeSelectedInitialAskBeforeAppendV1:
		if f.Candidate == nil || f.Request != nil {
			return ErrTaskConflict
		}
		if h.session.wire != nil && f.Candidate.Type == domain.EventModelResponseFinished && !h.session.wire.confirmed() {
			return ErrTaskConflict
		}
		return h.session.journal.arm(tail.Seq, tail.EventHash, f.Candidate)
	case agent.NativeSelectedInitialAskBeforeSendV1:
		if h.admitted || h.sent || tail.Seq != 4 || tail.Type != domain.EventModelRequestStarted || tail.AttemptID == nil || f.Candidate != nil || f.Request == nil {
			return ErrTaskConflict
		}
		h.expected = f.Request
		h.attempt = *tail.AttemptID
		h.admitted = true
	case agent.NativeSelectedInitialAskCompleteV1:
		if !h.sent || tail.Seq != 8 || tail.Type != domain.EventApprovalRequested || f.Candidate != nil || f.Request != nil {
			return ErrTaskConflict
		}
	default:
		return ErrTaskConflict
	}
	return nil
}
func (h *goalDAGScopedNativeInitialAskHostV1) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	h.mu.Lock()
	a, ok := ports.CurrentModelAttempt(ctx)
	if !h.begun || !h.admitted || h.sent || h.expected == nil || !reflect.DeepEqual(*h.expected, r) || !ok || a.RunID != h.route.WorkerRunID || a.ID != h.attempt || a.RemainingOutput != h.loop.MaxOutputTokens || h.session.check(ctx) != nil {
		h.mu.Unlock()
		return ErrTaskConflict
	}
	rows, e := h.session.journal.Load(ctx, h.route.WorkerRunID)
	if e != nil || len(rows) != 4 || rows[3].AttemptID == nil || *rows[3].AttemptID != h.attempt {
		h.mu.Unlock()
		return ErrTaskConflict
	}
	if h.session.wire != nil {
		p, e := domain.Replay(rows)
		if e != nil || h.session.wire.arm(r, a, rows[3].OccurredAt, h.loop.SystemPrompt, p.Task, h.registry.Specs()) != nil {
			h.mu.Unlock()
			return ErrTaskConflict
		}
	}
	h.sent = true
	h.mu.Unlock()
	// The original child locks stay held, but no host/parent mutex spans the
	// synthetic transport. No second send even after unknown or malformed result.
	e = h.next.Stream(ctx, r, emit)
	if e != nil && h.session.request.dual != nil {
		h.session.request.dual.fail()
	}
	if e == nil && h.session.wire != nil && !h.session.wire.confirmed() {
		return ErrTaskConflict
	}
	return e
}

func (s Service) runNativeScopedInitialAskV1(ctx context.Context, h *goalDAGNativeScopedRuntimeOwnerV1, q *goalDAGScopedNativeInitialAskRequestV1) (retErr error) {
	return s.runNativeScopedInitialAskMemberV1(ctx, h, q, 0)
}
func (s Service) runNativeScopedInitialAskMemberV1(ctx context.Context, h *goalDAGNativeScopedRuntimeOwnerV1, q *goalDAGScopedNativeInitialAskRequestV1, index int) (retErr error) {
	if h == nil || q == nil || q.self != q || q.original != h.original || h.source == nil || (q.dual == nil && (h.source.initialAsk != q || index != 0)) || (q.dual != nil && !q.dual.member(h, q, index)) || q.session != nil || len(h.members) != 2 || q.out == nil || (q.factory == nil) == (q.wireReview == nil) || q.attemptMode && (q.dual != nil || index != 0 || q.factory == nil || q.wireReview != nil) || q.credentialed != nil && (q.dual != nil || q.attemptMode || index != 0 || q.factory != nil || q.credentialed.fixture == nil || q.credentialed.fixture.review != q.wireReview) {
		return ErrTaskConflict
	}
	m := h.members[index]
	c, st := h.proof.child(index), &h.req.states[index]
	if c.member.PatchLeaf == nil || c.member.PatchLeaf.Mode != "create" || c.member.PatchLeaf.InitialPreimage != "absent" || st.birth == nil || !st.birth.confirmed {
		return ErrTaskConflict
	}
	if q.dual == nil {
		if e := h.inspectMemberV1(ctx, s, m); e != nil {
			return e
		}
	}
	deadline, e := h.original.cohortDeadlineV1()
	if e != nil {
		return e
	}
	x := &goalDAGScopedNativeInitialAskSessionV1{service: s, request: q, original: h.original, owner: h, member: m, child: c, state: st, deadline: deadline}
	x.self = x
	q.session = x
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	wf, e := reacquireGoalDAGNativeSelectedWorkflowLockV1(ac, c.child, st.created.WorkflowID, st.dirs, st.workflowLockDir, st.workflowLockFile)
	if e != nil {
		return e
	}
	x.workflowLease = wf
	defer func() {
		e := wf.Release()
		retErr = errors.Join(retErr, e)
		if e != nil && q.dual != nil {
			q.dual.fail()
		}
	}()
	lease, e := lock.AcquireExistingPinned(c.lockPath(), c.locker)
	if e != nil {
		return e
	}
	x.childLease = lease
	defer func() {
		x.active.Store(false)
		e := lease.Release()
		retErr = errors.Join(retErr, e)
		if e != nil && q.dual != nil {
			q.dual.fail()
		}
	}()
	x.active.Store(true)
	if e = x.check(ac); e != nil {
		return e
	}
	// Original selected frozen config; do not adjust a reviewed profile.
	def, fp, e := goalDAGPreparedDefinitionV1(c.prepared, st.definitionJSON, c.child.scope.Config)
	if e != nil || fp != st.birth.fact.Route.ConfigFingerprint {
		return ErrTaskConflict
	}
	cfg, e := workflowConfiguredNode(c.child.scope.Config, &def, def.Nodes[0])
	if e != nil || cfg.Fingerprint() != fp || nativeScopedInitialAskConfigCompatibleV1(cfg) != nil {
		return ErrTaskConflict
	}
	work, hash, e := workspaceFor(c.child.scope.Workspace, cfg)
	if e != nil || hash != c.child.hash {
		return ErrTaskConflict
	}
	registry, e := tools.NewRegistry(presetTools(work, tools.ExecCommand{}, cfg.Preset, cfg.Tools)...)
	if e != nil {
		return e
	}
	manifest, e := registry.Fingerprint()
	if e != nil || manifest != st.birth.fact.Route.ToolManifestDigest || !reflect.DeepEqual(registry.Names(), fileEditOnlyToolNames()) {
		return ErrTaskConflict
	}
	gate, e := policy.New(cfg.Policy.Write, cfg.Policy.Exec, cfg.Policy.ProtectedPaths, &tools.ApplyPatch{Workspace: work})
	if e != nil {
		return e
	}
	gate.ToolConstraints = []policy.ToolConstraint{fileEditOnlyConstraint{}}
	card, e := resolveRunProviderCard(cfg)
	if e != nil || !card.StreamingUsage || len(card.StopReasons) == 0 {
		return ErrTaskConflict
	}
	if e = x.check(ac); e != nil {
		return e
	}
	hot, e := journalsqlite.OpenGoalDAGNativeSelectedHotJournalV1(ac, goalDAGWorkerJournalPathV1(c.child), st.birth.pin, st.birth.fact.Events, st.birth.fact.Route, x.requireLease)
	if e != nil {
		return e
	}
	x.hot = hot
	defer func() {
		if q.dual != nil {
			if retErr != nil {
				q.dual.fail()
			}
			q.dual.mu.Lock()
			defer q.dual.mu.Unlock()
		}
		if x.hot != nil {
			_, ce := x.hot.CloseAndObserveV1(ac)
			x.hot = nil
			retErr = errors.Join(retErr, ce)
		}
	}()
	q.out.RunID = st.birth.fact.Route.WorkerRunID
	if e = x.check(ac); e != nil {
		return e
	}
	var next ports.Provider
	if q.credentialed != nil {
		if q.dual != nil || q.attemptMode || q.factory != nil || index != 0 || q.credentialed.original != h.original || !q.credentialed.confirmed.Load() {
			return ErrTaskConflict
		}
		x.wire, e = newGoalDAGNativeInitialLoopbackWireV1(ac, q.wireReview, q.credentialed.fixture, cfg, c.child.scope.StateDir, c.child.roots.files[1], x.check)
		if e != nil {
			return e
		}
		r := q.credentialed.review
		x.wire.credentialedReview = &r
		x.wire.credentialedAfterIntent = func(ctx context.Context) error {
			if x.observe("after_native_intent", 4) != nil || x.check(ctx) != nil {
				return ErrTaskConflict
			}
			// Final current admission read under its existing short mutation
			// lease; no parent/global lease across the actual Stream.
			return x.checkCredentialedReviewV1(ctx)
		}
		next, e = newGoalDAGNativeInitialCredentialedFixtureProviderV1(cfg, x.wire)
	} else if q.wireReview != nil {
		x.wire, e = newGoalDAGNativeInitialWireV1(ac, q.wireReview, cfg, c.child.scope.StateDir, c.child.roots.files[1], x.check)
		if e != nil {
			return e
		}
		if q.dual != nil {
			if q.attemptMode || x.wire.credentialFixture != nil {
				return ErrTaskConflict
			}
			x.wire.dualSession = x
		}
		next, e = (Service{}).providerWithReviewedRequestPolicy(cfg, c.child.scope.Workspace, refuseBuilderRedirect, true, true, nil, x.wire, "")
	} else {
		next, e = q.factory(cfg)
	}
	if e != nil || next == nil {
		return ErrTaskConflict
	}
	p, e := domain.Replay(st.birth.fact.Events[:])
	if e != nil {
		return e
	}
	r, a, ok := p.GoalDAGPermissionFactsV1()
	if !ok || !reflect.DeepEqual(r, st.birth.fact.Route) {
		return ErrTaskConflict
	}
	journal := &goalDAGScopedNativeInitialAskJournalV1{hot: hot, session: x}
	x.journal = journal
	host := &goalDAGScopedNativeInitialAskHostV1{session: x, route: r, admission: a, registry: registry, gate: gate, next: next}
	host.self = host
	loop := configuredLoop(journal, host, registry, gate, nil, nil, cfg, nil, work, nil)
	loop.RequireProviderUsage = card.StreamingUsage
	loop.AllowedProviderStopReasons = append([]string(nil), card.StopReasons...)
	allowance := r.NativeSelectedScope.MaxModelRequests
	loop.WorkflowModelRequestAllowance = &allowance
	host.loop = &loop
	if q.dual != nil {
		if e = q.dual.ready(ac, x); e != nil {
			return e
		}
	}
	_, runErr := loop.RunNativeSelectedInitialAskV1(ac, agent.RunInput{RunID: r.WorkerRunID, Task: p.Task, WorkspaceHash: r.WorkspaceHash, SessionID: r.SessionID}, host)
	var waiting *ports.WaitingApprovalError
	if !errors.As(runErr, &waiting) || waiting.RunID != r.WorkerRunID || !host.sent {
		return errors.Join(ErrTaskConflict, runErr)
	}
	events, e := journal.Load(ac, r.WorkerRunID)
	if e != nil || len(events) != 8 || events[7].Type != domain.EventApprovalRequested || events[7].OperationID == nil || *events[7].OperationID != waiting.OperationID {
		return ErrTaskConflict
	}
	if q.attemptMode {
		if q.dual != nil || index != 0 {
			return ErrTaskConflict
		}
		return x.recordOriginalNativeScopedAttemptV1(ac, host, agent.RunInput{RunID: r.WorkerRunID, Task: p.Task, WorkspaceHash: r.WorkspaceHash, SessionID: r.SessionID}, events)
	}
	if q.dual != nil {
		q.dual.mu.Lock()
		defer func() {
			if retErr != nil {
				q.dual.failLocked()
			}
			q.dual.mu.Unlock()
		}()
	}
	pin, e := hot.CloseAndObserveV1(ac)
	x.hot = nil
	if e != nil {
		return e
	}
	ask, e := journalsqlite.ReadColdGoalDAGNativeSelectedAskV1(ac, goalDAGWorkerJournalPathV1(c.child), st.birth.pin, pin, st.birth.fact.Events, r, journalsqlite.GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: events[7].EventHash})
	if e != nil || !reflect.DeepEqual(ask.Events, events) || ask.ModelRequests != 1 || ask.Projection.PendingApproval == nil || ask.Projection.PendingApproval.OperationID != waiting.OperationID {
		return ErrTaskConflict
	}
	if x.requireLease(ac) != nil {
		return ErrTaskConflict
	}
	x.coldPin, x.ask, x.closed = pin, ask, true
	if q.dual != nil {
		x.active.Store(false)
		q.dual.phase[index] = dualAskClosedV1
	}
	q.out.AskHead = journalsqlite.GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: ask.Ask.EventHash}
	return nil
}

// Parent-only post-close proof is the final local owner barrier. It does not
// reclassify the selected Ask as a birth pair or admit a new operation.
func (s Service) recheckNativeScopedInitialAskFinishedV1(ctx context.Context, h *goalDAGNativeScopedRuntimeOwnerV1, q *goalDAGScopedNativeInitialAskRequestV1) (retErr error) {
	if q == nil || q.self != q || q.dual != nil || q.session == nil || q.session.owner != h || !q.session.closed || q.session.active.Load() || q.session.hot != nil || q.out == nil {
		return ErrTaskConflict
	}
	x := q.session
	if !x.wireCurrent() || x.wire != nil && !x.wire.confirmed() {
		return ErrTaskConflict
	}
	o := h.original
	r := h.source
	p := h.proof
	a := o.intent.activation
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			q.out.AskConfirmed = false
			q.out.AttemptConfirmed = false
			q.out.AttemptHead = journalsqlite.GoalDAGNativeSelectedAskHeadV1{}
			retErr = errors.Join(retErr, e)
		}
	}()
	if e = s.goalDAGScopedParentBirthCurrentV1(ctx, p, lease, r.prior, r.current, &r.birth); e != nil {
		return e
	}
	prior, roster, _, n, e := p.metadata()
	if e != nil || !reflect.DeepEqual(prior, r.prior) {
		return ErrTaskConflict
	}
	if e = s.recheckNativeScopedAttachmentChildrenWithInitialAskV1(ctx, p, h.req.states, prior, roster, r.birth.PriorParentHead, n, x); e != nil {
		return e
	}
	if e = s.recheckNativeScopedBirthArtifactsV1(ctx, p, h.req); e != nil {
		return e
	}
	if e = s.goalDAGScopedParentBirthCurrentV1(ctx, p, lease, r.prior, r.current, &r.birth); e != nil {
		return e
	}
	if !x.wireCurrent() || x.wire != nil && !x.wire.confirmed() {
		return ErrTaskConflict
	}
	if q.attemptMode {
		if x.attempt == nil || x.attempt.current(ctx) != nil || !x.attempt.closed || len(x.attempt.cold.Events) != 9 {
			return ErrTaskConflict
		}
		q.out.AttemptHead = journalsqlite.GoalDAGNativeSelectedAskHeadV1{Sequence: 9, EventHash: x.attempt.cold.Attempt.EventHash}
		q.out.AttemptConfirmed = true
		return nil
	}
	if x.attempt != nil {
		return ErrTaskConflict
	}
	q.out.AskConfirmed = true
	return nil
}
