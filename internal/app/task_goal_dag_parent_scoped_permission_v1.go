//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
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
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// Only a trusted live native caller may supply the callback; no serialized
// review, graph consent, or cold receipt can recreate this original owner.
type goalDAGParentScopedReviewV1 struct {
	Roster                                                                                             task.GoalDAGParentNativeRosterV1
	Review                                                                                             contract.ScopedPermissionReviewV1
	ReviewDigest, ChallengeID, ParentHead, ParentMandate, Principal, OwnerScopeDigest, PrincipalDigest string
	ParentRevision                                                                                     uint64
	AuthDeadline                                                                                       time.Time
	CohortBirthRequired                                                                                bool   `json:"CohortBirthRequired,omitempty"`
	SelectionReviewDigest                                                                              string `json:"SelectionReviewDigest,omitempty"`
}
type goalDAGParentScopedAuthenticateV1 func(context.Context, goalDAGParentScopedReviewV1) error
type goalDAGParentScopedCheckpointV1 func(string) error

const (
	goalDAGParentScopedAfterDeclareV1 = "after_roster_confirmed"
	goalDAGParentScopedAfterIssueV1   = "after_scope_issue_confirmed"
	goalDAGParentScopedAfterCreateV1  = "after_ledger_create_confirmed"
	goalDAGParentScopedAfterBindV1    = "after_scope_bind_confirmed"
)

var errGoalDAGParentScopedHoldV1 = errors.New("original native parent scope unconfirmed; preserve ledger and parent receipt, do not retry")

type goalDAGParentScopedLeafObservationV1 struct {
	dirs []os.FileInfo
	file os.FileInfo
}
type goalDAGParentScopedIntentV1 struct {
	self       *goalDAGParentScopedIntentV1
	used       atomic.Bool
	activation *goalDAGParentActivationV1
	genesis    goalDAGParentActivationResultV1
	parentPin  tasksqlite.GoalDAGParentCapacityPinV1
	review     goalDAGParentScopedReviewV1
	auth       goalDAGParentScopedAuthenticateV1
	path, key  string
	leaves     map[task.ID]goalDAGParentScopedLeafObservationV1
}
type goalDAGParentScopedOwnerV1 struct {
	self      *goalDAGParentScopedOwnerV1
	held      atomic.Bool
	claimUsed atomic.Bool // Exclusive original initial action: cohort claim or preclaim revoke.
	intent    *goalDAGParentScopedIntentV1
	current   task.Task
	grant     contract.ScopedPermissionGrantV1
	pin       workflowsqlite.ScopedPermissionLedgerPinV1
	head      contract.ScopedPermissionHeadV1
}

// Bound literal factual observation only. No lock of a child, no write or
// authority; the eventual B180 effect independently pins current preimage.
// Reject case aliases, nonregular/hardlinked files, missing/linked ancestors,
// and unbounded directory/file reads. Cooperative local owner, not hostile ABA.
func goalDAGParentScopedLeafV1(ctx context.Context, child goalDAGObservedScopeV1, leaf task.GoalDAGReviewedPatchLeafV1) (out goalDAGParentScopedLeafObservationV1, err error) {
	if ctx == nil || ctx.Err() != nil || !leaf.Valid() || child.recheck() != nil {
		return out, ErrTaskConflict
	}
	root, e := os.OpenRoot(child.scope.Workspace)
	if e != nil {
		return out, e
	}
	roots := []*os.Root{root}
	defer func() {
		for j := len(roots) - 1; j >= 0; j-- {
			err = errors.Join(err, roots[j].Close())
		}
	}()
	actual, e := root.Stat(".")
	if e != nil || !os.SameFile(actual, child.roots.files[0]) || actual.Mode() != child.roots.files[0].Mode() {
		return out, ErrTaskConflict
	}
	out.dirs = append(out.dirs, actual)
	parts := strings.Split(leaf.Path, "/")
	for j, part := range parts {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		dir, e := root.Open(".")
		if e != nil {
			return out, e
		}
		rows, re := dir.ReadDir(4097)
		ce := dir.Close()
		if ce != nil || re != nil && !errors.Is(re, io.EOF) || len(rows) > 4096 {
			return out, ErrTaskConflict
		}
		found := false
		for _, row := range rows {
			if strings.EqualFold(row.Name(), part) {
				if row.Name() != part || found {
					return out, ErrTaskConflict
				}
				found = true
			}
		}
		info, e := root.Lstat(part)
		if j == len(parts)-1 {
			if leaf.Mode == "create" {
				if found || !errors.Is(e, os.ErrNotExist) {
					return out, ErrTaskConflict
				}
				break
			}
			if !found || e != nil || !info.Mode().IsRegular() || info.Size() < 0 || uint64(info.Size()) > leaf.MaxFootprintBytes || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				return out, ErrTaskConflict
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
				return out, ErrTaskConflict
			}
			f, e := root.Open(part)
			if e != nil {
				return out, e
			}
			opened, se := f.Stat()
			if se != nil || !goalDAGParentScopedSameObjectV1(info, opened) {
				_ = f.Close()
				return out, ErrTaskConflict
			}
			h := sha256.New()
			n, he := io.Copy(h, io.LimitReader(f, int64(leaf.MaxFootprintBytes)+1))
			after, ae := f.Stat()
			closeErr := f.Close()
			current, le := root.Lstat(part)
			if he != nil || ae != nil || le != nil || closeErr != nil || n != info.Size() || n > int64(leaf.MaxFootprintBytes) || !goalDAGParentScopedSameObjectV1(info, after) || !goalDAGParentScopedSameObjectV1(info, current) || fmt.Sprintf("sha256:%x", h.Sum(nil)) != leaf.InitialPreimage {
				return out, ErrTaskConflict
			}
			out.file = info
			break
		}
		if !found || e != nil || !info.IsDir() {
			return out, ErrTaskConflict
		}
		next, e := root.OpenRoot(part)
		if e != nil {
			return out, e
		}
		roots = append(roots, next)
		opened, e := next.Stat(".")
		if e != nil || !goalDAGParentScopedSameObjectV1(info, opened) {
			return out, ErrTaskConflict
		}
		out.dirs = append(out.dirs, info)
		root = next
	}
	// Independently recheck literal ancestors from held original descriptors.
	for j, r := range roots {
		now, e := r.Stat(".")
		if e != nil || !sameExperienceFileV1(now, out.dirs[j]) {
			return out, ErrTaskConflict
		}
		if j > 0 {
			at, e := roots[j-1].Lstat(parts[j-1])
			if e != nil || !sameExperienceFileV1(at, out.dirs[j]) {
				return out, ErrTaskConflict
			}
		}
	}
	if child.recheck() != nil || ctx.Err() != nil {
		return out, ErrTaskConflict
	}
	return out, nil
}
func goalDAGParentScopedSameObjectV1(a, b os.FileInfo) bool {
	if a == nil || b == nil || !sameExperienceFileV1(a, b) {
		return false
	}
	x, ok := a.Sys().(*syscall.Stat_t)
	y, yok := b.Sys().(*syscall.Stat_t)
	return ok && yok && x.Uid == y.Uid && x.Gid == y.Gid && x.Nlink == y.Nlink
}
func goalDAGParentScopedSameLeafV1(a, b goalDAGParentScopedLeafObservationV1) bool {
	if len(a.dirs) != len(b.dirs) || (a.file == nil) != (b.file == nil) {
		return false
	}
	for j, d := range a.dirs {
		if d == nil || b.dirs[j] == nil || !sameExperienceFileV1(d, b.dirs[j]) {
			return false
		}
	}
	return a.file == nil || goalDAGParentScopedSameObjectV1(a.file, b.file)
}

// Rebuild the exact future Worker configuration and four-tool manifest from
// the saved original definition, without Boot, provider, process or executor.
func goalDAGParentScopedWorkerCoordinatesV1(ctx context.Context, child goalDAGObservedScopeV1, node GoalDAGNodeV1) (configFP, manifest string, err error) {
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.hash, taskPlanDefinitionID(node.TaskID))
	if e != nil || string(ref.ID) != node.Definition.ID || ref.Revision != node.Definition.Revision || !reflect.DeepEqual(ref.Artifact, node.Definition.Artifact) {
		return "", "", ErrTaskConflict
	}
	def, e := readWorkflowDefinitionArtifact(child.scope.StateDir, child.hash, ref)
	if e != nil || len(def.Nodes) != 4 || def.Nodes[0].CapabilityProfile != WorkerCapabilityProfileFileEditOnly {
		return "", "", ErrTaskConflict
	}
	cfg, e := workflowConfiguredNode(child.scope.Config, &def, def.Nodes[0])
	if e != nil || !cfg.Tools.FileEditOnly || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "deny" || cfg.Telemetry.Enabled || cfg.Budget.MaxApprovalWaitSeconds != 0 || cfg.MCP != nil || cfg.Skills != nil || len(cfg.Hooks) != 0 || len(cfg.Verification.Commands) != 0 || validateMinimalRunConfiguration(cfg) != nil || validateHookConfiguration(cfg) != nil {
		return "", "", ErrTaskConflict
	}
	work, hash, e := workspaceFor(child.scope.Workspace, cfg)
	if e != nil || hash != child.hash || work.Root != child.scope.Workspace {
		return "", "", ErrTaskConflict
	}
	registry, e := tools.NewRegistry(presetTools(work, tools.ExecCommand{}, cfg.Preset, cfg.Tools)...)
	if e != nil {
		return "", "", e
	}
	manifest, e = scopedPermissionRegistryDigestV1(registry)
	if e != nil {
		return "", "", e
	}
	return cfg.Fingerprint(), manifest, nil
}

func (i *goalDAGParentScopedIntentV1) checkChildren(ctx context.Context, s Service, capture bool) error {
	a := i.activation
	m := i.genesis.Current.GoalDAGParentAuthority.Mandate
	if a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || a.recheckChildren(ctx, s) != nil {
		return ErrTaskConflict
	}
	c, _, e := a.origin.Definition.Contract()
	if e != nil {
		return e
	}
	if len(i.review.Roster.Members) != len(m.Graph.Nodes) {
		return ErrTaskConflict
	}
	for _, member := range i.review.Roster.Members {
		id := task.ID(member.Subject.TaskID)
		node, ok := goalDAGFindNodeV1(m.Graph, id)
		if !ok || member.PatchLeaf == nil || member.Subject.Role != "worker" {
			return ErrTaskConflict
		}
		var child goalDAGObservedScopeV1
		var item GoalDAGPreviewItemV1
		found := false
		for j, x := range a.items {
			if x.TaskID == id {
				item = x
				child = a.children[j]
				found = true
				break
			}
		}
		if !found {
			return ErrTaskConflict
		}
		var criterion contract.AcceptanceCriterion
		for _, v := range c.Criteria {
			if v.ID == item.GoalCriterionID && v.Required {
				criterion = v
				break
			}
		}
		if criterion.ID == "" || goalDAGParentClaimFreshChildV1(ctx, s, child, item, criterion, node) != nil {
			return ErrTaskConflict
		}
		fp, manifest, e := goalDAGParentScopedWorkerCoordinatesV1(ctx, child, node)
		if e != nil || fp != member.Subject.ConfigFingerprint || manifest != member.Subject.ToolManifestDigest {
			return ErrTaskConflict
		}
		leaf, e := goalDAGParentScopedLeafV1(ctx, child, *member.PatchLeaf)
		if e != nil {
			return e
		}
		if capture {
			i.leaves[id] = leaf
		} else if before, ok := i.leaves[id]; !ok || !goalDAGParentScopedSameLeafV1(before, leaf) {
			return ErrTaskConflict
		}
	}
	return ctx.Err()
}
func (i *goalDAGParentScopedIntentV1) exactRow(ctx context.Context, lease *lock.Lock, row task.Task) error {
	a := i.activation
	selection := i.selectionV1()
	if ctx == nil || ctx.Err() != nil || !time.Now().Before(i.review.AuthDeadline) || a.pristineExternal(ctx) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selection) != nil {
		return ErrTaskConflict
	}
	if lease != nil && lease.RequireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) != nil {
		return ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || !i.selectionReviewCurrentV1() {
		return ErrTaskConflict
	}
	if v.Sequence != 0 {
		if v.NativeScope == nil || !reflect.DeepEqual(v.NativeScope.Selection, selection) || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != goalDAGScopeBirthSlotsV1(i.review.CohortBirthRequired) {
			return ErrTaskConflict
		}
	}
	got, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(got, row) || goalDAGParentClaimOriginV1(a, i.genesis, got) != nil {
		return ErrTaskConflict
	}
	if lease != nil && lease.RequireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) != nil {
		return ErrTaskConflict
	}
	if goalDAGParentUnselectedLedgerAbsentV1(ctx, a, selection) != nil {
		return ErrTaskConflict
	}
	return a.pristineExternal(ctx)
}
func (i *goalDAGParentScopedIntentV1) absent() bool {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(i.path + suffix); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	return true
}
func (i *goalDAGParentScopedIntentV1) copyReview() (goalDAGParentScopedReviewV1, error) {
	r := i.review
	raw, e := contract.EncodeScopedPermissionReviewV1(r.Review)
	if e != nil {
		return goalDAGParentScopedReviewV1{}, e
	}
	r.Review, e = contract.DecodeScopedPermissionReviewV1(raw)
	if e != nil {
		return goalDAGParentScopedReviewV1{}, e
	}
	r.Roster, e = cloneGoalDAGParentNativeRosterV1(i.genesis.Current.GoalDAGParentAuthority.Mandate, r.Roster)
	return r, e
}
func (i *goalDAGParentScopedIntentV1) presentation() (goalDAGParentScopedReviewV1, error) {
	if i == nil || i.self != i || i.used.Load() {
		return goalDAGParentScopedReviewV1{}, ErrTaskConflict
	}
	return i.copyReview()
}
func (s Service) newGoalDAGParentScopedIntentV1(ctx context.Context, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1, r task.GoalDAGParentNativeRosterV1, mode contract.ScopedPermissionModeV1, budget contract.ScopedPermissionBudgetV1, ttl time.Duration, auth goalDAGParentScopedAuthenticateV1) (*goalDAGParentScopedIntentV1, error) {
	return s.newGoalDAGParentScopedIntentModeV1(ctx, a, g, r, mode, budget, ttl, auth, false)
}

// New explicit original review only; no old/cold scope can opt into birth.
func (s Service) newGoalDAGParentScopedCohortBirthIntentV1(ctx context.Context, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1, r task.GoalDAGParentNativeRosterV1, mode contract.ScopedPermissionModeV1, budget contract.ScopedPermissionBudgetV1, ttl time.Duration, auth goalDAGParentScopedAuthenticateV1) (*goalDAGParentScopedIntentV1, error) {
	return s.newGoalDAGParentScopedIntentModeV1(ctx, a, g, r, mode, budget, ttl, auth, true)
}

func goalDAGScopeBirthSlotsV1(required bool) uint64 {
	if required {
		return 1
	}
	return 0
}

func (i *goalDAGParentScopedIntentV1) selectionV1() task.GoalDAGParentNativeSelectionV1 {
	return task.GoalDAGParentNativeSelectionV1{Roster: i.review.Roster, ScopedPermission: true, CohortBirthRequired: i.review.CohortBirthRequired}
}
func (r goalDAGParentScopedReviewV1) selectionDigestV1() (string, error) {
	if !r.CohortBirthRequired {
		return "", ErrTaskConflict
	}
	r.SelectionReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.parent-scoped-cohort-birth-review.v1", r)
}
func (i *goalDAGParentScopedIntentV1) selectionReviewCurrentV1() bool {
	if i == nil || i.self != i {
		return false
	}
	if !i.review.CohortBirthRequired {
		return i.review.SelectionReviewDigest == ""
	}
	d, e := i.review.selectionDigestV1()
	return e == nil && d == i.review.SelectionReviewDigest && d != i.review.ReviewDigest
}
func (i *goalDAGParentScopedIntentV1) issueReviewDigestV1() string {
	if i.review.CohortBirthRequired {
		return i.review.SelectionReviewDigest
	}
	return i.review.ReviewDigest
}

func (s Service) newGoalDAGParentScopedIntentModeV1(ctx context.Context, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1, r task.GoalDAGParentNativeRosterV1, mode contract.ScopedPermissionModeV1, budget contract.ScopedPermissionBudgetV1, ttl time.Duration, auth goalDAGParentScopedAuthenticateV1, requireBirth bool) (*goalDAGParentScopedIntentV1, error) {
	if ctx == nil || ctx.Err() != nil || a == nil || auth == nil || ttl <= 0 || ttl > contract.ScopedPermissionMaxLifetimeV1 || goalDAGParentClaimOriginV1(a, g, g.Current) != nil {
		return nil, ErrTaskConflict
	}
	m := g.Current.GoalDAGParentAuthority.Mandate
	v, e := task.ReadGoalDAGParentCapacityV1(g.Current)
	if e != nil || v.Sequence != 0 || v.HeadDigest != g.AttemptedHead {
		return nil, ErrTaskConflict
	}
	r, e = cloneGoalDAGParentNativeRosterV1(m, r)
	if e != nil || len(r.Members) != len(m.Graph.Nodes) {
		return nil, ErrTaskConflict
	}
	now := time.Now()
	end := now.Add(ttl)
	if end.After(m.ExpiresAt) {
		return nil, ErrTaskConflict
	}
	anchor, e := r.ScopeAnchorDigest(m)
	if e != nil {
		return nil, e
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: mode, ScopeKind: "goal", ScopeID: string(g.Current.ID), ScopeRevision: m.Graph.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: now.UTC(), ExpiresAt: end.UTC(), Budget: budget}
	for _, w := range r.Members {
		if w.PatchLeaf == nil || w.Subject.Role != "worker" {
			return nil, ErrTaskConflict
		}
		review.Subjects = append(review.Subjects, w.Subject)
		review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: w.Subject.RunID, Path: w.PatchLeaf.Path})
	}
	if r.ValidateScopedReview(m, review) != nil {
		return nil, ErrTaskConflict
	}
	d, e := review.ReviewDigest()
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
	key, e := canonicaljson.Fingerprint("yifold-scoped-permission-owner-scope-v1", struct{ Owner, Kind, ID string }{owner, "goal", string(g.Current.ID)})
	if e != nil {
		return nil, e
	}
	path := filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), "scoped-permission-v1-"+strings.TrimPrefix(key, "sha256:")+".db")
	challenge, e := scopedPermissionRandomV1("goal_scope_")
	if e != nil {
		return nil, e
	}
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		return nil, e
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, pin, g.Current.ID, g.Current.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, g.Current) || goalDAGParentClaimOriginV1(a, g, cold) != nil {
		return nil, ErrTaskConflict
	}
	g.Current = cold
	i := &goalDAGParentScopedIntentV1{activation: a, genesis: g, parentPin: pin, auth: auth, path: path, key: key, leaves: map[task.ID]goalDAGParentScopedLeafObservationV1{}, review: goalDAGParentScopedReviewV1{Roster: r, Review: review, ReviewDigest: d, ChallengeID: challenge, ParentHead: v.HeadDigest, ParentMandate: m.MandateDigest, Principal: m.Principal, OwnerScopeDigest: owner, PrincipalDigest: principal, ParentRevision: g.Current.Revision, AuthDeadline: now.Add(min(ttl, task.GoalDAGParentCapacityMaxActivationDelayV1))}}
	i.self = i
	i.review.CohortBirthRequired = requireBirth
	if requireBirth {
		i.review.SelectionReviewDigest, e = i.review.selectionDigestV1()
		if e != nil {
			return nil, e
		}
	}
	selection := i.selectionV1()
	// Verify prospective roster/slots without persisting or authenticating it.
	prospective, e := task.AdvanceGoalDAGParentScopedPermissionV1(g.Current, v.HeadDigest, task.GoalDAGParentNativeRosterDeclaredV1, task.GoalDAGParentScopedPermissionEvidenceV1{Selection: &selection}, now.UTC())
	if e != nil {
		return nil, e
	}
	view, e := task.ReadGoalDAGParentScopedPermissionV1(prospective)
	if e != nil || view.OwedBirthSlots != goalDAGScopeBirthSlotsV1(requireBirth) {
		return nil, ErrTaskConflict
	}
	if !i.absent() || i.exactRow(ctx, nil, g.Current) != nil || i.checkChildren(ctx, s, true) != nil || i.exactRow(ctx, nil, g.Current) != nil || !i.absent() {
		return nil, ErrTaskConflict
	}
	return i, nil
}

func (i *goalDAGParentScopedIntentV1) commit(ctx context.Context, s Service, lease *lock.Lock, prior task.Task, kind string, evidence task.GoalDAGParentScopedPermissionEvidenceV1, checkpoint goalDAGParentScopedCheckpointV1, phase string) (task.Task, error) {
	if i.exactRow(ctx, lease, prior) != nil || i.checkChildren(ctx, s, false) != nil {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	v, e := task.ReadGoalDAGParentCapacityV1(prior)
	if e != nil {
		return task.Task{}, e
	}
	next, e := task.AdvanceGoalDAGParentScopedPermissionV1(prior, v.HeadDigest, kind, evidence, time.Now().UTC())
	if e != nil {
		return task.Task{}, e
	}
	if i.exactRow(ctx, lease, prior) != nil {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	result, e := tasksqlite.CommitGoalDAGParentCapacityV1(ctx, i.parentPin, prior, next)
	if e != nil || !result.Confirmed || !reflect.DeepEqual(result.Current, next) {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	if checkpoint != nil && checkpoint(phase) != nil {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	if i.exactRow(ctx, lease, next) != nil || i.checkChildren(ctx, s, false) != nil {
		return task.Task{}, errGoalDAGParentScopedHoldV1
	}
	return next, nil
}
func (i *goalDAGParentScopedIntentV1) ledgerExact(ctx context.Context, g contract.ScopedPermissionGrantV1, pin workflowsqlite.ScopedPermissionLedgerPinV1, head contract.ScopedPermissionHeadV1) bool {
	a := i.activation
	dirs, e := goalDAGScopedParentDirsV1(a.parent)
	if e != nil || !goalDAGScopedSamePinsV1(a.dirs, dirs) {
		return false
	}
	st, ok := dirs[2].Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != pin.DirectoryDevice || uint64(st.Ino) != pin.DirectoryInode || pin.ScopeKey != i.key {
		return false
	}
	read, e := workflowsqlite.ReadScopedPermissionLedgerV1(ctx, i.path, pin, g, head)
	return e == nil && len(read.Events) == 0 && read.Snapshot.Head == head && read.Snapshot.Usage == (contract.ScopedPermissionUsageV1{}) && g.Review.ActiveAt(time.Now().UTC())
}

func (s Service) issueGoalDAGParentScopedPermissionV1(ctx context.Context, i *goalDAGParentScopedIntentV1, challenge, digest string, checkpoint goalDAGParentScopedCheckpointV1) (out *goalDAGParentScopedOwnerV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || i == nil || i.self != i || challenge != i.review.ChallengeID || !i.selectionReviewCurrentV1() || digest != i.issueReviewDigestV1() || !i.used.CompareAndSwap(false, true) || !time.Now().Before(i.review.AuthDeadline) {
		return nil, ErrTaskConflict
	}
	ac, cancel := context.WithDeadline(ctx, i.review.AuthDeadline)
	defer cancel()
	if i.exactRow(ac, nil, i.genesis.Current) != nil || i.checkChildren(ac, s, false) != nil || !i.absent() {
		return nil, ErrTaskConflict
	}
	r, e := i.copyReview()
	if e != nil {
		return nil, e
	}
	if e = i.auth(ac, r); e != nil || ac.Err() != nil || !time.Now().Before(i.review.AuthDeadline) {
		return nil, ErrTaskConflict
	}
	approved := time.Now().UTC()
	gid, e := scopedPermissionRandomV1("grant_")
	if e != nil {
		return nil, e
	}
	cid, e := scopedPermissionRandomV1("consent_")
	if e != nil {
		return nil, e
	}
	proof, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-scoped-permission-auth.v1", struct {
		Review             goalDAGParentScopedReviewV1
		GrantID, ConsentID string
		ApprovedAt         time.Time
	}{i.review, gid, cid, approved})
	if e != nil {
		return nil, e
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: gid, OwnerScopeDigest: i.review.OwnerScopeDigest, PrincipalDigest: i.review.PrincipalDigest, Review: i.review.Review, ReviewDigest: i.review.ReviewDigest, ConsentID: cid, ConsentProofDigest: proof, ApprovedAt: approved}
	m := i.genesis.Current.GoalDAGParentAuthority.Mandate
	if i.review.Roster.ValidateScopedGrant(m, g) != nil {
		return nil, ErrTaskConflict
	}
	name, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
	if e != nil || filepath.Base(i.path) != name {
		return nil, ErrTaskConflict
	}
	a := i.activation
	l, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
	if e != nil {
		return nil, e
	}
	defer func() {
		if e := l.Release(); e != nil {
			if out != nil {
				out.held.Store(true)
			}
			out = nil
			retErr = errors.Join(retErr, errGoalDAGParentScopedHoldV1)
		}
	}()
	if i.exactRow(ac, l, i.genesis.Current) != nil || i.checkChildren(ac, s, false) != nil || !i.absent() {
		return nil, ErrTaskConflict
	}
	selection := i.selectionV1()
	declared, e := i.commit(ac, s, l, i.genesis.Current, task.GoalDAGParentNativeRosterDeclaredV1, task.GoalDAGParentScopedPermissionEvidenceV1{Selection: &selection}, checkpoint, goalDAGParentScopedAfterDeclareV1)
	if e != nil {
		return nil, errors.Join(errGoalDAGParentScopedHoldV1, e)
	}
	if !i.absent() {
		return nil, errGoalDAGParentScopedHoldV1
	}
	issued, e := i.commit(ac, s, l, declared, task.GoalDAGParentScopedPermissionIssueV1, task.GoalDAGParentScopedPermissionEvidenceV1{Principal: i.review.Principal, Grant: &g}, checkpoint, goalDAGParentScopedAfterIssueV1)
	if e != nil {
		return nil, errors.Join(errGoalDAGParentScopedHoldV1, e)
	}
	if i.checkChildren(ac, s, false) != nil || i.exactRow(ac, l, issued) != nil || !i.absent() {
		return nil, errGoalDAGParentScopedHoldV1
	}
	// The only B169 create call; durable issue-intent already confirmed. Never
	// retry or remove a partially/fully created slot following any failure.
	pin, h, e := workflowsqlite.CreateScopedPermissionLedgerV1(ac, i.path, g)
	if e != nil {
		return nil, errors.Join(errGoalDAGParentScopedHoldV1, e)
	}
	if checkpoint != nil && checkpoint(goalDAGParentScopedAfterCreateV1) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	if !i.ledgerExact(ac, g, pin, h) || i.exactRow(ac, l, issued) != nil || i.checkChildren(ac, s, false) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	p := task.GoalDAGParentScopedPermissionPinV1{Device: pin.Device, Inode: pin.Inode, DirectoryDevice: pin.DirectoryDevice, DirectoryInode: pin.DirectoryInode, ScopeKey: pin.ScopeKey, GrantDigest: pin.GrantDigest}
	bound, e := i.commit(ac, s, l, issued, task.GoalDAGParentScopedPermissionBindV1, task.GoalDAGParentScopedPermissionEvidenceV1{Pin: &p, Head: &h}, checkpoint, goalDAGParentScopedAfterBindV1)
	if e != nil {
		return nil, errors.Join(errGoalDAGParentScopedHoldV1, e)
	}
	if !i.ledgerExact(ac, g, pin, h) || i.checkChildren(ac, s, false) != nil || i.exactRow(ac, l, bound) != nil || !i.ledgerExact(ac, g, pin, h) || l.RequireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) != nil {
		return nil, errGoalDAGParentScopedHoldV1
	}
	o := &goalDAGParentScopedOwnerV1{intent: i, current: bound, grant: g, pin: pin, head: h}
	o.self = o
	if i.review.CohortBirthRequired && !o.cohortBirthReviewedV1() {
		o.held.Store(true)
		return nil, errGoalDAGParentScopedHoldV1
	}
	return o, nil
}

// cohortBirthReviewedV1 is a private original issuance witness, not current
// execution proof. Later phases must independently verify current parent
// prefix, physical ledger and live leases. No cold row can construct this.
func (o *goalDAGParentScopedOwnerV1) cohortBirthReviewedV1() bool {
	if o == nil || o.self != o || o.held.Load() || o.intent == nil || !o.intent.used.Load() || !o.intent.selectionReviewCurrentV1() || !o.intent.review.CohortBirthRequired {
		return false
	}
	i := o.intent
	v, e := task.ReadGoalDAGParentCapacityV1(o.current)
	if e != nil || v.Sequence != 3 || len(v.Claims) != 0 || v.NativeScope == nil || v.NativeScope.Pending != nil || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 || !reflect.DeepEqual(v.NativeScope.Selection, i.selectionV1()) || v.NativeScope.Grant == nil || !reflect.DeepEqual(*v.NativeScope.Grant, o.grant) || v.NativeScope.Pin == nil || v.NativeScope.Snapshot == nil || v.NativeScope.Snapshot.Head != o.head || o.head.Sequence != 0 || v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) {
		return false
	}
	p := task.GoalDAGParentScopedPermissionPinV1{Device: o.pin.Device, Inode: o.pin.Inode, DirectoryDevice: o.pin.DirectoryDevice, DirectoryInode: o.pin.DirectoryInode, ScopeKey: o.pin.ScopeKey, GrantDigest: o.pin.GrantDigest}
	if *v.NativeScope.Pin != p {
		return false
	}
	proof, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-scoped-permission-auth.v1", struct {
		Review             goalDAGParentScopedReviewV1
		GrantID, ConsentID string
		ApprovedAt         time.Time
	}{i.review, o.grant.GrantID, o.grant.ConsentID, o.grant.ApprovedAt})
	return e == nil && proof == o.grant.ConsentProofDigest && o.grant.ReviewDigest == i.review.ReviewDigest && o.grant.OwnerScopeDigest == i.review.OwnerScopeDigest && o.grant.PrincipalDigest == i.review.PrincipalDigest
}
