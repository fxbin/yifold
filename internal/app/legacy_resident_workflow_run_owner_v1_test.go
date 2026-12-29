//go:build darwin

package app

import (
	"context"
	"errors"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestLegacyResidentWorkflowOwnerB396ExactOriginal(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if err := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, _ := b87RecoveryChildCommand(t, scope, prepared.ID, "closed")
	raw, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != b87RecoveryExit {
		t.Fatal(err, string(raw))
	}
	ctx := t.Context()
	factory := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { factory++; return nil, errors.New("unexpected provider") }}
	current, err := service.GetTask(ctx, scope, prepared.ID)
	if err != nil || current.Workflow == nil {
		t.Fatal(err)
	}
	e, s, release, err := service.openWorkflowMutation(ctx, WorkflowScope(scope), workflow.ID(current.Workflow.WorkflowID), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	node, a, err := e.workflowActionAttempt(s, taskWorkerStepID)
	if err != nil {
		t.Fatal(err)
	}
	run, events, observation, err := e.loadLegacyResidentStepRunV1(ctx, s, s.SessionID, a)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := workflowConfiguredNode(scope.Config, e.definition, node)
	if err != nil {
		t.Fatal(err)
	}
	// Actual prior RO bookkeeping is already covered by the successful
	// original observation. Independently test each physical restriction.
	path := filepath.Join(filepath.Dir(workspaceLockPath(scope.StateDir, current.WorkspaceHash)), "runs.db")
	testLegacyResidentVolatileSHMB396V1(t, path)
	// The test restored its intentionally changed synthetic namespace.
	// Re-observe before the following original-identity/concurrency cases.
	_, events, observation, err = e.loadLegacyResidentStepRunV1(ctx, s, s.SessionID, a)
	if err != nil {
		t.Fatal(err)
	}
	opts := ResumeOptions{RunID: run.ID, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: cfg}
	if _, err = service.Resume(ctx, opts); err == nil || factory != 0 {
		t.Fatal("generic hot path escaped", err, factory)
	}
	copyE := e
	copyE.lease = nil
	if _, err = copyE.legacyResidentControlServiceV1(ctx, s, a, events, observation, cfg, legacyResidentResumeActionV1(opts), nil); err == nil {
		t.Fatal("detached owner was admitted")
	}
	fake := a
	fake.RunID = domain.NewRunID()
	wrong := opts
	wrong.RunID = fake.RunID
	if _, err = e.legacyResidentControlServiceV1(ctx, s, fake, events, observation, cfg, legacyResidentResumeActionV1(wrong), nil); err == nil {
		t.Fatal("wrong original was admitted")
	}
	// Replace only the actual original DB inode with byte-identical content.
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backup := path + ".b396-original"
	if err = os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = e.legacyResidentControlServiceV1(ctx, s, a, events, observation, cfg, legacyResidentResumeActionV1(opts), nil); err == nil {
		t.Fatal("same-byte physical replacement accepted")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	// Fresh observation deliberately occurs only after the test restores its original inode.
	_, events, observation, err = e.loadLegacyResidentStepRunV1(ctx, s, s.SessionID, a)
	if err != nil {
		t.Fatal(err)
	}
	owned, err := e.legacyResidentControlServiceV1(ctx, s, a, events, observation, cfg, legacyResidentResumeActionV1(opts), nil)
	if err != nil || owned.legacyResidentWorkflowOwner == nil {
		t.Fatal(err)
	}
	if _, err = owned.Resume(ctx, wrong); err == nil || factory != 0 {
		t.Fatal("owner changed original", err, factory)
	}
	if _, err = owned.Resume(ctx, opts); err == nil || factory != 0 {
		t.Fatal("owner retried", err, factory)
	}
	// Concurrent callers of the same exact one-use owner: one admission only.
	concurrent, err := e.legacyResidentControlServiceV1(ctx, s, a, events, observation, cfg, legacyResidentResumeActionV1(opts), nil)
	if err != nil {
		t.Fatal(err)
	}
	gate := concurrent.legacyResidentWorkflowOwner
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for n := 0; n < 2; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- gate.begin(ctx, opts.Workspace, opts.StateDir, opts.Config, legacyResidentResumeActionV1(opts))
		}()
	}
	wg.Wait()
	close(results)
	admitted := 0
	for err := range results {
		if err == nil {
			admitted++
		}
	}
	if admitted != 1 {
		t.Fatal("one-use admission not atomic", admitted)
	}
	w, h, err := workspaceFor(opts.Workspace, opts.Config)
	if err != nil {
		t.Fatal(err)
	}
	boots := []*Boot{{Config: cfg, Workspace: w, WorkspaceHash: h}, {Config: cfg, Workspace: w, WorkspaceHash: h}}
	bootResults := make(chan int, 2)
	for n := range boots {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if gate.openBoot(boots[n], opts.StateDir, cfg) == nil {
				bootResults <- n
			}
		}(n)
	}
	wg.Wait()
	close(bootResults)
	opened := 0
	for n := range bootResults {
		opened++
		if err = boots[n].Close(); err != nil {
			t.Fatal(err)
		}
	}
	if opened != 1 {
		t.Fatal("one-use Boot not atomic", opened)
	}
	_, after, err := e.loadVersionedStepRun(ctx, s.SessionID, a)
	if err != nil || !reflect.DeepEqual(events, after) {
		t.Fatal("original events changed", err)
	}
}

// Actual original killed resident Worker: the generic public Run abort is
// still denied, while its original current Workflow control may cancel it.
func TestLegacyResidentWorkflowOwnerB396WorkflowCancel(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if err := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, _ := b87RecoveryChildCommand(t, scope, prepared.ID, "closed")
	raw, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != b87RecoveryExit {
		t.Fatal(err, string(raw))
	}
	ctx := t.Context()
	factory := 0
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { factory++; return nil, errors.New("unexpected provider") }}
	current, err := service.GetTask(ctx, scope, prepared.ID)
	if err != nil || current.Workflow == nil || len(current.Workflow.Steps) == 0 {
		t.Fatal(err)
	}
	wf := current.Workflow
	id := domain.RunID(wf.Steps[0].RunID)
	j, err := openReadOnlyJournalContext(ctx, scope.StateDir, current.WorkspaceHash)
	if err != nil {
		t.Fatal(err)
	}
	before, err := j.Load(ctx, id)
	if ce := j.Close(); err == nil {
		err = ce
	}
	if err != nil || len(before) < 2 {
		t.Fatal(err)
	}
	execution, snapshot, release, err := service.openWorkflowMutation(ctx, WorkflowScope(scope), workflow.ID(wf.WorkflowID), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := workflowConfiguredNode(scope.Config, execution.definition, execution.definition.Nodes[snapshot.ResumeIndex])
	release()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Abort(ctx, AbortOptions{RunID: id, Reason: "isolated direct denial", Workspace: scope.Workspace, StateDir: scope.StateDir, Config: cfg}); err == nil || factory != 0 {
		t.Fatal("generic hot abort escaped", err, factory)
	}
	_, err = service.CancelWorkflow(ctx, WorkflowControlOptions{Scope: WorkflowScope(scope), WorkflowID: workflow.ID(wf.WorkflowID), Sequence: wf.Sequence, Reason: "isolated original Workflow cancel"})
	if err != nil || factory != 0 {
		t.Fatal("original cancellation failed or provider constructed", err, factory)
	}
	j, err = openReadOnlyJournalContext(ctx, scope.StateDir, current.WorkspaceHash)
	if err != nil {
		t.Fatal(err)
	}
	after, err := j.Load(ctx, id)
	if ce := j.Close(); err == nil {
		err = ce
	}
	if err != nil || len(after) <= len(before) || !reflect.DeepEqual(before, after[:len(before)]) {
		t.Fatal("original chain replaced", err)
	}
	projection, err := domain.Replay(after)
	if err != nil || !projection.Terminal() {
		t.Fatal("original run not terminal", err)
	}
	final, err := service.GetTask(ctx, scope, prepared.ID)
	if err != nil || final.Workflow == nil || !final.Workflow.Finished || final.Workflow.Steps[0].RunID != wf.Steps[0].RunID {
		t.Fatal("original Workflow not cancelled", err)
	}
}

// A private original action may not widen its approval timing or verification
// subject, and a caller-supplied replacement recovery callback is never used.
func TestLegacyResidentWorkflowOwnerB396ExactActionBinding(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	if err := os.WriteFile(filepath.Join(scope.Workspace, "fact.txt"), []byte("B87 prior fact\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, _ := b87RecoveryChildCommand(t, scope, prepared.ID, "closed")
	raw, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != b87RecoveryExit {
		t.Fatal(err, string(raw))
	}
	ctx := t.Context()
	factory := 0
	provider := &b87RecoveryProvider{t: t, mode: "recovered"}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { factory++; return provider, nil }}
	current, err := service.GetTask(ctx, scope, prepared.ID)
	if err != nil || current.Workflow == nil {
		t.Fatal(err)
	}
	e, s, release, err := service.openWorkflowMutation(ctx, WorkflowScope(scope), workflow.ID(current.Workflow.WorkflowID), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	node, a, err := e.workflowActionAttempt(s, taskWorkerStepID)
	if err != nil {
		t.Fatal(err)
	}
	run, events, observation, err := e.loadLegacyResidentStepRunV1(ctx, s, s.SessionID, a)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := workflowConfiguredNode(scope.Config, e.definition, node)
	if err != nil {
		t.Fatal(err)
	}
	opts := ResumeOptions{RunID: run.ID, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: cfg, verificationSubject: "original reviewed subject", approvalWaitAt: time.Now().UTC()}
	for _, name := range []string{"subject", "approval_wait"} {
		t.Run(name, func(t *testing.T) {
			owned, err := e.legacyResidentControlServiceV1(ctx, s, a, events, observation, cfg, legacyResidentResumeActionV1(opts), nil)
			if err != nil || owned.legacyResidentWorkflowOwner == nil {
				t.Fatal(err)
			}
			changed := opts
			if name == "subject" {
				changed.verificationSubject = "substituted subject"
			} else {
				changed.approvalWaitAt = opts.approvalWaitAt.Add(time.Second)
			}
			if _, err = owned.Resume(ctx, changed); err == nil || factory != 0 || provider.calls != 0 {
				t.Fatal("action substitution admitted", err, factory, provider.calls)
			}
		})
	}
	sentinel := errors.New("original resident recovery guard stops")
	original, substitute := 0, 0
	originalGuard := func(context.Context, []domain.Event, domain.RunProjection) error { original++; return sentinel }
	owned, err := e.legacyResidentControlServiceV1(ctx, s, a, events, observation, cfg, legacyResidentResumeActionV1(opts), originalGuard)
	if err != nil || owned.legacyResidentWorkflowOwner == nil {
		t.Fatal(err)
	}
	changed := opts
	changed.residentRecoveryGuard = func(context.Context, []domain.Event, domain.RunProjection) error { substitute++; return nil }
	if _, err = owned.Resume(ctx, changed); !errors.Is(err, sentinel) || original != 1 || substitute != 0 || provider.calls != 0 {
		t.Fatal("captured original guard not enforced", err, original, substitute, provider.calls)
	}
	_, after, err := e.loadVersionedStepRun(ctx, s.SessionID, a)
	if err != nil || !reflect.DeepEqual(events, after) {
		t.Fatal("action substitution changed original chain", err)
	}
}

// No SQL access while physical negatives are installed. Everything is a
// private disposable killed-original fixture; only SHM mtime can differ.
func testLegacyResidentVolatileSHMB396V1(t *testing.T, path string) {
	shm, wal := path+"-shm", path+"-wal"
	capture := func() func() error {
		t.Helper()
		_, require, err := legacyResidentHotObserveV1(path)
		if err != nil || require == nil {
			t.Fatal(err)
		}
		return require
	}
	t.Run("shm_mtime_only", func(t *testing.T) {
		require := capture()
		old, err := os.Lstat(shm)
		if err != nil {
			t.Fatal(err)
		}
		next := old.ModTime().Add(time.Second)
		if err = os.Chtimes(shm, next, next); err != nil {
			t.Fatal(err)
		}
		fresh, err := os.Lstat(shm)
		if err != nil || fresh.ModTime().Equal(old.ModTime()) || !legacyResidentSameOriginalSHMV1(old, fresh) {
			t.Fatal("no actual mtime-only change", err)
		}
		if err = require(); err != nil {
			t.Fatal("same SHM volatile mtime refused", err)
		}
	})
	t.Run("shm_resize", func(t *testing.T) {
		require := capture()
		old, err := os.Lstat(shm)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Truncate(shm, old.Size()+1); err != nil {
			t.Fatal(err)
		}
		blocked := require()
		if err = os.Truncate(shm, old.Size()); err != nil {
			t.Fatal(err)
		}
		if blocked == nil {
			t.Fatal("changed SHM size admitted")
		}
	})
	t.Run("shm_mode", func(t *testing.T) {
		require := capture()
		old, err := os.Lstat(shm)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(shm, 0640); err != nil {
			t.Fatal(err)
		}
		blocked := require()
		if err = os.Chmod(shm, old.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
		if blocked == nil {
			t.Fatal("changed SHM mode admitted")
		}
	})
	t.Run("shm_hardlink", func(t *testing.T) {
		require := capture()
		link := filepath.Join(filepath.Dir(filepath.Dir(path)), "b396-shm-hardlink")
		if err := os.Link(shm, link); err != nil {
			t.Fatal(err)
		}
		blocked := require()
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if blocked == nil {
			t.Fatal("hard-linked SHM admitted")
		}
	})
	t.Run("shm_replacement", func(t *testing.T) {
		require := capture()
		old, err := os.Lstat(shm)
		if err != nil {
			t.Fatal(err)
		}
		bytes, err := os.ReadFile(shm)
		if err != nil {
			t.Fatal(err)
		}
		backup := filepath.Join(filepath.Dir(filepath.Dir(path)), "b396-original-shm")
		if err = os.Rename(shm, backup); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(shm, bytes, old.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
		fresh, err := os.Lstat(shm)
		if err != nil || os.SameFile(old, fresh) || legacyResidentSameOriginalSHMV1(old, fresh) {
			t.Fatal("replacement fixture failed", err)
		}
		blocked := require()
		if err = os.Remove(shm); err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(backup, shm); err != nil {
			t.Fatal(err)
		}
		if blocked == nil {
			t.Fatal("same-byte replacement SHM admitted")
		}
	})
	t.Run("wal_mtime", func(t *testing.T) {
		require := capture()
		old, err := os.Lstat(wal)
		if err != nil {
			t.Fatal(err)
		}
		next := old.ModTime().Add(time.Second)
		if err = os.Chtimes(wal, next, next); err != nil {
			t.Fatal(err)
		}
		blocked := require()
		if err = os.Chtimes(wal, old.ModTime(), old.ModTime()); err != nil {
			t.Fatal(err)
		}
		if blocked == nil {
			t.Fatal("durable WAL metadata change admitted")
		}
	})
}
