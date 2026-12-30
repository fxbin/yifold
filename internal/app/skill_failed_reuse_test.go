package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func failedReuseShapeFixture() (TaskView, FailedManualSkillReuseQuery) {
	d := func(v string) string { return "sha256:" + strings.Repeat(v, 64) }
	q := FailedManualSkillReuseQuery{WorkspaceHash: d("a"), TaskID: TaskID(domain.NewID("task")), TaskRevision: 3, CriterionID: "check", Name: "fixture", PackageDigest: d("b")}
	b := task.WorkflowBinding{AuthorizedRevision: 1, Attached: true, DefinitionRevision: 1, MaxModelRequests: 5, ReviewedPlanDigest: d("c"), ConfigFingerprint: d("d"), DefinitionArtifact: contract.Ref{SHA256: d("e")}}
	b.WorkflowID = limitedReviewedWorkflowID(b)
	worker, program := domain.NewRunID(), domain.NewRunID()
	acceptance := d("f")
	r := &WorkflowVerificationReport{WorkerRunID: worker, ProgramRunID: program, Evaluation: contract.AcceptanceEvaluation{Verdict: contract.VerdictFailed, AcceptanceDigest: acceptance}}
	step := func(id, kind string, state workflow.StepState, run domain.RunID) WorkflowStepView {
		s := WorkflowStepView{ID: id, Kind: kind, State: string(state), RunID: run}
		if run != "" {
			s.Attempts = []workflow.Attempt{{Number: 1, RunID: run, State: state, Terminal: &workflow.RunAnchor{Sequence: 1, EventHash: strings.Repeat("1", 64)}}}
		}
		return s
	}
	w := &WorkflowStatusView{TaskID: string(q.TaskID), TaskState: string(task.Active), WorkspaceHash: q.WorkspaceHash, WorkflowID: b.WorkflowID, ConfigFingerprint: b.ConfigFingerprint, Authorization: workflow.TaskWorkflowAuthorization, ReviewedManualSkillSelectedV1: true, Finished: true, FinishState: workflow.RunStateFailed, ResumeIndex: workflowVerificationProgram, Verification: r, Steps: []WorkflowStepView{
		step(taskWorkerStepID, workflow.StepKindExecute, workflow.StepSucceeded, worker),
		step(taskProgramStepID, workflow.StepKindVerify, workflow.StepFailed, program),
		step(taskReviewStepID, workflow.StepKindReview, workflow.StepPending, ""),
		step("accept", workflow.StepKindAccept, workflow.StepPending, ""),
	}}
	v := TaskView{Task: task.Task{ID: q.TaskID, Revision: q.TaskRevision, WorkspaceHash: q.WorkspaceHash, State: task.Active, Definition: TaskDefinition{AcceptanceDigest: acceptance}, WorkflowBinding: &b}, Workflow: w}
	return v, q
}

func TestFailedManualSkillReuseShapeOnlyOriginalDirectFailure(t *testing.T) {
	v, q := failedReuseShapeFixture()
	if !q.Valid() || !failedManualSkillReuseOrdinary(v, q) {
		t.Fatal("original direct failure shape refused")
	}
	for name, mutate := range map[string]func(*TaskView, *FailedManualSkillReuseQuery){
		"accepted":            func(v *TaskView, q *FailedManualSkillReuseQuery) { v.State = task.Completed },
		"wrong revision":      func(v *TaskView, q *FailedManualSkillReuseQuery) { q.TaskRevision++ },
		"later active row":    func(v *TaskView, q *FailedManualSkillReuseQuery) { q.TaskRevision++; v.Revision++ },
		"ordinary unselected": func(v *TaskView, q *FailedManualSkillReuseQuery) { v.Workflow.ReviewedManualSkillSelectedV1 = false },
		"both creation flags": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.ReviewedManualReferenceSkillSelectedV1 = true
		},
		"reference selected": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.ReviewedManualSkillSelectedV1 = false
			v.Workflow.ReviewedManualReferenceSkillSelectedV1 = true
		},
		"unattached":       func(v *TaskView, q *FailedManualSkillReuseQuery) { v.WorkflowBinding.Attached = false },
		"workflow unknown": func(v *TaskView, q *FailedManualSkillReuseQuery) { v.Workflow.Finished = false },
		"waiting pending": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.PendingApproval = &WorkflowApprovalView{}
		},
		"pending reconcile": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.PendingReconcile = &WorkflowReconcileView{}
		},
		"retry": func(v *TaskView, q *FailedManualSkillReuseQuery) { v.Workflow.LastRetry = &workflow.RetryPayload{} },
		"worker repeated": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.Steps[0].Attempts = append(v.Workflow.Steps[0].Attempts, workflow.Attempt{})
		},
		"program unconfirmed": func(v *TaskView, q *FailedManualSkillReuseQuery) { v.Workflow.Steps[1].Attempts[0].Terminal = nil },
		"review started": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.Steps[2].Attempts = []workflow.Attempt{{Number: 1}}
		},
		"review report": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.Verification.ReviewRunID = domain.NewRunID()
		},
		"accept attempted": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.Steps[3].Attempts = []workflow.Attempt{{Number: 1}}
		},
		"run duplicated": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.Verification.ProgramRunID = v.Workflow.Verification.WorkerRunID
			v.Workflow.Steps[1].RunID = v.Workflow.Verification.WorkerRunID
			v.Workflow.Steps[1].Attempts[0].RunID = v.Workflow.Verification.WorkerRunID
		},
		"verdict passed": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.Verification.Evaluation.Verdict = contract.VerdictPassed
		},
		"foreign acceptance": func(v *TaskView, q *FailedManualSkillReuseQuery) {
			v.Workflow.Verification.Evaluation.AcceptanceDigest = q.PackageDigest
		},
	} {
		t.Run(name, func(t *testing.T) {
			v, q := failedReuseShapeFixture()
			mutate(&v, &q)
			if failedManualSkillReuseOrdinary(v, q) {
				t.Fatal("nonmatching negative scope accepted")
			}
		})
	}
}

// Pure approval/history condition fixtures, not a substitute for the real B93
// two-Run E2E. Verify old fixed Program actor omission without claiming human identity.
func failedReuseProgramFixture(t *testing.T) ([]domain.Event, domain.Event) {
	t.Helper()
	run, op, turn := domain.NewRunID(), domain.OperationID(domain.NewID("op")), domain.TurnID(domain.NewID("turn"))
	hash, fp := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	var events []domain.Event
	add := func(typ domain.EventType, p any, operation bool) {
		b, e := json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		i := uint64(len(events) + 1)
		ev := domain.Event{RunID: run, WorkspaceHash: hash, Seq: i, Type: typ, EventHash: fmt.Sprintf("%064x", i), Payload: b, TurnID: &turn}
		if operation {
			ev.OperationID = &op
		}
		events = append(events, ev)
	}
	add(domain.EventRunCreated, map[string]string{}, false)
	add(domain.EventVerificationStarted, map[string]string{}, false)
	add(domain.EventVerificationCommandProposed, map[string]int{"command_index": 0}, true)
	add(domain.EventPolicyDecided, map[string]string{"effect": "ask", "rule": "verification_process_execution", "fingerprint": fp}, true)
	add(domain.EventApprovalRequested, map[string]string{"fingerprint": fp}, true)
	add(domain.EventApprovalGranted, map[string]string{"fingerprint": fp}, true)
	add(domain.EventPolicyDecided, map[string]string{"effect": "allow", "rule": "approved_once", "fingerprint": fp}, true)
	add(domain.EventOperationStarted, map[string]any{"tool_name": "exec_command", "side_effect_class": "process", "mutation_barrier": false}, true)
	add(domain.EventOperationFailed, map[string]string{}, true)
	terminal := events[len(events)-1]
	add(domain.EventVerificationFinished, map[string]bool{"ok": false}, false)
	add(domain.EventRunCompleted, map[string]string{}, false)
	return events, terminal
}

func TestFailedManualSkillProgramDirectApprovalWitness(t *testing.T) {
	events, terminal := failedReuseProgramFixture(t)
	if !failedManualSkillReuseHistory(events, true) || !failedManualSkillProgramApproval(events, terminal) {
		t.Fatal("actual fixed legacy approval shape rejected")
	}
	for name, mutate := range map[string]func([]domain.Event) []domain.Event{
		"missing ask":    func(v []domain.Event) []domain.Event { return append(v[:4], v[5:]...) },
		"missing policy": func(v []domain.Event) []domain.Event { return append(v[:6], v[7:]...) },
		"mismatched grant": func(v []domain.Event) []domain.Event {
			v[5].Payload = json.RawMessage("{\"fingerprint\":\"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"}")
			return v
		},
		"wrong policy": func(v []domain.Event) []domain.Event {
			v[6].Payload = json.RawMessage("{\"effect\":\"allow\",\"rule\":\"ordinary\",\"fingerprint\":\"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\"}")
			return v
		},
		"wrong actor": func(v []domain.Event) []domain.Event {
			v[5].Payload = json.RawMessage("{\"actor\":\"model\",\"fingerprint\":\"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\"}")
			return v
		},
		"foreign turn":       func(v []domain.Event) []domain.Event { x := domain.TurnID("other"); v[5].TurnID = &x; return v },
		"bounded grant":      func(v []domain.Event) []domain.Event { v[5].Type = domain.EventApprovalGrantedBoundedV1; return v },
		"duplicate approval": func(v []domain.Event) []domain.Event { return append(v[:6], append([]domain.Event{v[5]}, v[6:]...)...) },
	} {
		t.Run(name, func(t *testing.T) {
			events, terminal := failedReuseProgramFixture(t)
			if failedManualSkillProgramApproval(mutate(events), terminal) {
				t.Fatal("unconfirmed approval accepted")
			}
		})
	}
	for name, mutate := range map[string]func([]domain.Event) []domain.Event{
		"retry operation":         func(v []domain.Event) []domain.Event { return append(v[:8], append([]domain.Event{v[7]}, v[8:]...)...) },
		"model request":           func(v []domain.Event) []domain.Event { v[2].Type = domain.EventModelRequestStarted; return v },
		"generic tool":            func(v []domain.Event) []domain.Event { v[2].Type = domain.EventToolCallProposed; return v },
		"reconciled":              func(v []domain.Event) []domain.Event { v[8].Type = domain.EventOperationReconciled; return v },
		"cancelled":               func(v []domain.Event) []domain.Event { v[8].Type = domain.EventOperationCancelled; return v },
		"no known failed command": func(v []domain.Event) []domain.Event { v[8].Type = domain.EventOperationSucceeded; return v },
		"unknown run":             func(v []domain.Event) []domain.Event { return v[:len(v)-1] },
		"wrapper opaque": func(v []domain.Event) []domain.Event {
			v[7].Payload = json.RawMessage("{\"tool_name\":\"exec_command\",\"side_effect_class\":\"process\",\"mutation_barrier\":true}")
			return v
		},
	} {
		t.Run(name, func(t *testing.T) {
			events, _ := failedReuseProgramFixture(t)
			if failedManualSkillReuseHistory(mutate(events), true) {
				t.Fatal("unsafe Program history accepted")
			}
		})
	}
}
