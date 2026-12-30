//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Private original live owner review. This is not exposed through any public
// route, and its factual result is never a reusable Worker permission.
type goalDAGNativeWindowScopeReviewV2 struct {
	Roster                                                                  task.GoalDAGNativeWindowSelectedRosterV2
	Review                                                                  contract.ScopedPermissionReviewV1
	ReviewDigest, PresentationDigest, ChallengeID                           string
	ParentHead, ParentMandate, Principal, OwnerScopeDigest, PrincipalDigest string
	ParentRevision                                                          uint64
	AuthenticationDeadline                                                  time.Time
}
type goalDAGNativeWindowScopeAuthenticateV2 func(context.Context, goalDAGNativeWindowScopeReviewV2) error
type goalDAGNativeWindowScopeCheckpointV2 func(string) error

const (
	goalDAGWindowAfterIssueV2   = "window_issue_confirmed"
	goalDAGWindowAfterGenesisV2 = "window_genesis_confirmed"
	goalDAGWindowAfterBindV2    = "window_bind_confirmed"
)

var errGoalDAGNativeWindowScopeHoldV2 = errors.New("original native window scope retained; no retry or child authority")

type goalDAGNativeWindowScopeIntentV2 struct {
	self                  *goalDAGNativeWindowScopeIntentV2
	used                  atomic.Bool
	activation            *goalDAGParentActivationV1
	genesis               goalDAGParentActivationResultV1
	prior                 task.Task
	parentPin             tasksqlite.GoalDAGParentCapacityPinV1
	review                goalDAGNativeWindowScopeReviewV2
	auth                  goalDAGNativeWindowScopeAuthenticateV2
	deadline              time.Time
	path, sharedName, key string
	leaves                map[task.ID]goalDAGParentScopedLeafObservationV1
}
type goalDAGNativeWindowScopeOutcomeV2 struct {
	ReviewOnly, Complete, IssueConfirmed, GenesisConfirmed, BindConfirmed bool
	Phase                                                                 string
	IssueAttemptedRevision, BindAttemptedRevision                         uint64
	IssueAttemptedHead, BindAttemptedHead                                 string
	Current                                                               task.Task
	LedgerPin                                                             workflowsqlite.ScopedPermissionLedgerPinV1
	LedgerHead                                                            contract.ScopedPermissionHeadV1
}

func windowScopeCloneV2[T any](v T) (T, error) {
	var out T
	b, e := json.Marshal(v)
	if e != nil {
		return out, e
	}
	e = json.Unmarshal(b, &out)
	return out, e
}
func (r goalDAGNativeWindowScopeReviewV2) digestV2() (string, error) {
	r.PresentationDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-local-scope-review.v2", r)
}
func (i *goalDAGNativeWindowScopeIntentV2) reviewExactV2() bool {
	if i == nil || i.self != i {
		return false
	}
	d, e := i.review.digestV2()
	rd, re := i.review.Review.ReviewDigest()
	if e != nil || re != nil || d != i.review.PresentationDigest || rd != i.review.ReviewDigest || !i.deadline.UTC().Equal(i.review.AuthenticationDeadline) || i.review.ParentRevision != i.prior.Revision || i.activation == nil {
		return false
	}
	current, ce := task.PreviewGoalDAGNativeWindowSelectedRosterV2(i.prior, i.review.ParentHead, i.review.Review.IssuedAt)
	if ce != nil || !reflect.DeepEqual(current, i.review.Roster) || current.MandateDigest != i.review.ParentMandate || current.Principal != i.review.Principal {
		return false
	}
	f, fe := task.PreviewGoalDAGNativeWindowScopeFeasibilityV2(i.prior, i.review.ParentHead, current, i.review.Review.Budget, i.review.Review.IssuedAt, i.review.Review.ExpiresAt)
	return fe == nil && i.review.Review.ScopeKind == f.ScopeKind && i.review.Review.ScopeID == f.ScopeID && i.review.Review.ScopeRevision == f.ScopeRevision && i.review.Review.ScopeAnchorDigest == f.ScopeAnchorDigest && reflect.DeepEqual(i.review.Review.Subjects, f.Subjects) && reflect.DeepEqual(i.review.Review.PatchRoots, f.PatchRoots) && len(i.review.Review.Programs) == 0 && i.review.Review.Mode == contract.ScopedPermissionSmartV1
}
func (i *goalDAGNativeWindowScopeIntentV2) presentation() (goalDAGNativeWindowScopeReviewV2, error) {
	if i == nil || i.self != i || i.used.Load() || !i.reviewExactV2() {
		return goalDAGNativeWindowScopeReviewV2{}, ErrTaskConflict
	}
	return windowScopeCloneV2(i.review)
}

// Exact existing original same-parent namespace. The alternate budget slot
// is absent throughout; case aliases and every sidecar hold, no cleanup.
func (i *goalDAGNativeWindowScopeIntentV2) namespaceV2(ctx context.Context, present bool) (err error) {
	if i == nil || i.self != i || ctx == nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	a := i.activation
	if a.parent.recheck() != nil {
		return ErrTaskConflict
	}
	dirs, e := goalDAGScopedParentDirsV1(a.parent)
	if e != nil || !goalDAGScopedSamePinsV1(a.dirs, dirs) {
		return ErrTaskConflict
	}
	dir := filepath.Dir(a.parent.scope.databasePath(a.parent.hash))
	if filepath.Dir(i.path) != dir || filepath.Base(i.sharedName) != i.sharedName {
		return ErrTaskConflict
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	check := func() error {
		info, e := root.Stat(".")
		if e != nil || !sameExperienceFileV1(info, dirs[2]) {
			return ErrTaskConflict
		}
		f, e := root.Open(".")
		if e != nil {
			return e
		}
		rows, re := f.ReadDir(4097)
		ce := f.Close()
		if ce != nil || re != nil && !errors.Is(re, io.EOF) || len(rows) > 4096 {
			return ErrTaskConflict
		}
		selected := filepath.Base(i.path)
		targets := map[string]bool{}
		for _, name := range []string{selected, i.sharedName} {
			for _, s := range []string{"", "-wal", "-shm", "-journal"} {
				targets[name+s] = false
			}
		}
		for _, row := range rows {
			for n := range targets {
				if strings.EqualFold(row.Name(), n) {
					if row.Name() != n || targets[n] {
						return ErrTaskConflict
					}
					targets[n] = true
				}
			}
		}
		for name, found := range targets {
			st, e := root.Lstat(name)
			if name == selected && present {
				if !found || e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
					return ErrTaskConflict
				}
			} else if found || !errors.Is(e, os.ErrNotExist) {
				return ErrTaskConflict
			}
		}
		return ctx.Err()
	}
	if check() != nil {
		return ErrTaskConflict
	}
	current, e := goalDAGScopedParentDirsV1(a.parent)
	if e != nil || !goalDAGScopedSamePinsV1(a.dirs, current) || a.parent.recheck() != nil || check() != nil {
		return ErrTaskConflict
	}
	return ctx.Err()
}

// Reobserve all original child scopes, saved definitions and absence of
// child execution. Only selected Worker literal leaves are inspected.
func (i *goalDAGNativeWindowScopeIntentV2) childrenV2(ctx context.Context, s Service, capture bool) error {
	a := i.activation
	if ctx == nil || ctx.Err() != nil || a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || a.recheckChildren(ctx, s) != nil {
		return ErrTaskConflict
	}
	selected := map[task.ID]map[string]task.GoalDAGParentNativeMemberV1{}
	for _, x := range i.review.Roster.Members {
		m := x.Member
		id := task.ID(m.Subject.TaskID)
		if selected[id] == nil {
			selected[id] = map[string]task.GoalDAGParentNativeMemberV1{}
		}
		if _, ok := selected[id][m.Subject.Role]; ok {
			return ErrTaskConflict
		}
		selected[id][m.Subject.Role] = m
	}
	seen := 0
	for j, item := range a.items {
		child := a.children[j]
		if goalDAGAttachmentChildHistoryClearV1(ctx, child) != nil || goalDAGAttachmentNoJournalV1(child) != nil || child.recheck() != nil {
			return ErrTaskConflict
		}
		roles, ok := selected[item.TaskID]
		if !ok {
			continue
		}
		seen++
		node, ok := goalDAGFindNodeV1(a.review.Graph, item.TaskID)
		if !ok {
			return ErrTaskConflict
		}
		w, wok := roles["worker"]
		r, rok := roles["reviewer"]
		if !wok || !rok || len(roles) != 2 || w.PatchLeaf == nil || r.PatchLeaf != nil {
			return ErrTaskConflict
		}
		facts, e := goalDAGNativeBudgetRoleCoordinatesV1(ctx, child, node)
		if e != nil || facts.workerConfig != w.Subject.ConfigFingerprint || facts.workerManifest != w.Subject.ToolManifestDigest || facts.workerCap != w.MaxModelRequests || facts.reviewConfig != r.Subject.ConfigFingerprint || facts.reviewManifest != r.Subject.ToolManifestDigest || facts.reviewCap != r.MaxModelRequests {
			return ErrTaskConflict
		}
		leaf, e := goalDAGParentScopedLeafV1(ctx, child, *w.PatchLeaf)
		if e != nil {
			return e
		}
		if capture {
			i.leaves[item.TaskID] = leaf
		} else if before, ok := i.leaves[item.TaskID]; !ok || !goalDAGParentScopedSameLeafV1(before, leaf) {
			return ErrTaskConflict
		}
	}
	if seen != len(selected) || len(i.leaves) != len(selected) {
		return ErrTaskConflict
	}
	return ctx.Err()
}
func (i *goalDAGNativeWindowScopeIntentV2) exactRowV2(ctx context.Context, s Service, lease *lock.Lock, row task.Task, present bool) error {
	if i == nil || !i.reviewExactV2() || ctx == nil || ctx.Err() != nil || !time.Now().Before(i.deadline) {
		return ErrTaskConflict
	}
	a := i.activation
	owner, oe := canonicaljson.Fingerprint("yifold-scoped-permission-local-owner-scope-v1", struct {
		Physical string
		UID      uint64
	}{a.parent.physical, uint64(os.Geteuid())})
	principal, pe := canonicaljson.Fingerprint("yifold-scoped-permission-local-principal-v1", uint64(os.Geteuid()))
	name, ne := goalDAGParentSelectionSlotV1(a, true)
	shared, se := goalDAGParentSelectionSlotV1(a, false)
	key, ke := canonicaljson.Fingerprint("yifold-scoped-permission-owner-scope-v1", struct{ Owner, Kind, ID string }{owner, "goal", string(i.prior.ID)})
	if oe != nil || pe != nil || ne != nil || se != nil || ke != nil || owner != i.review.OwnerScopeDigest || principal != i.review.PrincipalDigest || key != i.key || name != filepath.Base(i.path) || shared != i.sharedName {
		return ErrTaskConflict
	}
	if goalDAGParentClaimOriginV1(a, i.genesis, row) != nil || i.namespaceV2(ctx, present) != nil || i.childrenV2(ctx, s, false) != nil {
		return ErrTaskConflict
	}
	if lease != nil && lease.RequireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) != nil {
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || row.GoalDAGParentAuthority == nil || len(row.GoalDAGParentAuthority.Events) < len(i.prior.GoalDAGParentAuthority.Events) || !reflect.DeepEqual(row.GoalDAGParentAuthority.Events[:len(i.prior.GoalDAGParentAuthority.Events)], i.prior.GoalDAGParentAuthority.Events) {
		return ErrTaskConflict
	}
	got, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(got, row) || i.namespaceV2(ctx, present) != nil || i.childrenV2(ctx, s, false) != nil {
		return ErrTaskConflict
	}
	if lease != nil && lease.RequireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) != nil {
		return ErrTaskConflict
	}
	return ctx.Err()
}

func (s Service) newGoalDAGNativeWindowScopeIntentV2(ctx context.Context, a *goalDAGParentActivationV1, genesis goalDAGParentActivationResultV1, current task.Task, budget contract.ScopedPermissionBudgetV1, ttl time.Duration, auth goalDAGNativeWindowScopeAuthenticateV2) (*goalDAGNativeWindowScopeIntentV2, error) {
	if ctx == nil || ctx.Err() != nil || a == nil || auth == nil || ttl <= 0 || ttl > contract.ScopedPermissionMaxLifetimeV1 || goalDAGParentClaimOriginV1(a, genesis, current) != nil {
		return nil, ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil || v.WindowScopeIssueV2 != nil || v.WindowScopeBindV2 != nil {
		return nil, ErrTaskConflict
	}
	now := time.Now()
	r, e := task.PreviewGoalDAGNativeWindowSelectedRosterV2(current, v.HeadDigest, now.UTC())
	if e != nil {
		return nil, e
	}
	f, e := task.PreviewGoalDAGNativeWindowScopeFeasibilityV2(current, v.HeadDigest, r, budget, now.UTC(), now.Add(ttl).UTC())
	if e != nil {
		return nil, e
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: f.ScopeKind, ScopeID: f.ScopeID, ScopeRevision: f.ScopeRevision, ScopeAnchorDigest: f.ScopeAnchorDigest, IssuedAt: f.IssuedAt, ExpiresAt: f.ExpiresAt, Subjects: f.Subjects, PatchRoots: f.PatchRoots, Budget: budget}
	rd, e := review.ReviewDigest()
	if e != nil {
		return nil, e
	}
	owner, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-owner-scope-v1", struct {
		Physical string
		UID      uint64
	}{a.parent.physical, uint64(os.Geteuid())})
	if e != nil {
		return nil, e
	}
	principal, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-principal-v1", uint64(os.Geteuid()))
	if e != nil {
		return nil, e
	}
	key, e := canonicaljson.Fingerprint("yifold-scoped-permission-owner-scope-v1", struct{ Owner, Kind, ID string }{owner, "goal", string(current.ID)})
	if e != nil {
		return nil, e
	}
	name, e := goalDAGParentSelectionSlotV1(a, true)
	if e != nil || name != "scoped-permission-v1-"+strings.TrimPrefix(key, "sha256:")+".db" {
		return nil, ErrTaskConflict
	}
	shared, e := goalDAGParentSelectionSlotV1(a, false)
	if e != nil || shared == name {
		return nil, ErrTaskConflict
	}
	challenge, e := scopedPermissionRandomV1("window_scope_")
	if e != nil {
		return nil, e
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		return nil, e
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, pin, current.ID, current.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, current) {
		return nil, ErrTaskConflict
	}
	genesis, e = windowScopeCloneV2(genesis)
	if e != nil {
		return nil, e
	}
	deadline := now.Add(min(ttl, task.GoalDAGParentCapacityMaxActivationDelayV1))
	i := &goalDAGNativeWindowScopeIntentV2{activation: a, genesis: genesis, prior: cold, parentPin: pin, auth: auth, deadline: deadline, path: filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), name), sharedName: shared, key: key, leaves: map[task.ID]goalDAGParentScopedLeafObservationV1{}, review: goalDAGNativeWindowScopeReviewV2{Roster: r, Review: review, ReviewDigest: rd, ChallengeID: challenge, ParentHead: v.HeadDigest, ParentMandate: r.MandateDigest, Principal: r.Principal, OwnerScopeDigest: owner, PrincipalDigest: principal, ParentRevision: current.Revision, AuthenticationDeadline: deadline.UTC()}}
	i.self = i
	i.review.PresentationDigest, e = i.review.digestV2()
	if e != nil || i.namespaceV2(ctx, false) != nil || i.childrenV2(ctx, s, true) != nil || i.exactRowV2(ctx, s, nil, cold, false) != nil {
		return nil, ErrTaskConflict
	}
	return i, nil
}

func (i *goalDAGNativeWindowScopeIntentV2) ledgerExactV2(ctx context.Context, g contract.ScopedPermissionGrantV1, p workflowsqlite.ScopedPermissionLedgerPinV1, h contract.ScopedPermissionHeadV1) bool {
	a := i.activation
	dirs, e := goalDAGScopedParentDirsV1(a.parent)
	if e != nil || !goalDAGScopedSamePinsV1(a.dirs, dirs) || i.namespaceV2(ctx, true) != nil {
		return false
	}
	st, ok := dirs[2].Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != p.DirectoryDevice || uint64(st.Ino) != p.DirectoryInode || p.ScopeKey != i.key {
		return false
	}
	read, e := workflowsqlite.ReadScopedPermissionLedgerV1(ctx, i.path, p, g, h)
	return e == nil && reflect.DeepEqual(read.Grant, g) && len(read.Events) == 0 && read.Snapshot.Head == h && read.Snapshot.Usage == (contract.ScopedPermissionUsageV1{}) && g.Review.ActiveAt(time.Now().UTC()) && i.namespaceV2(ctx, true) == nil
}

// The challenge authenticates once before acquiring the original parent
// lease; subsequent original issue/one genesis/bind stay inside the exact
// same invocation. Any uncertainty stops without retry or cold adoption.
func (s Service) issueGoalDAGNativeWindowScopeV2(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2, challenge, digest string, checkpoint goalDAGNativeWindowScopeCheckpointV2) (goalDAGNativeWindowScopeOutcomeV2, error) {
	return s.issueGoalDAGNativeWindowScopeInlineV2(ctx, i, challenge, digest, checkpoint, nil)
}

func (s Service) issueGoalDAGNativeWindowScopeInlineV2(ctx context.Context, i *goalDAGNativeWindowScopeIntentV2, challenge, digest string, checkpoint goalDAGNativeWindowScopeCheckpointV2, prepare *goalDAGNativeWindowPrepareRequestV2) (out goalDAGNativeWindowScopeOutcomeV2, retErr error) {
	out.ReviewOnly = true
	out.Phase = "preflight_hold"
	hold := func(e error) (goalDAGNativeWindowScopeOutcomeV2, error) {
		return out, errors.Join(errGoalDAGNativeWindowScopeHoldV2, e)
	}
	if ctx == nil || ctx.Err() != nil || i == nil || !i.reviewExactV2() || challenge != i.review.ChallengeID || digest != i.review.PresentationDigest || prepare != nil && !prepare.beforeIssue(ctx, i) || !i.used.CompareAndSwap(false, true) || !time.Now().Before(i.deadline) {
		return hold(ErrTaskConflict)
	}
	ac, cancel := context.WithDeadline(ctx, i.deadline)
	defer cancel()
	if i.exactRowV2(ac, s, nil, i.prior, false) != nil {
		return hold(ErrTaskConflict)
	}
	frozen, e := windowScopeCloneV2(i.review)
	if e != nil {
		return hold(e)
	}
	r, e := windowScopeCloneV2(frozen)
	if e != nil {
		return hold(e)
	}
	if e = i.auth(ac, r); e != nil || ac.Err() != nil || !time.Now().Before(i.deadline) || !reflect.DeepEqual(i.review, frozen) || digest != frozen.PresentationDigest || !i.reviewExactV2() {
		return hold(errors.Join(e, ac.Err(), ErrTaskConflict))
	}
	approved := time.Now().UTC()
	gid, e := scopedPermissionRandomV1("grant_")
	if e != nil {
		return hold(e)
	}
	cid, e := scopedPermissionRandomV1("consent_")
	if e != nil {
		return hold(e)
	}
	proof, e := canonicaljson.Fingerprint("yifold.goal-dag.native-window-local-scope-auth.v2", struct {
		Review             goalDAGNativeWindowScopeReviewV2
		GrantID, ConsentID string
		ApprovedAt         time.Time
	}{frozen, gid, cid, approved})
	if e != nil {
		return hold(e)
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: gid, OwnerScopeDigest: frozen.OwnerScopeDigest, PrincipalDigest: frozen.PrincipalDigest, Review: frozen.Review, ReviewDigest: frozen.ReviewDigest, ConsentID: cid, ConsentProofDigest: proof, ApprovedAt: approved}
	key, e := g.ScopeKey()
	name, ne := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
	if e != nil || ne != nil || key != i.key || name != filepath.Base(i.path) {
		return hold(ErrTaskConflict)
	}
	a := i.activation
	l, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
	if e != nil {
		return hold(e)
	}
	defer func() {
		if l != nil {
			if e := l.Release(); e != nil {
				out.Complete = false
				retErr = errors.Join(retErr, errGoalDAGNativeWindowScopeHoldV2, e)
			}
		}
	}()
	if i.exactRowV2(ac, s, l, i.prior, false) != nil {
		return hold(ErrTaskConflict)
	}
	at := time.Now().UTC()
	issue, e := task.PreviewGoalDAGNativeWindowScopeIssueV2(i.prior, i.review.ParentHead, g, at)
	if e != nil {
		return hold(e)
	}
	next, e := task.RecordGoalDAGNativeWindowScopeIssueIntentV2(i.prior, i.review.ParentHead, issue, at)
	if e != nil {
		return hold(e)
	}
	ir, e := tasksqlite.CommitGoalDAGNativeWindowScopeIssueIntentV2(ac, i.parentPin, i.prior, next)
	out.IssueAttemptedRevision, out.IssueAttemptedHead = ir.AttemptedRevision, ir.AttemptedHead
	if e != nil || !ir.Confirmed || !reflect.DeepEqual(ir.Current, next) {
		out.Phase = "issue_hold"
		return hold(e)
	}
	out.IssueConfirmed = true
	out.Current = ir.Current
	out.Phase = goalDAGWindowAfterIssueV2
	if i.exactRowV2(ac, s, l, ir.Current, false) != nil {
		return hold(ErrTaskConflict)
	}
	if checkpoint != nil {
		if e = checkpoint(goalDAGWindowAfterIssueV2); e != nil {
			return hold(e)
		}
	}
	if i.exactRowV2(ac, s, l, ir.Current, false) != nil {
		return hold(ErrTaskConflict)
	}
	p, h, e := workflowsqlite.CreateScopedPermissionLedgerV1(ac, i.path, g)
	out.LedgerPin, out.LedgerHead = p, h
	if e != nil {
		out.Phase = "genesis_hold"
		return hold(e)
	}
	if !i.ledgerExactV2(ac, g, p, h) || i.exactRowV2(ac, s, l, ir.Current, true) != nil {
		return hold(ErrTaskConflict)
	}
	out.GenesisConfirmed = true
	out.Phase = goalDAGWindowAfterGenesisV2
	if checkpoint != nil {
		if e = checkpoint(goalDAGWindowAfterGenesisV2); e != nil {
			return hold(e)
		}
	}
	if !i.ledgerExactV2(ac, g, p, h) || i.exactRowV2(ac, s, l, ir.Current, true) != nil {
		return hold(ErrTaskConflict)
	}
	pin := task.GoalDAGParentScopedPermissionPinV1{Device: p.Device, Inode: p.Inode, DirectoryDevice: p.DirectoryDevice, DirectoryInode: p.DirectoryInode, ScopeKey: p.ScopeKey, GrantDigest: p.GrantDigest}
	at = time.Now().UTC()
	b, e := task.PreviewGoalDAGNativeWindowScopeBindV2(ir.Current, ir.AttemptedHead, pin, h, at)
	if e != nil {
		return hold(e)
	}
	bound, e := task.BindGoalDAGNativeWindowScopeGenesisV2(ir.Current, ir.AttemptedHead, b, at)
	if e != nil {
		return hold(e)
	}
	br, e := tasksqlite.CommitGoalDAGNativeWindowScopeBindV2(ac, i.parentPin, ir.Current, bound)
	out.BindAttemptedRevision, out.BindAttemptedHead = br.AttemptedRevision, br.AttemptedHead
	if e != nil || !br.Confirmed || !reflect.DeepEqual(br.Current, bound) {
		out.Phase = "bind_hold"
		return hold(e)
	}
	out.BindConfirmed = true
	out.Current = br.Current
	out.Phase = goalDAGWindowAfterBindV2
	if checkpoint != nil {
		if e = checkpoint(goalDAGWindowAfterBindV2); e != nil {
			return hold(e)
		}
	}
	if i.exactRowV2(ac, s, l, br.Current, true) != nil || !i.ledgerExactV2(ac, g, p, h) {
		return hold(ErrTaskConflict)
	}
	if prepare != nil {
		// Scope is already durably bound. Release its original parent FD
		// before any child lock; do not return a resumable action token.
		e = l.Release()
		l = nil
		if e != nil {
			return hold(e)
		}
		out.Complete = true
		prepare.bound = &goalDAGNativeWindowPrepareBoundV2{ctx: ac, parent: br.Current, head: br.AttemptedHead, grant: g, pin: p, ledger: h}
		prepare.bound.self = prepare.bound
		if e = s.prepareLiveGoalDAGNativeWindowChildrenV2(ac, i, prepare); e != nil {
			return out, e
		}
	}
	out.Complete = true
	return out, nil
}
