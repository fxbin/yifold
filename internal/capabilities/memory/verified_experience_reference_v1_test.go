package memory

import (
	"bytes"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

func TestVerifiedExperienceReferenceB194(t *testing.T) {
	scope, source, c, attempts := experienceTestFixture(t)
	scope.Kind = RunExperienceProjectScopeV1
	scope.Task = nil
	a := experienceTestAccepted(scope, source)
	x, e := NewRunExperienceV1(scope, source, &c, &a, attempts)
	if e != nil {
		t.Fatal(e)
	}
	at := c.CreatedAt.Add(time.Minute)
	target := VerifiedExperienceTargetV1{Task: RunExperienceTaskRefV1{TaskID: domain.NewID("task"), TaskRevision: 1}, TaskDigest: experienceTestHash("a"), ScopeDigest: x.ScopeDigest, PlanDigest: experienceTestHash("b"), DefinitionRevision: 1, DefinitionDigest: experienceTestHash("c"), ConfigDigest: experienceTestHash("d"), AcceptanceDigest: experienceTestHash("e"), SourceCriterionMatchDigest: a.CriterionDigest}
	topic := VerifiedExperienceTopicV1{ScopeDigest: x.ScopeDigest, TopicDigest: experienceTestHash("1"), MembershipDigest: experienceTestHash("2"), HeadSequence: 1, HeadHash: experienceTestHash("3"), CurrentDecisionDigest: experienceTestHash("4"), ExpiresAt: at.Add(time.Minute).UTC()}
	r, e := NewVerifiedExperienceReferenceV1(x, &c, a, target, &topic, at)
	if e != nil {
		t.Fatal(e)
	}
	b, e := canonicaljson.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	decoded, e := DecodeVerifiedExperienceReferenceV1(b)
	if e != nil || !r.MatchesCurrentV1(decoded, at) {
		t.Fatal(e)
	}
	if _, e = DecodeVerifiedExperienceReferenceV1(bytes.Replace(b, []byte(`"review_only":true`), []byte(`"review_only":true,"raw_history":"private"`), 1)); e == nil {
		t.Fatal("unknown body admitted")
	}
	for name, change := range map[string]func(*VerifiedExperienceTargetV1){"same_task": func(v *VerifiedExperienceTargetV1) { v.Task = a.Task }, "other_scope": func(v *VerifiedExperienceTargetV1) { v.ScopeDigest = experienceTestHash("f") }, "other_criterion": func(v *VerifiedExperienceTargetV1) { v.SourceCriterionMatchDigest = experienceTestHash("f") }} {
		t.Run(name, func(t *testing.T) {
			v := target
			change(&v)
			if _, e := NewVerifiedExperienceReferenceV1(x, &c, a, v, &topic, at); e == nil {
				t.Fatal("invalid reference")
			}
		})
	}
	drift := target
	drift.PlanDigest = experienceTestHash("f")
	changed, e := NewVerifiedExperienceReferenceV1(x, &c, a, drift, &topic, at)
	if e != nil || r.MatchesCurrentV1(changed, at) {
		t.Fatal("current drift not detected")
	}
	if r.MatchesCurrentV1(decoded, topic.ExpiresAt) {
		t.Fatal("expired topic")
	}
	if _, e := NewVerifiedExperienceReferenceV1(x, &c, a, target, nil, c.ExpiresAt); e == nil {
		t.Fatal("expired candidate")
	}
}
