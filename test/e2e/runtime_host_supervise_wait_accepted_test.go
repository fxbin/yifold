//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type b100SupervisorFixture struct {
	g        *goalContinuationFixture
	prepared [2]app.TaskView
	probes   *atomic.Int32
	timeout  string
}

type b100SupervisorFault struct {
	arrived, release chan struct{}
	calls            atomic.Int32
}

func newB100SupervisorFixture(t *testing.T, faults ...*b100SupervisorFault) *b100SupervisorFixture {
	t.Helper()
	// Only reuse the existing two independent code-target fixture; no Goal is
	// created or bound. Add actual local admission roundtrip before preparing.
	g := newGoalRefactorScope(t, false)
	f := g.f
	target, e := url.Parse(g.scope.Config.Provider.BaseURL)
	if e != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.User != nil || target.Path != "" {
		t.Fatal("strict synthetic loopback original", e)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = &http.Transport{Proxy: nil}
	probes := &atomic.Int32{}
	var fault *b100SupervisorFault
	if len(faults) == 1 {
		fault = faults[0]
		fault.arrived = make(chan struct{})
		fault.release = make(chan struct{})
	}
	if len(faults) > 1 {
		t.Fatal("invalid synthetic fault fixture")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		_ = r.Body.Close()
		if e != nil || r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" {
			t.Error("unexpected synthetic supervisor wire")
			w.WriteHeader(400)
			return
		}
		var wire struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []ports.Message
		}
		if json.Unmarshal(raw, &wire) != nil {
			w.WriteHeader(400)
			return
		}
		if len(wire.Tools) == 1 && wire.Tools[0].Function.Name == "contract_probe" {
			switch probes.Add(1) {
			case 1:
				b87Stream(w, &ports.ToolCall{ID: "probe-id", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
			case 2:
				b87Stream(w, nil, "ok")
			default:
				t.Error("unexpected admission probe replay")
				w.WriteHeader(400)
			}
			return
		}
		if fault != nil && len(wire.Messages) > 0 {
			last := wire.Messages[len(wire.Messages)-1]
			isA := false
			for _, m := range wire.Messages {
				isA = isA || (m.Role == "user" && strings.Contains(m.Content, "Double"))
			}
			if isA && last.Role == "tool" && strings.Contains(last.Content, "before_hash") && strings.Contains(last.Content, "after_hash") {
				if fault.calls.Add(1) != 1 {
					t.Error("unexpected original unknown request repeat")
					w.WriteHeader(400)
					return
				}
				close(fault.arrived)
				select {
				case <-r.Context().Done():
				case <-fault.release:
				}
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		r.ContentLength = int64(len(raw))
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		if fault != nil {
			close(fault.release)
		}
		server.Close()
		proxy.Transport.(*http.Transport).CloseIdleConnections()
	})
	raw, e := os.ReadFile(f.config)
	if e != nil || bytes.Count(raw, []byte(target.String())) != 1 || bytes.Count(raw, []byte("admission: optional")) != 1 {
		t.Fatal("wrong synthetic fixture config", e)
	}
	raw = bytes.Replace(raw, []byte(target.String()), []byte(server.URL), 1)
	raw = bytes.Replace(raw, []byte("admission: optional"), []byte("admission: required"), 1)
	if e = os.WriteFile(f.config, raw, 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(f.config, config.Overrides{})
	if e != nil || cfg.Provider.Admission != config.ProviderAdmissionRequired || cfg.Provider.BaseURL != server.URL {
		t.Fatal("actual explicit provider config", e)
	}
	g.scope.Config = cfg
	svc := app.Service{}
	probe, e := svc.CheckProvider(t.Context(), app.CheckProviderOptions{Config: cfg, Workspace: f.workspace, StateDir: f.state, ProbeTools: true})
	if e != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || probes.Load() != 2 {
		t.Fatal("actual local required admission", probe, e)
	}
	if _, e = svc.ConfirmProviderAdmission(t.Context(), app.ConfirmProviderAdmissionOptions{Workspace: f.workspace, StateDir: f.state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "explicit isolated synthetic supervisor admission"}); e != nil {
		t.Fatal(e)
	}
	q := &b100SupervisorFixture{g: g, probes: probes, timeout: "2m"}
	for i, goal := range []string{"将 Double 原等价加法实现重构为乘法", "将 Triple 原等价加法实现重构为乘法"} {
		name := []string{"double", "triple"}[i]
		created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goal, "--accept", goal+" 且对正数零负数正确", "--criterion-id", name, "--check", name+"-test"))
		id := string(created.ID)
		plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", "1", "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
		anchor := []string{id, "--task-revision", "1", "--definition-revision", goalMemoryNum(saved.Revision), "--plan-digest", plan.Digest}
		ad := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
		f.run(t, 0, append(append([]string{"task", "prepare-reviewed-plan"}, anchor...), "--config-fingerprint", ad.ConfigFingerprint)...)
		v := f.get(t, created.ID)
		if v.State != task.Active || v.WorkflowBinding == nil || v.WorkflowBinding.Attached || v.WorkflowBinding.GoalSequenceDigest != "" || v.Workflow != nil || v.Completion != nil || ad.MaxModelRequests != 5 {
			t.Fatal("not original independent prepared Task", v)
		}
		q.prepared[i] = v
	}
	g.journals(t, 0)
	q.count(t, 0, 0, 0, 0)
	return q
}
func (q *b100SupervisorFixture) count(t *testing.T, a, ar, b, br int) {
	t.Helper()
	if got := q.g.f.counts(); got != (twoRoundProviderCounts{DoubleWorker: a, DoubleReview: ar, TripleWorker: b, TripleReview: br}) || q.probes.Load() != 2 {
		t.Fatal("unexpected actual independent physical requests", got, q.probes.Load())
	}
}
func (q *b100SupervisorFixture) args(extra ...string) []string {
	f := q.g.f
	a := []string{"runtime-host", "service", "supervise", "--workspace", f.workspace, "--state-dir", f.state, "--config", f.config, "--timeout", q.timeout}
	for _, v := range q.prepared {
		b := v.WorkflowBinding
		a = append(a, "--task", fmt.Sprintf("%s:%d:%s:%d", v.ID, v.Revision, b.WorkflowID, b.DefinitionRevision))
	}
	return append(a, extra...)
}
func (q *b100SupervisorFixture) command(ctx context.Context, extra ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, q.g.f.binary, q.args(extra...)...)
	c.Env = append(os.Environ(), "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
	return c
}
func (q *b100SupervisorFixture) waiting(t *testing.T, i int) app.TaskView {
	t.Helper()
	f := q.g.f
	v := f.get(t, q.prepared[i].ID)
	if v.Workflow == nil || v.Workflow.PendingApproval == nil || v.WorkflowBinding == nil || !v.WorkflowBinding.Attached || v.WorkflowBinding.WorkflowID != q.prepared[i].WorkflowBinding.WorkflowID || v.WorkflowBinding.GoalSequenceDigest != "" || v.Workflow.PendingApproval.RunID == "" || v.Workflow.PendingApproval.OperationID == "" || v.Workflow.PendingApproval.Fingerprint == "" {
		t.Fatal("missing original exact Ask", v)
	}
	return v
}
func TestB100SupervisorLegacyStopsAtAskActualE2E(t *testing.T) {
	q := newB100SupervisorFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	pre, e := q.command(ctx, "--check-only").CombinedOutput()
	if e != nil || !bytes.Contains(pre, []byte("Preflight passed")) || !bytes.Contains(pre, []byte("request limit 5")) {
		t.Fatal("actual whole batch read-only preflight", e, string(pre))
	}
	q.count(t, 0, 0, 0, 0)
	q.g.journals(t, 0)
	out, e := q.command(ctx).CombinedOutput()
	var x *exec.ExitError
	if !errors.As(e, &x) || x.ExitCode() != cli.ExitFailed || !bytes.Contains(out, []byte("requires_readback")) {
		t.Fatal("legacy actual supervisor behavior", e, string(out))
	}
	q.waiting(t, 0)
	if !reflect.DeepEqual(q.prepared[1], q.g.f.get(t, q.prepared[1].ID)) {
		t.Fatal("old supervisor progressed B despite A Ask")
	}
	q.count(t, 2, 0, 0, 0)
	q.g.journals(t, 1)
	t.Log("Actual old fixed-list supervisor first durable A Ask, returns requires_readback and exits; original B remains prepared untouched. No second start or synthetic failure.")
}

func (q *b100SupervisorFixture) approveAndAccept(t *testing.T, i int, afterWorkflow func()) {
	t.Helper()
	g, f := q.g, q.g.f
	id := q.prepared[i].ID
	name := []string{"double", "triple"}[i]
	targets := []string{"./double", "./triple", "./..."}
	worker := q.waiting(t, i).Workflow.PendingApproval.RunID
	var program domain.RunID
	seen := map[domain.OperationID]bool{}
	for j := 0; j <= len(targets); j++ {
		v := f.get(t, id)
		p := v.Workflow.PendingApproval
		if p == nil || seen[p.OperationID] {
			t.Fatal("original independent repeated/missing Ask", j)
		}
		seen[p.OperationID] = true
		if j == 1 {
			program = p.RunID
		}
		if j > 0 && p.RunID != program {
			t.Fatal("independent Program identity")
		}
		expect := cli.ExitApproval
		if j == len(targets) {
			expect = cli.ExitOK
		}
		f.approve(t, v, expect)
	}
	v := f.get(t, id)
	w := v.Workflow
	if v.State != task.Active || v.Completion != nil || w == nil || w.Finished || w.Phase != "waiting_human" || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Verification.WorkerRunID != worker || w.Verification.ProgramRunID != program || w.Verification.ReviewRunID == worker || w.Verification.ReviewRunID == program {
		t.Fatal("original explicit Workflow gate missing")
	}
	refactorProgramJournal(t, f, g.scope.Config, program, targets)
	head := f.commitChild(t, name)
	delivered := twoRoundJSON[app.TaskDeliveryCheck](t, f.run(t, 0, "task", "delivery-check", string(id), "--head", head, "--expect-seq", goalMemoryNum(w.Sequence)))
	if delivered.WorkerRunID != worker || delivered.ProgramRunID != program || delivered.ReviewRunID != w.Verification.ReviewRunID || delivered.Head != head {
		t.Fatal("exact independent Git delivery missing")
	}
	f.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", goalMemoryNum(v.Revision), "--run", string(w.Verification.ReviewRunID))
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", goalMemoryNum(w.Sequence), "--reason", "explicit independent original workflow review")
	current := f.get(t, id)
	if current.State != task.Active || current.Revision != v.Revision || current.Completion != nil || !current.Workflow.Finished {
		t.Fatal("Workflow acceptance substituted for independent Task")
	}
	afterWorkflow()
	f.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", goalMemoryNum(v.Revision), "--run", string(worker))
	f.run(t, 0, "task", "complete", string(id), "--revision", goalMemoryNum(v.Revision), "--run", string(w.Verification.ReviewRunID))
	done := f.get(t, id)
	if done.State != task.Completed || done.Revision != v.Revision+1 || done.Completion == nil || done.Completion.RunID != w.Verification.ReviewRunID {
		t.Fatal("exact independent historical Task accepted proof missing")
	}
}
func TestB100SupervisorWaitAcceptedActualE2E(t *testing.T) {
	q := newB100SupervisorFixture(t)
	g, f := q.g, q.g.f
	preview, e := q.command(t.Context(), "--check-only", "--wait-accepted").CombinedOutput()
	if e != nil || !bytes.Contains(preview, []byte("Preflight passed")) {
		t.Fatal("new read-only preflight", e, string(preview))
	}
	q.count(t, 0, 0, 0, 0)
	g.journals(t, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{q.prepared[0].ID: make(chan struct{}), q.prepared[1].ID: make(chan struct{})}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	w.cmd = q.command(ctx, "--wait-accepted")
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
			t.Error("own supervisor did not exit")
		}
	})
	w.wait(t, q.prepared[0].ID)
	q.waiting(t, 0)
	q.count(t, 2, 0, 0, 0)
	unchangedB := func() {
		t.Helper()
		if !reflect.DeepEqual(q.prepared[1], f.get(t, q.prepared[1].ID)) {
			t.Fatal("future independent prepared B changed prematurely")
		}
	}
	unchangedB()
	q.approveAndAccept(t, 0, func() {
		time.Sleep(1100 * time.Millisecond)
		w.still(t)
		unchangedB()
		q.count(t, 3, 2, 0, 0)
	})
	a := f.get(t, q.prepared[0].ID)
	w.wait(t, q.prepared[1].ID)
	q.waiting(t, 1)
	q.count(t, 3, 2, 2, 0)
	original := g.journals(t, 4)
	q.approveAndAccept(t, 1, func() { time.Sleep(1100 * time.Millisecond); w.still(t); q.count(t, 3, 2, 3, 2) })
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("original finite supervisor did not finish")
	}
	if w.err != nil || !strings.Contains(w.out.String(), "slot 2:") || !strings.Contains(w.out.String(), "completed") {
		t.Fatal("original exact supervisor final", w.err, w.out.String(), w.progress.text())
	}
	if !reflect.DeepEqual(a, f.get(t, a.ID)) {
		t.Fatal("independent historical A changed")
	}
	all := g.journals(t, 6)
	for id, ev := range original {
		if id != q.waitingWorkerID(t, 1) && !reflect.DeepEqual(ev, all[id]) {
			t.Fatal("original accepted A Journal changed", id)
		}
	}
	q.count(t, 3, 2, 3, 2)
	t.Log("One same actual finite foreground supervisor; external A independent tool/Program/Review and Workflow/Task gates, only then original independently prepared B, 2 admission+10 physical synthetic execution requests/6 distinct original Runs, no Goal/automatic approval/recovery.")
}
func (q *b100SupervisorFixture) waitingWorkerID(t *testing.T, i int) domain.RunID {
	t.Helper()
	v := q.g.f.get(t, q.prepared[i].ID)
	if v.Workflow == nil || v.Workflow.Verification == nil {
		t.Fatal("original terminal Worker missing")
	}
	return v.Workflow.Verification.WorkerRunID
}

func b100StartSupervisorWait(t *testing.T, q *b100SupervisorFixture) (*boundedWatchProcessV3, *boundedWatchProgressV3) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{q.prepared[0].ID: make(chan struct{}), q.prepared[1].ID: make(chan struct{})}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	out := &boundedWatchProgressV3{}
	w.cmd = q.command(ctx, "--wait-accepted")
	w.cmd.Stdout, w.cmd.Stderr = out, w.progress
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
			t.Error("own supervisor did not exit")
		}
	})
	w.wait(t, q.prepared[0].ID)
	return w, out
}
func b100SupervisorID(t *testing.T, stdout string) string {
	t.Helper()
	_, tail, ok := strings.Cut(stdout, "host control: ")
	id, _, ok2 := strings.Cut(tail, "\n")
	if !ok || !ok2 || !app.ValidRuntimeHostControlID(id) {
		t.Fatal("actual original control ID absent", stdout)
	}
	return id
}
func (q *b100SupervisorFixture) control(t *testing.T, action, id string, extra ...string) string {
	t.Helper()
	f := q.g.f
	args := []string{"runtime-host", "service", action, id, "--workspace", f.workspace, "--state-dir", f.state}
	c := exec.CommandContext(t.Context(), f.binary, append(args, extra...)...)
	c.Env = append(os.Environ(), "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
	b, e := c.CombinedOutput()
	if e != nil {
		t.Fatal("actual original supervisor control", action, e, string(b))
	}
	return string(b)
}
func (q *b100SupervisorFixture) assertStopped(t *testing.T, w *boundedWatchProcessV3, output *boundedWatchProgressV3, b app.TaskView, expected int) {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("original supervisor did not stop")
	}
	var x *exec.ExitError
	if !errors.As(w.err, &x) || x.ExitCode() != expected {
		t.Fatal("wrong original supervisor stop", w.err, output.text(), w.progress.text())
	}
	if !reflect.DeepEqual(b, q.g.f.get(t, b.ID)) {
		t.Fatal("original B changed on stopped supervisor")
	}
	s := q.control(t, "status", b100SupervisorID(t, output.text()))
	if !strings.Contains(s, fmt.Sprintf("slot 2: task %s workflow %s; attempt recorded: false; outcome: not recorded", b.ID, b.WorkflowBinding.WorkflowID)) {
		t.Fatal("original control observed unexpected B attempt", s)
	}
}

func TestB100SupervisorWaitAcceptedStopsAndFutureDriftActualE2E(t *testing.T) {
	for _, mode := range []string{"stop", "paused", "deadline", "future-stale"} {
		t.Run(mode, func(t *testing.T) {
			q := newB100SupervisorFixture(t)
			if mode == "deadline" {
				q.timeout = "4s"
			}
			w, out := b100StartSupervisorWait(t, q)
			f := q.g.f
			a := q.waiting(t, 0)
			q.count(t, 2, 0, 0, 0)
			expect := cli.ExitFailed
			b := q.prepared[1]
			switch mode {
			case "stop":
				q.control(t, "stop", b100SupervisorID(t, out.text()), "--expect-slot", "1")
				expect = cli.ExitCancelled
			case "paused":
				f.run(t, 0, "workflow", "pause", a.Workflow.WorkflowID, "--seq", goalMemoryNum(a.Workflow.Sequence), "--reason", "explicit original task paused")
				a = f.get(t, a.ID)
				if !a.Workflow.Paused {
					t.Fatal("actual original workflow pause absent")
				}
			case "deadline":
				expect = cli.ExitCancelled
			case "future-stale":
				f.run(t, 0, "task", "pause", string(b.ID), "--revision", goalMemoryNum(b.Revision))
				b = f.get(t, b.ID)
				if b.State != task.Paused || b.Revision != q.prepared[1].Revision+1 {
					t.Fatal("actual future original Task stale state absent")
				}
				q.approveAndAccept(t, 0, func() { time.Sleep(1100 * time.Millisecond); w.still(t); q.count(t, 3, 2, 0, 0) })
				a = f.get(t, a.ID)
				expect = cli.ExitDenied
			}
			before := f.get(t, a.ID)
			q.assertStopped(t, w, out, b, expect)
			if !reflect.DeepEqual(before, f.get(t, a.ID)) {
				t.Fatal("stopped supervisor mutated original A")
			}
			if mode == "future-stale" {
				q.count(t, 3, 2, 0, 0)
				q.g.journals(t, 3)
			} else {
				q.count(t, 2, 0, 0, 0)
				q.g.journals(t, 1)
			}
			t.Log("Actual original finite supervisor stopped", mode, "original B no attempt/no model")
		})
	}
}

func TestB100SupervisorWaitAcceptedUnknownOriginalActualE2E(t *testing.T) {
	fault := &b100SupervisorFault{}
	q := newB100SupervisorFixture(t, fault)
	g, f := q.g, q.g.f
	w, out := b100StartSupervisorWait(t, q)
	a := q.waiting(t, 0)
	p := a.Workflow.PendingApproval
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := f.command(ctx, "workflow", "approve", a.Workflow.WorkflowID, a.Workflow.Steps[a.Workflow.ResumeIndex].ID, "--seq", goalMemoryNum(a.Workflow.Sequence), "--reason", "explicit original synthetic patch approval", "--run", string(p.RunID), "--operation", string(p.OperationID), "--fingerprint", p.Fingerprint)
	var data bytes.Buffer
	cmd.Stdout, cmd.Stderr = &data, &data
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	reaped := false
	t.Cleanup(func() {
		if !reaped {
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("own approval subprocess did not reap")
			}
		}
	})
	select {
	case <-fault.arrived:
	case e := <-done:
		reaped = true
		t.Fatal("original actual approval ended before withheld response", e, data.String())
	case <-time.After(20 * time.Second):
		t.Fatal("actual incomplete original response missing")
	}
	// Actual original patch already happened, and exactly one later physical
	// model request has been observed. No fabricated event or DB edit.
	if raw, e := os.ReadFile(filepath.Join(f.workspace, "double", "double.go")); e != nil || string(raw) != doubleSource {
		t.Fatal("original actual approved patch missing", e)
	}
	before := g.journals(t, 1)
	events := before[p.RunID]
	if len(events) == 0 || events[len(events)-1].Type != domain.EventModelRequestStarted || fault.calls.Load() != 1 {
		t.Fatal("original unknown physical boundary absent")
	}
	// Only kill/reap the subprocess actually owned by this synthetic test.
	if e := cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-done:
		reaped = true
		var x *exec.ExitError
		if !errors.As(e, &x) || x.ProcessState.Exited() {
			t.Fatal("original owned child not killed", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("own approval subprocess not reaped")
	}
	q.assertStopped(t, w, out, q.prepared[1], cli.ExitFailed)
	q.count(t, 2, 0, 0, 0) // third actual request is withheld at our proxy only.
	if fault.calls.Load() != 1 || !reflect.DeepEqual(before, g.journals(t, 1)) {
		t.Fatal("unknown original was redispatched or mutated")
	}
	t.Log("Original A actual accepted patch, single later physical withheld ModelRequestStarted, own approval process killed/reaped; live foreground supervisor stops on unconfirmed original, no B or retry.")
}
