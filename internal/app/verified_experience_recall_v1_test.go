//go:build darwin || linux

package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestVerifiedExperienceRecallB194(t *testing.T) {
	ctx := t.Context()
	svc, scope, original := newTaskWorkflowFixture(t)
	var e error
	scope.Workspace, e = filepath.EvalSymlinks(scope.Workspace)
	if e != nil {
		t.Fatal(e)
	}
	scope.StateDir, e = filepath.EvalSymlinks(scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(scope.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	started, e := svc.StartTaskWorkflow(ctx, scope, original.ID, TaskWorkflowOptions{Revision: original.Revision})
	if e != nil {
		t.Fatal(e)
	}
	q := acceptedExperienceSelectionB126(t, scope, started)
	completed, e := svc.CompleteTask(ctx, scope, started.ID, started.Revision, q.RunID)
	if e != nil {
		t.Fatal(e)
	}
	selection := TaskMemorySelection{TaskID: completed.ID, Revision: completed.Revision, CriterionID: "build", TTL: time.Hour}
	preview, e := svc.PreviewTaskMemory(ctx, scope, selection)
	if e != nil {
		t.Fatal(e)
	}
	candidate, e := svc.CaptureTaskMemory(ctx, scope, selection, preview.Digest)
	if e != nil {
		t.Fatal(e)
	}
	cold, e := svc.GetTask(ctx, scope, completed.ID)
	if e != nil {
		t.Fatal(e)
	}
	q = acceptedExperienceSelectionB126(t, scope, cold)
	target, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "Distinct synthetic next Task", Criteria: original.Definition.Criteria})
	if e != nil {
		t.Fatal(e)
	}
	p, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, target.ID, 0, 6, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, target.ID, target.Revision, 0, p.Digest, 6, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: target.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}
	trap := Service{NewProvider: func(config.Config) (ports.Provider, error) { t.Fatal("preview assembled Provider"); return nil, nil }}
	before := experienceFilesB121(t, scope.StateDir)
	r, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", nil)
	if e != nil || !r.ReviewOnly || r.Topic != nil {
		t.Fatal("verified recall", e)
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("preview changed cold state")
	}
	again, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", nil)
	if e != nil || !r.MatchesCurrentV1(again, time.Now()) {
		t.Fatal("cold repeat", e)
	}
	bad := anchor
	bad.TaskRevision++
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, bad, "build", nil); e == nil {
		t.Fatal("drift")
	}
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, original.ID, anchor, "build", nil); e == nil {
		t.Fatal("same task")
	}
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "other", nil); e == nil {
		t.Fatal("other criterion")
	}
	// A real B127 private topic receipt and an independently current synthetic
	// Decision Ledger. Only the original verified Review and artifact are used.
	f := newProjectTopicTestFixtureV1(t)
	member := decision.ProjectMemberV1{WorkspaceID: q.Scope.WorkspaceHash, StateScopeID: q.Scope.StateScopeHash}
	reg, e := decision.NewProjectRegistrationV1(f.proof.Principal, projectTopicTestDigestV1("2"), 1, []decision.ProjectMemberV1{member})
	if e != nil {
		t.Fatal(e)
	}
	f.proof.Registration = reg
	f.proof.Member = member
	f.topic, e = decision.NewProjectTopicIDV1(reg.ProjectID, projectTopicTestDigestV1("3"))
	if e != nil {
		t.Fatal(e)
	}
	if e = initializeProjectTopicLedgerV1(ctx, f.origin, f.scope); e != nil {
		t.Fatal(e)
	}
	l := decision.NewLedger()
	now := time.Now().UTC().Add(-time.Minute)
	refs := []decision.EvidenceRef{{Kind: decision.EvidenceKindJournalEvent, RunID: r.Accepted.ReviewHead.RunID, EventSeq: r.Accepted.ReviewHead.EventSeq, EventHash: strings.TrimPrefix(r.Accepted.ReviewHead.EventHash, "sha256:")}, {Kind: decision.EvidenceKindArtifact, Digest: r.Accepted.EvidenceSHA256}}
	c, e := l.Propose(decision.Proposal{Project: reg.ProjectID, Owner: reg.OwnerID, Kind: decision.KindAuthoritative, Context: "synthetic", Decision: "synthetic reviewed correction", Rationale: "synthetic", Evidence: refs, Now: now})
	if e != nil {
		t.Fatal(e)
	}
	report := decision.EvidenceReport{CheckedAt: now, Resolved: 2}
	for _, ref := range c.Evidence {
		d := ref.EventHash
		if d == "" {
			d = ref.Digest
		}
		report.Statuses = append(report.Statuses, decision.EvidenceStatus{RecordID: c.ID, Ref: ref, Status: decision.EvidenceResolutionFound, Digest: d})
	}
	b, e := decision.PreviewProjectTopicReviewV1(reg, f.topic, member, decision.ProjectTopicHeadV1{}, c, report)
	if e != nil {
		t.Fatal(e)
	}
	h := decision.ProjectTopicHumanReviewV1{BindingDigest: b.Digest, ActorID: reg.OwnerID, Action: decision.ActionConfirmed, DecisionRef: projectTopicTestDigestV1("4"), At: now.Add(time.Second)}
	f.sources[c.ID] = decision.ProjectTopicSourceV1{Candidate: c, Evidence: report, HumanReview: h}
	_, projection, e := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, decision.ProjectTopicHeadV1{}, b, h, f.scope, f.source)
	if e != nil {
		t.Fatal(e)
	}
	sel := &verifiedExperienceTopicSelectionV1{origin: f.origin, topic: f.topic, head: projection.Head, scope: f.scope, source: f.source, current: func(_ context.Context, id string) (decision.DecisionRecord, error) { return l.Get(id) }}
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", sel); e == nil {
		t.Fatal("historical confirmed not current")
	}
	if _, e = l.Confirm(c.ID, decision.HumanApproval{Approver: reg.OwnerID, At: h.At}); e != nil {
		t.Fatal(e)
	}
	topicBefore := projectTopicTestSnapshotV1(t, f.origin.path)
	rr, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", sel)
	if e != nil || rr.Topic == nil {
		t.Fatal("active topic", e)
	}
	if !reflect.DeepEqual(topicBefore, projectTopicTestSnapshotV1(t, f.origin.path)) || !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("topic preview changed state")
	}
	wrong := *sel
	wrong.head.Hash = projectTopicTestDigestV1("5")
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", &wrong); e == nil {
		t.Fatal("wrong head")
	}
	// A separate actual topic snapshot keeps an unchanged current head to test revocation.
	topic2, e := decision.NewProjectTopicIDV1(reg.ProjectID, projectTopicTestDigestV1("7"))
	if e != nil {
		t.Fatal(e)
	}
	b2, e := decision.PreviewProjectTopicReviewV1(reg, topic2, member, decision.ProjectTopicHeadV1{}, c, report)
	if e != nil {
		t.Fatal(e)
	}
	h2 := h
	h2.BindingDigest = b2.Digest
	f2 := f
	f2.sources = map[string]decision.ProjectTopicSourceV1{c.ID: {Candidate: c, Evidence: report, HumanReview: h2}}
	_, p2, e := appendProjectTopicLedgerV1(ctx, f2.origin, topic2, decision.ProjectTopicHeadV1{}, b2, h2, f2.scope, f2.source)
	if e != nil {
		t.Fatal(e)
	}
	sel2 := *sel
	sel2.topic = topic2
	sel2.head = p2.Head
	sel2.source = f2.source
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", &sel2); e != nil {
		t.Fatal("independent unchanged topic head", e)
	}
	// Actual B127 latest rejection retains the old confirmation as historical
	// even while current native Decision Ledger is active. New recall refuses it.
	ts := time.Now().UTC()
	rec, e := l.Propose(decision.Proposal{Project: reg.ProjectID, Owner: reg.OwnerID, Kind: decision.KindAuthoritative, Context: "synthetic", Decision: "synthetic rejected correction", Rationale: "synthetic", Evidence: refs, Now: ts, Supersedes: c.ID})
	if e != nil {
		t.Fatal(e)
	}
	rep := decision.EvidenceReport{CheckedAt: ts, Resolved: 2}
	for _, ref := range rec.Evidence {
		d := ref.EventHash
		if d == "" {
			d = ref.Digest
		}
		rep.Statuses = append(rep.Statuses, decision.EvidenceStatus{RecordID: rec.ID, Ref: ref, Status: decision.EvidenceResolutionFound, Digest: d})
	}
	b3, e := decision.PreviewProjectTopicReviewV1(reg, f.topic, member, sel.head, rec, rep)
	if e != nil {
		t.Fatal(e)
	}
	h3 := decision.ProjectTopicHumanReviewV1{BindingDigest: b3.Digest, ActorID: reg.OwnerID, Action: decision.ActionRejected, DecisionRef: projectTopicTestDigestV1("6"), At: ts}
	f.sources[rec.ID] = decision.ProjectTopicSourceV1{Candidate: rec, Evidence: rep, HumanReview: h3}
	_, p3, e := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, sel.head, b3, h3, f.scope, f.source)
	if e != nil {
		t.Fatal(e)
	}
	sel.head = p3.Head
	legacy, e := readProjectTopicLedgerV1(ctx, f.origin, f.topic, sel.head, f.scope, f.source)
	if e != nil || legacy.LastRecordedConfirmation != c.ID {
		t.Fatal("legacy historical confirmation did not persist", e)
	}
	if active, e := l.Get(c.ID); e != nil || active.EffectiveStatus(time.Now().UTC()) != decision.StatusActive {
		t.Fatal("fixture current not active", e)
	}
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", sel); e == nil {
		t.Fatal("latest rejected correction bypass")
	}
	if _, e = l.Revoke(c.ID, decision.RevokeReasonHumanRequest, reg.OwnerID, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", &sel2); e == nil {
		t.Fatal("revoked current decision")
	}
	if _, e = svc.RevokeMemory(ctx, MemoryRevokeOptions{CandidateID: candidate.ID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}); e != nil {
		t.Fatal(e)
	}
	if _, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", nil); e == nil {
		t.Fatal("revoked candidate")
	}
}
