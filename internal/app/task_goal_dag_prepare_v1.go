// [INPUT]: 原 Goal 图的独占领取、原子 Task/审阅计划和两个真实互斥作用域。
// [OUTPUT]: 仅原子 Task 的 schema9 prepared 证据；未创建工作流或运行。
// [POS]: 私有一次性领取→准备接口。崩溃/冲突后只能冷读 HOLD，不能从历史领取补跑。
package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

// goalDAGRootPreparationV1 is an internal cold observation only, not launch,
// capacity release, approval, or acceptance evidence.
type goalDAGRootPreparationV1 struct {
	ClaimRecorded bool
	Prepared      bool
	ParentCurrent bool
	ModeClear     bool
	GrantActive   bool
	ClaimDigest   string
	Task          task.Task
}

type goalDAGPreparationParentPinV1 struct {
	parent             goalDAGObservedScopeV1
	grant              goalDAGGrantRecordV1
	claim              goalDAGClaimRecordV1
	grantPin, claimPin goalSequenceFilePinV2
	baseInfo           os.FileInfo
	criterion          contract.AcceptanceCriterion
}

// The caller responsible for actual preparation first holds the parent lock.
// This helper never obtains a child lock and never writes any receipt.
func (service Service) captureGoalDAGPreparationParentV1(ctx context.Context, parent goalDAGObservedScopeV1, plan GoalDAGPlanV1, node GoalDAGNodeV1, grantDigest, claimDigest string) (goalDAGPreparationParentPinV1, error) {
	var zero goalDAGPreparationParentPinV1
	if ctx == nil || ctx.Err() != nil || parent.physical != plan.ParentScopeDigest || !validResidentDigest(grantDigest) || !validResidentDigest(claimDigest) {
		return zero, ErrTaskConflict
	}
	if e := parent.recheck(); e != nil {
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
	bi, e := base.Stat(".")
	if e != nil {
		return zero, e
	}
	grant, gpin, e := readGoalDAGGrantV1(base, plan, grantDigest)
	if e != nil {
		return zero, e
	}
	claim, cpin, e := readGoalDAGClaimV1(base, plan, grant, node)
	if e != nil || claim.ClaimDigest != claimDigest || len(claim.Prerequisites) != 0 {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGControlBaseContainsV1(control, base, gpin); e != nil {
		return zero, e
	}
	if e = goalDAGControlBaseContainsV1(control, base, cpin); e != nil {
		return zero, e
	}
	if e = parent.recheck(); e != nil {
		return zero, e
	}
	return goalDAGPreparationParentPinV1{parent: parent, grant: grant, claim: claim, grantPin: gpin, claimPin: cpin, baseInfo: bi}, nil
}

// obtainGoalDAGPreparationParentV1 releases the original parent lock before any
// child lock can be acquired. Only the current invocation's successful reserve
// may call this preparation path; a historical receipt is never resumed.
func (service Service) obtainGoalDAGPreparationParentV1(ctx context.Context, input TaskScope, plan GoalDAGPlanV1, node GoalDAGNodeV1, witness *goalDAGLiveWitnessV1) (goalDAGPreparationParentPinV1, error) {
	var zero goalDAGPreparationParentPinV1
	if !witness.preparing() {
		return zero, ErrTaskConflict
	}
	claim := witness.record
	parent, e := observeGoalDAGScopeV1(input)
	if e != nil {
		return zero, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return zero, e
	}
	if !sameGoalDAGLiveScopeV1(witness.parent, parent) {
		return zero, ErrTaskConflict
	}
	lease, e := acquireWorkspaceLock(parent.scope.StateDir, parent.hash)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxControlV1(parent.scope.StateDir); e != nil {
		return zero, e
	}
	v, e := service.recheckGoalDAGParentV1(ctx, parent, plan)
	if e != nil {
		return zero, e
	}
	c, structured, e := v.Definition.Contract()
	if e != nil || !structured {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	var criterion contract.AcceptanceCriterion
	for _, item := range c.Criteria {
		if item.ID == node.GoalCriterionID && item.Required {
			criterion = item
		}
	}
	if criterion.ID == "" {
		return zero, ErrTaskConflict
	}
	pin, e := service.captureGoalDAGPreparationParentV1(ctx, parent, plan, node, claim.GrantDigest, claim.ClaimDigest)
	if e != nil || !reflect.DeepEqual(pin.claim, claim) || !pin.grant.active(time.Now().UTC()) ||
		pin.grant != witness.grant || !os.SameFile(witness.baseInfo, pin.baseInfo) || !os.SameFile(witness.grantPin.Info, pin.grantPin.Info) || !os.SameFile(witness.claimPin.Info, pin.claimPin.Info) ||
		!bytes.Equal(witness.grantPin.Raw, pin.grantPin.Raw) || !bytes.Equal(witness.claimPin.Raw, pin.claimPin.Raw) || !reflect.DeepEqual(witness.criterion, criterion) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	pin.criterion = criterion
	if _, e = service.recheckGoalDAGParentV1(ctx, parent, plan); e != nil {
		return zero, e
	}
	if e = requireGoalDAGCurrentParentModeClearV1(ctx, parent, plan); e != nil {
		return zero, e
	}
	return pin, nil
}

// While a child lock is held, this performs only cold reads of the parent,
// never reacquires its mutable lock. Cross-database atomicity is not claimed.
func (service Service) verifyGoalDAGPreparationParentV1(ctx context.Context, pin goalDAGPreparationParentPinV1, plan GoalDAGPlanV1, node GoalDAGNodeV1, requireActive bool) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	current, e := service.captureGoalDAGPreparationParentV1(ctx, pin.parent, plan, node, pin.grant.GrantDigest, pin.claim.ClaimDigest)
	if e != nil || !os.SameFile(pin.baseInfo, current.baseInfo) || !os.SameFile(pin.grantPin.Info, current.grantPin.Info) || !os.SameFile(pin.claimPin.Info, current.claimPin.Info) ||
		!bytes.Equal(pin.grantPin.Raw, current.grantPin.Raw) || !bytes.Equal(pin.claimPin.Raw, current.claimPin.Raw) || current.grant != pin.grant || !reflect.DeepEqual(current.claim, pin.claim) {
		return errors.Join(ErrTaskConflict, e)
	}
	if requireActive {
		if _, e = service.recheckGoalDAGParentV1(ctx, pin.parent, plan); e != nil {
			return e
		}
		if e = requireGoalDAGCurrentParentModeClearV1(ctx, pin.parent, plan); e != nil {
			return e
		}
		if !pin.grant.active(time.Now().UTC()) {
			return ErrTaskConflict
		}
	}
	return nil
}

func goalDAGPreparationChildBindingV1(plan GoalDAGPlanV1, node GoalDAGNodeV1, pin goalDAGPreparationParentPinV1, original task.Task) (task.WorkflowBinding, error) {
	var zero task.WorkflowBinding
	digest, e := task.GoalDAGChildTaskDigestV1(original)
	nd, de := node.Digest()
	gd, ge := plan.Digest()
	if e != nil || de != nil || ge != nil || digest != node.TaskDigest || original.ID != node.TaskID || original.Revision != node.Plan.TaskRevision || original.WorkspaceHash != node.WorkspaceHash ||
		pin.claim.NodeDigest != nd || pin.claim.GraphDigest != gd || pin.grant.Decision.GraphDigest != gd || pin.claim.GrantDigest != pin.grant.GrantDigest || pin.claim.TaskID != node.TaskID || pin.claim.GoalCriterionID != node.GoalCriterionID || pin.claim.ChildCriterionID != node.ChildCriterionID || pin.claim.TaskDigest != node.TaskDigest || pin.claim.PlanDigest != node.Plan.Digest ||
		pin.claim.PhysicalScopeDigest != node.PhysicalScopeDigest || pin.claim.MaxModelRequests != node.MaxModelRequests {
		return zero, errors.Join(ErrTaskConflict, e, de, ge)
	}
	d := &task.GoalDAGClaimBindingV1{Version: 1, GoalID: plan.GoalID, GoalRevision: plan.GoalRevision, ParentScopeDigest: plan.ParentScopeDigest, ParentTaskDigest: plan.ParentTaskDigest, ParentAcceptanceDigest: plan.AcceptanceDigest,
		GraphDigest: gd, GrantDigest: pin.grant.GrantDigest, NodeDigest: nd, ClaimDigest: pin.claim.ClaimDigest, GoalCriterionID: node.GoalCriterionID, ChildCriterionID: node.ChildCriterionID,
		ChildTaskID: original.ID, ChildTaskRevision: original.Revision, ChildTaskDigest: digest, ChildUpdatedAt: original.UpdatedAt, ChildWorkspaceHash: node.WorkspaceHash, ChildStateScopeHash: node.StateScopeHash, ChildPhysicalScopeDigest: node.PhysicalScopeDigest, ChildAcceptanceDigest: original.Definition.AcceptanceDigest,
		DefinitionID: node.Definition.ID, DefinitionRevision: node.Definition.Revision, DefinitionArtifact: node.Definition.Artifact, PlanDigest: node.Plan.Digest, ConfigFingerprint: node.ConfigFingerprint, MaxModelRequests: node.MaxModelRequests}
	b := task.WorkflowBinding{WorkflowID: task.GoalDAGClaimWorkflowIDV1(d.ClaimDigest), PlanMode: task.GoalDAGClaimBindingModeV1, GoalDAGClaim: d, DefinitionID: d.DefinitionID, DefinitionRevision: d.DefinitionRevision, DefinitionArtifact: d.DefinitionArtifact, ConfigFingerprint: d.ConfigFingerprint, AuthorizedRevision: d.ChildTaskRevision, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: d.MaxModelRequests}
	if e = b.ValidateGoalDAGClaimV1(); e != nil {
		return zero, e
	}
	return b, nil
}

func goalDAGPreparationObserveChildV1(scope TaskScope, parent goalDAGObservedScopeV1, node GoalDAGNodeV1) (goalDAGObservedScopeV1, error) {
	child, e := observeGoalDAGScopeV1(scope)
	if e != nil {
		return goalDAGObservedScopeV1{}, e
	}
	if e = child.pinDatabases(true); e != nil {
		return goalDAGObservedScopeV1{}, e
	}
	if e = goalDAGDisjointV1(parent, child); e != nil {
		return goalDAGObservedScopeV1{}, e
	}
	if child.hash != node.WorkspaceHash || child.physical != node.PhysicalScopeDigest || child.stateHash != node.StateScopeHash || child.configFingerprint != node.ConfigFingerprint {
		return goalDAGObservedScopeV1{}, ErrTaskConflict
	}
	return child, nil
}

func goalDAGPreparationNoWorkflowV1(ctx context.Context, child goalDAGObservedScopeV1, id string) error {
	if len(child.databaseFiles) != 2 || id == "" {
		return ErrTaskConflict
	}
	// Exact sql.ErrNoRows is the only absence result. A joined corruption/drift
	// error that includes ErrNoRows is NOT absence.
	_, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.databaseFiles[1], child.hash, workflow.ID(id), nil)
	if e != sql.ErrNoRows {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// Recheck the same saved review using the reconstructed original unbound Task;
// after preparation the generic ordinary admission API must not be used.
func goalDAGPreparationCheckPlanV1(ctx context.Context, child goalDAGObservedScopeV1, node GoalDAGNodeV1, original task.Task) error {
	if e := child.recheck(); e != nil {
		return e
	}
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.hash, workflow.DefinitionID(node.Definition.ID))
	if e != nil || string(ref.ID) != node.Definition.ID || ref.Revision != node.Definition.Revision || ref.Artifact != node.Definition.Artifact {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = ref.Validate(); e != nil {
		return e
	}
	digestHex := strings.TrimPrefix(ref.Artifact.SHA256, "sha256:")
	if len(digestHex) != 64 || !validResidentDigest(ref.Artifact.SHA256) {
		return ErrTaskConflict
	}
	path := filepath.Join(manifestArtifactRoot(child.scope.StateDir, child.hash), "sha256", digestHex[:2], digestHex)
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != path {
		return errors.Join(ErrTaskConflict, e)
	}
	exact, e := readWorkflowDefinitionArtifact(child.scope.StateDir, child.hash, ref)
	if e != nil || exact.ProjectedBaseline != nil || exact.IssueSourceDigest != "" || exact.MaxModelRequests != node.MaxModelRequests {
		return errors.Join(ErrTaskConflict, e)
	}
	ready, e := compareSavedTaskPlan(ctx, child.scope, TaskView{Task: original}, node.Plan, exact, ref)
	if e != nil || ready.MaxModelRequests != node.MaxModelRequests {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = validateReviewedTaskExecutionDefinition(original, exact); e != nil {
		return e
	}
	if child.scope.Config.Tools.DelegateAsync {
		return errTaskBudgetAsyncDelegation
	}
	if e = validateHookConfiguration(child.scope.Config); e != nil {
		return e
	}
	if e = requireIsolatedVerificationState(child.scope.Workspace, child.scope.StateDir); e != nil {
		return e
	}
	if e = validateWorkflowRuntime(exact, child.scope.Config); e != nil {
		return e
	}
	return child.recheck()
}

func goalDAGPreparationChildStatusV1(ctx context.Context, child goalDAGObservedScopeV1, plan GoalDAGPlanV1, node GoalDAGNodeV1, pin goalDAGPreparationParentPinV1) (goalDAGRootPreparationV1, error) {
	out := goalDAGRootPreparationV1{ClaimRecorded: true, ClaimDigest: pin.claim.ClaimDigest}
	if e := child.recheck(); e != nil {
		return out, e
	}
	current, a, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), node.TaskID)
	if e != nil || len(a) != 0 || current.ValidateSchema() != nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	out.Task = current
	original := current
	if current.WorkflowBinding != nil {
		if current.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || !current.WorkflowBinding.HasGoalDAGClaimV1() || current.WorkflowBinding.GoalDAGClaim == nil {
			return out, ErrTaskConflict
		}
		d := current.WorkflowBinding.GoalDAGClaim
		original.SchemaVersion = task.SchemaVersion
		original.WorkflowBinding = nil
		original.Revision = d.ChildTaskRevision
		original.UpdatedAt = d.ChildUpdatedAt
	}
	want, e := goalDAGPreparationChildBindingV1(plan, node, pin, original)
	if e != nil {
		return out, e
	}
	if current.WorkflowBinding != nil {
		if !reflect.DeepEqual(*current.WorkflowBinding, want) || current.WorkflowBinding.Attached || current.Revision != node.Plan.TaskRevision+1 {
			return out, ErrTaskConflict
		}
		out.Prepared = true
	}
	if e = goalDAGPreparationCheckPlanV1(ctx, child, node, original); e != nil {
		return out, e
	}
	if e = goalDAGPreparationNoWorkflowV1(ctx, child, want.WorkflowID); e != nil {
		return out, e
	}
	return out, nil
}

// No generic Open: the original Task DB must already exist, retain the pinned
// identity, and have exactly the recognized schema (including trigger set).
func openGoalDAGPreparationChildV1(ctx context.Context, child goalDAGObservedScopeV1) (*tasksqlite.Store, error) {
	if len(child.databaseFiles) != 2 {
		return nil, ErrTaskConflict
	}
	if e := child.recheck(); e != nil {
		return nil, e
	}
	return tasksqlite.OpenExistingPinned(ctx, child.scope.databasePath(child.hash), child.databaseFiles[0])
}

// reserveAndPrepareGoalDAGRootV1 is deliberately private. There is no method
// which prepares from a previously persisted claim alone. An interruption after
// B120 reserve permanently consumes the claim slot; only cold observation remains.
func (service Service) reserveAndPrepareGoalDAGRootV1(ctx context.Context, parentInput TaskScope, plan GoalDAGPlanV1, grantDigest string, item GoalDAGPreviewItemV1) (goalDAGRootPreparationV1, error) {
	var zero goalDAGRootPreparationV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	normalized, e := plan.Normalize()
	if e != nil {
		return zero, e
	}
	plan = normalized
	node, found := goalDAGFindNodeV1(plan, item.TaskID)
	if !found || len(node.DependsOn) != 0 || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID {
		return zero, ErrTaskConflict
	}
	attempt, e := service.reserveGoalDAGRootWithWitnessV1(ctx, parentInput, plan, grantDigest, item)
	if e != nil {
		return zero, e
	}
	return service.prepareGoalDAGRootFromLiveWitnessV1(ctx, parentInput, plan, item, attempt.Witness)
}

// prepareGoalDAGRootFromLiveWitnessV1 can only consume the original in-memory
// witness returned by a successful reserve in this invocation. No cold status
// or receipt decoder can mint it, and any failed attempt permanently consumes it.
func (service Service) prepareGoalDAGRootFromLiveWitnessV1(ctx context.Context, parentInput TaskScope, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, witness *goalDAGLiveWitnessV1) (goalDAGRootPreparationV1, error) {
	var zero goalDAGRootPreparationV1
	if !witness.beginPrepare() {
		return zero, ErrTaskConflict
	}
	defer witness.failPrepare()
	claim := witness.record
	hold := goalDAGRootPreparationV1{ClaimRecorded: true, ClaimDigest: claim.ClaimDigest}
	if ctx == nil || ctx.Err() != nil {
		return hold, ErrTaskConflict
	}
	normalized, e := plan.Normalize()
	if e != nil {
		return hold, e
	}
	plan = normalized
	node, found := goalDAGFindNodeV1(plan, item.TaskID)
	nd, de := node.Digest()
	gd, ge := plan.Digest()
	if !found || de != nil || ge != nil || len(node.DependsOn) != 0 || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID || claim.TaskID != node.TaskID || claim.NodeDigest != nd || claim.GraphDigest != gd {
		return hold, errors.Join(ErrTaskConflict, de, ge)
	}
	pin, e := service.obtainGoalDAGPreparationParentV1(ctx, parentInput, plan, node, witness)
	if e != nil {
		return hold, e
	}
	child, e := goalDAGPreparationObserveChildV1(item.Scope, pin.parent, node)
	if e != nil {
		return hold, e
	}
	if !sameGoalDAGLiveScopeV1(witness.child, child) {
		return hold, ErrTaskConflict
	}
	lease, e := acquireWorkspaceLock(child.scope.StateDir, child.hash)
	if e != nil {
		return hold, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir); e != nil {
		return hold, e
	}
	if e = service.verifyGoalDAGPreparationParentV1(ctx, pin, plan, node, true); e != nil {
		return hold, e
	}
	if e = service.recheckGoalDAGClaimNodeV1(ctx, child, item, pin.criterion, node); e != nil {
		return hold, e
	}
	original, a, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), item.TaskID)
	if e != nil || len(a) != 0 {
		return hold, errors.Join(ErrTaskConflict, e)
	}
	b, e := goalDAGPreparationChildBindingV1(plan, node, pin, original)
	if e != nil {
		return hold, e
	}
	if e = goalDAGPreparationNoWorkflowV1(ctx, child, b.WorkflowID); e != nil {
		return hold, e
	}
	if e = goalDAGPreparationCheckPlanV1(ctx, child, node, original); e != nil {
		return hold, e
	}
	// Never open the child's mutable DB until its original row and reviewed plan
	// match. Dedicated CAS atomically rechecks original bytes and zero assignments.
	store, e := openGoalDAGPreparationChildV1(ctx, child)
	if e != nil {
		return hold, e
	}
	current, a, e := store.Read(ctx, item.TaskID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(current, original) {
		return hold, errors.Join(ErrTaskConflict, e, store.Close())
	}
	if e = current.PrepareGoalDAGClaimV1(b); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	current.UpdatedAt = time.Now().UTC()
	if e = service.verifyGoalDAGPreparationParentV1(ctx, pin, plan, node, true); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	if e = goalDAGPreparationCheckPlanV1(ctx, child, node, original); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	if e = goalDAGPreparationNoWorkflowV1(ctx, child, b.WorkflowID); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	if e = store.CommitGoalDAGClaimPreparationV1(ctx, current); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	if e = store.Close(); e != nil {
		return hold, e
	}
	out, e := goalDAGPreparationChildStatusV1(ctx, child, plan, node, pin)
	if e != nil || !out.Prepared {
		return hold, errors.Join(ErrTaskConflict, e)
	}
	if e = service.verifyGoalDAGPreparationParentV1(ctx, pin, plan, node, true); e != nil {
		return hold, e
	}
	taskDigest, de := canonicaljson.Fingerprint("yifold.goal-dag.prepared-task.v1", out.Task)
	bindingDigest, be := canonicaljson.Fingerprint("yifold.goal-dag.claim-binding.v1", out.Task.WorkflowBinding)
	if de != nil || be != nil || !witness.markPrepared(taskDigest, bindingDigest, out.Task.WorkflowBinding.WorkflowID, out.Task.Revision) {
		return hold, errors.Join(ErrTaskConflict, de, be)
	}
	out.ParentCurrent = true
	out.ModeClear = true
	out.GrantActive = true
	return out, nil
}

// Read the original private receipt + child only. A historical preparation can
// be observed after grant expiry or parent revision drift; it gains no authority.
func (service Service) readGoalDAGRootPreparationV1(ctx context.Context, parentInput TaskScope, plan GoalDAGPlanV1, grantDigest, claimDigest string, item GoalDAGPreviewItemV1) (goalDAGRootPreparationV1, error) {
	var zero goalDAGRootPreparationV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	normalized, e := plan.Normalize()
	if e != nil {
		return zero, e
	}
	plan = normalized
	node, found := goalDAGFindNodeV1(plan, item.TaskID)
	if !found || len(node.DependsOn) != 0 || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID {
		return zero, ErrTaskConflict
	}
	parent, e := observeGoalDAGScopeV1(parentInput)
	if e != nil {
		return zero, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return zero, e
	}
	pin, e := service.captureGoalDAGPreparationParentV1(ctx, parent, plan, node, grantDigest, claimDigest)
	if e != nil {
		return zero, e
	}
	child, e := goalDAGPreparationObserveChildV1(item.Scope, parent, node)
	if e != nil {
		return zero, e
	}
	out, e := goalDAGPreparationChildStatusV1(ctx, child, plan, node, pin)
	if e != nil {
		return out, e
	}
	if e = service.verifyGoalDAGPreparationParentV1(ctx, pin, plan, node, false); e != nil {
		return out, e
	}
	_, e = service.recheckGoalDAGParentV1(ctx, parent, plan)
	out.ParentCurrent = e == nil
	out.ModeClear = out.ParentCurrent && requireGoalDAGCurrentParentModeClearV1(ctx, parent, plan) == nil
	out.GrantActive = pin.grant.active(time.Now().UTC())
	return out, nil
}
