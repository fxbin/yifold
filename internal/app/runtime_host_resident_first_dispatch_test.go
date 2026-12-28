//go:build darwin

package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// 真实准备、两程本机合成准入及原宿主领取。不会调用真实模型或接触用户配置。
func residentFirstDispatchFixture(t *testing.T) (TaskScope, TaskView, PreparedTaskFirstStartOptions) {
	t.Helper()
	return residentFirstDispatchFixtureWithLimits(t, 4, "")
}

func residentFirstDispatchFixtureWithLimits(t *testing.T, limit uint64, wall string) (TaskScope, TaskView, PreparedTaskFirstStartOptions) {
	t.Helper()
	return residentFirstDispatchFixtureWithCheck(t, limit, wall,
		config.VerificationCommand{ID: "check", Argv: []string{"/usr/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024},
		"fixed local verification")
}

func residentFirstDispatchFixtureWithCheck(t *testing.T, limit uint64, wall string, check config.VerificationCommand, statement string) (TaskScope, TaskView, PreparedTaskFirstStartOptions) {
	t.Helper()
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	home, workspace, state := physical(), physical(), physical()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, "yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"),
		"HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost"} {
		t.Setenv(k, v)
	}
	if _, e := os.Lstat(filepath.Join(home, ".yifold")); !os.IsNotExist(e) {
		t.Fatal("expected isolated user root", e)
	}
	http := newPublicParallelV2HTTPFixture(t, workspace)
	cfg := withTestProvider(config.Defaults())
	if wall != "" {
		cfg.Budget.MaxWallTime = wall
	}
	cfg.Provider.BaseURL, cfg.Provider.Model = http.endpoint, http.model
	cfg.Provider.Admission, cfg.Provider.APIKeyEnv = config.ProviderAdmissionRequired, taskParallelNoCredentialV2
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.Capability.StopReasons = []string{"stop", "tool_calls"}
	cfg.Policy.EnvAllow = nil
	cfg.Verification.VolatilePaths = nil
	cfg.Verification.Commands = []config.VerificationCommand{check}
	scope := TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
	probe := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != http.endpoint || c.Provider.Model != http.model || c.Provider.APIKeyEnv != taskParallelNoCredentialV2 {
			return nil, errors.New("unexpected synthetic provider scope")
		}
		return (Service{}).providerWithRequestPolicy(c, workspace, refuseBuilderRedirect, true, true)
	}}
	ctx := t.Context()
	result, e := probe.CheckProvider(ctx, CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if e != nil || result.Result != ProviderProbePass || result.ToolRoundtrip != ToolRoundtripOK || !result.UsageStreamed || result.EvidenceFingerprint == "" {
		t.Fatal(result, e)
	}
	if _, e = (Service{}).ConfirmProviderAdmission(ctx, ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: result.ConfigFingerprint,
		RequestProfileFingerprint: result.RequestProfileFingerprint, EvidenceFingerprint: result.EvidenceFingerprint, Reason: "isolated loopback probe only"}); e != nil {
		t.Fatal(e)
	}
	if stats := http.stats(); stats.Probe != 2 || stats.Rejected != 0 {
		t.Fatal(stats)
	}
	s := Service{}
	task, e := s.CreateTask(ctx, scope, TaskDefinition{Goal: "Synthetic original finite worker", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: statement, Required: true, Checks: []string{"check"}}}})
	if e != nil {
		t.Fatal(e)
	}
	plan, e := s.PreviewTaskPlanWithLimit(ctx, scope, task.ID, 0, limit)
	if e != nil {
		t.Fatal(e)
	}
	def, e := s.SaveTaskPlanWithLimit(ctx, scope, task.ID, task.Revision, 0, plan.Digest, limit)
	if e != nil {
		t.Fatal(e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: def.Revision, Digest: plan.Digest}
	admission, e := s.CheckSingleTaskPlanAdmission(ctx, scope, task.ID, anchor)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := s.PrepareReviewedTaskWorkflow(ctx, scope, task.ID, anchor, admission.ConfigFingerprint)
	if e != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil {
		t.Fatal(prepared, e)
	}
	return scope, prepared, PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: workflow.ID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: def.Revision}
}

type residentDispatchTestClaim struct {
	scope      TaskScope
	prepared   TaskView
	options    PreparedTaskFirstStartOptions
	control    RuntimeHostControlScope
	lease      *ResidentHostLease
	base, host *os.Root
	attempt    ResidentHostLaunchAttempt
	digest     string
}

func newResidentDispatchTestClaim(t *testing.T) residentDispatchTestClaim {
	t.Helper()
	return newResidentDispatchTestClaimWithOptions(t, false, false)
}

func newResidentDispatchTestClaimWithOptions(t *testing.T, legacyRevision, tornLocal bool) residentDispatchTestClaim {
	t.Helper()
	scope, prepared, opts := residentFirstDispatchFixture(t)
	ctx := t.Context()
	if legacyRevision {
		// 旧 Preview 允许已准备任务先显式暂停/恢复后用当前修订领取。
		service := Service{}
		paused, e := service.PauseTask(ctx, scope, prepared.ID, prepared.Revision)
		if e != nil {
			t.Fatal(e)
		}
		resumed, e := service.ResumeTask(ctx, scope, prepared.ID, paused.Revision)
		if e != nil {
			t.Fatal(e)
		}
		prepared, e = service.GetTask(ctx, scope, resumed.ID)
		if e != nil || prepared.Revision != resumed.Revision || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached {
			t.Fatal(prepared, e)
		}
		opts.Revision = prepared.Revision
	}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	const hostID = "0123456789abcdef0123456789abcdef"
	selection := RuntimeHostSelectedTask{Task: prepared.ID, Revision: opts.Revision, Workflow: string(opts.WorkflowID), DefinitionRevision: opts.DefinitionRevision}
	s := Service{}
	attempt, e := s.PreviewResidentHostLaunch(ctx, scope, control, hostID, selection)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := AcquireResidentHostLease(control)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = lease.Close() })
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = base.Close() })
	if e = RequireResidentHostUnclaimed(base, selection); e != nil {
		t.Fatal(e)
	}
	if e = base.Mkdir(hostID, 0700); e != nil {
		t.Fatal(e)
	}
	host, _, e := OpenRuntimeHostPrivateDirectory(base, hostID)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = host.Close() })
	if e = WriteRuntimeHostSelection(host, hostID, selection); e != nil {
		t.Fatal(e)
	}
	digest, e := WriteResidentHostLaunchAttempt(host, attempt)
	if e != nil {
		t.Fatal(e)
	}
	if e = lease.RecordOwner(hostID, selection, digest); e != nil {
		t.Fatal(e)
	}
	if e = lease.ValidateOwner(hostID, selection, digest); e != nil {
		t.Fatal(e)
	}
	if tornLocal {
		// Cause the real second exclusive publish to fail; the first durable global
		// slot must remain, without synthesizing a valid local dispatch receipt.
		if e = host.Mkdir(residentDispatchReceipt, 0700); e != nil {
			t.Fatal(e)
		}
		e = s.RecordResidentHostDispatch(ctx, scope, control, lease, base, host, attempt, digest)
		raw, re := base.ReadFile(residentSelectionClaimName(selection))
		if e == nil || re != nil || string(raw) != digest {
			t.Fatal("expected durable global-only claim", e, re)
		}
		return residentDispatchTestClaim{scope, prepared, opts, control, lease, base, host, attempt, digest}
	}
	if legacyRevision {
		// Precisely the old public RecordResidentHostDispatch implementation,
		// now private and used here solely to reproduce a historical on-disk receipt.
		e = recordResidentHostDispatch(base, host, attempt, digest)
	} else {
		e = s.RecordResidentHostDispatch(ctx, scope, control, lease, base, host, attempt, digest)
	}
	if e != nil {
		t.Fatal(e)
	}
	return residentDispatchTestClaim{scope, prepared, opts, control, lease, base, host, attempt, digest}
}

func TestResidentDispatchClaimBlocksGenericFirstAttach(t *testing.T) {
	f := newResidentDispatchTestClaim(t)
	ctx := t.Context()
	s := Service{}
	scope, prepared, opts := f.scope, f.prepared, f.options
	if e := s.RecordResidentHostDispatch(ctx, scope, f.control, f.lease, f.base, f.host, f.attempt, f.digest); e == nil {
		t.Fatal("duplicate resident claim accepted")
	}
	// 真实持久派发领取，停止在 App 原挂接之前。不声称实际进程被杀或模型已经发送。
	if e := f.lease.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
	if e != nil || len(before) != 0 {
		t.Fatal(before, e)
	}
	factory := 0
	provider := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		factory++
		return nil, errors.New("test deliberately stops before any model dispatch")
	}}
	for _, route := range []struct {
		name string
		call func() (TaskView, error)
	}{
		{"continue", func() (TaskView, error) { return provider.ContinueTaskWorkflow(ctx, scope, prepared.ID, nil) }},
		{"ordinary-first", func() (TaskView, error) { return provider.StartPreparedTaskWorkflow(ctx, scope, prepared.ID, opts) }},
		{"manual-host-same-id", func() (TaskView, error) {
			return provider.StartManualHostPreparedTaskWithLaunchRecord(ctx, scope, prepared.ID, opts, f.attempt.HostID)
		}},
		{"resident-replay-released", func() (TaskView, error) {
			return provider.StartResidentPreparedTaskWithLaunchRecord(ctx, scope, f.control, f.lease, f.base, f.host, f.attempt, f.digest)
		}},
	} {
		t.Run(route.name, func(t *testing.T) {
			_, runErr := route.call()
			after, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil {
				t.Fatal(e)
			}
			runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
			if e != nil {
				t.Fatal(e)
			}
			if !errors.Is(runErr, ErrResidentHostFirstDispatchUnconfirmed) || factory != 0 || after.Revision != prepared.Revision || after.WorkflowBinding == nil ||
				after.WorkflowBinding.Attached || after.Workflow != nil || len(runs) != 0 {
				t.Fatalf("original resident dispatch claim silently became generic first start: err=%v provider_factory=%d original_revision=%d actual_revision=%d attached=%v workflow_present=%v runs=%d", runErr, factory, prepared.Revision, after.Revision, after.WorkflowBinding != nil && after.WorkflowBinding.Attached, after.Workflow != nil, len(runs))
			}
			if e := VerifyResidentHostDispatch(f.base, f.host, f.attempt, f.digest); e != nil {
				t.Fatal("generic refusal modified original claim", e)
			}
		})
	}
}

func TestResidentDispatchClaimBlocksGenericAttachedFirstWorker(t *testing.T) {
	f := newResidentDispatchTestClaim(t)
	ctx := t.Context()
	s := Service{}
	interrupted := errors.New("fixture interruption before RunCreated")
	calls := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, interrupted }}
	view, err := service.StartResidentPreparedTaskWithLaunchRecord(ctx, f.scope, f.control, f.lease, f.base, f.host, f.attempt, f.digest)
	if !errors.Is(err, interrupted) || calls != 1 || view.Revision != f.prepared.Revision+1 || view.WorkflowBinding == nil ||
		!view.WorkflowBinding.Attached || view.Workflow == nil || view.Workflow.Sequence != 1 || view.Workflow.HostLaunch == nil {
		t.Fatalf("valid resident did not reach expected pre-Run interruption: calls=%d view=%+v err=%v", calls, view, err)
	}
	if _, err = service.StartResidentPreparedTaskWithLaunchRecord(ctx, f.scope, f.control, f.lease, f.base, f.host, f.attempt, f.digest); err == nil || calls != 1 {
		t.Fatal("resident same-process replay", err, calls)
	}
	if err = f.lease.Close(); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"task-continue", "workflow-resume"} {
		switch route {
		case "task-continue":
			_, err = service.ContinueTaskWorkflow(ctx, f.scope, f.prepared.ID, nil)
		case "workflow-resume":
			_, err = service.WorkflowResume(ctx, WorkflowResumeOptions{Workspace: f.scope.Workspace, StateDir: f.scope.StateDir, Config: f.scope.Config, WorkflowID: f.options.WorkflowID, Sequence: 1})
		}
		cold, e := s.GetTask(ctx, f.scope, f.prepared.ID)
		runs, re := s.ListRuns(ctx, f.scope.Workspace, f.scope.StateDir, f.scope.Config)
		if !errors.Is(err, ErrResidentHostFirstDispatchUnconfirmed) || e != nil || re != nil || calls != 1 || cold.Revision != view.Revision || cold.Workflow == nil || cold.Workflow.Sequence != 1 || len(runs) != 0 {
			t.Fatal(route, err, e, re, calls, cold.Revision, len(runs))
		}
	}
	control := WorkflowControlOptions{Scope: WorkflowScope(f.scope), WorkflowID: f.options.WorkflowID, Sequence: 1, Reason: "explicit test pause"}
	if _, err = s.PauseWorkflow(ctx, control); err != nil {
		t.Fatal(err)
	}
	control.Sequence, control.Reason = 2, "explicit test resume"
	if _, err = service.ResumeWorkflow(ctx, control); !errors.Is(err, ErrResidentHostFirstDispatchUnconfirmed) {
		t.Fatal(err)
	}
	cold, e := s.GetTask(ctx, f.scope, f.prepared.ID)
	if e != nil || cold.Workflow == nil || cold.Workflow.Sequence != 2 || !cold.Workflow.Paused || calls != 1 {
		t.Fatal(cold, e, calls)
	}
	control.Reason = "explicit cancel original unknown first dispatch"
	if _, err = s.CancelWorkflow(ctx, control); err != nil {
		t.Fatal(err)
	}
	cold, e = s.GetTask(ctx, f.scope, f.prepared.ID)
	if e != nil || cold.Workflow == nil || cold.Workflow.Sequence != 3 || !cold.Workflow.Finished || cold.Workflow.FinishState != workflow.RunStateCancelled || calls != 1 {
		t.Fatal(cold, e, calls)
	}
	if e = VerifyResidentHostDispatch(f.base, f.host, f.attempt, f.digest); e != nil {
		t.Fatal(e)
	}
}

func TestResidentDispatchUnclaimedOrdinaryFirstStartUnchanged(t *testing.T) {
	scope, prepared, opts := residentFirstDispatchFixture(t)
	ctx := t.Context()
	stop := errors.New("fixture interruption")
	calls := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, stop }}
	view, err := service.StartPreparedTaskWorkflow(ctx, scope, prepared.ID, opts)
	if !errors.Is(err, stop) || calls != 1 || view.Workflow == nil || view.Workflow.Sequence != 1 || !view.WorkflowBinding.Attached {
		t.Fatal(view, err, calls)
	}
	_, err = service.ContinueTaskWorkflow(ctx, scope, prepared.ID, nil)
	if !errors.Is(err, stop) || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestResidentDispatchCreatedRunKeepsOriginalApproval(t *testing.T) {
	f := newResidentDispatchTestClaim(t)
	ctx := t.Context()
	worker := &patchThenFinalProvider{}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return worker, nil }}
	view, err := service.StartResidentPreparedTaskWithLaunchRecord(ctx, f.scope, f.control, f.lease, f.base, f.host, f.attempt, f.digest)
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) || worker.calls != 1 || view.Workflow == nil || view.Workflow.PendingApproval == nil {
		t.Fatalf("valid current resident actual Worker did not reach original Ask: calls=%d wf=%+v err=%v", worker.calls, view.Workflow, err)
	}
	target := filepath.Join(f.scope.Workspace, "created.txt")
	if _, err = os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("unapproved patch", err)
	}
	pending := *view.Workflow.PendingApproval
	if err = f.lease.Close(); err != nil {
		t.Fatal(err)
	}
	// Original actual Run exists: old exact ordinary approval continues, never creates a new Worker.
	cold, err := service.GetTask(ctx, f.scope, f.prepared.ID)
	if err != nil || cold.Workflow == nil || cold.Workflow.PendingApproval == nil || *cold.Workflow.PendingApproval != pending {
		t.Fatal(cold, err)
	}
	_, err = service.WorkflowResume(ctx, WorkflowResumeOptions{Workspace: f.scope.Workspace, StateDir: f.scope.StateDir, Config: f.scope.Config, WorkflowID: f.options.WorkflowID, Sequence: cold.Workflow.Sequence})
	if !errors.As(err, &waiting) || worker.calls != 1 {
		t.Fatal("original pending approval not preserved", err, worker.calls)
	}
	_, err = service.ApproveStep(ctx, WorkflowDecisionOptions{Scope: WorkflowScope(f.scope), WorkflowID: f.options.WorkflowID, Sequence: cold.Workflow.Sequence, StepID: taskWorkerStepID, Reason: "explicit isolated approval", RunID: pending.RunID, OperationID: pending.OperationID, Fingerprint: pending.Fingerprint})
	if errors.Is(err, ErrResidentHostFirstDispatchUnconfirmed) {
		t.Fatal("original approval blocked", err)
	}
	body, e := os.ReadFile(target)
	if e != nil || string(body) != "created" || worker.calls < 2 {
		t.Fatal("original approved operation", string(body), e, worker.calls, err)
	}
	after, e := service.GetTask(ctx, f.scope, f.prepared.ID)
	if e != nil || after.Workflow == nil || len(after.Workflow.Steps[0].Attempts) != 1 || after.Workflow.Steps[0].RunID != pending.RunID {
		t.Fatal(after, e)
	}
	if e = VerifyResidentHostDispatch(f.base, f.host, f.attempt, f.digest); e != nil {
		t.Fatal(e)
	}
}

func TestResidentDispatchHistoricalLaterPreparedRevisionBlocksGeneric(t *testing.T) {
	f := newResidentDispatchTestClaimWithOptions(t, true, false)
	if f.options.Revision != f.prepared.WorkflowBinding.AuthorizedRevision+3 {
		t.Fatal("expected actual legacy differing selection", f.options.Revision)
	}
	if e := f.lease.Close(); e != nil {
		t.Fatal(e)
	}
	calls := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("stop before model") }}
	_, err := service.ContinueTaskWorkflow(t.Context(), f.scope, f.prepared.ID, nil)
	cold, e := service.GetTask(t.Context(), f.scope, f.prepared.ID)
	if !errors.Is(err, ErrResidentHostFirstDispatchUnconfirmed) || calls != 0 || e != nil || cold.Revision != f.prepared.Revision || cold.WorkflowBinding.Attached || cold.Workflow != nil {
		t.Fatalf("historical revision slot not protected: claim_revision=%d authorized_revision=%d actual_revision=%d attached=%v calls=%d err=%v", f.options.Revision, f.prepared.WorkflowBinding.AuthorizedRevision, cold.Revision, cold.WorkflowBinding.Attached, calls, err)
	}
}

func TestResidentDispatchGlobalOnlyClaimNeverStarts(t *testing.T) {
	f := newResidentDispatchTestClaimWithOptions(t, false, true)
	calls := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("stop before model") }}
	ctx := t.Context()
	if _, e := service.StartResidentPreparedTaskWithLaunchRecord(ctx, f.scope, f.control, f.lease, f.base, f.host, f.attempt, f.digest); !errors.Is(e, ErrResidentHostFirstDispatchUnconfirmed) {
		t.Fatal("malformed local claim created permit", e)
	}
	if e := f.lease.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e := service.ContinueTaskWorkflow(ctx, f.scope, f.prepared.ID, nil); !errors.Is(e, ErrResidentHostFirstDispatchUnconfirmed) {
		t.Fatal(e)
	}
	cold, e := service.GetTask(ctx, f.scope, f.prepared.ID)
	runs, re := service.ListRuns(ctx, f.scope.Workspace, f.scope.StateDir, f.scope.Config)
	if e != nil || re != nil || calls != 0 || cold.Revision != f.prepared.Revision || cold.Workflow != nil || len(runs) != 0 {
		t.Fatal(cold, e, re, calls, len(runs))
	}
}
