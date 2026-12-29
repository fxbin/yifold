//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// Explicit synthetic-only same original live invocation. Not a new public
// route, cold owner, permission use, grant, or physical file executor.
func (s Service) observeOriginalNativeScopedAttemptV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, factory goalDAGScopedNativeInitialAskFactoryV1, checkpoint goalDAGScopedNativeInitialAskCheckpointV1) (goalDAGScopedNativeInitialAskOutcomeV1, error) {
	return s.observeOriginalNativeScopedAskPhaseV1(ctx, o, factory, nil, checkpoint, true)
}

type goalDAGScopedNativeAttemptPhaseV1 struct {
	self                                         *goalDAGScopedNativeAttemptPhaseV1
	session                                      *goalDAGScopedNativeInitialAskSessionV1
	host                                         *goalDAGScopedNativeInitialAskHostV1
	prefix                                       []domain.Event
	proposal                                     agent.ScopedPatchProposalV1
	candidate                                    agent.ScopedApprovalCandidateV1
	expected                                     domain.Event
	prepareUsed, appendUsed, transferred, closed bool
	target                                       *tools.ScopedPatchTargetV1
	hot                                          *journalsqlite.GoalDAGNativeSelectedPostAskJournalV1
	cold                                         journalsqlite.GoalDAGNativeSelectedPostAskObservationV1
}

func (a *goalDAGScopedNativeAttemptPhaseV1) valid() bool {
	return a != nil && a.self == a && a.session != nil && a.session.self == a.session && a.session.attempt == a && a.session.request != nil && a.session.request.self == a.session.request && a.session.request.session == a.session && a.session.request.attemptMode && a.session.request.dual == nil && a.session.member != nil && a.session.member.index == 0 && a.session.request.factory != nil && a.session.request.wireReview == nil && a.session.wire == nil && a.host != nil && a.host.self == a.host && a.host.session == a.session && len(a.prefix) == 8
}
func (a *goalDAGScopedNativeAttemptPhaseV1) current(ctx context.Context) error {
	if !a.valid() || !a.transferred || !a.appendUsed || a.expected.Seq != 9 || a.session.hot != nil {
		return ErrTaskConflict
	}
	x := a.session
	want := append(append([]domain.Event(nil), a.prefix...), a.expected)
	if a.closed {
		if a.hot != nil || a.target != nil || len(a.cold.Events) != 9 || !reflect.DeepEqual(a.cold.Events, want) || !reflect.DeepEqual(a.cold.Attempt, a.expected) || a.cold.Pin.File == nil {
			return ErrTaskConflict
		}
		if x.active.Load() && x.requireLease(ctx) != nil {
			return ErrTaskConflict
		}
		if !x.active.Load() && !x.closed {
			return ErrTaskConflict
		}
		actual, e := journalsqlite.ReadColdGoalDAGNativeSelectedAttemptV1(ctx, goalDAGWorkerJournalPathV1(x.child.child), x.state.birth.pin, a.cold.Pin, x.state.birth.fact.Events, x.state.birth.fact.Route, want)
		if e != nil || !reflect.DeepEqual(actual, a.cold) {
			return errors.Join(ErrTaskConflict, e)
		}
		return nil
	}
	if a.hot == nil || a.target == nil || x.requireLease(ctx) != nil || !a.target.Current() {
		return ErrTaskConflict
	}
	actual, e := a.hot.LoadExactAttemptV1(ctx)
	if e != nil || !reflect.DeepEqual(actual, want) || !a.target.Current() {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}
func (a *goalDAGScopedNativeAttemptPhaseV1) cleanup(ctx context.Context) error {
	var e error
	if a.hot != nil {
		_, e = a.hot.CloseAndObserveAttemptV1(ctx)
		a.hot = nil
	}
	if a.target != nil {
		e = errors.Join(e, a.target.Close())
		a.target = nil
	}
	return e
}
func (x *goalDAGScopedNativeInitialAskSessionV1) recordOriginalNativeScopedAttemptV1(ctx context.Context, h *goalDAGScopedNativeInitialAskHostV1, input agent.RunInput, events []domain.Event) (retErr error) {
	if x == nil || x.attempt != nil || x.request == nil || !x.request.attemptMode || x.request.dual != nil || x.member == nil || x.member.index != 0 || x.request.wireReview != nil || x.wire != nil || x.hot == nil || h == nil || h.session != x || h.loop == nil || len(events) != 8 || x.check(ctx) != nil {
		return ErrTaskConflict
	}
	a := &goalDAGScopedNativeAttemptPhaseV1{session: x, host: h, prefix: events}
	a.self = a
	x.attempt = a
	defer func() { retErr = errors.Join(retErr, a.cleanup(ctx)) }()
	obs, e := h.loop.RecordNativeSelectedScopedAttemptV1(ctx, input, h, x.deadline)
	if e != nil || !a.transferred || !reflect.DeepEqual(obs.Attempt, a.expected) || a.current(ctx) != nil || x.check(ctx) != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	want := append(append([]domain.Event(nil), a.prefix...), a.expected)
	if !reflect.DeepEqual(obs.Events, want) || a.target == nil || !a.target.Current() {
		return ErrTaskConflict
	}
	closed, e := a.hot.CloseAndObserveAttemptV1(ctx)
	a.hot = nil
	if e != nil || !reflect.DeepEqual(closed.Events, want) || !reflect.DeepEqual(closed.Attempt, a.expected) || !a.target.Current() {
		return errors.Join(ErrTaskConflict, e)
	}
	e = a.target.Close()
	a.target = nil
	if e != nil {
		return e
	}
	a.cold, a.closed = closed, true
	if a.current(ctx) != nil || x.check(ctx) != nil || x.requireLease(ctx) != nil {
		return ErrTaskConflict
	}
	x.coldPin, x.closed = closed.Pin, true
	x.request.out.AskHead = journalsqlite.GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: a.prefix[7].EventHash}
	return nil
}

func cloneNativeScopedAttemptCandidateV1(c agent.ScopedApprovalCandidateV1) (agent.ScopedApprovalCandidateV1, error) {
	raw, e := contract.EncodeScopedPermissionGrantV1(c.Grant)
	if e != nil {
		return agent.ScopedApprovalCandidateV1{}, e
	}
	c.Grant, e = contract.DecodeScopedPermissionGrantV1(raw)
	return c, e
}
func (a *goalDAGScopedNativeAttemptPhaseV1) exactFacts(f agent.NativeSelectedScopedAttemptFactsV1) bool {
	if !a.valid() {
		return false
	}
	h, x := a.host, a.session
	o := f.Original
	if !h.begun || !h.sent || h.loop == nil || h.registry == nil || h.gate == nil || o.Phase != agent.NativeSelectedInitialAskCompleteV1 || o.Journal != x.journal || o.Registry != h.registry || o.Gate != h.gate || o.Provider != h || h.loop.Provider != h || h.loop.Journal != x.journal || h.loop.Tools != h.registry || h.loop.Gate != h.gate || h.loop.Model != o.Model || h.loop.MaxOutputTokens != o.MaxOutputTokens || !reflect.DeepEqual(o.Route, h.route) || !reflect.DeepEqual(o.Admission, h.admission) || !reflect.DeepEqual(o.Events, a.prefix) || o.Candidate != nil || o.Request != nil {
		return false
	}
	fp, e := h.registry.Fingerprint()
	return e == nil && fp == h.route.ToolManifestDigest && h.loop.ConfigFingerprint == h.route.ConfigFingerprint && len(h.gate.ToolRules) == 0 && len(h.gate.ToolConstraints) == 1
}

func (h *goalDAGScopedNativeInitialAskHostV1) PrepareNativeSelectedScopedAttemptV1(ctx context.Context, f agent.NativeSelectedScopedAttemptFactsV1) (agent.ScopedApprovalCandidateV1, time.Time, error) {
	var zero agent.ScopedApprovalCandidateV1
	if h == nil || h.self != h || h.session == nil {
		return zero, time.Time{}, ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	a := h.session.attempt
	if a == nil || !a.valid() || a.prepareUsed {
		return zero, time.Time{}, ErrTaskConflict
	}
	a.prepareUsed = true
	if !a.exactFacts(f) || f.Candidate != nil || f.Draft != nil || f.Expected != nil {
		return zero, time.Time{}, ErrTaskConflict
	}
	x := a.session
	if h.exact(ctx, f.Original) != nil {
		return zero, time.Time{}, ErrTaskConflict
	}
	if _, ok := h.gate.ToolConstraints[0].(fileEditOnlyConstraint); !ok {
		return zero, time.Time{}, ErrTaskConflict
	}
	p := f.Proposal
	projection, e := domain.Replay(a.prefix)
	if e != nil || projection.PendingApproval == nil || projection.PendingApproval.OperationID != p.OperationID || projection.PendingApproval.Fingerprint != p.Fingerprint || projection.CurrentTurn == nil || *projection.CurrentTurn != p.TurnID || !scopedPatchProposalMatchB189(a.prefix, p) {
		return zero, time.Time{}, ErrTaskConflict
	}
	r := h.route
	if r.NativeSelectedScope == nil || p.RunID != r.WorkerRunID || p.WorkspaceHash != r.WorkspaceHash || p.SessionID != r.SessionID || p.ConfigFingerprint != r.ConfigFingerprint || p.ToolManifestDigest != r.ToolManifestDigest || p.Path != r.NativeSelectedScope.LiteralPath || p.Mode != "create" || p.Before != "absent" || p.BeforeBytes != 0 {
		return zero, time.Time{}, ErrTaskConflict
	}
	o := x.original
	v, e := task.ReadGoalDAGParentCapacityV1(x.owner.source.current)
	if e != nil || v.NativeScope == nil || v.NativeScope.Birth == nil || v.NativeScope.Grant == nil || v.NativeScope.Snapshot == nil || v.NativeScope.Pending != nil || v.WindowV2 != nil || v.SharedOutput != nil || !v.NativeScope.Selection.ScopedPermission || !v.NativeScope.Selection.CohortBirthRequired || v.NativeScope.Selection.SharedOutput || v.NativeScope.Snapshot.Head != o.head || v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || !reflect.DeepEqual(*v.NativeScope.Grant, o.grant) {
		return zero, time.Time{}, ErrTaskConflict
	}
	g := o.grant
	subj := x.child.member.Subject
	if subj.RunID != string(p.RunID) || subj.Role != "worker" || subj.WorkspaceHash != p.WorkspaceHash || subj.TaskID != r.TaskID || subj.TaskRevision != r.TaskRevision || subj.SessionID != p.SessionID || subj.ConfigFingerprint != p.ConfigFingerprint || subj.ToolManifestDigest != p.ToolManifestDigest || !g.Review.ContainsSubject(subj) || x.child.member.PatchLeaf == nil || x.child.member.PatchLeaf.Path != p.Path || x.child.member.PatchLeaf.Mode != "create" || x.child.member.PatchLeaf.InitialPreimage != "absent" {
		return zero, time.Time{}, ErrTaskConflict
	}
	d, e := h.gate.Decide("apply_patch", p.Arguments)
	if e != nil || d.Effect != policy.Ask || d.RuleID != "workspace_write" || d.Fingerprint != p.Fingerprint || d.ExecutionBinding != "" {
		return zero, time.Time{}, ErrTaskConflict
	}
	// The actual Gate retains its only checked file-edit constraint. The
	// pure preview's known no-op-on-this-tool copy cannot grant authority.
	previewGate := *h.gate
	previewGate.ToolConstraints = nil
	rv := g.Review
	preview, e := previewGate.PreviewScopedPermissionV1(policy.ScopedPermissionPreviewInputV1{Mode: rv.Mode, Review: &rv, Subject: subj, ScopeKind: rv.ScopeKind, ScopeID: rv.ScopeID, ScopeRevision: rv.ScopeRevision, ScopeAnchorDigest: rv.ScopeAnchorDigest, ObservedAt: time.Now().UTC(), Usage: v.NativeScope.Snapshot.Usage, ToolName: "apply_patch", Arguments: p.Arguments})
	if e != nil || !preview.Eligible || preview.BaseEffect != contract.AuthorizationAsk || preview.OperationFingerprint != p.Fingerprint || preview.ReviewDigest != g.ReviewDigest {
		return zero, time.Time{}, ErrTaskConflict
	}
	patch, ok := h.gate.Patch.(*tools.ApplyPatch)
	if !ok || patch.Workspace.Root != x.child.child.scope.Workspace || x.check(ctx) != nil {
		return zero, time.Time{}, ErrTaskConflict
	}
	target, e := tools.PrepareScopedPatchV1(ctx, patch.Workspace, x.child.child.roots.files[0], x.childLease, x.child.lockPath(), x.child.locker, p.Arguments, g.Review.Budget.MaxSinglePatchBytes)
	if e != nil || target == nil {
		return zero, time.Time{}, errors.Join(ErrTaskConflict, e)
	}
	a.target = target
	m := target.Metadata()
	if m.Path != p.Path || m.Mode != p.Mode || m.BeforeHash != p.Before || m.AfterHash != p.After || m.ArgumentsDigest != scopedPatchArgHashB189(p.Arguments) || m.PatchBytes != preview.PatchBytes || m.PatchBytes > x.child.member.PatchLeaf.MaxFootprintBytes || !target.Current() || x.check(ctx) != nil {
		return zero, time.Time{}, ErrTaskConflict
	}
	c := agent.ScopedApprovalCandidateV1{Grant: g, Subject: subj, Deadline: x.deadline, PatchBytes: m.PatchBytes, ExecutionBindingDigest: m.BindingDigest}
	a.candidate, e = cloneNativeScopedAttemptCandidateV1(c)
	if e != nil {
		return zero, time.Time{}, e
	}
	p.Arguments = append(json.RawMessage(nil), p.Arguments...)
	a.proposal = p
	if e = x.observe("attempt_prepared", 8); e != nil {
		return zero, time.Time{}, e
	}
	if !target.Current() || x.check(ctx) != nil {
		return zero, time.Time{}, ErrTaskConflict
	}
	result, e := cloneNativeScopedAttemptCandidateV1(a.candidate)
	return result, x.deadline, e
}

// While the original selected hot connector is transferred but before
// its only exact CAS, independently recheck all non-Journal original facts
// and the *other* original cold pair. Never read the tombstoned old handle;
// the finite B354 append transaction itself checks the exact selected Ask8.
func (a *goalDAGScopedNativeAttemptPhaseV1) beforeTransferredAppend(ctx context.Context) error {
	if !a.valid() || !a.transferred || a.hot == nil || a.target == nil || a.closed || a.expected.Seq != 9 {
		return ErrTaskConflict
	}
	x := a.session
	if x.owner == nil || x.owner.source == nil || x.owner.proof == nil || x.owner.req == nil || len(x.owner.req.states) != 2 || x.requireLease(ctx) != nil || !a.target.Current() {
		return ErrTaskConflict
	}
	owner := x.owner
	original := owner.source
	parent := func() error {
		return x.service.goalDAGScopedParentBirthCurrentCheckedV1(ctx, owner.proof, nil, x, original.prior, original.current, &original.birth)
	}
	if parent() != nil {
		return ErrTaskConflict
	}
	for j := 0; j < 2; j++ {
		child, st := owner.proof.child(j), &owner.req.states[j]
		if child == nil || st.attached.ID == "" || child.child.recheck() != nil || !goalDAGSelectedLockCurrentV1(child.lockPath(), child.locker) || child.leafExact(ctx, x.original.intent) != nil || goalDAGNativeScopedCreatedExactV1(ctx, child, st) != nil {
			return ErrTaskConflict
		}
		row, assign, e := tasksqlite.ReadColdTask(ctx, child.child.scope.databasePath(child.child.hash), child.original.ID)
		if e != nil || len(assign) != 0 || !reflect.DeepEqual(row, st.attached) || child.child.recheck() != nil {
			return errors.Join(ErrTaskConflict, e)
		}
		if j == 0 {
			if child != x.child || st != x.state {
				return ErrTaskConflict
			}
		} else if goalDAGScopedBirthJournalCurrentV1(ctx, child, st) != nil {
			return ErrTaskConflict
		}
	}
	if x.service.recheckNativeScopedBirthArtifactsV1(ctx, owner.proof, owner.req) != nil || parent() != nil || x.requireLease(ctx) != nil || !a.target.Current() {
		return ErrTaskConflict
	}
	return nil
}

func (h *goalDAGScopedNativeInitialAskHostV1) AppendNativeSelectedScopedAttemptV1(ctx context.Context, f agent.NativeSelectedScopedAttemptFactsV1) (domain.Event, error) {
	if h == nil || h.self != h || h.session == nil {
		return domain.Event{}, ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	a := h.session.attempt
	if a == nil || !a.valid() || !a.prepareUsed || a.appendUsed {
		return domain.Event{}, ErrTaskConflict
	}
	// Burn even on invalid proposal/draft, before transfer or any append.
	a.appendUsed = true
	if !a.exactFacts(f) || f.Candidate == nil || f.Draft == nil || f.Expected == nil || !reflect.DeepEqual(f.Proposal, a.proposal) || !reflect.DeepEqual(*f.Candidate, a.candidate) || a.target == nil {
		return domain.Event{}, ErrTaskConflict
	}
	x := a.session
	if h.exact(ctx, f.Original) != nil || !a.target.Current() {
		return domain.Event{}, ErrTaskConflict
	}
	d := *f.Draft
	var body domain.ScopedApprovalAttemptedPayloadV1
	if json.Unmarshal(d.Payload, &body) != nil || body.Validate() != nil || body.ExecutionBindingDigest != a.candidate.ExecutionBindingDigest || body.ArgumentsDigest != scopedPatchArgHashB189(a.proposal.Arguments) || body.PatchBytes != a.candidate.PatchBytes {
		return domain.Event{}, ErrTaskConflict
	}
	want, e := domain.NewEvent(d, 9, a.prefix[7].EventHash)
	if e != nil || !reflect.DeepEqual(want, *f.Expected) {
		return domain.Event{}, ErrTaskConflict
	}
	a.expected = want
	head := journalsqlite.GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: a.prefix[7].EventHash}
	if x.hot == nil || x.check(ctx) != nil || !a.target.Current() {
		return domain.Event{}, ErrTaskConflict
	}
	moved, e := journalsqlite.TransferGoalDAGNativeSelectedPostAskJournalV1(ctx, x.hot, head, d)
	if e != nil || moved == nil {
		return domain.Event{}, errors.Join(ErrTaskConflict, e)
	}
	// Both original references are now tombstoned; only the finite holder
	// owns the exact original connector. Old wrapper remains same object.
	x.hot = nil
	x.journal.mu.Lock()
	x.journal.held = true
	x.journal.mu.Unlock()
	a.hot, a.transferred = moved, true
	if e = x.observe("attempt_transferred", 8); e != nil {
		return domain.Event{}, e
	}
	// In transferred-but-not-yet-appended phase the old Journal must never
	// be read and the new holder does not expose a generic Ask load.
	// Repeat independent exact parent/ledger and selected leaf/FD proof.
	if e = a.beforeTransferredAppend(ctx); e != nil {
		return domain.Event{}, e
	}
	got, e := moved.AppendScopedAttemptExactHeadV1(ctx, head, d)
	if e != nil || !reflect.DeepEqual(got, want) {
		return domain.Event{}, errors.Join(ErrTaskConflict, e)
	}
	if e = x.observe("after_attempt_append", 9); e != nil {
		return domain.Event{}, e
	}
	if a.current(ctx) != nil || x.check(ctx) != nil {
		return domain.Event{}, ErrTaskConflict
	}
	return got, nil
}

func (h *goalDAGScopedNativeInitialAskHostV1) ObserveNativeSelectedScopedAttemptV1(ctx context.Context, f agent.NativeSelectedScopedAttemptFactsV1) ([]domain.Event, error) {
	if h == nil || h.self != h || h.session == nil {
		return nil, ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	a := h.session.attempt
	if a == nil || !a.exactFacts(f) || !a.transferred || a.hot == nil || f.Candidate == nil || f.Draft == nil || f.Expected == nil || !reflect.DeepEqual(f.Proposal, a.proposal) || !reflect.DeepEqual(*f.Candidate, a.candidate) || !reflect.DeepEqual(*f.Expected, a.expected) || a.current(ctx) != nil || a.session.check(ctx) != nil {
		return nil, ErrTaskConflict
	}
	d, e := domain.NewEvent(*f.Draft, 9, a.prefix[7].EventHash)
	if e != nil || !reflect.DeepEqual(d, a.expected) {
		return nil, ErrTaskConflict
	}
	return a.hot.LoadExactAttemptV1(ctx)
}
