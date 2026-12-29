//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestVerifiedExperienceChoiceB196(t *testing.T) {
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
	prev, e := svc.PreviewTaskMemory(ctx, scope, selection)
	if e != nil {
		t.Fatal(e)
	}
	candidate, e := svc.CaptureTaskMemory(ctx, scope, selection, prev.Digest)
	if e != nil {
		t.Fatal(e)
	}
	cold, e := svc.GetTask(ctx, scope, completed.ID)
	if e != nil {
		t.Fatal(e)
	}
	q = acceptedExperienceSelectionB126(t, scope, cold)
	target, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "Distinct synthetic choice Task", Criteria: original.Definition.Criteria})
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
	trap := Service{NewProvider: func(config.Config) (ports.Provider, error) { t.Fatal("choice assembled Provider"); return nil, nil }}
	r, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", nil)
	if e != nil {
		t.Fatal(e)
	}
	before := experienceFilesB121(t, scope.StateDir)
	if _, e = trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", nil, r, "wrong"); e == nil {
		t.Fatal("unreviewed choice")
	}
	c, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("choice review wrote state")
	}
	// Same live choice: one winner only; no second artifact or authorization.
	var wg sync.WaitGroup
	type result struct {
		receipt verifiedExperienceChoiceReceiptV1
		err     error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); v, e := trap.writeVerifiedExperienceChoiceV1(ctx, c); results <- result{v, e} }()
	}
	wg.Wait()
	close(results)
	count := 0
	var receipt verifiedExperienceChoiceReceiptV1
	for result := range results {
		if result.err == nil {
			count++
			receipt = result.receipt
		}
	}
	if count != 1 || !receipt.ReviewOnly || receipt.ReferenceDigest != r.Digest || receipt.Artifact.TruncatedPreview != "" {
		t.Fatalf("one choice winner=%d", count)
	}
	root := manifestArtifactRoot(scope.StateDir, q.Scope.WorkspaceHash)
	store := artifact.Store{Root: root}
	raw, e := store.OpenBounded(receipt.Artifact, verifiedExperienceChoiceMaxV1)
	if e != nil {
		t.Fatal(e)
	}
	var m verifiedExperienceChoiceMaterialV1
	if json.Unmarshal(raw, &m) != nil || m.Reference.Validate() != nil || !r.MatchesCurrentV1(m.Reference, time.Now()) || m.Kind != "verified_experience_reference" {
		t.Fatal("invalid exact metadata body")
	}
	for _, secret := range []string{original.Definition.Goal, target.Definition.Goal, original.Definition.Criteria[0].Statement, "tool_name", "arguments", "raw_history"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("private body copied")
		}
	}
	after := experienceFilesB121(t, scope.StateDir)
	if len(after) != len(before)+1 {
		t.Fatalf("expected exactly one metadata artifact, before=%d after=%d", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("changed original %s", k)
		}
	}
	actual, e := svc.GetTask(ctx, scope, target.ID)
	if e != nil || actual.WorkflowBinding != nil || len(actual.Assignments) != 0 || actual.Completion != nil {
		t.Fatal("target was executed", e)
	}
	// Actual externally pinned B127 topic receipt with independent current
	// synthetic ledger, using the already verified original Review/artifact.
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
	refs := []decision.EvidenceRef{{Kind: decision.EvidenceKindJournalEvent, RunID: r.Accepted.ReviewHead.RunID, EventSeq: r.Accepted.ReviewHead.EventSeq, EventHash: strings.TrimPrefix(r.Accepted.ReviewHead.EventHash, "sha256:")}, {Kind: decision.EvidenceKindArtifact, Digest: r.Accepted.EvidenceSHA256}}
	appendReview := func(prev decision.ProjectTopicHeadV1, prior, text, action, refID string) (decision.DecisionRecord, decision.ProjectTopicHeadV1) {
		t.Helper()
		now := time.Now().UTC()
		rec, e := l.Propose(decision.Proposal{Project: reg.ProjectID, Owner: reg.OwnerID, Kind: decision.KindAuthoritative, Context: "synthetic private context", Decision: text, Rationale: "synthetic private rationale", Evidence: refs, Now: now, Supersedes: prior})
		if e != nil {
			t.Fatal(e)
		}
		report := decision.EvidenceReport{CheckedAt: now, Resolved: 2}
		for _, ref := range rec.Evidence {
			d := ref.EventHash
			if d == "" {
				d = ref.Digest
			}
			report.Statuses = append(report.Statuses, decision.EvidenceStatus{RecordID: rec.ID, Ref: ref, Status: decision.EvidenceResolutionFound, Digest: d})
		}
		b, e := decision.PreviewProjectTopicReviewV1(reg, f.topic, member, prev, rec, report)
		if e != nil {
			t.Fatal(e)
		}
		h := decision.ProjectTopicHumanReviewV1{BindingDigest: b.Digest, ActorID: reg.OwnerID, Action: action, DecisionRef: refID, At: now}
		f.sources[rec.ID] = decision.ProjectTopicSourceV1{Candidate: rec, Evidence: report, HumanReview: h}
		_, p, e := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, prev, b, h, f.scope, f.source)
		if e != nil {
			t.Fatal(e)
		}
		if action == decision.ActionConfirmed {
			if _, e = l.Confirm(rec.ID, decision.HumanApproval{Approver: reg.OwnerID, At: now}); e != nil {
				t.Fatal(e)
			}
		}
		return rec, p.Head
	}
	current, head := appendReview(decision.ProjectTopicHeadV1{}, "", "synthetic private decision", decision.ActionConfirmed, projectTopicTestDigestV1("4"))
	topic := &verifiedExperienceTopicSelectionV1{origin: f.origin, topic: f.topic, head: head, scope: f.scope, source: f.source, current: func(_ context.Context, id string) (decision.DecisionRecord, error) { return l.Get(id) }}
	rTopic, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", topic)
	if e != nil {
		t.Fatal(e)
	}
	choiceTopic, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", topic, rTopic, rTopic.Digest)
	if e != nil {
		t.Fatal(e)
	}
	topicReceipt, e := trap.writeVerifiedExperienceChoiceV1(ctx, choiceTopic)
	if e != nil || topicReceipt.ReferenceDigest != rTopic.Digest || topicReceipt.Artifact.SHA256 == receipt.Artifact.SHA256 {
		t.Fatal("topic material", e)
	}
	topicRaw, e := store.OpenBounded(topicReceipt.Artifact, verifiedExperienceChoiceMaxV1)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(topicRaw, []byte("synthetic private")) {
		t.Fatal("topic private content copied")
	}
	waitingTopic, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", topic, rTopic, rTopic.Digest)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = appendReview(head, current.ID, "synthetic rejected correction", decision.ActionRejected, projectTopicTestDigestV1("5"))
	beforeTopicFailure := experienceFilesB121(t, scope.StateDir)
	if _, e = trap.writeVerifiedExperienceChoiceV1(ctx, waitingTopic); e == nil {
		t.Fatal("topic correction drift admitted")
	}
	if !reflect.DeepEqual(beforeTopicFailure, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("topic drift wrote artifact")
	}
	// Hold original workspace lock: selected choice burns rather than reopening,
	// retrying, stealing the lock or returning a prior artifact receipt.
	c2, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest)
	if e != nil {
		t.Fatal(e)
	}
	lp := workspaceLockPath(scope.StateDir, q.Scope.WorkspaceHash)
	held, e := lock.AcquireExisting(lp)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = trap.writeVerifiedExperienceChoiceV1(ctx, c2); e == nil {
		t.Fatal("competing lock bypass")
	}
	if e = held.Release(); e != nil {
		t.Fatal(e)
	}
	if _, e = trap.writeVerifiedExperienceChoiceV1(ctx, c2); e == nil {
		t.Fatal("spent lock conflict retried")
	}
	// Same-byte replacement of the original lock between review/use is not the
	// same inode. The original temporary fixture is restored, never the choice.
	replaced, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest)
	if e != nil {
		t.Fatal(e)
	}
	oldLock := lp + ".b196-original"
	if e = os.Rename(lp, oldLock); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(lp, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = trap.writeVerifiedExperienceChoiceV1(ctx, replaced); e == nil {
		t.Fatal("replaced original lock admitted")
	}
	if e = os.Remove(lp); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(oldLock, lp); e != nil {
		t.Fatal(e)
	}
	if _, e = trap.writeVerifiedExperienceChoiceV1(ctx, replaced); e == nil {
		t.Fatal("restored lock reminted spent choice")
	}
	// Actual saved target definition revision changes after review, no old receipt.
	drift, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest)
	if e != nil {
		t.Fatal(e)
	}
	newer, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, target.ID, saved.Revision, 7, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	savedNew, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, target.ID, target.Revision, saved.Revision, newer.Digest, 7, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	driftBefore := experienceFilesB121(t, scope.StateDir)
	if _, e = trap.writeVerifiedExperienceChoiceV1(ctx, drift); e == nil {
		t.Fatal("changed target plan admitted")
	}
	if !reflect.DeepEqual(driftBefore, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("drift wrote artifact")
	}
	anchor = TaskPlanReviewAnchor{TaskRevision: target.Revision, DefinitionRevision: savedNew.Revision, Digest: newer.Digest}
	r, e = trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", nil)
	if e != nil {
		t.Fatal(e)
	}
	// Revoke actual candidate after choice, then materialize. No additional
	// artifact or prior receipt reuse is allowed even when bytes already exist.
	c3, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.RevokeMemory(ctx, MemoryRevokeOptions{CandidateID: candidate.ID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}); e != nil {
		t.Fatal(e)
	}
	beforeFailure := experienceFilesB121(t, scope.StateDir)
	if _, e = trap.writeVerifiedExperienceChoiceV1(ctx, c3); e == nil {
		t.Fatal("revoked source choice admitted")
	}
	if !reflect.DeepEqual(beforeFailure, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("declined choice wrote state")
	}
}
