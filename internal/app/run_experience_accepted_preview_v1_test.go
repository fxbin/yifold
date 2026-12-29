//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func acceptedExperienceSelectionB126(t *testing.T, scope TaskScope, view TaskView) AcceptedRunExperienceSelectionV1 {
	t.Helper()
	ctx := context.Background()
	s, e := ResolveRunExperienceProjectScopeV1(scope)
	if e != nil {
		t.Fatal(e)
	}
	if view.Workflow == nil || view.Workflow.Verification == nil {
		t.Fatal("absent synthetic verification report")
	}
	report := view.Workflow.Verification
	wfID := workflow.ID(view.Workflow.WorkflowID)
	ws, e := workflowsqlite.Open(workflowDBPath(scope.StateDir, s.WorkspaceHash))
	if e != nil {
		t.Fatal(e)
	}
	wevents, e := ws.Load(ctx, wfID)
	if e != nil {
		t.Fatal(e)
	}
	if e = ws.Close(); e != nil {
		t.Fatal(e)
	}
	j, e := openJournal(scope.StateDir, s.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(ctx, report.ReviewRunID)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	if len(wevents) == 0 || len(events) == 0 {
		t.Fatal("synthetic evidence absent")
	}
	whead := wevents[len(wevents)-1]
	return AcceptedRunExperienceSelectionV1{
		RunExperiencePreviewSelectionV1: RunExperiencePreviewSelectionV1{Scope: s, TaskID: view.ID, CurrentTaskRevision: view.Revision, RunID: report.ReviewRunID, Head: experienceAnchorV1(events[len(events)-1]), CriterionID: "build"},
		Workflow:                        memory.RunExperienceWorkflowRefV1{WorkflowID: string(wfID), Sequence: whead.Seq, EventHash: "sha256:" + whead.EventHash},
		WorkerRunID:                     report.WorkerRunID, ProgramRunID: report.ProgramRunID,
	}
}

func TestAcceptedRunExperienceB126(t *testing.T) {
	ctx := context.Background()
	svc, scope, current := newTaskWorkflowFixture(t)
	canonical := func(p string) string {
		r, e := filepath.EvalSymlinks(p)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	scope.Workspace, scope.StateDir = canonical(scope.Workspace), canonical(scope.StateDir)
	if e := os.Chmod(scope.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	view, e := svc.StartTaskWorkflow(ctx, scope, current.ID, TaskWorkflowOptions{Revision: current.Revision, ReworkAttempts: 0})
	if e != nil || view.State != task.Active || view.Workflow == nil || view.Workflow.Verification == nil {
		t.Fatal("synthetic workflow did not await task acceptance", e)
	}
	q := acceptedExperienceSelectionB126(t, scope, view)
	trap := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("cold preview assembled provider")
		return nil, nil
	}}
	before := experienceFilesB121(t, scope.StateDir)
	if _, e := trap.PreviewAcceptedRunExperienceV1(ctx, scope, q); e == nil {
		t.Fatal("unaccepted Task promoted")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("unaccepted read changed state")
	}
	completed, e := svc.CompleteTask(ctx, scope, view.ID, view.Revision, q.RunID)
	if e != nil || completed.State != task.Completed {
		t.Fatal("synthetic exact acceptance fixture", e)
	}
	t.Run("ordinary schema only", func(t *testing.T) {
		if completed.SchemaVersion != task.SchemaVersion || !narrowAcceptedWorkflowV1(completed) {
			t.Fatal("original ordinary accepted row rejected")
		}
		// Numeric reserved/future schema fixtures intentionally do not import
		// unfinished DAG schema support; this lane must compile independently.
		for _, version := range []int{0, 2, 9, 99} {
			foreign := completed
			foreign.SchemaVersion = version
			if narrowAcceptedWorkflowV1(foreign) {
				t.Fatalf("foreign schema %d entered ordinary acceptance", version)
			}
		}
		foreign := completed
		binding := *completed.WorkflowBinding
		binding.PlanMode = "goal-dag-claim-v1"
		foreign.WorkflowBinding = &binding
		if narrowAcceptedWorkflowV1(foreign) {
			t.Fatal("reserved plan mode entered ordinary acceptance")
		}
	})
	selection := TaskMemorySelection{TaskID: completed.ID, Revision: completed.Revision, CriterionID: "build", TTL: time.Hour}
	preview, e := svc.PreviewTaskMemory(ctx, scope, selection)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.CaptureTaskMemory(ctx, scope, selection, preview.Digest); e != nil {
		t.Fatal(e)
	}
	cold, e := svc.GetTask(ctx, scope, completed.ID)
	if e != nil || cold.State != task.Completed {
		t.Fatal(e)
	}
	q = acceptedExperienceSelectionB126(t, scope, cold)
	before = experienceFilesB121(t, scope.StateDir)
	accepted, e := trap.PreviewAcceptedRunExperienceV1(ctx, scope, q)
	if e != nil {
		t.Fatal(e)
	}
	x := accepted.Experience
	if !accepted.ReviewOnly || accepted.AcceptanceEvidence != "verified_historical" || accepted.TransportEvidence != "unavailable" || accepted.UsageEvidence != "unavailable" ||
		x.Kind != memory.RunExperienceAcceptedV1 || x.Accepted == nil || x.Source.Head != q.Head || x.Source.Task == nil || x.Source.Task.TaskRevision != q.CurrentTaskRevision || x.Source.Workflow == nil || *x.Source.Workflow != q.Workflow || x.Accepted.ReviewHead != q.Head || x.CandidateID != preview.CandidateID || x.Accepted.AcceptanceDigest != cold.Definition.AcceptanceDigest || x.Accepted.EvidenceSHA256 != cold.Completion.EvidenceRef.SHA256 || accepted.Counts.ReportedUsage != 0 {
		t.Fatalf("invalid historical preview: %+v", accepted)
	}
	body, e := json.Marshal(accepted)
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"Create a file with one known marker", "验证已创建的文件", scope.Workspace, scope.StateDir, "created.txt", "/usr/bin/true", "task_prompt_digest"} {
		if strings.Contains(string(body), s) {
			t.Fatalf("private value in preview: %q", s)
		}
	}
	reread, e := (Service{}).PreviewAcceptedRunExperienceV1(ctx, scope, q)
	if e != nil || !reflect.DeepEqual(accepted, reread) {
		t.Fatal("cold accepted rerender changed", e)
	}
	for _, tc := range []struct {
		name   string
		change func(*AcceptedRunExperienceSelectionV1)
	}{
		{"wrong criterion", func(q *AcceptedRunExperienceSelectionV1) { q.CriterionID = "foreign" }},
		{"old task revision", func(q *AcceptedRunExperienceSelectionV1) { q.CurrentTaskRevision-- }},
		{"old workflow", func(q *AcceptedRunExperienceSelectionV1) { q.Workflow.Sequence-- }},
		{"wrong workflow hash", func(q *AcceptedRunExperienceSelectionV1) { q.Workflow.EventHash = "sha256:" + strings.Repeat("d", 64) }},
		{"wrong review tail", func(q *AcceptedRunExperienceSelectionV1) { q.Head.EventSeq-- }},
		{"swapped worker program", func(q *AcceptedRunExperienceSelectionV1) {
			q.WorkerRunID, q.ProgramRunID = q.ProgramRunID, q.WorkerRunID
		}},
		{"unrelated worker", func(q *AcceptedRunExperienceSelectionV1) { q.WorkerRunID = domain.NewRunID() }},
		{"wrong owner", func(q *AcceptedRunExperienceSelectionV1) { q.Scope.OwnerDigest = "sha256:" + strings.Repeat("1", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := q
			tc.change(&bad)
			v, e := trap.PreviewAcceptedRunExperienceV1(ctx, scope, bad)
			if e == nil || !reflect.DeepEqual(v, RunExperiencePreviewV1{}) {
				t.Fatal("unproved selection accepted")
			}
		})
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("accepted/rejected read changed state")
	}
	t.Run("hot workflow", func(t *testing.T) {
		sidecar := workflowDBPath(scope.StateDir, q.Scope.WorkspaceHash) + "-wal"
		if e := os.WriteFile(sidecar, []byte("synthetic hot WAL"), 0600); e != nil {
			t.Fatal(e)
		}
		before := experienceFilesB121(t, scope.StateDir)
		if _, e := trap.PreviewAcceptedRunExperienceV1(ctx, scope, q); e == nil {
			t.Fatal("hot Workflow accepted")
		}
		if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
			t.Fatal("hot read modified state")
		}
		if e := os.Remove(sidecar); e != nil {
			t.Fatal(e)
		}
	})
	t.Run("unrelated specialized marker", func(t *testing.T) {
		path := workflowDBPath(scope.StateDir, q.Scope.WorkspaceHash)
		id := workflow.NewID()
		db, e := sql.Open("sqlite", path)
		if e != nil {
			t.Fatal(e)
		}
		// 仅在独立合成库制造不完整的其他专属族标记；原三条 Run 与 Workflow 未改。
		result, e := db.Exec(`INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) SELECT ?,workspace_hash,seq,?,?,occurred_at,?,?,prev_hash,event_hash FROM workflow_events WHERE workflow_id=? AND seq=1`, id, domain.NewID("evt"), workflow.TaskParallelDecisionDeliveryEventSchemaV3, workflow.TaskParallelDecisionDeliveryWaveClaimedV3, []byte("{"), q.Workflow.WorkflowID)
		if e != nil {
			t.Fatal(e)
		}
		n, e := result.RowsAffected()
		if e != nil || n != 1 {
			t.Fatal("synthetic marker absent", e)
		}
		if e = db.Close(); e != nil {
			t.Fatal(e)
		}
		before := experienceFilesB121(t, scope.StateDir)
		if _, e := trap.PreviewAcceptedRunExperienceV1(ctx, scope, q); e == nil {
			t.Fatal("mixed scope accepted")
		}
		if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
			t.Fatal("mixed marker read changed state")
		}
		db, e = sql.Open("sqlite", path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec("DELETE FROM workflow_events WHERE workflow_id=?", id); e != nil {
			t.Fatal(e)
		}
		if e = db.Close(); e != nil {
			t.Fatal(e)
		}
	})
	t.Run("tampered final report", func(t *testing.T) {
		path, e := experienceWorkflowRefPathV1(manifestArtifactRoot(scope.StateDir, q.Scope.WorkspaceHash), x.Accepted.EvidenceSHA256)
		if e != nil {
			t.Fatal(e)
		}
		content, e := os.ReadFile(path)
		if e != nil || len(content) == 0 {
			t.Fatal(e)
		}
		bad := append([]byte(nil), content...)
		bad[0] ^= 1
		if e = os.WriteFile(path, bad, 0600); e != nil {
			t.Fatal(e)
		}
		before := experienceFilesB121(t, scope.StateDir)
		if _, e := trap.PreviewAcceptedRunExperienceV1(ctx, scope, q); e == nil {
			t.Fatal("tampered selected report accepted")
		}
		if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
			t.Fatal("tamper read changed state")
		}
		if e = os.WriteFile(path, content, 0600); e != nil {
			t.Fatal(e)
		}
	})
	t.Run("revoked original candidate", func(t *testing.T) {
		_, e := svc.RevokeMemory(ctx, MemoryRevokeOptions{CandidateID: x.CandidateID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config})
		if e != nil {
			t.Fatal(e)
		}
		// 仅合成夹具正常关闭旧写日志，预览本身从不清理边车。
		_ = acceptedExperienceSelectionB126(t, scope, cold)
		before := experienceFilesB121(t, scope.StateDir)
		if _, e := trap.PreviewAcceptedRunExperienceV1(ctx, scope, q); e == nil {
			t.Fatal("revoked original acceptance candidate allowed")
		}
		if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
			t.Fatal("revoked read changed state")
		}
		// 独立验收事实不依赖候选：撤销后仍可核对原历史验收，但预览不能重激活。
		facts, e := readAcceptedRunCriterionColdV1(ctx, scope, q)
		if e != nil || facts.criterion.TaskID != q.TaskID || facts.evidence != *x.Accepted {
			t.Fatal("cold criterion wrongly depends on revoked candidate", e)
		}
		if e = os.Remove(memoryDBPath(scope.StateDir, q.Scope.WorkspaceHash)); e != nil {
			t.Fatal(e)
		}
		before = experienceFilesB121(t, scope.StateDir)
		facts, e = readAcceptedRunCriterionColdV1(ctx, scope, q)
		if e != nil || facts.evidence != *x.Accepted {
			t.Fatal("cold criterion wrongly depends on absent memory", e)
		}
		if _, e = trap.PreviewAcceptedRunExperienceV1(ctx, scope, q); e == nil {
			t.Fatal("experience preview invented missing candidate")
		}
		if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
			t.Fatal("cold criterion or preview created memory")
		}

	})
}

func TestAcceptedExperienceReviewBoundaryB126(t *testing.T) {
	normal := domain.RunProjection{State: domain.RunCompleted}
	event := func(typ domain.EventType, p string) domain.Event {
		return domain.Event{Type: typ, Payload: json.RawMessage(p)}
	}
	read := event(domain.EventOperationStarted, `{"tool_name":"read_file","side_effect_class":"none"}`)
	if !experienceIndependentReviewV1(normal, []domain.Event{read}) {
		t.Fatal("ordinary read rejected")
	}
	for _, e := range []domain.Event{
		event(domain.EventOperationStarted, `{"tool_name":"exec","side_effect_class":"process"}`),
		event(domain.EventOperationStarted, `{"tool_name":"read_file","side_effect_class":"workspace"}`),
		event(domain.EventToolCallProposed, `{"tool_name":"delegate"}`),
		event(domain.EventVerificationCommandProposed, `{}`),
		event(domain.EventApprovalGranted, `{}`),
	} {
		if experienceIndependentReviewV1(normal, []domain.Event{read, e}) {
			t.Fatal("non-file review operation allowed")
		}
	}
	mutated := normal
	mutated.LastMutationSeq = 2
	if experienceIndependentReviewV1(mutated, []domain.Event{read}) {
		t.Fatal("mutated review allowed")
	}
}

func TestAcceptedExperienceArtifactEncodingB126(t *testing.T) {
	root := t.TempDir()
	typed := workflowRunOutput{RunID: domain.NewRunID(), Response: "synthetic response"}
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"exact", fmt.Sprintf(`{"run_id":%q,"response":"synthetic response"}`, typed.RunID), true},
		{"reordered", fmt.Sprintf(`{"response":"synthetic response","run_id":%q}`, typed.RunID), true},
		{"unknown", fmt.Sprintf(`{"run_id":%q,"response":"synthetic response","hidden":"unknown"}`, typed.RunID), false},
		{"duplicate", fmt.Sprintf(`{"run_id":%q,"response":"synthetic response","response":"synthetic response"}`, typed.RunID), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			digest := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
			path, e := experienceWorkflowRefPathV1(root, digest)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(path, body, 0600); e != nil {
				t.Fatal(e)
			}
			if got := experienceWorkflowArtifactTypedV1(root, digest, typed, 10<<20); got != tc.want {
				t.Fatalf("canonical encoding=%v want=%v", got, tc.want)
			}
		})
	}
}

func TestAcceptedExperienceProgramIdentityB126(t *testing.T) {
	acceptance, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "criterion", Statement: "synthetic required check", Required: true, Checks: []string{"required-check"}}})
	if err != nil {
		t.Fatal(err)
	}
	// RED witness: old native report accepts self-consistent claimed passed required-check
	// because it cannot see actual frozen command IDs. The actual plan ran only other-check.
	commands := []contract.VerificationCommandSpec{{ID: "other-check", Arguments: json.RawMessage(`{}`)}}
	fingerprint, err := contract.FingerprintVerificationCommands(commands)
	if err != nil {
		t.Fatal(err)
	}
	plan := contract.VerificationPlanSpec{VerificationID: "fixture-program", Commands: commands, CommandsFingerprint: fingerprint, Acceptance: &acceptance}
	criteria, coverage, conclusion := contract.EvaluateAcceptance(acceptance, []contract.AcceptanceCheckResult{{CheckID: "required-check", Executed: true, Passed: true}})
	digest := func(ch string) string { return "sha256:" + strings.Repeat(ch, 64) }
	worker, program, review := domain.NewRunID(), domain.NewRunID(), domain.NewRunID()
	programRef := contract.Ref{SHA256: digest("1"), Bytes: 1, MediaType: "application/json"}
	reviewRef := contract.Ref{SHA256: digest("2"), Bytes: 1, MediaType: "application/json"}
	planRef := contract.Ref{SHA256: digest("3"), Bytes: 1, MediaType: "application/json"}
	evidence := contract.AcceptanceEvidence{Version: contract.AcceptanceEvidenceVersion, RunID: string(program), AcceptanceDigest: acceptance.Digest,
		Subject: contract.EvidenceSubject{Kind: contract.EvidenceKindWorkspace, ID: digest("4"), Version: digest("5")}, Producer: contract.EvidenceProducer{Kind: contract.EvidenceProducerEngine, ID: contract.EvidenceProducerID},
		Source: contract.EvidenceSource{VerificationID: "fixture-program", PlanRef: &planRef, CommandsFingerprint: fingerprint}, Criteria: criteria, Coverage: coverage, Conclusion: conclusion}
	if err = evidence.Satisfies(acceptance, evidence.Subject.ID, evidence.Subject.Version); err != nil {
		t.Fatal("synthetic false report did not reproduce old gap", err)
	}
	legacy, err := buildWorkflowVerificationReport(workflowVerificationInputs{Acceptance: acceptance, WorkerRunID: worker, ProgramRunID: program, ReviewRunID: review, WorkspaceVersion: evidence.Subject.Version, ProgramEvidence: &evidence, ProgramRef: &programRef, ReviewRef: &reviewRef})
	if err != nil || legacy.Evaluation.Verdict != contract.VerdictPassed {
		t.Fatal("old source RED not reproduced", err)
	}
	if experienceProgramChecksV1(plan, acceptance, evidence) {
		t.Fatal("false check claimed passed against different actual plan")
	}
	plan.Commands = []contract.VerificationCommandSpec{{ID: "required-check", Arguments: json.RawMessage(`{}`)}}
	plan.CommandsFingerprint, err = contract.FingerprintVerificationCommands(plan.Commands)
	if err != nil {
		t.Fatal(err)
	}
	evidence.Source.CommandsFingerprint = plan.CommandsFingerprint
	if !experienceProgramChecksV1(plan, acceptance, evidence) {
		t.Fatal("matching exact check IDs rejected")
	}
	dup := plan
	dup.Commands = append(append([]contract.VerificationCommandSpec{}, plan.Commands...), plan.Commands[0])
	dup.CommandsFingerprint, _ = contract.FingerprintVerificationCommands(dup.Commands)
	dupEvidence := evidence
	dupEvidence.Source.CommandsFingerprint = dup.CommandsFingerprint
	if experienceProgramChecksV1(dup, acceptance, dupEvidence) {
		t.Fatal("duplicate actual checks accepted")
	}
	empty := plan
	empty.Commands = []contract.VerificationCommandSpec{{ID: ""}}
	empty.CommandsFingerprint, _ = contract.FingerprintVerificationCommands(empty.Commands)
	emptyEvidence := evidence
	emptyEvidence.Source.CommandsFingerprint = empty.CommandsFingerprint
	if experienceProgramChecksV1(empty, acceptance, emptyEvidence) {
		t.Fatal("empty check ID accepted")
	}
	other, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "criterion", Statement: "different synthetic requirement", Required: true, Checks: []string{"required-check"}}})
	if err != nil {
		t.Fatal(err)
	}
	foreign := plan
	foreign.Acceptance = &other
	if experienceProgramChecksV1(foreign, acceptance, evidence) {
		t.Fatal("different original plan contract accepted")
	}
	unknown := plan
	unknown.Acceptance = nil
	if experienceProgramChecksV1(unknown, acceptance, evidence) {
		t.Fatal("missing original plan contract accepted")
	}
}
