//go:build darwin || linux

package app

import (
	"context"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

// Only a trusted private host may supply the registered project bridge, current
// Decision Ledger record and independently resolved historical topic evidence.
// No public/client selection, callback or raw body is returned.
type verifiedExperienceTopicSelectionV1 struct {
	origin  projectTopicPrivateOriginV1
	topic   string
	head    decision.ProjectTopicHeadV1
	scope   projectTopicScopeLoaderV1
	source  projectTopicSourceLoaderV1
	current func(context.Context, string) (decision.DecisionRecord, error)
}

func readVerifiedExperienceTopicV1(ctx context.Context, selection *verifiedExperienceTopicSelectionV1, x memory.RunExperienceV1) (*memory.VerifiedExperienceTopicV1, error) {
	if selection == nil {
		return nil, nil
	}
	fail := func() (*memory.VerifiedExperienceTopicV1, error) { return nil, ErrRunExperiencePreviewV1 }
	s := selection
	if s.current == nil || s.head.Seq == 0 || x.Accepted == nil {
		return fail()
	}
	p, e := loadProjectTopicScopeV1(ctx, s.origin, s.scope)
	if e != nil {
		return fail()
	}
	// Exact two opaque independently registered physical identifiers. Do not infer
	// a member from a project label, filesystem pathname or Git remote.
	if p.Member.WorkspaceID != x.Scope.WorkspaceHash || p.Member.StateScopeID != x.Scope.StateScopeHash {
		return fail()
	}
	lease, e := acquireProjectTopicLedgerV1(s.origin, p)
	if e != nil {
		return fail()
	}
	defer lease.held.Release()
	r, e := readProjectTopicLedgerFactsV1(ctx, s.origin, p, s.topic, lease, s.source)
	if e != nil || r.projection.Head != s.head || len(r.events) == 0 {
		return fail()
	}
	last := r.events[len(r.events)-1]
	if last.Review.Action != decision.ActionConfirmed || last.Binding.Member != p.Member || last.Binding.CandidateID != r.projection.LastRecordedConfirmation {
		return fail()
	}
	active, e := s.current(ctx, last.Binding.CandidateID)
	if e != nil || active.Validate() != nil || active.ID != last.Binding.CandidateID || active.Project != p.Registration.ProjectID || active.Owner != p.Registration.OwnerID || active.Kind != decision.KindAuthoritative || active.EffectiveStatus(time.Now().UTC()) != decision.StatusActive || active.ReviewedAt == nil || !active.ReviewedAt.Equal(last.Review.At) || active.Supersedes != "" || !active.CreatedAt.Equal(r.sources[len(r.sources)-1].Candidate.CreatedAt) {
		return fail()
	}
	content, e := decision.ContentKey(active.Project, active.Owner, active.Kind, active.Context, active.Decision, active.Rationale, active.Evidence)
	if e != nil || content != last.Binding.ContentDigest {
		return fail()
	}
	// The current active record must refer to the very original Review head
	// and accepted evidence artifact, not merely a nearby successful Run.
	head, artifact := false, false
	for _, ref := range active.Evidence {
		if ref.Kind == decision.EvidenceKindJournalEvent && ref.RunID == x.Accepted.ReviewHead.RunID && ref.EventSeq == x.Accepted.ReviewHead.EventSeq && ref.EventHash == strings.TrimPrefix(x.Accepted.ReviewHead.EventHash, "sha256:") {
			head = true
		}
		if ref.Kind == decision.EvidenceKindArtifact && ref.Digest == x.Accepted.EvidenceSHA256 {
			artifact = true
		}
	}
	if !head || !artifact {
		return fail()
	}
	td, e := canonicaljson.Fingerprint("yifold.verified-experience.topic.v1", struct{ Project, Topic, Registration string }{p.Registration.ProjectID, s.topic, p.Registration.RegistrationDigest})
	if e != nil {
		return fail()
	}
	dd, e := canonicaljson.Fingerprint("yifold.verified-experience.current-decision.v1", active)
	if e != nil {
		return fail()
	}
	again, e := s.current(ctx, active.ID)
	if e != nil || !reflect.DeepEqual(active, again) || active.EffectiveStatus(time.Now().UTC()) != decision.StatusActive || recheckProjectTopicScopeV1(ctx, s.origin, s.scope, p) != nil || verifyProjectTopicLedgerPinsV1(s.origin, s.topic, lease, r) != nil {
		return fail()
	}
	return &memory.VerifiedExperienceTopicV1{ScopeDigest: x.ScopeDigest, TopicDigest: td, MembershipDigest: p.Registration.MembershipDigest, HeadSequence: s.head.Seq, HeadHash: s.head.Hash, CurrentDecisionDigest: dd, ExpiresAt: active.ExpiresAt.UTC()}, nil
}

// reviewVerifiedExperienceRecallV1 is a read-only selection for a distinct
// current unbound reviewed Task in the same physical local project. Historical
// acceptance and a live candidate are facts, not permission or new acceptance.
func (service Service) reviewVerifiedExperienceRecallV1(ctx context.Context, scope TaskScope, source AcceptedRunExperienceSelectionV1, target TaskID, anchor TaskPlanReviewAnchor, criterionID string, topic *verifiedExperienceTopicSelectionV1) (memory.VerifiedExperienceReferenceV1, error) {
	var zero memory.VerifiedExperienceReferenceV1
	fail := func() (memory.VerifiedExperienceReferenceV1, error) { return zero, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || target == source.TaskID || criterionID != source.CriterionID {
		return fail()
	}
	facts, e := readAcceptedRunCriterionColdV1(ctx, scope, source)
	if e != nil {
		return fail()
	}
	state, hash := scope.StateDir, facts.scope.WorkspaceHash
	candidate, mp, e := experienceCandidateV1(ctx, state, hash, facts.run, facts.events)
	if e != nil {
		return fail()
	}
	attempts, e := experienceAttemptsV1(facts.events)
	if e != nil {
		return fail()
	}
	x, e := memory.NewRunExperienceV1(facts.scope, facts.source, candidate, &facts.evidence, attempts)
	if e != nil {
		return fail()
	}
	observed, e := observeGoalDAGScopeV1(scope)
	if e != nil || observed.hash != hash || observed.physical != facts.scope.StateScopeHash {
		return fail()
	}
	view, taskDigest, e := service.goalDAGUnboundTaskV1(ctx, observed, target, anchor.TaskRevision)
	if e != nil {
		return fail()
	}
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(state, hash), hash, taskPlanDefinitionID(target))
	if e != nil || ref.Validate() != nil {
		return fail()
	}
	ap, e := experienceWorkflowRefPathV1(manifestArtifactRoot(state, hash), ref.Artifact.SHA256)
	if e != nil {
		return fail()
	}
	pin, e := experienceArtifactFileV1(ap)
	if e != nil {
		return fail()
	}
	definition, e := readWorkflowDefinitionArtifact(state, hash, ref)
	if e != nil || definition.ProjectedBaseline != nil || definition.IssueSourceDigest != "" || definition.PlanMode != "" || definition.MaxModelRequests == 0 || validateReviewedTaskExecutionDefinition(view.Task, definition) != nil {
		return fail()
	}
	if _, e = compareSavedTaskPlan(ctx, scope, view, anchor, definition, ref); e != nil {
		return fail()
	}
	var criterion *contract.AcceptanceCriterion
	for i := range view.Definition.Criteria {
		c := &view.Definition.Criteria[i]
		if c.ID == criterionID {
			if criterion != nil {
				return fail()
			}
			criterion = c
		}
	}
	if criterion == nil || !criterion.Required {
		return fail()
	}
	acceptance, e := contract.NewAcceptanceContract(view.Definition.Criteria)
	if e != nil {
		return fail()
	}
	match, e := canonicaljson.Fingerprint("yifold.run-experience.accepted-criterion.v1", struct {
		Acceptance string
		Criterion  contract.AcceptanceCriterion
	}{facts.evidence.AcceptanceDigest, *criterion})
	if e != nil || match != facts.evidence.CriterionDigest {
		return fail()
	}
	targetRef := memory.VerifiedExperienceTargetV1{Task: memory.RunExperienceTaskRefV1{TaskID: string(target), TaskRevision: anchor.TaskRevision}, TaskDigest: taskDigest, ScopeDigest: x.ScopeDigest, PlanDigest: anchor.Digest, DefinitionRevision: ref.Revision, DefinitionDigest: ref.Artifact.SHA256, ConfigDigest: scope.Config.Fingerprint(), AcceptanceDigest: acceptance.Digest, SourceCriterionMatchDigest: match}
	topicRef, e := readVerifiedExperienceTopicV1(ctx, topic, x)
	if e != nil {
		return fail()
	}
	// Repeat source, target and topic checks before returning immutable preview.
	again, ad, e := service.goalDAGUnboundTaskV1(ctx, observed, target, anchor.TaskRevision)
	if e != nil || ad != taskDigest || !reflect.DeepEqual(again, view) {
		return fail()
	}
	rd, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(state, hash), hash, taskPlanDefinitionID(target))
	if e != nil || !reflect.DeepEqual(rd, ref) {
		return fail()
	}
	ai, e := experienceArtifactFileV1(ap)
	if e != nil || !os.SameFile(ai, pin) || ai.Size() != pin.Size() || ai.Mode() != pin.Mode() || !ai.ModTime().Equal(pin.ModTime()) {
		return fail()
	}
	finalTopic, e := readVerifiedExperienceTopicV1(ctx, topic, x)
	if e != nil || !reflect.DeepEqual(finalTopic, topicRef) || !facts.unchanged(ctx, scope) || !experienceFileUnchangedV1(memoryDBPath(state, hash), mp) {
		return fail()
	}
	return memory.NewVerifiedExperienceReferenceV1(x, candidate, facts.evidence, targetRef, topicRef, time.Now().UTC())
}
