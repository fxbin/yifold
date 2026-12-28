//go:build darwin

package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type b88TerminalForbiddenStream struct{ calls int }

func (p *b88TerminalForbiddenStream) Stream(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error {
	p.calls++
	return errors.New("terminal recovery must never invoke a model")
}

func TestB88OriginalTerminalResidentSettlesToProgramAsk(t *testing.T) {
	// Actual physical child, existing B87 owner/claim/probe fixture; no manufactured DB rows.
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	cmd, _ := b87RecoveryChildCommand(t, scope, prepared.ID, "terminal")
	raw, e := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(e, &exited) || exited.ExitCode() != b87RecoveryExit {
		t.Fatal(e, string(raw))
	}
	ctx := t.Context()
	s := Service{}
	original, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || original.Workflow == nil || original.Workflow.Steps[0].RunID == "" {
		t.Fatal(original, e)
	}
	snapshot, workflowEvents, e := loadTaskWorkflowHistory(ctx, scope.StateDir, original.WorkspaceHash, original.Task)
	if e != nil || snapshot.ResumeIndex != 0 || snapshot.Attempts[taskWorkerStepID][0].Terminal != nil {
		t.Fatal(snapshot, e)
	}
	runID := original.Workflow.Steps[0].RunID
	load := func(id domain.RunID) []domain.Event {
		t.Helper()
		j, e := openReadOnlyJournalContext(ctx, scope.StateDir, original.WorkspaceHash)
		if e != nil {
			t.Fatal(e)
		}
		defer j.Close()
		events, e := j.Load(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		return events
	}
	before := load(runID)
	prior, e := domain.Replay(before)
	if e != nil || prior.State != domain.RunCompleted || before[len(before)-1].Type != domain.EventRunCompleted {
		t.Fatal("real terminal Worker before any workflow observation", prior, e)
	}
	status, e := s.InspectResidentHostDispatchStatus(ctx, scope.Workspace, scope.StateDir, b87RecoveryHostID)
	if e != nil || status.Status != "dispatch_recorded" || !status.OwnerRecorded {
		t.Fatal(status, e)
	}
	provider := &b88TerminalForbiddenStream{}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	// Old default behavior preserved: terminal is explicitly not a safe-turn resume.
	stateBefore := residentStatusTree(t, scope.StateDir)
	if _, e := service.RecoverResidentWorker(ctx, scope, b87RecoveryHostID, nil); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || provider.calls != 0 {
		t.Fatal(e, provider.calls)
	}
	assertB87DurableStateUnchanged(t, original.WorkspaceHash, stateBefore, residentStatusTree(t, scope.StateDir), "default-terminal")
	// New explicit route, exact original terminal settlement and one new Program Ask.
	out, e := service.RecoverResidentWorkerToProgram(ctx, scope, b87RecoveryHostID, nil)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || out.Status != "returned" || out.RunID != runID || out.ProgramRunID == "" || out.ProgramRunID == runID ||
		out.ProgramPhase != "waiting_approval" || waiting.RunID != out.ProgramRunID || provider.calls != 0 {
		t.Fatal(out, e, provider.calls)
	}
	if after := load(runID); !reflect.DeepEqual(before, after) {
		t.Fatal("original completed Worker was modified")
	}
	program := load(out.ProgramRunID)
	replay, e := domain.Replay(program)
	if e != nil || replay.PendingApproval == nil || replay.PendingApproval.OperationID != waiting.OperationID ||
		replay.PendingApproval.Fingerprint != waiting.Fingerprint || replay.WorkspaceHash != original.WorkspaceHash {
		t.Fatal(replay, e)
	}
	var asks int
	for _, event := range program {
		switch event.Type {
		case domain.EventApprovalRequested:
			asks++
		case domain.EventModelRequestStarted, domain.EventOperationStarted, domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1:
			t.Fatal("unexpected model or command dispatch", event.Type)
		}
	}
	if asks != 1 {
		t.Fatal("wrong Program Ask count", asks)
	}
	now, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || now.Revision != original.Revision || now.Workflow == nil || now.Workflow.PendingApproval == nil {
		t.Fatal(now, e)
	}
	latest, newWorkflowEvents, e := loadTaskWorkflowHistory(ctx, scope.StateDir, now.WorkspaceHash, now.Task)
	if e != nil || len(newWorkflowEvents) != len(workflowEvents)+2 || !reflect.DeepEqual(workflowEvents, newWorkflowEvents[:len(workflowEvents)]) ||
		len(latest.Attempts[taskWorkerStepID]) != 1 || len(latest.Attempts[taskProgramStepID]) != 1 || len(latest.Attempts[taskReviewStepID]) != 0 || len(latest.Attempts["accept"]) != 0 {
		t.Fatal("wrong original workflow continuation", latest, e)
	}
	a := latest.Attempts[taskWorkerStepID][0]
	if a.Terminal == nil || a.Terminal.EventHash != before[len(before)-1].EventHash || a.Terminal.Sequence != before[len(before)-1].Seq {
		t.Fatal(a)
	}
	if runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config); e != nil || len(runs) != 2 {
		t.Fatal(runs, e)
	}
	if _, e := service.RecoverResidentWorkerToProgram(ctx, scope, b87RecoveryHostID, nil); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || provider.calls != 0 {
		t.Fatal("replay", e)
	}
	if after := load(out.ProgramRunID); !reflect.DeepEqual(program, after) {
		t.Fatal("replay modified Program pending Ask")
	}
}

// Independent current original physical/authority negatives, no model/Program dispatch.
// Old B87 child modes are unchanged; only "terminal" was added to its private test harness.
func TestB88OriginalTerminalResidentRejectsUnsafeOrDriftedBoundary(t *testing.T) {
	for _, mode := range []string{"safe-turn", "pre-attach", "pre-run", "unknown-model", "unknown-operation", "ask", "live", "terminal-expired", "terminal-stop", "terminal-workspace-drift", "terminal-config-drift", "terminal-workflow-paused", "terminal-budget"} {
		t.Run(mode, func(t *testing.T) {
			limit, wall := uint64(4), ""
			if mode == "terminal-expired" {
				wall = "2s"
			}
			if mode == "terminal-budget" {
				limit = 2
			}
			scope, prepared, _ := residentFirstDispatchFixtureWithLimits(t, limit, wall)
			if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
				t.Fatal(e)
			}
			childMode := mode
			switch mode {
			case "safe-turn":
				childMode = "closed"
			case "terminal-expired", "terminal-stop", "terminal-workspace-drift", "terminal-config-drift", "terminal-workflow-paused", "terminal-budget":
				childMode = "terminal"
			}
			cmd, proof := b87RecoveryChildCommand(t, scope, prepared.ID, childMode)
			if mode == "live" {
				if e := cmd.Start(); e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
				deadline := time.Now().Add(10 * time.Second)
				for {
					if _, e := os.Lstat(proof + ".ready"); e == nil {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("isolated original owner did not reach real boundary")
					}
					time.Sleep(10 * time.Millisecond)
				}
			} else {
				raw, e := cmd.CombinedOutput()
				var exited *exec.ExitError
				if !errors.As(e, &exited) || exited.ExitCode() != b87RecoveryExit {
					t.Fatal(e, string(raw))
				}
			}
			ctx := t.Context()
			s := Service{}
			current, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "terminal-expired":
				j, e := openReadOnlyJournalContext(ctx, scope.StateDir, current.WorkspaceHash)
				if e != nil {
					t.Fatal(e)
				}
				events, e := j.Load(ctx, current.Workflow.Steps[0].RunID)
				_ = j.Close()
				if e != nil {
					t.Fatal(e)
				}
				r, e := domain.Replay(events)
				if e != nil || r.State != domain.RunCompleted {
					t.Fatal(r, e)
				}
				if duration := time.Until(r.CreatedAt.Add(2*time.Second)) + 20*time.Millisecond; duration > 0 {
					time.Sleep(duration)
				}
			case "terminal-stop":
				control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				host, _, e := OpenRuntimeHostPrivateDirectory(base, b87RecoveryHostID)
				if e != nil {
					t.Fatal(e)
				}
				e = WriteRuntimeHostMarker(host, RuntimeHostCancelMarker)
				_ = host.Close()
				_ = base.Close()
				if e != nil {
					t.Fatal(e)
				}
			case "terminal-workspace-drift":
				if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("different isolated fact\n"), 0600); e != nil {
					t.Fatal(e)
				}
			case "terminal-workflow-paused":
				// Task pause correctly refuses this unobserved active workflow.
				// Exercise its actual original public Workflow pause instead.
				if _, e := s.PauseWorkflow(ctx, WorkflowControlOptions{Scope: WorkflowScope(scope), WorkflowID: workflow.ID(current.Workflow.WorkflowID), Sequence: current.Workflow.Sequence, Reason: "isolated original pause"}); e != nil {
					t.Fatal(e)
				}
			}
			old, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil {
				t.Fatal(e)
			}
			before := residentStatusTree(t, scope.StateDir)
			wrong := scope
			if mode == "terminal-config-drift" {
				wrong.Config.Provider.Model += "different"
			}
			factories := 0
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				factories++
				return nil, errors.New("must not construct Program or Worker provider")
			}}
			out, e := svc.RecoverResidentWorkerToProgram(ctx, wrong, b87RecoveryHostID, nil)
			if out.Status != "" || !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || factories != 0 {
				t.Fatal(mode, out, e, factories)
			}
			assertB87DurableStateUnchanged(t, old.WorkspaceHash, before, residentStatusTree(t, scope.StateDir), mode)
			after, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil || after.Revision != old.Revision || !reflect.DeepEqual(after.Workflow, old.Workflow) {
				t.Fatal(after, e)
			}
		})
	}
}

// The original stop marker is recorded at deterministic Program Boot preparation
// after Worker settlement but before StepStarted/RunCreated. Real reserve must
// reject instead of relying only on the earlier original physical proof.
func TestB88OriginalTerminalResidentStopBeforeProgramBind(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	cmd, _ := b87RecoveryChildCommand(t, scope, prepared.ID, "terminal")
	raw, e := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(e, &exited) || exited.ExitCode() != b87RecoveryExit {
		t.Fatal(e, string(raw))
	}
	ctx := t.Context()
	s := Service{}
	original, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || original.Workflow == nil {
		t.Fatal(original, e)
	}
	initial, _, e := loadTaskWorkflowHistory(ctx, scope.StateDir, original.WorkspaceHash, original.Task)
	if e != nil || initial.ResumeIndex != 0 {
		t.Fatal(initial, e)
	}
	provider := &b88TerminalForbiddenStream{}
	factories := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		factories++
		// Boot owns the actual workspace lock but has not reached its real binding callback.
		control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
		if e != nil {
			return nil, e
		}
		base, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			return nil, e
		}
		defer base.Close()
		host, _, e := OpenRuntimeHostPrivateDirectory(base, b87RecoveryHostID)
		if e != nil {
			return nil, e
		}
		defer host.Close()
		if e = WriteRuntimeHostMarker(host, RuntimeHostCancelMarker); e != nil {
			return nil, e
		}
		return provider, nil
	}}
	out, e := service.RecoverResidentWorkerToProgram(ctx, scope, b87RecoveryHostID, nil)
	if out.Status != "unconfirmed" || out.ProgramRunID != "" || e == nil || factories != 1 || provider.calls != 0 {
		t.Fatal(out, e, factories, provider.calls)
	}
	now, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || now.Revision != original.Revision {
		t.Fatal(now, e)
	}
	frozen, _, e := loadTaskWorkflowHistory(ctx, scope.StateDir, now.WorkspaceHash, now.Task)
	if e != nil || frozen.ResumeIndex != 1 || frozen.LastSeq != initial.LastSeq+1 || len(frozen.Attempts[taskWorkerStepID]) != 1 ||
		frozen.Attempts[taskWorkerStepID][0].Terminal == nil || len(frozen.Attempts[taskProgramStepID]) != 0 ||
		len(frozen.Attempts[taskReviewStepID]) != 0 || len(frozen.Attempts["accept"]) != 0 {
		t.Fatal(frozen, e)
	}
	if runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config); e != nil || len(runs) != 1 {
		t.Fatal(runs, e)
	}
	if _, e := service.RecoverResidentWorkerToProgram(ctx, scope, b87RecoveryHostID, nil); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || factories != 1 || provider.calls != 0 {
		t.Fatal(e, factories, provider.calls)
	}
}
