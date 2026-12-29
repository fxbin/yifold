//go:build darwin || linux

package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

var errNativeSelectedPostAskFactsHoldV1 = errors.New("original selected scoped attempt facts unconfirmed; keep original Ask")

// nativeSelectedPostAskAttemptFactsV1 only checks the proposed factual next
// event against the exact original recorded Ask. This is NOT an append,
// hot-owner transfer or permission. The source must explicitly contain its
// original preimage; the reviewed grant cannot supply omitted call arguments.
func nativeSelectedPostAskAttemptFactsV1(events []domain.Event, route domain.GoalDAGPermissionRouteV1, draft domain.EventDraft) (domain.Event, error) {
	var zero domain.Event
	hold := func() (domain.Event, error) { return zero, errNativeSelectedPostAskFactsHoldV1 }
	if len(events) != 8 || len(draft.Payload) == 0 || len(draft.Payload) > builderTeamMaxEventPayloadV1 || route.NativeSelectedScope == nil || route.NativeSelectedScope.LiteralMode != "create" || route.NativeSelectedScope.InitialPreimage != "absent" || !nativeSelectedBirthFactsV1([2]domain.Event{events[0], events[1]}, route) {
		return hold()
	}
	projection, e := domain.Replay(events)
	if e != nil {
		return hold()
	}
	models, e := nativeSelectedInitialAskFactsV1(events, projection, route)
	ask := events[7]
	if e != nil || models != 1 || models > route.NativeSelectedScope.MaxModelRequests || draft.Type != domain.EventScopedApprovalAttemptedV1 || draft.EventID == "" || draft.RunID != route.WorkerRunID || draft.WorkspaceHash != route.WorkspaceHash || draft.AttemptID != nil || !reflect.DeepEqual(draft.OperationID, ask.OperationID) || !reflect.DeepEqual(draft.TurnID, ask.TurnID) || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || draft.OccurredAt.Before(ask.OccurredAt) || draft.OccurredAt.After(time.Now().UTC()) || !draft.OccurredAt.Before(route.NativeSelectedScope.ExpiresAt) {
		return hold()
	}
	var call struct {
		Tool string          `json:"tool_name"`
		Args json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(events[5].Payload, &call) != nil || call.Tool != "apply_patch" {
		return hold()
	}
	normalized, e := canonicaljson.NormalizeObjectMembers(call.Args)
	var fields map[string]json.RawMessage
	var path, mode, before string
	var content *string
	if e != nil || json.Unmarshal(normalized, &fields) != nil || len(fields) != 4 || json.Unmarshal(fields["path"], &path) != nil || json.Unmarshal(fields["mode"], &mode) != nil || json.Unmarshal(fields["expected_sha256"], &before) != nil || json.Unmarshal(fields["content"], &content) != nil || content == nil || path != route.NativeSelectedScope.LiteralPath || mode != "create" || before != "absent" {
		return hold()
	}
	var body domain.ScopedApprovalAttemptedPayloadV1
	if json.Unmarshal(draft.Payload, &body) != nil || body.Validate() != nil || body.PatchPath != path || body.PatchBefore != before || body.PatchAfter != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(*content))) || body.PatchBytes != max(1, uint64(len([]byte(*content)))) || body.PatchBytes > route.NativeSelectedScope.MaxFootprintBytes || body.ArgumentsDigest != fmt.Sprintf("sha256:%x", sha256.Sum256(call.Args)) || body.ArgumentsBytes != uint64(len(call.Args)) {
		return hold()
	}
	for _, old := range events {
		if old.EventID == draft.EventID {
			return hold()
		}
	}
	candidate, e := domain.NewEvent(draft, 9, ask.EventHash)
	if e != nil || projection.ValidateDraft(draft) != nil {
		return hold()
	}
	next := append(cloneNativeSelectedHotEventsV1(events), candidate)
	p, e := domain.Replay(next)
	op, held := p.UnresolvedScopedApprovalV1()
	if e != nil || !held || op != *ask.OperationID || p.LastSeq != 9 || p.State != domain.RunRunning || p.PendingApproval == nil || !reflect.DeepEqual(p.PendingApproval, projection.PendingApproval) || !reflect.DeepEqual(p.CurrentTurn, projection.CurrentTurn) || p.PendingOperation != nil || p.LastMutationSeq != 0 || p.LastVerificationSeq != 0 || len(p.StartedOperations()) != 0 || len(p.Children) != 0 {
		return hold()
	}
	return candidate, nil
}

// This private finite adapter records facts only. It deliberately exposes no
// grant, permission, general Journal append, reopen or cold activation.
type goalDAGNativeSelectedPostAskJournalV1 struct {
	self                    *goalDAGNativeSelectedPostAskJournalV1
	mu                      sync.Mutex
	hot                     *GoalDAGNativeSelectedHotJournalV1 // exclusively owned physical handles
	expectedCandidate       domain.Event
	used, confirmed, closed bool
}
type goalDAGNativeSelectedPostAskObservationV1 struct {
	Pin     GoalDAGNativeSelectedBirthPinV1
	Events  []domain.Event
	Attempt domain.Event
}

// Transfer the actual one retained B339 connection before its ordinary close.
// No current-parent authority is inferred from a route or lease callback.
// The future private App owner must independently establish that authority.
func transferGoalDAGNativeSelectedPostAskJournalV1(ctx context.Context, old *GoalDAGNativeSelectedHotJournalV1, expected GoalDAGNativeSelectedAskHeadV1, d domain.EventDraft) (out *goalDAGNativeSelectedPostAskJournalV1, retErr error) {
	if old == nil || old.self != old {
		return nil, ErrConflict
	}
	old.mu.Lock()
	defer old.mu.Unlock()
	if old.closed {
		return nil, ErrConflict
	}
	defer func() {
		if retErr != nil && !old.closed {
			retErr = old.hold(retErr)
		}
	}()
	if len(old.events) != 8 || expected.Sequence != 8 || expected.EventHash != old.events[7].EventHash || old.currentLocked(ctx) != nil {
		return nil, ErrConflict
	}
	p, e := domain.Replay(old.events)
	if e != nil {
		return nil, e
	}
	count, e := nativeSelectedInitialAskFactsV1(old.events, p, old.route)
	if e != nil || count != 1 || old.route.NativeSelectedScope == nil || count > old.route.NativeSelectedScope.MaxModelRequests {
		return nil, ErrConflict
	}
	var call struct {
		Args json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(old.events[5].Payload, &call) != nil || !nativeSelectedHotPatchV1(call.Args, old.route) {
		return nil, ErrConflict
	}
	// Check explicit preimage independent of the initial parser, so historical
	// three-field Ask cannot ever transfer through this future phase.
	var literal struct {
		Expected string `json:"expected_sha256"`
	}
	if json.Unmarshal(call.Args, &literal) != nil || literal.Expected != "absent" {
		return nil, ErrConflict
	}
	candidate, e := nativeSelectedPostAskAttemptFactsV1(old.events, old.route, d)
	if e != nil {
		return nil, e
	}
	// Do not copy the mutex or close/reopen/replace any physical handle.
	route := old.route
	n := *route.NativeSelectedScope
	route.NativeSelectedScope = &n
	h := &GoalDAGNativeSelectedHotJournalV1{path: old.path, dir: old.dir, original: old.original, route: route, requireLease: old.requireLease, root: old.root, file: old.file, wal: old.wal, shm: old.shm, walPin: old.walPin, shmPin: old.shmPin, journal: old.journal, connector: old.connector, events: cloneNativeSelectedHotEventsV1(old.events)}
	h.self = h
	old.closed = true
	old.root, old.file, old.wal, old.shm, old.journal, old.connector = nil, nil, nil, nil, nil, nil
	old.requireLease = nil
	old.events = nil
	x := &goalDAGNativeSelectedPostAskJournalV1{hot: h, expectedCandidate: cloneNativeSelectedHotEventV1(candidate)}
	x.self = x
	if e = x.currentLocked(ctx); e != nil {
		x.closed = true
		return nil, errors.Join(h.hold(e), h.closeResources())
	}
	return x, nil
}

func nativeSelectedPostAskExactTxV1(ctx context.Context, tx *sql.Tx, route domain.GoalDAGPermissionRouteV1, want []domain.Event, write bool) error {
	if len(want) != 8 && len(want) != 9 {
		return ErrConflict
	}
	if e := nativeSelectedBirthSchemaV1(ctx, tx, write); e != nil {
		return e
	}
	if e := nativeSelectedBirthCountV1(ctx, tx, len(want)); e != nil {
		return e
	}
	snap := RunReadSnapshot{tx: tx}
	actual, e := snap.LoadBuilderParallelTeamEvidenceV1(ctx, route.WorkerRunID)
	if e != nil || !reflect.DeepEqual(actual, want) {
		return errors.Join(ErrConflict, e)
	}
	p, e := domain.Replay(actual)
	if e != nil || p.ID != route.WorkerRunID || p.WorkspaceHash != route.WorkspaceHash || p.LastSeq != uint64(len(want)) || p.PendingApproval == nil || p.PendingOperation != nil || p.LastMutationSeq != 0 || len(p.StartedOperations()) != 0 {
		return errors.Join(ErrConflict, e)
	}
	op, held := p.UnresolvedScopedApprovalV1()
	if held != (len(want) == 9) || held && (actual[8].Type != domain.EventScopedApprovalAttemptedV1 || actual[8].OperationID == nil || op != *actual[8].OperationID) {
		return ErrConflict
	}
	return nil
}
func (x *goalDAGNativeSelectedPostAskJournalV1) currentLocked(ctx context.Context) error {
	h := x.hot
	if x.closed || h == nil || x.confirmed != (len(h.events) == 9) {
		return ErrConflict
	}
	if e := h.physical(ctx); e != nil {
		return e
	}
	tx, e := h.journal.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	e = nativeSelectedPostAskExactTxV1(ctx, tx, h.route, h.events, false)
	return errors.Join(e, tx.Rollback(), h.physical(ctx))
}

func (x *goalDAGNativeSelectedPostAskJournalV1) appendScopedAttemptExactHeadV1(ctx context.Context, expected GoalDAGNativeSelectedAskHeadV1, d domain.EventDraft) (domain.Event, error) {
	return x.appendScopedAttemptObservedV1(ctx, expected, d, nil)
}

// Inject observation loss only from isolated storage tests; no general hook.
func (x *goalDAGNativeSelectedPostAskJournalV1) appendScopedAttemptObservedV1(ctx context.Context, expected GoalDAGNativeSelectedAskHeadV1, d domain.EventDraft, afterCommit func() error) (out domain.Event, retErr error) {
	if x == nil || x.self != x {
		return out, ErrConflict
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	h := x.hot
	if h == nil || x.closed {
		return out, ErrConflict
	}
	defer func() {
		if retErr != nil {
			out = domain.Event{}
			retErr = h.hold(retErr)
		}
	}()
	if x.used {
		return out, ErrConflict
	}
	x.used = true
	if len(h.events) != 8 || expected.Sequence != 8 || expected.EventHash != h.events[7].EventHash || h.physical(ctx) != nil {
		return out, ErrConflict
	}
	candidate, e := nativeSelectedPostAskAttemptFactsV1(h.events, h.route, d)
	if e != nil || !reflect.DeepEqual(candidate, x.expectedCandidate) {
		return out, errors.Join(ErrConflict, e)
	}
	tx, e := h.journal.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = nativeSelectedPostAskExactTxV1(ctx, tx, h.route, h.events, true); e != nil {
		return out, e
	}
	if e = h.physical(ctx); e != nil {
		return out, e
	}
	if e = insertJournalEvent(ctx, tx, candidate); e != nil {
		return out, e
	}
	next := append(cloneNativeSelectedHotEventsV1(h.events), candidate)
	if e = nativeSelectedPostAskExactTxV1(ctx, tx, h.route, next, true); e != nil {
		return out, e
	}
	if e = h.physical(ctx); e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, e
		}
	}
	h.events = cloneNativeSelectedHotEventsV1(next)
	x.confirmed = true
	if e = x.currentLocked(ctx); e != nil {
		return out, e
	}
	return cloneNativeSelectedHotEventV1(candidate), nil
}

func (x *goalDAGNativeSelectedPostAskJournalV1) loadExactAttemptV1(ctx context.Context) ([]domain.Event, error) {
	if x == nil || x.self != x {
		return nil, ErrConflict
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.closed || x.hot == nil {
		return nil, ErrConflict
	}
	if !x.confirmed {
		return nil, x.hot.hold(ErrConflict)
	}
	if e := x.currentLocked(ctx); e != nil {
		return nil, x.hot.hold(e)
	}
	return cloneNativeSelectedHotEventsV1(x.hot.events), nil
}

// The opaque finite App-facing holder is the same original transferred
// connector. No generic Journal, reopen, execution or grant method is exposed.
type GoalDAGNativeSelectedPostAskJournalV1 = goalDAGNativeSelectedPostAskJournalV1
type GoalDAGNativeSelectedPostAskObservationV1 = goalDAGNativeSelectedPostAskObservationV1

func TransferGoalDAGNativeSelectedPostAskJournalV1(ctx context.Context, old *GoalDAGNativeSelectedHotJournalV1, expected GoalDAGNativeSelectedAskHeadV1, d domain.EventDraft) (*GoalDAGNativeSelectedPostAskJournalV1, error) {
	return transferGoalDAGNativeSelectedPostAskJournalV1(ctx, old, expected, d)
}
func (x *GoalDAGNativeSelectedPostAskJournalV1) AppendScopedAttemptExactHeadV1(ctx context.Context, expected GoalDAGNativeSelectedAskHeadV1, d domain.EventDraft) (domain.Event, error) {
	return x.appendScopedAttemptExactHeadV1(ctx, expected, d)
}
func (x *GoalDAGNativeSelectedPostAskJournalV1) LoadExactAttemptV1(ctx context.Context) ([]domain.Event, error) {
	return x.loadExactAttemptV1(ctx)
}
func (x *GoalDAGNativeSelectedPostAskJournalV1) CloseAndObserveAttemptV1(ctx context.Context) (GoalDAGNativeSelectedPostAskObservationV1, error) {
	return x.closeAndObserveAttemptV1(ctx)
}

// ReadColdGoalDAGNativeSelectedAttemptV1 is an immutable factual check of a
// separately observed exact nine-event source, not a latest-head discovery,
// current-parent proof, lease, authority, quiescence, recovery or activation.
// Expired current route evidence remains on disk but never returns confirmation
// through this current-only observation. No fake or reacquired child lease is
// needed for a parent-only post-close check.
func ReadColdGoalDAGNativeSelectedAttemptV1(ctx context.Context, path string, original, current GoalDAGNativeSelectedBirthPinV1, pair [2]domain.Event, route domain.GoalDAGPermissionRouteV1, expected []domain.Event) (out GoalDAGNativeSelectedPostAskObservationV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || !validNativeSelectedBirthObservationPathV1(path) || len(expected) != 9 || !nativeSelectedBirthSameV1(original, current, false) || !nativeSelectedBirthFactsV1(pair, route) || !nativeSelectedBirthCurrentV1(ctx, pair, route) {
		return out, ErrConflict
	}
	for _, ev := range expected {
		if len(ev.Payload) == 0 || len(ev.Payload) > builderTeamMaxEventPayloadV1 {
			return out, ErrConflict
		}
	}
	want := cloneNativeSelectedHotEventsV1(expected)
	if !reflect.DeepEqual(want[:2], pair[:]) {
		return out, ErrConflict
	}
	a := want[8]
	draft := domain.EventDraft{EventID: a.EventID, RunID: a.RunID, WorkspaceHash: a.WorkspaceHash, OccurredAt: a.OccurredAt, Type: a.Type, TurnID: a.TurnID, OperationID: a.OperationID, AttemptID: a.AttemptID, Payload: a.Payload}
	candidate, e := nativeSelectedPostAskAttemptFactsV1(want[:8], route, draft)
	if e != nil || !reflect.DeepEqual(candidate, a) {
		return out, errors.Join(ErrConflict, e)
	}
	retErr = withNativeSelectedBirthNamespaceV1(ctx, filepath.Dir(path), current.Directory, true, func() (err error) {
		before, e := nativeSelectedBirthObserveV1(path, true)
		if e != nil || !nativeSelectedBirthSameV1(before, current, true) || !nativeSelectedBirthSameV1(before, original, false) {
			return errors.Join(ErrConflict, e)
		}
		j, e := OpenBuilderJoinColdV1(ctx, path, before.File)
		if e != nil {
			return e
		}
		defer func() {
			err = errors.Join(err, j.Close())
			after, oe := nativeSelectedBirthObserveV1(path, true)
			if oe != nil || !nativeSelectedBirthSameV1(before, after, true) || !nativeSelectedBirthSameV1(after, current, true) || ctx.Err() != nil || !nativeSelectedBirthCurrentV1(ctx, pair, route) {
				err = errors.Join(err, ErrConflict, oe, ctx.Err())
			}
		}()
		tx, e := j.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, tx.Rollback()) }()
		return nativeSelectedPostAskExactTxV1(ctx, tx, route, want, false)
	})
	if retErr != nil || !nativeSelectedBirthCurrentV1(ctx, pair, route) {
		return out, errors.Join(ErrConflict, retErr)
	}
	return GoalDAGNativeSelectedPostAskObservationV1{Pin: current, Events: want, Attempt: cloneNativeSelectedHotEventV1(a)}, nil
}

// Live transfer observation is strictly stronger than the cold factual API:
// the same original physical child lease remains current before AND after.
func observeNativeSelectedPostAskAttemptV1(ctx context.Context, h *GoalDAGNativeSelectedHotJournalV1, current GoalDAGNativeSelectedBirthPinV1, expect []domain.Event) error {
	if ctx == nil || ctx.Err() != nil || h == nil || h.requireLease == nil || h.requireLease(ctx) != nil || len(expect) != 9 {
		return ErrConflict
	}
	_, e := ReadColdGoalDAGNativeSelectedAttemptV1(ctx, h.path, h.original, current, [2]domain.Event{expect[0], expect[1]}, h.route, expect)
	return errors.Join(e, h.requireLease(ctx))
}

func (x *goalDAGNativeSelectedPostAskJournalV1) closeAndObserveAttemptV1(ctx context.Context) (out goalDAGNativeSelectedPostAskObservationV1, retErr error) {
	if x == nil || x.self != x {
		return out, ErrConflict
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	h := x.hot
	if x.closed || h == nil {
		return out, ErrConflict
	}
	e := x.currentLocked(ctx)
	if !x.confirmed || len(h.events) != 9 {
		e = errors.Join(e, ErrConflict)
	}
	x.closed = true
	h.closed = true
	ce := h.closeResources()
	if e != nil || ce != nil {
		return out, h.hold(errors.Join(e, ce))
	}
	if ctx == nil || ctx.Err() != nil || h.requireLease(ctx) != nil {
		return out, h.hold(ErrConflict)
	}
	current, e := nativeSelectedBirthObserveV1(h.path, true)
	if e != nil || !nativeSelectedBirthSameV1(h.original, current, false) {
		return out, h.hold(errors.Join(ErrConflict, e))
	}
	if e = observeNativeSelectedPostAskAttemptV1(ctx, h, current, h.events); e != nil {
		return out, h.hold(e)
	}
	if h.requireLease(ctx) != nil || !nativeSelectedBirthCurrentV1(ctx, [2]domain.Event{h.events[0], h.events[1]}, h.route) {
		return out, h.hold(ErrConflict)
	}
	return goalDAGNativeSelectedPostAskObservationV1{Pin: current, Events: cloneNativeSelectedHotEventsV1(h.events), Attempt: cloneNativeSelectedHotEventV1(h.events[8])}, nil
}
