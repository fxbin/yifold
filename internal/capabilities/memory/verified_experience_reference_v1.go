package memory

import (
	"bytes"
	"encoding/json"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

// VerifiedExperienceReferenceV1 is a review-only locator. It contains no
// historical body, executable guidance, authority or comparison result.
type VerifiedExperienceTargetV1 struct {
	Task                       RunExperienceTaskRefV1 `json:"task"`
	TaskDigest                 string                 `json:"task_digest"`
	ScopeDigest                string                 `json:"scope_digest"`
	PlanDigest                 string                 `json:"plan_digest"`
	DefinitionRevision         uint64                 `json:"definition_revision"`
	DefinitionDigest           string                 `json:"definition_digest"`
	ConfigDigest               string                 `json:"config_digest"`
	AcceptanceDigest           string                 `json:"acceptance_digest"`
	SourceCriterionMatchDigest string                 `json:"source_criterion_match_digest"`
}

// Topic selection is optional but never silently downgraded when present.
// These are opaque anchors to independently checked current owner facts.
type VerifiedExperienceTopicV1 struct {
	ScopeDigest           string    `json:"scope_digest"`
	TopicDigest           string    `json:"topic_digest"`
	MembershipDigest      string    `json:"membership_digest"`
	HeadSequence          uint64    `json:"head_sequence"`
	HeadHash              string    `json:"head_hash"`
	CurrentDecisionDigest string    `json:"current_decision_digest"`
	ExpiresAt             time.Time `json:"expires_at"`
}

type VerifiedExperienceReferenceV1 struct {
	Version            int                             `json:"version"`
	ReviewOnly         bool                            `json:"review_only"`
	ExperienceDigest   string                          `json:"experience_digest"`
	ScopeDigest        string                          `json:"scope_digest"`
	Accepted           RunExperienceAcceptedEvidenceV1 `json:"accepted"`
	CandidateDigest    string                          `json:"candidate_digest"`
	CandidateExpiresAt time.Time                       `json:"candidate_expires_at"`
	Target             VerifiedExperienceTargetV1      `json:"target"`
	Topic              *VerifiedExperienceTopicV1      `json:"topic,omitempty"`
	Digest             string                          `json:"digest"`
}

func NewVerifiedExperienceReferenceV1(x RunExperienceV1, candidate *Candidate, accepted RunExperienceAcceptedEvidenceV1, target VerifiedExperienceTargetV1, topic *VerifiedExperienceTopicV1, at time.Time) (VerifiedExperienceReferenceV1, error) {
	var zero VerifiedExperienceReferenceV1
	if at.IsZero() || x.Kind != RunExperienceAcceptedV1 || x.Scope.Kind != RunExperienceProjectScopeV1 || x.ValidateSources(candidate, &accepted) != nil || candidate == nil || !candidate.ExpiresAt.After(at) || candidate.CreatedAt.After(at) {
		return zero, ErrRunExperienceV1
	}
	cd, e := canonicaljson.Fingerprint("yifold.verified-experience.candidate.v1", *candidate)
	if e != nil {
		return zero, e
	}
	r := VerifiedExperienceReferenceV1{Version: 1, ReviewOnly: true, ExperienceDigest: x.Digest, ScopeDigest: x.ScopeDigest, Accepted: accepted, CandidateDigest: cd, CandidateExpiresAt: candidate.ExpiresAt.UTC(), Target: target, Topic: topic}
	if topic != nil && !topic.ExpiresAt.After(at) {
		return zero, ErrRunExperienceV1
	}
	r.Digest, e = r.fingerprint()
	if e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(r)
	if e != nil {
		return zero, e
	}
	return DecodeVerifiedExperienceReferenceV1(raw)
}
func (r VerifiedExperienceReferenceV1) fingerprint() (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("yifold.verified-experience.reference.v1", r)
}
func (r VerifiedExperienceReferenceV1) Validate() error {
	t := r.Target
	if r.Version != 1 || !r.ReviewOnly || t.Task.TaskID == r.Accepted.Task.TaskID || !t.Task.valid() || !experienceNumber(t.DefinitionRevision) || !r.Accepted.Task.valid() || !r.Accepted.Workflow.valid() || !experienceNativeID(r.Accepted.ReviewHead.RunID, "run") || !experienceEvent(r.Accepted.ReviewHead, r.Accepted.ReviewHead.RunID) || r.Accepted.ReviewHead.EventType != "run_completed" || t.ScopeDigest != r.ScopeDigest || t.SourceCriterionMatchDigest != r.Accepted.CriterionDigest || r.CandidateExpiresAt.IsZero() || r.CandidateExpiresAt.Location() != time.UTC {
		return ErrRunExperienceV1
	}
	for _, d := range []string{r.ExperienceDigest, r.ScopeDigest, r.CandidateDigest, t.TaskDigest, t.PlanDigest, t.DefinitionDigest, t.ConfigDigest, t.AcceptanceDigest, t.SourceCriterionMatchDigest, r.Accepted.WorkspaceHash, r.Accepted.Workflow.EventHash, r.Accepted.ReviewHead.EventHash, r.Accepted.AcceptanceDigest, r.Accepted.EvidenceSHA256} {
		if !experienceDigest(d) {
			return ErrRunExperienceV1
		}
	}
	if q := r.Topic; q != nil {
		if q.ScopeDigest != r.ScopeDigest || !experienceNumber(q.HeadSequence) || q.ExpiresAt.IsZero() || q.ExpiresAt.Location() != time.UTC {
			return ErrRunExperienceV1
		}
		for _, d := range []string{q.TopicDigest, q.MembershipDigest, q.HeadHash, q.CurrentDecisionDigest} {
			if !experienceDigest(d) {
				return ErrRunExperienceV1
			}
		}
	}
	d, e := r.fingerprint()
	if e != nil || d != r.Digest {
		return ErrRunExperienceV1
	}
	return nil
}
func DecodeVerifiedExperienceReferenceV1(raw []byte) (VerifiedExperienceReferenceV1, error) {
	var zero, r VerifiedExperienceReferenceV1
	if len(raw) == 0 || len(raw) > 16384 || !utf8.Valid(raw) {
		return zero, ErrRunExperienceV1
	}
	c, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil || json.Unmarshal(c, &r) != nil {
		return zero, ErrRunExperienceV1
	}
	b, e := canonicaljson.Marshal(r)
	if e != nil || !bytes.Equal(c, b) || r.Validate() != nil {
		return zero, ErrRunExperienceV1
	}
	return r, nil
}

// Compare only freshly independently resolved references; never mint authority.
func (r VerifiedExperienceReferenceV1) MatchesCurrentV1(current VerifiedExperienceReferenceV1, at time.Time) bool {
	return !at.IsZero() && r.Validate() == nil && current.Validate() == nil && r.CandidateExpiresAt.After(at) && (r.Topic == nil || r.Topic.ExpiresAt.After(at)) && reflect.DeepEqual(r, current)
}
