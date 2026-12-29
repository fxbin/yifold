//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// P0 reviewed value carries both original Worker and Reviewer coordinates
// from the exact same roster. No new Run/creation/session ID is allocated here.
type goalDAGParentRosterOutputLimitV1 struct {
	NativeCoordinateDigest             string
	MinRequestOutput, MaxRequestOutput uint64
}
type goalDAGParentRosterBudgetReviewV1 struct {
	Roster task.GoalDAGParentNativeRosterV1
	Budget goalDAGParentBudgetReviewV1
}
type goalDAGParentRosterBudgetAuthenticateV1 func(context.Context, goalDAGParentRosterBudgetReviewV1) error

type goalDAGParentRosterBudgetIntentV1 struct {
	self    *goalDAGParentRosterBudgetIntentV1
	used    atomic.Bool
	genesis goalDAGParentActivationResultV1
	budget  *goalDAGParentBudgetIntentV1
	roster  task.GoalDAGParentNativeRosterV1
}
type goalDAGParentRosterBudgetOwnerV1 struct {
	self   *goalDAGParentRosterBudgetOwnerV1
	intent *goalDAGParentRosterBudgetIntentV1
	budget *goalDAGParentBudgetOwnerV1
}

func cloneGoalDAGParentNativeRosterV1(parent task.GoalDAGParentCapacityMandateV1, r task.GoalDAGParentNativeRosterV1) (task.GoalDAGParentNativeRosterV1, error) {
	q, e := task.NewGoalDAGParentNativeRosterV1(parent, r.Members)
	if e != nil || !reflect.DeepEqual(r, q) {
		return task.GoalDAGParentNativeRosterV1{}, ErrTaskConflict
	}
	return q, nil
}

func goalDAGParentRosterSharedReviewV1(parent task.GoalDAGParentCapacityMandateV1, roster task.GoalDAGParentNativeRosterV1, total, reserve uint64, downsize bool, limits []goalDAGParentRosterOutputLimitV1) (contract.SharedModelOutputBudgetReviewV1, []task.GoalDAGParentSharedOutputMemberV1, error) {
	var zero contract.SharedModelOutputBudgetReviewV1
	if roster.Validate(parent) != nil || len(roster.Members) != 2*len(parent.Graph.Nodes) || len(limits) != len(roster.Members) {
		return zero, nil, ErrTaskConflict
	}
	byCoord := map[string]goalDAGParentRosterOutputLimitV1{}
	for _, l := range limits {
		if !contract.ValidEvidenceDigest(l.NativeCoordinateDigest) || l.MinRequestOutput == 0 || l.MaxRequestOutput < l.MinRequestOutput || byCoord[l.NativeCoordinateDigest].NativeCoordinateDigest != "" {
			return zero, nil, ErrTaskConflict
		}
		byCoord[l.NativeCoordinateDigest] = l
	}
	review := contract.SharedModelOutputBudgetReviewV1{Version: contract.SharedModelOutputBudgetVersionV1, OwnerScopeDigest: parent.Graph.ParentScopeDigest, ReviewedPlanDigest: parent.GraphDigest, GrantDigest: parent.MandateDigest, TotalOutput: total, ReviewerReserve: reserve, AllowDownsize: downsize}
	members := []task.GoalDAGParentSharedOutputMemberV1{}
	for _, m := range roster.Members {
		coord, e := m.NativeCoordinateDigest()
		l, ok := byCoord[coord]
		if e != nil || !ok {
			return zero, nil, ErrTaskConflict
		}
		delete(byCoord, coord)
		id, e := canonicaljson.Fingerprint("yifold.goal-dag.roster-output-participant.v1", struct{ Roster, Coordinate string }{roster.Digest, coord})
		if e != nil {
			return zero, nil, e
		}
		s := m.Subject
		review.Participants = append(review.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: s.Role, RunID: domain.RunID(s.RunID), CreationEventID: m.CreationEventID, WorkspaceHash: s.WorkspaceHash, PhysicalScopeDigest: m.PhysicalScopeDigest, ConfigFingerprint: s.ConfigFingerprint, MinRequestOutput: l.MinRequestOutput, MaxRequestOutput: l.MaxRequestOutput})
		members = append(members, task.GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: task.ID(s.TaskID), NodeDigest: m.NodeDigest, NativeCoordinateDigest: coord, MaxModelRequests: m.MaxModelRequests})
	}
	sort.Slice(review.Participants, func(i, j int) bool { return review.Participants[i].ID < review.Participants[j].ID })
	sort.Slice(members, func(i, j int) bool { return members[i].ParticipantID < members[j].ParticipantID })
	if len(byCoord) != 0 || review.Validate() != nil {
		return zero, nil, ErrTaskConflict
	}
	return review, members, nil
}

// A factual same-process synthetic roster intent. The future durable B213b
// common roster and native attached child/Reviewer mode are not created here.
func (s Service) newGoalDAGParentRosterBudgetIntentV1(ctx context.Context, a *goalDAGParentActivationV1, genesis goalDAGParentActivationResultV1, roster task.GoalDAGParentNativeRosterV1, total, reserve uint64, downsize bool, limits []goalDAGParentRosterOutputLimitV1, ttl time.Duration, authenticate goalDAGParentRosterBudgetAuthenticateV1, sourceIdentity goalDAGParentBudgetJournalIdentityV1) (*goalDAGParentRosterBudgetIntentV1, error) {
	if ctx == nil || ctx.Err() != nil || authenticate == nil || genesis.Current.GoalDAGParentAuthority == nil || goalDAGParentClaimOriginV1(a, genesis, genesis.Current) != nil {
		return nil, ErrTaskConflict
	}
	parent := genesis.Current.GoalDAGParentAuthority.Mandate
	frozen, e := cloneGoalDAGParentNativeRosterV1(parent, roster)
	if e != nil {
		return nil, e
	}
	review, members, e := goalDAGParentRosterSharedReviewV1(parent, frozen, total, reserve, downsize, limits)
	if e != nil {
		return nil, e
	}
	// Structural precheck of this exact roster projection. The dummy receipt is
	// not persisted or exposed as an actual authentication result.
	now := time.Now().UTC()
	dummy, e := canonicaljson.Fingerprint("yifold.goal-dag.roster-budget-precheck-only.v1", review)
	if e != nil {
		return nil, e
	}
	provisional, e := task.NewGoalDAGParentSharedOutputMandateV1(parent, review, members, parent.Principal, dummy, now, now.Add(ttl))
	if e != nil || frozen.ValidateSharedOutput(parent, provisional) != nil {
		return nil, ErrTaskConflict
	}
	i, e := s.newGoalDAGParentBudgetIntentV1(ctx, a, genesis, review, members, ttl, func(c context.Context, b goalDAGParentBudgetReviewV1) error {
		copy, e := cloneGoalDAGParentNativeRosterV1(parent, frozen)
		if e != nil || !reflect.DeepEqual(b.Review, review) || !reflect.DeepEqual(b.Members, members) {
			return ErrTaskConflict
		}
		return authenticate(c, goalDAGParentRosterBudgetReviewV1{Roster: copy, Budget: cloneGoalDAGParentBudgetReviewV1(b)})
	}, sourceIdentity)
	if e != nil {
		return nil, e
	}
	genesis.Current = i.row
	out := &goalDAGParentRosterBudgetIntentV1{genesis: genesis, budget: i, roster: frozen}
	out.self = out
	return out, nil
}
func (i *goalDAGParentRosterBudgetIntentV1) presentation() (goalDAGParentRosterBudgetReviewV1, error) {
	if i == nil || i.self != i || i.used.Load() {
		return goalDAGParentRosterBudgetReviewV1{}, ErrTaskConflict
	}
	r, e := i.budget.presentation()
	if e != nil {
		return goalDAGParentRosterBudgetReviewV1{}, e
	}
	roster, e := cloneGoalDAGParentNativeRosterV1(i.budget.row.GoalDAGParentAuthority.Mandate, i.roster)
	return goalDAGParentRosterBudgetReviewV1{Roster: roster, Budget: r}, e
}
func (s Service) issueGoalDAGParentRosterBudgetV1(ctx context.Context, i *goalDAGParentRosterBudgetIntentV1, challenge string, checkpoint goalDAGParentBudgetCheckpointV1) (*goalDAGParentRosterBudgetOwnerV1, error) {
	if ctx == nil || ctx.Err() != nil || i == nil || i.self != i || !i.used.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	o, e := s.issueGoalDAGParentBudgetV1(ctx, i.budget, challenge, checkpoint)
	if e != nil {
		return nil, e
	}
	row := o.current.Load()
	if row == nil || i.roster.ValidateSharedOutput(row.GoalDAGParentAuthority.Mandate, o.mandate) != nil || goalDAGParentClaimSharedV1(ctx, s, i.budget.activation, *row) != nil {
		o.held.Store(true)
		return nil, ErrTaskConflict
	}
	out := &goalDAGParentRosterBudgetOwnerV1{intent: i, budget: o}
	out.self = out
	return out, nil
}

// Adopt the *particular* already-confirmed original B211 claim. Do not call
// B211 while holding B212's lease; its independent native CAS has completed.
// This is a factual current-row handoff, not a child prepare/attach/Run permit.
type goalDAGParentRosterClaimWitnessV1 struct {
	self   *goalDAGParentRosterClaimWitnessV1
	owner  *goalDAGParentRosterBudgetOwnerV1
	used   atomic.Bool
	intent *goalDAGParentClaimIntentV1
	result goalDAGParentClaimResultV1
}

// The only witness constructor is the actual synchronous B211 invocation, not
// a caller-provided factual result plus an unrelated consumed/denied intent.
func (o *goalDAGParentRosterBudgetOwnerV1) claimAndAdoptV1(ctx context.Context, s Service, item GoalDAGPreviewItemV1, auth goalDAGParentClaimAuthenticateV1) (goalDAGParentClaimResultV1, error) {
	var zero goalDAGParentClaimResultV1
	if o == nil || o.self != o || o.budget == nil || o.budget.held.Load() || ctx == nil || ctx.Err() != nil || auth == nil {
		return zero, ErrTaskConflict
	}
	prior := o.budget.current.Load()
	if prior == nil {
		return zero, ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(*prior)
	if e != nil {
		return zero, e
	}
	i, e := s.newGoalDAGParentClaimIntentV1(ctx, o.intent.budget.activation, o.intent.genesis, prior.Revision, v.HeadDigest, item, auth)
	if e != nil {
		return zero, e
	}
	review, e := i.presentation()
	if e != nil {
		return zero, e
	}
	result, e := s.claimGoalDAGParentRootV1(ctx, i, review.ChallengeID, review.ParentHead)
	if e != nil || !result.Confirmed {
		o.budget.held.Store(true)
		return zero, errors.Join(ErrTaskConflict, e)
	}
	w := &goalDAGParentRosterClaimWitnessV1{owner: o, intent: i, result: result}
	w.self = w
	if e = o.adoptClaimV1(ctx, s, w); e != nil {
		return zero, e
	}
	return result, nil
}
func (o *goalDAGParentRosterBudgetOwnerV1) adoptClaimV1(ctx context.Context, s Service, w *goalDAGParentRosterClaimWitnessV1) (retErr error) {
	if w == nil || w.self != w || w.owner != o || !w.used.CompareAndSwap(false, true) {
		return ErrTaskConflict
	}
	claimIntent, result := w.intent, w.result
	if o == nil || o.self != o || o.budget == nil || o.budget.held.Load() || ctx == nil || ctx.Err() != nil || claimIntent == nil || claimIntent.self != claimIntent || !claimIntent.used.Load() || claimIntent.activation != o.intent.budget.activation || !result.ReviewOnly || !result.Confirmed {
		return ErrTaskConflict
	}
	b := o.budget
	b.mutation.Lock()
	defer b.mutation.Unlock()
	prior := b.current.Load()
	if prior == nil || !reflect.DeepEqual(*prior, claimIntent.prior) || result.AttemptedRevision != result.Current.Revision || result.Current.GoalDAGParentAuthority == nil {
		return ErrTaskConflict
	}
	l, e := lock.AcquireExistingPinned(b.parentPath(), b.intent.activation.locker)
	if e != nil {
		return e
	}
	defer func() {
		if e := l.Release(); e != nil {
			b.held.Store(true)
			retErr = errors.Join(retErr, errSharedModelOutputGateHoldV1)
		}
	}()
	fail := func() error { b.held.Store(true); return errSharedModelOutputGateHoldV1 }
	if goalDAGParentClaimOriginV1(b.intent.activation, o.intent.genesis, result.Current) != nil || goalDAGParentClaimScopePinsV1(b.intent.activation) != nil || o.intent.roster.ValidateSharedOutput(result.Current.GoalDAGParentAuthority.Mandate, b.mandate) != nil || task.ValidateGoalDAGParentCapacityTransitionV1(*prior, result.Current, false) != nil {
		return fail()
	}
	last := result.Current.GoalDAGParentAuthority.Events[len(result.Current.GoalDAGParentAuthority.Events)-1]
	if last.Kind != task.GoalDAGParentCapacityClaimV1 || last.TaskID != claimIntent.item.TaskID || last.EventHash != result.AttemptedHead || last.ClaimDigest != result.Claim.ClaimDigest || result.Claim.TaskID != claimIntent.item.TaskID {
		return fail()
	}
	var expected task.GoalDAGParentCapacityClaimViewV1
	for _, m := range o.intent.roster.Members {
		if m.Subject.TaskID == string(last.TaskID) && m.Subject.Role == contract.SharedModelOutputWorkerV1 {
			expected, e = o.intent.roster.CurrentWorkerClaim(result.Current, m.Subject)
			break
		}
	}
	if e != nil || !reflect.DeepEqual(expected, result.Claim) {
		return fail()
	}
	v, e := task.ReadGoalDAGParentSharedOutputV1(result.Current)
	if e != nil || v.Head == nil || v.Head.Sequence != 0 || goalDAGParentClaimSharedV1(ctx, s, b.intent.activation, result.Current) != nil {
		return fail()
	}
	read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, b.identity.LedgerPath, b.identity.Pin, b.identity.ParentTaskID, b.mandate.Review, *v.Head, b.sources)
	if e != nil || len(read.Events) != 0 {
		return fail()
	}
	mutation := &goalDAGParentBudgetMutationV1{owner: b, lease: l}
	mutation.active.Store(true)
	defer mutation.active.Store(false)
	scoped := context.WithValue(ctx, goalDAGParentBudgetMutationKeyV1{}, mutation)
	r := tasksqlite.GoalDAGParentCapacityCommitV1{AttemptedRevision: result.AttemptedRevision, AttemptedHead: result.AttemptedHead, Confirmed: result.Confirmed, Current: result.Current}
	if e = b.adoptParentCapacityConfirmedV1(scoped, *prior, r); e != nil {
		return fail()
	}
	if e = b.exactRow(scoped, l, result.Current); e != nil {
		return fail()
	}
	return nil
}
