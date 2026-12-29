//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errGoalDAGNativeScopedRuntimeOwnerHoldV1 = errors.New("original scoped runtime owner unconfirmed; no retry or dispatch")

// A private, one-time local continuation in the original live birth invocation.
// Neither a saved birth receipt nor this factual owner admits a native Run.
type goalDAGScopedRuntimeOwnerRequestV1 struct {
	self              *goalDAGScopedRuntimeOwnerRequestV1
	original          *goalDAGParentScopedOwnerV1
	published         *goalDAGScopedBirthPublishRequestV1
	prior, current    task.Task
	birth             task.GoalDAGParentNativeCohortBirthV1
	recorded, entered bool
	beforeOwner       func() error // synthetic observation only, after parent lease release
	observe           func(context.Context, *goalDAGNativeScopedRuntimeOwnerV1) error
	initialAsk        *goalDAGScopedNativeInitialAskRequestV1
	dualAsk           *goalDAGScopedNativeDualInitialAskV1
}

// Entry-only mode union. Preserve the existing observational runtime with
// neither mode and the nil runtime publication path. No malformed mixed
// private request may spend an original claim merely to be rejected later.
func (r *goalDAGScopedRuntimeOwnerRequestV1) validInitialModeBeforeClaimV1(o *goalDAGParentScopedOwnerV1) bool {
	if r == nil || r.self != r || r.original != o || o == nil || r.observe == nil || r.published != nil || r.recorded || r.entered || r.initialAsk != nil && r.dualAsk != nil {
		return false
	}
	if q := r.initialAsk; q != nil {
		if q.self != q || q.original != o || q.out == nil || q.session != nil || q.dual != nil || (q.factory == nil) == (q.wireReview == nil) || q.attemptMode && (q.factory == nil || q.wireReview != nil) {
			return false
		}
		if c := q.credentialed; c != nil {
			// Explicitly distinct same-invocation local credentialed mode.
			// A mixed or unsealed request must not spend original claims
			// merely to be rejected at the later physical launch boundary.
			return !q.attemptMode && q.factory == nil && q.wireReview != nil &&
				c.self == c && c.original == o && c.observed.Load() && c.confirmed.Load() &&
				c.fixture != nil && c.fixture.self == c.fixture && c.fixture.review == q.wireReview &&
				c.review.Digest != "" && c.review.Endpoint == q.wireReview.endpoint &&
				c.review.ConfigFingerprint == q.wireReview.configFingerprint
		}
		return true
	}
	if d := r.dualAsk; d != nil {
		if d.self != d || d.original != o || d.owner != nil || d.out == nil || d.failedCh == nil || d.failed || d.requests[0] == nil || d.requests[1] == nil || d.requests[0] == d.requests[1] {
			return false
		}
		for i, q := range d.requests {
			if q.self != q || q.original != o || q.dual != d || q.out != &d.out.Members[i] || q.session != nil || q.factory != nil || q.wireReview == nil || q.attemptMode || q.credentialed != nil || d.readyCh[i] == nil || d.phase[i] != dualAskBirthV1 || d.admitted[i] {
				return false
			}
		}
		return d.requests[0].wireReview != d.requests[1].wireReview
	}
	return true
}

type goalDAGNativeScopedRuntimeOwnerV1 struct {
	mu       sync.Mutex
	self     *goalDAGNativeScopedRuntimeOwnerV1
	original *goalDAGParentScopedOwnerV1
	proof    *goalDAGNativeSelectedChildrenV1
	req      *goalDAGScopedNativeAttachRequestV1
	source   *goalDAGScopedRuntimeOwnerRequestV1
	members  []*goalDAGNativeScopedRuntimeMemberV1
	active   bool
}

type goalDAGNativeScopedRuntimeMemberV1 struct {
	self      *goalDAGNativeScopedRuntimeMemberV1
	owner     *goalDAGNativeScopedRuntimeOwnerV1
	index     int
	birth     task.GoalDAGNativeCohortChildBirthV1
	inspected bool
}

func (s Service) observeOriginalNativeScopedRuntimeOwnerV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, checkpoint func(string) error, beforeOwner func() error, observe func(context.Context, *goalDAGNativeScopedRuntimeOwnerV1) error) (goalDAGScopedBirthPublishResultV1, error) {
	if o == nil || observe == nil {
		return goalDAGScopedBirthPublishResultV1{}, ErrTaskConflict
	}
	r := &goalDAGScopedRuntimeOwnerRequestV1{original: o, beforeOwner: beforeOwner, observe: observe}
	r.self = r
	return s.claimPrepareAttachBindBirthPublishNativeScopedCohortInlineV1(ctx, o, checkpoint, r)
}

// Called only from the original exact, durable parent CAS and readback path.
// The subsequent continuation cannot enter before that lease returns cleanly.
func (r *goalDAGScopedRuntimeOwnerRequestV1) recordConfirmed(x *goalDAGScopedBirthPublishRequestV1, prior, current task.Task, b task.GoalDAGParentNativeCohortBirthV1) error {
	if r == nil || r.self != r || (r.initialAsk != nil && r.dualAsk != nil) || x == nil || x.runtime != r || x.original != r.original || r.observe == nil || r.recorded || r.entered || r.published != nil || x.out == nil || x.out.ParentConfirmed || current.Revision != prior.Revision+1 || current.Revision != x.out.AttemptedParentRevision || b.Digest != x.out.BirthDigest {
		return ErrTaskConflict
	}
	r.prior, r.current, r.birth, r.published, r.recorded = prior, current, b, x, true
	return nil
}

// Only original pointers and complete physical facts are sufficient; a copied
// request, a stale receipt, retrospective marker, or later row is not an owner.
func (s Service) observeNativeScopedRuntimeOwnerV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1, x *goalDAGScopedBirthPublishRequestV1) (err error) {
	if p == nil || p.scopedOwner == nil {
		return ErrTaskConflict
	}
	o := p.scopedOwner
	defer func() {
		if err != nil {
			o.held.Store(true)
			err = errors.Join(err, errGoalDAGNativeScopedRuntimeOwnerHoldV1)
		}
	}()
	pair := goalDAGScopedPairRequestV1(req)
	if ctx == nil || ctx.Err() != nil || x == nil || x.self != x || x.original != o || pair == nil || pair.publication != x || x.out == nil || !x.out.ParentConfirmed || !x.used.Load() || !pair.out.AllPairsBorn || x.runtime == nil {
		return ErrTaskConflict
	}
	r := x.runtime
	if r.self != r || (r.initialAsk != nil && r.dualAsk != nil) || r.original != o || r.published != x || !r.recorded || r.entered || r.observe == nil || r.current.Revision != x.out.AttemptedParentRevision || r.birth.Digest != x.out.BirthDigest {
		return ErrTaskConflict
	}
	r.entered = true
	if r.beforeOwner != nil {
		if e := r.beforeOwner(); e != nil {
			return e
		}
	}
	h := &goalDAGNativeScopedRuntimeOwnerV1{original: o, proof: p, req: req, source: r, active: true}
	h.self = h
	for j, b := range r.birth.Children {
		m := &goalDAGNativeScopedRuntimeMemberV1{owner: h, index: j, birth: b}
		m.self = m
		h.members = append(h.members, m)
	}
	defer func() { h.mu.Lock(); h.active = false; h.mu.Unlock() }()
	if e := h.recheck(ctx, s); e != nil {
		return e
	}
	// No parent or child lease is held across this synthetic continuation.
	if e := r.observe(ctx, h); e != nil {
		return e
	}
	if r.dualAsk != nil {
		return r.dualAsk.finish(ctx, s, h)
	}
	if r.initialAsk != nil {
		return s.recheckNativeScopedInitialAskFinishedV1(ctx, h, r.initialAsk)
	}
	return h.recheck(ctx, s)
}

func (h *goalDAGNativeScopedRuntimeOwnerV1) structurallyCurrentLocked() bool {
	if h == nil || h.self != h || !h.active || h.original == nil || h.original.held.Load() || h.proof == nil || h.proof.scopedOwner != h.original || h.req == nil || h.source == nil {
		return false
	}
	r := h.source
	if r.self != r || r.original != h.original || !r.recorded || !r.entered || r.published == nil || r.published.runtime != r || r.published.out == nil || !r.published.out.ParentConfirmed || r.birth.Digest != r.published.out.BirthDigest || len(r.birth.Children) != len(h.members) || len(h.members) < 2 {
		return false
	}
	for j, m := range h.members {
		if m == nil || m.self != m || m.owner != h || m.index != j || !reflect.DeepEqual(m.birth, r.birth.Children[j]) {
			return false
		}
	}
	return true
}

func (h *goalDAGNativeScopedRuntimeOwnerV1) recheck(ctx context.Context, s Service) error {
	if h == nil {
		return ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.recheckLocked(ctx, s)
}
func (h *goalDAGNativeScopedRuntimeOwnerV1) recheckLocked(ctx context.Context, s Service) (err error) {
	if ctx == nil || ctx.Err() != nil || !h.structurallyCurrentLocked() {
		return ErrTaskConflict
	}
	o, r := h.original, h.source
	deadline, e := o.cohortDeadlineV1()
	if e != nil || !time.Now().Before(deadline) {
		return ErrTaskConflict
	}
	c, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	a := o.intent.activation
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	if e = s.goalDAGScopedParentBirthCurrentV1(c, h.proof, lease, r.prior, r.current, &r.birth); e != nil {
		return e
	}
	actual, e := s.deriveNativeScopedParentBirthV1(c, h.proof, h.req, r.prior)
	if e != nil || !reflect.DeepEqual(actual, r.birth) {
		return errors.Join(ErrTaskConflict, e)
	}
	return s.goalDAGScopedParentBirthCurrentV1(c, h.proof, lease, r.prior, r.current, &r.birth)
}

// A one-use *factual* local preflight receipt only; never returns or launches
// a Run. Complete unchanged cohort proof is required on each inspection.
func (h *goalDAGNativeScopedRuntimeOwnerV1) inspectMemberV1(ctx context.Context, s Service, m *goalDAGNativeScopedRuntimeMemberV1) (err error) {
	if h == nil {
		return ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.structurallyCurrentLocked() || m == nil || m.self != m || m.owner != h || m.index < 0 || m.index >= len(h.members) || h.members[m.index] != m || m.inspected {
		return ErrTaskConflict
	}
	if err = h.recheckLocked(ctx, s); err != nil {
		h.original.held.Store(true)
		return errors.Join(err, errGoalDAGNativeScopedRuntimeOwnerHoldV1)
	}
	m.inspected = true
	return nil
}
