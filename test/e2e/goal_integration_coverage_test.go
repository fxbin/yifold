//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// TestGoalIntegratedFourthCriterionActual completes the final *real* criterion,
// not the parent Task. Parent aggregate completion has no singular parent Run.
func TestGoalIntegratedFourthCriterionActual(t *testing.T) {
	completeIntegratedFourGoalStages(t)
}
func completeIntegratedFourGoalStages(t *testing.T, beforeD ...func(*threeGoalSequenceFixture, app.TaskID, string, string)) (*threeGoalSequenceFixture, app.TaskID, string, string) {
	t.Helper()
	q, raw, file := completeRepairedThreeGoalStages(t, true)
	return completeIntegratedFourthGoalStage(t, q, raw, file, 0, beforeD...)
}

func completeIntegratedFourthGoalStage(t *testing.T, q *threeGoalSequenceFixture, raw []byte, file string, originalClaims int, beforeD ...func(*threeGoalSequenceFixture, app.TaskID, string, string)) (*threeGoalSequenceFixture, app.TaskID, string, string) {
	t.Helper()
	g, f, svc := q.g, q.g.f, app.Service{}
	previous := twoRoundJSON[app.GoalHandoff](t, raw)
	originalParent := f.get(t, g.goal.ID)
	accepted := []app.TaskView{f.get(t, g.a.ID), f.get(t, g.b.ID), f.get(t, q.c.ID)}
	before := g.journals(t, 9)
	g.initialSourceRuns = before
	assertDCalls := func(dw, dr int) {
		t.Helper()
		want := twoRoundProviderCounts{DoubleWorker: 3, DoubleReview: 2, TripleWorker: 3, TripleReview: 2, QuadWorker: 3, QuadReview: 2, IntegrationWorker: dw, IntegrationReview: dr}
		if got := f.counts(); got != want {
			t.Fatal("physical requests", got, want)
		}
	}
	assertDCalls(0, 0)
	q.read(t, originalClaims)
	// Original existing draft reveals the one remaining required criterion, not
	// an authorization. The user chooses a distinct practical cross-package test.
	draft := twoRoundJSON[app.GoalBatchDraft](t, f.run(t, cli.ExitOK, "task", "draft-goal-next-batch", file, "--max-model-requests", "5"))
	if !draft.ReviewOnly || draft.AcceptedPrefix != 3 || draft.RemainingRequired != 1 || len(draft.Items) != 1 || draft.Items[0].Criterion.ID != "integration" ||
		draft.Items[0].ProposedMaxModelRequests != 5 || len(draft.Items[0].MissingChecks) != 0 || draft.LastAccepted.TaskID != q.c.ID || draft.LastAccepted.RunID != accepted[2].Completion.RunID || draft.LastAccepted.EventHash != accepted[2].Completion.EventHash {
		t.Fatal("actual final missing criterion draft mismatch", draft)
	}
	if !reflect.DeepEqual(before, g.journals(t, 9)) || !reflect.DeepEqual(originalParent, f.get(t, g.goal.ID)) {
		t.Fatal("read-only draft mutated tasks")
	}
	newD := twoRoundJSON[app.Task](t, f.run(t, cli.ExitOK, "task", "create", goalIntegrationTask, "--accept", draft.Items[0].Criterion.Statement, "--check", "all-test", "--criterion-id", "integration"))
	plan := twoRoundJSON[app.TaskPlan](t, f.run(t, cli.ExitOK, "task", "plan", string(newD.ID), "--expected-revision", "0", "--max-model-requests", "5"))
	saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, cli.ExitOK, "task", "save-plan", string(newD.ID), "--task-revision", "1", "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
	if newD.Revision != 1 || newD.State != task.Active || newD.WorkflowBinding != nil || saved.Revision != 1 || saved.MaxModelRequests != 5 || !reflect.DeepEqual(saved, plan.Definition) {
		t.Fatal("independent D plan not exact")
	}
	// Explicit extension only; already-covered parent criterion cannot be fabricated
	// as the missing integration row.
	if out := f.run(t, cli.ExitFailed, "task", "replan-goal-sequence", file, "--extend-accepted", "--item", "double:"+string(newD.ID)+":1:1"); len(out) != 0 {
		t.Fatal("already-covered criterion extended")
	}
	fullRaw := f.run(t, cli.ExitOK, "task", "replan-goal-sequence", file, "--extend-accepted", "--match-plan", string(newD.ID)+":1:1")
	full := twoRoundJSON[app.GoalHandoff](t, fullRaw)
	seq := full.Checkpoint.SequenceDigest
	if full.Checkpoint.GoalTaskID != g.goal.ID || full.Checkpoint.GoalRevision != g.goal.Revision || full.Checkpoint.AcceptedPrefix != 3 || full.Checkpoint.Total != 4 || full.Checkpoint.TaskID != newD.ID || full.Checkpoint.CriterionID != "integration" || seq == previous.Checkpoint.SequenceDigest ||
		len(full.Sequence.Candidates) != 4 || !reflect.DeepEqual(full.Sequence.Candidates[:3], previous.Sequence.Candidates) || full.Sequence.Candidates[3].Plan.Digest != plan.Digest {
		t.Fatal("wrong actual extension", full)
	}
	extended := filepath.Join(filepath.Dir(file), "independent-fourth-handoff.json")
	if e := os.WriteFile(extended, fullRaw, 0600); e != nil {
		t.Fatal(e)
	}
	checkCoverage := func(prefix, nAccepted int) {
		t.Helper()
		v, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, fullRaw)
		if e != nil || v.Progress.Preview.AcceptedPrefix != prefix || v.Coverage.UncoveredRequiredCriteria != 0 || len(v.Coverage.Criteria) != 4 || !reflect.DeepEqual(originalParent, f.get(t, g.goal.ID)) {
			t.Fatal("listed coverage vs actual acceptance mismatch", v, e)
		}
		for _, c := range v.Coverage.Criteria {
			want := 1
			if c.CriterionID == "integration" {
				want = nAccepted
			}
			if c.Listed != 1 || c.Uncovered || !c.Required || c.Accepted != want {
				t.Fatal("wrong explicit actual criterion count", c)
			}
		}
	}
	checkCoverage(3, 0)
	for _, fn := range beforeD {
		fn(q, newD.ID, file, extended)
	}
	assertDCalls(0, 0)
	q.read(t, originalClaims)
	g.unchangedSource(t, 9)
	// Even all criteria being listed doesn't allow child Run to impersonate parent.
	if out := f.run(t, cli.ExitFailed, "task", "complete", string(g.goal.ID), "--revision", goalMemoryNum(g.goal.Revision), "--run", string(accepted[2].Completion.RunID)); len(out) != 0 {
		t.Fatal("invalid parent completion returned record")
	}
	ad := twoRoundJSON[app.GoalNextAdmission](t, f.run(t, cli.ExitOK, "task", "review-goal-next", extended))
	if ad.Preview.SequenceDigest != seq || ad.Preview.TaskID != newD.ID || ad.Admission.Anchor.Digest != plan.Digest || ad.Admission.MaxModelRequests != 5 {
		t.Fatal("explicit D admission wrong", ad)
	}
	binding := twoRoundJSON[task.WorkflowBinding](t, f.run(t, cli.ExitOK, "task", "prepare-goal-next", extended, "--task-id", string(newD.ID), "--sequence-digest", seq, "--plan-digest", plan.Digest, "--config-fingerprint", ad.Admission.ConfigFingerprint))
	prepared := twoRoundJSON[app.PreparedGoalTaskLocation](t, f.run(t, cli.ExitOK, "task", "resume-goal-handoff", extended, "--locate-prepared"))
	if binding.Attached || prepared.TaskID != newD.ID || prepared.WorkflowID != binding.WorkflowID || prepared.AttachedBeforeDispatch || prepared.SequenceDigest != seq {
		t.Fatal("explicit D preparation/locator wrong")
	}
	assertDCalls(0, 0)
	g.unchangedSource(t, 9)
	pending := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitApproval, "task", "start-goal-next", string(newD.ID), "--goal-handoff", extended, "--sequence-digest", seq, "--revision", goalMemoryNum(prepared.TaskRevision), "--workflow-id", prepared.WorkflowID, "--definition-revision", goalMemoryNum(prepared.Plan.DefinitionRevision)))
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.WorkflowBinding.GoalSequenceDigest != seq || pending.WorkflowBinding.ReviewedPlanDigest != plan.Digest {
		t.Fatal("original explicit D Ask absent", pending)
	}
	assertDCalls(2, 0)
	g.acceptWithTargets(t, newD.ID, fullRaw, extended, "integration", 3, threeFixedTargets, func() {
		checkCoverage(3, 0)
		assertDCalls(3, 2)
		d := f.get(t, newD.ID)
		if d.Workflow.Verification.WorkerRunID != pending.Workflow.PendingApproval.RunID {
			t.Fatal("D original Worker changed")
		}
		// Ensure the real fixed ./... program actually ran the new root test package,
		// not only the old three package tests or a model self-reported result.
		inspection, e := svc.Inspect(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config, d.Workflow.Verification.ProgramRunID, true)
		if e != nil {
			t.Fatal(e)
		}
		var all *domain.OperationID
		checked := 0
		for _, ev := range inspection.Events {
			if ev.Type == domain.EventVerificationCommandProposed {
				var x struct {
					CommandIndex int `json:"command_index"`
				}
				if json.Unmarshal(ev.Payload, &x) != nil {
					t.Fatal("invalid program proposal")
				}
				if x.CommandIndex == 3 {
					all = ev.OperationID
				}
			}
			if ev.Type == domain.EventOperationSucceeded && ev.OperationID != nil && all != nil && *ev.OperationID == *all {
				var result struct {
					ToolName string              `json:"tool_name"`
					Result   contract.ToolResult `json:"result"`
				}
				var command struct {
					ExitCode     int    `json:"exit_code"`
					Stdout       string `json:"stdout"`
					OutputCapped bool   `json:"output_capped"`
				}
				if json.Unmarshal(ev.Payload, &result) != nil || result.ToolName != "exec_command" || !result.Result.OK || result.Result.Truncated || json.Unmarshal(result.Result.Data, &command) != nil || command.ExitCode != 0 || command.OutputCapped {
					t.Fatal("real integration Program result missing", result)
				}
				packages := map[string]bool{}
				for _, line := range strings.Split(command.Stdout, "\n") {
					fields := strings.Fields(line)
					if len(fields) >= 2 && fields[0] == "ok" {
						packages[fields[1]] = true
					}
				}
				for _, p := range []string{"example.test/two-round", "example.test/two-round/double", "example.test/two-round/triple", "example.test/two-round/quad"} {
					if !packages[p] {
						t.Fatal("go test ./... did not run exact root/child package", p, command.Stdout)
					}
				}
				checked++
			}
		}
		if checked != 1 {
			t.Fatal("actual root integration test result was not unique", checked)
		}
		q.read(t, originalClaims)
	})
	checkCoverage(4, 1)
	assertDCalls(3, 2)
	g.unchangedSource(t, 12)
	q.read(t, originalClaims)
	for _, v := range accepted {
		if !reflect.DeepEqual(v, f.get(t, v.ID)) {
			t.Fatal("prior child acceptance mutated", v.ID)
		}
	}
	d := f.get(t, newD.ID)
	evidence, _, e := svc.ReadAcceptedTaskCriterion(t.Context(), g.scope, d.ID, d.Revision, "integration")
	if e != nil || d.State != task.Completed || evidence.ReviewRunID != string(d.Completion.RunID) || evidence.ReviewSequence != d.Completion.Sequence || evidence.ReviewEventHash != d.Completion.EventHash || !contract.ValidEvidenceDigest(evidence.EvidenceSHA256) {
		t.Fatal("actual independent D acceptance missing", evidence, e)
	}
	actual, e := os.ReadFile(filepath.Join(f.workspace, "integration_test.go"))
	if e != nil || string(actual) != goalIntegrationSource || f.git(t, "diff", "HEAD^", "HEAD", "--name-only") != "integration_test.go" || f.git(t, "status", "--porcelain") != "" {
		t.Fatal("actual D Git candidate wrong", e)
	}
	// No singular parent evidence created. Even after actual 4/4 verified accepted
	// children, generic parent completion cannot use D's unrelated ReviewRun.
	if out := f.run(t, cli.ExitFailed, "task", "complete", string(g.goal.ID), "--revision", goalMemoryNum(g.goal.Revision), "--run", string(d.Completion.RunID)); len(out) != 0 {
		t.Fatal("generic parent completion unexpectedly returned record")
	}
	if !reflect.DeepEqual(originalParent, f.get(t, g.goal.ID)) {
		t.Fatal("parent state incorrectly marked complete")
	}
	coverage := twoRoundJSON[app.GoalCriteriaView](t, f.run(t, cli.ExitOK, "task", "resume-goal-handoff", extended, "--criteria", "--require-covered"))
	if coverage.UncoveredRequiredCriteria != 0 || len(coverage.Criteria) != 4 {
		t.Fatal("actual all required coverage not visible", coverage)
	}
	noGaps := twoRoundJSON[app.GoalBatchDraft](t, f.run(t, cli.ExitOK, "task", "draft-goal-next-batch", extended, "--max-model-requests", "5"))
	if noGaps.Status != "no_required_gaps" || noGaps.AcceptedPrefix != 4 || noGaps.RemainingRequired != 0 || len(noGaps.Items) != 0 {
		t.Fatal("fully covered Goal drafted another task", noGaps)
	}
	q.read(t, originalClaims)
	assertDCalls(3, 2)
	g.unchangedSource(t, 12)
	t.Log("Actual fourth integration Task independently delivered a real cross-package composition test, all four actual Go packages ran; physical20 synthetic,16 fixed Go,20 explicit tool approvals+4 dual human gates, all 4 child criteria actually accepted; original expired grant unchanged, parent generic child-Run completion correctly rejected and parent remains active")
	return q, newD.ID, file, extended
}
