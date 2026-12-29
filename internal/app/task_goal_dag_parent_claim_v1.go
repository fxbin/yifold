//go:build darwin || linux

// [INPUT]: exclusively trusted live host authorization for an exact original root.
// [OUTPUT]: one factual native parent claim CAS; no child binding or launch permit.
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type goalDAGParentClaimReviewV1 struct {
	GoalID                                                                             TaskID
	ParentRevision                                                                     uint64
	ParentHead, MandateDigest, GraphDigest, ParentScopeDigest, NodeDigest, ChallengeID string
	Node                                                                               GoalDAGNodeV1
	Deadline                                                                           time.Time
}
type goalDAGParentClaimAuthenticateV1 func(context.Context, goalDAGParentClaimReviewV1) error
type goalDAGParentClaimIntentV1 struct {
	self         *goalDAGParentClaimIntentV1
	used         atomic.Bool
	activation   *goalDAGParentActivationV1
	prior        task.Task
	pin          tasksqlite.GoalDAGParentCapacityPinV1
	child        goalDAGObservedScopeV1
	item         GoalDAGPreviewItemV1
	criterion    contract.AcceptanceCriterion
	review       goalDAGParentClaimReviewV1
	authenticate goalDAGParentClaimAuthenticateV1
}

type goalDAGParentClaimResultV1 struct {
	ReviewOnly, Confirmed bool
	AttemptedRevision     uint64
	AttemptedHead         string
	Current               task.Task
	Claim                 task.GoalDAGParentCapacityClaimViewV1
}

// A factual activation result is not execution authority. Check the exact
// original B206 review/proof independently; only the separate live trusted
// callback below can select a claim. No cold reconstruction as an owner.
func goalDAGParentClaimOriginV1(a *goalDAGParentActivationV1, r goalDAGParentActivationResultV1, current task.Task) error {
	if a == nil || a.self != a || !a.used.Load() || !r.ReviewOnly || !r.Confirmed || r.Current.ID == "" || r.AttemptedRevision != r.Current.Revision {
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(r.Current)
	if e != nil || v.HeadDigest != r.AttemptedHead || v.Sequence != 0 || current.GoalDAGParentAuthority == nil {
		return ErrTaskConflict
	}
	original, e := task.OriginalGoalDAGParentCapacityTaskV1(current)
	if e != nil || !reflect.DeepEqual(original, a.origin) {
		return ErrTaskConflict
	}
	m := r.Current.GoalDAGParentAuthority.Mandate
	if !reflect.DeepEqual(m, current.GoalDAGParentAuthority.Mandate) || m.GraphDigest != a.review.GraphDigest || m.Principal != a.review.Principal || !m.ExpiresAt.Equal(a.review.ExpiresAt) || !reflect.DeepEqual(m.Graph, a.review.Graph) {
		return ErrTaskConflict
	}
	expected, e := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-activation-auth.v1", struct {
		Review     goalDAGParentActivationReviewV1
		ApprovedAt time.Time
	}{a.review, m.ApprovedAt})
	if e != nil || expected != m.ApprovalReceiptDigest {
		return ErrTaskConflict
	}
	return nil
}

// A different already selected child may change its Task/Workflow records
// through its own future native execution, but its original physical resource
// identity cannot drift or alias the selected child. Recheck the whole graph's
// original roots/DB pins rather than only the next selected root.
func goalDAGParentClaimScopePinsV1(a *goalDAGParentActivationV1) error {
	if a == nil || a.self != a || len(a.children) != len(a.review.Graph.Nodes) || a.parent.recheck() != nil {
		return ErrTaskConflict
	}
	scopes := []goalDAGObservedScopeV1{a.parent}
	for _, child := range a.children {
		if e := child.recheck(); e != nil {
			return e
		}
		for _, prior := range scopes {
			if e := goalDAGDisjointV1(prior, child); e != nil {
				return e
			}
		}
		scopes = append(scopes, child)
	}
	return nil
}

func goalDAGParentClaimFreshChildV1(ctx context.Context, s Service, child goalDAGObservedScopeV1, item GoalDAGPreviewItemV1, criterion contract.AcceptanceCriterion, node GoalDAGNodeV1) error {
	if e := s.recheckGoalDAGClaimNodeV1(ctx, child, item, criterion, node); e != nil {
		return e
	}
	if e := goalDAGAttachmentChildHistoryClearV1(ctx, child); e != nil {
		return e
	}
	if e := goalDAGAttachmentNoJournalV1(child); e != nil {
		return e
	}
	return child.recheck()
}

// Shared opt-in is never downgraded. P0 handles only the actual bound genesis
// ledger and proves every reviewed original participant not-created through
// its selected physical child Task/Workflow/no-Journal scope. Non-genesis
// requires a later native live Journal resolver; no caller-supplied source.
func goalDAGParentClaimSharedV1(ctx context.Context, s Service, a *goalDAGParentActivationV1, current task.Task) error {
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil {
		return e
	}
	name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(current.ID), a.parent.physical)
	if e != nil {
		return e
	}
	path := filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), name)
	if v.SharedOutput == nil {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if _, e = os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
				return ErrTaskConflict
			}
		}
		return nil
	}
	sh := v.SharedOutput
	if !sh.Issued || sh.Breached || sh.Pin == nil || sh.Head == nil || sh.Head.Sequence != 0 || sh.ReservedRequests != 0 || sh.PendingRequests != 0 {
		return ErrTaskConflict
	}
	var mandate *task.GoalDAGParentSharedOutputMandateV1
	for _, event := range current.GoalDAGParentAuthority.Events {
		if event.Kind == task.GoalDAGParentSharedOutputIssueV1 && event.SharedOutput != nil {
			mandate = event.SharedOutput.Mandate
		}
	}
	if mandate == nil || mandate.Digest != sh.MandateDigest || !time.Now().Before(mandate.ExpiresAt) {
		return ErrTaskConflict
	}
	genesis, e := contract.SharedModelOutputGenesisHeadV1(mandate.Review)
	if e != nil || genesis != *sh.Head {
		return ErrTaskConflict
	}
	pin := workflowsqlite.SharedModelOutputLedgerPinV1{Device: sh.Pin.Device, Inode: sh.Pin.Inode, DirectoryDevice: sh.Pin.DirectoryDevice, DirectoryInode: sh.Pin.DirectoryInode, ParentTaskID: string(sh.Pin.ParentTaskID), ScopeKey: sh.Pin.ScopeKey, ReviewDigest: sh.Pin.ReviewDigest}
	reader := func(c context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
		if e := a.recheckChildren(c, s); e != nil {
			return nil, e
		}
		for _, child := range a.children {
			if e := goalDAGAttachmentChildHistoryClearV1(c, child); e != nil {
				return nil, e
			}
			if e := goalDAGAttachmentNoJournalV1(child); e != nil {
				return nil, e
			}
		}
		var sources []workflowsqlite.SharedModelOutputLedgerSourceV1
		for _, member := range mandate.Members {
			node, ok := goalDAGFindNodeV1(a.review.Graph, member.TaskID)
			if !ok {
				return nil, ErrTaskConflict
			}
			sources = append(sources, workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: member.ParticipantID, PhysicalScopeDigest: node.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1})
		}
		return sources, c.Err()
	}
	read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, path, pin, string(current.ID), mandate.Review, *sh.Head, reader)
	if e != nil || read.Snapshot.Head != *sh.Head || len(read.Events) != 0 {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// The pre-roster native private callback route is deliberately not a B213b
// scope broker. A durable selected roster must use the separately authenticated
// original owner and exact current ledger gates, never this old callback.
func rejectLegacyNativeScopeClaimV1(current task.Task) error {
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil || v.NativeScope != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

func (s Service) newGoalDAGParentClaimIntentV1(ctx context.Context, a *goalDAGParentActivationV1, genesis goalDAGParentActivationResultV1, revision uint64, head string, item GoalDAGPreviewItemV1, authenticate goalDAGParentClaimAuthenticateV1) (*goalDAGParentClaimIntentV1, error) {
	if ctx == nil || ctx.Err() != nil || a == nil || a.self != a || !a.used.Load() || authenticate == nil || revision == 0 || !validResidentDigest(head) {
		return nil, ErrTaskConflict
	}
	if e := a.pristineExternal(ctx); e != nil {
		return nil, e
	}
	if e := goalDAGParentClaimScopePinsV1(a); e != nil {
		return nil, e
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		return nil, e
	}
	current, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, pin, a.origin.ID, revision, head)
	if e != nil {
		return nil, e
	}
	if e = goalDAGParentClaimOriginV1(a, genesis, current); e != nil {
		return nil, e
	}
	if e = rejectLegacyNativeScopeClaimV1(current); e != nil {
		return nil, e
	}
	m := current.GoalDAGParentAuthority.Mandate
	n, ok := goalDAGFindNodeV1(m.Graph, item.TaskID)
	if !ok || len(n.DependsOn) != 0 || len(item.DependsOn) != 0 || n.Plan != item.Plan || n.GoalCriterionID != item.GoalCriterionID {
		return nil, ErrTaskConflict
	}
	d, e := n.Digest()
	if e != nil {
		return nil, e
	}
	var child goalDAGObservedScopeV1
	for i, original := range a.items {
		if original.TaskID == item.TaskID {
			if original.Scope.Workspace != item.Scope.Workspace || original.Scope.StateDir != item.Scope.StateDir || original.Scope.Config.Fingerprint() != item.Scope.Config.Fingerprint() {
				return nil, ErrTaskConflict
			}
			child = a.children[i]
			break
		}
	}
	if child.hash == "" || goalDAGDisjointV1(a.parent, child) != nil {
		return nil, ErrTaskConflict
	}
	acceptance, structured, e := a.origin.Definition.Contract()
	if e != nil || !structured || acceptance.Digest != m.Graph.AcceptanceDigest {
		return nil, ErrTaskConflict
	}
	var c contract.AcceptanceCriterion
	for _, row := range acceptance.Criteria {
		if row.ID == n.GoalCriterionID && row.Required {
			c = row
		}
	}
	if c.ID == "" {
		return nil, ErrTaskConflict
	}
	// Reuse domain admission now; repeat the exact current row under lock later.
	if _, e = task.AdvanceGoalDAGParentCapacityV1(current, head, task.GoalDAGParentCapacityClaimV1, item.TaskID, nil, time.Now().UTC()); e != nil {
		return nil, e
	}
	if e = goalDAGParentClaimFreshChildV1(ctx, s, child, item, c, n); e != nil {
		return nil, e
	}
	if e = goalDAGParentClaimSharedV1(ctx, s, a, current); e != nil {
		return nil, e
	}
	challenge, e := scopedPermissionRandomV1("goal_claim_")
	if e != nil {
		return nil, e
	}
	deadline := time.Now().UTC().Add(task.GoalDAGParentCapacityMaxActivationDelayV1)
	if m.ExpiresAt.Before(deadline) {
		deadline = m.ExpiresAt
	}
	i := &goalDAGParentClaimIntentV1{activation: a, prior: current, pin: pin, child: child, item: item, criterion: c, authenticate: authenticate, review: goalDAGParentClaimReviewV1{GoalID: current.ID, ParentRevision: revision, ParentHead: head, MandateDigest: m.MandateDigest, GraphDigest: m.GraphDigest, ParentScopeDigest: a.parent.physical, NodeDigest: d, ChallengeID: challenge, Node: n, Deadline: deadline}}
	i.self = i
	return i, nil
}
func (i *goalDAGParentClaimIntentV1) presentation() (goalDAGParentClaimReviewV1, error) {
	if i == nil || i.self != i || i.used.Load() {
		return goalDAGParentClaimReviewV1{}, ErrTaskConflict
	}
	return i.review, nil // root node has no dependency slice content
}

func (s Service) claimGoalDAGParentRootV1(ctx context.Context, i *goalDAGParentClaimIntentV1, challenge, head string) (out goalDAGParentClaimResultV1, err error) {
	out.ReviewOnly = true
	if ctx == nil || ctx.Err() != nil || i == nil || i.self != i || i.authenticate == nil || challenge != i.review.ChallengeID || head != i.review.ParentHead || !i.used.CompareAndSwap(false, true) || !time.Now().Before(i.review.Deadline) {
		return out, ErrTaskConflict
	}
	// A static intent may have become stale while a durable roster was selected.
	// Resolve the exact current original row before invoking any old callback.
	observed, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.pin, i.review.GoalID, i.review.ParentRevision, head)
	if e != nil || !reflect.DeepEqual(observed, i.prior) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = rejectLegacyNativeScopeClaimV1(observed); e != nil {
		return out, e
	}
	authCtx, cancel := context.WithDeadline(ctx, i.review.Deadline)
	defer cancel()
	if e := i.authenticate(authCtx, i.review); e != nil || authCtx.Err() != nil {
		return out, errors.Join(ErrTaskConflict, e, authCtx.Err())
	}
	a := i.activation
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return out, e
	}
	defer func() {
		if le := lease.Release(); le != nil {
			out.Confirmed = false
			out.Current = task.Task{}
			out.Claim = task.GoalDAGParentCapacityClaimViewV1{}
			err = errors.Join(err, le)
			if out.AttemptedRevision != 0 {
				err = errors.Join(err, tasksqlite.ErrGoalDAGParentCapacityCommitUnconfirmedV1)
			}
		}
	}()
	prior, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(authCtx, i.pin, i.review.GoalID, i.review.ParentRevision, head)
	if e != nil || !reflect.DeepEqual(prior, i.prior) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = rejectLegacyNativeScopeClaimV1(prior); e != nil {
		return out, e
	}
	if e = a.pristineExternal(authCtx); e != nil {
		return out, e
	}
	if e = goalDAGParentClaimScopePinsV1(a); e != nil {
		return out, e
	}
	if e = goalDAGParentClaimFreshChildV1(authCtx, s, i.child, i.item, i.criterion, i.review.Node); e != nil {
		return out, e
	}
	if e = goalDAGParentClaimSharedV1(authCtx, s, a, prior); e != nil {
		return out, e
	}
	if e = goalDAGParentClaimScopePinsV1(a); e != nil {
		return out, e
	}
	if e = lease.RequireExistingPinned(lp, a.locker); e != nil {
		return out, e
	}
	next, e := task.AdvanceGoalDAGParentCapacityV1(prior, head, task.GoalDAGParentCapacityClaimV1, i.item.TaskID, nil, time.Now().UTC())
	if e != nil {
		return out, e
	}
	r, e := tasksqlite.CommitGoalDAGParentCapacityV1(authCtx, i.pin, prior, next)
	return s.confirmGoalDAGParentClaimV1(authCtx, i, lease, next, r, e)
}
func (s Service) confirmGoalDAGParentClaimV1(ctx context.Context, i *goalDAGParentClaimIntentV1, lease *lock.Lock, next task.Task, r tasksqlite.GoalDAGParentCapacityCommitV1, commitErr error) (goalDAGParentClaimResultV1, error) {
	out := goalDAGParentClaimResultV1{ReviewOnly: true, AttemptedRevision: r.AttemptedRevision, AttemptedHead: r.AttemptedHead}
	hold := func(e error) (goalDAGParentClaimResultV1, error) {
		return out, errors.Join(tasksqlite.ErrGoalDAGParentCapacityCommitUnconfirmedV1, e)
	}
	if commitErr != nil || !r.Confirmed {
		if r.AttemptedRevision != 0 || r.AttemptedHead != "" {
			return hold(commitErr)
		}
		return out, errors.Join(ErrTaskConflict, commitErr)
	}
	if ctx == nil || i == nil || i.self != i || !i.used.Load() || !reflect.DeepEqual(r.Current, next) {
		return hold(ErrTaskConflict)
	}
	if e := rejectLegacyNativeScopeClaimV1(next); e != nil {
		return hold(e)
	}
	a := i.activation
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	if e := lease.RequireExistingPinned(lp, a.locker); e != nil {
		return hold(e)
	}
	if e := a.pristineExternal(ctx); e != nil {
		return hold(e)
	}
	if e := goalDAGParentClaimScopePinsV1(a); e != nil {
		return hold(e)
	}
	if e := goalDAGParentClaimFreshChildV1(ctx, s, i.child, i.item, i.criterion, i.review.Node); e != nil {
		return hold(e)
	}
	if e := goalDAGParentClaimSharedV1(ctx, s, a, next); e != nil {
		return hold(e)
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.pin, next.ID, next.Revision, r.AttemptedHead)
	if e != nil || !reflect.DeepEqual(cold, next) {
		return hold(errors.Join(ErrTaskConflict, e))
	}
	v, e := task.ReadGoalDAGParentCapacityV1(cold)
	if e != nil || v.HeadDigest != r.AttemptedHead || v.Sequence == 0 {
		return hold(ErrTaskConflict)
	}
	event := cold.GoalDAGParentAuthority.Events[len(cold.GoalDAGParentAuthority.Events)-1]
	if event.Kind != task.GoalDAGParentCapacityClaimV1 || event.TaskID != i.item.TaskID || event.PreviousHash != i.review.ParentHead || event.NodeDigest != i.review.NodeDigest || event.EventHash != v.HeadDigest {
		return hold(ErrTaskConflict)
	}
	for _, c := range v.Claims {
		if c.TaskID == i.item.TaskID && c.ClaimDigest == event.ClaimDigest && c.NodeDigest == i.review.NodeDigest && c.PhysicalScopeDigest == i.review.Node.PhysicalScopeDigest && c.MaxModelRequests == i.review.Node.MaxModelRequests && !c.Parked {
			if e = goalDAGParentClaimScopePinsV1(a); e != nil {
				return hold(e)
			}
			if e = lease.RequireExistingPinned(lp, a.locker); e != nil {
				return hold(e)
			}
			if ctx.Err() != nil || !time.Now().Before(i.review.Deadline) {
				return hold(ErrTaskConflict)
			}
			out.Confirmed, out.Current, out.Claim = true, cold, c
			return out, nil
		}
	}
	return hold(ErrTaskConflict)
}
