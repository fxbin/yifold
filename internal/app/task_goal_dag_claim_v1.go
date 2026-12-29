// [INPUT]: 只读 DAG 原图、显式人工批准摘要及原父/子作用域。
// [OUTPUT]: 原 Goal 修订的唯一授权回执与每标准一次性领取证据；不是执行授权。
// [POS]: 私有基础设施，不提供 CLI、调度或运行入口；未知领取永不重试。
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sort"
	"sync/atomic"
	"time"

	goalplan "github.com/fxbin/yifold/internal/app/internal/goal"
	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const goalDAGGrantMaxV1 = 24 * time.Hour
const goalDAGGrantFreshV1 = 5 * time.Minute

// Private input must eventually be formed from a trusted explicit operator approval,
// never from a model, history or preview. The digest does not authenticate the principal.
type goalDAGGrantDecisionV1 struct {
	GraphDigest           string    `json:"graph_digest"`
	Principal             string    `json:"principal"`
	ApprovalReceiptDigest string    `json:"approval_receipt_digest"`
	AcceptedAt            time.Time `json:"accepted_at"`
	ExpiresAt             time.Time `json:"expires_at"`
}

type goalDAGGrantRecordV1 struct {
	Kind                  string                 `json:"kind"`
	GoalID                TaskID                 `json:"goal_id"`
	GoalRevision          uint64                 `json:"goal_revision"`
	ParentScopeDigest     string                 `json:"parent_scope_digest"`
	ParentTaskDigest      string                 `json:"parent_task_digest"`
	AcceptanceDigest      string                 `json:"acceptance_digest"`
	MaxParallel           int                    `json:"max_parallel"`
	TotalMaxModelRequests uint64                 `json:"total_max_model_requests"`
	Decision              goalDAGGrantDecisionV1 `json:"decision"`
	GrantDigest           string                 `json:"grant_digest"`
}

func newGoalDAGGrantV1(plan GoalDAGPlanV1, d goalDAGGrantDecisionV1) (goalDAGGrantRecordV1, error) {
	digest, e := plan.Digest()
	if e != nil || digest != d.GraphDigest || !contract.ValidAcceptanceIdentifier(d.Principal) || !validResidentDigest(d.ApprovalReceiptDigest) || d.AcceptedAt.IsZero() || d.AcceptedAt.Location() != time.UTC || d.ExpiresAt.Location() != time.UTC || !d.ExpiresAt.After(d.AcceptedAt) || d.ExpiresAt.Sub(d.AcceptedAt) > goalDAGGrantMaxV1 {
		return goalDAGGrantRecordV1{}, errors.Join(ErrTaskConflict, e)
	}
	r := goalDAGGrantRecordV1{Kind: "goal_dag_grant_v1", GoalID: plan.GoalID, GoalRevision: plan.GoalRevision, ParentScopeDigest: plan.ParentScopeDigest, ParentTaskDigest: plan.ParentTaskDigest, AcceptanceDigest: plan.AcceptanceDigest, MaxParallel: plan.MaxParallel, TotalMaxModelRequests: plan.TotalMaxModelRequests, Decision: d}
	r.GrantDigest, e = canonicaljson.Fingerprint("yifold.goal-dag.grant.v1", r)
	return r, e
}

func (r goalDAGGrantRecordV1) active(now time.Time) bool {
	return now.Location() == time.UTC && !now.Before(r.Decision.AcceptedAt) && now.Before(r.Decision.ExpiresAt)
}
func (r goalDAGGrantRecordV1) fresh(now time.Time) bool {
	return r.active(now) && now.Sub(r.Decision.AcceptedAt) <= goalDAGGrantFreshV1
}

type goalDAGPrerequisiteV1 struct {
	TaskID      TaskID                          `json:"task_id"`
	NodeDigest  string                          `json:"node_digest"`
	ClaimDigest string                          `json:"claim_digest"`
	Accepted    goalplan.GoalDAGAcceptedProofV1 `json:"accepted"`
}

type goalDAGClaimRecordV1 struct {
	Kind                string                  `json:"kind"`
	GraphDigest         string                  `json:"graph_digest"`
	GrantDigest         string                  `json:"grant_digest"`
	TaskID              TaskID                  `json:"task_id"`
	GoalCriterionID     string                  `json:"goal_criterion_id"`
	ChildCriterionID    string                  `json:"child_criterion_id"`
	NodeDigest          string                  `json:"node_digest"`
	PhysicalScopeDigest string                  `json:"physical_scope_digest"`
	TaskDigest          string                  `json:"task_digest"`
	PlanDigest          string                  `json:"plan_digest"`
	MaxModelRequests    uint64                  `json:"max_model_requests"`
	Prerequisites       []goalDAGPrerequisiteV1 `json:"prerequisites"`
	ClaimedAt           time.Time               `json:"claimed_at"`
	ClaimDigest         string                  `json:"claim_digest"`
}

// In-memory only. A returned live witness must never be serialized or recreated
// from a cold receipt. The self check rejects copied values; phase acquisition is
// single-use even with concurrent goroutines. Failure never restores reserved.
const (
	goalDAGLiveReservedV1 uint32 = iota + 1
	goalDAGLivePreparingV1
	goalDAGLivePublishingV1
	goalDAGLivePreparedV1
	goalDAGLiveAttachedV1
	goalDAGLiveFailedV1
)

type goalDAGLiveWitnessV1 struct {
	self                                                          *goalDAGLiveWitnessV1
	phase                                                         atomic.Uint32
	attachOnce                                                    atomic.Bool // separate one-use attach token; matcher remains Prepared until actual CAS
	parent, child                                                 goalDAGObservedScopeV1
	grant                                                         goalDAGGrantRecordV1
	record                                                        goalDAGClaimRecordV1
	grantPin, claimPin                                            goalSequenceFilePinV2
	baseInfo                                                      os.FileInfo
	criterion                                                     contract.AcceptanceCriterion
	preparedTaskDigest, preparedBindingDigest, preparedWorkflowID string
	preparedRevision                                              uint64
}
type goalDAGClaimAttemptV1 struct {
	Record  goalDAGClaimRecordV1
	Witness *goalDAGLiveWitnessV1
}

func (w *goalDAGLiveWitnessV1) beginPrepare() bool {
	return w != nil && w.self == w && w.phase.CompareAndSwap(goalDAGLiveReservedV1, goalDAGLivePreparingV1)
}
func (w *goalDAGLiveWitnessV1) preparing() bool {
	return w != nil && w.self == w && w.phase.Load() == goalDAGLivePreparingV1
}
func (w *goalDAGLiveWitnessV1) failPrepare() {
	if w != nil && w.self == w {
		w.phase.CompareAndSwap(goalDAGLivePreparingV1, goalDAGLiveFailedV1)
	}
}

// This lane ends at prepared; it conveys no Workflow or Run launch authority.
func (w *goalDAGLiveWitnessV1) markPrepared(taskDigest, bindingDigest, workflowID string, revision uint64) bool {
	if w == nil || w.self != w || !validResidentDigest(taskDigest) || !validResidentDigest(bindingDigest) || workflowID == "" || revision == 0 ||
		!w.phase.CompareAndSwap(goalDAGLivePreparingV1, goalDAGLivePublishingV1) {
		return false
	}
	w.preparedTaskDigest, w.preparedBindingDigest, w.preparedWorkflowID, w.preparedRevision = taskDigest, bindingDigest, workflowID, revision
	w.phase.Store(goalDAGLivePreparedV1)
	return true
}
func sameGoalDAGLiveScopeV1(a, b goalDAGObservedScopeV1) bool {
	if a.scope.Workspace != b.scope.Workspace || a.scope.StateDir != b.scope.StateDir || a.hash != b.hash || a.physical != b.physical || a.stateHash != b.stateHash || a.configFingerprint != b.configFingerprint || a.roots.paths != b.roots.paths || len(a.databases) != len(b.databases) || len(a.databaseFiles) != len(b.databaseFiles) || len(a.databases) != len(a.databaseFiles) || len(b.databases) != len(b.databaseFiles) {
		return false
	}
	same := func(x, y os.FileInfo) bool { return x != nil && y != nil && os.SameFile(x, y) && x.Mode() == y.Mode() }
	for i := range a.roots.files {
		if !same(a.roots.files[i], b.roots.files[i]) {
			return false
		}
	}
	for i := range a.databases {
		if a.databases[i] != b.databases[i] || !same(a.databaseFiles[i], b.databaseFiles[i]) {
			return false
		}
	}
	return true
}

func goalDAGFindNodeV1(plan GoalDAGPlanV1, id TaskID) (GoalDAGNodeV1, bool) {
	for _, node := range plan.Nodes {
		if node.TaskID == id {
			return node, true
		}
	}
	return GoalDAGNodeV1{}, false
}

// Structural constructor only. A prerequisite digest is not accepted Task evidence;
// persistence for dependent nodes must await independent original attribution.
func newGoalDAGClaimV1(plan GoalDAGPlanV1, grant goalDAGGrantRecordV1, id TaskID, prerequisites []goalDAGPrerequisiteV1, at time.Time) (goalDAGClaimRecordV1, error) {
	normalized, e := plan.Normalize()
	if e != nil {
		return goalDAGClaimRecordV1{}, errors.Join(ErrTaskConflict, e)
	}
	want, e := newGoalDAGGrantV1(normalized, grant.Decision)
	node, found := goalDAGFindNodeV1(normalized, id)
	if e != nil || want != grant || !grant.active(at) || !found || len(prerequisites) != len(node.DependsOn) {
		return goalDAGClaimRecordV1{}, errors.Join(ErrTaskConflict, e)
	}
	nd, e := node.Digest()
	if e != nil {
		return goalDAGClaimRecordV1{}, e
	}
	prereqs := append(make([]goalDAGPrerequisiteV1, 0, len(prerequisites)), prerequisites...)
	sort.Slice(prereqs, func(i, j int) bool { return prereqs[i].TaskID < prereqs[j].TaskID })
	usedClaims, usedProofs := map[string]bool{}, map[string]bool{}
	for i, p := range prereqs {
		predecessor, ok := goalDAGFindNodeV1(normalized, p.TaskID)
		pd, e := predecessor.Digest()
		if !ok || e != nil || p.TaskID != node.DependsOn[i] || pd != p.NodeDigest || !validResidentDigest(p.ClaimDigest) || usedClaims[p.ClaimDigest] || p.Accepted.TaskRevision <= predecessor.Plan.TaskRevision || p.Accepted.TaskRevision > taskDeliverySelectionMaxJSInteger || p.Accepted.CriterionID != predecessor.ChildCriterionID || !validResidentDigest(p.Accepted.ProofDigest) || usedProofs[p.Accepted.ProofDigest] {
			return goalDAGClaimRecordV1{}, errors.Join(ErrTaskConflict, e)
		}
		usedClaims[p.ClaimDigest] = true
		usedProofs[p.Accepted.ProofDigest] = true
	}
	r := goalDAGClaimRecordV1{Kind: "goal_dag_claim_v1", GraphDigest: grant.Decision.GraphDigest, GrantDigest: grant.GrantDigest, TaskID: id, GoalCriterionID: node.GoalCriterionID, ChildCriterionID: node.ChildCriterionID, NodeDigest: nd, PhysicalScopeDigest: node.PhysicalScopeDigest, TaskDigest: node.TaskDigest, PlanDigest: node.Plan.Digest, MaxModelRequests: node.MaxModelRequests, Prerequisites: prereqs, ClaimedAt: at}
	r.ClaimDigest, e = canonicaljson.Fingerprint("yifold.goal-dag.claim.v1", r)
	return r, e
}

func goalDAGAbsentV1(base *os.Root, names ...string) error {
	for _, name := range names {
		if _, e := base.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	return nil
}

func readGoalDAGGrantV1(base *os.Root, plan GoalDAGPlanV1, digest string) (goalDAGGrantRecordV1, goalSequenceFilePinV2, error) {
	name, advance := goalDeferredNamesForGoalV1(plan.GoalID, plan.GoalRevision)
	r, raw, info, e := goalDeferredReceipt[goalDAGGrantRecordV1](base, name)
	if e != nil || len(raw) > goalContinuationReceiptLimit {
		return goalDAGGrantRecordV1{}, goalSequenceFilePinV2{}, errors.Join(ErrTaskConflict, e)
	}
	want, e := newGoalDAGGrantV1(plan, r.Decision)
	if e != nil || want != r || r.GrantDigest != digest || goalDAGAbsentV1(base, advance) != nil {
		return goalDAGGrantRecordV1{}, goalSequenceFilePinV2{}, errors.Join(ErrTaskConflict, e)
	}
	return r, goalSequenceFilePinV2{Name: name, Raw: raw, Info: info}, nil
}

func readGoalDAGClaimV1(base *os.Root, plan GoalDAGPlanV1, grant goalDAGGrantRecordV1, n GoalDAGNodeV1) (goalDAGClaimRecordV1, goalSequenceFilePinV2, error) {
	name := goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, n.GoalCriterionID)
	r, raw, info, e := goalDeferredReceipt[goalDAGClaimRecordV1](base, name)
	if e != nil || len(raw) > goalContinuationReceiptLimit {
		return goalDAGClaimRecordV1{}, goalSequenceFilePinV2{}, errors.Join(ErrTaskConflict, e)
	}
	want, e := newGoalDAGClaimV1(plan, grant, n.TaskID, r.Prerequisites, r.ClaimedAt)
	wantRaw, ce := canonicaljson.Marshal(want)
	if e != nil || ce != nil || !bytes.Equal(raw, wantRaw) {
		return goalDAGClaimRecordV1{}, goalSequenceFilePinV2{}, errors.Join(ErrTaskConflict, e, ce)
	}
	return r, goalSequenceFilePinV2{Name: name, Raw: raw, Info: info}, nil
}

func (service Service) recheckGoalDAGParentV1(ctx context.Context, parent goalDAGObservedScopeV1, plan GoalDAGPlanV1) (TaskView, error) {
	if ctx == nil {
		return TaskView{}, ErrTaskConflict
	}
	if ctx.Err() != nil || parent.physical != plan.ParentScopeDigest {
		return TaskView{}, errors.Join(ErrTaskConflict, ctx.Err())
	}
	if e := parent.recheck(); e != nil {
		return TaskView{}, e
	}
	v, d, e := service.goalDAGUnboundTaskV1(ctx, parent, plan.GoalID, plan.GoalRevision)
	if e != nil || d != plan.ParentTaskDigest {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	c, structured, e := v.Definition.Contract()
	if e != nil || !structured || c.Digest != plan.AcceptanceDigest {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	return v, nil
}

func goalDAGControlBaseContainsV1(control RuntimeHostControlScope, base *os.Root, pin goalSequenceFilePinV2) error {
	old, e := base.Stat(".")
	if e != nil {
		return e
	}
	current, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer current.Close()
	info, e := current.Stat(".")
	if e != nil || !os.SameFile(old, info) {
		return errors.Join(ErrTaskConflict, e)
	}
	return pin.verify(current)
}

// recordGoalDAGGrantV1 is private and intentionally unconnected to user or host routes.
// It rechecks parent/children while holding only the original parent lock. No child
// lock is retained; actual future dispatch must independently re-admit child state.
func (service Service) recordGoalDAGGrantV1(ctx context.Context, input TaskScope, preview GoalDAGPreviewV1, items []GoalDAGPreviewItemV1, decision goalDAGGrantDecisionV1) (goalDAGGrantRecordV1, error) {
	var zero goalDAGGrantRecordV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	plan, e := preview.Plan.Normalize()
	if e != nil || !preview.ReviewOnly || preview.Digest != decision.GraphDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	r, e := newGoalDAGGrantV1(plan, decision)
	if e != nil || !r.fresh(time.Now().UTC()) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	parent, e := observeGoalDAGScopeV1(input)
	if e != nil {
		return zero, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return zero, e
	}
	lease, e := acquireWorkspaceLock(parent.scope.StateDir, parent.hash)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxControlV1(parent.scope.StateDir); e != nil {
		return zero, e
	}
	if _, e = service.recheckGoalDAGParentV1(ctx, parent, plan); e != nil {
		return zero, e
	}
	current, e := service.PreviewGoalDAGV1(ctx, parent.scope, plan.GoalID, plan.GoalRevision, items, plan.MaxParallel)
	if e != nil || current.Digest != preview.Digest || !current.ReviewOnly {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = requireGoalDAGParentHistoryClearV1(ctx, parent, plan); e != nil {
		return zero, e
	}
	_, control, physical, e := goalContinuationScopeV1(parent.scope)
	if e != nil || physical != parent.physical {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	gn, an := goalDeferredNamesForGoalV1(plan.GoalID, plan.GoalRevision)
	names := []string{gn, an}
	for _, n := range plan.Nodes {
		names = append(names, goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, n.GoalCriterionID))
	}
	if e = goalDAGAbsentV1(base, names...); e != nil {
		return zero, e
	}
	if e = requireGoalDAGParentModeClearV1(ctx, parent, plan, base); e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(r)
	if e != nil || len(raw) > goalContinuationReceiptLimit || !r.fresh(time.Now().UTC()) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if _, e = service.recheckGoalDAGParentV1(ctx, parent, plan); e != nil {
		return zero, e
	}
	// fsync the parent state directory as well as the existing O_EXCL receipt directory.
	state, e := os.Open(parent.scope.StateDir)
	if e != nil {
		return zero, e
	}
	info, se := state.Stat()
	if se != nil || !os.SameFile(info, hostctrl.StateIdentity(control)) {
		_ = state.Close()
		return zero, errors.Join(ErrTaskConflict, se)
	}
	if e = errors.Join(state.Sync(), state.Close()); e != nil {
		return zero, e
	}
	if e = requireGoalDAGParentModeClearV1(ctx, parent, plan, base); e != nil {
		return zero, e
	}
	if e = writeResidentReceipt(base, gn, raw); e != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	got, pin, e := readGoalDAGGrantV1(base, plan, r.GrantDigest)
	if e != nil || got != r || !bytes.Equal(pin.Raw, raw) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGControlBaseContainsV1(control, base, pin); e != nil {
		return zero, e
	}
	if _, e = service.recheckGoalDAGParentV1(ctx, parent, plan); e != nil {
		return zero, e
	}
	// If a legacy claimant won since the absence scan, the grant stays consumed.
	if e = goalDAGAbsentV1(base, names[1:]...); e != nil {
		return zero, e
	}
	current, e = service.PreviewGoalDAGV1(ctx, parent.scope, plan.GoalID, plan.GoalRevision, items, plan.MaxParallel)
	if e != nil || current.Digest != preview.Digest || !r.active(time.Now().UTC()) {
		return zero, errors.Join(ErrTaskConflict, e) // consumed receipt is retained
	}
	if e = requireGoalDAGParentModeClearV1(ctx, parent, plan, base); e != nil || !r.active(time.Now().UTC()) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return r, nil
}

// recheckGoalDAGClaimNodeV1 reads the exact original Task, saved plan and
// runtime admission, not only the directory/database inode identity.
func (service Service) recheckGoalDAGClaimNodeV1(ctx context.Context, child goalDAGObservedScopeV1, item GoalDAGPreviewItemV1, criterion contract.AcceptanceCriterion, node GoalDAGNodeV1) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	if e := child.recheck(); e != nil {
		return e
	}
	fresh, e := service.observeGoalDAGNodeV1(ctx, child, item, criterion)
	if e != nil {
		return e
	}
	want, e := node.Digest()
	if e != nil {
		return e
	}
	got, e := fresh.Digest()
	if e != nil || want != got {
		return errors.Join(ErrTaskConflict, e)
	}
	return child.recheck()
}

// finalGoalDAGClaimCheckV1 never erases a consumed receipt on drift or expiry.
// This is still only a parent-ledger observation, not child-lock launch authority.
func (service Service) finalGoalDAGClaimCheckV1(ctx context.Context, parent, child goalDAGObservedScopeV1, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, criterion contract.AcceptanceCriterion, node GoalDAGNodeV1, grant goalDAGGrantRecordV1) error {
	if _, e := service.recheckGoalDAGParentV1(ctx, parent, plan); e != nil {
		return e
	}
	if e := service.recheckGoalDAGClaimNodeV1(ctx, child, item, criterion, node); e != nil {
		return e
	}
	if !grant.active(time.Now().UTC()) || ctx.Err() != nil {
		return ErrTaskConflict
	}
	return nil
}

// reserveGoalDAGRootV1 only writes a consumed intent; it does not attach a child,
// start or retry an operation. Until original child attribution exists, every
// persisted claim occupies capacity (including unknown/abandoned claims).
func (service Service) reserveGoalDAGRootV1(ctx context.Context, input TaskScope, plan GoalDAGPlanV1, grantDigest string, item GoalDAGPreviewItemV1) (goalDAGClaimRecordV1, error) {
	attempt, e := service.reserveGoalDAGRootWithWitnessV1(ctx, input, plan, grantDigest, item)
	return attempt.Record, e // evidence-only legacy private wrapper intentionally drops witness.
}

func (service Service) reserveGoalDAGRootWithWitnessV1(ctx context.Context, input TaskScope, plan GoalDAGPlanV1, grantDigest string, item GoalDAGPreviewItemV1) (goalDAGClaimAttemptV1, error) {
	var zero goalDAGClaimAttemptV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	normalized, e := plan.Normalize()
	if e != nil {
		return zero, e
	}
	plan = normalized
	n, found := goalDAGFindNodeV1(plan, item.TaskID)
	if !found || len(n.DependsOn) != 0 || len(item.DependsOn) != 0 || n.GoalCriterionID != item.GoalCriterionID || !validResidentDigest(grantDigest) {
		return zero, ErrTaskConflict
	}
	parent, e := observeGoalDAGScopeV1(input)
	if e != nil {
		return zero, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return zero, e
	}
	lease, e := acquireWorkspaceLock(parent.scope.StateDir, parent.hash)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxControlV1(parent.scope.StateDir); e != nil {
		return zero, e
	}
	view, e := service.recheckGoalDAGParentV1(ctx, parent, plan)
	if e != nil {
		return zero, e
	}
	acceptance, _, e := view.Definition.Contract()
	if e != nil {
		return zero, e
	}
	var criterion contract.AcceptanceCriterion
	for _, c := range acceptance.Criteria {
		if c.ID == n.GoalCriterionID && c.Required {
			criterion = c
		}
	}
	if criterion.ID == "" {
		return zero, ErrTaskConflict
	}
	child, e := observeGoalDAGScopeV1(item.Scope)
	if e != nil {
		return zero, e
	}
	if e = child.pinDatabases(true); e != nil {
		return zero, e
	}
	if e = goalDAGDisjointV1(parent, child); e != nil {
		return zero, e
	}
	if e = service.recheckGoalDAGClaimNodeV1(ctx, child, item, criterion, n); e != nil {
		return zero, e
	}
	_, control, physical, e := goalContinuationScopeV1(parent.scope)
	if e != nil || physical != parent.physical {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	if e = requireGoalDAGParentModeClearV1(ctx, parent, plan, base); e != nil {
		return zero, e
	}
	grant, gpin, e := readGoalDAGGrantV1(base, plan, grantDigest)
	if e != nil || !grant.active(time.Now().UTC()) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	claims := 0
	var prior []goalSequenceFilePinV2
	for _, candidate := range plan.Nodes {
		name := goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, candidate.GoalCriterionID)
		if e = goalDAGAbsentV1(base, name); e == nil {
			continue
		}
		if candidate.TaskID == n.TaskID {
			return zero, ErrTaskConflict
		}
		_, pin, se := readGoalDAGClaimV1(base, plan, grant, candidate)
		if se != nil {
			return zero, se
		} // old or damaged receipt blocks, never inferred as released.
		claims++
		prior = append(prior, pin)
	}
	if claims >= plan.MaxParallel {
		return zero, ErrTaskConflict
	}
	if e = service.finalGoalDAGClaimCheckV1(ctx, parent, child, plan, item, criterion, n, grant); e != nil {
		return zero, e
	}
	if e = goalDAGControlBaseContainsV1(control, base, gpin); e != nil {
		return zero, e
	}
	for _, pin := range prior {
		if e = pin.verify(base); e != nil {
			return zero, e
		}
	}
	r, e := newGoalDAGClaimV1(plan, grant, n.TaskID, nil, time.Now().UTC())
	if e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(r)
	if e != nil || len(raw) > goalContinuationReceiptLimit {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	name := goalContinuationClaimNameForCriterionV1(plan.GoalID, plan.GoalRevision, n.GoalCriterionID)
	if e = requireGoalDAGParentModeClearV1(ctx, parent, plan, base); e != nil || !grant.active(time.Now().UTC()) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = writeResidentReceipt(base, name, raw); e != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	got, pin, e := readGoalDAGClaimV1(base, plan, grant, n)
	if e != nil || got.ClaimDigest != r.ClaimDigest || !bytes.Equal(pin.Raw, raw) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGControlBaseContainsV1(control, base, pin); e != nil {
		return zero, e
	}
	if e = goalDAGControlBaseContainsV1(control, base, gpin); e != nil {
		return zero, e
	}
	if _, _, e = readGoalDAGGrantV1(base, plan, grant.GrantDigest); e != nil {
		return zero, e
	}
	if e = service.finalGoalDAGClaimCheckV1(ctx, parent, child, plan, item, criterion, n, grant); e != nil {
		return zero, e
	}
	for _, p := range prior {
		if e = p.verify(base); e != nil {
			return zero, e
		}
	}
	if e = requireGoalDAGParentModeClearV1(ctx, parent, plan, base); e != nil || !grant.active(time.Now().UTC()) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	// Pin the exact file objects observed by this successful O_EXCL operation.
	// Later B125 capture may prove the same bytes AND the same original inode,
	// never silently adopt a replacement that happens to contain identical bytes.
	baseInfo, e := base.Stat(".")
	if e != nil {
		return zero, e
	}
	w := &goalDAGLiveWitnessV1{parent: parent, child: child, grant: grant, record: r, grantPin: gpin, claimPin: pin, baseInfo: baseInfo, criterion: criterion}
	w.self = w
	w.phase.Store(goalDAGLiveReservedV1)
	return goalDAGClaimAttemptV1{Record: r, Witness: w}, nil
}
