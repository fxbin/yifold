//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const boundedRepairActionV1 = "review-goal-bounded-sequence-plan-repair"

func boundedRepairDrift(t *testing.T, q *boundedGoalFixtureV3, cap string) app.TaskPlan {
	t.Helper()
	f, d := q.g.f, q.tasks[3]
	latest := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(d.ID), "--expected-revision", "1", "--max-model-requests", cap))
	f.run(t, 0, "task", "save-plan", string(d.ID), "--task-revision", "1", "--expected-revision", "1", "--plan-digest", latest.Digest, "--max-model-requests", cap)
	if !reflect.DeepEqual(d, f.get(t, d.ID).Task) {
		t.Fatal("saved-only drift changed Task")
	}
	return latest
}

func TestGoalBoundedPlanRepairV1ActualExpiredOriginalA(t *testing.T) {
	q := newBoundedGoalFourFixtureV3(t)
	q.grantActual(t, true)
	g, f := q.g, q.g.f
	plan := boundedRepairDrift(t, q, "5")
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, "double", 0, threeFixedTargets)
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("old stale watch dispatched")
	}
	q.read(t, 0)
	before := g.journals(t, 3)
	if wait := time.Until(q.grant.ExpiresAt); wait > 0 {
		time.Sleep(wait + 10*time.Millisecond)
	}
	if time.Now().UTC().Before(q.grant.ExpiresAt) {
		t.Fatal("original absolute deadline not passed")
	}
	q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
	t.Log("Actual original A accepted, D saved plan revision drift; old watcher stopped before B, original expired V3 grant and zero stage claims. New review-only route must be available.")
	repaired := checkBoundedRepair(t, q, 1, plan, 5)
	if repaired.Handoff.Checkpoint.AcceptedPrefix != 1 || !reflect.DeepEqual(before, g.journals(t, 3)) {
		t.Fatal("repair output missing or new Run")
	}
	q.read(t, 0)
	q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
}

// Exact short remaining duration is selected once in the real grant, never changed.
func grantBoundedRepairV1(t *testing.T, q *boundedGoalFixtureV3) {
	t.Helper()
	g, f := q.g, q.g.f
	raw := f.run(t, 0, "task", "review-goal-bounded-sequence", q.originalFile, "--total-model-requests", "20")
	q.review = twoRoundJSON[boundedGoalReviewWireV3](t, raw)
	q.reviewFile = filepath.Join(filepath.Dir(q.originalFile), "repair-original-review.json")
	if e := os.WriteFile(q.reviewFile, raw, 0600); e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC().Add(-14*time.Minute - 15*time.Second)
	q.decision = app.GoalDeferredContinuationDecisionV1{ReviewDigest: q.review.Digest, AcceptedAt: at, ExpiresAt: at.Add(15 * time.Minute), Reason: "原四项有限独立许可；另行明确各工作流和任务验收"}
	q.grant = twoRoundJSON[app.GoalDeferredContinuationGrantV1](t, f.run(t, 0, q.args("grant-goal-bounded-sequence", true)...))
	files, e := filepath.Glob(filepath.Join(g.scope.StateDir, "runtime-host-*", "goal-deferred-continuation-*-grant.v1"))
	if e != nil || len(files) != 1 || q.grant.AcceptedAt != at || q.grant.ExpiresAt != q.decision.ExpiresAt {
		t.Fatal("original bounded grant identity", files, e)
	}
	q.grantPath = files[0]
	q.grantPin = q.readPin(t, q.grantPath)
	q.read(t, 0)
}

func checkBoundedRepair(t *testing.T, q *boundedGoalFixtureV3, prefix int, plan app.TaskPlan, cap uint64) app.GoalBoundedSequencePlanRepairReviewV1 {
	t.Helper()
	g, f := q.g, q.g.f
	cold := q.read(t, prefix-1)
	before := g.journals(t, 3*prefix)
	head := f.git(t, "rev-parse", "HEAD")
	rows := make([]app.TaskView, len(q.tasks))
	for i, c := range q.tasks {
		rows[i] = f.get(t, c.ID)
	}
	r := twoRoundJSON[app.GoalBoundedSequencePlanRepairReviewV1](t, f.run(t, 0, q.args(boundedRepairActionV1, false)...))
	alt := twoRoundJSON[app.GoalBoundedSequencePlanRepairReviewV1](t, f.run(t, 0, q.args(boundedRepairActionV1, true)...))
	body, e := os.ReadFile(q.reviewFile)
	if e != nil {
		t.Fatal(e)
	}
	original := twoRoundJSON[app.GoalSequenceContinuationReviewV3](t, body)
	svc := app.Service{}
	direct, e := svc.ReviewGoalBoundedSequencePlanRepairV1(t.Context(), g.scope, original, q.grant.GrantDigest)
	if e != nil || !reflect.DeepEqual(r, alt) || !reflect.DeepEqual(r, direct) || r.Version != 1 || !r.ReviewOnly || !r.OriginalGrantExpiredAtReview || r.OriginalExpiresAt != q.grant.ExpiresAt || r.OriginalReviewDigest != q.review.Digest || r.OriginalGrantDigest != q.grant.GrantDigest || r.OriginalSequenceDigest != q.review.Original.Checkpoint.SequenceDigest || r.Handoff.Checkpoint.SequenceDigest == r.OriginalSequenceDigest || !contract.ValidEvidenceDigest(r.Digest) || r.Handoff.Checkpoint.AcceptedPrefix != prefix || r.Handoff.Checkpoint.TaskID != q.tasks[prefix].ID || r.Handoff.Checkpoint.CriterionID != q.criteria[prefix] || r.Handoff.Checkpoint.Total != 4 || r.Handoff.Checkpoint.Status != "review_required" || r.ProposedTotalMaxModelRequests != 15+cap || r.OriginalTotalMaxModelRequests != 20 || len(r.OriginalStageClaimDigests) != prefix-1 || len(r.AcceptedPrefixProof) != prefix || len(r.Changes) != 1 {
		t.Fatal("exact actual repair report", r, e)
	}
	ch := r.Changes[0]
	if ch.Ordinal != 4 || ch.TaskID != q.tasks[3].ID || ch.CriterionID != q.criteria[3] || ch.OriginalPlan.Digest != q.plans[3].Digest || ch.CurrentPlan.Digest != plan.Digest || ch.OriginalMaxModelRequests != 5 || ch.CurrentMaxModelRequests != cap {
		t.Fatal("same original D cap/anchor", ch)
	}
	for i, p := range r.AcceptedPrefixProof {
		w := rows[i].Workflow.Verification
		if p.Source.TaskID != rows[i].ID || p.Runs[0].RunID != w.WorkerRunID || p.Runs[1].RunID != w.ProgramRunID || p.Runs[2].RunID != w.ReviewRunID || p.Runs[2].EventHash != rows[i].Completion.EventHash || p.Runs[2].Sequence != rows[i].Completion.Sequence {
			t.Fatal("exact original independent evidence missing", i, p)
		}
	}
	for i, d := range r.OriginalStageClaimDigests {
		if d != cold.Stages[i].StageDigest {
			t.Fatal("original claim digest changed", i)
		}
	}
	for i, c := range r.Handoff.Sequence.Candidates {
		old := original.Original.Sequence.Candidates[i]
		if c.TaskID != old.TaskID || c.CriterionID != old.CriterionID || (i < 3 && c.Plan != old.Plan) {
			t.Fatal("original order/anchors changed", i, c)
		}
	}
	if !reflect.DeepEqual(before, g.journals(t, 3*prefix)) || f.git(t, "rev-parse", "HEAD") != head {
		t.Fatal("read-only repair changed Run/Git")
	}
	for i, c := range q.tasks {
		if !reflect.DeepEqual(rows[i], f.get(t, c.ID)) {
			t.Fatal("read-only repair changed Task", i)
		}
	}
	q.read(t, prefix-1)
	return r
}

func TestGoalBoundedPlanRepairV1ActualOriginalAcceptedAB(t *testing.T) {
	q := newBoundedGoalFourFixtureV3(t)
	grantBoundedRepairV1(t, q)
	g, f := q.g, q.g.f
	w := q.watch(t)
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, "double", 0, threeFixedTargets)
	w.wait(t, g.b.ID)
	q.read(t, 1)
	plan := boundedRepairDrift(t, q, "5")
	g.acceptWithTargets(t, g.b.ID, g.old, q.originalFile, "triple", 1, threeFixedTargets)
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("original watcher did not stop on D saved drift")
	}
	var exit *exec.ExitError
	if !errors.As(w.err, &exit) || exit.ExitCode() != cli.ExitFailed || w.out.Len() != 0 || !time.Now().UTC().Before(q.grant.ExpiresAt) {
		t.Fatal("actual drift stop before expiry", w.err, w.progress.text())
	}
	q.read(t, 1)
	q.assertCounts(t, 3, 2, 3, 2, 0, 0, 0, 0)
	if out := f.run(t, cli.ExitFailed, q.args(boundedRepairActionV1, false)...); len(out) != 0 {
		t.Fatal("still live old grant supplied replacement")
	}
	before := g.journals(t, 6)
	a, b := f.get(t, g.a.ID), f.get(t, g.b.ID)
	if wait := time.Until(q.grant.ExpiresAt); wait > 0 {
		time.Sleep(wait + 10*time.Millisecond)
	}
	repaired := checkBoundedRepair(t, q, 2, plan, 5)
	// Real already completed source B current-workspace drift must refuse.
	path := filepath.Join(f.workspace, "triple", "triple.go")
	body, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, append(bytes.Clone(body), []byte("\n// fixture change after B\n")...), 0600); e != nil {
		t.Fatal(e)
	}
	if out := f.run(t, cli.ExitFailed, q.args(boundedRepairActionV1, false)...); len(out) != 0 {
		t.Fatal("stale current B evidence admitted")
	}
	if e = os.WriteFile(path, body, 0600); e != nil {
		t.Fatal(e)
	}
	// Exact original physical claim temporarily damaged only in isolated fixture.
	claims := g.claims(t)
	if len(claims) != 1 {
		t.Fatal("missing original physical B claim")
	}
	claim := q.readPin(t, claims[0])
	if e = os.WriteFile(claims[0], []byte(`{"damaged":true}`), 0600); e != nil {
		t.Fatal(e)
	}
	if out := f.run(t, cli.ExitFailed, q.args(boundedRepairActionV1, false)...); len(out) != 0 {
		t.Fatal("damaged claim admitted")
	}
	if e = os.WriteFile(claims[0], claim.raw, 0600); e != nil {
		t.Fatal(e)
	}
	q.read(t, 1)
	// Actual usable current definition with higher cap must still be rejected.
	save := func(rev, cap string) app.TaskPlan {
		d := q.tasks[3]
		p := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(d.ID), "--expected-revision", rev, "--max-model-requests", cap))
		f.run(t, 0, "task", "save-plan", string(d.ID), "--task-revision", "1", "--expected-revision", rev, "--plan-digest", p.Digest, "--max-model-requests", cap)
		return p
	}
	save("2", "6")
	if out := f.run(t, cli.ExitFailed, q.args(boundedRepairActionV1, false)...); len(out) != 0 {
		t.Fatal("increased cap admitted")
	}
	final := save("3", "5")
	repaired = checkBoundedRepair(t, q, 2, final, 5)
	raw, e := json.Marshal(repaired.Handoff)
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(filepath.Dir(q.originalFile), "repaired-v3-handoff.json")
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	seq := repaired.Handoff.Checkpoint.SequenceDigest
	for i := 2; i < 4; i++ {
		c := q.tasks[i]
		p := q.plans[i]
		if i == 3 {
			p = final
		}
		ad := twoRoundJSON[app.GoalNextAdmission](t, f.run(t, 0, "task", "review-goal-next", file))
		if ad.Preview.AcceptedPrefix != i || ad.Preview.TaskID != c.ID || ad.Admission.Anchor.Digest != p.Digest {
			t.Fatal("exact next repaired ordinary admission", ad)
		}
		f.run(t, 0, "task", "prepare-goal-next", file, "--task-id", string(c.ID), "--sequence-digest", seq, "--plan-digest", p.Digest, "--config-fingerprint", ad.Admission.ConfigFingerprint)
		if i == 2 {
			if out := f.run(t, cli.ExitFailed, q.args(boundedRepairActionV1, false)...); len(out) != 0 {
				t.Fatal("already prepared C old repair admitted")
			}
		}
		loc := twoRoundJSON[app.PreparedGoalTaskLocation](t, f.run(t, 0, "task", "resume-goal-handoff", file, "--locate-prepared"))
		f.run(t, cli.ExitApproval, "task", "start-goal-next", string(c.ID), "--goal-handoff", file, "--sequence-digest", seq, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision))
		g.acceptWithTargets(t, c.ID, raw, file, q.criteria[i], i, threeFixedTargets)
		q.read(t, 1)
	}
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	all := g.journals(t, 12)
	for id, rows := range before {
		if !reflect.DeepEqual(all[id], rows) {
			t.Fatal("original prior journal changed", id)
		}
	}
	if !reflect.DeepEqual(a, f.get(t, a.ID)) || !reflect.DeepEqual(b, f.get(t, b.ID)) || f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("prior Task or parent mutated")
	}
	svc := app.Service{}
	coverage, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, raw)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 4 || coverage.Coverage.UncoveredRequiredCriteria != 0 {
		t.Fatal("four independent criteria incomplete", coverage, e)
	}
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("old V3 revived")
	}
	q.read(t, 1)
	t.Log("Actual A/B original independent human acceptance, D saved-plan drift stopped old V3 before C; read-only expired grant repair (prefix2), new exact same C/D ordinary separate permission, 20 physical loopback,16 fixed Go checks,20 tool approvals,4 dual gates,12 original terminal Journals; original B claim/grant unchanged, no parent auto acceptance.")
}

func TestGoalBoundedPlanRepairV1ActualExpiredUnknownMiddle(t *testing.T) {
	fault := &boundedMiddleFaultV3{}
	q := newBoundedGoalFourFixtureV3(t, fault)
	grantBoundedRepairV1(t, q)
	g, f := q.g, q.g.f
	w := q.watch(t)
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, "double", 0, threeFixedTargets)
	w.wait(t, g.b.ID)
	q.read(t, 1)
	g.acceptWithTargets(t, g.b.ID, g.old, q.originalFile, "triple", 1, threeFixedTargets)
	select {
	case <-fault.arrived:
	case <-w.done:
		t.Fatal("watch ended before actual C request", w.err, w.progress.text())
	case <-time.After(25 * time.Second):
		t.Fatal("actual original C request absent")
	}
	c := f.get(t, q.tasks[2].ID)
	if c.Workflow == nil || c.WorkflowBinding == nil || !c.WorkflowBinding.Attached || len(c.Workflow.Steps) == 0 || c.Workflow.Steps[0].RunID == "" || c.Workflow.PendingApproval != nil {
		t.Fatal("actual original C identity missing", c)
	}
	if e := w.cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-w.done:
	case <-time.After(5 * time.Second):
		t.Fatal("own watcher not reaped")
	}
	var killed *exec.ExitError
	if !errors.As(w.err, &killed) || killed.ProcessState.Exited() || w.out.Len() != 0 {
		t.Fatal("original watcher not killed", w.err)
	}
	// A real pre-existing saved-only D drift now exists, but unknown original C
	// must prevent replan even if the original grant expired.
	boundedRepairDrift(t, q, "5")
	receipt := q.read(t, 2)
	before := g.journals(t, 7)
	r := c.Workflow.Steps[0].RunID
	events := before[r]
	if len(events) == 0 || events[len(events)-1].Type != domain.EventModelRequestStarted || fault.total.Load() != 11 || fault.unknown.Load() != 1 {
		t.Fatal("actual original uncertain request not preserved")
	}
	if wait := time.Until(q.grant.ExpiresAt); wait > 0 {
		time.Sleep(wait + 10*time.Millisecond)
	}
	if time.Now().UTC().Before(q.grant.ExpiresAt) {
		t.Fatal("original expiry not reached")
	}
	for _, decision := range []bool{false, true} {
		if out := f.run(t, cli.ExitFailed, q.args(boundedRepairActionV1, decision)...); len(out) != 0 {
			t.Fatal("unknown original C repair emitted a tail")
		}
	}
	if !reflect.DeepEqual(receipt, q.read(t, 2)) || !reflect.DeepEqual(before, g.journals(t, 7)) || !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) || fault.total.Load() != 11 || fault.unknown.Load() != 1 {
		t.Fatal("unknown repair changed original evidence, D or physical dispatch")
	}
	q.assertCounts(t, 3, 2, 3, 2, 0, 0, 0, 0)
	t.Log("Actual C isolated physical request observed once; own watcher killed and original ModelRequestStarted head retained, D later saved-only drift and old immutable grant expired; read-only repair refuses unknown original C, both claim files and all 7 Journals unchanged, no D binding or physical request.")
}
