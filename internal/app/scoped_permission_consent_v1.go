//go:build darwin || linux

// [INPUT]: 私有宿主的原任务、原 Run、实际工具面及可信认证回调。
// [OUTPUT]: 单次审阅签发与撤销的原持久账本回执；不批准任何工具或执行。
// [POS]: 无序列化授权入口、无冷恢复 mint、无 Program 或跨工作区授权。
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// The callback is installed only by the trusted native host, never by a JSON
// consumer. A nil error means the complete review was explicitly shown and the
// current local OS user actually authenticated. No text proof is accepted.
type scopedPermissionNativeAuthenticateV1 func(context.Context, scopedPermissionNativeReviewV1) error

type scopedPermissionNativeReviewV1 struct {
	Review                                                                            contract.ScopedPermissionReviewV1
	ReviewDigest, ChallengeID, Intent, GrantDigest, OwnerScopeDigest, PrincipalDigest string
}

type scopedPermissionConsentStatusV1 struct {
	State, GrantDigest string
	Head               contract.ScopedPermissionHeadV1
}

type scopedPermissionConsentSourceV1 struct {
	scope                                  goalDAGObservedScopeV1
	dir, lock                              os.FileInfo
	journal                                goalDAGWorkerJournalPinsV1
	row                                    task.Task
	assignment                             task.Assignment
	createdHash, askHash, manifest, anchor string
	subject                                contract.ScopedPermissionSubjectV1
}

type scopedPermissionConsentV1 struct {
	mu                             sync.Mutex
	self                           *scopedPermissionConsentV1
	sourceScope                    goalDAGObservedScopeV1
	registry                       assembledToolRegistry
	authenticate                   scopedPermissionNativeAuthenticateV1
	owner, principal, epoch, state string
	source                         scopedPermissionConsentSourceV1
	rawReview                      []byte
	digest, challenge              string
	deadline                       time.Time
	cancel                         context.CancelFunc
	grant                          contract.ScopedPermissionGrantV1
	path                           string
	pin                            workflowsqlite.ScopedPermissionLedgerPinV1
	head                           contract.ScopedPermissionHeadV1
}

func scopedPermissionRandomV1(prefix string) (string, error) {
	var b [24]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

func newScopedPermissionConsentV1(scope TaskScope, registry assembledToolRegistry, authenticate scopedPermissionNativeAuthenticateV1) (*scopedPermissionConsentV1, error) {
	// First private route is deliberately local file-edit only, not a general
	// project registration, arbitrary extension, verifier or delegated scope.
	cfg := scope.Config
	if registry == nil || (reflect.ValueOf(registry).Kind() == reflect.Pointer && reflect.ValueOf(registry).IsNil()) || authenticate == nil || config.Validate(cfg) != nil || cfg.Policy.Write != "ask" || !cfg.Tools.FileEditOnly || cfg.MCP != nil || len(cfg.Hooks) != 0 || registry.RequiresRequestScope() {
		return nil, ErrTaskConflict
	}
	if _, e := scopedPermissionRegistryDigestV1(registry); e != nil {
		return nil, e
	}
	s, e := observeGoalDAGScopeV1(scope)
	if e != nil {
		return nil, e
	}
	if e = s.pinDatabases(false); e != nil {
		return nil, e
	}
	for _, p := range []string{s.scope.StateDir, filepath.Join(s.scope.StateDir, "workspaces"), filepath.Dir(s.scope.databasePath(s.hash))} {
		if _, e = projectVerificationPairPrivateDir(p); e != nil {
			return nil, e
		}
	}
	owner, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-owner-scope-v1", struct {
		Physical string
		UID      uint64
	}{s.physical, uint64(os.Geteuid())})
	if e != nil {
		return nil, e
	}
	principal, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-principal-v1", uint64(os.Geteuid()))
	if e != nil {
		return nil, e
	}
	epoch, e := scopedPermissionRandomV1("epoch_")
	if e != nil {
		return nil, e
	}
	c := &scopedPermissionConsentV1{sourceScope: s, registry: registry, authenticate: authenticate, owner: owner, principal: principal, epoch: epoch, state: "new"}
	c.self = c
	return c, nil
}

func scopedPermissionRegistryDigestV1(registry assembledToolRegistry) (string, error) {
	if registry == nil || !reflect.DeepEqual(registry.Names(), []string{"list_files", "read_file", "search_text", "apply_patch"}) || registry.SideEffect("apply_patch") != contract.SideEffectWorkspace {
		return "", ErrTaskConflict
	}
	for _, n := range registry.Names()[:3] {
		if registry.SideEffect(n) != contract.SideEffectNone {
			return "", ErrTaskConflict
		}
	}
	specs := registry.Specs()
	if len(specs) != 4 {
		return "", ErrTaskConflict
	}
	for i, s := range specs {
		if s.Name != registry.Names()[i] {
			return "", ErrTaskConflict
		}
	}
	expected, e := canonicaljson.Fingerprint("yifold-tool-registry-v1", struct {
		Tools []ports.ToolSpec `json:"tools"`
	}{specs})
	if e != nil {
		return "", e
	}
	d, e := registry.Fingerprint()
	if e != nil || d != expected || !contract.ValidEvidenceDigest(d) {
		return "", errors.Join(ErrTaskConflict, e)
	}
	return d, nil
}

func (c *scopedPermissionConsentV1) observe(ctx context.Context, id TaskID, rev uint64, runID domain.RunID) (out scopedPermissionConsentSourceV1, err error) {
	if ctx == nil || ctx.Err() != nil || rev == 0 || !taskDeliverySelectionTaskID.MatchString(string(id)) || runID == "" || c.sourceScope.recheck() != nil {
		return out, ErrTaskConflict
	}
	s := c.sourceScope
	base := filepath.Dir(s.scope.databasePath(s.hash))
	dir, e := projectVerificationPairPrivateDir(base)
	if e != nil {
		return out, e
	}
	lockInfo, e := scopedPermissionExistingLockV1(workspaceLockPath(s.scope.StateDir, s.hash))
	if e != nil {
		return out, e
	}
	originalTask, e := experienceColdFileV1(s.scope.databasePath(s.hash))
	if e != nil || !os.SameFile(originalTask, s.databaseFiles[0]) {
		return out, ErrTaskConflict
	}
	row, assignments, e := tasksqlite.ReadColdTask(ctx, s.scope.databasePath(s.hash), id)
	if e != nil || row.ID != id || row.Revision != rev || row.WorkspaceHash != s.hash || row.State != task.Active || row.WorkflowBinding != nil || row.Completion != nil || row.Definition.IssueSource != nil || row.ValidateSchema() != nil || len(assignments) != 1 {
		return out, errors.Join(ErrTaskConflict, e)
	}
	a := assignments[0]
	if a.RunID != runID || a.Revision == 0 || a.Revision >= rev || a.ConfigFingerprint != s.configFingerprint || a.PreviousRunID != "" {
		return out, ErrTaskConflict
	}
	jp, e := goalDAGWorkerColdPinV1(s)
	if e != nil {
		return out, e
	}
	j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, goalDAGWorkerJournalPathV1(s), jp.db)
	if e != nil {
		return out, e
	}
	events, e := j.Load(ctx, runID)
	e = errors.Join(e, j.Close())
	if e != nil || len(events) < 2 || !jp.unchanged(s) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	run, e := domain.Replay(events)
	if e != nil || requireTaskAssignmentRun(a, run, events[0], s.hash) != nil || run.Workspace != s.scope.Workspace || run.State != domain.RunRunning || run.PendingApproval == nil || run.PendingOperation != nil || run.ParentRunID != "" || run.ForkSource != nil || events[len(events)-1].Type != domain.EventApprovalRequested {
		return out, errors.Join(ErrTaskConflict, e)
	}
	manifest, e := scopedPermissionRegistryDigestV1(c.registry)
	if e != nil {
		return out, e
	}
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: s.hash, TaskID: string(id), TaskRevision: rev, SessionID: a.SessionID, RunID: string(runID), Role: "standalone", ConfigFingerprint: a.ConfigFingerprint, ToolManifestDigest: manifest}
	if !subject.Valid() {
		return out, ErrTaskConflict
	}
	anchor, e := canonicaljson.Fingerprint("yifold-scoped-permission-original-task-anchor-v1", struct {
		Owner                 string
		Row                   task.Task
		Assignment            task.Assignment
		CreatedHash, Manifest string
	}{c.owner, row, a, events[0].EventHash, manifest})
	if e != nil {
		return out, e
	}
	after, e := experienceColdFileV1(s.scope.databasePath(s.hash))
	if e != nil || !sameExperienceFileV1(originalTask, after) || s.recheck() != nil || !jp.unchanged(s) {
		return out, ErrTaskConflict
	}
	return scopedPermissionConsentSourceV1{scope: s, dir: dir, lock: lockInfo, journal: jp, row: row, assignment: a, createdHash: events[0].EventHash, askHash: events[len(events)-1].EventHash, manifest: manifest, anchor: anchor, subject: subject}, nil
}

func scopedPermissionExistingLockV1(path string) (os.FileInfo, error) {
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, ErrTaskConflict
	}
	return info, nil
}

func (c *scopedPermissionConsentV1) currentPhysical() bool {
	if c.source.scope.recheck() != nil {
		return false
	}
	dir, e := projectVerificationPairPrivateDir(filepath.Dir(c.source.scope.scope.databasePath(c.source.scope.hash)))
	return e == nil && os.SameFile(dir, c.source.dir)
}

func (c *scopedPermissionConsentV1) current(ctx context.Context) bool {
	if !c.currentPhysical() || !c.source.journal.unchanged(c.source.scope) {
		return false
	}
	s, e := c.observe(ctx, c.source.row.ID, c.source.row.Revision, c.source.assignment.RunID)
	return e == nil && s.anchor == c.source.anchor && s.askHash == c.source.askHash && reflect.DeepEqual(s.subject, c.source.subject) && os.SameFile(s.dir, c.source.dir) && os.SameFile(s.lock, c.source.lock) && os.SameFile(s.journal.db, c.source.journal.db)
}

func (c *scopedPermissionConsentV1) presentation(intent, challenge, grant string) (scopedPermissionNativeReviewV1, error) {
	p, e := contract.DecodeScopedPermissionReviewV1(c.rawReview)
	if e != nil {
		return scopedPermissionNativeReviewV1{}, e
	}
	return scopedPermissionNativeReviewV1{Review: p, ReviewDigest: c.digest, ChallengeID: challenge, Intent: intent, GrantDigest: grant, OwnerScopeDigest: c.owner, PrincipalDigest: c.principal}, nil
}

func (c *scopedPermissionConsentV1) review(ctx context.Context, id TaskID, rev uint64, run domain.RunID, mode contract.ScopedPermissionModeV1, roots []string, budget contract.ScopedPermissionBudgetV1, ttl time.Duration) (scopedPermissionNativeReviewV1, error) {
	var zero scopedPermissionNativeReviewV1
	if c == nil || c.self != c {
		return zero, ErrTaskConflict
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != "new" || ttl <= 0 || ttl > contract.ScopedPermissionMaxLifetimeV1 || budget.MaxPrograms != 0 || len(roots) == 0 {
		return zero, ErrTaskConflict
	}
	s, e := c.observe(ctx, id, rev, run)
	if e != nil {
		return zero, e
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(s.scope.scope.StateDir, s.scope.hash), s.lock)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	c.source = s
	if !c.current(ctx) {
		return zero, ErrTaskConflict
	}
	now := time.Now()
	r := contract.ScopedPermissionReviewV1{Version: 1, Mode: mode, ScopeKind: "goal", ScopeID: string(id), ScopeRevision: rev, ScopeAnchorDigest: s.anchor, IssuedAt: now.UTC(), ExpiresAt: now.Add(ttl).UTC(), Subjects: []contract.ScopedPermissionSubjectV1{s.subject}, Budget: budget}
	for _, p := range roots {
		r.PatchRoots = append(r.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: string(run), Path: p})
	}
	raw, e := contract.EncodeScopedPermissionReviewV1(r)
	if e != nil {
		return zero, e
	}
	digest, e := r.ReviewDigest()
	if e != nil {
		return zero, e
	}
	challenge, e := scopedPermissionRandomV1("challenge_")
	if e != nil {
		return zero, e
	}
	c.rawReview, c.digest, c.challenge, c.deadline, c.state = raw, digest, challenge, now.Add(ttl), "pending"
	return c.presentation("grant", challenge, "")
}

func (c *scopedPermissionConsentV1) decisionProof(intent, challenge, grant, decision string, at time.Time) (string, error) {
	return canonicaljson.Fingerprint("yifold-scoped-permission-authenticated-native-decision-v1", struct {
		Epoch, Owner, Principal, Review, Intent, Challenge, Grant, Decision string
		At                                                                  time.Time
	}{c.epoch, c.owner, c.principal, c.digest, intent, challenge, grant, decision, at})
}
func (c *scopedPermissionConsentV1) status() scopedPermissionConsentStatusV1 {
	d, _ := c.grant.Digest()
	return scopedPermissionConsentStatusV1{State: c.state, GrantDigest: d, Head: c.head}
}
func (c *scopedPermissionConsentV1) cancelReview() {
	if c == nil || c.self != c {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == "pending" || c.state == "authenticating" {
		c.state = "burned"
		if c.cancel != nil {
			c.cancel()
		}
	}
}

func (c *scopedPermissionConsentV1) issue(ctx context.Context, challenge, digest string) (scopedPermissionConsentStatusV1, error) {
	var zero scopedPermissionConsentStatusV1
	if c == nil || c.self != c || ctx == nil {
		return zero, ErrTaskConflict
	}
	c.mu.Lock()
	if c.state != "pending" || challenge != c.challenge || digest != c.digest || ctx.Err() != nil || !time.Now().Before(c.deadline) {
		out := c.status()
		c.mu.Unlock()
		return out, ErrTaskConflict
	}
	p, e := c.presentation("grant", challenge, "")
	if e != nil {
		c.mu.Unlock()
		return zero, e
	}
	authCtx, cancel := context.WithDeadline(ctx, c.deadline)
	c.cancel = cancel
	c.state = "authenticating"
	c.mu.Unlock()
	e = c.authenticate(authCtx, p)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer cancel()
	if e != nil || authCtx.Err() != nil || c.state != "authenticating" || !time.Now().Before(c.deadline) {
		c.state = "burned"
		return c.status(), errors.Join(ErrTaskConflict, e, authCtx.Err())
	}
	c.state = "burned" // Unknown persisted attempts are never replayed.
	s := c.source.scope
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(s.scope.StateDir, s.hash), c.source.lock)
	if e != nil {
		return c.status(), e
	}
	defer lease.Release()
	if !c.current(authCtx) {
		return c.status(), ErrTaskConflict
	}
	p, e = c.presentation("grant", challenge, "")
	if e != nil || !p.Review.ActiveAt(time.Now().UTC()) {
		return c.status(), ErrTaskConflict
	}
	id, e := scopedPermissionRandomV1("grant_")
	if e != nil {
		return c.status(), e
	}
	cid, e := scopedPermissionRandomV1("consent_")
	if e != nil {
		return c.status(), e
	}
	at := time.Now().UTC()
	proof, e := c.decisionProof("grant", challenge, "", cid, at)
	if e != nil {
		return c.status(), e
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: id, OwnerScopeDigest: c.owner, PrincipalDigest: c.principal, Review: p.Review, ReviewDigest: c.digest, ConsentID: cid, ConsentProofDigest: proof, ApprovedAt: at}
	filename, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
	if e != nil {
		return c.status(), e
	}
	path := filepath.Join(filepath.Dir(s.scope.databasePath(s.hash)), filename)
	pin, head, e := workflowsqlite.CreateScopedPermissionLedgerV1(authCtx, path, g)
	if e != nil {
		return c.status(), e
	}
	c.grant, c.path, c.pin, c.head = g, path, pin, head
	if !c.current(authCtx) || authCtx.Err() != nil || !time.Now().Before(c.deadline) {
		return c.status(), workflowsqlite.ErrScopedPermissionLedgerUnconfirmedV1
	}
	c.state = "issued"
	return c.status(), nil
}

func (c *scopedPermissionConsentV1) revoke(ctx context.Context, challenge, digest string) (scopedPermissionConsentStatusV1, error) {
	var zero scopedPermissionConsentStatusV1
	if c == nil || c.self != c || ctx == nil {
		return zero, ErrTaskConflict
	}
	c.mu.Lock()
	if c.state != "issued" || challenge != c.challenge || digest != c.digest || ctx.Err() != nil {
		out := c.status()
		c.mu.Unlock()
		return out, ErrTaskConflict
	}
	fresh, e := scopedPermissionRandomV1("challenge_")
	if e != nil {
		c.mu.Unlock()
		return zero, e
	}
	gd, e := c.grant.Digest()
	if e != nil {
		c.mu.Unlock()
		return zero, e
	}
	p, e := c.presentation("revoke", fresh, gd)
	if e != nil {
		c.mu.Unlock()
		return zero, e
	}
	authCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	c.state = "revoking"
	c.mu.Unlock()
	e = c.authenticate(authCtx, p)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer cancel()
	if e != nil || authCtx.Err() != nil || c.state != "revoking" {
		c.state = "burned"
		return c.status(), errors.Join(ErrTaskConflict, e, authCtx.Err())
	}
	c.state = "burned"
	s := c.source.scope
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(s.scope.StateDir, s.hash), c.source.lock)
	if e != nil {
		return c.status(), e
	}
	defer lease.Release()
	// Revocation intentionally does not depend on unchanged Task state or
	// remaining wall time: an owner may revoke even after the task changed.
	if !c.currentPhysical() {
		return c.status(), ErrTaskConflict
	}
	cid, e := scopedPermissionRandomV1("consent_")
	if e != nil {
		return c.status(), e
	}
	proof, e := c.decisionProof("revoke", fresh, gd, cid, time.Now().UTC())
	if e != nil {
		return c.status(), e
	}
	r := contract.ScopedPermissionRevocationV1{PrincipalDigest: c.principal, ConsentID: cid, ConsentProofDigest: proof}
	receipt, e := workflowsqlite.RevokeScopedPermissionLedgerV1(authCtx, c.path, c.pin, c.grant, c.head, r)
	if e != nil || !receipt.Confirmed {
		return c.status(), errors.Join(workflowsqlite.ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	c.head = receipt.Head
	if !c.currentPhysical() {
		return c.status(), workflowsqlite.ErrScopedPermissionLedgerUnconfirmedV1
	}
	c.state = "revoked"
	return c.status(), nil
}
