//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestVerifiedProcedurePreparedB204(t *testing.T) {
	ctx := t.Context()
	canonical := func(p string) string {
		v, e := filepath.EvalSymlinks(p)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	cfg := workflowExecConfig(nil)
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/grep", "-qx", b200New, b200Path}}}
	scope := TaskScope{Workspace: canonical(t.TempDir()), StateDir: canonical(t.TempDir()), Config: cfg}
	if e := os.Chmod(scope.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(scope.Workspace, b200Path), []byte(b200Old+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	worker := &b200Provider{readPath: b200Path}
	reviewer := &workflowReviewFixture{path: b200Path, output: "{\"findings\":[]}"}
	svc := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Tools.VerificationFilesOnly {
			return reviewer, nil
		}
		return worker, nil
	}}
	criterion := contract.AcceptanceCriterion{ID: "build", Statement: "synthetic selected criterion", Required: true, Checks: []string{"check"}}
	original, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "synthetic original update", Criteria: []contract.AcceptanceCriterion{criterion}})
	if e != nil {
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
	// Original synthetic source used its recorded config; next file-only
	// plan admission must retain real current write/Program Ask.
	scope.Config.Policy.Write = "ask"
	scope.Config.Policy.Exec = "ask"
	trap := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("prepared review assembled Provider")
		return nil, nil
	}}
	type fixture struct {
		target TaskID
		anchor TaskPlanReviewAnchor
		ref    memory.VerifiedExperienceReferenceV1
		proc   memory.VerifiedProcedureV1
		choice verifiedExperienceChoiceReceiptV1
		live   *verifiedProcedurePreparedSelectionV1
	}
	makeTarget := func(name string, topic *verifiedExperienceTopicSelectionV1) fixture {
		t.Helper()
		target, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: name, Criteria: []contract.AcceptanceCriterion{criterion}})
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
		a := TaskPlanReviewAnchor{TaskRevision: target.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}
		r, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, a, "build", topic)
		if e != nil {
			t.Fatal(e)
		}
		proc, e := trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, a, "build", topic, r, r.Digest, memory.VerifiedProcedureReadBeforeUpdateV1)
		if e != nil {
			t.Fatal(e)
		}
		c, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, a, "build", topic, r, r.Digest)
		if e != nil {
			t.Fatal(e)
		}
		choice, e := trap.writeVerifiedExperienceChoiceV1(ctx, c)
		if e != nil {
			t.Fatal(e)
		}
		bad := choice
		bad.Artifact.SHA256 = projectTopicTestDigestV1("d")
		if _, e = trap.newVerifiedProcedurePreparedSelectionV1(ctx, scope, q, target.ID, a, "build", topic, r, proc, proc.Digest, bad); e == nil {
			t.Fatal("wrong B196 actual artifact")
		}
		live, e := trap.newVerifiedProcedurePreparedSelectionV1(ctx, scope, q, target.ID, a, "build", topic, r, proc, proc.Digest, choice)
		if e != nil {
			t.Fatal(e)
		}
		return fixture{target.ID, a, r, proc, choice, live}
	}
	prepare := func(f fixture) TaskView {
		t.Helper()
		v, e := trap.prepareReviewedTaskWorkflowColdV1(ctx, scope, f.target, f.anchor, scope.Config.Fingerprint())
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	f := makeTarget("synthetic next original ordinary prepared", nil)
	// Prepared selection is not preparation or execution authorization.
	premature, e := trap.newVerifiedProcedurePreparedSelectionV1(ctx, scope, q, f.target, f.anchor, "build", nil, f.ref, f.proc, f.proc.Digest, f.choice)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = trap.reviewVerifiedProcedurePreparedV1(ctx, premature); e == nil {
		t.Fatal("unprepared target admitted")
	}
	beforePrepared := experienceFilesB121(t, scope.StateDir)
	prepared := prepare(f)
	if reflect.DeepEqual(beforePrepared, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("fixture missing real prepare CAS")
	}
	before := experienceFilesB121(t, scope.StateDir)
	for _, path := range []string{scope.databasePath(q.Scope.WorkspaceHash), workflowDBPath(scope.StateDir, q.Scope.WorkspaceHash)} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if info, e := os.Lstat(path + suffix); e == nil {
				t.Logf("synthetic %s%s bytes=%d", filepath.Base(path), suffix, info.Size())
			}
		}
	}
	receipt, material, e := trap.reviewVerifiedProcedurePreparedV1(ctx, f.live)
	if e != nil || !receipt.ReviewOnly || receipt.ReferenceDigest != f.ref.Digest || receipt.ProcedureDigest != f.proc.Digest || receipt.PreparedRevision != prepared.Revision || receipt.WorkflowID != workflow.ID(prepared.WorkflowBinding.WorkflowID) || receipt.MaterialBytes != int64(len(material)) || receipt.MaterialSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(material))) {
		t.Fatal("prepared exact material", e)
	}
	for _, secret := range []string{b200Old, b200New, b200Path, "/usr/bin/grep", criterion.Statement, "replacements", "arguments"} {
		if bytes.Contains([]byte(material), []byte(secret)) {
			t.Fatal("raw source leaked")
		}
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("read-only prepared review wrote state")
	}
	if _, _, e = trap.reviewVerifiedProcedurePreparedV1(ctx, f.live); e == nil {
		t.Fatal("spent witness repeated")
	}
	wpath := workflowDBPath(scope.StateDir, q.Scope.WorkspaceHash)
	pin, e := experienceColdFileV1(wpath)
	if e != nil {
		t.Fatal(e)
	}
	if !requireColdPreparedWorkflowAbsentV1(ctx, wpath, pin, q.Scope.WorkspaceHash, receipt.WorkflowID) || requireColdPreparedWorkflowAbsentV1(ctx, wpath, pin, q.Scope.WorkspaceHash, workflow.ID(q.Workflow.WorkflowID)) {
		t.Fatal("cold exact prospective absence confused with existing original history")
	}
	// Actual alternative saved plan and preparation drift after original review.
	drift := makeTarget("synthetic other target revised plan", nil)
	newer, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, drift.target, drift.anchor.DefinitionRevision, 7, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, drift.target, drift.anchor.TaskRevision, drift.anchor.DefinitionRevision, newer.Digest, 7, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	changed := drift
	changed.anchor = TaskPlanReviewAnchor{TaskRevision: drift.anchor.TaskRevision, DefinitionRevision: saved.Revision, Digest: newer.Digest}
	_ = prepare(changed)
	before = experienceFilesB121(t, scope.StateDir)
	if _, _, e = trap.reviewVerifiedProcedurePreparedV1(ctx, drift.live); e == nil {
		t.Fatal("changed actual frozen plan admitted")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("failed drift review wrote state")
	}
	// Actual B127 original topic enabled by independent synthetic DecisionLedger
	// then rejected latest correction after the actual target Prepare.
	tf := newProjectTopicTestFixtureV1(t)
	member := decision.ProjectMemberV1{WorkspaceID: q.Scope.WorkspaceHash, StateScopeID: q.Scope.StateScopeHash}
	reg, e := decision.NewProjectRegistrationV1(tf.proof.Principal, projectTopicTestDigestV1("2"), 1, []decision.ProjectMemberV1{member})
	if e != nil {
		t.Fatal(e)
	}
	tf.proof.Registration = reg
	tf.proof.Member = member
	tf.topic, e = decision.NewProjectTopicIDV1(reg.ProjectID, projectTopicTestDigestV1("3"))
	if e != nil {
		t.Fatal(e)
	}
	if e = initializeProjectTopicLedgerV1(ctx, tf.origin, tf.scope); e != nil {
		t.Fatal(e)
	}
	l := decision.NewLedger()
	refs := []decision.EvidenceRef{{Kind: decision.EvidenceKindJournalEvent, RunID: f.ref.Accepted.ReviewHead.RunID, EventSeq: f.ref.Accepted.ReviewHead.EventSeq, EventHash: strings.TrimPrefix(f.ref.Accepted.ReviewHead.EventHash, "sha256:")}, {Kind: decision.EvidenceKindArtifact, Digest: f.ref.Accepted.EvidenceSHA256}}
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
		b, e := decision.PreviewProjectTopicReviewV1(reg, tf.topic, member, prev, rec, report)
		if e != nil {
			t.Fatal(e)
		}
		h := decision.ProjectTopicHumanReviewV1{BindingDigest: b.Digest, ActorID: reg.OwnerID, Action: action, DecisionRef: refID, At: now}
		tf.sources[rec.ID] = decision.ProjectTopicSourceV1{Candidate: rec, Evidence: report, HumanReview: h}
		_, p, e := appendProjectTopicLedgerV1(ctx, tf.origin, tf.topic, prev, b, h, tf.scope, tf.source)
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
	topic := &verifiedExperienceTopicSelectionV1{origin: tf.origin, topic: tf.topic, head: head, scope: tf.scope, source: tf.source, current: func(_ context.Context, id string) (decision.DecisionRecord, error) { return l.Get(id) }}
	tfPositive := makeTarget("synthetic selected topic positive", topic)
	_ = prepare(tfPositive)
	_, tm, e := trap.reviewVerifiedProcedurePreparedV1(ctx, tfPositive.live)
	if e != nil || strings.Contains(tm, "synthetic private") {
		t.Fatal("topic prepared material", e)
	}
	tfDrift := makeTarget("synthetic selected topic correction", topic)
	_ = prepare(tfDrift)
	_, _ = appendReview(head, current.ID, "synthetic rejected correction", decision.ActionRejected, projectTopicTestDigestV1("5"))
	before = experienceFilesB121(t, scope.StateDir)
	if _, _, e = trap.reviewVerifiedProcedurePreparedV1(ctx, tfDrift.live); e == nil {
		t.Fatal("topic correction admitted")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("topic drift produced state")
	}
	revoke := makeTarget("synthetic revoked source", nil)
	_ = prepare(revoke)
	if _, e = svc.RevokeMemory(ctx, MemoryRevokeOptions{CandidateID: candidate.ID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}); e != nil {
		t.Fatal(e)
	}
	before = experienceFilesB121(t, scope.StateDir)
	if _, _, e = trap.reviewVerifiedProcedurePreparedV1(ctx, revoke.live); e == nil {
		t.Fatal("revoked source admitted")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("revoked source review wrote state")
	}
}
