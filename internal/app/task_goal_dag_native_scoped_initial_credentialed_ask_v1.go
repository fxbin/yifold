//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Explicitly synthetic local TLS only. The direct remote prospective review
// cannot be substituted for this fixture and has no live host in this slice.
type goalDAGScopedNativeCredentialedAskReviewV1 struct {
	self                    *goalDAGScopedNativeCredentialedAskReviewV1
	original                *goalDAGParentScopedOwnerV1
	trial                   goalDAGNativeScopedRemoteTrialFactsV1
	review                  goalDAGNativeInitialRemoteReviewV1
	fixture                 *goalDAGNativeInitialCredentialedLoopbackV1
	childIndex              int
	childLock, providerLock os.FileInfo
	observed                atomic.Bool
	confirmed               atomic.Bool
}

func (s Service) newGoalDAGScopedNativeCredentialedAskReviewV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, trial goalDAGNativeScopedRemoteTrialFactsV1, fixture *goalDAGNativeInitialCredentialedLoopbackV1) (*goalDAGScopedNativeCredentialedAskReviewV1, error) {
	deadline, e := o.cohortDeadlineV1()
	if e != nil || fixture == nil || fixture.self != fixture || fixture.review == nil || trial.ReviewedAt.Before(o.grant.ApprovedAt) || trial.ExpiresAt.After(o.grant.Review.ExpiresAt) || s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) != nil {
		return nil, ErrTaskConflict
	}
	child, _, _, j, e := goalDAGNativeScopedRemoteOriginalMemberV1(o)
	if e != nil {
		return nil, ErrTaskConflict
	}
	cl, e := scopedPermissionExistingLockV1(workspaceLockPath(child.scope.StateDir, child.hash))
	if e != nil {
		return nil, ErrTaskConflict
	}
	pl, e := scopedPermissionExistingLockV1(goalDAGNativeScopedRemoteAdmissionLockPathV1(child))
	if e != nil {
		return nil, ErrTaskConflict
	}
	x := &goalDAGScopedNativeCredentialedAskReviewV1{original: o, trial: trial, fixture: fixture, childIndex: j, childLock: cl, providerLock: pl}
	x.self = x
	x.review, e = s.goalDAGNativeScopedChildWireReviewV1(ctx, o, trial, j, cl, pl, fixture)
	if e != nil || s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) != nil {
		return nil, ErrTaskConflict
	}
	return x, nil
}

// Actual one-use same-owner confirmation and continuation. No standalone
// confirmed token returned; callback outside leases, re-observe before claim.
func (s Service) observeOriginalNativeScopedCredentialedAskV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, x *goalDAGScopedNativeCredentialedAskReviewV1, digest string, auth goalDAGNativeScopedRemoteReviewAuthV1, checkpoint goalDAGScopedNativeInitialAskCheckpointV1) (out goalDAGScopedNativeInitialAskOutcomeV1, err error) {
	out.ReviewOnly = true
	if ctx == nil || ctx.Err() != nil || x == nil || x.self != x || o == nil || x.original != o || x.fixture == nil || x.fixture.self != x.fixture || x.fixture.review == nil || x.confirmed.Load() || digest == "" || x.review.Digest != digest || auth == nil || !x.observed.CompareAndSwap(false, true) {
		return out, ErrTaskConflict
	}
	baseline, trial, j, cl, pl, fixture, wire := x.review, x.trial, x.childIndex, x.childLock, x.providerLock, x.fixture, x.fixture.review
	cert := bytes.Clone(wire.certDER)
	same := func() bool {
		return x.self == x && x.original == o && x.observed.Load() && x.fixture == fixture && fixture.self == fixture && fixture.review == wire && bytes.Equal(cert, wire.certDER) && x.review.Digest == digest && reflect.DeepEqual(x.review, baseline) && x.trial == trial && x.childIndex == j && goalDAGParentScopedSameObjectV1(x.childLock, cl) && goalDAGParentScopedSameObjectV1(x.providerLock, pl)
	}
	deadline, e := o.cohortDeadlineV1()
	if e != nil {
		return out, ErrTaskConflict
	}
	current := func() bool {
		if !same() || x.confirmed.Load() || s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) != nil {
			return false
		}
		got, e := s.goalDAGNativeScopedChildWireReviewV1(ctx, o, trial, j, cl, pl, fixture)
		return e == nil && reflect.DeepEqual(got, baseline) && s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) == nil && same()
	}
	if !current() || auth(ctx, baseline) != nil || !current() || s.preflightNativeScopedInitialAskMemberModeV1(ctx, o, wire, 0, true) != nil || !current() {
		return out, ErrTaskConflict
	}
	// Clamp to the reviewed trial deadline without widening the original grant.
	until := deadline.Add(baseline.Facts.ExpiresAt.Sub(deadline.UTC()))
	if until.After(deadline) || !time.Now().Before(until) {
		return out, ErrTaskConflict
	}
	ac, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	// The observation object was visible to the synthetic callback. Never
	// let later checkpoints replace the approved challenge coherently in
	// that object. The live continuation owns a separate sealed copy.
	liveWire := *wire
	liveWire.certDER = bytes.Clone(cert)
	liveFixture := &goalDAGNativeInitialCredentialedLoopbackV1{review: &liveWire}
	liveFixture.self = liveFixture
	live := &goalDAGScopedNativeCredentialedAskReviewV1{original: o, trial: trial, review: baseline, fixture: liveFixture, childIndex: j, childLock: cl, providerLock: pl}
	live.self = live
	live.observed.Store(true)
	live.confirmed.Store(true)
	defer live.confirmed.Store(false)
	return s.observeOriginalNativeScopedAskRequestV1(ac, o, nil, liveFixture.review, checkpoint, false, live)
}

// Original physical child workspace lease is held; parent is not held at
// this boundary. A current exact native provider decision is re-proved
// during each live journal/model/wire guard, including just before delegate.
func (x *goalDAGScopedNativeInitialAskSessionV1) checkCredentialedReviewV1(ctx context.Context) (retErr error) {
	if x == nil || x.request == nil || x.request.credentialed == nil {
		return ErrTaskConflict
	}
	a := x.request.credentialed
	if a.self != a || !a.observed.Load() || !a.confirmed.Load() || a.original != x.original || x.request.factory != nil || x.request.dual != nil || x.request.attemptMode || a.fixture == nil || a.fixture.review != x.request.wireReview || x.requireLease(ctx) != nil || x.state == nil || x.state.birth == nil || x.member == nil || x.member.index != 0 || !goalDAGParentScopedSameObjectV1(a.childLock, x.child.locker) {
		return ErrTaskConflict
	}
	r := x.state.birth.fact.Route
	n := r.NativeSelectedScope
	f := a.review.Facts
	binding := x.state.attached.WorkflowBinding
	if n == nil || n.SelectedMode != domain.GoalDAGNativeSelectedScopeOnlyV1 || binding == nil || binding.GoalDAGClaim == nil || binding.GoalDAGClaim.NativeParent == nil || binding.GoalDAGClaim.NativeParent.SelectionDigest != n.SelectionDigest ||
		x.member.birth.SelectionDigest != n.SelectionDigest || x.member.birth.NativeCoordinateDigest != n.NativeCoordinateDigest ||
		r.GraphDigest != f.GraphDigest || r.ParentMandateDigest != f.MandateDigest || n.RosterDigest != f.RosterDigest || f.SelectionDigest != x.original.intent.review.SelectionReviewDigest ||
		r.WorkspaceHash != f.Subject.WorkspaceHash || r.TaskID != f.Subject.TaskID || r.TaskRevision != f.Subject.TaskRevision || r.SessionID != f.Subject.SessionID || string(r.WorkerRunID) != f.Subject.RunID || r.WorkerCreationEventID != f.CreationEventID || r.ConfigFingerprint != f.Subject.ConfigFingerprint || r.ToolManifestDigest != f.Subject.ToolManifestDigest || r.ReviewedPlanDigest != f.ReviewedPlanDigest || n.ChildPhysicalScopeDigest != f.PhysicalScopeDigest ||
		n.LiteralPath != f.LiteralPath || n.LiteralMode != f.LiteralMode || n.InitialPreimage != f.InitialPreimage || f.MaxRequests != 1 || n.MaxModelRequests != x.original.intent.review.Roster.Members[0].MaxModelRequests || n.MaxModelRequests < f.MaxRequests || binding.GoalDAGClaim.ClaimDigest != r.ClaimDigest || x.state.attached.ID != task.ID(f.Subject.TaskID) {
		return ErrTaskConflict
	}
	def, fp, e := goalDAGPreparedDefinitionV1(x.child.prepared, x.state.definitionJSON, x.child.child.scope.Config)
	if e != nil || fp != r.ConfigFingerprint {
		return ErrTaskConflict
	}
	cfg, e := workflowConfiguredNode(x.child.child.scope.Config, &def, def.Nodes[0])
	if e != nil || cfg.Fingerprint() != fp {
		return ErrTaskConflict
	}
	path := goalDAGNativeScopedRemoteAdmissionLockPathV1(x.child.child)
	l, e := lock.AcquireExistingPinned(path, a.providerLock)
	if e != nil {
		return ErrTaskConflict
	}
	defer func() { retErr = errors.Join(retErr, l.Release()) }()
	seal, e := goalDAGNativeScopedRemoteAdmissionSealV1(ctx, x.child.child, cfg, l, a.providerLock)
	if e != nil || seal != a.review.Admission {
		return ErrTaskConflict
	}
	actual, e := newGoalDAGNativeInitialReviewedWireFactsV1(cfg, f, seal, time.Now().UTC(), a.fixture)
	if e != nil || !reflect.DeepEqual(actual, a.review) || x.requireLease(ctx) != nil {
		return ErrTaskConflict
	}
	return nil
}
