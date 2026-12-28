//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestManualHostAcceptancePinnedTwoLocksV1(t *testing.T) {
	scope := TaskScope{StateDir: t.TempDir()}
	hash := "supervisor-fixture-hash"
	id := workflow.ID("wf_supervisor")
	wp, fp := workspaceLockPath(scope.StateDir, hash), workflowInstanceLockPath(scope.StateDir, hash, id)
	for _, p := range []string{wp, fp} {
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
	wi, e := os.Lstat(wp)
	if e != nil {
		t.Fatal(e)
	}
	fi, e := os.Lstat(fp)
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range []struct {
		path string
		info os.FileInfo
	}{{fp, fi}, {wp, wi}} {
		held, e := lock.AcquireExistingPinned(p.path, p.info)
		if e != nil {
			t.Fatal(e)
		}
		if release, e := manualHostAcceptanceLeaseV1(scope, hash, id, wi, fi); e != lock.ErrHeld || release != nil {
			t.Fatal("original held lock not exact busy", e)
		}
		if e = held.Release(); e != nil {
			t.Fatal(e)
		}
		// The attempt at both locks never leaves the first held when the
		// second couldn't be acquired.
		w, e := lock.AcquireExistingPinned(fp, fi)
		if e != nil {
			t.Fatal("instance lock leaked", e)
		}
		if e = w.Release(); e != nil {
			t.Fatal(e)
		}
	}
	release, e := manualHostAcceptanceLeaseV1(scope, hash, id, wi, fi)
	if e != nil || release == nil {
		t.Fatal("pinned original pair refused", e)
	}
	for _, p := range []struct {
		path string
		info os.FileInfo
	}{{wp, wi}, {fp, fi}} {
		if l, e := lock.AcquireExistingPinned(p.path, p.info); !errors.Is(e, lock.ErrHeld) || l != nil {
			t.Fatal("original observation lock not actually held", e)
		}
	}
	if e = release(); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(fp, fp+".old"); e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(fp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	if release, e = manualHostAcceptanceLeaseV1(scope, hash, id, wi, fi); e == nil || errors.Is(e, lock.ErrHeld) || release != nil {
		t.Fatal("replaced same-name original workflow lock accepted", e)
	}
	if e = os.Remove(fp); e != nil {
		t.Fatal(e)
	}
	if release, e = manualHostAcceptanceLeaseV1(scope, hash, id, wi, fi); e == nil || release != nil {
		t.Fatal("absent original lock accepted", e)
	}
	if _, e = os.Lstat(fp); !os.IsNotExist(e) {
		t.Fatal("read-only observation created lock", e)
	}
}

func TestManualHostAcceptanceOriginalFourStepsV1(t *testing.T) {
	v := TaskView{Task: Task{ID: "task_a", WorkspaceHash: "hash", WorkflowBinding: &task.WorkflowBinding{WorkflowID: "wf_a", DefinitionID: "def_a", DefinitionRevision: 1, ConfigFingerprint: "cfg"}}, Workflow: &WorkflowStatusView{Sequence: 1, Steps: make([]WorkflowStepView, 4)}}
	ref := taskWorkflowDefinitionRef(*v.WorkflowBinding)
	s := &workflow.Snapshot{WorkflowID: "wf_a", TaskID: "task_a", WorkspaceHash: "hash", ConfigFingerprint: "cfg", Definition: &ref, LastSeq: 1, Specs: []workflow.StepSpec{{ID: taskWorkerStepID, Kind: workflow.StepKindExecute}, {ID: taskProgramStepID, Kind: workflow.StepKindVerify}, {ID: taskReviewStepID, Kind: workflow.StepKindReview}, {ID: "accept", Kind: workflow.StepKindAccept}}, Attempts: map[string][]workflow.Attempt{}}
	h := []workflow.Event{{}}
	if !manualHostAcceptanceSnapshotV1(v, s, h) {
		t.Fatal("original four-step structural oracle failed")
	}
	for _, mutate := range []func(*workflow.Snapshot){
		func(s *workflow.Snapshot) { s.Paused = true },
		func(s *workflow.Snapshot) { s.LastRetry = &workflow.RetryPayload{} },
		func(s *workflow.Snapshot) { s.RequiresReconcile = []string{"worker"} },
		func(s *workflow.Snapshot) { s.TaskID = "other" },
		func(s *workflow.Snapshot) { s.LastSeq++ },
		func(s *workflow.Snapshot) { s.Specs[3].Kind = workflow.StepKindReview },
		func(s *workflow.Snapshot) { s.Attempts[taskWorkerStepID] = []workflow.Attempt{{}, {}} },
	} {
		copy := *s
		copy.Specs = append([]workflow.StepSpec(nil), s.Specs...)
		copy.Attempts = map[string][]workflow.Attempt{}
		mutate(&copy)
		if manualHostAcceptanceSnapshotV1(v, &copy, h) {
			t.Fatal("changed original scope/phase/attempt structurally accepted")
		}
	}
	// Structural checks are not sufficient to certify any synthetic Run.
	// Actual original independent acceptance is covered by the physical E2E.
}

type manualHostAcceptanceAskProviderV1 struct {
	calls int
}

func (p *manualHostAcceptanceAskProviderV1) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	if p.calls != 1 {
		return errors.New("unexpected synthetic request")
	}
	call := &ports.ToolCall{ID: "b100-observation-original-ask", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"never-unapproved.txt","mode":"create","content":"fixture marker"}`)}
	if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "tool_calls"})
}

// Use the actual prepared Task, Workflow and durable original Worker Ask, not
// a synthetic view. Count real lease acquisitions through the private observer
// seam: polling the human gate must never compete with its approval writer.
func TestManualHostAcceptanceKnownGateDoesNotTakeWriterLocksV1(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	home, workspace, state := physical(), physical(), physical()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, "yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost"} {
		t.Setenv(k, v)
	}
	http := newPublicParallelV2HTTPFixture(t, workspace)
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL, cfg.Provider.Model = http.endpoint, http.model
	cfg.Provider.Admission, cfg.Provider.APIKeyEnv = config.ProviderAdmissionRequired, taskParallelNoCredentialV2
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.Capability.StopReasons = []string{"stop", "tool_calls"}
	cfg.Policy.EnvAllow, cfg.Verification.VolatilePaths = nil, nil
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	scope := TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
	ctx := t.Context()
	s := Service{}
	probeService := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != http.endpoint || c.Provider.Model != http.model || c.Provider.APIKeyEnv != taskParallelNoCredentialV2 {
			return nil, errors.New("unexpected synthetic admission scope")
		}
		return s.providerWithRequestPolicy(c, workspace, refuseBuilderRedirect, true, true)
	}}
	probe, e := probeService.CheckProvider(ctx, CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if e != nil || probe.Result != ProviderProbePass || probe.ToolRoundtrip != ToolRoundtripOK || http.stats().Probe != 2 {
		t.Fatal("actual synthetic admission", probe, e)
	}
	if _, e = s.ConfirmProviderAdmission(ctx, ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "synthetic original observation admission"}); e != nil {
		t.Fatal(e)
	}
	created, e := s.CreateTask(ctx, scope, TaskDefinition{Goal: "Original finite observation fixture", Criteria: []contract.AcceptanceCriterion{{ID: "one", Statement: "fixed local check", Required: true, Checks: []string{"check"}}}})
	if e != nil {
		t.Fatal(e)
	}
	plan, e := s.PreviewTaskPlanWithLimit(ctx, scope, created.ID, 0, 4)
	if e != nil {
		t.Fatal(e)
	}
	def, e := s.SaveTaskPlanWithLimit(ctx, scope, created.ID, created.Revision, 0, plan.Digest, 4)
	if e != nil {
		t.Fatal(e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: created.Revision, DefinitionRevision: def.Revision, Digest: plan.Digest}
	admission, e := s.CheckSingleTaskPlanAdmission(ctx, scope, created.ID, anchor)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := s.PrepareReviewedTaskWorkflow(ctx, scope, created.ID, anchor, admission.ConfigFingerprint)
	if e != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached {
		t.Fatal(prepared, e)
	}
	entry := RuntimeHostSupervisedAnchor{Task: prepared.ID, Revision: prepared.Revision, Workflow: prepared.WorkflowBinding.WorkflowID, DefinitionRevision: def.Revision}
	provider := &manualHostAcceptanceAskProviderV1{}
	runner := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != http.endpoint || c.Provider.Model != http.model {
			return nil, errors.New("unexpected execution scope")
		}
		return provider, nil
	}}
	v, startErr := runner.StartManualHostPreparedTask(ctx, scope, prepared.ID, manualHostAcceptanceOptionsV1(entry))
	var waiting *ports.WaitingApprovalError
	if !errors.As(startErr, &waiting) || waiting == nil || provider.calls != 1 {
		t.Fatal("actual original Ask required", v, startErr, provider.calls)
	}
	watch, e := s.BeginManualHostAcceptanceWatchV1(ctx, scope, entry, v, startErr)
	if e != nil || watch == nil {
		t.Fatal("actual original observation token", e)
	}
	acquisitions := 0
	acquire := func(scope TaskScope, hash string, id workflow.ID, wi, fi os.FileInfo) (func() error, error) {
		acquisitions++
		return manualHostAcceptanceLeaseV1(scope, hash, id, wi, fi)
	}
	if accepted, e := s.observeManualHostAcceptanceV1(ctx, scope, watch, acquire); accepted || e != nil || acquisitions != 0 {
		t.Fatalf("known original gate observation competed for writer locks: accepted=%v err=%v acquisitions=%d", accepted, e, acquisitions)
	}
	// A real independent writer can own both original locks. The stable gate
	// hint must not even attempt an exclusive acquisition while waiting.
	held, e := manualHostAcceptanceLeaseV1(scope, watch.hash, workflow.ID(entry.Workflow), watch.lockInfo, watch.workflowLockInfo)
	if e != nil {
		t.Fatal(e)
	}
	accepted, observeErr := s.observeManualHostAcceptanceV1(ctx, scope, watch, acquire)
	releaseErr := held()
	if accepted || observeErr != nil || releaseErr != nil || acquisitions != 0 {
		t.Fatal("original writer displaced or sampled under exclusive observer lock", accepted, observeErr, releaseErr, acquisitions)
	}
	// Inconsistent original proof must use the definitive locked sample,
	// and must not become a benign hint merely because an Ask exists.
	wrong := *watch
	wrong.workerHead = "not-original"
	if accepted, e := s.observeManualHostAcceptanceV1(ctx, scope, &wrong, acquire); accepted || e == nil || acquisitions != 1 {
		t.Fatal("wrong original proof avoided definitive rejection", accepted, e, acquisitions)
	}
	cold, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || !reflect.DeepEqual(v, cold) || provider.calls != 1 {
		t.Fatal("observer changed original task", e, provider.calls)
	}
	if _, e = os.Lstat(filepath.Join(workspace, "never-unapproved.txt")); !os.IsNotExist(e) {
		t.Fatal("observer executed original unapproved patch", e)
	}
	// A genuine user pause remains a definitive rejection, not indefinite
	// wait on an obsolete observed Ask.
	if _, e = s.PauseWorkflow(ctx, WorkflowControlOptions{Scope: WorkflowScope(scope), WorkflowID: workflow.ID(entry.Workflow), Sequence: cold.Workflow.Sequence, Reason: "explicit original pause"}); e != nil {
		t.Fatal(e)
	}
	if accepted, e := s.observeManualHostAcceptanceV1(ctx, scope, watch, acquire); accepted || e == nil || acquisitions != 2 {
		t.Fatal("actual original pause avoided locked stop", accepted, e, acquisitions)
	}
	if provider.calls != 1 || http.stats().Probe != 2 {
		t.Fatal("observer sent or admitted a request", provider.calls, http.stats())
	}
	t.Log("Actual ordinary prepared original Worker Ask: zero observer lease attempts before and during real original writer ownership; mismatched proof and durable pause require locked rejection, no effect/model replay.")
}
