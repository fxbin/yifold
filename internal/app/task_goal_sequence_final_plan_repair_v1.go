// [INPUT]: An expired original three-stage grant, its own immutable B claim,
// independently accepted A/B and the exact still-unstarted C.
// [OUTPUT]: One read-only, non-authorizing final anchor repair within the
// original historical limits. No grant is resumed, moved or renewed.
package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
)

// GoalSequenceFinalPlanRepairReviewV1 describes historical limits and a new
// read-only handoff. B's claim is an attempt receipt, not dispatch attribution.
type GoalSequenceFinalPlanRepairReviewV1 struct {
	Version                       int                            `json:"version"`
	ReviewOnly                    bool                           `json:"review_only"`
	OriginalReviewDigest          string                         `json:"original_review_digest"`
	OriginalGrantDigest           string                         `json:"original_grant_digest"`
	OriginalExpiresAt             time.Time                      `json:"original_expires_at"`
	OriginalGrantExpiredAtReview  bool                           `json:"original_grant_expired_at_review"`
	OriginalSequenceDigest        string                         `json:"original_sequence_digest"`
	OriginalBClaimDigest          string                         `json:"original_b_claim_digest"`
	AcceptedPrefixProof           [2]goalSequenceAcceptedProofV2 `json:"accepted_prefix_proof"`
	OriginalTotalMaxModelRequests uint64                         `json:"original_total_max_model_requests"`
	ProposedTotalMaxModelRequests uint64                         `json:"proposed_total_max_model_requests"`
	Change                        GoalSequencePlanRepairChangeV1 `json:"change"`
	Handoff                       GoalHandoff                    `json:"handoff"`
	Digest                        string                         `json:"digest"`
}

type goalSequenceFinalRepairSampleV1 struct {
	Prefix     [2]goalSequenceAcceptedProofV2
	Candidates GoalSequenceManifest
	C          Task
	Admission  ReviewedTaskExecutionAdmission
	Change     GoalSequencePlanRepairChangeV1
	Total      uint64
}

func goalSequenceFinalRepairExpiredV1(now, expires time.Time) bool {
	return !expires.IsZero() && !now.Before(expires)
}

func goalSequenceFinalRepairPinsV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV2, grant goalSequenceGrantPinV2, bClaim goalSequenceFilePinV2) error {
	if ctx.Err() != nil || !goalSequenceFinalRepairExpiredV1(time.Now().UTC(), grant.record.Decision.ExpiresAt) {
		return ErrTaskConflict
	}
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer base.Close()
	if e = grant.verify(base, r); e != nil {
		return e
	}
	if e = bClaim.verify(base); e != nil {
		return e
	}
	if e = goalSequenceClaimAbsentV2(base, r, 2); e != nil {
		return e
	}
	return ctx.Err()
}

// Verify B's real original Worker creation time and frozen plan independently.
// Timing and a valid reserved claim do not establish dispatch attribution.
func goalSequenceFinalRepairBSourceV1(ctx context.Context, scope TaskScope, hash string, r GoalSequenceContinuationReviewV2, grant goalSequenceGrantPinV2, f goalDeferredSourceFacts) error {
	b := f.task.WorkflowBinding
	admission := r.Tail[0].Admission
	if f.task.SchemaVersion != task.SchemaVersion || b == nil ||
		b.MaxModelRequests != admission.MaxModelRequests || taskWorkflowDefinitionRef(*b) != admission.Definition ||
		b.ConfigFingerprint != admission.ConfigFingerprint || b.ReviewedPlanDigest != admission.Anchor.Digest ||
		b.AuthorizedRevision != admission.Anchor.TaskRevision || b.DefinitionRevision != admission.Anchor.DefinitionRevision {
		return ErrTaskConflict
	}
	journal, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return e
	}
	defer journal.Close()
	events, e := journal.Load(ctx, f.worker)
	if e != nil || len(events) == 0 {
		return errors.Join(ErrTaskUnverified, e)
	}
	return goalSequenceFinalRepairCreationV1(events, hash, f, grant.record.Decision)
}

// The timestamp must come from the same replay-verified exact creation event,
// not a second decoded event whose stored hash happens to match.
func goalSequenceFinalRepairCreationV1(events []domain.Event, hash string, f goalDeferredSourceFacts, d GoalSequenceContinuationDecisionV2) error {
	if len(events) == 0 {
		return ErrTaskUnverified
	}
	run, e := domain.Replay(events)
	if e != nil || run.State != domain.RunCompleted || run.ID != f.worker || run.WorkspaceHash != hash {
		return errors.Join(ErrTaskUnverified, e)
	}
	created := events[0]
	if created.Type != domain.EventRunCreated || created.RunID != f.worker || created.Seq != 1 ||
		created.EventID != f.workerCreationID || created.EventHash != f.workerCreationHash || created.WorkspaceHash != hash ||
		created.OccurredAt.Before(d.AcceptedAt) || !created.OccurredAt.Before(d.ExpiresAt) {
		return ErrTaskUnverified
	}
	return nil
}

// The old current C anchor cannot be scanned as active admission. Verify both
// its original immutable definition and the actual latest definition, holding
// task identity, criterion, configuration and historical budget fixed.
func (service Service) goalSequenceFinalRepairSampleV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV2, grant goalSequenceGrantPinV2, claim goalSequenceStageClaimV2, bPin goalSequenceFilePinV2) (goalSequenceFinalRepairSampleV1, error) {
	var zero goalSequenceFinalRepairSampleV1
	if e := goalSequenceFinalRepairPinsV1(ctx, scope, r, grant, bPin); e != nil {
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
	a, e := service.goalSequenceAcceptedProofV2(ctx, scope, r, 0, r.First)
	if e != nil || !reflect.DeepEqual(a, claim.Prefix[0]) {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	facts, e := service.goalDeferredSequenceSource(ctx, scope, hash, r.Original.Sequence.Candidates[1], r.Original.Checkpoint.SequenceDigest, true)
	if e != nil {
		return zero, e
	}
	if e = goalSequenceFinalRepairBSourceV1(ctx, scope, hash, r, grant, facts); e != nil {
		return zero, e
	}
	b, e := service.goalSequenceAcceptedProofV2(ctx, scope, r, 1, goalSequenceFirstAnchorV2(facts, r.Tail[0].Admission.Anchor.TaskRevision+2))
	if e != nil {
		return zero, e
	}
	if facts.task.Workflow == nil || facts.task.Workflow.Verification == nil {
		return zero, ErrTaskUnverified
	}
	// A is historical; only the last completed predecessor B is current.
	if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, facts.task.Workflow.Verification); e != nil {
		return zero, e
	}

	old := r.Tail[1]
	c := r.Original.Sequence.Candidates[2]
	v, e := service.GetTask(ctx, scope, c.TaskID)
	if e != nil || v.ID != old.TaskID || v.Revision != c.Plan.TaskRevision || v.State != task.Active || v.SchemaVersion != task.SchemaVersion ||
		v.WorkspaceHash != hash || goalReplanLocked(v) || v.Definition.IssueSource != nil || v.WorkerDecisionThroughReviewAcceptance != nil || v.GoalAggregateAcceptance != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	criterionFound := false
	for _, criterion := range parent.Criteria {
		if criterion.ID != c.CriterionID {
			continue
		}
		child, e := goalDeferredChildCriterion(v, criterion)
		if e != nil || child != old.ChildCriterionID {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		criterionFound = true
	}
	if !criterionFound {
		return zero, ErrTaskConflict
	}
	oldDef, oldRef, e := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(v.ID), c.Plan.DefinitionRevision)
	if e != nil || oldRef != old.Admission.Definition {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	p, e := reviewedTaskPlan(v.Task, v.Revision, oldDef)
	if e != nil || p.Digest != c.Plan.Digest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	newDef, newRef, e := service.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), taskPlanDefinitionID(v.ID), 0)
	if e != nil || newRef.Revision <= oldRef.Revision || !goalSequenceRepairEqualDefinitionV1(oldDef, newDef, old.Admission.MaxModelRequests) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	p, e = reviewedTaskPlan(v.Task, v.Revision, newDef)
	if e != nil || p.Digest == c.Plan.Digest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: v.Revision, DefinitionRevision: newRef.Revision, Digest: p.Digest}
	admission, e := service.CheckSingleTaskPlanAdmission(ctx, scope, v.ID, anchor)
	if e != nil || admission.Definition != newRef || admission.Anchor != anchor || admission.ConfigFingerprint != old.Admission.ConfigFingerprint ||
		admission.MaxModelRequests != newDef.MaxModelRequests || admission.MaxModelRequests == 0 || admission.MaxModelRequests > old.Admission.MaxModelRequests {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	total := r.FirstMaxModelRequests + r.Tail[0].Admission.MaxModelRequests + admission.MaxModelRequests
	if total > r.TotalMaxModelRequests {
		return zero, ErrTaskConflict
	}
	change := GoalSequencePlanRepairChangeV1{Ordinal: 3, TaskID: c.TaskID, CriterionID: c.CriterionID, OriginalPlan: c.Plan, CurrentPlan: anchor,
		OriginalMaxModelRequests: old.Admission.MaxModelRequests, CurrentMaxModelRequests: admission.MaxModelRequests}
	candidates := append([]goalNextCandidate(nil), r.Original.Sequence.Candidates...)
	candidates[2].Plan = anchor
	if e = goalSequenceFinalRepairPinsV1(ctx, scope, r, grant, bPin); e != nil {
		return zero, e
	}
	return goalSequenceFinalRepairSampleV1{Prefix: [2]goalSequenceAcceptedProofV2{a, b}, Candidates: GoalSequenceManifest{Candidates: candidates},
		C: v.Task, Admission: admission, Change: change, Total: total}, ctx.Err()
}

// ReviewGoalSequenceFinalPlanRepairV1 repairs only the final saved-plan anchor
// after the original grant expired and the separate original B Task completed.
// It never enters grant, watch, dispatch or acceptance writers.
func (service Service) ReviewGoalSequenceFinalPlanRepairV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV2, digest string) (GoalSequenceFinalPlanRepairReviewV1, error) {
	var zero GoalSequenceFinalPlanRepairReviewV1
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
	if e != nil || !goalSequenceFinalRepairExpiredV1(time.Now().UTC(), grant.record.Decision.ExpiresAt) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	name := goalSequenceClaimNameV2(r, 1)
	bClaim, body, info, e := goalDeferredReceipt[goalSequenceStageClaimV2](base, name)
	if e != nil || !goalSequenceStageClaimValidV2(r, grant, 1, bClaim) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	bPin := goalSequenceFilePinV2{Name: name, Raw: body, Info: info}
	before, e := service.goalSequenceFinalRepairSampleV1(ctx, scope, r, grant, bClaim, bPin)
	if e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(before.Candidates)
	if e != nil {
		return zero, e
	}
	p := r.Original.Checkpoint
	handoff, e := service.ExportGoalHandoff(ctx, scope, p.GoalTaskID, p.GoalRevision, raw)
	if e != nil || handoff.Checkpoint.AcceptedPrefix != 2 || handoff.Checkpoint.Status != goalNextReview ||
		handoff.Checkpoint.SequenceDigest == p.SequenceDigest || handoff.Checkpoint.TaskID != r.Tail[1].TaskID ||
		handoff.Checkpoint.CriterionID != r.Tail[1].CriterionID || !reflect.DeepEqual(handoff.Sequence, before.Candidates) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	after, e := service.goalSequenceFinalRepairSampleV1(ctx, scope, r, grant, bClaim, bPin)
	if e != nil || !reflect.DeepEqual(before, after) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	result := GoalSequenceFinalPlanRepairReviewV1{Version: 1, ReviewOnly: true, OriginalReviewDigest: r.Digest, OriginalGrantDigest: digest,
		OriginalExpiresAt: grant.record.Decision.ExpiresAt, OriginalGrantExpiredAtReview: true, OriginalSequenceDigest: p.SequenceDigest,
		OriginalBClaimDigest: bClaim.StageDigest, AcceptedPrefixProof: before.Prefix, OriginalTotalMaxModelRequests: r.TotalMaxModelRequests,
		ProposedTotalMaxModelRequests: before.Total, Change: before.Change, Handoff: handoff}
	result.Digest, e = canonicaljson.Fingerprint("yifold.goal-sequence-final-plan-repair.review.v1", result)
	if e != nil {
		return zero, e
	}
	if e = goalSequenceFinalRepairPinsV1(ctx, scope, r, grant, bPin); e != nil {
		return zero, e
	}
	return result, ctx.Err()
}
