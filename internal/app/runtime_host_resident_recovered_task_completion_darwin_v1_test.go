//go:build darwin

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b91DecisionEnv = "YIFOLD_B91_ISOLATED_DECISION"
const b91DecisionSentinel = "B91 isolated resident original decision v1"
const b91MarkerPath = "never-unapproved.txt"
const b91MarkerText = "new marker"
const b91WorkerFinal = "B91 worker final text not acceptance evidence"

type b91DecisionProof struct {
	Sentinel, Stage, ConfigFingerprint string
	Scope                              TaskScope
	TaskID                             TaskID
	WorkflowID                         workflow.ID
	Sequence, Revision                 uint64
	RunID                              domain.RunID
	OperationID                        domain.OperationID
	Fingerprint, EvidenceDigest        string
	Reject                             bool
}

type b91DecisionProvider struct {
	t     *testing.T
	stage string
	calls int
}

func (p *b91DecisionProvider) Stream(_ context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	raw, e := json.Marshal(req.Messages)
	if e != nil {
		return e
	}
	if p.stage == "worker" {
		if p.calls != 1 || !strings.Contains(string(raw), "B87 prior fact") || !strings.Contains(string(raw), b91MarkerPath) || !strings.Contains(string(raw), b91MarkerText) {
			return errors.New("worker original read/approved patch not replayed")
		}
		if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: b91WorkerFinal}); e != nil {
			return e
		}
		return emitTestCompletion(emit)
	}
	if p.stage != "review" || p.calls > 2 || len(req.Tools) != 3 || strings.Contains(string(raw), b91WorkerFinal) {
		return errors.New("unexpected model request or review worker self-report leakage")
	}
	if p.calls == 1 {
		if !strings.Contains(string(raw), b91MarkerPath) || !strings.Contains(string(raw), "verify exact approved marker") {
			return errors.New("independent review missing original frozen evidence")
		}
		for _, tool := range req.Tools {
			if tool.Name == "apply_patch" || tool.Name == "exec_command" {
				return errors.New("independent review unexpectedly has write/exec")
			}
		}
		call := &ports.ToolCall{ID: "b91-independent-read", Name: "read_file", Arguments: json.RawMessage(`{"path":"never-unapproved.txt"}`)}
		if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}); e != nil {
			return e
		}
		if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); e != nil {
			return e
		}
		return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "tool_calls"})
	}
	if len(req.Messages) == 0 || req.Messages[len(req.Messages)-1].Role != "tool" || !strings.Contains(req.Messages[len(req.Messages)-1].Content, b91MarkerText) {
		return errors.New("review did not actually observe original approved marker")
	}
	if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: `{"findings":[]}`}); e != nil {
		return e
	}
	return emitTestCompletion(emit)
}

// Each authorized decision uses an independent OS process with the public App
// entry, no reused in-memory worker, no forged Journal entries, no CLI wrapper
// or real provider. Only the owning fixture can invoke this test child.
func TestB91RecoveredOriginalDecisionChild(t *testing.T) {
	path := os.Getenv(b91DecisionEnv)
	if path == "" {
		t.Skip("isolated decision child only")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "b91-decision.json" {
		t.Fatal("wrong fixture proof path")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var p b91DecisionProof
	if json.Unmarshal(raw, &p) != nil || p.Sentinel != b91DecisionSentinel || p.ConfigFingerprint != p.Scope.Config.Fingerprint() ||
		!strings.HasPrefix(p.Scope.Config.Provider.BaseURL, "http://127.0.0.1:") || p.TaskID == "" || p.WorkflowID == "" {
		t.Fatal("invalid isolated decision proof")
	}
	ctx := t.Context()
	worker, review, denied := &b91DecisionProvider{t: t, stage: "worker"}, &b91DecisionProvider{t: t, stage: "review"}, &b91DecisionProvider{t: t, stage: "deny"}
	service := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != p.Scope.Config.Provider.BaseURL || c.Provider.Model != p.Scope.Config.Provider.Model {
			return nil, errors.New("unexpected synthetic provider scope")
		}
		if p.Reject {
			return denied, nil
		}
		if p.Stage == "worker" && !c.Tools.VerificationFilesOnly {
			return worker, nil
		}
		if p.Stage == "program" && c.Tools.VerificationFilesOnly {
			return review, nil
		}
		return denied, nil
	}}
	switch p.Stage {
	case "worker", "program", "accept":
		_, e = service.ApproveStep(ctx, WorkflowDecisionOptions{Scope: WorkflowScope(p.Scope), WorkflowID: p.WorkflowID, Sequence: p.Sequence, StepID: p.Stage, RunID: p.RunID, OperationID: p.OperationID, Fingerprint: p.Fingerprint, EvidenceDigest: p.EvidenceDigest, Reason: "explicit isolated original approval"})
	case "complete":
		_, e = service.CompleteTask(ctx, p.Scope, p.TaskID, p.Revision, p.RunID)
	default:
		t.Fatal("unknown explicit decision stage")
	}
	if p.Reject {
		if e == nil || worker.calls != 0 || review.calls != 0 || denied.calls != 0 {
			t.Fatal("invalid original decision accepted or requested model", e, worker.calls, review.calls, denied.calls)
		}
		return
	}
	switch p.Stage {
	case "worker":
		var wait *ports.WaitingApprovalError
		if !errors.As(e, &wait) || worker.calls != 1 || review.calls != 0 {
			t.Fatal("original worker approval did not reach distinct Program Ask", e, worker.calls, review.calls)
		}
	case "program":
		if e != nil || review.calls != 2 || worker.calls != 0 {
			t.Fatal("approved fixed Program/independent review failed", e, worker.calls, review.calls)
		}
	default:
		if e != nil || worker.calls != 0 || review.calls != 0 {
			t.Fatal("local human gate re-requested model", e, worker.calls, review.calls)
		}
	}
	if denied.calls != 0 {
		t.Fatal("unexpected dispatch", denied.calls)
	}
}

func b91ColdDecision(t *testing.T, p b91DecisionProof) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "b91-decision.json")
	p.Sentinel = b91DecisionSentinel
	p.ConfigFingerprint = p.Scope.Config.Fingerprint()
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
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestB91RecoveredOriginalDecisionChild$", "-test.v")
	cmd.Dir = dir
	home := os.Getenv("HOME")
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + filepath.Join(home, "yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=/tmp", "TZ=UTC", b91DecisionEnv + "=" + path}
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("actual cold %s/reject=%t failed: %v\n%s", p.Stage, p.Reject, e, out)
	}
	t.Logf("actual cold original %s/reject=%t OS child returned", p.Stage, p.Reject)
}

func TestB91ResidentRecoveredWorkerThroughActualOriginalAcceptance(t *testing.T) {
	check := config.VerificationCommand{ID: "check", Argv: []string{"/usr/bin/grep", "-Fx", b91MarkerText, b91MarkerPath}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}
	scope, prepared, options := residentFirstDispatchFixtureWithCheck(t, 5, "", check, "verify exact approved marker")
	ctx := t.Context()
	s := Service{}
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	expected := b89WatchExpected(t, scope, prepared)
	_, _, exited, exitErr := b89WatchChild(t, scope, prepared, "closed")
	<-exited
	var dead *exec.ExitError
	if e := <-exitErr; !errors.As(e, &dead) || dead.ExitCode() != b87RecoveryExit {
		t.Fatal("actual original child not reaped", e)
	}
	current := func() TaskView {
		t.Helper()
		x, e := s.GetTask(ctx, scope, prepared.ID)
		if e != nil || x.Workflow == nil || x.Workflow.WorkflowID != string(options.WorkflowID) || x.WorkflowBinding == nil || x.WorkflowBinding.MaxModelRequests != 5 {
			t.Fatal(x, e)
		}
		return x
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
			t.Fatal(id, e)
		}
		return events
	}
	prior := read(workerID)
	if prior[len(prior)-1].Type != domain.EventTurnClosed {
		t.Fatal("original durable safe turn missing")
	}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	proof, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil || proof.attempt != expected {
		t.Fatal("original owner evidence absent", e)
	}
	originalBase, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	originalHost, e := originalBase.OpenRoot(expected.HostID)
	if e != nil {
		originalBase.Close()
		t.Fatal(e)
	}
	beforeHost := residentStatusTree(t, originalHost.Name())
	if e := errors.Join(originalHost.Close(), originalBase.Close()); e != nil {
		t.Fatal(e)
	}
	provider := &b87RecoveryProvider{t: t, mode: "recovered"}
	watcher := Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	recovered, e := watcher.WatchResidentSafeTurnRecovery(ctx, scope, expected, 5*time.Second, exited)
	var waiting *ports.WaitingApprovalError
	if recovered.Status != "recovery_returned" || recovered.Recovery == nil || recovered.Recovery.RunID != workerID || !errors.As(e, &waiting) || provider.calls != 1 {
		t.Fatal(recovered, e)
	}
	ask := current()
	if ask.Workflow.PendingApproval == nil || ask.Workflow.PendingApproval.RunID != workerID || b91TailStarted(ask) {
		t.Fatal("recovery not exact original pending Ask")
	}
	if _, e := os.Lstat(filepath.Join(scope.Workspace, b91MarkerPath)); !os.IsNotExist(e) {
		t.Fatal("unapproved patch exists", e)
	}
	baseDecision := func(v TaskView, stage string) b91DecisionProof {
		t.Helper()
		p := b91DecisionProof{Scope: scope, TaskID: v.ID, WorkflowID: options.WorkflowID, Sequence: v.Workflow.Sequence, Revision: v.Revision, Stage: stage}
		if x := v.Workflow.PendingApproval; x != nil {
			p.RunID, p.OperationID, p.Fingerprint = x.RunID, x.OperationID, x.Fingerprint
		}
		return p
	}
	reject := func(p b91DecisionProof) {
		t.Helper()
		p.Reject = true
		before := current()
		tree := residentStatusTree(t, scope.StateDir)
		b91ColdDecision(t, p)
		after := current()
		if !reflect.DeepEqual(before, after) {
			t.Fatal("invalid decision changed original projection", p.Stage)
		}
		assertB87DurableStateUnchanged(t, original.WorkspaceHash, tree, residentStatusTree(t, scope.StateDir), p.Stage)
	}
	workerDecision := baseDecision(ask, "worker")
	wrong := workerDecision
	wrong.Fingerprint = "sha256:" + strings.Repeat("a", 64)
	reject(wrong)
	wrong = workerDecision
	wrong.Sequence++
	reject(wrong)
	b91ColdDecision(t, workerDecision)
	programAsk := current()
	if programAsk.Workflow.ResumeIndex != 1 || programAsk.Workflow.PendingApproval == nil || programAsk.Workflow.Steps[0].State != string(workflow.StepSucceeded) ||
		programAsk.Workflow.Steps[0].RunID != workerID || programAsk.Workflow.PendingApproval.RunID == workerID {
		t.Fatal("separate Program Ask missing", programAsk.Workflow)
	}
	if p, e := os.ReadFile(filepath.Join(scope.Workspace, b91MarkerPath)); e != nil || string(p) != b91MarkerText {
		t.Fatal("original patch not exact", e)
	}
	programID := programAsk.Workflow.PendingApproval.RunID
	programPre := read(programID)
	for _, ev := range programPre {
		if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventModelRequestStarted {
			t.Fatal("unapproved Program executed or asked model")
		}
	}
	reject(workerDecision)
	programDecision := baseDecision(programAsk, "program")
	wrong = programDecision
	wrong.OperationID = workerDecision.OperationID
	reject(wrong)
	b91ColdDecision(t, programDecision)
	gate := current()
	report := gate.Workflow.Verification
	if gate.State != "active" || gate.Workflow.Phase != "waiting_human" || gate.Workflow.ResumeIndex != 3 || gate.Workflow.Finished || gate.Workflow.PendingApproval != nil ||
		report == nil || report.Evaluation.Verdict != contract.VerdictPassed || report.WorkerRunID != workerID || report.ProgramRunID != programID || report.ReviewRunID == "" ||
		report.ReviewRunID == workerID || report.ReviewRunID == programID {
		t.Fatal("independent report/acceptance gate missing", gate.Workflow)
	}
	reviewID := report.ReviewRunID
	for i, expectedRun := range []domain.RunID{workerID, programID, reviewID} {
		if len(gate.Workflow.Steps[i].Attempts) != 1 || gate.Workflow.Steps[i].RunID != expectedRun {
			t.Fatal("repeated or wrong original step attempt")
		}
	}
	finalWorker := read(workerID)
	if len(finalWorker) <= len(prior) || !reflect.DeepEqual(prior, finalWorker[:len(prior)]) {
		t.Fatal("recovery replaced original prior journal")
	}
	workerOps, workerModels, workerPatch, programStarts, programOutput, reviewReads, reviewModels := 0, 0, 0, 0, 0, 0, 0
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b91MarkerText)))
	for _, ev := range finalWorker {
		switch ev.Type {
		case domain.EventOperationStarted:
			workerOps++
		case domain.EventModelRequestStarted:
			workerModels++
		case domain.EventOperationSucceeded:
			var x struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if json.Unmarshal(ev.Payload, &x) != nil {
				t.Fatal("bad original operation")
			}
			if x.ToolName == "apply_patch" {
				if ev.OperationID == nil || *ev.OperationID != workerDecision.OperationID || !x.Result.OK || x.Result.SHA256 != sha {
					t.Fatal("wrong original authorized patch")
				}
				workerPatch++
			}
		}
	}
	if workerOps != 2 || workerModels != 3 || workerPatch != 1 {
		t.Fatal("original Worker replayed operation or exceeded budget", workerOps, workerModels, workerPatch)
	}
	for _, ev := range read(programID) {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			t.Fatal("Program requested model")
		case domain.EventOperationStarted:
			if ev.OperationID == nil || *ev.OperationID != programDecision.OperationID {
				t.Fatal("wrong Program operation")
			}
			programStarts++
		case domain.EventOperationSucceeded:
			var x struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			var data struct {
				Argv         []string `json:"argv"`
				Stdout       string   `json:"stdout"`
				ExitCode     int      `json:"exit_code"`
				OutputCapped bool     `json:"output_capped"`
			}
			if ev.OperationID == nil || *ev.OperationID != programDecision.OperationID || json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "exec_command" || !x.Result.OK ||
				x.Result.Truncated || json.Unmarshal(x.Result.Data, &data) != nil || !reflect.DeepEqual(data.Argv, check.Argv) || data.Stdout != b91MarkerText+"\n" || data.ExitCode != 0 || data.OutputCapped {
				t.Fatal("original fixed Program evidence mismatch")
			}
			programOutput++
		}
	}
	for _, ev := range read(reviewID) {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			reviewModels++
		case domain.EventOperationSucceeded:
			var x struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			var data struct {
				Path, Content string
				Offset        int64
				TotalBytes    int64 `json:"total_bytes"`
			}
			if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "read_file" || !x.Result.OK || x.Result.Truncated || x.Result.SHA256 != sha || json.Unmarshal(x.Result.Data, &data) != nil ||
				data.Path != b91MarkerPath || data.Content != b91MarkerText || data.Offset != 0 || data.TotalBytes != int64(len(b91MarkerText)) || x.Result.Bytes != data.TotalBytes {
				t.Fatal("independent review original raw read mismatch")
			}
			reviewReads++
		}
	}
	if programStarts != 1 || programOutput != 1 || reviewReads != 1 || reviewModels != 2 {
		t.Fatal("independent Program/Review evidence incomplete")
	}
	complete := baseDecision(gate, "complete")
	complete.RunID = reviewID
	reject(complete) // Task cannot be accepted ahead of workflow
	accept := baseDecision(gate, "accept")
	accept.EvidenceDigest, e = workflowVerificationDigest(report)
	if e != nil {
		t.Fatal(e)
	}
	wrong = accept
	wrong.EvidenceDigest = "sha256:" + strings.Repeat("b", 64)
	reject(wrong)
	b91ColdDecision(t, accept)
	finished := current()
	if finished.State != "active" || !finished.Workflow.Finished || finished.Workflow.FinishState != "completed" || finished.Workflow.Steps[3].State != string(workflow.StepSucceeded) {
		t.Fatal("workflow approval conflated with Task acceptance", finished)
	}
	complete = baseDecision(finished, "complete")
	complete.RunID = workerID
	reject(complete)
	complete.RunID = reviewID
	wrong = complete
	wrong.Revision++
	reject(wrong)
	b91ColdDecision(t, complete)
	accepted := current()
	if accepted.State != "completed" || accepted.Revision != finished.Revision+1 || accepted.Completion == nil || accepted.Completion.RunID != reviewID {
		t.Fatal("missing explicit original Task completion", accepted)
	}
	source, _, e := s.ReadAcceptedTaskCriterion(ctx, scope, accepted.ID, accepted.Revision, "criterion")
	if e != nil || source.ReviewRunID != string(reviewID) || source.TaskID != accepted.ID || !contract.ValidEvidenceDigest(source.EvidenceSHA256) {
		t.Fatal("actual independent accepted criterion not retained", e)
	}
	reject(complete)
	runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
	if e != nil || len(runs) != 3 {
		t.Fatal("original chain did not conserve exact three Runs", runs, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	host, e := base.OpenRoot(expected.HostID)
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	if e := VerifyResidentHostDispatch(base, host, expected, proof.digest); e != nil {
		t.Fatal("original resident dispatch proof rewritten", e)
	}
	if !reflect.DeepEqual(beforeHost, residentStatusTree(t, host.Name())) {
		t.Fatal("original host receipt bytes/inventory changed across approved decisions")
	}
	t.Logf("original resident worker=%s logical=3, original Program=%s physical command=1, independent Review=%s logical=2; original Task accepted at revision %d", workerID, programID, reviewID, accepted.Revision)
}

// Test-only condition: recovery must stop at its original worker gate, no tail.
func b91TailStarted(v TaskView) bool {
	for _, x := range v.Workflow.Steps[1:] {
		if x.RunID != "" || len(x.Attempts) != 0 {
			return true
		}
	}
	return false
}
