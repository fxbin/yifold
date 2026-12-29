//go:build darwin || linux

// [INPUT]: 同次原 DAG attach/live Worker 与实际 native RunCreated seq1。
// [OUTPUT]: 独立认证后的父 Goal 私有 scoped grant ledger pin/head。
// [POS]: 尚无运行 hook 或消费；不得冷 mint、批准旧 Ask、派发或执行。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Scope selection is private and attaches to a single original live token.
// It is not a permission; the actual native Run/registry must exist first.
type goalDAGScopedConsentIntentV1 struct {
	self         *goalDAGScopedConsentIntentV1
	used         atomic.Bool
	token        *goalDAGAttachTokenV1
	mode         contract.ScopedPermissionModeV1
	roots        []string
	budget       contract.ScopedPermissionBudgetV1
	ttl          time.Duration
	authenticate scopedPermissionNativeAuthenticateV1
	lockPin      os.FileInfo
}

func newGoalDAGScopedConsentIntentV1(token *goalDAGAttachTokenV1, mode contract.ScopedPermissionModeV1, roots []string, budget contract.ScopedPermissionBudgetV1, ttl time.Duration, authenticate scopedPermissionNativeAuthenticateV1) (*goalDAGScopedConsentIntentV1, error) {
	if token == nil || !token.coordinatesValid() || token.witness == nil || token.witness.self != token.witness || token.witness.phase.Load() != goalDAGLiveAttachedV1 || authenticate == nil || (mode != contract.ScopedPermissionSmartV1 && mode != contract.ScopedPermissionAutonomousV1) || ttl <= 0 || ttl > contract.ScopedPermissionMaxLifetimeV1 || !budget.Valid() || budget.MaxPrograms != 0 || len(roots) == 0 || len(roots) > 64 {
		return nil, ErrTaskConflict
	}
	seen := map[string]bool{}
	for _, root := range roots {
		if !contract.ValidScopedPermissionPathV1(root) || seen[root] {
			return nil, ErrTaskConflict
		}
		seen[root] = true
	}
	child := token.witness.child
	pin, e := scopedPermissionExistingLockV1(workspaceLockPath(child.scope.StateDir, child.hash))
	if e != nil {
		return nil, e
	}
	i := &goalDAGScopedConsentIntentV1{token: token, mode: mode, roots: slices.Clone(roots), budget: budget, ttl: ttl, authenticate: authenticate, lockPin: pin}
	i.self = i
	return i, nil
}

type goalDAGScopedSourceV1 struct {
	parentDirs       [3]os.FileInfo
	childJournal     [3]os.FileInfo
	review           contract.ScopedPermissionReviewV1
	owner, principal string
}

// Same native invocation only. B176 does not expose a constructor from disk or
// connect the ledger to Core; a future adapter must independently revalidate
// the current owner and subsequent fresh operation before each consumption.
type goalDAGScopedGrantOwnerV1 struct {
	self     *goalDAGScopedGrantOwnerV1
	permit   *goalDAGFirstWorkerPermitV1
	boot     *Boot
	intent   *goalDAGScopedConsentIntentV1
	source   goalDAGScopedSourceV1
	grant    contract.ScopedPermissionGrantV1
	pin      workflowsqlite.ScopedPermissionLedgerPinV1
	head     contract.ScopedPermissionHeadV1
	path     string
	deadline time.Time
}

func goalDAGScopedParentDirsV1(parent goalDAGObservedScopeV1) (out [3]os.FileInfo, err error) {
	for n, path := range []string{parent.scope.StateDir, filepath.Join(parent.scope.StateDir, "workspaces"), filepath.Dir(parent.scope.databasePath(parent.hash))} {
		info, e := projectVerificationPairPrivateDir(path)
		if e != nil {
			return out, e
		}
		out[n] = info
	}
	return out, nil
}

// The native Journal is still hot and owned by Boot; never open its WAL via a
// different immutable snapshot. Pin the real existing file/sidecar objects and
// check the actual single-event history on Boot's own Journal instead.
func goalDAGScopedHotJournalV1(child goalDAGObservedScopeV1) (out [3]os.FileInfo, err error) {
	main, e := goalDAGWorkerJournalObjectV1(child)
	if e != nil {
		return out, e
	}
	path := goalDAGWorkerJournalPathV1(child)
	if _, e = os.Lstat(path + "-journal"); !os.IsNotExist(e) {
		return out, ErrTaskConflict
	}
	for i, suffix := range []string{"", "-wal", "-shm"} {
		info, e := os.Lstat(path + suffix)
		if i != 0 && os.IsNotExist(e) {
			continue
		}
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
			return out, ErrTaskConflict
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
			return out, ErrTaskConflict
		}
		out[i] = info
	}
	if !os.SameFile(main, out[0]) || (out[1] == nil) != (out[2] == nil) {
		return out, ErrTaskConflict
	}
	return out, nil
}
func goalDAGScopedSamePinsV1(a, b [3]os.FileInfo) bool {
	for i, x := range a {
		y := b[i]
		if x == nil || y == nil {
			if x != nil || y != nil {
				return false
			}
			continue
		}
		if !os.SameFile(x, y) || x.Mode() != y.Mode() {
			return false
		}
	}
	return true
}

func goalDAGScopedDeadlineV1(ctx context.Context, p *goalDAGFirstWorkerPermitV1, first domain.Event, ttl time.Duration, now time.Time) (time.Time, error) {
	wall, e := p.cfg.WallTime()
	if e != nil || first.OccurredAt.IsZero() || first.OccurredAt.After(now.UTC()) || p.cfg.Budget.MaxApprovalWaitSeconds != 0 || ctx.Err() != nil {
		return time.Time{}, ErrTaskConflict
	}
	remaining := min(ttl, p.token.witness.grant.Decision.ExpiresAt.Sub(now.UTC()), first.OccurredAt.Add(wall).Sub(now.UTC()))
	if remaining <= 0 {
		return time.Time{}, ErrTaskConflict
	}
	return now.Add(remaining), nil
}
func goalDAGScopedDeadlineCurrentV1(ctx context.Context, p *goalDAGFirstWorkerPermitV1, first domain.Event, deadline time.Time) bool {
	now := time.Now()
	wall, e := p.cfg.WallTime()
	return e == nil && ctx.Err() == nil && now.Before(deadline) && now.UTC().Before(deadline.UTC()) && !now.UTC().Before(first.OccurredAt) && now.UTC().Before(first.OccurredAt.Add(wall)) && p.token.witness.grant.active(now.UTC())
}

func goalDAGScopedSourceObserveV1(ctx context.Context, service Service, p *goalDAGFirstWorkerPermitV1, started workflow.Event, boot *Boot, first domain.Event, intent *goalDAGScopedConsentIntentV1, issued, expires time.Time) (out goalDAGScopedSourceV1, err error) {
	if ctx == nil || ctx.Err() != nil || p == nil || !p.live() || !p.started.Load() || !p.factoryUsed.Load() || !p.bindUsed.Load() || !p.exactWorkerConfig() || intent == nil || intent.self != intent || intent.token != p.token || boot == nil || boot.closed || boot.workspaceLock == nil || boot.Journal == nil || boot.Loop.Journal != boot.Journal || boot.Loop.ScopedApprovalHostV1 != nil || boot.Artifacts == nil || boot.WorkspaceHash != p.child.hash || boot.Workspace.Root != p.child.scope.Workspace || boot.Config.Fingerprint() != p.cfg.Fingerprint() || boot.Loop.ConfigFingerprint != p.cfg.Fingerprint() || boot.Loop.Tools == nil {
		return out, ErrTaskConflict
	}
	if e := boot.workspaceLock.RequireExistingPinned(workspaceLockPath(p.child.scope.StateDir, p.child.hash), intent.lockPin); e != nil {
		return out, e
	}
	if e := p.recheckAuthority(ctx, service); e != nil {
		return out, e
	}
	if e := p.checkBoundChain(ctx, started); e != nil {
		return out, e
	}
	var start workflow.StepStartedPayload
	if started.Type != workflow.EventStepStarted || json.Unmarshal(started.Payload, &start) != nil || start.StepID != taskWorkerStepID || start.Attempt != 1 || start.RunID != string(p.token.coords.RunID) || start.CreationEventID != p.token.coords.CreationEventID || start.ConfigFingerprint != p.cfg.Fingerprint() {
		return out, ErrTaskConflict
	}
	jp, e := goalDAGScopedHotJournalV1(p.child)
	if e != nil {
		return out, e
	}
	events, e := boot.Journal.Load(ctx, p.token.coords.RunID)
	if e != nil || len(events) != 1 || !reflect.DeepEqual(events[0], first) || first.Seq != 1 || first.Type != domain.EventRunCreated || first.EventID != p.token.coords.CreationEventID || first.WorkspaceHash != p.child.hash || first.RunID != p.token.coords.RunID || first.OccurredAt.Before(started.OccurredAt) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	ids, e := boot.Journal.RunIDs(ctx)
	if e != nil || len(ids) != 1 || ids[0] != first.RunID {
		return out, errors.Join(ErrTaskConflict, e)
	}
	run, e := domain.Replay(events)
	if e != nil || run.State != domain.RunCreated || run.PendingApproval != nil || run.PendingOperation != nil || run.CurrentTurn != nil || run.SessionID != p.token.coords.SessionID || run.ConfigFingerprint != p.cfg.Fingerprint() || run.Workspace != p.child.scope.Workspace || run.PrevRunID != "" || run.ParentRunID != "" || run.ForkSource != nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	var payload struct {
		domain.RunCreatedPayload
		ConfigRef                *contract.Ref `json:"config_ref"`
		TaskRef                  *contract.Ref `json:"task_ref"`
		WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if json.Unmarshal(first.Payload, &payload) != nil || payload.Task != workflowAgentPrompt(p.definition.Nodes[0].Prompt, nil, nil) || payload.TaskRef == nil || payload.TaskRef.MediaType != workflowRunLinkMediaType || payload.ConfigRef == nil || payload.WorkflowMaxModelRequests != p.snapshot.GoalDAGClaimIntent.MaxModelRequests || len(payload.PriorContextRef) != 0 {
		return out, ErrTaskConflict
	}
	link := workflowRunLink{WorkflowID: string(p.created.WorkflowID), StepID: taskWorkerStepID, MaxModelRequests: payload.WorkflowMaxModelRequests}
	raw, e := boot.Artifacts.OpenBounded(*payload.TaskRef, 16*1024)
	if e != nil || !bytes.Equal(raw, contract.MustEncodeRedactedJSON(link)) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = checkRunArtifactReferences(events, p.child.scope.StateDir, p.child.hash); e != nil {
		return out, e
	}
	if e = checkFrozenRunContract(events, p.child.scope.StateDir, p.child.hash); e != nil {
		return out, e
	}
	manifest, e := scopedPermissionRegistryDigestV1(boot.Registry)
	if e != nil {
		return out, e
	}
	loopManifest, e := canonicaljson.Fingerprint("yifold-tool-registry-v1", struct {
		Tools []ports.ToolSpec `json:"tools"`
	}{boot.Loop.Tools.Specs()})
	if e != nil || loopManifest != manifest || boot.Loop.Tools.SideEffect("apply_patch") != contract.SideEffectWorkspace {
		return out, ErrTaskConflict
	}
	for _, name := range []string{"list_files", "read_file", "search_text"} {
		if boot.Loop.Tools.SideEffect(name) != contract.SideEffectNone {
			return out, ErrTaskConflict
		}
	}
	parent := p.token.witness.parent
	dirs, e := goalDAGScopedParentDirsV1(parent)
	if e != nil {
		return out, e
	}
	owner, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-owner-scope-v1", struct {
		Physical string
		UID      uint64
	}{parent.physical, uint64(os.Geteuid())})
	if e != nil {
		return out, e
	}
	principal, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-principal-v1", uint64(os.Geteuid()))
	if e != nil {
		return out, e
	}
	gd, e := p.plan.Digest()
	if e != nil {
		return out, e
	}
	nd, e := p.node.Digest()
	if e != nil {
		return out, e
	}
	anchor, e := canonicaljson.Fingerprint("yifold-scoped-permission-original-dag-anchor-v1", struct{ Owner, ParentScope, ParentTask, Acceptance, Graph, Grant, Node, Claim, AttachedTask, Plan, WorkflowCreated, WorkerStarted, RunCreated, Manifest string }{owner, p.plan.ParentScopeDigest, p.plan.ParentTaskDigest, p.plan.AcceptanceDigest, gd, p.token.witness.grant.GrantDigest, nd, p.token.witness.record.ClaimDigest, p.token.attachedTaskDigest, p.node.Plan.Digest, p.created.EventHash, started.EventHash, first.EventHash, manifest})
	if e != nil {
		return out, e
	}
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: p.child.hash, TaskID: string(p.current.ID), TaskRevision: p.current.Revision, SessionID: p.token.coords.SessionID, RunID: string(first.RunID), Role: "worker", ConfigFingerprint: p.cfg.Fingerprint(), ToolManifestDigest: manifest}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: intent.mode, ScopeKind: "goal", ScopeID: string(p.plan.GoalID), ScopeRevision: p.plan.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: issued, ExpiresAt: expires, Subjects: []contract.ScopedPermissionSubjectV1{subject}, Budget: intent.budget}
	for _, root := range intent.roots {
		review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: subject.RunID, Path: root})
	}
	if review.Validate() != nil {
		return out, ErrTaskConflict
	}
	// Pin actual parent base and native journal across all observation reads.
	after, e := goalDAGScopedHotJournalV1(p.child)
	if e != nil || !goalDAGScopedSamePinsV1(jp, after) {
		return out, ErrTaskConflict
	}
	afterDirs, e := goalDAGScopedParentDirsV1(parent)
	if e != nil || !goalDAGScopedSamePinsV1(dirs, afterDirs) || boot.workspaceLock.RequireExistingPinned(workspaceLockPath(p.child.scope.StateDir, p.child.hash), intent.lockPin) != nil {
		return out, ErrTaskConflict
	}
	return goalDAGScopedSourceV1{parentDirs: dirs, childJournal: jp, review: review, owner: owner, principal: principal}, nil
}

func goalDAGScopedSourceMatchesV1(a, b goalDAGScopedSourceV1) bool {
	return a.owner == b.owner && a.principal == b.principal && reflect.DeepEqual(a.review, b.review) && goalDAGScopedSamePinsV1(a.parentDirs, b.parentDirs) && goalDAGScopedSamePinsV1(a.childJournal, b.childJournal)
}

func issueGoalDAGScopedConsentBeforeModelV1(ctx context.Context, service Service, p *goalDAGFirstWorkerPermitV1, started workflow.Event, boot *Boot, first domain.Event, intent *goalDAGScopedConsentIntentV1) (*goalDAGScopedGrantOwnerV1, error) {
	// Attempt uncertainty is burned once. Existing opaque consent or history
	// cannot authorize another start, another child or a late existing Ask.
	if intent == nil || intent.self != intent || !intent.used.CompareAndSwap(false, true) || ctx == nil || p == nil || !p.live() || intent.token != p.token {
		return nil, ErrTaskConflict
	}
	now := time.Now()
	deadline, e := goalDAGScopedDeadlineV1(ctx, p, first, intent.ttl, now)
	if e != nil {
		return nil, e
	}
	authCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	source, e := goalDAGScopedSourceObserveV1(authCtx, service, p, started, boot, first, intent, now.UTC(), deadline.UTC())
	if e != nil {
		return nil, e
	}
	raw, e := contract.EncodeScopedPermissionReviewV1(source.review)
	if e != nil {
		return nil, e
	}
	d, e := source.review.ReviewDigest()
	if e != nil {
		return nil, e
	}
	challenge, e := scopedPermissionRandomV1("challenge_")
	if e != nil {
		return nil, e
	}
	epoch, e := scopedPermissionRandomV1("epoch_")
	if e != nil {
		return nil, e
	}
	review, e := contract.DecodeScopedPermissionReviewV1(raw)
	if e != nil {
		return nil, e
	}
	if !goalDAGScopedDeadlineCurrentV1(authCtx, p, first, deadline) {
		return nil, ErrTaskConflict
	}
	if e = intent.authenticate(authCtx, scopedPermissionNativeReviewV1{Review: review, ReviewDigest: d, ChallengeID: challenge, Intent: "grant", OwnerScopeDigest: source.owner, PrincipalDigest: source.principal}); e != nil {
		return nil, e
	}
	if !goalDAGScopedDeadlineCurrentV1(authCtx, p, first, deadline) {
		return nil, ErrTaskConflict
	}
	current, e := goalDAGScopedSourceObserveV1(authCtx, service, p, started, boot, first, intent, source.review.IssuedAt, source.review.ExpiresAt)
	if e != nil || !goalDAGScopedSourceMatchesV1(source, current) {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	grantID, e := scopedPermissionRandomV1("grant_")
	if e != nil {
		return nil, e
	}
	consentID, e := scopedPermissionRandomV1("consent_")
	if e != nil {
		return nil, e
	}
	at := time.Now().UTC()
	// Reuse the already frozen native decision proof domain; these fields are
	// merely immutable proof inputs, not a B171 consent controller or authority.
	proofInputs := scopedPermissionConsentV1{epoch: epoch, owner: source.owner, principal: source.principal, digest: d}
	proof, e := proofInputs.decisionProof("grant", challenge, "", consentID, at)
	if e != nil {
		return nil, e
	}
	grant := contract.ScopedPermissionGrantV1{Version: 1, GrantID: grantID, OwnerScopeDigest: source.owner, PrincipalDigest: source.principal, Review: source.review, ReviewDigest: d, ConsentID: consentID, ConsentProofDigest: proof, ApprovedAt: at}
	filename, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(grant)
	if e != nil {
		return nil, e
	}
	parent := p.token.witness.parent
	path := filepath.Join(filepath.Dir(parent.scope.databasePath(parent.hash)), filename)
	if !goalDAGScopedDeadlineCurrentV1(authCtx, p, first, deadline) {
		return nil, ErrTaskConflict
	}
	pin, head, e := workflowsqlite.CreateScopedPermissionLedgerV1(authCtx, path, grant)
	if e != nil {
		return nil, e
	}
	// Distinct root locks are never nested: the original parent Grant/claim and
	// ledger physical directory are rechecked after the exclusive fsync. A late
	// or changed source leaves durable history HOLD, with no returned authority.
	current, e = goalDAGScopedSourceObserveV1(authCtx, service, p, started, boot, first, intent, source.review.IssuedAt, source.review.ExpiresAt)
	if e != nil || !goalDAGScopedSourceMatchesV1(source, current) || !goalDAGScopedDeadlineCurrentV1(authCtx, p, first, deadline) {
		return nil, errors.Join(workflowsqlite.ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	out := &goalDAGScopedGrantOwnerV1{permit: p, boot: boot, intent: intent, source: source, grant: grant, pin: pin, head: head, path: path, deadline: deadline}
	out.self = out
	return out, nil
}
