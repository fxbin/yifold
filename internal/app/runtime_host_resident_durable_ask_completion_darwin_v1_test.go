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

const b94ProofEnv = "YIFOLD_B94_ISOLATED_DURABLE_ASK"
const b94Sentinel = "B94 original resident durable Ask v1"

type b94Proof struct {
	Sentinel, Stage, ConfigFingerprint string
	Scope                              TaskScope
	TaskID                             TaskID
	WorkflowID                         workflow.ID
	Sequence                           uint64
	RunID                              domain.RunID
}

type b94Provider struct {
	first, second *b87RecoveryProvider
	calls         int
}

func (p *b94Provider) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	switch p.calls {
	case 1:
		return p.first.Stream(ctx, req, emit)
	case 2:
		return p.second.Stream(ctx, req, emit)
	default:
		return errors.New("unexpected additional original model response")
	}
}

func TestB94DurableAskChild(t *testing.T) {
	path := os.Getenv(b94ProofEnv)
	if path == "" {
		t.Skip("isolated original durable Ask child only")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "b94-proof.json" {
		t.Fatal("invalid proof path")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var q b94Proof
	if json.Unmarshal(raw, &q) != nil || q.Sentinel != b94Sentinel || q.ConfigFingerprint != q.Scope.Config.Fingerprint() || !strings.HasPrefix(q.Scope.Config.Provider.BaseURL, "http://127.0.0.1:") || q.TaskID == "" || q.WorkflowID == "" {
		t.Fatal("invalid isolated proof")
	}
	ctx := t.Context()
	if q.Stage == "resume" {
		denied := &b88TerminalForbiddenStream{}
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) { return denied, nil }}
		_, e := s.WorkflowResume(ctx, WorkflowResumeOptions{Workspace: q.Scope.Workspace, StateDir: q.Scope.StateDir, Config: q.Scope.Config, WorkflowID: q.WorkflowID, Sequence: q.Sequence})
		var waiting *ports.WaitingApprovalError
		if !errors.As(e, &waiting) || waiting.RunID != q.RunID || waiting.OperationID == "" || waiting.Fingerprint == "" || denied.calls != 0 {
			t.Fatal("original cold resume did not recover exact Ask without model", e, denied.calls)
		}
		t.Logf("explicit cold WorkflowResume: original run=%s op=%s synthetic Stream=0", waiting.RunID, waiting.OperationID)
		return
	}
	if q.Stage != "response" && q.Stage != "ask" {
		t.Fatal("invalid fault stage")
	}
	s := Service{}
	prepared, e := s.GetTask(ctx, q.Scope, q.TaskID)
	if e != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.WorkflowBinding.WorkflowID != string(q.WorkflowID) {
		t.Fatal("wrong original task", e)
	}
	control, lease, base, host, attempt, digest := newStatusLaunch(t, q.Scope, prepared, b87RecoveryHostID)
	if e = lease.RecordOwner(attempt.HostID, attempt.Selection, digest); e != nil {
		t.Fatal(e)
	}
	if e = s.RecordResidentHostDispatch(ctx, q.Scope, control, lease, base, host, attempt, digest); e != nil {
		t.Fatal(e)
	}
	provider := &b94Provider{first: &b87RecoveryProvider{t: t, mode: "closed"}, second: &b87RecoveryProvider{t: t, mode: "recovered"}}
	service := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != q.Scope.Config.Provider.BaseURL || c.Provider.Model != q.Scope.Config.Provider.Model {
			return nil, errors.New("wrong isolated provider")
		}
		return provider, nil
	}}
	sink := func(ev domain.Event) {
		if (q.Stage == "response" && ev.Type == domain.EventModelResponseFinished && provider.calls == 2) || (q.Stage == "ask" && ev.Type == domain.EventApprovalRequested) {
			if provider.calls != 2 || provider.first.calls != 1 || provider.second.calls != 1 {
				os.Exit(97)
			}
			// Only a separately observed original EventSink after actual Append+Apply admits this test fault.
			if e := os.WriteFile(path+".ready", []byte(fmt.Sprintf("%s %d %s stream=2", ev.Type, ev.Seq, ev.EventHash)), 0600); e != nil {
				os.Exit(97)
			}
			for {
				time.Sleep(time.Second)
			} // only parent kills/reaps this isolated child
		}
	}
	_, e = service.startResidentPreparedTaskWithLaunchRecord(ctx, q.Scope, control, lease, base, host, attempt, digest, sink)
	t.Fatal("did not reach actual original persisted interruption", e)
}

func b94Command(t *testing.T, q b94Proof) (*exec.Cmd, string) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "b94-proof.json")
	q.Sentinel = b94Sentinel
	q.ConfigFingerprint = q.Scope.Config.Fingerprint()
	raw, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestB94DurableAskChild$", "-test.v")
	cmd.Dir = dir
	home := os.Getenv("HOME")
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + filepath.Join(home, "yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=/tmp", "TZ=UTC", b94ProofEnv + "=" + path}
	return cmd, path
}

func TestB94ResidentDurableAskThroughOriginalAcceptance(t *testing.T) {
	for _, stage := range []string{"response", "ask"} {
		t.Run(stage, func(t *testing.T) { b94Run(t, stage) })
	}
}

func b94Run(t *testing.T, stage string) {
	t.Helper()
	check := config.VerificationCommand{ID: "check", Argv: []string{"/usr/bin/grep", "-Fx", b91MarkerText, b91MarkerPath}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}
	scope, prepared, options := residentFirstDispatchFixtureWithCheck(t, 5, "", check, "verify exact approved marker")
	ctx := t.Context()
	s := Service{}
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	workspaceBefore := residentStatusTree(t, scope.Workspace)
	expected := b89WatchExpected(t, scope, prepared)
	cmd, path := b94Command(t, b94Proof{Stage: stage, Scope: scope, TaskID: prepared.ID, WorkflowID: options.WorkflowID})
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	exited := make(chan struct{})
	returned := make(chan error, 1)
	go func() { returned <- cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		select {
		case <-exited:
		default:
			_ = cmd.Process.Kill()
			<-exited
		}
	})
	deadline := time.Now().Add(8 * time.Second)
	var marker []byte
	for {
		var e error
		marker, e = os.ReadFile(path + ".ready")
		if e == nil {
			break
		}
		if !os.IsNotExist(e) {
			t.Fatal(e)
		}
		select {
		case <-exited:
			t.Fatal("child exited before actual durable boundary", <-returned)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("resident fault did not reach durable edge")
		}
		time.Sleep(10 * time.Millisecond)
	}
	current := func() TaskView {
		t.Helper()
		x, e := s.GetTask(ctx, scope, prepared.ID)
		if e != nil || x.Workflow == nil || x.Workflow.WorkflowID != string(options.WorkflowID) || x.WorkflowBinding == nil || x.WorkflowBinding.MaxModelRequests != 5 {
			t.Fatal("original Task unavailable", x, e)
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
		xs, e := j.Load(ctx, id)
		if e != nil || len(xs) == 0 {
			t.Fatal(id, e)
		}
		return xs
	}
	prior := read(workerID)
	last := prior[len(prior)-1]
	wantType := domain.EventModelResponseFinished
	if stage == "ask" {
		wantType = domain.EventApprovalRequested
	}
	if last.Type != wantType || string(marker) != fmt.Sprintf("%s %d %s stream=2", last.Type, last.Seq, last.EventHash) || b91TailStarted(original) {
		t.Fatal("ready marker disagrees with actual cold original head", string(marker), last.Type, last.Seq, last.EventHash)
	}
	type responsePayload struct {
		ToolCalls []ports.ToolCall `json:"tool_calls"`
	}
	var patchCall ports.ToolCall
	var patchTurn domain.TurnID
	var priorReadOp domain.OperationID
	originalRequests, originalResponses, patchProposals, patchAsks := 0, 0, 0, 0
	for _, ev := range prior {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			originalRequests++
		case domain.EventModelResponseFinished:
			originalResponses++
			var p responsePayload
			if json.Unmarshal(ev.Payload, &p) != nil {
				t.Fatal("bad actual response")
			}
			for _, c := range p.ToolCalls {
				if c.Name == "apply_patch" {
					if patchCall.ID != "" || ev.TurnID == nil {
						t.Fatal("duplicate/unknown actual response")
					}
					patchCall = c
					patchTurn = *ev.TurnID
				}
			}
		case domain.EventToolCallProposed:
			var p struct {
				CallID   string `json:"call_id"`
				ToolName string `json:"tool_name"`
			}
			if json.Unmarshal(ev.Payload, &p) != nil {
				t.Fatal("bad proposal")
			}
			if p.ToolName == "apply_patch" {
				patchProposals++
			} else if p.ToolName == "read_file" && ev.OperationID != nil {
				priorReadOp = *ev.OperationID
			}
		case domain.EventApprovalRequested:
			patchAsks++
		}
	}
	assertNoEffect := func(x TaskView, events []domain.Event) {
		t.Helper()
		if x.Revision != original.Revision || x.Workflow.Steps[0].RunID != workerID || b91TailStarted(x) || !reflect.DeepEqual(workspaceBefore, residentStatusTree(t, scope.Workspace)) {
			t.Fatal("scope/identity/effect changed before explicit approval")
		}
		for _, ev := range events {
			if ev.TurnID != nil && *ev.TurnID == patchTurn && (ev.Type == domain.EventOperationStarted || ev.Type == domain.EventApprovalGranted || ev.Type == domain.EventOperationReconciled) {
				t.Fatal("unexpected authorization/effect/reconciliation in original patch turn", ev.Type)
			}
		}
	}
	var patchArgs map[string]string
	if originalRequests != 2 || originalResponses != 2 || patchCall.ID != "new-patch-ask" || patchTurn == "" || priorReadOp == "" || json.Unmarshal(patchCall.Arguments, &patchArgs) != nil || !reflect.DeepEqual(patchArgs, map[string]string{"path": b91MarkerPath, "mode": "create", "content": b91MarkerText}) {
		t.Fatal("expected paid exact original model response missing", originalRequests, originalResponses, patchCall)
	}
	if stage == "response" && (patchProposals != 0 || patchAsks != 0 || original.Workflow.PendingApproval != nil) || stage == "ask" && (patchProposals != 1 || patchAsks != 1 || original.Workflow.PendingApproval == nil) {
		t.Fatal("wrong original fault window", patchProposals, patchAsks, original.Workflow.PendingApproval)
	}
	assertNoEffect(original, prior)
	if e := cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	<-exited
	var dead *exec.ExitError
	if e := <-returned; !errors.As(e, &dead) || dead.ProcessState.Exited() {
		t.Fatal("original child not killed/reaped by test", e)
	}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	proof, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil || proof.attempt != expected {
		t.Fatal("original resident proof missing", e)
	}
	status, e := s.InspectResidentHostDispatchStatus(ctx, scope.Workspace, scope.StateDir, expected.HostID)
	if e != nil || status.Status != "dispatch_recorded" || !status.OwnerRecorded || status.ResultExitCode != nil {
		t.Fatal(status, e)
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
	if e = errors.Join(originalHost.Close(), originalBase.Close()); e != nil {
		t.Fatal(e)
	}
	blocked := &b88TerminalForbiddenStream{}
	watcher := Service{NewProvider: func(config.Config) (ports.Provider, error) { return blocked, nil }}
	if o, e := watcher.WatchResidentSafeTurnRecovery(ctx, scope, expected, 5*time.Second, exited); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || o.Status != "recovery_unconfirmed" || o.Recovery != nil {
		t.Fatal("safe closed-turn watch adopted open turn", o, e)
	}
	if o, e := watcher.WatchResidentTerminalRecovery(ctx, scope, expected, 5*time.Second, exited); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || o.Status != "recovery_unconfirmed" || o.Recovery != nil || blocked.calls != 0 {
		t.Fatal("terminal watch adopted open turn", o, e, blocked.calls)
	}
	if !reflect.DeepEqual(prior, read(workerID)) {
		t.Fatal("blocked automatic modes changed original journal")
	}
	beforeResume := current()
	assertNoEffect(beforeResume, prior)
	var once []domain.Event
	for i := 0; i < 2; i++ {
		resume, _ := b94Command(t, b94Proof{Stage: "resume", Scope: scope, TaskID: prepared.ID, WorkflowID: options.WorkflowID, Sequence: current().Workflow.Sequence, RunID: workerID})
		if out, e := resume.CombinedOutput(); e != nil {
			t.Fatalf("actual original cold resume %d: %v\n%s", i, e, out)
		} else {
			t.Logf("%s", out)
		}
		observed := read(workerID)
		if i == 0 {
			once = observed
		} else if !reflect.DeepEqual(once, observed) {
			t.Fatal("repeat cold resume modified original recovered Ask journal")
		}
	}
	ask := current()
	if ask.Workflow.PendingApproval == nil || ask.Workflow.PendingApproval.RunID != workerID {
		t.Fatal("cold original Ask unavailable")
	}
	if stage == "ask" && !reflect.DeepEqual(original.Workflow.PendingApproval, ask.Workflow.PendingApproval) {
		t.Fatal("durable original Ask replaced")
	}
	afterResume := read(workerID)
	if stage == "ask" && !reflect.DeepEqual(prior, afterResume) {
		t.Fatal("already durable Ask journal modified by cold resume")
	}
	assertNoEffect(ask, afterResume)
	if len(afterResume) < len(prior) || !reflect.DeepEqual(prior, afterResume[:len(prior)]) {
		t.Fatal("cold resume rewrote original prefix")
	}
	pc, pa, models := 0, 0, 0
	for _, ev := range afterResume {
		if ev.Type == domain.EventModelRequestStarted {
			models++
		}
		if ev.TurnID == nil || *ev.TurnID != patchTurn {
			continue
		}
		if ev.Type == domain.EventToolCallProposed {
			var p struct {
				CallID    string          `json:"call_id"`
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(ev.Payload, &p) != nil || p.CallID != patchCall.ID || p.ToolName != patchCall.Name || !reflect.DeepEqual(p.Arguments, patchCall.Arguments) || ev.OperationID == nil || *ev.OperationID != ask.Workflow.PendingApproval.OperationID {
				t.Fatal("wrong original paid proposal", p)
			}
			pc++
		}
		if ev.Type == domain.EventApprovalRequested {
			if ev.OperationID == nil || *ev.OperationID != ask.Workflow.PendingApproval.OperationID {
				t.Fatal("wrong actual original Ask")
			}
			pa++
		}
	}
	if pc != 1 || pa != 1 || models != 2 {
		t.Fatal("cold resume repeated original response/proposal or Ask", pc, pa, models)
	}
	t.Logf("actual child killed/reaped at %s seq=%d hash=%s; original worker=%s, cold repeated explicit resume only Ask op=%s, original physical substitute Stream=2, recovery Stream=0, patch start=0", stage, last.Seq, last.EventHash, workerID, ask.Workflow.PendingApproval.OperationID)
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
	wrong.OperationID = priorReadOp
	reject(wrong)
	wrong = workerDecision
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
	workerOps, workerModels, workerPatch, workerGrants, programStarts, programOutput, reviewReads, reviewModels := 0, 0, 0, 0, 0, 0, 0, 0
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b91MarkerText)))
	for _, ev := range finalWorker {
		switch ev.Type {
		case domain.EventOperationStarted:
			workerOps++
		case domain.EventApprovalGranted:
			if ev.OperationID == nil || *ev.OperationID != workerDecision.OperationID {
				t.Fatal("wrong original approval grant")
			}
			workerGrants++
		case domain.EventOperationReconciled:
			t.Fatal("no unknown side effect needed reconciliation")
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
	if workerOps != 2 || workerModels != 3 || workerPatch != 1 || workerGrants != 1 {
		t.Fatal("original Worker replayed operation or exceeded budget", workerOps, workerModels, workerPatch, workerGrants)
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
