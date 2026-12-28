//go:build e2e && (darwin || linux)

// Real explicit front observer waits for original A's separate task acceptance.
// The CLI processes, Git, Go and immutable receipts are actual; the provider is
// strictly an existing isolated loopback substitute, never a real model.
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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

const waitProgressV1 = "waiting for exact source Task acceptance within the original grant window"

type deferredWaitProgress struct {
	buf   bytes.Buffer
	ready chan struct{}
	once  sync.Once
}

func (p *deferredWaitProgress) Write(v []byte) (int, error) {
	n, e := p.buf.Write(v)
	if bytes.Contains(p.buf.Bytes(), []byte(waitProgressV1)) {
		p.once.Do(func() { close(p.ready) })
	}
	return n, e
}

func (p *deferredWaitProgress) String() string { return p.buf.String() }

type deferredWaitProcess struct {
	cmd      *exec.Cmd
	out      bytes.Buffer
	progress deferredWaitProgress
	exited   chan struct{}
	err      error
}

func startDeferredWaitProcess(t *testing.T, q *deferredGoalFixture, fixture taskCLI) *deferredWaitProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	p := &deferredWaitProcess{progress: deferredWaitProgress{ready: make(chan struct{})}, exited: make(chan struct{})}
	p.cmd = fixture.command(ctx, q.commandArgs("wait-deferred-goal-continuation", false)...)
	p.cmd.Stdout = &p.out
	p.cmd.Stderr = &p.progress
	if e := p.cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	go func() { p.err = p.cmd.Wait(); close(p.exited) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-p.exited:
		case <-time.After(5 * time.Second):
			t.Error("owned waiter did not exit")
		}
	})
	select {
	case <-p.progress.ready:
	case <-p.exited:
		t.Fatalf("actual waiter exited before observed original pending A: %v %s", p.err, p.progress.String())
	case <-time.After(10 * time.Second):
		t.Fatal("actual waiter did not confirm original pending A")
	}
	p.assertWaiting(t)
	return p
}
func (p *deferredWaitProcess) assertWaiting(t *testing.T) {
	t.Helper()
	select {
	case <-p.exited:
		t.Fatalf("waiter ended before original Task acceptance: %v %s", p.err, p.progress.String())
	default:
	}
}
func (p *deferredWaitProcess) result(t *testing.T) (int, []byte, string) {
	t.Helper()
	select {
	case <-p.exited:
	case <-time.After(45 * time.Second):
		t.Fatal("owned waiter did not finish")
	}
	code := cli.ExitOK
	if p.err != nil {
		var exit *exec.ExitError
		if !errors.As(p.err, &exit) {
			t.Fatal(p.err)
		}
		code = exit.ExitCode()
	}
	return code, bytes.Clone(p.out.Bytes()), p.progress.String()
}
func assertDeferredWaitStopped(t *testing.T, p *deferredWaitProcess, want int) {
	t.Helper()
	code, out, stderr := p.result(t)
	if code != want || len(out) != 0 || !strings.Contains(stderr, "read-deferred-goal-continuation") {
		t.Fatal("wait stop disclosed partial result or lacked original cold locator", code, stderr)
	}
}

func TestDeferredGoalContinuationWaitV1ActualAcrossManualAcceptance(t *testing.T) {
	q := prepareDeferredGoal(t, false)
	g := q.g
	// Two explicitly started read-only observers select the same durable grant;
	// they cannot create two dispatches. Only one original B may win.
	p1 := startDeferredWaitProcess(t, q, g.f.taskCLI)
	p2 := startDeferredWaitProcess(t, q, g.f.taskCLI)
	q.assertGrantOnly(t)
	g.assertCalls(t, 2, 0, 0, 0)
	g.accept(t, g.a.ID, g.old, q.path, "double", 0, func() {
		// The existing helper has now performed the actual independent
		// Workflow human gate, but has not yet issued the exact Task complete.
		time.Sleep(1100 * time.Millisecond)
		p1.assertWaiting(t)
		p2.assertWaiting(t)
		q.assertGrantOnly(t)
		g.assertCalls(t, 3, 2, 0, 0)
		// All original A journals are already terminal here; capture before
		// another process can create the original authorized B worker.
		g.initialSourceRuns = g.journals(t, 3)
	})
	g.accepted = g.f.get(t, g.a.ID)
	if g.accepted.Revision != q.beforeA.Revision+1 || g.accepted.Completion == nil {
		t.Fatal("missing original Task acceptance")
	}
	winners := 0
	var pending app.TaskView
	for _, p := range []*deferredWaitProcess{p1, p2} {
		code, out, stderr := p.result(t)
		switch code {
		case cli.ExitApproval:
			winners++
			pending = twoRoundJSON[app.TaskView](t, out)
		case cli.ExitFailed:
			if len(out) != 0 || !strings.Contains(stderr, "read-deferred-goal-continuation") {
				t.Fatal("loser not closed", code, stderr)
			}
		default:
			t.Fatal("unexpected waiter outcome", code, stderr)
		}
	}
	if winners != 1 || pending.ID != g.b.ID || pending.Workflow == nil || pending.Workflow.PendingApproval == nil {
		t.Fatal("expected exactly one same original B pending", winners)
	}
	g.assertCalls(t, 3, 2, 2, 0)
	cold := q.coldAttempt(t)
	if !reflect.DeepEqual(*cold.Current, pending) {
		t.Fatal("waiter returned different original pending B")
	}
	g.unchangedSource(t, 4)
	current, e := json.Marshal(cold.DerivedReview.Next)
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(t.TempDir(), "original-next.json")
	if e = os.WriteFile(file, current, 0600); e != nil {
		t.Fatal(e)
	}
	g.accept(t, g.b.ID, current, file, "triple", 1)
	g.assertCalls(t, 3, 2, 3, 2)
	g.unchangedSource(t, 6)
	final := q.coldAttempt(t)
	if final.Current.State != task.Completed || g.f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("local completion promoted parent goal")
	}
	coverage, e := (app.Service{}).ReadGoalHandoffInspection(t.Context(), g.scope, current)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 2 || coverage.Coverage.UncoveredRequiredCriteria != 1 {
		t.Fatal("wrong parent coverage", e)
	}
	t.Log("Two actual foreground observers, same original grant, exactly one automatic B first dispatch after exact A Task acceptance; 10 physical local substitutes, 6 fixed Go commands, 8 explicit tool approvals, original A unchanged")
}

func TestDeferredGoalContinuationWaitV1ExplicitStopAndConfigurationDrift(t *testing.T) {
	q := prepareDeferredGoal(t, false)
	g := q.g
	cancelWatcher := startDeferredWaitProcess(t, q, g.f.taskCLI)
	// Independent explicit config path starts with the same effective frozen
	// config. Only this waiter copy drifts; the user's original A accepts
	// with unchanged actual original fixture config.
	f := g.f.taskCLI
	raw, e := os.ReadFile(f.config)
	if e != nil {
		t.Fatal(e)
	}
	f.config = filepath.Join(filepath.Dir(f.config), "waiter-synthetic-config.yaml")
	if e = os.WriteFile(f.config, raw, 0600); e != nil {
		t.Fatal(e)
	}
	copied, e := config.Load(f.config, config.Overrides{})
	if e != nil || copied.Fingerprint() != g.scope.Config.Fingerprint() {
		t.Fatal("wrong explicit config fixture", e)
	}
	driftWatcher := startDeferredWaitProcess(t, q, f)
	// Signal only our actually started child, after its own verified wait.
	if e = cancelWatcher.cmd.Process.Signal(os.Interrupt); e != nil {
		t.Fatal(e)
	}
	assertDeferredWaitStopped(t, cancelWatcher, cli.ExitCancelled)
	q.assertGrantOnly(t)
	if bytes.Count(raw, []byte("  exec: ask\n")) != 1 {
		t.Fatal("wrong config fixture")
	}
	if e = os.WriteFile(f.config, bytes.Replace(raw, []byte("  exec: ask\n"), []byte("  exec: allow\n"), 1), 0600); e != nil {
		t.Fatal(e)
	}
	changed, e := config.Load(f.config, config.Overrides{})
	if e != nil || changed.Fingerprint() == copied.Fingerprint() {
		t.Fatal("configuration drift not real", e)
	}
	q.acceptA(t)
	// Existing CLI exitFor(ErrConfigDrift) is ExitUsage; it is not a second dispatch.
	assertDeferredWaitStopped(t, driftWatcher, cli.ExitUsage)
	q.assertGrantOnly(t)
	g.assertCalls(t, 3, 2, 0, 0)
	g.unchangedSource(t, 3)
	t.Log("actual own SIGINT and changed explicit configuration independently end the waiting window without any B request or original grant consumption")
}

func TestDeferredGoalContinuationWaitV1OriginalExpiry(t *testing.T) {
	q := prepareDeferredGoal(t, true)
	g := q.g
	p := startDeferredWaitProcess(t, q, g.f.taskCLI)
	assertDeferredWaitStopped(t, p, cli.ExitFailed)
	if time.Now().Before(q.decision.ExpiresAt) {
		t.Fatal("original finite wait ended prematurely")
	}
	q.assertGrantOnly(t)
	g.assertCalls(t, 2, 0, 0, 0)
	if !reflect.DeepEqual(g.f.get(t, g.a.ID), q.beforeA) || len(g.journals(t, 1)) != 1 {
		t.Fatal("expiry changed original A")
	}
	t.Log("actual foreground wait expires at original grant deadline; no A autoapproval, no B, no renewal")
}

func TestDeferredGoalContinuationWaitV1UnknownNoRetry(t *testing.T) {
	q := prepareDeferredGoal(t, false)
	g := q.g
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	ready := make(chan struct{})
	finished := make(chan error, 1)
	var builds atomic.Int32
	sentinel := errors.New("synthetic original B provider assembly stopped before first request")
	svc := app.Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		builds.Add(1)
		if c.Provider.BaseURL != g.scope.Config.Provider.BaseURL || c.Provider.Model != g.scope.Config.Provider.Model || c.Provider.APIKeyEnv != g.scope.Config.Provider.APIKeyEnv {
			return nil, errors.New("wrong frozen synthetic provider endpoint/model/key-name")
		}
		return nil, sentinel
	}}
	go func() {
		_, e := svc.WaitDeferredGoalContinuationV1(ctx, g.scope, q.review, q.grant.GrantDigest, app.GoalDeferredContinuationWaitOptionsV1{OnWaiting: func() { close(ready) }})
		finished <- e
	}()
	select {
	case <-ready:
	case e := <-finished:
		t.Fatal("waiter ended before original A", e)
	case <-time.After(10 * time.Second):
		t.Fatal("waiting not verified")
	}
	if builds.Load() != 0 {
		t.Fatal("constructed provider while waiting")
	}
	q.acceptA(t)
	select {
	case e := <-finished:
		if !errors.Is(e, sentinel) || builds.Load() != 1 {
			t.Fatal("unknown not exact original attempt", e, builds.Load())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("wait did not return unknown")
	}
	cold := q.coldAttempt(t)
	if cold.Current.Workflow == nil || cold.Current.Workflow.Sequence != 1 || cold.Current.Completion != nil {
		t.Fatal("original unknown boundary changed")
	}
	for _, step := range cold.Current.Workflow.Steps {
		if step.RunID != "" || len(step.Attempts) != 0 {
			t.Fatal("unexpected original B run or step")
		}
	}
	if out := g.f.run(t, cli.ExitFailed, q.commandArgs("wait-deferred-goal-continuation", false)...); len(out) != 0 {
		t.Fatal("unknown replay returned new result")
	}
	if !reflect.DeepEqual(q.coldAttempt(t), cold) || builds.Load() != 1 {
		t.Fatal("unknown attempt changed")
	}
	g.assertCalls(t, 3, 2, 0, 0)
	g.unchangedSource(t, 3)
	t.Log("actual wait reached one original provider assembly failure after immutable advance, no B physical request/Run/Step; later waiter refuses and cold original exact")
}
