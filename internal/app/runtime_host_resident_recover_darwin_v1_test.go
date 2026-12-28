//go:build darwin

// IGNORED DRAFT: not compiled or applied pending B86 final and B87 GO.
// Actual child uses existing B85 claim authority, not forged Journal rows.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b87RecoveryProofEnv = "YIFOLD_B87_ISOLATED_RECOVERY_PROOF"
const b87RecoverySentinel = "B87 isolated resident recovery fixture v1"
const b87RecoveryHostID = "0123456789abcdef0123456789abcdef"
const b87RecoveryExit = 79

type b87RecoveryProof struct {
	Sentinel          string
	Scope             TaskScope
	TaskID            TaskID
	ConfigFingerprint string
	Mode              string
}

type b87RecoveryProvider struct {
	t     *testing.T
	mode  string
	calls int
}

func (p *b87RecoveryProvider) Stream(_ context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	if (p.mode == "terminal" || p.mode == "terminal-live") && p.calls == 2 {
		if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "Original isolated worker fact observed"}); e != nil {
			return e
		}
		if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); e != nil {
			return e
		}
		return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
	}
	if p.calls != 1 {
		return errors.New("unexpected repeated fixture request")
	}
	var call ports.ToolCall
	switch p.mode {
	case "recovered":
		raw, e := json.Marshal(req.Messages)
		if e != nil || !strings.Contains(string(raw), "B87 prior fact") {
			p.t.Errorf("original actual read result absent from recovery request")
			return errors.New("missing original prior read")
		}
		call = ports.ToolCall{ID: "new-patch-ask", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"never-unapproved.txt","mode":"create","content":"new marker"}`)}
	case "ask", "normal-return":
		call = ports.ToolCall{ID: "original-patch-ask", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"never-unapproved.txt","mode":"create","content":"old marker"}`)}
	default:
		call = ports.ToolCall{ID: "original-read", Name: "read_file", Arguments: json.RawMessage(`{"path":"fact.txt"}`)}
	}
	if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &call}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "tool_calls"})
}

func TestB87ResidentRecoveryChild(t *testing.T) {
	proofPath := os.Getenv(b87RecoveryProofEnv)
	if proofPath == "" {
		t.Skip("isolated child only")
	}
	if !filepath.IsAbs(proofPath) || filepath.Base(proofPath) != "b87-proof.json" {
		t.Fatal("invalid fixture proof")
	}
	raw, e := os.ReadFile(proofPath)
	if e != nil {
		t.Fatal(e)
	}
	var proof b87RecoveryProof
	if json.Unmarshal(raw, &proof) != nil || proof.Sentinel != b87RecoverySentinel ||
		proof.Scope.Config.Fingerprint() != proof.ConfigFingerprint ||
		!strings.HasPrefix(proof.Scope.Config.Provider.BaseURL, "http://127.0.0.1:") {
		t.Fatal("invalid synthetic proof")
	}
	s := Service{}
	ctx := t.Context()
	prepared, e := s.GetTask(ctx, proof.Scope, proof.TaskID)
	if e != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached {
		t.Fatal(prepared, e)
	}
	control, lease, base, host, attempt, digest := newStatusLaunch(t, proof.Scope, prepared, b87RecoveryHostID)
	if e = lease.RecordOwner(attempt.HostID, attempt.Selection, digest); e != nil {
		t.Fatal(e)
	}
	if e = s.RecordResidentHostDispatch(ctx, proof.Scope, control, lease, base, host, attempt, digest); e != nil {
		t.Fatal(e)
	}
	if proof.Mode == "pre-attach" {
		os.Exit(b87RecoveryExit)
	}
	provider := &b87RecoveryProvider{t: t, mode: proof.Mode}
	service := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != proof.Scope.Config.Provider.BaseURL {
			return nil, errors.New("unexpected endpoint")
		}
		if proof.Mode == "pre-run" {
			os.Exit(b87RecoveryExit)
		}
		return provider, nil
	}}
	onEvent := func(event domain.Event) {
		edge := false
		switch proof.Mode {
		case "closed", "live", "expired", "limit", "safe-turn-live":
			var p domain.TurnClosedPayload
			edge = event.Type == domain.EventTurnClosed && json.Unmarshal(event.Payload, &p) == nil && p.Outcome == "continue"
		case "terminal", "terminal-live":
			edge = event.Type == domain.EventRunCompleted
		case "normal-return":
			edge = false
		case "unknown-model":
			edge = event.Type == domain.EventModelRequestStarted
		case "unknown-operation":
			edge = event.Type == domain.EventOperationStarted
		case "ask":
			edge = event.Type == domain.EventApprovalRequested
		default:
			os.Exit(97)
		}
		if !edge {
			return
		}
		if proof.Mode == "live" {
			if e := os.WriteFile(proofPath+".ready", []byte("actual closed turn"), 0600); e != nil {
				os.Exit(97)
			}
			for {
				time.Sleep(time.Second)
			} // test child is killed/reaped only by its parent
		}
		if proof.Mode == "terminal-live" || proof.Mode == "safe-turn-live" {
			if e := os.WriteFile(proofPath+".ready", []byte("actual durable selected boundary"), 0600); e != nil {
				os.Exit(97)
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, e := os.Lstat(proofPath + ".release"); e == nil {
					break
				}
				if time.Now().After(deadline) {
					os.Exit(97)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		os.Exit(b87RecoveryExit) // original Journal Append+Apply has already completed
	}
	// Proposed private extraction only hands existing EventSink into the original
	// production resident start path; original lease/global/local authority still required.
	_, e = service.startResidentPreparedTaskWithLaunchRecord(ctx, proof.Scope, control, lease, base, host, attempt, digest, onEvent)
	if proof.Mode == "normal-return" {
		var waiting *ports.WaitingApprovalError
		if !errors.As(e, &waiting) || provider.calls != 1 {
			t.Fatal("normal exact Ask not reached", e)
		}
		if e := WriteResidentHostResult(base, host, attempt, digest, 6); e != nil {
			t.Fatal(e)
		}
		if e := WriteRuntimeHostMarker(host, RuntimeHostClosedMarker); e != nil {
			t.Fatal(e)
		}
		os.Exit(6)
	}
	t.Fatalf("did not reach real persisted interruption edge: %v", e)
}

func b87RecoveryChildCommand(t *testing.T, scope TaskScope, id TaskID, mode string) (*exec.Cmd, string) {
	t.Helper()
	proofDir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	proofPath := filepath.Join(proofDir, "b87-proof.json")
	raw, e := json.Marshal(b87RecoveryProof{b87RecoverySentinel, scope, id, scope.Config.Fingerprint(), mode})
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(proofPath, raw, 0600); e != nil {
		t.Fatal(e)
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestB87ResidentRecoveryChild$")
	cmd.Dir = proofDir
	home := os.Getenv("HOME") // B85 fixture already created an isolated physical HOME
	cmd.Env = []string{
		"HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + filepath.Join(home, "yifold"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"TMPDIR=/tmp", "TZ=UTC", b87RecoveryProofEnv + "=" + proofPath,
	}
	return cmd, proofPath
}

func TestB87ResidentRecoveryActualOriginalWorker(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
		t.Fatal(e)
	}
	cmd, _ := b87RecoveryChildCommand(t, scope, prepared.ID, "closed")
	out, e := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(e, &exited) || exited.ExitCode() != b87RecoveryExit {
		t.Fatal("child did not actually exit at original durable close", e, string(out))
	}
	ctx := t.Context()
	s := Service{}
	status, e := s.InspectResidentHostDispatchStatus(ctx, scope.Workspace, scope.StateDir, b87RecoveryHostID)
	if e != nil || status.Status != "dispatch_recorded" || !status.OwnerRecorded {
		t.Fatal(status, e)
	}
	cold, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || cold.Workflow == nil || cold.Workflow.Steps[0].RunID == "" {
		t.Fatal(cold, e)
	}
	runID := cold.Workflow.Steps[0].RunID
	j, e := openReadOnlyJournalContext(ctx, scope.StateDir, cold.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	before, e := j.Load(ctx, runID)
	_ = j.Close()
	if e != nil || len(before) == 0 || before[len(before)-1].Type != domain.EventTurnClosed {
		t.Fatal(e)
	}
	prior, e := domain.Replay(before)
	if e != nil || prior.State != domain.RunRunning || prior.CurrentTurn != nil || prior.PendingOperation != nil || prior.PendingApproval != nil {
		t.Fatal(prior, e)
	}
	provider := &b87RecoveryProvider{t: t, mode: "recovered"}
	construct := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { construct++; return provider, nil }}
	// Proposed public explicit recovery. Actual old pending Ask is expected, not
	// automatic approval, and actual original Run remains bound.
	_, e = service.RecoverResidentWorker(ctx, scope, b87RecoveryHostID, nil)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || waiting.RunID != runID || construct != 1 || provider.calls != 1 {
		t.Fatal("exact original worker did not reach new Ask", e, construct, provider.calls)
	}
	afterTask, e := s.GetTask(ctx, scope, prepared.ID)
	if e != nil || afterTask.Revision != cold.Revision || afterTask.Workflow == nil || afterTask.Workflow.Steps[0].RunID != runID || afterTask.Workflow.PendingApproval == nil {
		t.Fatal(afterTask, e)
	}
	for _, step := range afterTask.Workflow.Steps[1:] {
		if step.RunID != "" || len(step.Attempts) != 0 {
			t.Fatal("tail dispatched", step)
		}
	}
	j, e = openReadOnlyJournalContext(ctx, scope.StateDir, cold.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	after, e := j.Load(ctx, runID)
	_ = j.Close()
	if e != nil || len(after) <= len(before) || !reflect.DeepEqual(before, after[:len(before)]) {
		t.Fatal("original journal replaced", e)
	}
	starts, models := 0, 0
	for _, event := range after {
		if event.Type == domain.EventOperationStarted {
			starts++
		}
		if event.Type == domain.EventModelRequestStarted {
			models++
		}
	}
	if starts != 1 || models != 2 {
		t.Fatal("historical operation replayed or model counts wrong", starts, models)
	}
	if _, e = os.Lstat(filepath.Join(scope.Workspace, "never-unapproved.txt")); !os.IsNotExist(e) {
		t.Fatal("new Ask silently approved", e)
	}
	runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
	if e != nil || len(runs) != 1 {
		t.Fatal(runs, e)
	}
	// Current Ask is separate original authority; repeated recovery never resends.
	if _, e = service.RecoverResidentWorker(ctx, scope, b87RecoveryHostID, nil); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || construct != 1 || provider.calls != 1 {
		t.Fatal("recovery repeated pending approval", e)
	}
}

func TestB87ResidentRecoveryBlocksRealUnsafeBoundaries(t *testing.T) {
	for _, mode := range []string{"pre-attach", "pre-run", "unknown-model", "unknown-operation", "ask", "live", "stop", "expired", "limit", "wrong-config"} {
		t.Run(mode, func(t *testing.T) {
			limit, wall := uint64(4), ""
			if mode == "limit" {
				limit = 1
			}
			if mode == "expired" {
				wall = "2s"
			}
			scope, prepared, _ := residentFirstDispatchFixtureWithLimits(t, limit, wall)
			if e := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); e != nil {
				t.Fatal(e)
			}
			childMode := mode
			if mode == "stop" || mode == "wrong-config" {
				childMode = "closed"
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
						t.Fatal("live child failed to reach real close")
					}
					time.Sleep(10 * time.Millisecond)
				}
			} else {
				out, e := cmd.CombinedOutput()
				var exited *exec.ExitError
				if !errors.As(e, &exited) || exited.ExitCode() != b87RecoveryExit {
					t.Fatal(e, string(out))
				}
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
			}
			construct := 0
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				construct++
				return nil, errors.New("must not build provider")
			}}
			original, e := (Service{}).GetTask(t.Context(), scope, prepared.ID)
			if e != nil || original.WorkflowBinding == nil {
				t.Fatal(original, e)
			}
			if mode == "pre-attach" || mode == "pre-run" {
				if mode == "pre-attach" && (original.Revision != prepared.Revision || original.WorkflowBinding.Attached || original.Workflow != nil) {
					t.Fatal("expected real preattach claim", original)
				}
				if mode == "pre-run" && (original.Revision != prepared.Revision+1 || !original.WorkflowBinding.Attached || original.Workflow == nil || original.Workflow.Sequence != 1 || original.Workflow.Steps[0].RunID != "") {
					t.Fatal("expected real attached first-run gap", original)
				}
				runs, e := (Service{}).ListRuns(t.Context(), scope.Workspace, scope.StateDir, scope.Config)
				if e != nil || len(runs) != 0 {
					t.Fatal(runs, e)
				}
				before := residentStatusTree(t, scope.StateDir)
				if _, e = service.RecoverResidentWorker(t.Context(), scope, b87RecoveryHostID, nil); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || construct != 0 {
					t.Fatal(mode, e, construct)
				}
				after := residentStatusTree(t, scope.StateDir)
				assertB87DurableStateUnchanged(t, original.WorkspaceHash, before, after, mode)
				fresh, e := (Service{}).GetTask(t.Context(), scope, prepared.ID)
				runs, re := (Service{}).ListRuns(t.Context(), scope.Workspace, scope.StateDir, scope.Config)
				if e != nil || re != nil || len(runs) != 0 || fresh.Revision != original.Revision || !reflect.DeepEqual(fresh.Workflow, original.Workflow) {
					t.Fatal(fresh, e, re, runs)
				}
				return
			}
			if original.Workflow == nil || original.Workflow.Steps[0].RunID == "" {
				t.Fatal(original)
			}
			runID := original.Workflow.Steps[0].RunID
			load := func() []domain.Event {
				j, e := openReadOnlyJournalContext(t.Context(), scope.StateDir, original.WorkspaceHash)
				if e != nil {
					t.Fatal(e)
				}
				defer j.Close()
				events, e := j.Load(t.Context(), runID)
				if e != nil {
					t.Fatal(e)
				}
				return events
			}
			beforeEvents := load()
			if mode == "expired" {
				run, e := domain.Replay(beforeEvents)
				wall, we := scope.Config.WallTime()
				if e != nil || we != nil {
					t.Fatal(e, we)
				}
				if wait := time.Until(run.CreatedAt.Add(wall)) + 10*time.Millisecond; wait > 0 {
					if wait > 3*time.Second {
						t.Fatal("unexpected fixture expiry interval", wait)
					}
					time.Sleep(wait)
				}
				if time.Now().Before(run.CreatedAt.Add(wall)) {
					t.Fatal("actual original wall budget not expired")
				}
			}
			if mode == "limit" {
				count := 0
				for _, e := range beforeEvents {
					if e.Type == domain.EventModelRequestStarted {
						count++
					}
				}
				if count != 1 || original.WorkflowBinding.MaxModelRequests != 1 {
					t.Fatal("actual original logical cap not exhausted", count)
				}
			}
			recoveryScope := scope
			if mode == "wrong-config" {
				recoveryScope.Config.Budget.MaxTurns++
			}
			before := residentStatusTree(t, scope.StateDir)
			if _, e := service.RecoverResidentWorker(t.Context(), recoveryScope, b87RecoveryHostID, nil); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || construct != 0 {
				t.Fatal(mode, e, construct)
			}
			after := residentStatusTree(t, scope.StateDir)
			assertB87DurableStateUnchanged(t, original.WorkspaceHash, before, after, mode)
			fresh, e := (Service{}).GetTask(t.Context(), scope, prepared.ID)
			if e != nil || fresh.Revision != original.Revision || fresh.Workflow == nil || fresh.Workflow.Sequence != original.Workflow.Sequence ||
				!reflect.DeepEqual(beforeEvents, load()) {
				t.Fatal("original task/workflow/journal changed", mode, e)
			}
		})
	}
}

// SQLite readers may update only existing SHM bookkeeping after abrupt process loss.
func assertB87DurableStateUnchanged(t *testing.T, hash string, before, after map[string]string, mode string) {
	t.Helper()
	originalDBDir := filepath.Join("workspaces", safeWorkspaceDir(hash))
	for _, name := range []string{"runs.db-shm", "workflow.db-shm"} {
		key := filepath.Join(originalDBDir, name)
		b, ok := before[key]
		a, present := after[key]
		if ok && present && strings.SplitN(b, ":", 2)[0] == strings.SplitN(a, ":", 2)[0] {
			after[key] = b
		}
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("blocked recovery changed durable state or file inventory", mode)
	}
}
