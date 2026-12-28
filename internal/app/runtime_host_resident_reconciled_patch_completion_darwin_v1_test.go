//go:build darwin

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b92FaultEnv = "YIFOLD_B92_ISOLATED_PATCH_FAULT"
const b92FaultSentinel = "B92 physical patch fault fixture v1"

type b92FaultProof struct {
	Sentinel string
	Original b91DecisionProof
	Mode     string
	Verdict  string
	Evidence string
}

func b92ReconcileOptions(p b92FaultProof) WorkflowReconcileOptions {
	q := p.Original
	return WorkflowReconcileOptions{
		WorkflowControlOptions: WorkflowControlOptions{Scope: WorkflowScope(q.Scope), WorkflowID: q.WorkflowID, Sequence: q.Sequence,
			Reason: "isolated operator explicitly checked the original pending patch and physical result"},
		StepID: taskWorkerStepID, RunID: q.RunID, OperationID: q.OperationID, Verdict: p.Verdict, Evidence: p.Evidence,
	}
}

// Separate physical process executes the genuine original App path. The test
// event sink only pauses after the durable operation start; it does not write
// the candidate, forge any Journal event, or invoke the tool itself.
func TestB92OriginalPatchFaultChild(t *testing.T) {
	path := os.Getenv(b92FaultEnv)
	if path == "" {
		t.Skip("isolated fault child only")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "b92-fault.json" {
		t.Fatal("invalid fault fixture")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var p b92FaultProof
	if json.Unmarshal(raw, &p) != nil || p.Sentinel != b92FaultSentinel || p.Original.Scope.Config.Fingerprint() != p.Original.ConfigFingerprint ||
		!strings.HasPrefix(p.Original.Scope.Config.Provider.BaseURL, "http://127.0.0.1:") || p.Original.Stage != "worker" ||
		p.Original.RunID == "" || p.Original.OperationID == "" || p.Original.WorkflowID == "" {
		t.Fatal("invalid isolated proof")
	}
	ctx := t.Context()
	q := p.Original
	worker, forbidden := &b91DecisionProvider{t: t, stage: "worker"}, &b91DecisionProvider{t: t, stage: "deny"}
	svc := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != q.Scope.Config.Provider.BaseURL || c.Provider.Model != q.Scope.Config.Provider.Model {
			return nil, errors.New("unexpected synthetic provider scope")
		}
		if p.Mode == "reconcile" && !q.Reject && !c.Tools.VerificationFilesOnly {
			return worker, nil
		}
		return forbidden, nil
	}}
	switch p.Mode {
	case "approve-fault":
		onEvent := func(ev domain.Event) {
			if ev.Type != domain.EventOperationStarted {
				return
			}
			if ev.RunID != q.RunID || ev.OperationID == nil || *ev.OperationID != q.OperationID {
				os.Exit(96)
			}
			var start candidateSourceStart
			if json.Unmarshal(ev.Payload, &start) != nil || start.ToolName != "apply_patch" || start.SideEffectClass != "workspace" || start.PlannedPath != b91MarkerPath || start.PlannedBefore != "absent" ||
				start.PlannedAfter != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b91MarkerText))) {
				os.Exit(97)
			}
			if e := os.WriteFile(path+".started", []byte(ev.EventHash), 0600); e != nil {
				os.Exit(97)
			}
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if _, e := os.Lstat(path + ".release"); e == nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			os.Exit(97)
		}
		_, e = svc.ApproveStep(ctx, WorkflowDecisionOptions{Scope: WorkflowScope(q.Scope), WorkflowID: q.WorkflowID, Sequence: q.Sequence, StepID: taskWorkerStepID,
			RunID: q.RunID, OperationID: q.OperationID, Fingerprint: q.Fingerprint, Reason: "explicit isolated approval of original patch", OnEvent: onEvent})
		t.Fatal("fault owner returned instead of being interrupted before result publication", e)
	case "reconcile":
		_, e = svc.ReconcileWorkflowStep(ctx, b92ReconcileOptions(p))
		if q.Reject {
			if e == nil || worker.calls != 0 || forbidden.calls != 0 {
				t.Fatal("invalid reconciliation caused dispatch", e, worker.calls, forbidden.calls)
			}
			return
		}
		var waiting *ports.WaitingApprovalError
		if !errors.As(e, &waiting) || worker.calls != 1 || forbidden.calls != 0 {
			t.Fatal("human reconciliation did not resume original worker to separate Program Ask", e, worker.calls, forbidden.calls)
		}
	default:
		t.Fatal("unrecognized isolated mode")
	}
}

func b92FaultCommand(t *testing.T, p b92FaultProof) (*exec.Cmd, string) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "b92-fault.json")
	p.Sentinel = b92FaultSentinel
	p.Original.ConfigFingerprint = p.Original.Scope.Config.Fingerprint()
	raw, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestB92OriginalPatchFaultChild$", "-test.v")
	cmd.Dir = dir
	home := os.Getenv("HOME")
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + filepath.Join(home, "yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=/tmp", "TZ=UTC", b92FaultEnv + "=" + path}
	return cmd, path
}

// Own an actual empty BEGIN IMMEDIATE transaction on the existing isolated
// runs.db. Never mutate rows/schema or fabricate a Journal fact. A second
// independent connection must fail to claim the same SQLite writer lock.
func b92BlockOnlyResultAppend(t *testing.T, state, hash string) (func(), string) {
	t.Helper()
	path := filepath.Join(state, "workspaces", safeWorkspaceDir(hash), "runs.db")
	if info, e := os.Lstat(path); e != nil || !info.Mode().IsRegular() {
		t.Fatal("missing original database", e)
	}
	dsn := path + "?_txlock=immediate"
	db, e := sql.Open("sqlite", dsn)
	if e != nil {
		t.Fatal(e)
	}
	tx, e := db.BeginTx(t.Context(), nil)
	if e != nil {
		db.Close()
		t.Fatal(e)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		if e := errors.Join(tx.Rollback(), db.Close()); e != nil {
			t.Error("rollback original empty writer transaction", e)
		}
	}
	t.Cleanup(release)
	probe, e := sql.Open("sqlite", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer probe.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	other, e := probe.BeginTx(ctx, nil)
	if e == nil {
		_ = other.Rollback()
		t.Fatal("SQLite exclusive writer lock was not actually acquired")
	}
	if !strings.Contains(strings.ToLower(e.Error()), "database is locked") && !strings.Contains(strings.ToLower(e.Error()), "sqlite_busy") {
		t.Fatal("second writer failed for reason other than SQLite busy", e)
	}
	t.Log("actual empty SQLite BEGIN IMMEDIATE established; second physical connection SQLITE_BUSY; no SQL rows or DDL written")
	return release, path
}

func TestB92OriginalResidentPatchPhysicalFaultReconciledToAcceptance(t *testing.T) {
	check := config.VerificationCommand{ID: "check", Argv: []string{"/usr/bin/grep", "-Fx", b91MarkerText, b91MarkerPath}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}
	scope, prepared, options := residentFirstDispatchFixtureWithCheck(t, 5, "", check, "verify exact approved marker")
	ctx := t.Context()
	s := Service{}
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	expected := b89WatchExpected(t, scope, prepared)
	_, _, residentExited, residentErr := b89WatchChild(t, scope, prepared, "closed")
	<-residentExited
	var dead *exec.ExitError
	if e := <-residentErr; !errors.As(e, &dead) || dead.ExitCode() != b87RecoveryExit {
		t.Fatal(e)
	}
	current := func() TaskView {
		t.Helper()
		v, e := s.GetTask(ctx, scope, prepared.ID)
		if e != nil || v.Workflow == nil || v.Workflow.WorkflowID != string(options.WorkflowID) || v.WorkflowBinding == nil || v.WorkflowBinding.MaxModelRequests != 5 {
			t.Fatal(v, e)
		}
		return v
	}
	original := current()
	workerID := original.Workflow.Steps[0].RunID
	read := func(id domain.RunID) []domain.Event {
		t.Helper()
		j, e := openReadOnlyJournalContext(ctx, scope.StateDir, original.WorkspaceHash)
		if e != nil {
			t.Fatal(e)
		}
		defer j.Close()
		events, e := j.Load(ctx, id)
		if e != nil || len(events) == 0 {
			t.Fatal(e)
		}
		return events
	}
	before := read(workerID)
	if before[len(before)-1].Type != domain.EventTurnClosed {
		t.Fatal("original safe turn missing")
	}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	proof, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil || proof.attempt != expected {
		t.Fatal("original host claim not proved", e)
	}
	hostBase, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer hostBase.Close()
	host, e := hostBase.OpenRoot(expected.HostID)
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	originalHostBytes := residentStatusTree(t, host.Name())
	provider := &b87RecoveryProvider{t: t, mode: "recovered"}
	watcher := Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	watched, e := watcher.WatchResidentSafeTurnRecovery(ctx, scope, expected, 5*time.Second, residentExited)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || watched.Recovery == nil || watched.Recovery.RunID != workerID || provider.calls != 1 {
		t.Fatal(watched, e)
	}
	ask := current()
	if ask.Workflow.PendingApproval == nil || ask.Workflow.PendingApproval.RunID != workerID || b91TailStarted(ask) {
		t.Fatal("original new patch Ask missing")
	}
	makeDecision := func(v TaskView, stage string) b91DecisionProof {
		p := b91DecisionProof{Scope: scope, TaskID: v.ID, WorkflowID: options.WorkflowID, Sequence: v.Workflow.Sequence, Revision: v.Revision, Stage: stage}
		if x := v.Workflow.PendingApproval; x != nil {
			p.RunID, p.OperationID, p.Fingerprint = x.RunID, x.OperationID, x.Fingerprint
		}
		return p
	}
	approval := makeDecision(ask, "worker")
	opID := approval.OperationID
	target := filepath.Join(scope.Workspace, b91MarkerPath)
	if _, e := os.Lstat(target); !os.IsNotExist(e) {
		t.Fatal("patch before approval", e)
	}
	// Explicit human approval via actual new OS process. No result published.
	cmd, edge := b92FaultCommand(t, b92FaultProof{Original: approval, Mode: "approve-fault"})
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	done := make(chan struct{})
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
	})
	waitUntil := func(limit time.Duration, poll func() bool) {
		t.Helper()
		deadline := time.Now().Add(limit)
		for !poll() {
			select {
			case <-done:
				t.Fatal("original approval child exited before exact fault edge")
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("did not reach actual physical fault boundary")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var startedHash []byte
	waitUntil(10*time.Second, func() bool {
		raw, e := os.ReadFile(edge + ".started")
		if e != nil {
			return false
		}
		startedHash = raw
		return true
	})
	started := read(workerID)
	prior, e := domain.Replay(started)
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b91MarkerText)))
	if e != nil || prior.PendingOperation == nil || prior.PendingOperation.ID != opID || prior.PendingOperation.PlannedPath != b91MarkerPath || prior.PendingOperation.PlannedBefore != "absent" ||
		prior.PendingOperation.PlannedAfter != sha || prior.PendingOperation.StartedEventHash != string(startedHash) || started[len(started)-1].Type != domain.EventOperationStarted ||
		len(started) <= len(before) || !reflect.DeepEqual(before, started[:len(before)]) {
		t.Fatal("exact original physical start not durable", e)
	}
	if _, e := os.Lstat(target); !os.IsNotExist(e) {
		t.Fatal("effect published before release", e)
	}
	releaseWrite, _ := b92BlockOnlyResultAppend(t, scope.StateDir, original.WorkspaceHash)
	// Even on test failure, stop/reap only our own fixture child before
	// removing the deliberate write fence; it cannot silently run later.
	defer func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
		releaseWrite()
	}()
	if e := os.WriteFile(edge+".release", []byte("release original approved actual tool"), 0600); e != nil {
		t.Fatal(e)
	}
	waitUntil(3*time.Second, func() bool { raw, e := os.ReadFile(target); return e == nil && string(raw) == b91MarkerText })
	// Observe actual candidate bytes and unchanged Journal head while writer lock
	// is held. The patch was executed by the original approved tool, not by parent.
	if now := read(workerID); !reflect.DeepEqual(now, started) {
		t.Fatal("result unexpectedly persisted through held writer lock")
	}
	marker, e := os.Lstat(target)
	if e != nil || !marker.Mode().IsRegular() {
		t.Fatal("physical candidate identity missing", e)
	}
	select {
	case <-done:
		t.Fatal("original approval child no longer live at observed pending write")
	default:
	}
	if e := cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	<-done
	var interrupted *exec.ExitError
	if e := <-waitErr; !errors.As(e, &interrupted) {
		t.Fatal("original fault process did not exit", e)
	}
	wstat, ok := interrupted.Sys().(syscall.WaitStatus)
	if !ok || !wstat.Signaled() || wstat.Signal() != syscall.SIGKILL {
		t.Fatal("not actual isolated killed/reaped process", interrupted)
	}
	releaseWrite()
	t.Log("original approved patch physically observed; child killed/reaped; empty SQLite writer transaction rolled back without data writes")
	pending := read(workerID)
	if !reflect.DeepEqual(pending, started) {
		t.Fatal("pending start changed across physical interruption")
	}
	if raw, e := os.ReadFile(target); e != nil || string(raw) != b91MarkerText {
		t.Fatal("physical effect lost", e)
	}
	observed := current()
	if observed.Workflow.PendingReconcile == nil || observed.Workflow.PendingReconcile.RunID != workerID || observed.Workflow.PendingReconcile.OperationID != opID || b91TailStarted(observed) {
		t.Fatal("original pending reconcile not projected", observed.Workflow)
	}
	factories := 0
	noModel := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		factories++
		return nil, errors.New("unknown original effect must not dispatch")
	}}
	if _, e := noModel.WatchResidentSafeTurnRecovery(ctx, scope, expected, time.Second, residentExited); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || factories != 0 {
		t.Fatal("unknown original operation recovered automatically", e)
	}
	if _, e := noModel.WorkflowResume(ctx, WorkflowResumeOptions{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, WorkflowID: options.WorkflowID, Sequence: observed.Workflow.Sequence}); !errors.Is(e, ErrWaitingReconcile) || factories != 0 {
		t.Fatal("unknown workflow resumed", e)
	}
	if !reflect.DeepEqual(read(workerID), pending) {
		t.Fatal("automatic attempt modified original pending Journal")
	}
	observed = current()
	reconciliation := b92FaultProof{Original: makeDecision(observed, "worker"), Mode: "reconcile", Verdict: "applied_success", Evidence: sha}
	reconciliation.Original.RunID, reconciliation.Original.OperationID = workerID, opID
	reject := func(p b92FaultProof) {
		t.Helper()
		p.Original.Reject = true
		baseline := current()
		tree := residentStatusTree(t, scope.StateDir)
		c, _ := b92FaultCommand(t, p)
		if out, e := c.CombinedOutput(); e != nil {
			t.Fatalf("invalid reconciliation child: %v %s", e, out)
		}
		if !reflect.DeepEqual(current(), baseline) || !reflect.DeepEqual(read(workerID), pending) {
			t.Fatal("invalid reconciliation changed original pending state")
		}
		assertB87DurableStateUnchanged(t, original.WorkspaceHash, tree, residentStatusTree(t, scope.StateDir), "invalid reconciliation")
		info, e := os.Lstat(target)
		if e != nil || !os.SameFile(marker, info) || !info.ModTime().Equal(marker.ModTime()) {
			t.Fatal("invalid reconciliation changed original patch identity", e)
		}
	}
	wrong := reconciliation
	wrong.Verdict = "not_applied"
	reject(wrong)
	wrong = reconciliation
	wrong.Original.Sequence++
	reject(wrong)
	wrong = reconciliation
	wrong.Original.OperationID = domain.NewOperationID()
	reject(wrong)
	// Exact original operator explicitly observed and confirms the actual SHA, not
	// a tool success or result payload. The existing API has no success hash-arg.
	c, _ := b92FaultCommand(t, reconciliation)
	if out, e := c.CombinedOutput(); e != nil {
		t.Fatalf("original physical reconciliation failed: %v %s", e, out)
	}
	programAsk := current()
	if programAsk.Workflow.ResumeIndex != 1 || programAsk.Workflow.PendingApproval == nil || programAsk.Workflow.PendingApproval.RunID == workerID || programAsk.Workflow.Steps[0].RunID != workerID || len(programAsk.Workflow.Steps[0].Attempts) != 1 {
		t.Fatal("original reconciled worker did not reach separate fixed Program Ask", programAsk.Workflow)
	}
	afterWorker := read(workerID)
	if len(afterWorker) <= len(pending) || !reflect.DeepEqual(pending, afterWorker[:len(pending)]) {
		t.Fatal("original pending prefix rewritten")
	}
	ops, models, reconciled, appended, patchSucceeded := 0, 0, 0, 0, 0
	var reconciliationEvent domain.Event
	for _, ev := range afterWorker {
		switch ev.Type {
		case domain.EventOperationStarted:
			ops++
		case domain.EventModelRequestStarted:
			models++
		case domain.EventOperationReconciled:
			var x struct{ Verdict, Actor, Evidence string }
			if ev.OperationID == nil || *ev.OperationID != opID || json.Unmarshal(ev.Payload, &x) != nil || x.Actor != "human" || x.Verdict != "applied_success" || x.Evidence != sha {
				t.Fatal("wrong explicit original reconciliation")
			}
			reconciled++
			reconciliationEvent = ev
		case domain.EventOperationSucceeded:
			if ev.OperationID != nil && *ev.OperationID == opID {
				patchSucceeded++
			}
		case domain.EventToolResultAppended:
			if ev.OperationID == nil || *ev.OperationID != opID {
				continue
			}
			var x contract.ToolResult
			if json.Unmarshal(ev.Payload, &x) != nil || !x.OK || x.Code != "reconciled_applied_success" {
				t.Fatal("fabricated original tool success")
			}
			appended++
		}
	}
	if ops != 2 || models != 3 || reconciled != 1 || appended != 1 || patchSucceeded != 0 {
		t.Fatal("reconciled patch replayed or fabricated physical result", ops, models, reconciled, appended, patchSucceeded)
	}
	// No replay: both actual file identity and contents remain exactly observed.
	if info, e := os.Lstat(target); e != nil || !os.SameFile(marker, info) || !info.ModTime().Equal(marker.ModTime()) {
		t.Fatal("original patch was replaced", e)
	}
	// An exact repeated historical reconciliation after the successful human
	// decision is stale, must not dispatch or rewrite the original result.
	repeat := reconciliation
	repeat.Original.Reject = true
	afterReconciliationTree := residentStatusTree(t, scope.StateDir)
	againChild, _ := b92FaultCommand(t, repeat)
	if out, e := againChild.CombinedOutput(); e != nil {
		t.Fatalf("duplicate reconciliation not rejected: %v %s", e, out)
	}
	if !reflect.DeepEqual(current(), programAsk) || !reflect.DeepEqual(read(workerID), afterWorker) {
		t.Fatal("repeat original reconciliation changed current workflow or worker")
	}
	assertB87DurableStateUnchanged(t, original.WorkspaceHash, afterReconciliationTree, residentStatusTree(t, scope.StateDir), "duplicate original reconciliation")
	programID := programAsk.Workflow.PendingApproval.RunID
	programDecision := makeDecision(programAsk, "program")
	for _, ev := range read(programID) {
		if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventModelRequestStarted {
			t.Fatal("fixed Program executed before its separate approval")
		}
	}
	if !t.Run("actual_program_and_independent_review", func(t *testing.T) { b91ColdDecision(t, programDecision) }) {
		failed := current()
		t.Logf("actual downstream phase=%s index=%d finish=%s", failed.Workflow.Phase, failed.Workflow.ResumeIndex, failed.Workflow.FinishState)
		for _, step := range failed.Workflow.Steps {
			t.Logf("actual step=%s state=%s error=%s run=%s", step.ID, step.State, step.ErrorClass, step.RunID)
			if step.RunID == "" || step.ID == taskWorkerStepID {
				continue
			}
			for _, ev := range read(step.RunID) {
				switch ev.Type {
				case domain.EventModelRequestFailed, domain.EventOperationFailed, domain.EventVerificationFinished, domain.EventRunFailed, domain.EventRunCompleted:
					t.Logf("actual step=%s seq=%d type=%s payload=%s", step.ID, ev.Seq, ev.Type, ev.Payload)
				}
			}
		}
		t.FailNow()
	}
	gate := current()
	r := gate.Workflow.Verification
	if gate.Workflow.Phase != "waiting_human" || gate.Workflow.ResumeIndex != 3 || gate.State != "active" || r == nil || r.WorkerRunID != workerID || r.ProgramRunID != programID || r.ReviewRunID == "" ||
		r.ReviewRunID == workerID || r.ReviewRunID == programID || r.Evaluation.Verdict != contract.VerdictPassed {
		t.Fatal("actual independent verification insufficient", gate.Workflow)
	}
	reviewID := r.ReviewRunID
	reviewEvents := read(reviewID)
	reviewRun, e := domain.Replay(reviewEvents)
	if e != nil {
		t.Fatal(e)
	}
	_, rawContext, found := strings.Cut(reviewRun.Task, "冻结验证上下文：\n")
	rawContext, _, ended := strings.Cut(rawContext, "\n仅输出一个 JSON 对象")
	var prompt verifierContext
	wantPatch := verifierReconciledPatch{workerID, opID, started[len(started)-1].Seq, started[len(started)-1].EventHash, reconciliationEvent.Seq, reconciliationEvent.EventHash, b91MarkerPath, sha, "human_applied_success_not_tool_receipt"}
	if !found || !ended || json.Unmarshal([]byte(rawContext), &prompt) != nil ||
		!reflect.DeepEqual(prompt.HumanReconciledPatches, []verifierReconciledPatch{wantPatch}) ||
		strings.Contains(rawContext, "isolated operator explicitly checked") ||
		strings.Contains(rawContext, b91WorkerFinal) {
		t.Fatal("actual independent review prompt did not carry only exact human reconciled patch anchor")
	}
	progCalls, reviewCalls, reviewReads := 0, 0, 0
	for _, ev := range read(programID) {
		if ev.Type == domain.EventModelRequestStarted {
			t.Fatal("Program requested model")
		}
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		var x struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		var data struct {
			Argv     []string `json:"argv"`
			Stdout   string   `json:"stdout"`
			ExitCode int      `json:"exit_code"`
		}
		if ev.OperationID == nil || *ev.OperationID != programDecision.OperationID || json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "exec_command" || !x.Result.OK || x.Result.Truncated ||
			json.Unmarshal(x.Result.Data, &data) != nil || !reflect.DeepEqual(data.Argv, check.Argv) || data.Stdout != b91MarkerText+"\n" || data.ExitCode != 0 {
			t.Fatal("actual Program result wrong")
		}
		progCalls++
	}
	for _, ev := range reviewEvents {
		if ev.Type == domain.EventModelRequestStarted {
			reviewCalls++
		}
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		var x struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		var data struct {
			Path, Content string
			Offset        int64
			TotalBytes    int64 `json:"total_bytes"`
		}
		if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "read_file" || !x.Result.OK || x.Result.Truncated || x.Result.SHA256 != sha ||
			json.Unmarshal(x.Result.Data, &data) != nil || data.Path != b91MarkerPath || data.Content != b91MarkerText || data.Offset != 0 || data.TotalBytes != int64(len(b91MarkerText)) || x.Result.Bytes != data.TotalBytes {
			t.Fatal("independent review did not actually read reconciled candidate")
		}
		reviewReads++
	}
	if progCalls != 1 || reviewCalls != 2 || reviewReads != 1 {
		t.Fatal("independent Program/Review evidence incomplete")
	}
	early := makeDecision(gate, "complete")
	early.RunID = reviewID
	early.Reject = true
	b91ColdDecision(t, early)
	if before := current(); !reflect.DeepEqual(before, gate) {
		t.Fatal("Task completed before workflow human acceptance")
	}
	accept := makeDecision(gate, "accept")
	accept.EvidenceDigest, e = workflowVerificationDigest(r)
	if e != nil {
		t.Fatal(e)
	}
	b91ColdDecision(t, accept)
	finished := current()
	if !finished.Workflow.Finished || finished.Workflow.FinishState != "completed" || finished.State != "active" {
		t.Fatal("workflow acceptance conflated with Task")
	}
	complete := makeDecision(finished, "complete")
	complete.RunID = reviewID
	b91ColdDecision(t, complete)
	accepted := current()
	if accepted.State != "completed" || accepted.Revision != finished.Revision+1 || accepted.Completion == nil || accepted.Completion.RunID != reviewID {
		t.Fatal("original Task not accepted")
	}
	source, _, e := s.ReadAcceptedTaskCriterion(ctx, scope, accepted.ID, accepted.Revision, "criterion")
	if e != nil || source.ReviewRunID != string(reviewID) {
		t.Fatal("original accepted evidence missing", e)
	}
	if runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config); e != nil || len(runs) != 3 {
		t.Fatal("unexpected extra Run", runs, e)
	}
	if info, e := os.Lstat(target); e != nil || !os.SameFile(marker, info) || !info.ModTime().Equal(marker.ModTime()) {
		t.Fatal("candidate replaced after reconciliation", e)
	}
	if raw, e := os.ReadFile(target); e != nil || string(raw) != b91MarkerText {
		t.Fatal("final candidate drift", e)
	}
	if e := VerifyResidentHostDispatch(hostBase, host, expected, proof.digest); e != nil || !reflect.DeepEqual(originalHostBytes, residentStatusTree(t, host.Name())) {
		t.Fatal("original resident receipts changed", e)
	}
	t.Logf("actual patch pending -> human reconciled once; worker=%s logical=3 original ops=2, Program=%s physical fixed command=1, independent Review=%s logical=2; accepted original revision=%d", workerID, programID, reviewID, accepted.Revision)
}

// Pure history projection boundary. The real replay/physical proof is the
// separate OS/SQLite test; these synthetic events only exercise rejection.
func TestB92VerifierHumanReconciledPatchProjection(t *testing.T) {
	run, op, turn := domain.NewRunID(), domain.NewOperationID(), domain.NewTurnID()
	ws := "sha256:" + strings.Repeat("a", 64)
	after := "sha256:" + strings.Repeat("b", 64)
	path := "safe/candidate.txt"
	start := domain.Event{RunID: run, OperationID: &op, TurnID: &turn, WorkspaceHash: ws, Seq: 7, EventHash: strings.Repeat("c", 64), Type: domain.EventOperationStarted,
		Payload: json.RawMessage(`{"tool_name":"apply_patch","side_effect_class":"workspace","planned_path":"safe/candidate.txt","planned_before":"absent","planned_after":"` + after + `"}`)}
	rec := domain.Event{RunID: run, OperationID: &op, TurnID: &turn, WorkspaceHash: ws, Seq: 8, EventHash: strings.Repeat("d", 64), Type: domain.EventOperationReconciled,
		Payload: json.RawMessage(`{"verdict":"applied_success","actor":"human","note":"private-operator-note","evidence":"private-evidence-body"}`)}
	good := []domain.Event{start, rec}
	rows, e := verifierHumanReconciledPatches(good)
	want := verifierReconciledPatch{run, op, 7, start.EventHash, 8, rec.EventHash, path, after, "human_applied_success_not_tool_receipt"}
	if e != nil || !reflect.DeepEqual(rows, []verifierReconciledPatch{want}) {
		t.Fatal(rows, e)
	}
	wire, e := verifierTaskPrompt(verifierContext{HumanReconciledPatches: rows})
	if e != nil || strings.Contains(wire, "private-operator-note") || strings.Contains(wire, "private-evidence-body") ||
		strings.Contains(wire, "result_ref") || !strings.Contains(wire, "human_applied_success_not_tool_receipt") {
		t.Fatal("human observation transformed into raw body or tool receipt", e)
	}
	reject := func(label string, events []domain.Event) {
		t.Helper()
		if got, e := verifierHumanReconciledPatches(events); e == nil || len(got) != 0 {
			t.Fatal(label, "false observation", got, e)
		}
	}
	omit := func(label string, events []domain.Event) {
		t.Helper()
		if got, e := verifierHumanReconciledPatches(events); e != nil || len(got) != 0 {
			t.Fatal(label, "unexpected observation", got, e)
		}
	}
	omit("pending", []domain.Event{start})
	ordinary, e := verifierTaskPrompt(verifierContext{})
	if e != nil || strings.Contains(ordinary, "human_reconciled_patches") {
		t.Fatal("ordinary prompt shape changed", e)
	}
	reject("missing start", []domain.Event{rec})
	reject("duplicate start", []domain.Event{start, start, rec})
	reject("duplicate reconcile", []domain.Event{start, rec, rec})
	succ := rec
	succ.Type = domain.EventOperationSucceeded
	reject("mixed tool success and reconciliation", []domain.Event{start, succ, rec})
	other := rec
	other.RunID = domain.NewRunID()
	reject("other run", []domain.Event{start, other})
	other = rec
	otherOp := domain.NewOperationID()
	other.OperationID = &otherOp
	reject("other op", []domain.Event{start, other})
	other = rec
	otherTurn := domain.NewTurnID()
	other.TurnID = &otherTurn
	reject("other turn", []domain.Event{start, other})
	other = rec
	other.WorkspaceHash = after
	reject("other workspace", []domain.Event{start, other})
	other = rec
	other.Seq = start.Seq
	reject("sequence not causal", []domain.Event{start, other})
	other = rec
	other.EventHash = start.EventHash
	reject("event hash not distinct", []domain.Event{start, other})
	other = rec
	other.Payload = json.RawMessage(`{"verdict":"applied_success","actor":"model"}`)
	reject("not human", []domain.Event{start, other})
	other = rec
	other.Payload = json.RawMessage(`{"verdict":"not_applied","actor":"human"}`)
	omit("not applied", []domain.Event{start, other})
	for _, bad := range []string{"/outside.txt", "../outside.txt", "safe/../candidate.txt", "safe\\\\candidate.txt", "safe/line\nname"} {
		other = start
		var q map[string]any
		if json.Unmarshal(start.Payload, &q) != nil {
			t.Fatal("fixture decode")
		}
		q["planned_path"] = bad
		other.Payload, _ = json.Marshal(q)
		reject("unsafe path", []domain.Event{other, rec})
	}
	other = start
	other.Payload = json.RawMessage(strings.Replace(string(start.Payload), after, "not-a-digest", 1))
	reject("bad after digest", []domain.Event{other, rec})
	other = start
	other.Payload = json.RawMessage(strings.Replace(string(start.Payload), after, "absent", 1))
	omit("deleted without readable hash", []domain.Event{other, rec})
	other = start
	other.Payload = json.RawMessage(strings.ReplaceAll(strings.ReplaceAll(string(start.Payload), "apply_patch", "exec_command"), "workspace", "process"))
	omit("external process", []domain.Event{other, rec})
	var many []domain.Event
	for i := 0; i <= verifierContextMaxArtifacts; i++ {
		k := domain.NewOperationID()
		a, b := start, rec
		a.OperationID = &k
		b.OperationID = &k
		many = append(many, a, b)
	}
	reject("bounded observations", many)
}
