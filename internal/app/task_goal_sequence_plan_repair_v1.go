// [INPUT]: exact original V2 grant/review, independently accepted A, same original unclaimed B/C.
// [OUTPUT]: read-only proposal for new saved plan revisions within each original cap.
// [POS]: not a grant, retry, task change, approval, or dispatch.
package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

type GoalSequencePlanRepairChangeV1 struct {
	Ordinal                  int                  `json:"ordinal"`
	TaskID                   TaskID               `json:"task_id"`
	CriterionID              string               `json:"criterion_id"`
	OriginalPlan             TaskPlanReviewAnchor `json:"original_plan"`
	CurrentPlan              TaskPlanReviewAnchor `json:"current_plan"`
	OriginalMaxModelRequests uint64               `json:"original_max_model_requests"`
	CurrentMaxModelRequests  uint64               `json:"current_max_model_requests"`
}
type GoalSequencePlanRepairReviewV1 struct {
	Version                       int                              `json:"version"`
	ReviewOnly                    bool                             `json:"review_only"`
	OriginalReviewDigest          string                           `json:"original_review_digest"`
	OriginalGrantDigest           string                           `json:"original_grant_digest"`
	OriginalExpiresAt             time.Time                        `json:"original_expires_at"`
	OriginalGrantExpiredAtReview  bool                             `json:"original_grant_expired_at_review"`
	OriginalSequenceDigest        string                           `json:"original_sequence_digest"`
	OriginalTotalMaxModelRequests uint64                           `json:"original_total_max_model_requests"`
	ProposedTotalMaxModelRequests uint64                           `json:"proposed_total_max_model_requests"`
	Changes                       []GoalSequencePlanRepairChangeV1 `json:"changes"`
	Handoff                       GoalHandoff                      `json:"handoff"`
	Digest                        string                           `json:"digest"`
}
type goalSequencePlanRepairSampleV1 struct {
	Accepted   goalSequenceAcceptedProofV2
	Candidates GoalSequenceManifest
	Admissions [2]ReviewedTaskExecutionAdmission
	Changes    []GoalSequencePlanRepairChangeV1
	Total      uint64
}

func goalSequenceRepairEqualDefinitionV1(original, current WorkflowDefinition, cap uint64) bool {
	if original.MaxModelRequests != cap || cap == 0 || current.MaxModelRequests == 0 ||
		current.MaxModelRequests > cap || current.Revision < original.Revision {
		return false
	}
	if current.Revision == original.Revision && current.MaxModelRequests != cap {
		return false
	}
	current.Revision = original.Revision
	current.MaxModelRequests = original.MaxModelRequests
	return reflect.DeepEqual(current, original)
}

// Sample exact historical A and current unclaimed tail; cannot use scanGoalHandoff
// before repair because the exact current stale anchor makes ordinary admission fail.
func (service Service) goalSequenceRepairSampleV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV2, grant goalSequenceGrantPinV2) (goalSequencePlanRepairSampleV1, error) {
	var zero goalSequencePlanRepairSampleV1
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || ctx.Err() != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint || time.Now().UTC().Before(grant.record.Decision.AcceptedAt) {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	if e = grant.verify(base, r); e != nil {
		return zero, e
	}
	for i := 1; i <= 2; i++ {
		if e = goalSequenceClaimAbsentV2(base, r, i); e != nil {
			return zero, e
		}
	}
	_, parent, gd, e := service.goalDeferredParent(ctx, scope, r.Original.Checkpoint)
	if e != nil || gd != r.GoalDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	accepted, e := service.goalSequenceAcceptedProofV2(ctx, scope, r, 0, r.First)
	if e != nil {
		return zero, e
	}
	a, e := service.GetTask(ctx, scope, r.First.TaskID)
	if e != nil || a.Workflow == nil {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, a.Workflow.Verification); e != nil {
		return zero, e
	}
	out := goalSequencePlanRepairSampleV1{Accepted: accepted, Candidates: GoalSequenceManifest{Candidates: []goalNextCandidate{r.Original.Sequence.Candidates[0]}}, Changes: make([]GoalSequencePlanRepairChangeV1, 0, 2), Total: r.FirstMaxModelRequests}
	for i, old := range r.Tail {
		c := r.Original.Sequence.Candidates[i+1]
		v, e := service.GetTask(ctx, scope, c.TaskID)
		if e != nil || v.ID != old.TaskID || v.Revision != c.Plan.TaskRevision || v.State != task.Active || goalReplanLocked(v) || v.Definition.IssueSource != nil || v.WorkerDecisionThroughReviewAcceptance != nil {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		var pc *contract.AcceptanceCriterion
		for j := range parent.Criteria {
			if parent.Criteria[j].ID == c.CriterionID {
				pc = &parent.Criteria[j]
				break
			}
		}
		if pc == nil {
			return zero, ErrTaskConflict
		}
		child, e := goalDeferredChildCriterion(v, *pc)
		if e != nil || child != old.ChildCriterionID {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		oldDef, oldRef, e := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(v.ID), c.Plan.DefinitionRevision)
		if e != nil || !reflect.DeepEqual(oldRef, old.Admission.Definition) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		p, e := reviewedTaskPlan(v.Task, v.Revision, oldDef)
		if e != nil || p.Digest != c.Plan.Digest {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		newDef, newRef, e := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(v.ID), 0)
		if e != nil || !goalSequenceRepairEqualDefinitionV1(oldDef, newDef, old.Admission.MaxModelRequests) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		p, e = reviewedTaskPlan(v.Task, v.Revision, newDef)
		if e != nil {
			return zero, e
		}
		anchor := TaskPlanReviewAnchor{TaskRevision: v.Revision, DefinitionRevision: newRef.Revision, Digest: p.Digest}
		admission, e := service.CheckSingleTaskPlanAdmission(ctx, scope, v.ID, anchor)
		if e != nil || !reflect.DeepEqual(admission.Definition, newRef) || admission.Anchor != anchor || admission.ConfigFingerprint != old.Admission.ConfigFingerprint || admission.MaxModelRequests != newDef.MaxModelRequests {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		if newRef.Revision == oldRef.Revision {
			if !reflect.DeepEqual(admission, old.Admission) {
				return zero, ErrTaskConflict
			}
		} else {
			out.Changes = append(out.Changes, GoalSequencePlanRepairChangeV1{Ordinal: i + 2, TaskID: c.TaskID, CriterionID: c.CriterionID, OriginalPlan: c.Plan, CurrentPlan: anchor, OriginalMaxModelRequests: old.Admission.MaxModelRequests, CurrentMaxModelRequests: admission.MaxModelRequests})
		}
		out.Total += admission.MaxModelRequests
		c.Plan = anchor
		out.Candidates.Candidates = append(out.Candidates.Candidates, c)
		out.Admissions[i] = admission
	}
	if len(out.Changes) == 0 || out.Total > r.TotalMaxModelRequests {
		return zero, ErrTaskConflict
	}
	if e = grant.verify(base, r); e != nil {
		return zero, e
	}
	for i := 1; i <= 2; i++ {
		if e = goalSequenceClaimAbsentV2(base, r, i); e != nil {
			return zero, e
		}
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	return out, nil
}

// ReviewGoalSequencePlanRepairV1 never renews or moves the original authorization.
// Proposed handoff can only enter existing independent explicit user approval paths.
func (service Service) ReviewGoalSequencePlanRepairV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV2, digest string) (GoalSequencePlanRepairReviewV1, error) {
	var zero GoalSequencePlanRepairReviewV1
	if ctx == nil || ctx.Err() != nil || !goalSequenceReviewValidV2(r) || !goalDeferredConfigAllowed(input.Config) {
		return zero, ErrTaskConflict
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	grant, e := goalSequenceReadGrantV2(base, r, digest)
	if e != nil || time.Now().UTC().Before(grant.record.Decision.AcceptedAt) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	sample, e := service.goalSequenceRepairSampleV1(ctx, scope, r, grant)
	if e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(sample.Candidates)
	if e != nil {
		return zero, e
	}
	p := r.Original.Checkpoint
	handoff, e := service.ExportGoalHandoff(ctx, scope, p.GoalTaskID, p.GoalRevision, raw)
	if e != nil || handoff.Checkpoint.AcceptedPrefix != 1 || handoff.Checkpoint.Status != goalNextReview || handoff.Checkpoint.SequenceDigest == p.SequenceDigest ||
		handoff.Checkpoint.TaskID != r.Tail[0].TaskID || !reflect.DeepEqual(handoff.Sequence, sample.Candidates) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	fresh, e := service.goalSequenceRepairSampleV1(ctx, scope, r, grant)
	if e != nil || !reflect.DeepEqual(fresh, sample) || time.Now().UTC().Before(grant.record.Decision.AcceptedAt) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	out := GoalSequencePlanRepairReviewV1{Version: 1, ReviewOnly: true, OriginalReviewDigest: r.Digest, OriginalGrantDigest: digest, OriginalExpiresAt: grant.record.Decision.ExpiresAt, OriginalGrantExpiredAtReview: !time.Now().UTC().Before(grant.record.Decision.ExpiresAt), OriginalSequenceDigest: p.SequenceDigest, OriginalTotalMaxModelRequests: r.TotalMaxModelRequests, ProposedTotalMaxModelRequests: sample.Total, Changes: sample.Changes, Handoff: handoff}
	out.Digest, e = canonicaljson.Fingerprint("yifold.goal-sequence-plan-repair.review.v1", out)
	if e != nil {
		return zero, e
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	return out, nil
}
