//go:build darwin || linux

package app

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

type singleReviewFixtureV1 struct {
	req      ProjectVerificationSingleReviewRequest
	plan     workflow.ProjectVerificationSinglePlanV1
	claim    ProjectVerificationSingleClaim
	terminal ProjectVerificationSingleTerminal
	result   ProjectVerificationSingleCommandResult
	reader   pairReviewTestReader
	records  map[string]workflowsqlite.ScheduleContinuationRecord
}

func newSingleReviewFixtureV1(t *testing.T, b pairReviewTestFixture, scope *TaskScope, launch, criterion, check, container string, failed bool) singleReviewFixtureV1 {
	t.Helper()
	var spec contract.VerificationCommandSpec
	for _, c := range b.plan.Commands {
		if c.ID == check {
			spec = c
		}
	}
	if spec.ID == "" {
		spec = b.plan.Commands[0]
		spec.ID = check
	}
	p := workflow.ProjectVerificationSinglePlanV1{Version: 1, Mode: workflow.ProjectVerificationSingleModeV1, LaunchID: launch, WorkspaceHash: b.plan.WorkspaceHash,
		StateScopeHash: b.plan.StateScopeHash, TaskID: b.plan.TaskID, TaskRevision: b.plan.TaskRevision, AcceptanceDigest: b.plan.AcceptanceDigest, CriterionID: criterion,
		ReadScope: workflow.ProjectVerificationSingleReadScopeV1, Baseline: b.plan.Baseline, Program: b.plan.Program, Command: spec, Files: b.plan.Files, MaxCommands: 1}
	digest, e := p.Digest()
	if e != nil {
		t.Fatal(e)
	}
	slot, e := projectVerificationSingleSlotDigestV1(p)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := workflow.EncodeProjectVerificationSinglePlanV1(p)
	if e != nil {
		t.Fatal(e)
	}
	reader := pairReviewTestReader{}
	ask := ProjectVerificationPairAsk{CommandID: check, Fingerprint: pairReviewTestPin("5"), RuleID: "verification_process_execution", Effect: "ask"}
	if scope != nil {
		ask, e = projectVerificationSingleAskV1(*scope, p.WorkspaceHash, p)
		if e != nil {
			t.Fatal(e)
		}
	}
	def := b.claim.Definition
	def.ID = taskPlanDefinitionID(TaskID(p.TaskID))
	started := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	claim := ProjectVerificationSingleClaim{Version: 1, Mode: p.Mode, LaunchID: launch, WorkspaceHash: p.WorkspaceHash, StateScopeHash: p.StateScopeHash,
		PlanDigest: digest, TaskID: p.TaskID, TaskRevision: p.TaskRevision, AcceptanceDigest: p.AcceptanceDigest, CriterionID: criterion, CheckID: check, SlotDigest: slot,
		PlanRef: pairReviewTestRawArtifact(reader, raw, "application/json"), Anchor: b.claim.Anchor, Definition: def, Approval: ask, StartedAt: started}
	claim.ReviewDigest, e = projectVerificationSingleReviewDigestV1(ProjectVerificationSinglePreview{Version: 1, Plan: p, Anchor: claim.Anchor, Definition: def, PlanDigest: digest, Approval: ask, ReviewOnly: true, SlotDigest: slot})
	if e != nil {
		t.Fatal(e)
	}
	start := pairReviewTestRecord(t, projectVerificationSingleClaimDomain, claim, started)
	claimRef := pairReviewTestArtifact(t, reader, claim)
	outputRef := pairReviewTestRawArtifact(reader, []byte("synthetic recorded output"), "application/octet-stream")
	r := tools.ProjectedProgramPairCommandReceiptV1{ID: check, CommandIndex: 0, ArgumentsSHA256: projectVerificationPairSHA(spec.Arguments), ContainerID: container, Outcome: "completed",
		Started: true, Terminal: true, ContainerRemoved: true, RuntimeVerified: true, MountVerified: true, ImageID: p.Program.ImageID, DaemonID: p.Program.DockerDaemonID,
		BeforeObservation: p.Baseline.Observation, AfterObservation: p.Baseline.Observation, ExitCode: 0, OutputSHA256: outputRef.SHA256, OutputBytes: outputRef.Bytes}
	outcome := "check_passed"
	if failed {
		r.Outcome = "failed"
		r.ExitCode = 1
		outcome = "check_failed"
	}
	result := ProjectVerificationSingleCommandResult{Version: 1, Mode: p.Mode, LaunchID: launch, WorkspaceHash: p.WorkspaceHash, StateScopeHash: p.StateScopeHash,
		PlanDigest: digest, ClaimDigest: start.Digest, CriterionID: criterion, SlotDigest: slot, CommandIndex: 0, CommandID: check, ApprovalFingerprint: ask.Fingerprint, Receipt: r, OutputRef: outputRef}
	terminal := ProjectVerificationSingleTerminal{Version: 1, Mode: p.Mode, LaunchID: launch, WorkspaceHash: p.WorkspaceHash, StateScopeHash: p.StateScopeHash,
		PlanDigest: digest, ClaimDigest: start.Digest, ClaimRef: claimRef, CriterionID: criterion, CheckID: check, SlotDigest: slot, ResultRef: pairReviewTestArtifact(t, reader, result),
		StartedAt: started, FinishedAt: started.Add(time.Second), CleanupConfirmed: true, State: "results_recorded", Outcome: outcome}
	req := ProjectVerificationSingleReviewRequest{LaunchID: launch, ExpectedPlanDigest: digest, CriterionID: criterion, CheckID: check}
	records := map[string]workflowsqlite.ScheduleContinuationRecord{"start:" + launch: start, "result:" + launch: pairReviewTestRecord(t, projectVerificationSingleResultDomain, terminal, started)}
	return singleReviewFixtureV1{req: req, plan: p, claim: claim, terminal: terminal, result: result, reader: reader, records: records}
}

// Shared synthetic recorded metadata fixture, explicitly not physical Docker
// execution. The opt-in E2E owns actual installed-runtime evidence.
func newSingleReviewTestFixtureForReservation(t *testing.T, launch, criterion, check, container string) (projectVerificationPairReviewReader, map[string]workflowsqlite.ScheduleContinuationRecord, string) {
	t.Helper()
	f := newSingleReviewFixtureV1(t, newPairReviewTestFixture(t), nil, launch, criterion, check, container, false)
	return f.reader, f.records, f.claim.SlotDigest
}

func TestProjectVerificationSingleEvidenceB113(t *testing.T) {
	b := newPairReviewTestFixture(t)
	for _, failed := range []bool{false, true} {
		f := newSingleReviewFixtureV1(t, b, nil, "single-fixture", "one", "first", strings.Repeat("9", 64), failed)
		ev, e := readProjectVerificationSingleEvidenceV1(f.reader, f.req, f.plan.WorkspaceHash, f.plan.StateScopeHash, f.records)
		if e != nil || !reflect.DeepEqual(ev.terminal, f.terminal) || ev.result.Receipt.ExitCode != f.result.Receipt.ExitCode {
			t.Fatal("original exact recorded result refused", e)
		}
		other := f.plan
		other.LaunchID = "another-launch"
		slot, e := projectVerificationSingleSlotDigestV1(other)
		if e != nil || slot != f.claim.SlotDigest {
			t.Fatal("launch changes immutable slot")
		}
		other.TaskRevision++
		slot, e = projectVerificationSingleSlotDigestV1(other)
		if e != nil || slot == f.claim.SlotDigest {
			t.Fatal("task revision not bound")
		}
		for _, bad := range []ProjectVerificationSingleReviewRequest{
			{LaunchID: "other-launch", ExpectedPlanDigest: f.req.ExpectedPlanDigest, CriterionID: f.req.CriterionID, CheckID: f.req.CheckID},
			{LaunchID: f.req.LaunchID, ExpectedPlanDigest: pairReviewTestPin("a"), CriterionID: f.req.CriterionID, CheckID: f.req.CheckID},
			{LaunchID: f.req.LaunchID, ExpectedPlanDigest: f.req.ExpectedPlanDigest, CriterionID: "other", CheckID: f.req.CheckID},
			{LaunchID: f.req.LaunchID, ExpectedPlanDigest: f.req.ExpectedPlanDigest, CriterionID: f.req.CriterionID, CheckID: "second"},
		} {
			if v, e := readProjectVerificationSingleEvidenceV1(f.reader, bad, f.plan.WorkspaceHash, f.plan.StateScopeHash, f.records); e == nil || v.claim.LaunchID != "" {
				t.Fatal("foreign evidence accepted")
			}
		}
		f.reader[f.result.OutputRef.SHA256] = []byte("not original")
		if _, e := readProjectVerificationSingleEvidenceV1(f.reader, f.req, f.plan.WorkspaceHash, f.plan.StateScopeHash, f.records); e == nil {
			t.Fatal("changed output accepted")
		}
		delete(f.records, "result:"+f.req.LaunchID)
		if _, e := readProjectVerificationSingleEvidenceV1(f.reader, f.req, f.plan.WorkspaceHash, f.plan.StateScopeHash, f.records); e == nil {
			t.Fatal("claim only treated as completed")
		}
	}
	if !projectVerificationSingleCriterionV1(b.acceptance, "one", "first") ||
		projectVerificationSingleCriterionV1(b.acceptance, "checks", "first") || projectVerificationSingleCriterionV1(b.acceptance, "one", "second") {
		t.Fatal("singleton criterion proof loosened")
	}
}

func TestProjectVerificationPairStatusMixedSingleB113(t *testing.T) {
	b := newProjectPairStatusFixture(t, false)
	f := newSingleReviewFixtureV1(t, b.f, &b.scope, "single-fixture", "one", "first", strings.Repeat("9", 64), true)
	original, e := projectVerificationPairStatusSnapshotV1(context.Background(), b.f.reader, b.scope, b.hash, b.stateHash, b.req, b.f.records)
	if e != nil {
		t.Fatal(e)
	}
	reader := pairReviewTestReader{}
	for k, v := range b.f.reader {
		reader[k] = v
	}
	for k, v := range f.reader {
		reader[k] = v
	}
	records := map[string]workflowsqlite.ScheduleContinuationRecord{}
	for k, v := range b.f.records {
		records[k] = v
	}
	for k, v := range f.records {
		records[k] = v
	}
	got, e := projectVerificationPairStatusSnapshotV1(context.Background(), reader, b.scope, b.hash, b.stateHash, b.req, records)
	if e != nil || !reflect.DeepEqual(got, original) {
		t.Fatal("valid singleton changed old pair status", e)
	}
	newView, e := projectVerificationSingleStatusSnapshotV1(context.Background(), reader, b.scope, b.hash, b.stateHash, f.req, records)
	if e != nil || newView.Status != "results_recorded" || newView.Terminal == nil || newView.Terminal.Outcome != "check_failed" || !newView.ReadOnly || !newView.HistoricalOnly || newView.AcceptanceGranted {
		t.Fatal("known historical singleton RED unavailable", e)
	}
	if v, e := projectVerificationPairStatusSnapshotV1(context.Background(), reader, b.scope, b.hash, b.stateHash, ProjectVerificationPairStatusRequest{LaunchID: f.req.LaunchID, ExpectedPlanDigest: f.req.ExpectedPlanDigest}, records); e == nil || v.ClaimObserved {
		t.Fatal("single selected as pair")
	}
	delete(records, "result:"+f.req.LaunchID)
	got, e = projectVerificationPairStatusSnapshotV1(context.Background(), reader, b.scope, b.hash, b.stateHash, b.req, records)
	if e != nil || !reflect.DeepEqual(got, original) {
		t.Fatal("known unresolved singleton changes original pair metadata", e)
	}
	newView, e = projectVerificationSingleStatusSnapshotV1(context.Background(), reader, b.scope, b.hash, b.stateHash, f.req, records)
	if e != nil || newView.Status != "claim_recorded" || newView.Terminal != nil || newView.ClaimRef == nil || newView.DispatchAuthorized || newView.RecoveryAuthorized {
		t.Fatal("claim-only history misread", e)
	}
	delete(records, "start:"+f.req.LaunchID)
	records["result:"+f.req.LaunchID] = f.records["result:"+f.req.LaunchID]
	if v, e := projectVerificationPairStatusSnapshotV1(context.Background(), reader, b.scope, b.hash, b.stateHash, b.req, records); e == nil || v.ClaimObserved {
		t.Fatal("orphan singleton not fail closed")
	}
}
