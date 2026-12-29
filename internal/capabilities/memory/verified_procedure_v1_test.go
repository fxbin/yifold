package memory

import (
	"bytes"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
	"testing"
	"time"
)

func TestVerifiedProcedureB200(t *testing.T) {
	scope, src, c, attempts := experienceTestFixture(t)
	scope.Kind = RunExperienceProjectScopeV1
	scope.Task = nil
	a := experienceTestAccepted(scope, src)
	x, e := NewRunExperienceV1(scope, src, &c, &a, attempts)
	if e != nil {
		t.Fatal(e)
	}
	at := c.CreatedAt.Add(time.Minute)
	target := VerifiedExperienceTargetV1{Task: RunExperienceTaskRefV1{TaskID: domain.NewID("task"), TaskRevision: 1}, TaskDigest: experienceTestHash("a"), ScopeDigest: x.ScopeDigest, PlanDigest: experienceTestHash("b"), DefinitionRevision: 1, DefinitionDigest: experienceTestHash("c"), ConfigDigest: experienceTestHash("d"), AcceptanceDigest: experienceTestHash("e"), SourceCriterionMatchDigest: a.CriterionDigest}
	r, e := NewVerifiedExperienceReferenceV1(x, &c, a, target, nil, at)
	if e != nil {
		t.Fatal(e)
	}
	worker, program := string(domain.NewRunID()), string(domain.NewRunID())
	proof := VerifiedProcedureEvidenceV1{ReadSucceeded: EventEvidenceRef{RunID: worker, EventSeq: 4, EventType: string(domain.EventOperationSucceeded), EventHash: experienceTestHash("4")}, UpdateSucceeded: EventEvidenceRef{RunID: worker, EventSeq: 8, EventType: string(domain.EventOperationSucceeded), EventHash: experienceTestHash("8")}, ProgramVerified: EventEvidenceRef{RunID: program, EventSeq: 7, EventType: string(domain.EventVerificationFinished), EventHash: experienceTestHash("7")}, ReviewHead: a.ReviewHead}
	p, e := NewVerifiedProcedureV1(r, proof, at)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := canonicaljson.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	decoded, e := DecodeVerifiedProcedureV1(raw)
	if e != nil || !decoded.MatchesCurrentV1(r, proof, at) {
		t.Fatal(e)
	}
	if _, e = DecodeVerifiedProcedureV1(bytes.Replace(raw, []byte(`"review_only":true`), []byte(`"review_only":true,"raw_private":"bad"`), 1)); e == nil {
		t.Fatal("extra data")
	}
	for name, mut := range map[string]func(*VerifiedProcedureEvidenceV1){"reverse": func(p *VerifiedProcedureEvidenceV1) {
		p.ReadSucceeded, p.UpdateSucceeded = p.UpdateSucceeded, p.ReadSucceeded
	}, "same_program": func(p *VerifiedProcedureEvidenceV1) { p.ProgramVerified.RunID = p.ReadSucceeded.RunID }, "review": func(p *VerifiedProcedureEvidenceV1) { p.ReviewHead.EventHash = experienceTestHash("f") }, "unknown": func(p *VerifiedProcedureEvidenceV1) { p.ReadSucceeded.EventType = string(domain.EventOperationFailed) }} {
		t.Run(name, func(t *testing.T) {
			q := proof
			mut(&q)
			if _, e := NewVerifiedProcedureV1(r, q, at); e == nil {
				t.Fatal("invalid proof")
			}
		})
	}
	p.Steps[0] = "arbitrary command"
	p.Digest, _ = p.fingerprint()
	if p.Validate() == nil {
		t.Fatal("arbitrary executable step")
	}
	if _, e = NewVerifiedProcedureV1(r, proof, c.ExpiresAt); e == nil {
		t.Fatal("expired reference")
	}
}
