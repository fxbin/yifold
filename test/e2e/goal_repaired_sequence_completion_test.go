//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
)

type repairedGoalManualArgv struct {
	ReviewOnly       bool     `json:"review_only"`
	WorkingDirectory string   `json:"working_directory"`
	Argv             []string `json:"argv"`
}

// Actual end-to-end adoption of a plan repair. Original grant expires without
// any reservation; operators separately review, prepare, start, approve tools,
// approve each Workflow, and accept each Task under the new handoff.
func TestGoalRepairedSequenceActualIndependentCompletion(t *testing.T) {
	completeRepairedThreeGoalStages(t, false)
}
func completeRepairedThreeGoalStages(t *testing.T, includeIntegration bool) (*threeGoalSequenceFixture, []byte, string) {
	t.Helper()
	q := newThreeGoalSequenceFixture(t, includeIntegration)
	q.reviewAndGrant(t, true)
	g, f, svc := q.g, q.g.f, app.Service{}
	q.acceptA(t)
	originalA := f.get(t, g.a.ID)
	originalB, originalC := f.get(t, g.b.ID), f.get(t, q.c.ID)
	originalHead := f.git(t, "rev-parse", "HEAD")
	// Same actual task and contract; definition revision 2, original cap5 retained
	// because this real fixture needs all five physical model requests per task.
	bPlan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(g.b.ID), "--expected-revision", "1", "--max-model-requests", "5"))
	saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", string(g.b.ID), "--task-revision", "1", "--expected-revision", "1", "--plan-digest", bPlan.Digest, "--max-model-requests", "5"))
	if !reflect.DeepEqual(saved, bPlan.Definition) || saved.Revision != 2 || bPlan.Digest == g.bPlan.Digest || !reflect.DeepEqual(originalB, f.get(t, g.b.ID)) {
		t.Fatal("fixture did not produce only current B saved-anchor drift")
	}
	if delay := time.Until(q.decision.ExpiresAt.Add(100 * time.Millisecond)); delay > 0 {
		time.Sleep(delay)
	}
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("expired original grant produced an Ask")
	}
	proposed := twoRoundJSON[app.GoalSequencePlanRepairReviewV1](t, f.run(t, cli.ExitOK, q.args("review-goal-sequence-plan-repair", false)...))
	if !proposed.ReviewOnly || !proposed.OriginalGrantExpiredAtReview || proposed.OriginalGrantDigest != q.grant.GrantDigest || !proposed.OriginalExpiresAt.Equal(q.decision.ExpiresAt) || proposed.OriginalTotalMaxModelRequests != 15 || proposed.ProposedTotalMaxModelRequests != 15 ||
		len(proposed.Changes) != 1 || proposed.Changes[0].Ordinal != 2 || proposed.Changes[0].CurrentPlan.Digest != bPlan.Digest || proposed.Handoff.Checkpoint.AcceptedPrefix != 1 || proposed.Handoff.Checkpoint.TaskID != g.b.ID {
		t.Fatal("actual historical proposal mismatch", proposed)
	}
	if !reflect.DeepEqual(originalC, f.get(t, q.c.ID)) || !reflect.DeepEqual(originalB, f.get(t, g.b.ID)) || f.git(t, "rev-parse", "HEAD") != originalHead {
		t.Fatal("read-only proposal changed state")
	}
	g.unchangedSource(t, 3)
	q.read(t, 0)
	q.assertCalls(t, 3, 2, 0, 0, 0, 0)
	h := proposed.Handoff
	seq := h.Checkpoint.SequenceDigest
	if seq == q.review.Original.Checkpoint.SequenceDigest || !reflect.DeepEqual(h.Sequence.Candidates[0], q.review.Original.Sequence.Candidates[0]) ||
		!reflect.DeepEqual(h.Sequence.Candidates[2], q.review.Original.Sequence.Candidates[2]) {
		t.Fatal("proposal substituted original preserved rows")
	}
	raw, e := json.Marshal(h)
	if e != nil {
		t.Fatal(e)
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dir, "user-reviewed-repaired-handoff.json")
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	verifyArgv := func(action string, id app.TaskID, revision uint64, expected []string, kind string) {
		t.Helper()
		got := twoRoundJSON[repairedGoalManualArgv](t, f.run(t, cli.ExitOK, "task", "resume-goal-handoff", file, "--"+kind+"-arguments"))
		want := []string{"yifold", "task", action, "--goal-handoff", file, "--sequence-digest", seq, "--revision", goalMemoryNum(revision)}
		want = append(want, expected...)
		want = append(want, "--workspace", f.workspace, "--state-dir", f.state, "--config", f.config, "--", string(id))
		if !got.ReviewOnly || got.WorkingDirectory == "" || !reflect.DeepEqual(got.Argv, want) {
			t.Fatal("read-only argument locator changed exact scope/current identity", got, want)
		}
	}
	// Review/prepare and start are separate user decisions. No grant digest passed
	// to generic start; no old claim reused. Explicit new sequence only.
	start := func(id app.TaskID, plan app.TaskPlan, prefix int) app.TaskView {
		t.Helper()
		ad := twoRoundJSON[app.GoalNextAdmission](t, f.run(t, cli.ExitOK, "task", "review-goal-next", file))
		if ad.Preview.AcceptedPrefix != prefix || ad.Preview.TaskID != id || ad.Preview.SequenceDigest != seq || ad.Admission.Anchor.Digest != plan.Digest || ad.Admission.MaxModelRequests != 5 || ad.Admission.Anchor.DefinitionRevision != plan.Definition.Revision {
			t.Fatal("existing independent current admission mismatch", ad)
		}
		before := g.journals(t, 3*prefix)
		prepare := twoRoundJSON[task.WorkflowBinding](t, f.run(t, cli.ExitOK, "task", "prepare-goal-next", file, "--task-id", string(id), "--sequence-digest", seq, "--plan-digest", plan.Digest, "--config-fingerprint", ad.Admission.ConfigFingerprint))
		cur := f.get(t, id)
		if cur.Workflow != nil || cur.WorkflowBinding == nil || prepare.Attached || !reflect.DeepEqual(*cur.WorkflowBinding, prepare) || !reflect.DeepEqual(before, g.journals(t, 3*prefix)) {
			t.Fatal("prepare dispatched or returned mismatched binding")
		}
		loc := twoRoundJSON[app.PreparedGoalTaskLocation](t, f.run(t, cli.ExitOK, "task", "resume-goal-handoff", file, "--locate-prepared"))
		if loc.TaskID != id || loc.SequenceDigest != seq || loc.TaskRevision != cur.Revision || loc.WorkflowID != prepare.WorkflowID || loc.Plan != ad.Admission.Anchor || loc.AttachedBeforeDispatch || !loc.ReviewOnly {
			t.Fatal("exact prepared locator wrong", loc)
		}
		verifyArgv("start-goal-next", id, cur.Revision, []string{"--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision)}, "start")
		if !reflect.DeepEqual(before, g.journals(t, 3*prefix)) {
			t.Fatal("argument locator dispatched")
		}
		// Explicit wrong *old* sequence is rejected, without any model request.
		// Existing error contract may return the available durable TaskView; it
		// must be exactly the unchanged unattached prepared row, never an Ask.
		rejected := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitFailed, "task", "start-goal-next", string(id), "--goal-handoff", file, "--sequence-digest", q.review.Original.Checkpoint.SequenceDigest, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision)))
		if !reflect.DeepEqual(rejected, cur) || rejected.Workflow != nil || rejected.WorkflowBinding == nil || rejected.WorkflowBinding.Attached {
			t.Fatal("old-sequence rejection returned other than exact unchanged prepared row", rejected)
		}
		if prefix == 1 {
			q.assertCalls(t, 3, 2, 0, 0, 0, 0)
		} else {
			q.assertCalls(t, 3, 2, 3, 2, 0, 0)
		}
		t.Logf("wrong old sequence rejected: exact original unattached prepared row, zero model or new Run, item %d", prefix+1)
		if !reflect.DeepEqual(cur, f.get(t, id)) || !reflect.DeepEqual(before, g.journals(t, 3*prefix)) {
			t.Fatal("wrong old sequence mutated new binding")
		}
		// Explicit invocation with exact new handoff/identity is the ONLY start.
		pending := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitApproval, "task", "start-goal-next", string(id), "--goal-handoff", file, "--sequence-digest", seq, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision)))
		if !reflect.DeepEqual(pending, f.get(t, id)) || pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.WorkflowBinding == nil || pending.WorkflowBinding.GoalSequenceDigest != seq || !pending.WorkflowBinding.Attached || pending.WorkflowBinding.WorkflowID != loc.WorkflowID || pending.WorkflowBinding.ReviewedPlanDigest != plan.Digest || pending.Workflow.PendingApproval.RunID == "" {
			t.Fatal("exact initial Ask new sequence lost", pending)
		}
		q.read(t, 0)
		return pending
	}
	// C cannot be reviewed/prepared out of turn from the same repaired sequence.
	if out := f.run(t, cli.ExitFailed, "task", "prepare-goal-next", file, "--task-id", string(q.c.ID), "--sequence-digest", seq, "--plan-digest", q.cPlan.Digest, "--config-fingerprint", g.scope.Config.Fingerprint()); len(out) != 0 {
		t.Fatal("C premature prepare")
	}
	b := start(g.b.ID, bPlan, 1)
	if !reflect.DeepEqual(originalC, f.get(t, q.c.ID)) {
		t.Fatal("C started early")
	}
	q.assertCalls(t, 3, 2, 2, 0, 0, 0)
	g.acceptWithTargets(t, g.b.ID, raw, file, "triple", 1, threeFixedTargets, func() {
		cur := f.get(t, g.b.ID)
		if !reflect.DeepEqual(originalC, f.get(t, q.c.ID)) || cur.Workflow.Verification.WorkerRunID != b.Workflow.PendingApproval.RunID {
			t.Fatal("B original Run lost or C dispatched after only workflow gate")
		}
		q.assertCalls(t, 3, 2, 3, 2, 0, 0)
		verifyArgv("complete", cur.ID, cur.Revision, []string{"--run", string(cur.Workflow.Verification.ReviewRunID)}, "complete")
		q.read(t, 0)
	})
	acceptedB := f.get(t, g.b.ID)
	g.unchangedSource(t, 6)
	g.initialSourceRuns = g.journals(t, 6)
	if !reflect.DeepEqual(originalC, f.get(t, q.c.ID)) {
		t.Fatal("B Task acceptance automatically prepared C")
	}
	q.assertCalls(t, 3, 2, 3, 2, 0, 0)
	c := start(q.c.ID, q.cPlan, 2)
	q.assertCalls(t, 3, 2, 3, 2, 2, 0)
	g.acceptWithTargets(t, q.c.ID, raw, file, "quad", 2, threeFixedTargets, func() {
		cur := f.get(t, q.c.ID)
		if cur.Workflow.Verification.WorkerRunID != c.Workflow.PendingApproval.RunID {
			t.Fatal("C original first Run lost")
		}
		verifyArgv("complete", cur.ID, cur.Revision, []string{"--run", string(cur.Workflow.Verification.ReviewRunID)}, "complete")
		q.read(t, 0)
	})
	q.assertCalls(t, 3, 2, 3, 2, 3, 2)
	g.unchangedSource(t, 9)
	q.read(t, 0)
	if !reflect.DeepEqual(originalA, f.get(t, g.a.ID)) || !reflect.DeepEqual(acceptedB, f.get(t, g.b.ID)) {
		t.Fatal("prior independent acceptance changed")
	}
	for _, row := range []struct {
		id                  app.TaskID
		criterion, sequence string
	}{{g.a.ID, "double", q.review.Original.Checkpoint.SequenceDigest}, {g.b.ID, "triple", seq}, {q.c.ID, "quad", seq}} {
		v := f.get(t, row.id)
		evidence, _, e := svc.ReadAcceptedTaskCriterion(t.Context(), g.scope, v.ID, v.Revision, row.criterion)
		if e != nil || v.State != task.Completed || v.WorkflowBinding.GoalSequenceDigest != row.sequence || v.Completion == nil || evidence.ReviewRunID != string(v.Completion.RunID) || evidence.ReviewSequence != v.Completion.Sequence || evidence.ReviewEventHash != v.Completion.EventHash || !contract.ValidEvidenceDigest(evidence.EvidenceSHA256) {
			t.Fatal("actual independent criterion evidence missing", evidence, e)
		}
	}
	inspected, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, raw)
	if e != nil || inspected.Progress.Preview.AcceptedPrefix != 3 || inspected.Coverage.UncoveredRequiredCriteria != 1 || len(inspected.Coverage.Criteria) != 4 || !reflect.DeepEqual(g.goal, f.get(t, g.goal.ID).Task) {
		t.Fatal("new sequence falsely accepted parent or lost original criteria", inspected, e)
	}
	for _, row := range inspected.Coverage.Criteria {
		if row.CriterionID == "integration" {
			if !row.Required || !row.Uncovered || row.Accepted != 0 || row.Listed != 0 {
				t.Fatal("fixture integration gap disappeared", row)
			}
			continue
		}
		if !row.Required || row.Uncovered || row.Accepted != 1 || row.Listed != 1 {
			t.Fatal("verified original criterion count wrong", row)
		}
	}
	cliCoverage := twoRoundJSON[app.GoalCriteriaView](t, f.run(t, cli.ExitOK, "task", "resume-goal-handoff", file, "--criteria"))
	if !reflect.DeepEqual(cliCoverage, inspected.Coverage) {
		t.Fatal("cold CLI criteria disagrees")
	}
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("original expired grant replayed")
	}
	q.read(t, 0)
	q.assertCalls(t, 3, 2, 3, 2, 3, 2)
	g.unchangedSource(t, 9)
	t.Log("Actual historical repair adopted only by independent explicit ordinary B and C review/prepare/start, exact new handoff, 15 physical loopback substitutes, 12 fixed Go checks, 15 exact tool approvals, all three independent Workflow/Task gates; prior A/B evidence and original expired zero-claim grant intact; 3 accepted listed criteria, parent integration gap remains")
	return q, raw, file
}
