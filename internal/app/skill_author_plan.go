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
	var z authorPlanReceipt
	if ctx == nil || ctx.Err() != nil || !skillAuthorCreateDecisionValid(d) || config.Validate(target.Config) != nil || target.Config.Preset != config.PresetCoding || target.Config.Policy.Write != "ask" || target.Config.Policy.Exec != "ask" {
		return z, ErrTaskConflict
	}
	s, e := resolveAuthorCreateScope(source, target, run, command)
	if e != nil {
		return z, ErrTaskConflict
	}
	root, rootInfo, e := s.open(false)
	if e != nil {
		return z, e
	}
	defer root.Close()
	rec, raw, info, e := readAuthorCreateReceipt(root, s.slot)
	if e != nil || rec.Key != s.key || rec.Decision.ReviewDigest != d.ReviewDigest || !rec.Decision.AcceptedAt.Equal(d.AcceptedAt) || rec.Decision.Reason != d.Reason || rec.ReviewConfigFingerprint != target.Config.Fingerprint() {
		return z, ErrTaskConflict
	}
	current, e := service.ReadSkillAuthorTaskCreation(ctx, source, target, run, command, d)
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
func (service Service) reviewAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillAuthorDraftQuery, d SkillAuthorCreateDecision) (SkillAuthorPlanReview, authorPlanReceipt, error) {
	var z SkillAuthorPlanReview
	if !q.Valid() {
		return z, authorPlanReceipt{}, ErrTaskConflict
	}
	a, e := service.readAuthorPlanReceipt(ctx, source, target, q.Learning.RunID, q.CommandDigest, d)
	if e != nil || a.scope.hash != q.Learning.WorkspaceHash || a.receipt.ReviewedMaxModelRequests != q.MaxModelRequests {
		return z, a, ErrTaskConflict
	}
	if a.view.State != task.Active || a.view.Revision != 1 || a.view.WorkflowBinding != nil || len(a.view.Assignments) != 0 || a.view.Workflow != nil {
		return z, a, ErrTaskConflict
	}
	// Revalidate original source and current candidate isolation. Existing Task is not a Run.
	draft, e := service.ReviewSkillAuthorDraft(ctx, source, target, q)
	if e != nil || draft.ReviewDigest != d.ReviewDigest || draft.ConfigFingerprint != a.receipt.ReviewConfigFingerprint {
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
	out.ReviewDigest, e = canonicaljson.Fingerprint("yifold.skill-author-plan.review.v1", out)
	return out, a, e
}
func (service Service) ReviewSkillAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillAuthorDraftQuery, d SkillAuthorCreateDecision) (SkillAuthorPlanReview, error) {
	out, _, e := service.reviewAuthorPlan(ctx, source, target, q, d)
	return out, e
}

// PrepareSkillAuthorPlan is explicit preparation of one original plan.
// It never instantiates the Workflow or runs a model.
func (service Service) PrepareSkillAuthorPlan(ctx context.Context, source string, target TaskScope, q SkillAuthorDraftQuery, d SkillAuthorCreateDecision, expectedReview string) (SkillAuthorPlanObservation, error) {
	z := SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest}
	r, a, e := service.reviewAuthorPlan(ctx, source, target, q, d)
	if e != nil || r.ReviewDigest != expectedReview || !contract.ValidEvidenceDigest(expectedReview) {
		return z, ErrTaskConflict
	}
	// Existing save method takes actual workspace lock, only expected definition revision zero.
	check := func(scope TaskScope, hash string) (TaskView, error) {
		rr, aa, e := service.reviewAuthorPlan(ctx, source, scope, q, d)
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
		again, e := service.ReviewSkillAuthorDraft(ctx, source, locked, q)
		if e != nil || again.ReviewDigest != d.ReviewDigest || !a.verify() || ctx.Err() != nil {
			return ErrTaskConflict
		}
		return nil
	})
	if e != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || !a.verify() {
		return z, ErrTaskConflict
	}
	return service.ReadSkillAuthorPlan(ctx, source, target, q.Learning.RunID, q.CommandDigest, d, r.Plan.Digest)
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
	out := SkillAuthorPlanObservation{Status: "unconfirmed", OriginalAuthorReviewDigest: d.ReviewDigest, PlanDigest: expectedPlan}
	if !contract.ValidEvidenceDigest(expectedPlan) {
		return out, ErrTaskConflict
	}
	a, e := service.readAuthorPlanReceipt(ctx, source, target, run, command, d)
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
