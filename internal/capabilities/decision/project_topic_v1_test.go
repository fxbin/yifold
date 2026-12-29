package decision

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func projectTopicDigestFixture(c string) string    { return "sha256:" + strings.Repeat(c, 64) }
func projectTopicPrincipalFixture(c string) string { return "principal_" + strings.Repeat(c, 64) }

func projectTopicFixture(t *testing.T) (ProjectRegistrationV1, string, ProjectMemberV1) {
	t.Helper()
	m := ProjectMemberV1{WorkspaceID: projectTopicDigestFixture("a"), StateScopeID: projectTopicDigestFixture("b")}
	n := ProjectMemberV1{WorkspaceID: projectTopicDigestFixture("c"), StateScopeID: projectTopicDigestFixture("d")}
	r, err := NewProjectRegistrationV1(projectTopicPrincipalFixture("1"), projectTopicDigestFixture("2"), 1, []ProjectMemberV1{n, m})
	if err != nil {
		t.Fatal(err)
	}
	topic, err := NewProjectTopicIDV1(r.ProjectID, projectTopicDigestFixture("3"))
	if err != nil {
		t.Fatal(err)
	}
	return r, topic, m
}

func projectTopicSourceFixture(t *testing.T, r ProjectRegistrationV1, topic string, m ProjectMemberV1, head ProjectTopicHeadV1, ordinal int, supersedes, action string, resolve bool) ProjectTopicSourceV1 {
	t.Helper()
	proposal := fixtureProposal()
	proposal.Project = r.ProjectID
	proposal.Owner = r.OwnerID
	proposal.Kind = KindAuthoritative
	proposal.Decision = fmt.Sprintf("Synthetic bounded decision %d", ordinal)
	proposal.Supersedes = supersedes
	proposal.Now = fixtureTime.Add(time.Duration(ordinal) * time.Hour)
	candidate, err := NewProposal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	report := EvidenceReport{CheckedAt: proposal.Now.Add(time.Minute)}
	for _, ref := range candidate.Evidence {
		status := EvidenceStatus{RecordID: candidate.ID, Ref: ref, Status: EvidenceResolutionMissing}
		if resolve {
			status.Status = EvidenceResolutionFound
			status.Digest = ref.EventHash
			report.Resolved++
		} else {
			report.Unresolved++
		}
		report.Statuses = append(report.Statuses, status)
	}
	binding, err := PreviewProjectTopicReviewV1(r, topic, m, head, candidate, report)
	if err != nil {
		t.Fatal(err)
	}
	review := ProjectTopicHumanReviewV1{BindingDigest: binding.Digest, ActorID: r.OwnerID, Action: action, DecisionRef: projectTopicDigestFixture(fmt.Sprintf("%x", ordinal)), At: proposal.Now.Add(2 * time.Minute)}
	return ProjectTopicSourceV1{Candidate: candidate, Evidence: report, HumanReview: review}
}

func TestProjectTopicV1RegistrationBound(t *testing.T) {
	r, _, m := projectTopicFixture(t)
	if r.Validate() != nil || len(r.Members) != 2 || r.Members[0] != m {
		t.Fatal("registration not canonical")
	}
	swapped := []ProjectMemberV1{r.Members[1], r.Members[0]}
	same, err := NewProjectRegistrationV1(r.OwnerID, r.RegistrationDigest, r.Generation, swapped)
	if err != nil || same.MembershipDigest != r.MembershipDigest || same.ProjectID != r.ProjectID {
		t.Fatal("ordering drift", err)
	}
	newer, err := NewProjectRegistrationV1(r.OwnerID, r.RegistrationDigest, 2, r.Members)
	if err != nil || newer.ProjectID != r.ProjectID || newer.MembershipDigest == r.MembershipDigest {
		t.Fatal("generation not bound", err)
	}
	for name, mutate := range map[string]func(*ProjectRegistrationV1){
		"owner":      func(x *ProjectRegistrationV1) { x.OwnerID = projectTopicPrincipalFixture("9") },
		"generation": func(x *ProjectRegistrationV1) { x.Generation++ },
		"member":     func(x *ProjectRegistrationV1) { x.Members[0].StateScopeID = projectTopicDigestFixture("9") },
		"duplicate":  func(x *ProjectRegistrationV1) { x.Members[1] = x.Members[0] },
		"order":      func(x *ProjectRegistrationV1) { x.Members[0], x.Members[1] = x.Members[1], x.Members[0] },
		"raw_path":   func(x *ProjectRegistrationV1) { x.Members[0].WorkspaceID = "/private/path" },
		"project":    func(x *ProjectRegistrationV1) { x.ProjectID = "project_" + strings.Repeat("9", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			x := r
			x.Members = append([]ProjectMemberV1{}, r.Members...)
			mutate(&x)
			if x.Validate() == nil {
				t.Fatal("tampered registration accepted")
			}
		})
	}
	if _, err := NewProjectRegistrationV1(r.OwnerID, r.RegistrationDigest, 1, []ProjectMemberV1{m, m}); err == nil {
		t.Fatal("duplicate membership accepted")
	}
	if _, err := NewProjectRegistrationV1(r.OwnerID, r.RegistrationDigest, 0, r.Members); err == nil {
		t.Fatal("zero generation")
	}
}

func TestProjectTopicV1ExactCASReplay(t *testing.T) {
	r, topic, m := projectTopicFixture(t)
	genesis := ProjectTopicHeadV1{}
	first := projectTopicSourceFixture(t, r, topic, m, genesis, 1, "", ActionConfirmed, true)
	e1, p1, err := AppendProjectTopicV1(r, topic, r.OwnerID, nil, nil, genesis, m, first)
	if err != nil || p1.Head.Seq != 1 || p1.LastRecordedConfirmation != first.Candidate.ID || first.Candidate.Status != StatusProposed {
		t.Fatal("first version", err)
	}
	second := projectTopicSourceFixture(t, r, topic, r.Members[1], p1.Head, 2, first.Candidate.ID, ActionRejected, false)
	e2, p2, err := AppendProjectTopicV1(r, topic, r.OwnerID, []ProjectTopicEventV1{e1}, []ProjectTopicSourceV1{first}, p1.Head, r.Members[1], second)
	if err != nil || p2.Head.Seq != 2 || p2.LastRecordedConfirmation != first.Candidate.ID {
		t.Fatal("review rejection must not erase earlier reference", err)
	}
	third := projectTopicSourceFixture(t, r, topic, m, p2.Head, 3, first.Candidate.ID, ActionConfirmed, true)
	events := []ProjectTopicEventV1{e1, e2}
	sources := []ProjectTopicSourceV1{first, second}
	e3, p3, err := AppendProjectTopicV1(r, topic, r.OwnerID, events, sources, p2.Head, m, third)
	if err != nil || p3.Head.Seq != 3 || p3.LastRecordedConfirmation != third.Candidate.ID || len(events) != 2 || len(sources) != 2 {
		t.Fatal("third version", err)
	}
	events = append(events, e3)
	sources = append(sources, third)
	cold, err := ReplayProjectTopicV1(r, topic, r.OwnerID, events, sources)
	if err != nil || cold != p3 {
		t.Fatal("cold replay", err)
	}
	if _, _, err := AppendProjectTopicV1(r, topic, r.OwnerID, events, sources, p1.Head, m, third); err == nil {
		t.Fatal("stale head")
	}
	raw, err := json.Marshal(e3)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{third.Candidate.Decision, third.Candidate.Context, third.Candidate.Rationale, "synthetic-private-error"} {
		if strings.Contains(string(raw), hidden) {
			t.Fatal("body leaked into metadata")
		}
	}
	other, err := NewProjectTopicIDV1(r.ProjectID, projectTopicDigestFixture("4"))
	if err != nil || other == topic {
		t.Fatal("topic identity", err)
	}
	if _, err := ReplayProjectTopicV1(r, other, r.OwnerID, events, sources); err == nil {
		t.Fatal("cross topic replay")
	}
	if _, err := ReplayProjectTopicV1(r, topic, projectTopicPrincipalFixture("9"), events, sources); err == nil {
		t.Fatal("foreign principal")
	}
	newer, err := NewProjectRegistrationV1(r.OwnerID, r.RegistrationDigest, 2, r.Members)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReplayProjectTopicV1(newer, topic, r.OwnerID, events, sources); err == nil {
		t.Fatal("membership generation drift")
	}
	if _, err := ReplayProjectTopicV1(r, topic, r.OwnerID, events[1:], sources[1:]); err == nil {
		t.Fatal("missing genesis")
	}
	if _, err := ReplayProjectTopicV1(r, topic, r.OwnerID, events, sources[:2]); err == nil {
		t.Fatal("missing independent source")
	}
}

func TestProjectTopicV1RejectMismatchedInputs(t *testing.T) {
	r, topic, m := projectTopicFixture(t)
	source := projectTopicSourceFixture(t, r, topic, m, ProjectTopicHeadV1{}, 1, "", ActionConfirmed, true)
	e, _, err := AppendProjectTopicV1(r, topic, r.OwnerID, nil, nil, ProjectTopicHeadV1{}, m, source)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*ProjectTopicSourceV1){
		"candidate_content": func(s *ProjectTopicSourceV1) { s.Candidate.Decision = "different synthetic text" },
		"candidate_status":  func(s *ProjectTopicSourceV1) { s.Candidate.Status = StatusActive },
		"candidate_expiry":  func(s *ProjectTopicSourceV1) { s.Candidate.ExpiresAt = s.Candidate.ExpiresAt.Add(-time.Hour) },
		"evidence_mismatch": func(s *ProjectTopicSourceV1) { s.Evidence.Statuses[0].Digest = projectTopicDigestFixture("9") },
		"evidence_counts":   func(s *ProjectTopicSourceV1) { s.Evidence.Resolved = 0 },
		"human_actor":       func(s *ProjectTopicSourceV1) { s.HumanReview.ActorID = projectTopicPrincipalFixture("8") },
		"human_reference":   func(s *ProjectTopicSourceV1) { s.HumanReview.DecisionRef = projectTopicDigestFixture("8") },
		"human_binding":     func(s *ProjectTopicSourceV1) { s.HumanReview.BindingDigest = projectTopicDigestFixture("8") },
		"human_time":        func(s *ProjectTopicSourceV1) { s.HumanReview.At = s.Candidate.ExpiresAt },
		"human_action":      func(s *ProjectTopicSourceV1) { s.HumanReview.Action = "auto_approve" },
	} {
		t.Run(name, func(t *testing.T) {
			s := source
			s.Evidence.Statuses = append([]EvidenceStatus{}, source.Evidence.Statuses...)
			mutate(&s)
			if _, err := ReplayProjectTopicV1(r, topic, r.OwnerID, []ProjectTopicEventV1{e}, []ProjectTopicSourceV1{s}); err == nil {
				t.Fatal("mismatched source accepted")
			}
		})
	}
	wrong := e
	wrong.Hash = projectTopicDigestFixture("8")
	if _, err := ReplayProjectTopicV1(r, topic, r.OwnerID, []ProjectTopicEventV1{wrong}, []ProjectTopicSourceV1{source}); err == nil {
		t.Fatal("tampered hash")
	}
	foreign := ProjectMemberV1{WorkspaceID: m.WorkspaceID, StateScopeID: projectTopicDigestFixture("9")}
	if _, _, err := AppendProjectTopicV1(r, topic, r.OwnerID, nil, nil, ProjectTopicHeadV1{}, foreign, source); err == nil {
		t.Fatal("unregistered exact scope")
	}
	unresolved := projectTopicSourceFixture(t, r, topic, m, ProjectTopicHeadV1{}, 2, "", ActionConfirmed, false)
	if _, _, err := AppendProjectTopicV1(r, topic, r.OwnerID, nil, nil, ProjectTopicHeadV1{}, m, unresolved); err == nil {
		t.Fatal("confirmation without exact evidence")
	}
}

func TestProjectTopicV1ForeignTopicCannotBeRegisteredByReview(t *testing.T) {
	r, _, m := projectTopicFixture(t)
	other, err := NewProjectRegistrationV1(r.OwnerID, projectTopicDigestFixture("9"), r.Generation, r.Members)
	if err != nil || other.ProjectID == r.ProjectID {
		t.Fatal("foreign project fixture", err)
	}
	foreignTopic, err := NewProjectTopicIDV1(other.ProjectID, projectTopicDigestFixture("3"))
	if err != nil {
		t.Fatal(err)
	}
	s := fixtureProposal()
	s.Project, s.Owner = r.ProjectID, r.OwnerID
	candidate, err := NewProposal(s)
	if err != nil {
		t.Fatal(err)
	}
	report := EvidenceReport{CheckedAt: s.Now.UTC(), Resolved: 1, Statuses: []EvidenceStatus{{RecordID: candidate.ID, Ref: candidate.Evidence[0], Status: EvidenceResolutionFound, Digest: candidate.Evidence[0].EventHash}}}
	if _, err := PreviewProjectTopicReviewV1(r, foreignTopic, m, ProjectTopicHeadV1{}, candidate, report); err == nil {
		t.Fatal("foreign project topic admitted into local review")
	}
}

func TestProjectTopicV1DuplicateAndForkRejection(t *testing.T) {
	r, topic, m := projectTopicFixture(t)
	first := projectTopicSourceFixture(t, r, topic, m, ProjectTopicHeadV1{}, 1, "", ActionConfirmed, true)
	e, p, err := AppendProjectTopicV1(r, topic, r.OwnerID, nil, nil, ProjectTopicHeadV1{}, m, first)
	if err != nil {
		t.Fatal(err)
	}
	events, sources := []ProjectTopicEventV1{e}, []ProjectTopicSourceV1{first}
	second := projectTopicSourceFixture(t, r, topic, m, p.Head, 2, first.Candidate.ID, ActionConfirmed, true)
	second.HumanReview.DecisionRef = first.HumanReview.DecisionRef
	if _, _, err := AppendProjectTopicV1(r, topic, r.OwnerID, events, sources, p.Head, m, second); err == nil {
		t.Fatal("reused independent human reference")
	}
	third := projectTopicSourceFixture(t, r, topic, m, p.Head, 3, "", ActionRejected, true)
	if _, _, err := AppendProjectTopicV1(r, topic, r.OwnerID, events, sources, p.Head, m, third); err == nil {
		t.Fatal("missing replacement predecessor")
	}
	dup := first
	dup.Candidate.Supersedes = first.Candidate.ID
	binding, err := PreviewProjectTopicReviewV1(r, topic, m, p.Head, dup.Candidate, dup.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	dup.HumanReview.BindingDigest = binding.Digest
	dup.HumanReview.DecisionRef = projectTopicDigestFixture("8")
	dup.HumanReview.At = dup.HumanReview.At.Add(time.Minute)
	if _, _, err := AppendProjectTopicV1(r, topic, r.OwnerID, events, sources, p.Head, m, dup); err == nil {
		t.Fatal("reused candidate under new human reference")
	}
	if _, err := ReplayProjectTopicV1(r, topic, r.OwnerID, []ProjectTopicEventV1{e, e}, []ProjectTopicSourceV1{first, first}); err == nil {
		t.Fatal("duplicate head replay")
	}
}
