//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"sync"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

// This is a private finite synthetic loopback continuation of the exact live
// original two-root cohort. It cannot be minted from a persisted receipt.
type dualAskPhaseV1 uint8

const (
	dualAskBirthV1 dualAskPhaseV1 = iota
	dualAskOpeningV1
	dualAskReadyV1
	dualAskClosedV1
	dualAskUnknownV1
)

type goalDAGScopedNativeDualInitialAskOutcomeV1 struct {
	ReviewOnly, BothAskConfirmed bool
	Birth                        goalDAGScopedBirthPublishResultV1
	Members                      [2]goalDAGScopedNativeInitialAskOutcomeV1
}
type goalDAGScopedNativeDualInitialAskV1 struct {
	self     *goalDAGScopedNativeDualInitialAskV1
	original *goalDAGParentScopedOwnerV1
	owner    *goalDAGNativeScopedRuntimeOwnerV1
	out      *goalDAGScopedNativeDualInitialAskOutcomeV1
	requests [2]*goalDAGScopedNativeInitialAskRequestV1
	mu       sync.Mutex // standalone: never held across physical Stream or lease acquisition
	readyCh  [2]chan struct{}
	failedCh chan struct{}
	phase    [2]dualAskPhaseV1
	admitted [2]bool
	failed   bool
}

func (s Service) observeOriginalNativeScopedDualInitialAskLoopbackV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, reviews [2]*goalDAGNativeInitialWireReviewV1, checkpoints [2]goalDAGScopedNativeInitialAskCheckpointV1) (out goalDAGScopedNativeDualInitialAskOutcomeV1, err error) {
	out.ReviewOnly = true
	if o == nil || reviews[0] == nil || reviews[1] == nil || reviews[0] == reviews[1] {
		return out, ErrTaskConflict
	}
	for i, r := range reviews {
		if s.preflightNativeScopedInitialAskMemberConfigV1(ctx, o, r, i) != nil {
			return out, ErrTaskConflict
		}
	}
	d := &goalDAGScopedNativeDualInitialAskV1{original: o, out: &out, failedCh: make(chan struct{})}
	d.self = d
	for i, r := range reviews {
		d.readyCh[i] = make(chan struct{})
		out.Members[i].ReviewOnly = true
		q := &goalDAGScopedNativeInitialAskRequestV1{original: o, out: &out.Members[i], wireReview: r, checkpoint: checkpoints[i], dual: d}
		q.self = q
		d.requests[i] = q
	}
	defer func() {
		for _, q := range d.requests {
			if q.session != nil && q.session.wire != nil {
				err = errors.Join(err, q.session.wire.close())
			}
		}
		if err != nil {
			d.fail()
			out.BothAskConfirmed = false
			for i := range out.Members {
				out.Members[i].AskConfirmed = false
			}
		}
	}()
	req := &goalDAGScopedRuntimeOwnerRequestV1{original: o, dualAsk: d, observe: func(ctx context.Context, h *goalDAGNativeScopedRuntimeOwnerV1) error { return d.run(ctx, s, h) }}
	req.self = req
	out.Birth, err = s.claimPrepareAttachBindBirthPublishNativeScopedCohortInlineV1(ctx, o, nil, req)
	return out, err
}
func (d *goalDAGScopedNativeDualInitialAskV1) member(h *goalDAGNativeScopedRuntimeOwnerV1, q *goalDAGScopedNativeInitialAskRequestV1, index int) bool {
	return d != nil && d.self == d && h != nil && d.owner == h && h.source != nil && h.source.dualAsk == d && d.original == h.original && index >= 0 && index < 2 && len(h.members) == 2 && d.requests[index] == q && q != nil && q.dual == d && !q.attemptMode && q.factory == nil && q.wireReview != nil && h.members[index].inspected
}
func (d *goalDAGScopedNativeDualInitialAskV1) failLocked() {
	if !d.failed {
		d.failed = true
		for i, phase := range d.phase {
			if phase == dualAskOpeningV1 || phase == dualAskReadyV1 {
				d.phase[i] = dualAskUnknownV1
			}
		}
		d.original.held.Store(true)
		close(d.failedCh)
	}
}
func (d *goalDAGScopedNativeDualInitialAskV1) fail() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failLocked()
}
func (d *goalDAGScopedNativeDualInitialAskV1) run(ctx context.Context, s Service, h *goalDAGNativeScopedRuntimeOwnerV1) error {
	if d == nil || d.self != d || h == nil || h.original != d.original || h.source == nil || h.source.dualAsk != d || d.owner != nil || len(h.members) != 2 {
		return ErrTaskConflict
	}
	// Reserve both original members while the cohort is still entirely cold.
	h.mu.Lock()
	if !h.structurallyCurrentLocked() || h.members[0].inspected || h.members[1].inspected || h.recheckLocked(ctx, s) != nil {
		h.mu.Unlock()
		d.fail()
		return ErrTaskConflict
	}
	for _, m := range h.members {
		m.inspected = true
	}
	d.owner = h
	h.mu.Unlock()
	var errs [2]error
	var wg sync.WaitGroup
	wg.Add(2)
	for i := range d.requests {
		go func(i int) {
			defer wg.Done()
			if i == 1 {
				select {
				case <-d.readyCh[0]:
				case <-d.failedCh:
					errs[i] = ErrTaskConflict
					return
				case <-ctx.Done():
					errs[i] = ctx.Err()
					d.fail()
					return
				}
			}
			d.mu.Lock()
			if d.failed || d.phase[i] != dualAskBirthV1 {
				d.mu.Unlock()
				errs[i] = ErrTaskConflict
				return
			}
			d.phase[i] = dualAskOpeningV1
			d.mu.Unlock()
			errs[i] = s.runNativeScopedInitialAskMemberV1(ctx, h, d.requests[i], i)
			if errs[i] != nil {
				d.fail()
			}
		}(i)
	}
	wg.Wait()
	return errors.Join(errs[0], errs[1])
}
func (d *goalDAGScopedNativeDualInitialAskV1) ready(ctx context.Context, x *goalDAGScopedNativeInitialAskSessionV1) error {
	d.mu.Lock()
	i := x.member.index
	if d.failed || !d.member(x.owner, x.request, i) || x.request.session != x || x.hot == nil || x.wire == nil || d.phase[i] != dualAskOpeningV1 || d.checkLocked(ctx, x) != nil {
		d.failLocked()
		d.mu.Unlock()
		return ErrTaskConflict
	}
	d.phase[i] = dualAskReadyV1
	close(d.readyCh[i])
	d.mu.Unlock()
	// Member zero waits without retaining the coordinator while member one opens.
	select {
	case <-d.readyCh[1]:
	case <-d.failedCh:
		return ErrTaskConflict
	case <-ctx.Done():
		d.fail()
		return ctx.Err()
	}
	return d.check(ctx, x)
}
func (d *goalDAGScopedNativeDualInitialAskV1) journalCurrent(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, c *goalDAGNativeSelectedChildFactsV1, st *goalDAGScopedNativeAttachedChildFactsV1, index int) error {
	if d.failed || index < 0 || index >= 2 || d.owner.proof != p {
		return ErrTaskConflict
	}
	q := d.requests[index]
	x := q.session
	if !d.member(d.owner, q, index) {
		return ErrTaskConflict
	}
	if x == nil {
		if d.phase[index] != dualAskBirthV1 && d.phase[index] != dualAskOpeningV1 {
			return ErrTaskConflict
		}
		return goalDAGScopedBirthJournalCurrentV1(ctx, c, st)
	}
	switch d.phase[index] {
	case dualAskOpeningV1:
		if x.closed {
			return ErrTaskConflict
		}
	case dualAskReadyV1:
		if x.closed || x.hot == nil {
			return ErrTaskConflict
		}
	case dualAskClosedV1:
		if !x.closed || x.hot != nil {
			return ErrTaskConflict
		}
	default:
		return ErrTaskConflict
	}
	return goalDAGScopedInitialAskJournalCurrentV1(ctx, p, c, st, index, x)
}
func (d *goalDAGScopedNativeDualInitialAskV1) allWireCurrent() bool {
	a := d.original.intent.activation
	if !goalDAGNativeInitialWireAbsentV1(a.parent.scope.StateDir, a.parent.roots.files[1]) {
		return false
	}
	for i, q := range d.requests {
		c := d.owner.proof.child(i).child
		x := q.session
		if x == nil || x.wire == nil {
			if (d.phase[i] != dualAskBirthV1 && d.phase[i] != dualAskOpeningV1) || !goalDAGNativeInitialWireAbsentV1(c.scope.StateDir, c.roots.files[1]) {
				return false
			}
			continue
		}
		// Peer review/root pointers are immutable after serial setup. Mutable send
		// proof is read only after that member publishes its closed phase.
		if !x.wire.current() || d.phase[i] == dualAskClosedV1 && !x.wire.confirmed() {
			return false
		}
	}
	return true
}
func (d *goalDAGScopedNativeDualInitialAskV1) check(ctx context.Context, x *goalDAGScopedNativeInitialAskSessionV1) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e := d.checkLocked(ctx, x); e != nil {
		d.failLocked()
		return e
	}
	return nil
}
func (d *goalDAGScopedNativeDualInitialAskV1) checkLocked(ctx context.Context, x *goalDAGScopedNativeInitialAskSessionV1) error {
	if d.failed || x == nil || !d.member(x.owner, x.request, x.member.index) || x.request.session != x || x.requireLease(ctx) != nil || !d.allWireCurrent() {
		return ErrTaskConflict
	}
	h := d.owner
	r := h.source
	p := h.proof
	if e := x.service.goalDAGScopedParentBirthCurrentCheckedV1(ctx, p, nil, x, r.prior, r.current, &r.birth); e != nil {
		return e
	}
	prior, roster, _, n, e := p.metadata()
	if e != nil || !reflect.DeepEqual(prior, r.prior) {
		return ErrTaskConflict
	}
	if e = x.service.recheckNativeScopedAttachmentChildrenWithDualAskV1(ctx, p, h.req.states, prior, roster, r.birth.PriorParentHead, n, nil, d); e != nil {
		return e
	}
	if e = x.service.recheckNativeScopedBirthArtifactsV1(ctx, p, h.req); e != nil {
		return e
	}
	return x.service.goalDAGScopedParentBirthCurrentCheckedV1(ctx, p, nil, x, r.prior, r.current, &r.birth)
}

// Keep the portable wire strictly bound to the concrete native session;
// neither a callback nor an interface can substitute an admission owner.
func (x *goalDAGScopedNativeInitialAskSessionV1) failInitialWireV1() {
	if x != nil && x.request != nil && x.request.dual != nil && x.request.dual.original != nil {
		x.request.dual.fail()
	}
}
func (x *goalDAGScopedNativeInitialAskSessionV1) admitInitialWireV1(ctx context.Context, w *goalDAGNativeInitialWireV1) error {
	if x == nil || x.request == nil || x.request.dual == nil {
		return ErrTaskConflict
	}
	return x.request.dual.admit(ctx, x, w)
}

// Admission is serialized only at the already durable native intent boundary.
// The subsequent TLS request may be in flight after another member becomes
// unknown; it cannot authorize a new request or erase existing evidence.
func (d *goalDAGScopedNativeDualInitialAskV1) admit(ctx context.Context, x *goalDAGScopedNativeInitialAskSessionV1, w *goalDAGNativeInitialWireV1) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := x.member.index
	if d.failed || !d.member(x.owner, x.request, i) || x.wire != w || d.phase[i] != dualAskReadyV1 || (d.phase[1-i] != dualAskReadyV1 && d.phase[1-i] != dualAskClosedV1) || d.admitted[i] || w.guardCalls != 2 || d.checkLocked(ctx, x) != nil {
		d.failLocked()
		return ErrTaskConflict
	}
	rows, e := x.hot.Load(ctx, x.state.birth.fact.Route.WorkerRunID)
	if e != nil || len(rows) != 4 || rows[3].AttemptID == nil || *rows[3].AttemptID != w.attempt.ID {
		d.failLocked()
		return ErrTaskConflict
	}
	d.admitted[i] = true
	return nil
}
func (d *goalDAGScopedNativeDualInitialAskV1) finish(ctx context.Context, s Service, h *goalDAGNativeScopedRuntimeOwnerV1) (retErr error) {
	if d == nil || d.self != d || h != d.owner || d.failed || !d.admitted[0] || !d.admitted[1] || d.phase[0] != dualAskClosedV1 || d.phase[1] != dualAskClosedV1 || !d.allWireCurrent() {
		return ErrTaskConflict
	}
	o, r, p := h.original, h.source, h.proof
	a := o.intent.activation
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
	if e != nil {
		return e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			retErr = errors.Join(retErr, e)
			d.out.BothAskConfirmed = false
		}
	}()
	if e = s.goalDAGScopedParentBirthCurrentV1(ctx, p, lease, r.prior, r.current, &r.birth); e != nil {
		return e
	}
	prior, roster, _, n, e := p.metadata()
	if e != nil || !reflect.DeepEqual(prior, r.prior) {
		return ErrTaskConflict
	}
	if e = s.recheckNativeScopedAttachmentChildrenWithDualAskV1(ctx, p, h.req.states, prior, roster, r.birth.PriorParentHead, n, nil, d); e != nil {
		return e
	}
	if e = s.recheckNativeScopedBirthArtifactsV1(ctx, p, h.req); e != nil {
		return e
	}
	if e = s.goalDAGScopedParentBirthCurrentV1(ctx, p, lease, r.prior, r.current, &r.birth); e != nil {
		return e
	}
	if !d.allWireCurrent() {
		return ErrTaskConflict
	}
	for i := range d.out.Members {
		d.out.Members[i].AskConfirmed = true
	}
	d.out.BothAskConfirmed = true
	return nil
}
