//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

var errGoalDAGNativeBudgetCohortHoldV1 = errors.New("original native budget cohort retained; no retry or child permit")

type goalDAGNativeBudgetRoleFactsV1 struct {
	workerConfig, workerManifest, reviewConfig, reviewManifest string
	workerCap, reviewCap                                       uint64
}
type goalDAGNativeBudgetChildFactsV1 struct {
	child    goalDAGNativeSelectedChildFactsV1
	reviewer task.GoalDAGParentNativeMemberV1
}
type goalDAGParentNativeBudgetCohortV1 struct {
	self     *goalDAGParentNativeBudgetCohortV1
	owner    *goalDAGParentNativeBudgetOwnerV1
	current  task.Task
	claims   []task.GoalDAGParentCapacityClaimViewV1
	deadline time.Time
	children []goalDAGNativeBudgetChildFactsV1
}
type goalDAGNativeBudgetClaimCheckpointV1 func(task.ID, int) error

// Read the exact saved reviewed four-stage definition and both independent
// native role configs and registries. No Boot, provider creation or executor.
func goalDAGNativeBudgetRoleCoordinatesV1(ctx context.Context, child goalDAGObservedScopeV1, node GoalDAGNodeV1) (out goalDAGNativeBudgetRoleFactsV1, err error) {
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.hash, taskPlanDefinitionID(node.TaskID))
	if e != nil || string(ref.ID) != node.Definition.ID || ref.Revision != node.Definition.Revision || !reflect.DeepEqual(ref.Artifact, node.Definition.Artifact) {
		return out, ErrTaskConflict
	}
	d, e := readWorkflowDefinitionArtifact(child.scope.StateDir, child.hash, ref)
	if e != nil || len(d.Nodes) != 4 || d.StageModelBudgets == nil || d.Verification == nil || d.Nodes[0].ID != taskWorkerStepID || d.Nodes[2].ID != taskReviewStepID {
		return out, ErrTaskConflict
	}
	w, wpart, e := d.StageModelRequestLimitV1(taskWorkerStepID)
	r, rpart, re := d.StageModelRequestLimitV1(taskReviewStepID)
	if e != nil || re != nil || !wpart || !rpart || w == 0 || r == 0 || w > node.MaxModelRequests || r != node.MaxModelRequests-w {
		return out, ErrTaskConflict
	}
	wfp, wm, e := goalDAGParentScopedWorkerCoordinatesV1(ctx, child, node)
	if e != nil {
		return out, e
	}
	cfg, e := workflowConfiguredNode(child.scope.Config, &d, d.Nodes[2])
	if e != nil || cfg.Preset != config.PresetReadOnly || cfg.Policy.Write != "deny" || cfg.Policy.Exec != "deny" || cfg.Tools != (config.ToolsConfig{VerificationFilesOnly: true}) || len(cfg.Verification.Commands) != 0 || cfg.Verification.AutoAfterPatch || cfg.Budget.MaxApprovalWaitSeconds != 0 || len(cfg.Hooks) != 0 || cfg.MCP != nil || cfg.Skills != nil || cfg.Agent != nil || cfg.Telemetry.Enabled || len(cfg.AssistantAccess) != 0 || validateMinimalRunConfiguration(cfg) != nil || validateHookConfiguration(cfg) != nil {
		return out, ErrTaskConflict
	}
	workspace, hash, e := workspaceFor(child.scope.Workspace, cfg)
	if e != nil || hash != child.hash || workspace.Root != child.scope.Workspace {
		return out, ErrTaskConflict
	}
	registry, e := tools.NewRegistry(presetTools(workspace, tools.ExecCommand{}, cfg.Preset, cfg.Tools)...)
	if e != nil || !reflect.DeepEqual(registry.Names(), []string{"list_files", "read_file", "search_text"}) {
		return out, ErrTaskConflict
	}
	specs := registry.Specs()
	if len(specs) != 3 {
		return out, ErrTaskConflict
	}
	for j, n := range registry.Names() {
		if registry.SideEffect(n) != contract.SideEffectNone || specs[j].Name != n {
			return out, ErrTaskConflict
		}
	}
	expected, e := canonicaljson.Fingerprint("yifold-tool-registry-v1", struct {
		Tools []ports.ToolSpec `json:"tools"`
	}{specs})
	actual, ae := registry.Fingerprint()
	if e != nil || ae != nil || expected != actual || !contract.ValidEvidenceDigest(actual) || child.recheck() != nil || ctx.Err() != nil {
		return out, ErrTaskConflict
	}
	return goalDAGNativeBudgetRoleFactsV1{wfp, wm, cfg.Fingerprint(), actual, w, r}, nil
}
func (c goalDAGNativeBudgetChildFactsV1) recheck(ctx context.Context, s Service, roster task.GoalDAGParentNativeRosterV1) error {
	if e := c.child.recheck(ctx, s, task.Task{}, "", roster); e != nil {
		return e
	}
	return c.rolesExactV1(ctx)
}
func (c goalDAGNativeBudgetChildFactsV1) rolesExactV1(ctx context.Context) error {
	facts, e := goalDAGNativeBudgetRoleCoordinatesV1(ctx, c.child.child, c.child.node)
	w, r := c.child.member, c.reviewer
	if e != nil || w.Subject.Role != contract.SharedModelOutputWorkerV1 || r.Subject.Role != contract.SharedModelOutputReviewerV1 || r.PatchLeaf != nil || r.Subject.TaskID != w.Subject.TaskID || r.Subject.RunID == w.Subject.RunID || r.CreationEventID == w.CreationEventID || r.Subject.SessionID == w.Subject.SessionID || facts.workerConfig != w.Subject.ConfigFingerprint || facts.workerManifest != w.Subject.ToolManifestDigest || facts.workerCap != w.MaxModelRequests || facts.reviewConfig != r.Subject.ConfigFingerprint || facts.reviewManifest != r.Subject.ToolManifestDigest || facts.reviewCap != r.MaxModelRequests {
		return ErrTaskConflict
	}
	return nil
}

// All children must be pristine and each observed under its own original
// existing lock. Release each before taking the single parent mutation lease.
func (s Service) preflightGoalDAGNativeBudgetChildrenV1(ctx context.Context, o *goalDAGParentNativeBudgetOwnerV1, roster task.GoalDAGParentNativeRosterV1) ([]goalDAGNativeBudgetChildFactsV1, error) {
	a := o.budget.intent.activation
	criteria, structured, e := a.origin.Definition.Contract()
	if e != nil || !structured || len(roster.Members) != 2*len(a.items) {
		return nil, ErrTaskConflict
	}
	out := []goalDAGNativeBudgetChildFactsV1{}
	for _, m := range roster.Members {
		if m.Subject.Role != contract.SharedModelOutputWorkerV1 {
			continue
		}
		c := goalDAGNativeBudgetChildFactsV1{child: goalDAGNativeSelectedChildFactsV1{member: m}}
		for _, r := range roster.Members {
			if r.Subject.TaskID == m.Subject.TaskID && r.Subject.Role == contract.SharedModelOutputReviewerV1 {
				c.reviewer = r
				break
			}
		}
		for j, item := range a.items {
			if string(item.TaskID) == m.Subject.TaskID {
				c.child.item, c.child.child = item, a.children[j]
				break
			}
		}
		node, ok := goalDAGFindNodeV1(a.review.Graph, c.child.item.TaskID)
		if !ok {
			return nil, ErrTaskConflict
		}
		c.child.node = node
		for _, criterion := range criteria.Criteria {
			if criterion.ID == c.child.item.GoalCriterionID && criterion.Required {
				c.child.criterion = criterion
				break
			}
		}
		if c.child.criterion.ID == "" {
			return nil, ErrTaskConflict
		}
		c.child.locker, e = scopedPermissionExistingLockV1(c.child.lockPath())
		if e != nil {
			return nil, e
		}
		l, e := lock.AcquireExistingPinned(c.child.lockPath(), c.child.locker)
		if e != nil {
			return nil, e
		}
		e = func() error {
			if l.RequireExistingPinned(c.child.lockPath(), c.child.locker) != nil {
				return ErrTaskConflict
			}
			var assignments []task.Assignment
			c.child.original, assignments, e = tasksqlite.ReadColdTask(ctx, c.child.child.scope.databasePath(c.child.child.hash), c.child.item.TaskID)
			if e != nil || len(assignments) != 0 {
				return ErrTaskConflict
			}
			if e = c.recheck(ctx, s, roster); e != nil {
				return e
			}
			return l.RequireExistingPinned(c.child.lockPath(), c.child.locker)
		}()
		if e = errors.Join(e, l.Release()); e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	if len(out) != len(a.items) {
		return nil, ErrTaskConflict
	}
	return out, nil
}

func (o *goalDAGParentNativeBudgetOwnerV1) budgetCohortDeadlineV1() (time.Time, error) {
	if o == nil || o.self != o || o.budget == nil || o.budget.self != o.budget || o.budget.held.Load() || o.budget.intent == nil || o.budget.intent.nativeSelection == nil {
		return time.Time{}, ErrTaskConflict
	}
	return o.budget.intent.nativeSelection.deadlineV1(o.budget.intent, false)
}
func (o *goalDAGParentNativeBudgetOwnerV1) checkBudgetCohortStageV1(ctx context.Context, s Service, w *goalDAGParentBudgetMutationV1, row task.Task, children []goalDAGNativeBudgetChildFactsV1, completed int, deadline time.Time) error {
	budget := o.budget
	i, a := budget.intent, budget.intent.activation
	if ctx.Err() != nil || !time.Now().Before(deadline) || w == nil || w.owner != budget || !w.active.Load() || completed < 0 || completed > len(children) || goalDAGParentClaimScopePinsV1(a) != nil || budget.exactRow(ctx, w.lease, row) != nil || goalDAGParentClaimOriginV1(a, o.genesis, row) != nil {
		return ErrTaskConflict
	}
	local := budget.current.Load()
	if local == nil || !reflect.DeepEqual(*local, row) {
		return ErrTaskConflict
	}
	selected, e := i.nativeSelection.cloneV1(i)
	v, ve := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || ve != nil || v.Sequence != uint64(3+completed) || len(v.Claims) != completed || v.ActiveSlots != completed || v.NativeScope == nil || !reflect.DeepEqual(v.NativeScope.Selection, selected) || v.NativeScope.Grant != nil || v.NativeScope.Pin != nil || v.NativeScope.Snapshot != nil || v.NativeScope.Pending != nil || v.SharedOutput == nil || v.SharedOutput.Head == nil || v.SharedOutput.Head.Sequence != 0 || v.SharedOutput.ReservedRequests != 0 || v.SharedOutput.PendingRequests != 0 || v.SharedOutput.Breached || selected.Roster.ValidateSharedOutput(row.GoalDAGParentAuthority.Mandate, budget.mandate) != nil {
		return ErrTaskConflict
	}
	head, e := contract.SharedModelOutputGenesisHeadV1(budget.mandate.Review)
	if e != nil || head != *v.SharedOutput.Head || budget.checkIdentity(row, budget.identity, head) != nil {
		return ErrTaskConflict
	}
	for j, c := range children {
		claim, ce := selected.Roster.CurrentWorkerClaim(row, c.child.member.Subject)
		if j < completed {
			event := row.GoalDAGParentAuthority.Events[j+3]
			if ce != nil || claim.Parked || claim.LastAsk != nil || event.Kind != task.GoalDAGParentCapacityClaimV1 || event.TaskID != claim.TaskID || event.ClaimDigest != claim.ClaimDigest || claim.NodeDigest != c.child.member.NodeDigest || claim.PhysicalScopeDigest != c.child.member.PhysicalScopeDigest {
				return ErrTaskConflict
			}
		} else if ce == nil {
			return ErrTaskConflict
		}
		if c.recheck(ctx, s, selected.Roster) != nil {
			return ErrTaskConflict
		}
	}
	sources, e := budget.sources(ctx)
	if e != nil || len(sources) != len(selected.Roster.Members) {
		return ErrTaskConflict
	}
	for _, src := range sources {
		if src.State != workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1 || len(src.Events) != 0 {
			return ErrTaskConflict
		}
	}
	read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, budget.identity.LedgerPath, budget.identity.Pin, budget.identity.ParentTaskID, budget.mandate.Review, head, budget.sources)
	if e != nil || len(read.Events) != 0 || budget.exactRow(ctx, w.lease, row) != nil || ctx.Err() != nil || !time.Now().Before(deadline) {
		return ErrTaskConflict
	}
	return nil
}

// One live original budget-only owner. Every single parent claim CAS is
// adopted under the same B212 mutation witness; a partial or unknown outcome
// poisons the owner. No child write, model, old callback or cold adoption.
func (s Service) claimGoalDAGParentNativeBudgetCohortV1(ctx context.Context, o *goalDAGParentNativeBudgetOwnerV1, checkpoint goalDAGNativeBudgetClaimCheckpointV1) (out *goalDAGParentNativeBudgetCohortV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.budget == nil || o.budget.held.Load() || !o.claimUsed.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	defer func() {
		if out == nil {
			o.budget.held.Store(true)
			retErr = errors.Join(retErr, errGoalDAGNativeBudgetCohortHoldV1)
		}
	}()
	deadline, e := o.budgetCohortDeadlineV1()
	if e != nil {
		return nil, e
	}
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	i := o.budget.intent
	selected, e := i.nativeSelection.cloneV1(i)
	if e != nil {
		return nil, e
	}
	children, e := s.preflightGoalDAGNativeBudgetChildrenV1(ac, o, selected.Roster)
	if e != nil {
		return nil, e
	}
	var confirmed task.Task
	var claims []task.GoalDAGParentCapacityClaimViewV1
	e = o.budget.withParentMutationV1(ac, func(c context.Context) error {
		w, ok := c.Value(goalDAGParentBudgetMutationKeyV1{}).(*goalDAGParentBudgetMutationV1)
		row := o.budget.current.Load()
		if !ok || row == nil || o.checkBudgetCohortStageV1(c, s, w, *row, children, 0, deadline) != nil {
			return ErrTaskConflict
		}
		for j, child := range children {
			prior := *row
			v, e := task.ReadGoalDAGParentCapacityV1(prior)
			if e != nil {
				return e
			}
			id := child.child.item.TaskID
			next, e := task.AdvanceGoalDAGParentCapacityV1(prior, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, id, nil, time.Now().UTC())
			if e != nil || o.checkBudgetCohortStageV1(c, s, w, prior, children, j, deadline) != nil {
				return ErrTaskConflict
			}
			receipt, e := tasksqlite.CommitGoalDAGParentCapacityV1(c, o.budget.parentPin, prior, next)
			if e != nil || !receipt.Confirmed || !reflect.DeepEqual(receipt.Current, next) {
				return ErrTaskConflict
			}
			if checkpoint != nil && checkpoint(id, j+1) != nil {
				return errGoalDAGNativeBudgetCohortHoldV1
			}
			if e = o.budget.adoptParentCapacityConfirmedV1(c, prior, receipt); e != nil {
				return e
			}
			row = o.budget.current.Load()
			if row == nil || o.checkBudgetCohortStageV1(c, s, w, *row, children, j+1, deadline) != nil {
				return ErrTaskConflict
			}
		}
		v, e := task.ReadGoalDAGParentCapacityV1(*row)
		if e != nil || len(v.Claims) != len(children) || o.checkBudgetCohortStageV1(c, s, w, *row, children, len(children), deadline) != nil {
			return ErrTaskConflict
		}
		confirmed, claims = *row, v.Claims
		return nil
	})
	if e != nil || confirmed.ID == "" || len(claims) != len(children) || ac.Err() != nil || !time.Now().Before(deadline) {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	out = &goalDAGParentNativeBudgetCohortV1{owner: o, current: confirmed, claims: claims, deadline: deadline, children: children}
	out.self = out
	return out, nil
}
