package app

// Reuse exact original standard plan, save and prepare; no Run or provider.
import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type SkillAuthorPlanReview struct {
	ReviewOnly                 bool     `json:"review_only"`
	ReviewDigest               string   `json:"review_digest"`
	OriginalAuthorReviewDigest string   `json:"original_author_review_digest"`
	OriginalClaimDigest        string   `json:"original_claim_digest"`
	ConfigFingerprint          string   `json:"config_fingerprint"`
	Plan                       TaskPlan `json:"plan"`
}
type SkillAuthorPlanObservation struct {
	Status                     string                 `json:"status"`
	OriginalAuthorReviewDigest string                 `json:"original_author_review_digest"`
	TaskID                     TaskID                 `json:"task_id,omitempty"`
	PlanDigest                 string                 `json:"plan_digest"`
	Definition                 *WorkflowDefinitionRef `json:"definition,omitempty"`
	Current                    *Task                  `json:"current,omitempty"`
}
type authorPlanReceipt struct {
	scope              authorCreateScope
	receipt            authorCreateReceipt
	body               []byte
	identity, rootInfo os.FileInfo
	view               TaskView
}

func (service Service) readAuthorPlanReceipt(ctx context.Context, source string, target TaskScope, run domain.RunID, command string, d SkillAuthorCreateDecision) (authorPlanReceipt, error) {
	return service.readAuthorPlanReceiptWithKind(ctx, source, target, run, command, d, false, false)
}
func (service Service) readAuthorPlanReceiptWithKind(ctx context.Context, source string, target TaskScope, run domain.RunID, observation string, d SkillAuthorCreateDecision, mcp, historical bool) (authorPlanReceipt, error) {
	if mcp && historical {
		target.Config = config.Defaults()
	}
	var z authorPlanReceipt
	if ctx == nil || ctx.Err() != nil || !skillAuthorCreateDecisionValid(d) || (!(mcp && historical) && (config.Validate(target.Config) != nil || target.Config.Preset != config.PresetCoding || target.Config.Policy.Write != "ask" || target.Config.Policy.Exec != "ask")) {
		return z, ErrTaskConflict
	}
	s, e := resolveAuthorCreateScopeWithKind(source, target, run, observation, mcp)
	if e != nil {
		return z, ErrTaskConflict
	}
	root, rootInfo, e := s.open(false)
	if e != nil {
		return z, e
	}
	defer root.Close()
	rec, raw, info, e := readAuthorCreateReceipt(root, s.slot)
	if e != nil || rec.Key != s.key || rec.Decision.ReviewDigest != d.ReviewDigest || !rec.Decision.AcceptedAt.Equal(d.AcceptedAt) || rec.Decision.Reason != d.Reason || (!(mcp && historical) && rec.ReviewConfigFingerprint != target.Config.Fingerprint()) {
		return z, ErrTaskConflict
	}
	current, e := service.readSkillAuthorTaskCreation(ctx, source, target, run, observation, d, mcp)
	if e != nil || current.Status != "created" || current.Current == nil || current.TaskID != rec.TaskID {
		return z, ErrTaskConflict
	}
	view, e := service.GetTask(ctx, target, rec.TaskID)
	if e != nil || !reflect.DeepEqual(view.Task, *current.Current) {
		return z, ErrTaskConflict
	}
	out := authorPlanReceipt{s, rec, raw, info, rootInfo, view}
	if !out.verify() {
		return z, ErrTaskConflict
	}
	return out, nil
}
func (a authorPlanReceipt) verify() bool {
	root, ri, e := a.scope.open(false)
	if e != nil {
		return false
	}
	defer root.Close()
	rec, raw, fi, e := readAuthorCreateReceipt(root, a.scope.slot)
	return e == nil && os.SameFile(ri, a.rootInfo) && os.SameFile(fi, a.identity) && bytes.Equal(raw, a.body) && rec == a.receipt
}

type authorPlanReviewInputs struct {
	run                        domain.RunID
	observation, workspaceHash string
	limit                      uint64
	mcp                        bool
	review                     func(TaskScope) (authorCreationDraftFacts, error)
	reviewCLI                  func(TaskScope) (SkillAuthorDraft, error)
}

// 保留真实CLI草案的来源类型，不能在转换成共享事实时丢掉新双步的精确定义约束。
func (q authorPlanReviewInputs) reviewFacts(scope TaskScope) (authorCreationDraftFacts, bool, error) {
	if q.reviewCLI != nil {
		if q.mcp || q.review != nil {
			return authorCreationDraftFacts{}, false, ErrTaskConflict
		}
		v, e := q.reviewCLI(scope)
		return authorCreationDraftFacts{v.ReviewDigest, v.SourceScopeDigest, v.TargetScopeDigest, v.ConfigFingerprint, v.MaxModelRequests, v.Definition}, v.DocumentedPractice != nil, e
	}
	if q.review == nil {
		return authorCreationDraftFacts{}, false, ErrTaskConflict
	}
	v, e := q.review(scope)
	return v, q.mcp, e
}

func (service Service) cliAuthorPlanInputs(ctx context.Context, source string, q SkillAuthorDraftQuery) authorPlanReviewInputs {
	return authorPlanReviewInputs{run: q.Learning.RunID, observation: q.CommandDigest, workspaceHash: q.Learning.WorkspaceHash, limit: q.MaxModelRequests, reviewCLI: func(scope TaskScope) (SkillAuthorDraft, error) {
		return service.ReviewSkillAuthorDraft(ctx, source, scope, q)
	}}
}
func (service Service) mcpAuthorPlanInputs(ctx context.Context, source string, q SkillMCPAuthorDraftQuery) authorPlanReviewInputs {
	return authorPlanReviewInputs{run: q.Learning.RunID, observation: q.ObservationDigest, workspaceHash: q.Learning.WorkspaceHash, limit: q.MaxModelRequests, mcp: true, review: func(scope TaskScope) (authorCreationDraftFacts, error) {
		v, e := service.ReviewSkillMCPAuthorDraft(ctx, source, scope, q)
		if e == nil && (!v.ReviewOnly || v.TaskCreated || v.CandidateCreated || v.ReuseAuthority || !v.CurrentCapabilityNotVerified || v.ValidationScope != "candidate_procedure_only") {
			e = ErrTaskConflict
		}
		return authorCreationDraftFacts{v.ReviewDigest, v.SourceScopeDigest, v.TargetScopeDigest, v.ConfigFingerprint, v.MaxModelRequests, v.Definition}, e
	}}
}
func (service Service) reviewAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillAuthorDraftQuery, d SkillAuthorCreateDecision) (SkillAuthorPlanReview, authorPlanReceipt, error) {
	if !q.Valid() {
		return SkillAuthorPlanReview{}, authorPlanReceipt{}, ErrTaskConflict
	}
	return service.reviewAuthorPlanWithKind(ctx, source, target, service.cliAuthorPlanInputs(ctx, source, q), d)
}

// The original MCP or documented-practice draft defines the author task, not merely its review digest.
func authorPlanDraftMatches(draft authorCreationDraftFacts, original authorPlanReceipt) bool {
	return draft.SourceScopeDigest == original.receipt.Key.SourceScopeDigest &&
		draft.TargetScopeDigest == original.receipt.Key.TargetScopeDigest &&
		draft.MaxModelRequests == original.receipt.ReviewedMaxModelRequests &&
		draft.ConfigFingerprint == original.receipt.ReviewConfigFingerprint &&
		reflect.DeepEqual(draft.Definition, original.view.Definition)
}

func (service Service) reviewAuthorPlanWithKind(ctx context.Context, source string, target TaskScope, q authorPlanReviewInputs, d SkillAuthorCreateDecision) (SkillAuthorPlanReview, authorPlanReceipt, error) {
	var z SkillAuthorPlanReview
	if q.review == nil && q.reviewCLI == nil {
		return z, authorPlanReceipt{}, ErrTaskConflict
	}
	a, e := service.readAuthorPlanReceiptWithKind(ctx, source, target, q.run, q.observation, d, q.mcp, false)
	if e != nil || a.scope.hash != q.workspaceHash || a.receipt.ReviewedMaxModelRequests != q.limit {
		return z, a, ErrTaskConflict
	}
	if a.view.State != task.Active || a.view.Revision != 1 || a.view.WorkflowBinding != nil || len(a.view.Assignments) != 0 || a.view.Workflow != nil {
		return z, a, ErrTaskConflict
	}
	draft, requireExactDraftDefinition, e := q.reviewFacts(target)
	if e != nil || draft.ReviewDigest != d.ReviewDigest || draft.ConfigFingerprint != a.receipt.ReviewConfigFingerprint {
		return z, a, ErrTaskConflict
	}
	if requireExactDraftDefinition && !authorPlanDraftMatches(draft, a) {
		return z, a, ErrTaskConflict
	}
	if _, _, e = service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(target), taskPlanDefinitionID(a.receipt.TaskID), 0); !errors.Is(e, ErrWorkflowDefinitionNotFound) {
		return z, a, ErrTaskConflict
	}
	plan, e := proposeTaskPlanWithLimit(a.view, 0, a.receipt.ReviewedMaxModelRequests)
	if e != nil || plan.TaskRevision != 1 || plan.TaskID != a.receipt.TaskID || plan.Definition.MaxModelRequests != a.receipt.ReviewedMaxModelRequests || !a.verify() || ctx.Err() != nil {
		return z, a, ErrTaskConflict
	}
	out := SkillAuthorPlanReview{ReviewOnly: true, OriginalAuthorReviewDigest: d.ReviewDigest, OriginalClaimDigest: residentDigest(a.body), ConfigFingerprint: a.receipt.ReviewConfigFingerprint, Plan: plan}
	domain := "yifold.skill-author-plan.review.v1"
	if q.mcp {
		domain = "yifold.skill-mcp-author-plan.review.v1"
	}
	out.ReviewDigest, e = canonicaljson.Fingerprint(domain, out)
	return out, a, e
}
func (service Service) ReviewSkillAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillAuthorDraftQuery, d SkillAuthorCreateDecision) (SkillAuthorPlanReview, error) {
	out, _, e := service.reviewAuthorPlan(ctx, source, target, q, d)
	return out, e
}

// ReviewSkillMCPAuthorPlan 核原MCP作者领取及批准上限，仅返回未执行的计划。
func (service Service) ReviewSkillMCPAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillMCPAuthorDraftQuery, d SkillAuthorCreateDecision) (SkillAuthorPlanReview, error) {
	if !q.Valid() {
		return SkillAuthorPlanReview{}, ErrTaskConflict
	}
	out, _, e := service.reviewAuthorPlanWithKind(ctx, source, target, service.mcpAuthorPlanInputs(ctx, source, q), d)
	return out, e
}

// PrepareSkillAuthorPlan is explicit preparation of one original plan.
// It never instantiates the Workflow or runs a model.
func (service Service) PrepareSkillAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillAuthorDraftQuery, d SkillAuthorCreateDecision, expectedReview string) (SkillAuthorPlanObservation, error) {
	if !q.Valid() {
		return SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest}, ErrTaskConflict
	}
	return service.prepareSkillAuthorPlanWithKind(ctx, source, target, service.cliAuthorPlanInputs(ctx, source, q), d, expectedReview)
}

// PrepareSkillMCPAuthorPlan 仅读原MCP作者领取、冻结原预算及准备独立任务，不执行。
func (service Service) PrepareSkillMCPAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillMCPAuthorDraftQuery, d SkillAuthorCreateDecision, expectedReview string) (SkillAuthorPlanObservation, error) {
	if !q.Valid() {
		return SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest}, ErrTaskConflict
	}
	return service.prepareSkillAuthorPlanWithKind(ctx, source, target, service.mcpAuthorPlanInputs(ctx, source, q), d, expectedReview)
}
func (service Service) prepareSkillAuthorPlanWithKind(ctx context.Context, source string, target TaskScope, q authorPlanReviewInputs, d SkillAuthorCreateDecision, expectedReview string) (SkillAuthorPlanObservation, error) {
	z := SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest}
	r, a, e := service.reviewAuthorPlanWithKind(ctx, source, target, q, d)
	if e != nil || r.ReviewDigest != expectedReview || !contract.ValidEvidenceDigest(expectedReview) {
		return z, ErrTaskConflict
	}
	check := func(scope TaskScope, hash string) (TaskView, error) {
		rr, aa, e := service.reviewAuthorPlanWithKind(ctx, source, scope, q, d)
		if e != nil || hash != a.scope.hash || !reflect.DeepEqual(rr, r) || !a.verify() || !aa.verify() {
			return TaskView{}, ErrTaskConflict
		}
		return aa.view, nil
	}
	saved, e := service.saveTaskPlanChecked(ctx, target, r.Plan.TaskID, r.Plan.TaskRevision, 0, r.Plan.Digest, a.receipt.ReviewedMaxModelRequests, "", nil, check)
	if e != nil {
		return z, e
	}
	if saved.ID != r.Plan.Definition.ID || saved.Revision != 1 || !reflect.DeepEqual(saved, r.Plan.Definition) || !a.verify() {
		return z, ErrTaskConflict
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: r.Plan.Digest}
	prepared, e := service.prepareAuthorPlanBinding(ctx, target, r.Plan.TaskID, anchor, r.ConfigFingerprint, func(locked TaskScope, hash string) error {
		if hash != a.scope.hash || locked.Workspace != target.Workspace || locked.StateDir != target.StateDir || !a.verify() || ctx.Err() != nil {
			return ErrTaskConflict
		}
		admission, e := service.CheckSingleTaskPlanAdmission(ctx, locked, r.Plan.TaskID, anchor)
		if e != nil || admission.ConfigFingerprint != r.ConfigFingerprint || admission.MaxModelRequests != a.receipt.ReviewedMaxModelRequests {
			return ErrTaskConflict
		}
		again, requireExactDraftDefinition, e := q.reviewFacts(locked)
		if e != nil || again.ReviewDigest != d.ReviewDigest || (requireExactDraftDefinition && !authorPlanDraftMatches(again, a)) || !a.verify() || ctx.Err() != nil {
			return ErrTaskConflict
		}
		return nil
	})
	if e != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || !a.verify() {
		return z, ErrTaskConflict
	}
	return service.readSkillAuthorPlanWithKind(ctx, source, target, q.run, q.observation, d, r.Plan.Digest, q.mcp)
}

// prepareAuthorPlanBinding is private to the author path. It runs the original
// proof under the *same* workspace lock as binding, not before waiting for it.
func (service Service) prepareAuthorPlanBinding(ctx context.Context, target TaskScope, id TaskID, anchor TaskPlanReviewAnchor, fingerprint string, check func(TaskScope, string) error) (TaskView, error) {
	if ctx == nil || ctx.Err() != nil || check == nil || config.Validate(target.Config) != nil || target.Config.Fingerprint() != fingerprint {
		return TaskView{}, ErrTaskConflict
	}
	if e := rejectResidentMiniMaxReservedMutationV1(target.StateDir); e != nil {
		return TaskView{}, e
	}
	scope, hash, e := target.resolve()
	if e != nil {
		return TaskView{}, e
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		return TaskView{}, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxReservedMutationV1(scope.StateDir); e != nil {
		return TaskView{}, e
	}
	if e = check(scope, hash); e != nil {
		return TaskView{}, e
	}
	if ctx.Err() != nil {
		return TaskView{}, ctx.Err()
	}
	return service.prepareReviewedTaskWorkflowLocked(ctx, scope, hash, id, anchor, fingerprint)
}

// Cold reports observed exact saved definition or exact prepared intent, not the
// causal identity of the previous caller, and not permission to start or retry.
func (service Service) ReadSkillAuthorPlan(ctx context.Context, source string, target TaskScope, run domain.RunID, command string, d SkillAuthorCreateDecision, expectedPlan string) (SkillAuthorPlanObservation, error) {
	return service.readSkillAuthorPlanWithKind(ctx, source, target, run, command, d, expectedPlan, false)
}

// ReadSkillMCPAuthorPlan 冷核原领取及保存/准备事实，不加载当前模型配置。
func (service Service) ReadSkillMCPAuthorPlan(ctx context.Context, source string, target TaskScope, run domain.RunID, observation string, d SkillAuthorCreateDecision, expectedPlan string) (SkillAuthorPlanObservation, error) {
	return service.readSkillAuthorPlanWithKind(ctx, source, target, run, observation, d, expectedPlan, true)
}
func (service Service) readSkillAuthorPlanWithKind(ctx context.Context, source string, target TaskScope, run domain.RunID, observation string, d SkillAuthorCreateDecision, expectedPlan string, mcp bool) (SkillAuthorPlanObservation, error) {
	if mcp {
		target.Config = config.Defaults()
	}
	out := SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest, PlanDigest: expectedPlan}
	if !contract.ValidEvidenceDigest(expectedPlan) {
		return out, ErrTaskConflict
	}
	a, e := service.readAuthorPlanReceiptWithKind(ctx, source, target, run, observation, d, mcp, mcp)
	if e != nil {
		return out, e
	}
	out.TaskID = a.receipt.TaskID
	def, ref, e := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(target), taskPlanDefinitionID(out.TaskID), 0)
	if e != nil {
		return out, e
	}
	if def.Revision != 1 || ref.Revision != 1 || def.MaxModelRequests != a.receipt.ReviewedMaxModelRequests || validateReviewedTaskExecutionDefinition(a.view.Task, def) != nil {
		return out, ErrTaskConflict
	}
	original, e := reviewedTaskPlan(a.view.Task, 1, def)
	if e != nil || original.Digest != expectedPlan || !a.verify() {
		return out, ErrTaskConflict
	}
	out.Status = "definition_observed"
	out.Definition = &ref
	current := a.view.Task
	out.Current = &current
	b := a.view.WorkflowBinding
	if b != nil {
		if b.DefinitionID != string(ref.ID) || b.DefinitionRevision != 1 || b.DefinitionArtifact != ref.Artifact || b.AuthorizedRevision != 1 || b.ConfigFingerprint != a.receipt.ReviewConfigFingerprint || b.ReviewedPlanDigest != expectedPlan || b.MaxModelRequests != a.receipt.ReviewedMaxModelRequests || b.RecurringSeriesID != "" {
			return SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest, PlanDigest: expectedPlan}, ErrTaskConflict
		}
		if b.Attached || len(a.view.Assignments) != 0 || a.view.Workflow != nil || a.view.State != task.Active {
			out.Status = "later_state_observed"
		} else {
			out.Status = "prepared_observed"
		}
	}
	if !a.verify() || ctx.Err() != nil {
		return SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest, PlanDigest: expectedPlan}, ErrTaskConflict
	}
	return out, nil
}
