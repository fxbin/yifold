//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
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
	"github.com/fxbin/yifold/internal/domain"
)

type repairedTailFixtureB98 struct {
	q                       *boundedGoalFixtureV3
	repair                  app.GoalBoundedSequencePlanRepairReviewV1
	repairFile, handoffFile string
	plan                    app.TaskPlan
	newPins                 map[string]threePhysicalClaim
}

func newRepairedTailFixtureB98(t *testing.T, fault ...*boundedMiddleFaultV3) *repairedTailFixtureB98 {
	t.Helper()
	q := newBoundedGoalFourFixtureV3(t, fault...)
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
		t.Fatal("original watcher did not stop")
	}
	var x *exec.ExitError
	if !errors.As(w.err, &x) || x.ExitCode() != cli.ExitFailed || w.out.Len() != 0 || !time.Now().UTC().Before(q.grant.ExpiresAt) {
		t.Fatal("not actual D drift stop before old expiry", w.err, w.progress.text())
	}
	q.read(t, 1)
	q.assertCounts(t, 3, 2, 3, 2, 0, 0, 0, 0)
	if wait := time.Until(q.grant.ExpiresAt); wait > 0 {
		time.Sleep(wait + 10*time.Millisecond)
	}
	repair := checkBoundedRepair(t, q, 2, plan, 5)
	dir := filepath.Dir(q.originalFile)
	rp, hp := filepath.Join(dir, "repair-review.json"), filepath.Join(dir, "repaired-handoff.json")
	for _, v := range []struct {
		path  string
		value any
	}{{rp, repair}, {hp, repair.Handoff}} {
		raw, e := json.Marshal(v.value)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(v.path, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	// Existing finite first-start selection cannot continue the accepted prefix.
	if out := f.run(t, cli.ExitFailed, "task", "review-goal-bounded-sequence", hp, "--total-model-requests", "20"); len(out) != 0 {
		t.Fatal("old V3 accepted already-consumed grant route")
	}
	return &repairedTailFixtureB98{q: q, repair: repair, repairFile: rp, handoffFile: hp, plan: plan, newPins: map[string]threePhysicalClaim{}}
}
func (v *repairedTailFixtureB98) args(action string) []string {
	q := v.q
	return []string{"task", action, q.reviewFile, "--expect-original-review-digest", q.review.Digest, "--expect-original-grant-digest", q.grant.GrantDigest, "--repair", v.repairFile, "--expect-repair-digest", v.repair.Digest}
}

func (v *repairedTailFixtureB98) grant(t *testing.T) app.GoalRepairedTailGrantV1 {
	t.Helper()
	q, g, f := v.q, v.q.g, v.q.g.f
	at := time.Now().UTC()
	args := func(max string, a time.Time) []string {
		return append(v.args("grant-goal-repaired-tail"), "--tail-max-model-requests", max, "--accepted-at", a.Format(time.RFC3339Nano), "--expires-at", a.Add(15*time.Minute).Format(time.RFC3339Nano), "--reason", "独立明确许可原已修订的 C/D 有限尾部；每项人工验收仍独立")
	}
	before := g.journals(t, 6)
	for _, bad := range [][]string{args("11", at), args("9", at), args("10", q.grant.ExpiresAt.Add(-time.Second))} {
		if out := f.run(t, cli.ExitFailed, bad...); len(out) != 0 {
			t.Fatal("invalid independent new authority")
		}
	}
	// The first cold lookup uses only the exact independent new decision; its
	// stdout digest was not consulted, so lost acknowledgement is recoverable.
	grantRaw := f.run(t, 0, args("10", at)...)
	decisionArgs := append(v.args("read-goal-repaired-tail"), "--tail-max-model-requests", "10", "--accepted-at", at.Format(time.RFC3339Nano), "--expires-at", at.Add(15*time.Minute).Format(time.RFC3339Nano), "--reason", "独立明确许可原已修订的 C/D 有限尾部；每项人工验收仍独立")
	recovered := twoRoundJSON[app.GoalRepairedTailObservationV1](t, f.run(t, 0, decisionArgs...))
	grant := twoRoundJSON[app.GoalRepairedTailGrantV1](t, grantRaw)
	if recovered.GrantDigest != grant.GrantDigest || recovered.Status != "grant_recorded" || recovered.ExpiresAt != grant.Decision.ExpiresAt {
		t.Fatal("lost stdout original decision cold locator", recovered)
	}
	wrong := append([]string(nil), decisionArgs...)
	wrong[len(wrong)-1] = "另一个不同理由"
	if out := f.run(t, cli.ExitFailed, wrong...); len(out) != 0 {
		t.Fatal("wrong reason found a grant")
	}
	wrong = append([]string(nil), decisionArgs...)
	for i, k := range wrong {
		if k == "--tail-max-model-requests" {
			wrong[i+1] = "11"
			break
		}
	}
	if out := f.run(t, cli.ExitFailed, wrong...); len(out) != 0 {
		t.Fatal("wrong cap found a grant")
	}
	if grant.Version != 1 || grant.OriginalReviewDigest != q.review.Digest || grant.OriginalGrantDigest != q.grant.GrantDigest || grant.RepairDigest != v.repair.Digest || grant.SequenceDigest != v.repair.Handoff.Checkpoint.SequenceDigest || grant.AcceptedPrefix != 2 || grant.TailMaxModelRequests != 10 || grant.Decision.AcceptedAt != at || grant.Decision.ExpiresAt != at.Add(15*time.Minute) || !grant.Decision.AcceptedAt.After(q.grant.ExpiresAt) || len(grant.Admissions) != 2 {
		t.Fatal("wrong separate new grant", grant)
	}
	if out := f.run(t, cli.ExitFailed, args("10", at)...); len(out) != 0 {
		t.Fatal("new grant replay")
	}
	if !reflect.DeepEqual(before, g.journals(t, 6)) {
		t.Fatal("grant unexpectedly ran model")
	}
	q.assertCounts(t, 3, 2, 3, 2, 0, 0, 0, 0)
	q.read(t, 1)
	return grant
}
func (v *repairedTailFixtureB98) withGrant(action, digest string) []string {
	return append(v.args(action), "--expect-tail-grant-digest", digest)
}
func (v *repairedTailFixtureB98) read(t *testing.T, g app.GoalRepairedTailGrantV1, n int) app.GoalRepairedTailObservationV1 {
	t.Helper()
	q, f := v.q, v.q.g.f
	got := twoRoundJSON[app.GoalRepairedTailObservationV1](t, f.run(t, 0, v.withGrant("read-goal-repaired-tail", g.GrantDigest)...))
	decisionArgs := append(v.args("read-goal-repaired-tail"), "--tail-max-model-requests", goalMemoryNum(g.TailMaxModelRequests), "--accepted-at", g.Decision.AcceptedAt.Format(time.RFC3339Nano), "--expires-at", g.Decision.ExpiresAt.Format(time.RFC3339Nano), "--reason", g.Decision.Reason)
	other := twoRoundJSON[app.GoalRepairedTailObservationV1](t, f.run(t, 0, decisionArgs...))
	if !reflect.DeepEqual(got, other) {
		t.Fatal("read digest vs original new decision mismatch")
	}

	if got.OriginalGrantDigest != q.grant.GrantDigest || got.RepairDigest != v.repair.Digest || got.GrantDigest != g.GrantDigest || got.ExpiresAt != g.Decision.ExpiresAt || got.AcceptedPrefix != 2 || len(got.Stages) != 2 {
		t.Fatal("wrong exact new cold receipt", got)
	}
	for i, row := range got.Stages {
		want := "not_claimed_at_read"
		if i < n {
			want = "original_claim_recorded"
		}
		if row.Ordinal != i+3 || row.TaskID != q.tasks[i+2].ID || row.CriterionID != q.criteria[i+2] || row.Status != want || (i < n) == (row.StageDigest == "") {
			t.Fatal("wrong current shared claim receipt", row)
		}
	}
	if n == 0 && got.Status != "grant_recorded" || n > 0 && got.Status != "claims_recorded" {
		t.Fatal("wrong reservation observation", got)
	}
	raw, e := os.ReadFile(q.reviewFile)
	if e != nil {
		t.Fatal(e)
	}
	original := twoRoundJSON[app.GoalSequenceContinuationReviewV3](t, raw)
	svc := app.Service{}
	direct, e := svc.ReadGoalRepairedTailV1(t.Context(), q.g.scope, original, v.repair, q.grant.GrantDigest, g.GrantDigest)
	if e != nil || !reflect.DeepEqual(got, direct) {
		t.Fatal("actual direct/cold mismatch", e)
	}
	// Original V3 cold must never attribute a different new claim to itself.
	old := twoRoundJSON[boundedGoalObservationWireV3](t, f.run(t, 0, q.args("read-goal-bounded-sequence", false)...))
	if old.Stages[0].Status != "original_claim_recorded" || n > 0 && old.Status != "unconfirmed" {
		t.Fatal("old V3 falsely attributed new stage", old)
	}
	for i := 1; i < 3; i++ {
		if old.Stages[i].Status == "original_claim_recorded" {
			t.Fatal("old V3 certified new reservation")
		}
	}
	now := q.readPin(t, q.grantPath)
	if !os.SameFile(now.info, q.grantPin.info) || !bytes.Equal(now.raw, q.grantPin.raw) {
		t.Fatal("original grant changed")
	}
	for path, p := range q.pins {
		now = q.readPin(t, path)
		if !os.SameFile(now.info, p.info) || !bytes.Equal(now.raw, p.raw) {
			t.Fatal("original B receipt changed")
		}
	}
	paths := q.g.claims(t)
	if len(paths) != n+1 {
		t.Fatal("unexpected shared criterion claim namespace", paths)
	}
	seen := map[int]bool{}
	for _, path := range paths {
		if _, ok := q.pins[path]; ok {
			continue
		}
		pin := q.readPin(t, path)
		if prior, ok := v.newPins[path]; ok && (!os.SameFile(prior.info, pin.info) || !bytes.Equal(prior.raw, pin.raw)) {
			t.Fatal("new shared claim changed", path)
		}
		// The actual receipt uses snake_case; decode the exact physical coordinates.
		var c struct {
			GrantDigest         string     `json:"grant_digest"`
			OriginalGrantDigest string     `json:"original_grant_digest"`
			RepairDigest        string     `json:"repair_digest"`
			StageDigest         string     `json:"stage_digest"`
			Ordinal             int        `json:"ordinal"`
			TaskID              app.TaskID `json:"task_id"`
			CriterionID         string     `json:"criterion_id"`
		}
		if json.Unmarshal(pin.raw, &c) != nil {
			t.Fatal("physical new claim decode")
		}
		i := c.Ordinal - 3
		if i < 0 || i >= n || seen[i] || c.GrantDigest != g.GrantDigest || c.OriginalGrantDigest != q.grant.GrantDigest || c.RepairDigest != v.repair.Digest || c.StageDigest != got.Stages[i].StageDigest || c.TaskID != got.Stages[i].TaskID || c.CriterionID != got.Stages[i].CriterionID {
			t.Fatal("actual new shared claim identity", c)
		}
		seen[i] = true
		v.newPins[path] = pin
	}
	if len(seen) != n || len(v.newPins) != n {
		t.Fatal("new shared receipt inventory changed")
	}
	return got
}
func (v *repairedTailFixtureB98) watch(t *testing.T, g app.GoalRepairedTailGrantV1) *boundedWatchProcessV3 {
	t.Helper()
	q := v.q
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{q.tasks[2].ID: make(chan struct{})}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	w.cmd = q.g.f.command(ctx, v.withGrant("watch-goal-repaired-tail", g.GrantDigest)...)
	w.cmd.Stdout = &w.out
	w.cmd.Stderr = w.progress
	if e := w.cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	go func() { w.err = w.cmd.Wait(); close(w.done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-w.done:
		case <-time.After(5 * time.Second):
			t.Error("own watcher did not exit")
		}
	})
	return w
}
func TestGoalRepairedTailV1ActualABThenCD(t *testing.T) {
	v := newRepairedTailFixtureB98(t)
	q, g, f := v.q, v.q.g, v.q.g.f
	t.Log("actual original A/B independently accepted; old V3 claimed B only, old D drift and expired original grant; existing V3 review rejected prefix2 repaired handoff, a separate explicit finite suffix authorization is required")
	a, b := f.get(t, g.a.ID), f.get(t, g.b.ID)
	before := g.journals(t, 6)
	grant := v.grant(t)
	v.read(t, grant, 0)
	// Actual separate physical grant file differs from original slot, and persists.
	files, e := filepath.Glob(filepath.Join(g.scope.StateDir, "runtime-host-*", "goal-deferred-continuation-*-grant.v1-repaired-tail.v1"))
	if e != nil || len(files) != 1 {
		t.Fatal("missing independent replacement grant", files, e)
	}
	pin := q.readPin(t, files[0])
	w := v.watch(t, grant)
	w.wait(t, q.tasks[2].ID)
	c := f.get(t, q.tasks[2].ID)
	if c.Workflow == nil || c.Workflow.PendingApproval == nil || c.WorkflowBinding.GoalSequenceDigest != grant.SequenceDigest {
		t.Fatal("new original C Ask absent")
	}
	q.assertCounts(t, 3, 2, 3, 2, 2, 0, 0, 0)
	v.read(t, grant, 1)
	if !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) {
		t.Fatal("D pre-start")
	}
	raw, e := os.ReadFile(v.handoffFile)
	if e != nil {
		t.Fatal(e)
	}
	g.acceptWithTargets(t, q.tasks[2].ID, raw, v.handoffFile, "quad", 2, threeFixedTargets, func() {
		time.Sleep(1100 * time.Millisecond)
		w.still(t)
		v.read(t, grant, 1)
		q.assertCounts(t, 3, 2, 3, 2, 3, 2, 0, 0)
		if !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) {
			t.Fatal("Workflow-only gate triggered D")
		}
	})
	d := w.final(t)
	cold := f.get(t, q.tasks[3].ID)
	if !reflect.DeepEqual(d, cold) || d.Workflow == nil || d.Workflow.PendingApproval == nil || d.State != task.Active || d.Completion != nil || f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("last incomplete stage falsely accepted")
	}
	v.read(t, grant, 2)
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 2, 0)
	if out := f.run(t, cli.ExitFailed, v.withGrant("watch-goal-repaired-tail", grant.GrantDigest)...); len(out) != 0 {
		t.Fatal("claimed new grant replay")
	}
	g.acceptWithTargets(t, q.tasks[3].ID, raw, v.handoffFile, "integration", 3, threeFixedTargets)
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	v.read(t, grant, 2)
	now := q.readPin(t, files[0])
	if !os.SameFile(pin.info, now.info) || !bytes.Equal(pin.raw, now.raw) {
		t.Fatal("replacement grant changed")
	}
	all := g.journals(t, 12)
	for id, old := range before {
		if !reflect.DeepEqual(all[id], old) {
			t.Fatal("old accepted history changed", id)
		}
	}
	if !reflect.DeepEqual(a, f.get(t, a.ID)) || !reflect.DeepEqual(b, f.get(t, b.ID)) || f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("old prefix or parent changed")
	}
	svc := app.Service{}
	coverage, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, raw)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 4 || coverage.Coverage.UncoveredRequiredCriteria != 0 {
		t.Fatal("actual repaired tail coverage missing", e)
	}
	t.Log("New distinct exact grant/watch automatically first-starts C/D only under independent prior accepted Task; actual20 physical,16 fixed Go,20 tool,4 dual human gates,12 terminal Journals, original B claim and expired grant untouched, new C/D shared claims, parent remains active.")
}

func TestGoalRepairedTailV1ActualUnknownStopsD(t *testing.T) {
	fault := &boundedMiddleFaultV3{}
	v := newRepairedTailFixtureB98(t, fault)
	q, g, f := v.q, v.q.g, v.q.g.f
	grant := v.grant(t)
	v.read(t, grant, 0)
	w := v.watch(t, grant)
	select {
	case <-fault.arrived:
	case <-w.done:
		t.Fatal("watch exited before actual C", w.err, w.progress.text())
	case <-time.After(25 * time.Second):
		t.Fatal("C request not physically observed")
	}
	c := f.get(t, q.tasks[2].ID)
	if c.Workflow == nil || c.WorkflowBinding == nil || !c.WorkflowBinding.Attached || len(c.Workflow.Steps) == 0 || c.Workflow.Steps[0].RunID == "" || c.Workflow.PendingApproval != nil {
		t.Fatal("unknown original C missing", c)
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
		t.Fatal("physical unknown not established", w.err)
	}
	receipt := v.read(t, grant, 1)
	before := g.journals(t, 7)
	events := before[c.Workflow.Steps[0].RunID]
	if len(events) == 0 || events[len(events)-1].Type != domain.EventModelRequestStarted || fault.total.Load() != 11 || fault.unknown.Load() != 1 {
		t.Fatal("actual uncertain C not exact")
	}
	if out := f.run(t, cli.ExitFailed, v.withGrant("watch-goal-repaired-tail", grant.GrantDigest)...); len(out) != 0 {
		t.Fatal("unknown C replay")
	}
	if out := f.run(t, cli.ExitFailed, q.args(boundedRepairActionV1, false)...); len(out) != 0 {
		t.Fatal("old repair admitted claimed unknown C")
	}
	if !reflect.DeepEqual(receipt, v.read(t, grant, 1)) || !reflect.DeepEqual(before, g.journals(t, 7)) || !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) || fault.total.Load() != 11 || fault.unknown.Load() != 1 {
		t.Fatal("unknown retry changed D or evidence")
	}
	t.Log("Actual original new C one physical proxy request, own watcher killed/reaped, same unknown original ModelRequestStarted, old B claim and new C claim exact, D untouched, cold reservations only, replay refused.")
}

func TestGoalRepairedTailV1ActualFutureDriftStopsBeforeC(t *testing.T) {
	v := newRepairedTailFixtureB98(t)
	q, g, f := v.q, v.q.g, v.q.g.f
	grant := v.grant(t)
	before := g.journals(t, 6)
	v.read(t, grant, 0)
	d := q.tasks[3]
	plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(d.ID), "--expected-revision", "2", "--max-model-requests", "5"))
	f.run(t, 0, "task", "save-plan", string(d.ID), "--task-revision", "1", "--expected-revision", "2", "--plan-digest", plan.Digest, "--max-model-requests", "5")
	if !reflect.DeepEqual(d, f.get(t, d.ID).Task) {
		t.Fatal("future saved-only drift changed Task")
	}
	if out := f.run(t, cli.ExitFailed, v.withGrant("watch-goal-repaired-tail", grant.GrantDigest)...); len(out) != 0 {
		t.Fatal("new grant ignored future D drift")
	}
	v.read(t, grant, 0)
	q.assertCounts(t, 3, 2, 3, 2, 0, 0, 0, 0)
	if !reflect.DeepEqual(before, g.journals(t, 6)) || !reflect.DeepEqual(q.tasks[2], f.get(t, q.tasks[2].ID).Task) || !reflect.DeepEqual(q.tasks[3], f.get(t, q.tasks[3].ID).Task) {
		t.Fatal("future drift caused new binding or Run")
	}
	t.Log("After the separate exact new grant, D saved definition alone changed, same original Task revision. Actual new watch refused before C, zero C/D physical requests, no shared tail claim, no new binding or Run; both grants and original B receipt preserved.")
}
