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

// One original physical resident child; actual persisted read/tool/turn close,
// actual child exit/reap; explicit safe-turn mode only, original Run never replaced.
func TestB90WatchActualOriginalSafeTurnReapedToAsk(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	expected := b89WatchExpected(t, scope, prepared)
	_, proof, exited, exitErr := b89WatchChild(t, scope, prepared, "safe-turn-live")
	ctx := t.Context()
	s := Service{}
	original, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || original.Workflow == nil {
		t.Fatal(original, e)
	}
	runID := original.Workflow.Steps[0].RunID
	read := func() []domain.Event {
		t.Helper()
		j, e := openReadOnlyJournalContext(ctx, scope.StateDir, original.WorkspaceHash)
		if e != nil {
			t.Fatal(e)
		}
		defer j.Close()
		ev, e := j.Load(ctx, runID)
		if e != nil {
			t.Fatal(e)
		}
		return ev
	}
	before := read()
	prior, e := domain.Replay(before)
	if e != nil || prior.CurrentTurn != nil || prior.PendingApproval != nil || prior.PendingOperation != nil || before[len(before)-1].Type != domain.EventTurnClosed {
		t.Fatal(prior, e)
	}
	provider := &b87RecoveryProvider{t: t, mode: "recovered"}
	factories := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { factories++; return provider, nil }}
	type observed struct {
		out ResidentSafeTurnWatchResult
		err error
	}
	result := make(chan observed, 1)
	go func() {
		out, e := service.WatchResidentSafeTurnRecovery(ctx, scope, expected, 5*time.Second, exited)
		result <- observed{out, e}
	}()
	select {
	case o := <-result:
		t.Fatal("watch acted before actual owner exit", o)
	case <-time.After(40 * time.Millisecond):
	}
	if e := os.WriteFile(proof+".release", []byte("isolated physical exit"), 0600); e != nil {
		t.Fatal(e)
	}
	got := <-result
	var exit *exec.ExitError
	if e := <-exitErr; !errors.As(e, &exit) || exit.ExitCode() != b87RecoveryExit {
		t.Fatal(e)
	}
	var waiting *ports.WaitingApprovalError
	if got.out.Status != "recovery_returned" || got.out.Recovery == nil || got.out.Recovery.RunID != runID ||
		got.out.Recovery.ProgramRunID != "" || got.out.Recovery.ProgramPhase != "" || got.out.Recovery.RunPhase != "waiting_approval" ||
		!errors.As(got.err, &waiting) || waiting.RunID != runID || provider.calls != 1 || factories != 1 {
		t.Fatal(got, factories, provider.calls)
	}
	after := read()
	if len(after) <= len(before) || !reflect.DeepEqual(before, after[:len(before)]) {
		t.Fatal("original events replaced")
	}
	models, ops := 0, 0
	for _, ev := range after {
		if ev.Type == domain.EventModelRequestStarted {
			models++
		}
		if ev.Type == domain.EventOperationStarted {
			ops++
		}
	}
	if models != 2 || ops != 1 {
		t.Fatal("recovery repeated original read or performed patch", models, ops)
	}
	now, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || now.Revision != original.Revision || now.Workflow.Steps[0].RunID != runID || now.Workflow.PendingApproval == nil {
		t.Fatal(now, e)
	}
	for _, step := range now.Workflow.Steps[1:] {
		if step.RunID != "" || len(step.Attempts) != 0 {
			t.Fatal("tail dispatched", step)
		}
	}
	if _, e := os.Lstat(filepath.Join(scope.Workspace, "never-unapproved.txt")); !os.IsNotExist(e) {
		t.Fatal("patch executed", e)
	}
	if runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config); e != nil || len(runs) != 1 {
		t.Fatal(runs, e)
	}
	if _, e := service.WatchResidentSafeTurnRecovery(ctx, scope, expected, time.Second, exited); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || provider.calls != 1 || factories != 1 {
		t.Fatal(e)
	}
	if later := read(); !reflect.DeepEqual(later, after) {
		t.Fatal("duplicate watch changed original Run")
	}
}

func TestB90WatchSafeTurnNeverFallbackOrActOutsideOriginalBoundary(t *testing.T) {
	for _, mode := range []string{"terminal", "old-terminal-watch", "unknown-model", "unknown-operation", "ask", "pre-attach", "pre-run", "expired", "limit", "ambient-credential", "stop", "config-drift", "normal-return"} {
		t.Run(mode, func(t *testing.T) {
			scope, prepared, _ := func() (TaskScope, TaskView, PreparedTaskFirstStartOptions) {
				if mode == "expired" {
					return residentFirstDispatchFixtureWithLimits(t, 4, "2s")
				}
				if mode == "limit" {
					return residentFirstDispatchFixtureWithLimits(t, 1, "")
				}
				return residentFirstDispatchFixture(t)
			}()
			if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
				t.Fatal(e)
			}
			expected := b89WatchExpected(t, scope, prepared)
			childMode := mode
			if mode == "old-terminal-watch" || mode == "ambient-credential" || mode == "stop" || mode == "config-drift" {
				childMode = "closed"
			}
			_, _, exited, exitErr := b89WatchChild(t, scope, prepared, childMode)
			<-exited
			var childExit *exec.ExitError
			code := b87RecoveryExit
			if mode == "normal-return" {
				code = 6
			}
			if e := <-exitErr; !errors.As(e, &childExit) || childExit.ExitCode() != code {
				t.Fatal(e)
			}
			ctx := t.Context()
			s := Service{}
			current, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "expired" {
				j, e := openReadOnlyJournalContext(ctx, scope.StateDir, current.WorkspaceHash)
				if e != nil {
					t.Fatal(e)
				}
				ev, e := j.Load(ctx, current.Workflow.Steps[0].RunID)
				_ = j.Close()
				if e != nil {
					t.Fatal(e)
				}
				run, e := domain.Replay(ev)
				if e != nil {
					t.Fatal(e)
				}
				if d := time.Until(run.CreatedAt.Add(2*time.Second)) + 20*time.Millisecond; d > 0 {
					time.Sleep(d)
				}
			}
			if mode == "ambient-credential" {
				t.Setenv(scope.Config.Provider.APIKeyEnv, "isolated-test-only-not-a-real-credential")
			}
			if mode == "stop" {
				control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				host, _, e := OpenRuntimeHostPrivateDirectory(base, expected.HostID)
				if e != nil {
					t.Fatal(e)
				}
				e = WriteRuntimeHostMarker(host, RuntimeHostCancelMarker)
				_ = host.Close()
				_ = base.Close()
				if e != nil {
					t.Fatal(e)
				}
			}
			requested := scope
			if mode == "config-drift" {
				requested.Config.Provider.Model += "different"
			}
			before := residentStatusTree(t, scope.StateDir)
			factories := 0
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				factories++
				return nil, errors.New("no original safe turn dispatch is authorized")
			}}
			if mode == "old-terminal-watch" {
				out, e := svc.WatchResidentTerminalRecovery(ctx, scope, expected, time.Second, exited)
				if e == nil || out.Recovery != nil || out.Status == "recovery_returned" {
					t.Fatal(out, e)
				}
			} else {
				out, e := svc.WatchResidentSafeTurnRecovery(ctx, requested, expected, time.Second, exited)
				if out.Recovery != nil || out.Status == "recovery_returned" {
					t.Fatal(out, e)
				}
				if mode == "normal-return" {
					if e != nil || out.Status != "result_recorded" {
						t.Fatal(out, e)
					}
				} else if e == nil {
					t.Fatal(mode, out, e)
				}
			}
			if factories != 0 {
				t.Fatal("provider constructed for an unsafe original")
			}
			assertB87DurableStateUnchanged(t, current.WorkspaceHash, before, residentStatusTree(t, scope.StateDir), mode)
			after, e := s.GetTask(ctx, scope, prepared.ID)
			if e != nil || after.Revision != current.Revision || !reflect.DeepEqual(after.Workflow, current.Workflow) {
				t.Fatal(after, e)
			}
		})
	}
}

// The prior exact Launch proof is mandatory in the new explicit safe-turn
// watcher too. Replacing the physical host root, even with original bytes, has
// no authority to continue. Exercise the actual B89 private handoff edge.
func TestB90WatchSafeTurnRejectsReplacementPhysicalProof(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	expected := b89WatchExpected(t, scope, prepared)
	_, _, exited, exitErr := b89WatchChild(t, scope, prepared, "closed")
	<-exited
	var childExit *exec.ExitError
	if e := <-exitErr; !errors.As(e, &childExit) || childExit.ExitCode() != b87RecoveryExit {
		t.Fatal(e)
	}
	ctx := t.Context()
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	prior, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	oldName := expected.HostID + ".old-fixture"
	if e := base.Rename(expected.HostID, oldName); e != nil {
		t.Fatal(e)
	}
	if e := base.Mkdir(expected.HostID, 0700); e != nil {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(filepath.Join(base.Name(), oldName))
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		info, e := entry.Info()
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			t.Fatal(entry.Name(), e)
		}
		raw, e := base.ReadFile(filepath.Join(oldName, entry.Name()))
		if e != nil {
			t.Fatal(e)
		}
		if e = base.WriteFile(filepath.Join(expected.HostID, entry.Name()), raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	fresh, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil || fresh.digest != prior.digest || fresh.attempt != prior.attempt || prior.same(fresh) {
		t.Fatal("actual copied roots fixture not established", e)
	}
	old, e := (Service{}).GetTask(ctx, scope, prepared.ID)
	if e != nil {
		t.Fatal(e)
	}
	before := residentStatusTree(t, scope.StateDir)
	factories := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		factories++
		return nil, errors.New("must not load model for replacement host")
	}}
	out, e := service.recoverResidentWorker(ctx, scope, expected.HostID, nil, false, &prior)
	if !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || out.Status != "" || factories != 0 {
		t.Fatal(out, e, factories)
	}
	assertB87DurableStateUnchanged(t, old.WorkspaceHash, before, residentStatusTree(t, scope.StateDir), "safe-turn copied prior proof")
}

// An explicitly chosen safe-turn watch that expires or is cancelled cannot
// continue later, even when the original actually reaches a safe boundary.
func TestB90WatchSafeTurnCancellationAndTimeoutDoNotStopChild(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			scope, prepared, _ := residentFirstDispatchFixture(t)
			if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
				t.Fatal(e)
			}
			expected := b89WatchExpected(t, scope, prepared)
			_, proof, exited, exitErr := b89WatchChild(t, scope, prepared, "safe-turn-live")
			s := Service{}
			current, e := s.GetTask(t.Context(), scope, prepared.ID)
			if e != nil {
				t.Fatal(e)
			}
			before := residentStatusTree(t, scope.StateDir)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			factories := 0
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				factories++
				return nil, errors.New("ended watcher must not dispatch")
			}}
			type observed struct {
				out ResidentSafeTurnWatchResult
				err error
			}
			done := make(chan observed, 1)
			duration := time.Second
			if mode == "timeout" {
				duration = 30 * time.Millisecond
			}
			go func() {
				out, e := svc.WatchResidentSafeTurnRecovery(ctx, scope, expected, duration, exited)
				done <- observed{out, e}
			}()
			if mode == "cancel" {
				select {
				case o := <-done:
					t.Fatal("watch acted before cancellation", o)
				case <-time.After(40 * time.Millisecond):
				}
				cancel()
			}
			got := <-done
			wantStatus, wantErr := "deadline_without_confirmation", error(context.DeadlineExceeded)
			if mode == "cancel" {
				wantStatus, wantErr = "cancelled", context.Canceled
			}
			if got.out.Status != wantStatus || !errors.Is(got.err, wantErr) || got.out.Recovery != nil || factories != 0 {
				t.Fatal(got, factories)
			}
			select {
			case <-exited:
				t.Fatal("watch stopped actual original child")
			default:
			}
			assertB87DurableStateUnchanged(t, current.WorkspaceHash, before, residentStatusTree(t, scope.StateDir), mode)
			if e := os.WriteFile(proof+".release", []byte("fixture explicitly releases child"), 0600); e != nil {
				t.Fatal(e)
			}
			<-exited
			var childErr *exec.ExitError
			if e := <-exitErr; !errors.As(e, &childErr) || childErr.ExitCode() != b87RecoveryExit {
				t.Fatal(e)
			}
			final, e := s.GetTask(t.Context(), scope, prepared.ID)
			if e != nil || final.Revision != current.Revision || !reflect.DeepEqual(final.Workflow, current.Workflow) {
				t.Fatal(final, e)
			}
		})
	}
}
