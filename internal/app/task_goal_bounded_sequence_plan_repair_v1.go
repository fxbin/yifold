package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
)

// GoalBoundedSequencePlanRepairReviewV1 is historical evidence and a proposed
// handoff only. Original claims are reservation evidence, not dispatch proof.
// It neither renews nor moves the original grant.
type GoalBoundedSequencePlanRepairReviewV1 struct {
	Version                       int                              `json:"version"`
	ReviewOnly                    bool                             `json:"review_only"`
	OriginalReviewDigest          string                           `json:"original_review_digest"`
	OriginalGrantDigest           string                           `json:"original_grant_digest"`
	OriginalExpiresAt             time.Time                        `json:"original_expires_at"`
	OriginalGrantExpiredAtReview  bool                             `json:"original_grant_expired_at_review"`
	OriginalSequenceDigest        string                           `json:"original_sequence_digest"`
	OriginalStageClaimDigests     []string                         `json:"original_stage_claim_digests"`
	AcceptedPrefixProof           []goalSequenceAcceptedProofV2    `json:"accepted_prefix_proof"`
	OriginalTotalMaxModelRequests uint64                           `json:"original_total_max_model_requests"`
	ProposedTotalMaxModelRequests uint64                           `json:"proposed_total_max_model_requests"`
	Changes                       []GoalSequencePlanRepairChangeV1 `json:"changes"`
	Handoff                       GoalHandoff                      `json:"handoff"`
	Digest                        string                           `json:"digest"`
}

type goalBoundedRepairSampleV1 struct {
	Prefix     []goalSequenceAcceptedProofV2
	Candidates GoalSequenceManifest
	Admissions []ReviewedTaskExecutionAdmission
	Changes    []GoalSequencePlanRepairChangeV1
	Total      uint64
}

// Read exactly the contiguous reservation chain, not a claimed acceptance
// count supplied by the caller. A missing middle claim cannot be skipped.
func goalBoundedRepairClaimsV1(base *os.Root, r GoalSequenceContinuationReviewV3, grant goalSequenceGrantPinV3) ([]goalSequenceStagePinV3, error) {
	claims := make([]goalSequenceStagePinV3, 0, len(r.Tail))
	absent := false
	previous := ""
	for i := 1; i <= len(r.Tail); i++ {
		name := goalSequenceClaimNameV3(r, i)
		claim, raw, info, e := goalDeferredReceipt[goalSequenceStageClaimV3](base, name)
		if errors.Is(e, os.ErrNotExist) {
			// A failed physical read is not enough: exact path genuinely absent.
			if e = goalSequenceClaimAbsentV3(base, r, i); e != nil {
				return nil, e
			}
			absent = true
			continue
		}
		if e != nil || absent || len(raw) > goalContinuationReceiptLimit || !goalSequenceStageClaimValidV3(r, grant, i, previous, claim) {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		claims = append(claims, goalSequenceStagePinV3{file: goalSequenceFilePinV2{Name: name, Raw: raw, Info: info}, claim: claim})
		previous = claim.StageDigest
	}
	// No replacement tail remains.
	if len(claims) >= len(r.Tail) {
		return nil, ErrTaskConflict
	}
	return claims, nil
}

func goalBoundedRepairPinsV1(base *os.Root, r GoalSequenceContinuationReviewV3, grant goalSequenceGrantPinV3, claims []goalSequenceStagePinV3, prefix []goalSequenceAcceptedProofV2) error {
	if len(prefix) != len(claims)+1 || len(claims) >= len(r.Tail) {
		return ErrTaskConflict
	}
	if e := goalSequencePriorPinsV3(base, r, grant, claims, prefix[:len(claims)]); e != nil {
		return e
	}
	for i := len(claims) + 1; i <= len(r.Tail); i++ {
		if e := goalSequenceClaimAbsentV3(base, r, i); e != nil {
			return e
		}
	}
	return nil
}

func goalBoundedRepairClaimedSourceV1(ctx context.Context, scope TaskScope, hash string, ad ReviewedTaskExecutionAdmission, f goalDeferredSourceFacts, d GoalSequenceContinuationDecisionV2) error {
	b := f.task.WorkflowBinding
	if f.task.SchemaVersion != task.SchemaVersion || b == nil || b.MaxModelRequests != ad.MaxModelRequests || taskWorkflowDefinitionRef(*b) != ad.Definition || b.ConfigFingerprint != ad.ConfigFingerprint || b.ReviewedPlanDigest != ad.Anchor.Digest || b.AuthorizedRevision != ad.Anchor.TaskRevision || b.DefinitionRevision != ad.Anchor.DefinitionRevision {
		return ErrTaskConflict
	}
	j, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return e
	}
	defer j.Close()
	events, e := j.Load(ctx, f.worker)
	if e != nil {
		return errors.Join(ErrTaskUnverified, e)
	}
	return goalSequenceFinalRepairCreationV1(events, hash, f, d)
}

func (service Service) goalBoundedRepairSampleV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV3, grant goalSequenceGrantPinV3, claims []goalSequenceStagePinV3) (goalBoundedRepairSampleV1, error) {
	var zero goalBoundedRepairSampleV1
	if ctx.Err() != nil || !goalSequenceFinalRepairExpiredV1(time.Now().UTC(), grant.record.Decision.ExpiresAt) {
		return zero, errors.Join(ErrTaskConflict, ctx.Err())
	}
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	if e = grant.verify(base, r); e != nil {
		return zero, e
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	_, parent, gd, e := service.goalDeferredParent(ctx, scope, r.Original.Checkpoint)
	if e != nil || gd != r.GoalDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	out := goalBoundedRepairSampleV1{Prefix: make([]goalSequenceAcceptedProofV2, 0, len(claims)+1), Candidates: GoalSequenceManifest{Candidates: append([]goalNextCandidate(nil), r.Original.Sequence.Candidates...)}, Admissions: make([]ReviewedTaskExecutionAdmission, 0, len(r.Tail)-len(claims)), Changes: make([]GoalSequencePlanRepairChangeV1, 0, len(r.Tail)-len(claims)), Total: r.FirstMaxModelRequests}
	seen := map[domain.RunID]bool{}
	addCap := func(cap uint64) bool {
		if out.Total > r.TotalMaxModelRequests || cap == 0 || cap > r.TotalMaxModelRequests-out.Total {
			return false
		}
		out.Total += cap
		return true
	}
	for i := 0; i <= len(claims); i++ {
		c := r.Original.Sequence.Candidates[i]
		facts, e := service.goalDeferredSequenceSource(ctx, scope, hash, c, r.Original.Checkpoint.SequenceDigest, true)
		if e != nil {
			return zero, e
		}
		expect := r.First
		if i == 0 {
			if facts.task.SchemaVersion != task.SchemaVersion || facts.task.WorkflowBinding.MaxModelRequests != r.FirstMaxModelRequests {
				return zero, ErrTaskConflict
			}
		} else {
			ad := r.Tail[i-1].Admission
			if e = goalBoundedRepairClaimedSourceV1(ctx, scope, hash, ad, facts, grant.record.Decision); e != nil {
				return zero, e
			}
			expect = goalSequenceFirstAnchorV2(facts, c.Plan.TaskRevision+2)
			if !addCap(ad.MaxModelRequests) {
				return zero, ErrTaskConflict
			}
		}
		p, e := r.accepted(ctx, service, scope, i, expect)
		if e != nil {
			return zero, e
		}
		for _, run := range p.Runs {
			if seen[run.RunID] {
				return zero, ErrTaskConflict
			}
			seen[run.RunID] = true
		}
		if i < len(claims) && !reflect.DeepEqual(p, claims[i].claim.Predecessor) {
			return zero, ErrTaskUnverified
		}
		out.Prefix = append(out.Prefix, p)
		if i == len(claims) {
			if facts.task.Workflow == nil || facts.task.Workflow.Verification == nil {
				return zero, ErrTaskUnverified
			}
			if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, facts.task.Workflow.Verification); e != nil {
				return zero, e
			}
		}
	}
	if e = goalBoundedRepairPinsV1(base, r, grant, claims, out.Prefix); e != nil {
		return zero, e
	}
	for i := len(claims); i < len(r.Tail); i++ {
		old := r.Tail[i]
		c := r.Original.Sequence.Candidates[i+1]
		v, e := service.GetTask(ctx, scope, c.TaskID)
		if e != nil || v.ID != old.TaskID || v.Revision != c.Plan.TaskRevision || v.State != task.Active || v.SchemaVersion != task.SchemaVersion || v.WorkspaceHash != hash || goalReplanLocked(v) || v.Definition.IssueSource != nil || v.WorkerDecisionThroughReviewAcceptance != nil || v.GoalAggregateAcceptance != nil {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		found := false
		for _, pc := range parent.Criteria {
			if pc.ID == c.CriterionID {
				child, e := goalDeferredChildCriterion(v, pc)
				if e != nil || child != old.ChildCriterionID {
					return zero, errors.Join(ErrTaskConflict, e)
				}
				found = true
				break
			}
		}
		if !found {
			return zero, ErrTaskConflict
		}
		oldDef, oldRef, e := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(v.ID), c.Plan.DefinitionRevision)
		if e != nil || !reflect.DeepEqual(oldRef, old.Admission.Definition) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		prev, e := reviewedTaskPlan(v.Task, v.Revision, oldDef)
		if e != nil || prev.Digest != c.Plan.Digest {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		newDef, newRef, e := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(v.ID), 0)
		if e != nil || !goalSequenceRepairEqualDefinitionV1(oldDef, newDef, old.Admission.MaxModelRequests) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		current, e := reviewedTaskPlan(v.Task, v.Revision, newDef)
		if e != nil {
			return zero, e
		}
		anchor := TaskPlanReviewAnchor{TaskRevision: v.Revision, DefinitionRevision: newRef.Revision, Digest: current.Digest}
		ad, e := service.CheckSingleTaskPlanAdmission(ctx, scope, v.ID, anchor)
		if e != nil || !reflect.DeepEqual(ad.Definition, newRef) || ad.Anchor != anchor || ad.ConfigFingerprint != old.Admission.ConfigFingerprint || ad.MaxModelRequests != newDef.MaxModelRequests || !addCap(ad.MaxModelRequests) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		if newRef.Revision == oldRef.Revision {
			if !reflect.DeepEqual(ad, old.Admission) {
				return zero, ErrTaskConflict
			}
		} else {
			if newRef.Revision <= oldRef.Revision || anchor.Digest == c.Plan.Digest {
				return zero, ErrTaskConflict
			}
			out.Changes = append(out.Changes, GoalSequencePlanRepairChangeV1{Ordinal: i + 2, TaskID: c.TaskID, CriterionID: c.CriterionID, OriginalPlan: c.Plan, CurrentPlan: anchor, OriginalMaxModelRequests: old.Admission.MaxModelRequests, CurrentMaxModelRequests: ad.MaxModelRequests})
		}
		out.Candidates.Candidates[i+1].Plan = anchor
		out.Admissions = append(out.Admissions, ad)
	}
	if len(out.Changes) == 0 || !goalSequenceFinalRepairExpiredV1(time.Now().UTC(), grant.record.Decision.ExpiresAt) {
		return zero, ErrTaskConflict
	}
	again, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	if e = goalBoundedRepairPinsV1(again, r, grant, claims, out.Prefix); e != nil {
		return zero, e
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return out, nil
}

// ReviewGoalBoundedSequencePlanRepairV1 only proposes current saved anchors
// under expired original bounds. Existing explicit ordinary starts are separate.
func (service Service) ReviewGoalBoundedSequencePlanRepairV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest string) (GoalBoundedSequencePlanRepairReviewV1, error) {
	var zero GoalBoundedSequencePlanRepairReviewV1
	if ctx == nil || ctx.Err() != nil || !goalDeferredConfigAllowed(input.Config) {
		return zero, ErrTaskConflict
	}
	r, e := freezeGoalSequenceReviewV3(r)
	if e != nil {
		return zero, e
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
	grant, e := goalSequenceReadGrantV3(base, r, digest)
	if e != nil || !goalSequenceFinalRepairExpiredV1(time.Now().UTC(), grant.record.Decision.ExpiresAt) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	claims, e := goalBoundedRepairClaimsV1(base, r, grant)
	if e != nil {
		return zero, e
	}
	before, e := service.goalBoundedRepairSampleV1(ctx, scope, r, grant, claims)
	if e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(before.Candidates)
	if e != nil {
		return zero, e
	}
	p := r.Original.Checkpoint
	h, e := service.ExportGoalHandoff(ctx, scope, p.GoalTaskID, p.GoalRevision, raw)
	next := r.Tail[len(claims)]
	if e != nil || h.Checkpoint.GoalTaskID != p.GoalTaskID || h.Checkpoint.GoalRevision != p.GoalRevision || h.Checkpoint.AcceptedPrefix != len(before.Prefix) || h.Checkpoint.Total != p.Total || h.Checkpoint.Status != goalNextReview || !h.Checkpoint.ReviewOnly || h.Checkpoint.SequenceDigest == p.SequenceDigest || h.Checkpoint.TaskID != next.TaskID || h.Checkpoint.CriterionID != next.CriterionID || !reflect.DeepEqual(h.Sequence, before.Candidates) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	after, e := service.goalBoundedRepairSampleV1(ctx, scope, r, grant, claims)
	if e != nil || !reflect.DeepEqual(before, after) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	ds := make([]string, 0, len(claims))
	for _, c := range claims {
		ds = append(ds, c.claim.StageDigest)
	}
	result := GoalBoundedSequencePlanRepairReviewV1{Version: 1, ReviewOnly: true, OriginalReviewDigest: r.Digest, OriginalGrantDigest: digest, OriginalExpiresAt: grant.record.Decision.ExpiresAt, OriginalGrantExpiredAtReview: true, OriginalSequenceDigest: p.SequenceDigest, OriginalStageClaimDigests: ds, AcceptedPrefixProof: before.Prefix, OriginalTotalMaxModelRequests: r.TotalMaxModelRequests, ProposedTotalMaxModelRequests: before.Total, Changes: before.Changes, Handoff: h}
	result.Digest, e = canonicaljson.Fingerprint("yifold.goal-bounded-sequence-plan-repair.review.v1", result)
	if e != nil || ctx.Err() != nil {
		return zero, errors.Join(e, ctx.Err())
	}
	return result, nil
}
