// [INPUT]: 合成普通已审 Task/Workflow 选择投影与权威创建标记形状。
// [OUTPUT]: 精确标记锚、匹配投影和旧普通回执的独立负例。
// [POS]: 不伪造持久事件；实际本机 Git/Run/Native 证据由隔离实体链核验。
package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func manualDeliverySelectionFixture(t *testing.T, selected bool) (TaskScope, TaskDeliverySelection, TaskView, *workflow.Snapshot, TaskDeliveryCheck) {
	t.Helper()
	sha := func(s string) string { return "sha256:" + strings.Repeat(s, 64) }
	scope := TaskScope{Config: withTestProvider(config.Defaults())}
	taskID := TaskID(domain.NewID("task"))
	binding := &task.WorkflowBinding{DefinitionID: string(taskPlanDefinitionID(taskID)), DefinitionRevision: 1,
		DefinitionArtifact: contract.Ref{SHA256: sha("a"), Bytes: 1}, ConfigFingerprint: scope.Config.Fingerprint(),
		ReviewedPlanDigest: sha("b"), AuthorizedRevision: 1, Attached: true, MaxModelRequests: 5}
	binding.WorkflowID = limitedReviewedWorkflowID(*binding)
	hash := sha("c")
	q := TaskDeliverySelection{WorkspaceHash: hash, TaskID: taskID, TaskRevision: 3, WorkflowID: binding.WorkflowID, Sequence: 7, Head: strings.Repeat("a", 40)}
	def := taskWorkflowDefinitionRef(*binding)
	program, review := contract.Ref{SHA256: sha("d"), Bytes: 1}, contract.Ref{SHA256: sha("e"), Bytes: 1}
	report := &WorkflowVerificationReport{WorkerRunID: domain.RunID(domain.NewID("run")), ProgramRunID: domain.RunID(domain.NewID("run")), ReviewRunID: domain.RunID(domain.NewID("run")),
		Scope:      contract.VerificationScope{Objects: []contract.VerificationObject{{ID: "program", Version: sha("f")}, {ID: "review", Version: sha("f")}}},
		Coverage:   contract.CoverageManifest{Entries: []contract.CoverageEntry{{ObjectID: "program", Status: contract.CoverageCompleted, EvidenceRef: &program, SubjectVersion: sha("f")}, {ObjectID: "review", Status: contract.CoverageCompleted, EvidenceRef: &review, SubjectVersion: sha("f")}}},
		Evaluation: contract.AcceptanceEvaluation{Verdict: contract.VerdictPassed, AcceptanceDigest: sha("7")}}
	snapshot := &workflow.Snapshot{WorkflowID: workflow.ID(q.WorkflowID), TaskID: string(taskID), WorkspaceHash: hash, ConfigFingerprint: binding.ConfigFingerprint,
		Definition: &def, LastSeq: q.Sequence, SessionID: domain.NewID("session"), ResumeIndex: 3, AuthorizationSource: workflow.TaskWorkflowAuthorization}
	if selected {
		intent := manualSkillRuntimeFixtureIntent()
		snapshot.ManualSkillStartIntent = &intent
	}
	w := workflowViewFromSnapshot(snapshot)
	w.Sequence, w.TaskState, w.Phase, w.Verification = q.Sequence, string(task.Active), "waiting_human", report
	w.Steps = []WorkflowStepView{{ID: "worker", Kind: workflow.StepKindExecute, State: "succeeded", RunID: report.WorkerRunID}, {ID: "program", Kind: workflow.StepKindVerify, State: "succeeded", RunID: report.ProgramRunID}, {ID: "review", Kind: workflow.StepKindReview, State: "succeeded", RunID: report.ReviewRunID}, {ID: "accept", Kind: workflow.StepKindAccept, State: "pending"}}
	v := TaskView{Task: task.Task{ID: taskID, WorkspaceHash: hash, State: task.Active, Revision: q.TaskRevision, WorkflowBinding: binding, Definition: task.Definition{AcceptanceDigest: report.Evaluation.AcceptanceDigest}}, Workflow: &w}
	digest, err := workflowVerificationDigest(report)
	if err != nil {
		t.Fatal(err)
	}
	got := TaskDeliveryCheck{TaskID: taskID, TaskRevision: q.TaskRevision, WorkflowID: q.WorkflowID, Sequence: q.Sequence, Phase: w.Phase, WorkspaceHash: hash,
		ConfigFingerprint: binding.ConfigFingerprint, DefinitionSHA256: binding.DefinitionArtifact.SHA256, ReviewedPlanDigest: binding.ReviewedPlanDigest,
		WorkerRunID: report.WorkerRunID, ProgramRunID: report.ProgramRunID, ReviewRunID: report.ReviewRunID, ProgramEvidenceSHA256: program.SHA256,
		ReviewEvidenceSHA256: review.SHA256, VerificationDigest: digest}
	got.Head, got.Tree, got.Parent, got.Observation, got.Files, got.Bytes = q.Head, strings.Repeat("b", 40), strings.Repeat("c", 40), sha("f"), 1, 1
	if selected {
		got.Projection = reviewedManualDeliveryProjectionV1
	}
	return scope, q, v, snapshot, got
}

func TestNativeManualDeliveryProjectionExactExpected(t *testing.T) {
	for _, selected := range []bool{false, true} {
		scope, q, v, snapshot, got := manualDeliverySelectionFixture(t, selected)
		if !MatchesTaskDeliverySelection(q, v, scope.Config.Fingerprint()) {
			t.Fatal("ordinary preflight fixture invalid")
		}
		expected, err := nativeTaskDeliveryExpectedSelection(q, v, scope, q.WorkspaceHash, snapshot)
		if err != nil || (expected.intent != nil) != selected || !sameManualSkillStartIntent(expected.intent, snapshot.ManualSkillStartIntent) ||
			!matchesTaskDeliverySelectionResult(q, v, got, expected) {
			t.Fatalf("valid expected receipt rejected selected=%v: %v", selected, err)
		}
		if selected && expected.intent == snapshot.ManualSkillStartIntent {
			t.Fatal("expected marker not independent frozen copy")
		}
		viewJSON, err := json.Marshal(v.Workflow)
		if err != nil || bytes.Contains(viewJSON, []byte("manual_skill_start_intent_v1")) ||
			bytes.Contains(viewJSON, []byte("fixture-manual")) || bytes.Contains(viewJSON, []byte("package_digest")) ||
			bytes.Contains(viewJSON, []byte(`"reviewed_manual_skill_selected_v1":true`)) != selected {
			t.Fatal("workflow display marker leaked material or was not omitted on old workflow", err)
		}
		bad := []TaskDeliveryCheck{got, got, got, got, got, got}
		bad[0].Projection = "projected_git_delivery_v1"
		if selected {
			bad[1].Projection = ""
		} else {
			bad[1].Projection = reviewedManualDeliveryProjectionV1
		}
		bad[2].Omitted = 1
		bad[3].IssueSourceDigest = got.VerificationDigest
		bad[4].Sequence++
		bad[5].ReviewEvidenceSHA256 = got.ProgramEvidenceSHA256
		for i, changed := range bad {
			if matchesTaskDeliverySelectionResult(q, v, changed, expected) {
				t.Fatalf("unexpected receipt %d accepted, selected=%v", i, selected)
			}
		}
	}
}

func TestNativeManualDeliveryMarkerDriftRejected(t *testing.T) {
	for _, name := range []string{"missing", "fake_display", "stale_seq", "foreign_session", "foreign_definition", "foreign_config", "goal", "host", "unbounded", "goal_binding", "recurring", "wrong_revision", "wrong_phase"} {
		t.Run(name, func(t *testing.T) {
			scope, q, v, snap, _ := manualDeliverySelectionFixture(t, true)
			switch name {
			case "missing":
				snap.ManualSkillStartIntent = nil
			case "fake_display":
				v.Workflow.ReviewedManualSkillSelectedV1 = false
			case "stale_seq":
				snap.LastSeq++
			case "foreign_session":
				snap.SessionID += "a"
			case "foreign_definition":
				d := *snap.Definition
				d.Revision++
				snap.Definition = &d
			case "foreign_config":
				snap.ConfigFingerprint = q.WorkspaceHash
			case "goal":
				snap.GoalWorkerMemoryIntent = &workflow.GoalWorkerMemoryIntentV1{}
			case "host":
				snap.HostLaunch = &workflow.HostLaunchRecordV1{}
			case "unbounded":
				v.WorkflowBinding.MaxModelRequests = 0
			case "goal_binding":
				v.WorkflowBinding.GoalSequenceDigest = q.WorkspaceHash
			case "recurring":
				v.WorkflowBinding.RecurringSlotIndex = 1
			case "wrong_revision":
				snap.ManualSkillStartIntent.PreparedRevision++
			case "wrong_phase":
				v.Workflow.Phase = "completed"
			}
			if expected, err := nativeTaskDeliveryExpectedSelection(q, v, scope, q.WorkspaceHash, snap); err == nil || expected.intent != nil {
				t.Fatalf("unexpected snapshot accepted: %v", err)
			}
		})
	}
}
