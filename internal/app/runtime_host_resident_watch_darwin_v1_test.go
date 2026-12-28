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

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b89WatchExpected(t *testing.T, scope TaskScope, prepared TaskView) ResidentHostLaunchAttempt {
	t.Helper()
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	expected, e := (Service{}).PreviewResidentHostLaunch(t.Context(), scope, control, b87RecoveryHostID, RuntimeHostSelectedTask{
		Task: prepared.ID, Revision: prepared.Revision, Workflow: prepared.WorkflowBinding.WorkflowID, DefinitionRevision: prepared.WorkflowBinding.DefinitionRevision,
	})
	if e != nil {
		t.Fatal(e)
	}
	return expected
}

func b89WatchChild(t *testing.T, scope TaskScope, prepared TaskView, mode string) (*exec.Cmd, string, <-chan struct{}, <-chan error) {
	t.Helper()
	cmd, proof := b87RecoveryChildCommand(t, scope, prepared.ID, mode)
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	done := make(chan struct{})
	returned := make(chan error, 1)
	go func() { returned <- cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
	})
	if mode == "terminal-live" || mode == "safe-turn-live" {
		deadline := time.Now().Add(8 * time.Second)
		for {
			if _, e := os.Lstat(proof + ".ready"); e == nil {
				break
			}
			select {
			case <-done:
				t.Fatal("actual owner exited before durable terminal")
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("original child did not reach exact terminal")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return cmd, proof, done, returned
}

func TestB89WatchActualOriginalOwnerReapedThenTerminalRecovery(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	expected := b89WatchExpected(t, scope, prepared)
	_, proof, exited, exitErr := b89WatchChild(t, scope, prepared, "terminal-live")
	ctx := t.Context()
	s := Service{}
	original, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || original.Workflow == nil {
		t.Fatal(original, e)
	}
	snapshot, history, e := loadTaskWorkflowHistory(ctx, scope.StateDir, original.WorkspaceHash, original.Task)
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
	if len(before) == 0 || before[len(before)-1].Type != domain.EventRunCompleted {
		t.Fatal("actual original terminal missing")
	}
	provider := &b88TerminalForbiddenStream{}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	// Spoofed early notification cannot confer ownership: original child is still physically live/held.
	early := make(chan struct{})
	close(early)
	if out, e := service.WatchResidentTerminalRecovery(ctx, scope, expected, time.Second, early); e == nil || out.Status != "unconfirmed" || provider.calls != 0 {
		t.Fatal(out, e)
	}
	type outcome struct {
		out ResidentTerminalWatchResult
		err error
	}
	observed := make(chan outcome, 1)
	go func() {
		o, e := service.WatchResidentTerminalRecovery(ctx, scope, expected, 5*time.Second, exited)
		observed <- outcome{o, e}
	}()
	select {
	case got := <-observed:
		t.Fatal("watch returned before original actual child exit", got)
	case <-time.After(30 * time.Millisecond):
	}
	if e := os.WriteFile(proof+".release", []byte("isolated exit"), 0600); e != nil {
		t.Fatal(e)
	}
	got := <-observed
	var childErr *exec.ExitError
	if e := <-exitErr; !errors.As(e, &childErr) || childErr.ExitCode() != b87RecoveryExit {
		t.Fatal(e)
	}
	var waiting *ports.WaitingApprovalError
	if got.out.Status != "recovery_returned" || got.out.Recovery == nil || got.out.Recovery.RunID != runID ||
		got.out.Recovery.ProgramRunID == "" || got.out.Recovery.ProgramPhase != "waiting_approval" ||
		!errors.As(got.err, &waiting) || waiting.RunID != got.out.Recovery.ProgramRunID || provider.calls != 0 {
		t.Fatal(got, provider.calls)
	}
	if !reflect.DeepEqual(before, load(runID)) {
		t.Fatal("original terminal journal modified")
	}
	events := load(got.out.Recovery.ProgramRunID)
	for _, event := range events {
		if event.Type == domain.EventModelRequestStarted || event.Type == domain.EventOperationStarted || event.Type == domain.EventApprovalGranted {
			t.Fatal(event.Type)
		}
	}
	current, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || current.Revision != original.Revision {
		t.Fatal(current, e)
	}
	final, wf, e := loadTaskWorkflowHistory(ctx, scope.StateDir, current.WorkspaceHash, current.Task)
	if e != nil || len(wf) != len(history)+2 || !reflect.DeepEqual(history, wf[:len(history)]) ||
		len(final.Attempts[taskProgramStepID]) != 1 || len(final.Attempts[taskReviewStepID]) != 0 || len(final.Attempts["accept"]) != 0 {
		t.Fatal(final, e)
	}
}

func TestB89WatchActualTimeoutNormalResultAndUnsafeOriginal(t *testing.T) {
	for _, mode := range []string{"terminal-live", "normal-return", "closed", "unknown-model", "ask", "pre-run"} {
		t.Run(mode, func(t *testing.T) {
			scope, prepared, _ := residentFirstDispatchFixture(t)
			if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
				t.Fatal(e)
			}
			expected := b89WatchExpected(t, scope, prepared)
			_, proof, exited, exitErr := b89WatchChild(t, scope, prepared, mode)
			ctx := t.Context()
			s := Service{}
			providerFactory := 0
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				providerFactory++
				return nil, errors.New("no recovery permitted")
			}}
			watch := 5 * time.Second
			if mode == "terminal-live" {
				watch = 25 * time.Millisecond
			} else {
				<-exited
			}
			original, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil {
				t.Fatal(e)
			}
			tree := residentStatusTree(t, scope.StateDir)
			result, e := svc.WatchResidentTerminalRecovery(ctx, scope, expected, watch, exited)
			if providerFactory != 0 || result.Recovery != nil {
				t.Fatal(mode, result, e, providerFactory)
			}
			if mode == "normal-return" {
				if e != nil || result.Status != "result_recorded" {
					t.Fatal(result, e)
				}
			} else if mode == "terminal-live" {
				if !errors.Is(e, context.DeadlineExceeded) || result.Status != "deadline_without_confirmation" {
					t.Fatal(result, e)
				}
				select {
				case <-exited:
					t.Fatal("watch timeout stopped original child")
				default:
				}
			} else if e == nil || result.Status != "recovery_unconfirmed" {
				t.Fatal(mode, result, e)
			}
			assertB87DurableStateUnchanged(t, original.WorkspaceHash, tree, residentStatusTree(t, scope.StateDir), mode)
			if mode == "terminal-live" {
				if e := os.WriteFile(proof+".release", []byte("isolated exit after timed-out watch"), 0600); e != nil {
					t.Fatal(e)
				}
				<-exited
			}
			var childErr *exec.ExitError
			code := b87RecoveryExit
			if mode == "normal-return" {
				code = 6
			}
			if e := <-exitErr; !errors.As(e, &childErr) || childErr.ExitCode() != code {
				t.Fatal(e)
			}
			current, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil || current.Revision != original.Revision || !reflect.DeepEqual(current.Workflow, original.Workflow) {
				t.Fatal(current, e)
			}
		})
	}
}

func TestB89WatchActualCancellationDoesNotStopOriginal(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	expected := b89WatchExpected(t, scope, prepared)
	_, proof, exited, exitErr := b89WatchChild(t, scope, prepared, "terminal-live")
	original, e := (Service{}).GetTask(t.Context(), scope, prepared.ID)
	if e != nil {
		t.Fatal(e)
	}
	tree := residentStatusTree(t, scope.StateDir)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	factory := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		factory++
		return nil, errors.New("must not recover cancelled watcher")
	}}
	type outcome struct {
		result ResidentTerminalWatchResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		out, e := service.WatchResidentTerminalRecovery(ctx, scope, expected, time.Second, exited)
		done <- outcome{out, e}
	}()
	select {
	case got := <-done:
		t.Fatal("watch returned before cancellation", got)
	case <-time.After(40 * time.Millisecond):
	}
	cancel()
	got := <-done
	if !errors.Is(got.err, context.Canceled) || got.result.Status != "cancelled" || got.result.Recovery != nil || factory != 0 {
		t.Fatal(got, factory)
	}
	select {
	case <-exited:
		t.Fatal("original child was stopped by watch cancellation")
	default:
	}
	assertB87DurableStateUnchanged(t, original.WorkspaceHash, tree, residentStatusTree(t, scope.StateDir), "cancelled")
	if e := os.WriteFile(proof+".release", []byte("test owner release after cancellation"), 0600); e != nil {
		t.Fatal(e)
	}
	<-exited
	var childError *exec.ExitError
	if e := <-exitErr; !errors.As(e, &childError) || childError.ExitCode() != b87RecoveryExit {
		t.Fatal(e)
	}
	after, e := (Service{}).GetTask(t.Context(), scope, prepared.ID)
	if e != nil || after.Revision != original.Revision || !reflect.DeepEqual(after.Workflow, original.Workflow) {
		t.Fatal(after, e)
	}
}

func TestB89WatchActualTerminalStopExpiryAndScopeMismatch(t *testing.T) {
	for _, mode := range []string{"stop", "expired", "config", "original-attempt"} {
		t.Run(mode, func(t *testing.T) {
			wall := ""
			if mode == "expired" {
				wall = "2s"
			}
			scope, prepared, _ := residentFirstDispatchFixtureWithLimits(t, 4, wall)
			if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
				t.Fatal(e)
			}
			expected := b89WatchExpected(t, scope, prepared)
			_, _, exited, exitErr := b89WatchChild(t, scope, prepared, "terminal")
			<-exited
			var childError *exec.ExitError
			if e := <-exitErr; !errors.As(e, &childError) || childError.ExitCode() != b87RecoveryExit {
				t.Fatal(e)
			}
			ctx := t.Context()
			s := Service{}
			original, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil || original.Workflow == nil {
				t.Fatal(original, e)
			}
			switch mode {
			case "stop":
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
			case "expired":
				j, e := openReadOnlyJournalContext(ctx, scope.StateDir, original.WorkspaceHash)
				if e != nil {
					t.Fatal(e)
				}
				ev, e := j.Load(ctx, original.Workflow.Steps[0].RunID)
				_ = j.Close()
				if e != nil {
					t.Fatal(e)
				}
				run, e := domain.Replay(ev)
				if e != nil || run.State != domain.RunCompleted {
					t.Fatal(run, e)
				}
				if d := time.Until(run.CreatedAt.Add(2*time.Second)) + 20*time.Millisecond; d > 0 {
					time.Sleep(d)
				}
			}
			old := residentStatusTree(t, scope.StateDir)
			requested := scope
			if mode == "config" {
				requested.Config.Provider.Model += "drift"
			}
			if mode == "original-attempt" {
				expected.Selection.Revision++
			}
			factory := 0
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				factory++
				return nil, errors.New("no original authority")
			}}
			out, e := service.WatchResidentTerminalRecovery(ctx, requested, expected, time.Second, exited)
			if e == nil || out.Recovery != nil || out.Status == "recovery_returned" || factory != 0 {
				t.Fatal(mode, out, e, factory)
			}
			assertB87DurableStateUnchanged(t, original.WorkspaceHash, old, residentStatusTree(t, scope.StateDir), mode)
			after, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil || after.Revision != original.Revision || !reflect.DeepEqual(after.Workflow, original.Workflow) {
				t.Fatal(after, e)
			}
		})
	}
}

// Genuine copied original receipt tree preserves every byte but not host inode.
// The old watcher->public recover handoff lost the earlier physical proof.
func TestB89WatchRecoveryRejectsDifferentPhysicalProof(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	expected := b89WatchExpected(t, scope, prepared)
	_, _, exited, exitErr := b89WatchChild(t, scope, prepared, "terminal")
	<-exited
	var childError *exec.ExitError
	if e := <-exitErr; !errors.As(e, &childError) || childError.ExitCode() != b87RecoveryExit {
		t.Fatal(e)
	}
	ctx := t.Context()
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	original, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil {
		t.Fatal(e)
	}
	owner, e := InspectResidentHostOwner(control, expected.HostID, expected.Selection, original.digest)
	if e != nil || !owner.RecoveryOnlyEligible {
		t.Fatal(owner, e)
	}
	// This is entirely within the isolated fixture. Preserve original directory
	// and every original receipt; substitute a differently identified copy.
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	prior := expected.HostID + ".original-fixture"
	if e := base.Rename(expected.HostID, prior); e != nil {
		t.Fatal(e)
	}
	if e := base.Mkdir(expected.HostID, 0700); e != nil {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(filepath.Join(base.Name(), prior))
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		info, e := entry.Info()
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			t.Fatal("unexpected fixture receipt", entry.Name(), e)
		}
		raw, e := base.ReadFile(filepath.Join(prior, entry.Name()))
		if e != nil {
			t.Fatal(e)
		}
		if e = base.WriteFile(filepath.Join(expected.HostID, entry.Name()), raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	fresh, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil || fresh.attempt != original.attempt || fresh.digest != original.digest || original.same(fresh) || os.SameFile(original.hostInfo, fresh.hostInfo) {
		t.Fatal("actual identical copied receipt root fixture invalid", e)
	}
	// Real prior observation must survive across the private recovery entry;
	// the earlier production called the public method using only HostID.
	old, e := (Service{}).GetTask(ctx, scope, prepared.ID)
	if e != nil || old.Workflow == nil {
		t.Fatal(old, e)
	}
	tree := residentStatusTree(t, scope.StateDir)
	factories := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		factories++
		return nil, errors.New("replacement host must not start Program")
	}}
	out, e := service.recoverResidentWorker(ctx, scope, expected.HostID, nil, true, &original)
	if !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || out.Status != "" || factories != 0 {
		t.Fatal(out, e, factories)
	}
	assertB87DurableStateUnchanged(t, old.WorkspaceHash, tree, residentStatusTree(t, scope.StateDir), "exact earlier host proof differs")
	after, e := (Service{}).GetTask(ctx, scope, prepared.ID)
	if e != nil || after.Revision != old.Revision || !reflect.DeepEqual(after.Workflow, old.Workflow) {
		t.Fatal(after, e)
	}
	if runs, e := (Service{}).ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config); e != nil || len(runs) != 1 {
		t.Fatal(runs, e)
	}
}
