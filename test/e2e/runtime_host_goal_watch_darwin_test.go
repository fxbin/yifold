//go:build e2e && darwin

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
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type b97GoalWatchReceipt struct {
	Status       string     `json:"status"`
	GoalID       app.TaskID `json:"goal_id"`
	GoalRevision uint64     `json:"goal_revision"`
	ReviewDigest string     `json:"review_digest"`
	GrantDigest  string     `json:"grant_digest"`
	LaunchDigest string     `json:"launch_digest"`
	ExpiresAt    time.Time  `json:"expires_at"`
}

func b97GoalWatchFixture(t *testing.T, short ...bool) *boundedGoalFixtureV3 {
	t.Helper()
	q := newBoundedGoalFourFixtureV3(t)
	q.grantActual(t, short...)
	b97GoalWatchCredential(t)
	return q
}

func b97GoalWatchCredential(t *testing.T) {
	t.Helper()
	// Existing real CLI fixture uses a synthetic local credential. Background
	// process must not inherit its ambient value, only the original scoped fake
	// HOME's ordinary private credential file.
	home := os.Getenv("HOME")
	if home == "" || !filepath.IsAbs(home) || home != os.Getenv("USERPROFILE") {
		t.Fatal("isolated HOME required")
	}
	dir := filepath.Join(home, ".yifold")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "keys.env"), []byte("YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture\n"), 0600); e != nil {
		t.Fatal(e)
	}
}

func b97GoalWatchArgs(q *boundedGoalFixtureV3, action string, added ...string) []string {
	args := []string{"runtime-host", "service", action, q.reviewFile, "--expect-review-digest", q.review.Digest, "--confirm-grant-digest", q.grant.GrantDigest}
	return append(args, added...)
}

func b97GoalWatchInvoke(t *testing.T, q *boundedGoalFixtureV3, expected int, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := q.g.f.command(ctx, args...)
	// Explicit production scope must resolve fake local file, never copied env.
	clean := make([]string, 0, len(cmd.Env))
	for _, v := range cmd.Env {
		if !strings.HasPrefix(v, "YIFOLD_E2E_SIGNAL_KEY=") {
			clean = append(clean, v)
		}
	}
	cmd.Env = clean
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, e := cmd.Output() // actual initiating CLI process has exited and was reaped
	var x *exec.ExitError
	if expected == 0 && e != nil || expected > 0 && (!errors.As(e, &x) || x.ExitCode() != expected) || expected < 0 && e == nil {
		t.Fatalf("actual %s expected %d got %v: %s", args[2], expected, e, stderr.String())
	}
	return out
}

func b97GoalWatchCheck(t *testing.T, q *boundedGoalFixtureV3, raw []byte, want string) b97GoalWatchReceipt {
	t.Helper()
	var r b97GoalWatchReceipt
	if e := json.Unmarshal(raw, &r); e != nil || r.Status != want || r.GoalID != q.g.goal.ID || r.GoalRevision != q.review.Original.Checkpoint.GoalRevision || r.ReviewDigest != q.review.Digest || r.GrantDigest != q.grant.GrantDigest || !contract.ValidEvidenceDigest(r.LaunchDigest) || !r.ExpiresAt.Equal(q.decision.ExpiresAt) {
		t.Fatal("wrong original bounded background receipt", r, e)
	}
	return r
}

func TestB97GoalWatchSurvivesParentActualE2E(t *testing.T) {
	q := b97GoalWatchFixture(t)
	g, f := q.g, q.g.f
	original := g.journals(t, 1)
	startArgs := b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")
	if len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-status")...)) != 0 {
		t.Fatal("absent original launch invented")
	}
	paths, e := filepath.Glob(filepath.Join(f.state, "workspaces", "*", "run.lock"))
	if e != nil || len(paths) != 1 {
		t.Fatal("actual original workspace lock missing", e)
	}
	li, e := os.Lstat(paths[0])
	if e != nil {
		t.Fatal(e)
	}
	held, e := lock.AcquireExistingPinned(paths[0], li)
	if e != nil {
		t.Fatal(e)
	}
	raw := b97GoalWatchInvoke(t, q, -1, startArgs...)
	if e = held.Release(); e != nil {
		t.Fatal(e)
	}
	if len(raw) != 0 || len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-status")...)) != 0 {
		t.Fatal("live workspace lease acquired launch")
	}
	// Actual new mode must not follow the fixed synthetic credential alias
	// or loose permission, even though the legacy generic resolver could.
	keys := filepath.Join(os.Getenv("HOME"), ".yifold", "keys.env")
	moved := filepath.Join(os.Getenv("HOME"), "b97-fake-original.env")
	if e = os.Rename(keys, moved); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(moved, keys); e != nil {
		t.Fatal(e)
	}
	denied := b97GoalWatchInvoke(t, q, -1, startArgs...)
	if e = os.Remove(keys); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(moved, keys); e != nil {
		t.Fatal(e)
	}
	if len(denied) != 0 || len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-status")...)) != 0 {
		t.Fatal("credential alias reserved launch")
	}
	if e = os.Chmod(keys, 0644); e != nil {
		t.Fatal(e)
	}
	denied = b97GoalWatchInvoke(t, q, -1, startArgs...)
	if e = os.Chmod(keys, 0600); e != nil {
		t.Fatal(e)
	}
	if len(denied) != 0 || len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-status")...)) != 0 {
		t.Fatal("nonprivate credential reserved launch")
	}
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
	// Old foreground watcher actually reached its original wait before new mode.
	w := q.watch(t)
	launch := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...), "child_consumed")
	// Always explicitly stop the owned original synthetic watch, never signal an unknown PID.
	stop := func() {
		b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-stop", "--launch-digest", launch.LaunchDigest, "--allow-stop-background-goal-watch")...)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			stop()
		}
	})
	statusArgs := b97GoalWatchArgs(q, "goal-watch-status", "--launch-digest", launch.LaunchDigest)
	select {
	case <-w.done:
		var x *exec.ExitError
		if !errors.As(w.err, &x) || x.ExitCode() != cli.ExitFailed || w.out.Len() != 0 {
			t.Fatal("old live foreground observer not fenced", w.err, w.progress.text())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("old foreground observer continued after original background claim")
	}
	if got := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-status")...), "child_consumed"); got != launch {
		t.Fatal("lost ACK original locator changed")
	}
	if len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-status", "--launch-digest", "sha256:"+strings.Repeat("b", 64))...)) != 0 {
		t.Fatal("wrong launch digest admitted")
	}

	if got := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, statusArgs...), "child_consumed"); got != launch {
		t.Fatal("cold changed launch")
	}
	q.read(t, 0)
	if len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...)) != 0 {
		t.Fatal("duplicate background returned success")
	}
	if len(f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...)) != 0 {
		t.Fatal("foreground mode converted to background")
	}
	if !reflect.DeepEqual(original, g.journals(t, 1)) {
		t.Fatal("parent exit or duplicate changed original journal")
	}
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, q.criteria[0], 0, threeFixedTargets, func() {
		time.Sleep(1100 * time.Millisecond)
		q.read(t, 0)
		q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
		if !reflect.DeepEqual(f.get(t, q.tasks[1].ID).Task, q.tasks[1]) {
			t.Fatal("Workflow-only gate started B")
		}
	})
	var b app.TaskView
	deadline := time.Now().Add(30 * time.Second)
	for {
		b = f.get(t, q.tasks[1].ID)
		if b.Workflow != nil && b.Workflow.PendingApproval != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("detached actual child never produced original B Ask", b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if b.WorkflowBinding == nil || b.WorkflowBinding.GoalSequenceDigest != q.review.Original.Checkpoint.SequenceDigest || b.WorkflowBinding.ReviewedPlanDigest != q.plans[1].Digest || b.Workflow.PendingApproval.RunID == "" {
		t.Fatal("not original exact B Ask")
	}
	q.read(t, 1)
	q.assertCounts(t, 3, 2, 2, 0, 0, 0, 0, 0)
	if !reflect.DeepEqual(f.get(t, q.tasks[2].ID).Task, q.tasks[2]) || !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) {
		t.Fatal("future originals changed")
	}
	prefix := g.journals(t, 4)
	stop()
	stopped = true
	b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, statusArgs...), "stop_recorded")
	if !reflect.DeepEqual(prefix, g.journals(t, 4)) {
		t.Fatal("stop changed original in-flight B Ask/old A journals")
	}
	g.acceptWithTargets(t, b.ID, g.old, q.originalFile, q.criteria[1], 1, threeFixedTargets)
	time.Sleep(1100 * time.Millisecond)
	q.read(t, 1)
	q.assertCounts(t, 3, 2, 3, 2, 0, 0, 0, 0)
	if !reflect.DeepEqual(f.get(t, q.tasks[2].ID).Task, q.tasks[2]) || !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) {
		t.Fatal("stop allowed future C/D")
	}
	t.Log("actual initiating CLI exited/reaped before separate A human acceptance; independent child started exact original B Ask only; explicit stop preserved B and fenced C/D; no automatic approval/restart; loopback substitute")
}

func TestB97GoalWatchExpiredBeforeLaunchActualE2E(t *testing.T) {
	q := b97GoalWatchFixture(t, true)
	if wait := time.Until(q.decision.ExpiresAt); wait > 0 {
		time.Sleep(wait + 10*time.Millisecond)
	}
	original := q.g.journals(t, 1)
	if len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...)) != 0 || len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-status")...)) != 0 {
		t.Fatal("expiry created resident launch")
	}
	q.read(t, 0)
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
	if !reflect.DeepEqual(original, q.g.journals(t, 1)) {
		t.Fatal("expired launch changed original Run")
	}
	t.Log("actual original grant expired before any background launch, no child/claim/dispatch")
}

func TestB97GoalWatchLostAckOriginalConsumedActualE2E(t *testing.T) {
	q := b97GoalWatchFixture(t)
	g, f := q.g, q.g.f
	t.Setenv("YIFOLD_E2E_SIGNAL_KEY", "") // exact synthetic local file; no inherited key
	raw, e := os.ReadFile(q.reviewFile)
	if e != nil {
		t.Fatal(e)
	}
	var r app.GoalSequenceContinuationReviewV3
	if e = json.Unmarshal(raw, &r); e != nil {
		t.Fatal(e)
	}
	svc := app.Service{}
	initial := g.journals(t, 1)
	launch, e := svc.ReserveGoalWatchV1(t.Context(), g.scope, r, q.grant.GrantDigest, f.config)
	if e != nil || launch.Status != "launch_reserved" {
		t.Fatal(launch, e)
	}
	// Actual durable App consume boundary; inject only private ACK failure, not
	// artificial Run or database state. This is not a physical lost-pipe test.
	sentinel := errors.New("synthetic private ACK failure")
	acks := 0
	if _, e = svc.ServeGoalWatchV1(t.Context(), g.scope, r, q.grant.GrantDigest, launch.LaunchDigest, f.config, func(got app.GoalWatchReceiptV1) error {
		acks++
		if got.Status != "child_consumed" || got.LaunchDigest != launch.LaunchDigest {
			t.Fatal("wrong original child consume")
		}
		return sentinel
	}); !errors.Is(e, sentinel) || acks != 1 {
		t.Fatal("actual consume/ACK boundary", acks, e)
	}
	observed := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-status")...), "child_consumed")
	if observed.LaunchDigest != launch.LaunchDigest {
		t.Fatal("lost original launch ID")
	}
	if _, e = svc.ServeGoalWatchV1(t.Context(), g.scope, r, q.grant.GrantDigest, launch.LaunchDigest, f.config, func(app.GoalWatchReceiptV1) error { acks++; return nil }); e == nil || acks != 1 {
		t.Fatal("original child replay")
	}
	// Packaged internal command without inherited private FD protocol is refused.
	cmd := exec.Command(f.binary, "runtime-host", "service", "goal-watch-child-v1")
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=/opt/homebrew/bin:/usr/bin:/bin"}
	if _, e = cmd.Output(); e == nil {
		t.Fatal("standalone internal child admitted")
	}
	if !reflect.DeepEqual(initial, g.journals(t, 1)) {
		t.Fatal("lost ACK mutated initial Run")
	}
	q.read(t, 0)
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
	// Even after actual independent A acceptance, neither old nor duplicate
	// foreground/background path may reinterpret the consumed original watch.
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, q.criteria[0], 0, threeFixedTargets)
	if len(b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...)) != 0 || len(f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...)) != 0 {
		t.Fatal("lost ACK authorized replacement")
	}
	q.read(t, 0)
	q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
	b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-stop", "--launch-digest", launch.LaunchDigest, "--allow-stop-background-goal-watch")...), "stop_recorded")
	t.Log("actual immutable launch/consume survived injected private ACK failure; no watcher/no B even after independent A acceptance; original CLI cold ID recovered, no replay")
}

// B97 stopped after B and V3's earlier four-stage proof kept the foreground
// initiator alive. Here the one detached child must advance all three original
// tail items after the initiating process has exited, without any replacement.
func TestB98GoalWatchFullOriginalFourStageActualE2E(t *testing.T) {
	q := b97GoalWatchFixture(t)
	g, f := q.g, q.g.f
	original := g.journals(t, 1)
	startArgs := b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")
	launch := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, startArgs...), "child_consumed")
	// The initiating CLI has been reaped by cmd.Output. Only the exact immutable
	// launch/consume can authorize the background observer; status is not PID
	// liveness, and no replacement observer is started by this test.
	t.Cleanup(func() {
		if t.Failed() {
			b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-stop", "--launch-digest", launch.LaunchDigest, "--allow-stop-background-goal-watch")...)
		}
	})
	prefix := strings.TrimSuffix(q.grantPath, "-grant.v1")
	launchPath, consumePath, stopPath := prefix+"-background-launch.v1", prefix+"-background-consume.v1", prefix+"-background-stop.v1"
	launchPin, consumePin := q.readPin(t, launchPath), q.readPin(t, consumePath)
	observe := func(n int) {
		t.Helper()
		q.read(t, n)
		if got := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-status")...), "child_consumed"); got != launch {
			t.Fatal("original durable background launch changed", got)
		}
		for _, pin := range []struct {
			path string
			old  threePhysicalClaim
		}{{launchPath, launchPin}, {consumePath, consumePin}} {
			now := q.readPin(t, pin.path)
			if !os.SameFile(now.info, pin.old.info) || !bytes.Equal(now.raw, pin.old.raw) {
				t.Fatal("original launch/consume inode or bytes changed")
			}
		}
		if _, e := os.Lstat(stopPath); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("unrequested stop/replacement marker", e)
		}
	}
	observe(0)
	if !reflect.DeepEqual(original, g.journals(t, 1)) {
		t.Fatal("background launch changed original A Run before approval")
	}
	var rows []app.TaskView
	saved := original
	for i, candidate := range q.tasks {
		// No subsequent start/watch invocation: each next original Ask must
		// appear after the preceding independent Task acceptance.
		var pending app.TaskView
		deadline := time.Now().Add(45 * time.Second)
		for {
			pending = f.get(t, candidate.ID)
			if pending.Workflow != nil && pending.Workflow.PendingApproval != nil {
				break
			}
			if time.Now().After(deadline) || !time.Now().Before(q.decision.ExpiresAt) {
				t.Fatal("one detached original did not reach next Ask", i, pending)
			}
			time.Sleep(100 * time.Millisecond)
		}
		if pending.WorkflowBinding == nil || pending.WorkflowBinding.GoalSequenceDigest != q.review.Original.Checkpoint.SequenceDigest || pending.WorkflowBinding.ReviewedPlanDigest != q.plans[i].Digest || pending.Workflow.PendingApproval.RunID == "" {
			t.Fatal("wrong exact original Ask", i)
		}
		observe(i)
		actual := g.journals(t, 3*i+1)
		for id, old := range saved {
			if !reflect.DeepEqual(actual[id], old) {
				t.Fatal("earlier unchanged Run proof drifted", id)
			}
		}
		for j := i + 1; j < len(q.tasks); j++ {
			if !reflect.DeepEqual(f.get(t, q.tasks[j].ID).Task, q.tasks[j]) {
				t.Fatal("future original Task started before its predecessor", j)
			}
		}
		want := [8]int{}
		for j := 0; j < i; j++ {
			want[2*j], want[2*j+1] = 3, 2
		}
		want[2*i] = 2
		q.assertCounts(t, want[0], want[1], want[2], want[3], want[4], want[5], want[6], want[7])
		t.Logf("original detached stage %d exact first Ask, prior %d durable claims, same launch/consume", i+1, i)
		g.acceptWithTargets(t, candidate.ID, g.old, q.originalFile, q.criteria[i], i, threeFixedTargets, func() {
			if i < 3 {
				time.Sleep(1100 * time.Millisecond)
			}
			observe(i)
			want[2*i], want[2*i+1] = 3, 2
			q.assertCounts(t, want[0], want[1], want[2], want[3], want[4], want[5], want[6], want[7])
			for j := i + 1; j < len(q.tasks); j++ {
				if !reflect.DeepEqual(f.get(t, q.tasks[j].ID).Task, q.tasks[j]) {
					t.Fatal("Workflow-only gate dispatched future", j)
				}
			}
			saved = g.journals(t, 3*(i+1))
		})
		accepted := f.get(t, candidate.ID)
		if accepted.State != task.Completed || accepted.Completion == nil || accepted.Workflow == nil || accepted.Workflow.Verification == nil {
			t.Fatal("original child not independently completed", i)
		}
		rows = append(rows, accepted)
		if i == 0 {
			g.accepted = rows[0]
		}
	}
	finalClaims := q.read(t, 3)
	observe(3)
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	before := g.journals(t, 12)
	head := f.git(t, "rev-parse", "HEAD")
	// The parent is still a separate original aggregate decision, not any child
	// Run's success. Reuse its existing actual CLI review and cold read.
	parent := f.get(t, g.goal.ID)
	d := rows[3]
	if parent.State != task.Active || parent.GoalAggregateAcceptance != nil || parent.Completion != nil || len(b97GoalWatchInvoke(t, q, -1, startArgs...)) != 0 {
		t.Fatal("four child acceptances implicitly accepted parent or replayed watch")
	}
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("old foreground path replayed exact detached original")
	}
	reviewRaw := f.run(t, 0, "task", "review-goal-aggregate-acceptance", q.originalFile, "--integration-task", string(d.ID))
	review := twoRoundJSON[app.GoalAggregateAcceptanceReviewV1](t, reviewRaw)
	if !review.ReviewOnly || len(review.Children) != 4 || len(review.PriorLineages) != 0 || len(review.IntegrationProgramProof.Checks) != 4 ||
		review.IntegrationProgramProof.RunID != d.Workflow.Verification.ProgramRunID {
		t.Fatal("wrong independent original four-child aggregate proof")
	}
	for i, c := range review.Children {
		if c.Pin.TaskID != rows[i].ID || c.Position != i+1 || c.SequenceDigest != q.review.Original.Checkpoint.SequenceDigest || c.Review.RunID != rows[i].Completion.RunID {
			t.Fatal("wrong original detached child in aggregate", i)
		}
	}
	path := filepath.Join(filepath.Dir(q.originalFile), "background-aggregate-review.json")
	if e := os.WriteFile(path, reviewRaw, 0600); e != nil {
		t.Fatal(e)
	}
	args := []string{"task", "confirm-goal-aggregate-acceptance", path, "--expect-review-digest", review.Digest, "--accepted-at", time.Now().UTC().Format(time.RFC3339Nano), "--reason", "独立明确验收原后台四项及最终固定整合检查"}
	if out := f.run(t, cli.ExitUsage, args...); len(out) != 0 {
		t.Fatal("parent aggregate completed without separate consent")
	}
	complete := twoRoundJSON[app.TaskView](t, f.run(t, 0, append(args, "--allow-complete")...))
	if complete.ID != parent.ID || complete.State != task.Completed || complete.Revision != parent.Revision+1 || complete.Completion != nil || complete.WorkflowBinding != nil || complete.GoalAggregateAcceptance == nil {
		t.Fatal("wrong separate original parent aggregate acceptance")
	}
	cold := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, f.run(t, 0, "task", "read-goal-aggregate-acceptance", string(parent.ID), "--result-revision", goalMemoryNum(complete.Revision), "--expect-review-digest", review.Digest, "--expect-decision-digest", complete.GoalAggregateAcceptance.DecisionDigest))
	if !reflect.DeepEqual(cold.Review, review) || !reflect.DeepEqual(finalClaims, q.read(t, 3)) || !reflect.DeepEqual(before, g.journals(t, 12)) || head != f.git(t, "rev-parse", "HEAD") {
		t.Fatal("parent cold aggregate changed original child evidence or authority")
	}
	for _, row := range rows {
		if !reflect.DeepEqual(row, f.get(t, row.ID)) {
			t.Fatal("accepted child changed after explicit parent acceptance")
		}
	}
	observe(3)
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	t.Log("Initiating CLI reaped before any independent A acceptance; one original detached launch/consume and three original tail claims kept identical through B/C/D separate tool/Workflow/Task gates, 20 total synthetic physical requests, 12 original distinct Runs, separate parent acceptance and stable cold original aggregate; no new watcher, auto approval or real model.")
}

func b99TakeoverArgs(q *boundedGoalFixtureV3, launch b97GoalWatchReceipt, consent bool) []string {
	args := b97GoalWatchArgs(q, "goal-watch-takeover", "--launch-digest", launch.LaunchDigest)
	if consent {
		args = append(args, "--allow-stopped-goal-watch-takeover")
	}
	return args
}

func b99TakeoverWatch(t *testing.T, q *boundedGoalFixtureV3, launch b97GoalWatchReceipt) *boundedWatchProcessV3 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	for _, row := range q.tasks[1:3] {
		w.progress.ready[row.ID] = make(chan struct{})
	}
	w.cmd = q.g.f.command(ctx, b99TakeoverArgs(q, launch, true)...)
	clean := make([]string, 0, len(w.cmd.Env))
	for _, v := range w.cmd.Env {
		if !strings.HasPrefix(v, "YIFOLD_E2E_SIGNAL_KEY=") {
			clean = append(clean, v)
		}
	}
	w.cmd.Env = clean
	w.cmd.Stdout, w.cmd.Stderr = &w.out, w.progress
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
			t.Error("own foreground takeover process did not exit")
		}
	})
	return w
}

func TestB99StoppedGoalWatchTakeoverActualE2E(t *testing.T) {
	q := b97GoalWatchFixture(t)
	g, f := q.g, q.g.f
	launch := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...), "child_consumed")
	stop := b97GoalWatchArgs(q, "goal-watch-stop", "--launch-digest", launch.LaunchDigest, "--allow-stop-background-goal-watch")
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			b97GoalWatchInvoke(t, q, 0, stop...)
		}
	})
	prefix := strings.TrimSuffix(q.grantPath, "-grant.v1")
	takeoverPath := prefix + "-background-takeover.v1"
	neverTaken := func() {
		t.Helper()
		if _, e := os.Lstat(takeoverPath); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("unconfirmed or forbidden takeover consumed original slot", e)
		}
	}
	neverTaken()
	q.read(t, 0)
	if out := b97GoalWatchInvoke(t, q, -1, b99TakeoverArgs(q, launch, true)...); len(out) != 0 {
		t.Fatal("original observer not stopped")
	}
	neverTaken()
	b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, stop...), "stop_recorded")
	stopped = true
	if out := b97GoalWatchInvoke(t, q, -1, b99TakeoverArgs(q, launch, true)...); len(out) != 0 {
		t.Fatal("original A not independently accepted")
	}
	neverTaken()
	original := g.journals(t, 1)
	if len(original) != 1 {
		t.Fatal("unexpected original first Run")
	}
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
	// No process-liveness assertion: old child may still be polling, and
	// the durable stop alone fences it before the old shared claim boundary.
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, q.criteria[0], 0, threeFixedTargets)
	time.Sleep(1100 * time.Millisecond)
	q.read(t, 0)
	q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
	before := g.journals(t, 3)
	originalMarkers := map[string]threePhysicalClaim{}
	for _, kind := range []string{"launch", "consume", "stop"} {
		path := prefix + "-background-" + kind + ".v1"
		originalMarkers[path] = q.readPin(t, path)
	}
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("old ordinary foreground ignored background stop")
	}
	if out := b97GoalWatchInvoke(t, q, -1, b99TakeoverArgs(q, launch, false)...); len(out) != 0 {
		t.Fatal("missing explicit takeover consent")
	}
	wrong := launch
	wrong.LaunchDigest = "sha256:" + strings.Repeat("d", 64)
	if out := b97GoalWatchInvoke(t, q, -1, b99TakeoverArgs(q, wrong, true)...); len(out) != 0 {
		t.Fatal("wrong original launch")
	}
	neverTaken()
	if !reflect.DeepEqual(before, g.journals(t, 3)) {
		t.Fatal("invalid takeover changed original history")
	}
	w := b99TakeoverWatch(t, q, launch)
	w.wait(t, q.tasks[1].ID) // actual old baseline exits before waiting here
	if _, e := os.Lstat(takeoverPath); e != nil {
		t.Fatal("actual takeover returned without new durable slot", e)
	}
	pin := q.readPin(t, takeoverPath)
	type coldView struct {
		b97GoalWatchReceipt
		TakeoverDigest string `json:"takeover_digest"`
	}
	cold := func(n int) {
		t.Helper()
		receipt := twoRoundJSON[coldView](t, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-status")...))
		if receipt.Status != "stop_recorded" || receipt.LaunchDigest != launch.LaunchDigest || receipt.GrantDigest != launch.GrantDigest || receipt.ReviewDigest != launch.ReviewDigest || !receipt.ExpiresAt.Equal(launch.ExpiresAt) || !contract.ValidEvidenceDigest(receipt.TakeoverDigest) {
			t.Fatal("cold exact old stop and new recorded takeover facts", receipt)
		}
		q.read(t, n)
		for path, old := range originalMarkers {
			p := q.readPin(t, path)
			if !os.SameFile(p.info, old.info) || !bytes.Equal(p.raw, old.raw) {
				t.Fatal("old durable marker changed", path)
			}
		}
		p := q.readPin(t, takeoverPath)
		if !os.SameFile(p.info, pin.info) || !bytes.Equal(p.raw, pin.raw) {
			t.Fatal("foreground takeover marker changed")
		}
	}
	cold(1)
	if got := f.get(t, q.tasks[1].ID); got.Workflow == nil || got.Workflow.PendingApproval == nil || got.WorkflowBinding == nil || got.WorkflowBinding.GoalSequenceDigest != q.review.Original.Checkpoint.SequenceDigest {
		t.Fatal("not exact original B Ask")
	}
	q.assertCounts(t, 3, 2, 2, 0, 0, 0, 0, 0)
	if out := b97GoalWatchInvoke(t, q, -1, b99TakeoverArgs(q, launch, true)...); len(out) != 0 {
		t.Fatal("second foreground takeover admitted")
	}
	if out := b97GoalWatchInvoke(t, q, -1, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...); len(out) != 0 {
		t.Fatal("old detached launch restarted")
	}
	for i := 1; i < len(q.tasks); i++ {
		if i == 2 {
			w.wait(t, q.tasks[i].ID)
		}
		if i == 3 {
			returned := w.final(t)
			if !reflect.DeepEqual(returned, f.get(t, q.tasks[i].ID)) {
				t.Fatal("wrong exact original D Ask")
			}
		}
		cold(i)
		for j := i + 1; j < len(q.tasks); j++ {
			if !reflect.DeepEqual(f.get(t, q.tasks[j].ID).Task, q.tasks[j]) {
				t.Fatal("future original Task changed before current independent gate", j)
			}
		}
		g.acceptWithTargets(t, q.tasks[i].ID, g.old, q.originalFile, q.criteria[i], i, threeFixedTargets, func() {
			if i < 3 {
				time.Sleep(1100 * time.Millisecond)
				w.still(t)
			}
			cold(i)
			for j := i + 1; j < len(q.tasks); j++ {
				if !reflect.DeepEqual(f.get(t, q.tasks[j].ID).Task, q.tasks[j]) {
					t.Fatal("Workflow-only approval dispatched next original", j)
				}
			}
		})
	}
	cold(3)
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	all := g.journals(t, 12)
	for id, prior := range before {
		if !reflect.DeepEqual(all[id], prior) {
			t.Fatal("original accepted A history changed", id)
		}
	}
	if f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("takeover implicitly accepted parent")
	}
	t.Log("Actual detached parent reaped; explicit original stop fences old observer regardless of liveness; accepted A then one foreground handoff under same V3 grant, 20 physical synthetic requests/12 original Runs, no restart, no automatic approvals or parent acceptance.")
}

func TestB99StoppedGoalWatchTakeoverRejectsOriginalClaimActualE2E(t *testing.T) {
	fault := &boundedMiddleFaultV3{}
	q := newBoundedGoalFourFixtureV3(t, fault)
	q.grantActual(t)
	b97GoalWatchCredential(t)
	g, f := q.g, q.g.f
	launch := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...), "child_consumed")
	stop := b97GoalWatchArgs(q, "goal-watch-stop", "--launch-digest", launch.LaunchDigest, "--allow-stop-background-goal-watch")
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, q.criteria[0], 0, threeFixedTargets)
	wait := time.Now().Add(30 * time.Second)
	for {
		b := f.get(t, q.tasks[1].ID)
		if b.Workflow != nil && b.Workflow.PendingApproval != nil {
			break
		}
		if time.Now().After(wait) {
			t.Fatal("actual original B Ask missing")
		}
		time.Sleep(100 * time.Millisecond)
	}
	q.read(t, 1)
	g.acceptWithTargets(t, q.tasks[1].ID, g.old, q.originalFile, q.criteria[1], 1, threeFixedTargets)
	select {
	case <-fault.arrived:
	case <-time.After(30 * time.Second):
		t.Fatal("actual original detached C physical request not observed")
	}
	c := f.get(t, q.tasks[2].ID)
	if c.Workflow == nil || c.WorkflowBinding == nil || !c.WorkflowBinding.Attached || c.Workflow.PendingApproval != nil || len(c.Workflow.Steps) == 0 || c.Workflow.Steps[0].RunID == "" {
		t.Fatal("original actual in-flight C identity missing", c)
	}
	q.read(t, 2)
	journals := g.journals(t, 7)
	inflight := journals[c.Workflow.Steps[0].RunID]
	if len(inflight) == 0 || inflight[len(inflight)-1].Type != domain.EventModelRequestStarted || fault.total.Load() != 11 || fault.unknown.Load() != 1 {
		t.Fatal("actual incomplete C request missing")
	}
	takeover := b99TakeoverArgs(q, launch, true)
	if out := b97GoalWatchInvoke(t, q, -1, takeover...); len(out) != 0 {
		t.Fatal("in-flight unknown original claim admitted")
	}
	if !reflect.DeepEqual(journals, g.journals(t, 7)) || fault.total.Load() != 11 || fault.unknown.Load() != 1 {
		t.Fatal("in-flight original unknown changed or duplicate send")
	}
	// Release only our own synthetic HTTP handler without a model response.
	// Never find or kill an unknown detached OS PID. The original request may
	// now record an error; the original shared claim is not a retry token.
	select {
	case fault.release <- struct{}{}:
	case <-time.After(3 * time.Second):
		t.Fatal("own synthetic request no longer blocked before release")
	}
	// Read-only probe of the original workspace lease before explicit stop,
	// without resending any original command or model request.
	paths, e := filepath.Glob(filepath.Join(f.state, "workspaces", "*", "run.lock"))
	if e != nil || len(paths) != 1 {
		t.Fatal("original workspace lease missing", e)
	}
	info, e := os.Lstat(paths[0])
	if e != nil {
		t.Fatal(e)
	}
	wait = time.Now().Add(30 * time.Second)
	for {
		held, e := lock.AcquireExistingPinned(paths[0], info)
		if e == nil {
			if e = held.Release(); e != nil {
				t.Fatal(e)
			}
			break
		}
		if !errors.Is(e, lock.ErrHeld) || time.Now().After(wait) {
			t.Fatal("original workspace lease not available after synthetic failure", e)
		}
		time.Sleep(100 * time.Millisecond)
	}
	b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, stop...), "stop_recorded")
	before := g.journals(t, 7)
	if out := b97GoalWatchInvoke(t, q, -1, takeover...); len(out) != 0 {
		t.Fatal("previously claimed original tail admitted after durable stop")
	}
	if _, e = os.Lstat(strings.TrimSuffix(q.grantPath, "-grant.v1") + "-background-takeover.v1"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("claimed original tail consumed new takeover proof", e)
	}
	if !reflect.DeepEqual(before, g.journals(t, 7)) || !reflect.DeepEqual(q.tasks[3], f.get(t, q.tasks[3].ID).Task) || fault.total.Load() != 11 || fault.unknown.Load() != 1 {
		t.Fatal("old stopped claim re-dispatched or changed future D")
	}
	q.read(t, 2)
	t.Log("One original detached C physically withheld request with durable ModelRequestStarted, no change or repeat through takeover attempt; release only own synthetic handler, original explicit stop, already claimed tail cannot take over, no D request or new slot. No detached PID kill.")
}

func TestB99StoppedGoalWatchTakeoverRejectsPreparedOrExpiredActualE2E(t *testing.T) {
	for _, expiry := range []bool{false, true} {
		name := "prepared"
		if expiry {
			name = "expired"
		}
		t.Run(name, func(t *testing.T) {
			q := b97GoalWatchFixture(t, expiry)
			g, f := q.g, q.g.f
			launch := b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-start", "--allow-background-goal-watch")...), "child_consumed")
			b97GoalWatchCheck(t, q, b97GoalWatchInvoke(t, q, 0, b97GoalWatchArgs(q, "goal-watch-stop", "--launch-digest", launch.LaunchDigest, "--allow-stop-background-goal-watch")...), "stop_recorded")
			g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, q.criteria[0], 0, threeFixedTargets)
			if expiry {
				if wait := time.Until(q.decision.ExpiresAt); wait > 0 {
					time.Sleep(wait + 10*time.Millisecond)
				}
			} else {
				f.run(t, 0, "task", "prepare-goal-next", q.originalFile, "--task-id", string(g.b.ID), "--sequence-digest", q.review.Original.Checkpoint.SequenceDigest, "--plan-digest", q.plans[1].Digest, "--config-fingerprint", q.review.Tail[0].Admission.ConfigFingerprint)
				b := f.get(t, g.b.ID)
				if b.WorkflowBinding == nil || b.WorkflowBinding.Attached || b.Workflow != nil {
					t.Fatal("actual independently prepared B fixture absent", b)
				}
			}
			before, b := g.journals(t, 3), f.get(t, g.b.ID)
			if out := b97GoalWatchInvoke(t, q, -1, b99TakeoverArgs(q, launch, true)...); len(out) != 0 {
				t.Fatal("prepared or expired original admitted")
			}
			if _, e := os.Lstat(strings.TrimSuffix(q.grantPath, "-grant.v1") + "-background-takeover.v1"); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("precondition rejection created takeover record", e)
			}
			q.read(t, 0)
			q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
			if !reflect.DeepEqual(before, g.journals(t, 3)) || !reflect.DeepEqual(b, f.get(t, b.ID)) {
				t.Fatal("precondition failure modified original")
			}
		})
	}
}
