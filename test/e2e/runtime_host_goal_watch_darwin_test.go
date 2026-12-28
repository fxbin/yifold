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
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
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
	return q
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
