//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
)

func TestGoalSequenceFinalPlanRepairV1ActualAfterB(t *testing.T) {
	completeFinalRepairedThreeGoalStages(t, false)
}

// Keep the actual B94 acceptance path identical when reused by a later,
// independently authorized integration Task and parent decision.
func completeFinalRepairedThreeGoalStages(t *testing.T, includeIntegration bool) (*threeGoalSequenceFixture, []byte, string) {
	t.Helper()
	q := newThreeGoalSequenceFixture(t, includeIntegration)
	q.reviewAndGrant(t, true)
	g, f, svc := q.g, q.g.f, app.Service{}
	watch := q.startWatch(t)
	q.acceptA(t)
	watch.waitReady(t, watch.progress.readyB)
	pendingB := f.get(t, g.b.ID)
	if pendingB.Workflow == nil || pendingB.Workflow.PendingApproval == nil || f.get(t, q.c.ID).WorkflowBinding != nil {
		t.Fatal("actual original B Ask missing")
	}
	q.read(t, 1)
	if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-final-plan-repair", false)...); len(out) != 0 {
		t.Fatal("live original grant/B pending produced repair")
	}
	q.assertCalls(t, 3, 2, 2, 0, 0, 0)
	g.acceptWithTargets(t, g.b.ID, g.old, q.originalFile, "triple", 1, threeFixedTargets, func() {
		if delay := time.Until(q.decision.ExpiresAt.Add(100 * time.Millisecond)); delay > 0 {
			time.Sleep(delay)
		}
		q.assertStop(t, watch)
		// Workflow acceptance alone is not the B Task's independent acceptance.
		if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-final-plan-repair", false)...); len(out) != 0 {
			t.Fatal("expired grant but B not Task-accepted produced repair")
		}
		q.read(t, 1)
		q.assertCalls(t, 3, 2, 3, 2, 0, 0)
	})
	a, b, c := f.get(t, g.a.ID), f.get(t, g.b.ID), f.get(t, q.c.ID)
	if b.State != task.Completed || b.Workflow.Verification.WorkerRunID != pendingB.Workflow.PendingApproval.RunID || c.WorkflowBinding != nil {
		t.Fatal("actual independent B acceptance/current C mismatch")
	}
	before := g.journals(t, 6)
	g.initialSourceRuns = before
	head := f.git(t, "rev-parse", "HEAD")
	original := q.read(t, 1)
	if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-final-plan-repair", false)...); len(out) != 0 {
		t.Fatal("unchanged C plan returned repair")
	}

	saveC := func(rev, cap uint64) app.TaskPlan {
		t.Helper()
		p := twoRoundJSON[app.TaskPlan](t, f.run(t, cli.ExitOK, "task", "plan", string(c.ID), "--expected-revision", goalMemoryNum(rev), "--max-model-requests", goalMemoryNum(cap)))
		d := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, cli.ExitOK, "task", "save-plan", string(c.ID), "--task-revision", "1", "--expected-revision", goalMemoryNum(rev), "--plan-digest", p.Digest, "--max-model-requests", goalMemoryNum(cap)))
		if d.Revision != rev+1 || d.MaxModelRequests != cap || !reflect.DeepEqual(d, p.Definition) || !reflect.DeepEqual(c, f.get(t, c.ID)) {
			t.Fatal("actual saved C drift is not C Task drift")
		}
		return p
	}
	cap4 := saveC(1, 4)
	if out := f.run(t, cli.ExitFailed, "task", "replan-goal-sequence", q.originalFile, "--item", "quad:"+string(c.ID)+":1:2"); len(out) != 0 {
		t.Fatal("legacy stale current C replan returned partial")
	}
	if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-plan-repair", false)...); len(out) != 0 {
		t.Fatal("old B90 repair did not stop claimed B")
	}
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("old expired one-claim watch replay")
	}
	t.Log("Actual original A+B accepted, original expired B claimed/C unclaimed; same C Task saved rev2/cap4 only; old stale replan + B90 both correctly blocked, no C physical call.")
	check := func(p app.TaskPlan, cap uint64) app.GoalSequenceFinalPlanRepairReviewV1 {
		t.Helper()
		direct, e := svc.ReviewGoalSequenceFinalPlanRepairV1(t.Context(), g.scope, q.review, q.grant.GrantDigest)
		if e != nil {
			t.Fatalf("actual direct final repair failed: %v", e)
		}
		x := twoRoundJSON[app.GoalSequenceFinalPlanRepairReviewV1](t, f.run(t, cli.ExitOK, q.args("review-goal-sequence-final-plan-repair", false)...))
		byDecision := twoRoundJSON[app.GoalSequenceFinalPlanRepairReviewV1](t, f.run(t, cli.ExitOK, q.args("review-goal-sequence-final-plan-repair", true)...))
		if !reflect.DeepEqual(x, direct) || !reflect.DeepEqual(x, byDecision) {
			t.Fatal("direct/CLI original grant/decision review differ")
		}
		for i, source := range []app.TaskView{a, b} {
			proof := x.AcceptedPrefixProof[i]
			if proof.Source.TaskID != source.ID || proof.Source.WorkerRunID != source.Workflow.Verification.WorkerRunID ||
				proof.Runs[0].RunID != source.Workflow.Verification.WorkerRunID || proof.Runs[1].RunID != source.Workflow.Verification.ProgramRunID ||
				proof.Runs[2].RunID != source.Completion.RunID || proof.Runs[2].EventHash != source.Completion.EventHash || proof.Runs[2].Sequence != source.Completion.Sequence {
				t.Fatal("actual original accepted source proof wrong", proof)
			}
			for _, anchor := range proof.Runs {
				ev := before[anchor.RunID]
				if len(ev) == 0 || ev[len(ev)-1].Seq != anchor.Sequence || ev[len(ev)-1].EventHash != anchor.EventHash {
					t.Fatal("actual terminal journal mismatch", anchor)
				}
			}
		}
		ch, h := x.Change, x.Handoff
		if x.Version != 1 || !x.ReviewOnly || !x.OriginalGrantExpiredAtReview || x.OriginalReviewDigest != q.review.Digest || x.OriginalGrantDigest != q.grant.GrantDigest || !x.OriginalExpiresAt.Equal(q.decision.ExpiresAt) ||
			x.OriginalSequenceDigest != q.review.Original.Checkpoint.SequenceDigest || x.OriginalBClaimDigest != original.Stages[0].StageDigest || len(x.AcceptedPrefixProof) != 2 ||
			x.OriginalTotalMaxModelRequests != 15 || x.ProposedTotalMaxModelRequests != 10+cap || !contract.ValidEvidenceDigest(x.Digest) ||
			ch.Ordinal != 3 || ch.TaskID != c.ID || ch.CriterionID != "quad" || ch.OriginalPlan != q.review.Tail[1].Admission.Anchor || ch.CurrentPlan.DefinitionRevision != p.Definition.Revision || ch.CurrentPlan.Digest != p.Digest ||
			ch.OriginalMaxModelRequests != 5 || ch.CurrentMaxModelRequests != cap || h.Checkpoint.AcceptedPrefix != 2 || h.Checkpoint.TaskID != c.ID || h.Checkpoint.SequenceDigest == x.OriginalSequenceDigest ||
			!reflect.DeepEqual(h.Sequence.Candidates[:2], q.review.Original.Sequence.Candidates[:2]) || h.Sequence.Candidates[2].Plan != ch.CurrentPlan {
			t.Fatal("review-only final C repair wrong", x)
		}
		if !reflect.DeepEqual(before, g.journals(t, 6)) || !reflect.DeepEqual(a, f.get(t, a.ID)) || !reflect.DeepEqual(b, f.get(t, b.ID)) || !reflect.DeepEqual(c, f.get(t, c.ID)) || f.git(t, "rev-parse", "HEAD") != head || !reflect.DeepEqual(original, q.read(t, 1)) {
			t.Fatal("review changed original facts")
		}
		q.assertCalls(t, 3, 2, 3, 2, 0, 0)
		return x
	}
	check(cap4, 4)
	wrong := q.args("review-goal-sequence-final-plan-repair", false)
	wrong[len(wrong)-1] = "sha256:" + strings.Repeat("e", 64)
	if out := f.run(t, cli.ExitFailed, wrong...); len(out) != 0 {
		t.Fatal("incorrect original grant accepted")
	}
	// Only B is required to be the current workspace. A historical proof stays
	// valid despite B's prior genuine edit; new B workspace drift must block.
	path := filepath.Join(f.workspace, "triple", "triple.go")
	originalBytes, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, append(append([]byte{}, originalBytes...), []byte("\n// isolated after-B drift\n")...), 0600); e != nil {
		t.Fatal(e)
	}
	if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-final-plan-repair", false)...); len(out) != 0 {
		t.Fatal("stale actual B workspace returned repair")
	}
	if e = os.WriteFile(path, originalBytes, 0600); e != nil {
		t.Fatal(e)
	}
	// Negative corruption of existing actual B claim only. No fabricated
	// success or new claim; restore same original fixture bytes/inode.
	claims := g.claims(t)
	if len(claims) != 1 {
		t.Fatal("actual B claim absent")
	}
	claimBytes, e := os.ReadFile(claims[0])
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(claims[0], []byte("{\"damaged\":true}"), 0600); e != nil {
		t.Fatal(e)
	}
	if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-final-plan-repair", false)...); len(out) != 0 {
		t.Fatal("unknown B claim accepted")
	}
	if e = os.WriteFile(claims[0], claimBytes, 0600); e != nil {
		t.Fatal(e)
	}
	q.read(t, 1)
	check(cap4, 4)
	saveC(2, 6)
	if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-final-plan-repair", false)...); len(out) != 0 {
		t.Fatal("repair broadened historical cap")
	}
	cap5 := saveC(3, 5)
	repaired := check(cap5, 5)
	raw, e := json.Marshal(repaired.Handoff)
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(filepath.Dir(q.originalFile), "reviewed-final-c-handoff.json")
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	seq := repaired.Handoff.Checkpoint.SequenceDigest
	ad := twoRoundJSON[app.GoalNextAdmission](t, f.run(t, cli.ExitOK, "task", "review-goal-next", file))
	if ad.Preview.AcceptedPrefix != 2 || ad.Preview.TaskID != c.ID || ad.Admission.Anchor.Digest != cap5.Digest || ad.Admission.MaxModelRequests != 5 {
		t.Fatal("separate ordinary C admission wrong")
	}
	prep := twoRoundJSON[task.WorkflowBinding](t, f.run(t, cli.ExitOK, "task", "prepare-goal-next", file, "--task-id", string(c.ID), "--sequence-digest", seq, "--plan-digest", cap5.Digest, "--config-fingerprint", ad.Admission.ConfigFingerprint))
	prepared := f.get(t, c.ID)
	if prep.Attached || prepared.Workflow != nil || !reflect.DeepEqual(before, g.journals(t, 6)) {
		t.Fatal("repair review/prepare dispatched")
	}
	if out := f.run(t, cli.ExitFailed, q.args("review-goal-sequence-final-plan-repair", false)...); len(out) != 0 {
		t.Fatal("partially prepared C re-repair admitted")
	}
	loc := twoRoundJSON[app.PreparedGoalTaskLocation](t, f.run(t, cli.ExitOK, "task", "resume-goal-handoff", file, "--locate-prepared"))
	start := func(digest string) []string {
		return []string{"task", "start-goal-next", string(c.ID), "--goal-handoff", file, "--sequence-digest", digest, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision)}
	}
	refused := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitFailed, start(q.review.Original.Checkpoint.SequenceDigest)...))
	if !reflect.DeepEqual(refused, prepared) {
		t.Fatal("old sequence changed original prepared C")
	}
	q.assertCalls(t, 3, 2, 3, 2, 0, 0)
	pending := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitApproval, start(seq)...))
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.WorkflowBinding.GoalSequenceDigest != seq {
		t.Fatal("original independently started C Ask missing")
	}
	q.assertCalls(t, 3, 2, 3, 2, 2, 0)
	g.acceptWithTargets(t, c.ID, raw, file, "quad", 2, threeFixedTargets, func() {
		v := f.get(t, c.ID)
		if v.Workflow.Verification.WorkerRunID != pending.Workflow.PendingApproval.RunID {
			t.Fatal("separately started C original Worker changed")
		}
		q.read(t, 1)
	})
	q.assertCalls(t, 3, 2, 3, 2, 3, 2)
	q.read(t, 1)
	g.unchangedSource(t, 9)
	coverage, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, raw)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 3 || coverage.Coverage.UncoveredRequiredCriteria != 1 || f.get(t, g.goal.ID).State != task.Active ||
		!reflect.DeepEqual(a, f.get(t, a.ID)) || !reflect.DeepEqual(b, f.get(t, b.ID)) {
		t.Fatal("tail completion wrong or parent falsely completed", e)
	}
	t.Log("Actual A+B independent original acceptance, one old expired B claim unchanged, review-only same C plan repair, separate explicit C first start and five real tool approvals + four actual Go checks + independent Review + two human gates; 15 physical local substitutes/9 terminal Journals; original parent integration gap remains.")
	return q, raw, file
}
