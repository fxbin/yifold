//go:build darwin

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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

const b93ReconcileEnv = "YIFOLD_B93_ISOLATED_NOT_APPLIED"
const b93ReconcileSentinel = "B93 physical before-effect interruption v1"

type b93RetryProvider struct{ calls int }

func (p *b93RetryProvider) Stream(_ context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	if p.calls != 1 || len(req.Messages) == 0 {
		return errors.New("unexpected repeated recovery request")
	}
	raw, e := json.Marshal(req.Messages)
	last := req.Messages[len(req.Messages)-1]
	var result contract.ToolResult
	if e != nil || !strings.Contains(string(raw), "B87 prior fact") || last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil ||
		result.OK || result.Code != "reconciled_not_applied" {
		return errors.New("original human not-applied result missing; cannot re-propose original patch")
	}
	// A new model proposal for exactly the old action; a fresh OperationID and
	// independent Ask must be issued by the existing policy/Run path, not us.
	call := &ports.ToolCall{ID: "b93-fresh-patch-proposal", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"never-unapproved.txt","mode":"create","content":"new marker"}`)}
	if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "tool_calls"})
}

// Real cold independent child invokes the existing exact human reconciliation.
// No actual tool call is expected; the next physical mutation still needs Ask.
func TestB93NotAppliedDecisionChild(t *testing.T) {
	path := os.Getenv(b93ReconcileEnv)
	if path == "" {
		t.Skip("isolated reconciliation child only")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "b93-reconcile.json" {
		t.Fatal("unexpected isolated proof")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var p b92FaultProof
	if json.Unmarshal(raw, &p) != nil || p.Sentinel != b93ReconcileSentinel || p.Mode != "reconcile" || p.Verdict != "not_applied" ||
		p.Original.Reject || p.Original.ConfigFingerprint != p.Original.Scope.Config.Fingerprint() ||
		!strings.HasPrefix(p.Original.Scope.Config.Provider.BaseURL, "http://127.0.0.1:") || p.Original.Stage != "worker" ||
		p.Original.RunID == "" || p.Original.OperationID == "" || p.Original.WorkflowID == "" {
		t.Fatal("wrong original isolated not-applied proof")
	}
	provider := &b93RetryProvider{}
	svc := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Provider.BaseURL != p.Original.Scope.Config.Provider.BaseURL || c.Provider.Model != p.Original.Scope.Config.Provider.Model ||
			c.Tools.VerificationFilesOnly {
			return nil, errors.New("unexpected isolated original worker provider scope")
		}
		return provider, nil
	}}
	_, e = svc.ReconcileWorkflowStep(t.Context(), b92ReconcileOptions(p))
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || waiting.RunID != p.Original.RunID || waiting.OperationID == p.Original.OperationID || provider.calls != 1 {
		t.Fatal("not applied failed to preserve independent original re-proposal Ask", e, provider.calls)
	}
}

func b93ActualNotAppliedChild(t *testing.T, p b92FaultProof) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "b93-reconcile.json")
	p.Sentinel = b93ReconcileSentinel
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
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestB93NotAppliedDecisionChild$", "-test.v")
	cmd.Dir = dir
	home := os.Getenv("HOME")
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + filepath.Join(home, "yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=/tmp", "TZ=UTC", b93ReconcileEnv + "=" + path}
	if output, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("actual original not-applied decision child failed: %v %s", e, output)
	}
}

// Cold recovery of a killed SQLite writer may move committed WAL pages into
// runs.db when the first ordinary writer closes. For that single transition,
// compare every logical column in the exact database via mode=ro.
func b93ReadOnlyJournalRows(t *testing.T, path string) []string {
	t.Helper()
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}).String()
	db, e := sql.Open("sqlite", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var snapshot []string
	for _, query := range []string{
		"PRAGMA user_version", "PRAGMA schema_version", "PRAGMA application_id",
		"SELECT type,name,tbl_name,rootpage,sql FROM sqlite_master ORDER BY type,name",
		"SELECT version,name,sha256,applied_at FROM schema_migrations ORDER BY version",
		"SELECT run_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,turn_id,operation_id,attempt_id,payload_json,prev_hash,event_hash FROM events ORDER BY run_id,seq",
	} {
		rows, e := db.QueryContext(t.Context(), query)
		if e != nil {
			t.Fatal(e)
		}
		cols, e := rows.Columns()
		if e != nil {
			rows.Close()
			t.Fatal(e)
		}
		snapshot = append(snapshot, query)
		for rows.Next() {
			values := make([]any, len(cols))
			dest := make([]any, len(cols))
			for i := range values {
				dest[i] = &values[i]
			}
			if e := rows.Scan(dest...); e != nil {
				rows.Close()
				t.Fatal(e)
			}
			data, e := json.Marshal(values)
			if e != nil {
				rows.Close()
				t.Fatal(e)
			}
			snapshot = append(snapshot, string(data))
		}
		if e := errors.Join(rows.Err(), rows.Close()); e != nil {
			t.Fatal(e)
		}
	}
	return snapshot
}

func TestB93ResidentNotAppliedPatchNeedsNewApprovalThroughAcceptance(t *testing.T) {
	check := config.VerificationCommand{ID: "check", Argv: []string{"/usr/bin/grep", "-Fx", b91MarkerText, b91MarkerPath}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}
	scope, prepared, options := residentFirstDispatchFixtureWithCheck(t, 6, "", check, "verify exact approved marker")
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
		if e != nil || v.Workflow == nil || v.Workflow.WorkflowID != string(options.WorkflowID) || v.WorkflowBinding == nil || v.WorkflowBinding.MaxModelRequests != 6 {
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
	prior := read(workerID)
	if prior[len(prior)-1].Type != domain.EventTurnClosed {
		t.Fatal("original safe turn missing")
	}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	proof, e := captureResidentWorkerRecoveryProof(ctx, control, expected.HostID)
	if e != nil || proof.attempt != expected {
		t.Fatal("original resident proof absent", e)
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
	hostBytes := residentStatusTree(t, host.Name())
	recovery := &b87RecoveryProvider{t: t, mode: "recovered"}
	watch := Service{NewProvider: func(config.Config) (ports.Provider, error) { return recovery, nil }}
	watched, e := watch.WatchResidentSafeTurnRecovery(ctx, scope, expected, 5*time.Second, residentExited)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || watched.Recovery == nil || watched.Recovery.RunID != workerID || recovery.calls != 1 {
		t.Fatal(watched, e)
	}
	ask := current()
	if ask.Workflow.PendingApproval == nil || ask.Workflow.PendingApproval.RunID != workerID || b91TailStarted(ask) {
		t.Fatal("original patch Ask missing")
	}
	decision := func(v TaskView, stage string) b91DecisionProof {
		p := b91DecisionProof{Scope: scope, TaskID: v.ID, WorkflowID: options.WorkflowID, Sequence: v.Workflow.Sequence, Revision: v.Revision, Stage: stage}
		if q := v.Workflow.PendingApproval; q != nil {
			p.RunID, p.OperationID, p.Fingerprint = q.RunID, q.OperationID, q.Fingerprint
		}
		return p
	}
	oldApproval := decision(ask, "worker")
	oldOp := oldApproval.OperationID
	target := filepath.Join(scope.Workspace, b91MarkerPath)
	originalWorkspace := residentStatusTree(t, scope.Workspace)
	absent := func() {
		t.Helper()
		if _, e := os.Lstat(target); !os.IsNotExist(e) || !reflect.DeepEqual(originalWorkspace, residentStatusTree(t, scope.Workspace)) {
			t.Fatal("original before-effect workspace changed", e)
		}
	}
	absent()
	// The B92 actual approved patch child pauses immediately after the original
	// durable OperationStarted. In contrast to B92, NEVER release it. No SQLite
	// write fence or data/DDL mutation is used in this test.
	cmd, edge := b92FaultCommand(t, b92FaultProof{Original: oldApproval, Mode: "approve-fault"})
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
	var startedHash []byte
	deadline := time.Now().Add(10 * time.Second)
	for {
		if raw, e := os.ReadFile(edge + ".started"); e == nil {
			startedHash = raw
			break
		}
		select {
		case <-done:
			t.Fatal("original approval child exited before durable start")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("did not observe durable original operation start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	unknown := read(workerID)
	unknownProjection, e := domain.Replay(unknown)
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b91MarkerText)))
	p := unknownProjection.PendingOperation
	if e != nil || p == nil || p.ID != oldOp || p.PlannedPath != b91MarkerPath || p.PlannedBefore != "absent" ||
		p.PlannedAfter != sha || p.StartedEventHash != string(startedHash) || unknown[len(unknown)-1].Type != domain.EventOperationStarted ||
		len(unknown) <= len(prior) || !reflect.DeepEqual(unknown[:len(prior)], prior) {
		t.Fatal("original durable started operation not proven", e)
	}
	absent()
	if _, e := os.Lstat(edge + ".release"); !os.IsNotExist(e) {
		t.Fatal("before-effect child was released", e)
	}
	if e := cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	<-done
	var interrupted *exec.ExitError
	if e := <-waitErr; !errors.As(e, &interrupted) {
		t.Fatal("before-effect process not reaped", e)
	}
	wstat, ok := interrupted.Sys().(syscall.WaitStatus)
	if !ok || !wstat.Signaled() || wstat.Signal() != syscall.SIGKILL {
		t.Fatal("before-effect owner was not actually killed", interrupted)
	}
	absent()
	if !reflect.DeepEqual(read(workerID), unknown) {
		t.Fatal("unknown original start changed after actual exit")
	}
	t.Log("actual original approval child killed/reaped after durable OperationStarted and before release; original physical workspace and file absence unchanged")
	observed := current()
	if observed.Workflow.PendingReconcile == nil || observed.Workflow.PendingReconcile.RunID != workerID || observed.Workflow.PendingReconcile.OperationID != oldOp {
		t.Fatal("original pending operation missing")
	}
	factories := 0
	never := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		factories++
		return nil, errors.New("unknown original must not request model")
	}}
	if _, e := never.WatchResidentSafeTurnRecovery(ctx, scope, expected, time.Second, residentExited); !errors.Is(e, ErrResidentWorkerRecoveryBlocked) || factories != 0 {
		t.Fatal("unknown automatic dispatch", e)
	}
	if _, e := never.WorkflowResume(ctx, WorkflowResumeOptions{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, WorkflowID: options.WorkflowID, Sequence: observed.Workflow.Sequence}); !errors.Is(e, ErrWaitingReconcile) || factories != 0 {
		t.Fatal("unknown generic dispatch", e)
	}
	absent()
	if !reflect.DeepEqual(read(workerID), unknown) {
		t.Fatal("automatic attempt changed original Run")
	}
	observed = current()
	reconcile := b92FaultProof{Original: decision(observed, "worker"), Mode: "reconcile", Verdict: "not_applied", Evidence: "operator checked original physical target absent"}
	reconcile.Original.RunID, reconcile.Original.OperationID = workerID, oldOp
	firstColdRejection := true
	rejectReconcile := func(p b92FaultProof) {
		t.Helper()
		p.Original.Reject = true
		view := current()
		dbRel := filepath.Join("workspaces", safeWorkspaceDir(original.WorkspaceHash), "runs.db")
		files := []string{dbRel, dbRel + "-wal", dbRel + "-shm"}
		var logicalBefore []string
		var physicalBefore []os.FileInfo
		allowFirstCheckpoint := firstColdRejection && p.Verdict == "applied_success" && p.Original.OperationID == oldOp
		firstColdRejection = false
		if allowFirstCheckpoint {
			logicalBefore = b93ReadOnlyJournalRows(t, filepath.Join(scope.StateDir, dbRel))
			for _, name := range files {
				info, e := os.Lstat(filepath.Join(scope.StateDir, name))
				if e != nil || !info.Mode().IsRegular() {
					t.Fatal("expected original SQLite files", name, e)
				}
				physicalBefore = append(physicalBefore, info)
			}
		}
		tree := residentStatusTree(t, scope.StateDir)
		c, _ := b92FaultCommand(t, p)
		if out, e := c.CombinedOutput(); e != nil {
			t.Fatalf("wrong reconcile child: %v %s", e, out)
		}
		if !reflect.DeepEqual(current(), view) || !reflect.DeepEqual(read(workerID), unknown) {
			t.Fatal("invalid reconciliation changed pending original")
		}
		after := residentStatusTree(t, scope.StateDir)
		for n, b := range tree {
			if a, ok := after[n]; !ok || a != b {
				t.Logf("rejected verdict=%s observed existing state entry %s: before=%s after=%s", p.Verdict, n, b, a)
			}
		}
		for n, a := range after {
			if _, ok := tree[n]; !ok {
				t.Logf("rejected verdict=%s observed new state entry %s: after=%s", p.Verdict, n, a)
			}
		}
		if allowFirstCheckpoint {
			logicalAfter := b93ReadOnlyJournalRows(t, filepath.Join(scope.StateDir, dbRel))
			if !reflect.DeepEqual(logicalBefore, logicalAfter) {
				t.Fatal("first cold rejection changed durable logical SQLite data/schema")
			}
			if tree[dbRel] != after[dbRel] || tree[dbRel+"-wal"] != after[dbRel+"-wal"] {
				// Permit precisely SQLite's observed first cold WAL checkpoint,
				// not an arbitrary runs.db change or WAL growth.
				if physicalBefore[1].Size() <= 0 || tree[dbRel] == after[dbRel] {
					t.Fatal("not the observed original WAL checkpoint shape")
				}
				for i, name := range files {
					info, e := os.Lstat(filepath.Join(scope.StateDir, name))
					if e != nil || !info.Mode().IsRegular() || physicalBefore[i].Mode() != info.Mode() ||
						(i == 0 && !os.SameFile(physicalBefore[i], info)) || (i == 1 && info.Size() != 0) || tree[name] == "" || after[name] == "" {
						t.Fatal("first cold SQLite checkpoint identity/mode/WAL mismatch", name, e)
					}
					b, bok := physicalBefore[i].Sys().(*syscall.Stat_t)
					a, aok := info.Sys().(*syscall.Stat_t)
					if !bok || !aok || b.Dev != a.Dev || b.Uid != a.Uid || b.Gid != a.Gid || b.Nlink != 1 || a.Nlink != 1 {
						t.Fatal("first cold SQLite exact file device/owner/link mismatch", name)
					}
					if i > 0 {
						t.Logf("original SQLite auxiliary %s same inode=%t (SQLite may recreate it after checkpoint)", filepath.Base(name), os.SameFile(physicalBefore[i], info))
					}
					after[name] = tree[name]
				}
				t.Logf("first cold writer observed original nonempty WAL -> empty; every logical SQL row/schema/version unchanged (%d items); original DB inode plus exact auxiliary paths/device/owner/modes conserved; no claim of zero physical disk bookkeeping", len(logicalAfter))
			}
		}
		assertB87DurableStateUnchanged(t, original.WorkspaceHash, tree, after, "wrong before-effect reconciliation")
		absent()
	}
	wrong := reconcile
	wrong.Verdict = "applied_success"
	rejectReconcile(wrong)
	wrong = reconcile
	wrong.Original.Sequence++
	rejectReconcile(wrong)
	wrong = reconcile
	wrong.Original.OperationID = domain.NewOperationID()
	rejectReconcile(wrong)
	// Explicit original operator now authorizes not_applied, not another patch.
	b93ActualNotAppliedChild(t, reconcile)
	freshAsk := current()
	if freshAsk.Workflow.PendingApproval == nil || freshAsk.Workflow.PendingApproval.RunID != workerID ||
		freshAsk.Workflow.PendingApproval.OperationID == oldOp || freshAsk.Workflow.PendingReconcile != nil || b91TailStarted(freshAsk) {
		t.Fatal("missing distinct new original patch Ask", freshAsk.Workflow)
	}
	fresh := decision(freshAsk, "worker")
	if !contract.ValidEvidenceDigest(fresh.Fingerprint) {
		t.Fatal("new ask fingerprint absent")
	}
	absent()
	afterReconcile := read(workerID)
	if len(afterReconcile) <= len(unknown) || !reflect.DeepEqual(afterReconcile[:len(unknown)], unknown) {
		t.Fatal("original started history rewritten")
	}
	oldReconciles, oldAppend, newProposed, newAsks, newGrants, newStarts := 0, 0, 0, 0, 0, 0
	var oldArgs, newArgs json.RawMessage
	for _, ev := range afterReconcile {
		if ev.OperationID == nil {
			continue
		}
		if *ev.OperationID == oldOp || *ev.OperationID == fresh.OperationID {
			switch ev.Type {
			case domain.EventToolCallProposed:
				var x struct {
					ToolName  string          `json:"tool_name"`
					Arguments json.RawMessage `json:"arguments"`
				}
				if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "apply_patch" {
					t.Fatal("wrong original or new patch proposal")
				}
				if *ev.OperationID == oldOp {
					oldArgs = x.Arguments
				} else {
					newArgs = x.Arguments
					newProposed++
				}
			case domain.EventOperationReconciled:
				if *ev.OperationID != oldOp {
					t.Fatal("new operation falsely reconciled")
				}
				var x struct{ Verdict, Actor string }
				if json.Unmarshal(ev.Payload, &x) != nil || x.Verdict != "not_applied" || x.Actor != "human" {
					t.Fatal("wrong old human reconciliation")
				}
				oldReconciles++
			case domain.EventToolResultAppended:
				if *ev.OperationID == oldOp {
					var x contract.ToolResult
					if json.Unmarshal(ev.Payload, &x) != nil || x.OK || x.Code != "reconciled_not_applied" {
						t.Fatal("old unknown operation falsely succeeded")
					}
					oldAppend++
				}
			case domain.EventApprovalRequested:
				if *ev.OperationID == fresh.OperationID {
					newAsks++
				}
			case domain.EventApprovalGranted:
				if *ev.OperationID == fresh.OperationID {
					newGrants++
				}
			case domain.EventOperationStarted:
				if *ev.OperationID == fresh.OperationID {
					newStarts++
				}
			}
		}
	}
	if oldReconciles != 1 || oldAppend != 1 || newProposed != 1 || newAsks != 1 || newGrants != 0 || newStarts != 0 || !reflect.DeepEqual(oldArgs, newArgs) {
		t.Fatal("same action not re-proposed with a distinct untouched original Ask", oldReconciles, oldAppend, newProposed, newAsks, newGrants, newStarts)
	}
	t.Logf("same action new OperationID=%s; old semantic fingerprint equal to new: %t (authority remains operation-specific)", fresh.OperationID, oldApproval.Fingerprint == fresh.Fingerprint)
	// Old semantic fingerprint might be equal. Deliberately use the current
	// workflow sequence AND new fingerprint but OLD operation id. Even that
	// cannot approve the new operation.
	stale := fresh
	stale.OperationID = oldOp
	stale.Reject = true
	staleTree := residentStatusTree(t, scope.StateDir)
	b91ColdDecision(t, stale)
	if !reflect.DeepEqual(current(), freshAsk) || !reflect.DeepEqual(read(workerID), afterReconcile) {
		t.Fatal("old approval reused for new original operation")
	}
	assertB87DurableStateUnchanged(t, original.WorkspaceHash, staleTree, residentStatusTree(t, scope.StateDir), "stale original approval")
	absent()
	// A repeated reconciliation itself must also be stale, even with current
	// workflow sequence: the old operation is no longer pending.
	repeat := reconcile
	repeat.Original.Sequence = fresh.Sequence
	repeat.Original.Reject = true
	staleTree = residentStatusTree(t, scope.StateDir)
	repeatChild, _ := b92FaultCommand(t, repeat)
	if out, e := repeatChild.CombinedOutput(); e != nil {
		t.Fatalf("stale reconciliation unexpectedly dispatched: %v %s", e, out)
	}
	if !reflect.DeepEqual(current(), freshAsk) || !reflect.DeepEqual(read(workerID), afterReconcile) {
		t.Fatal("old reconciliation changed the new independent Ask")
	}
	assertB87DurableStateUnchanged(t, original.WorkspaceHash, staleTree, residentStatusTree(t, scope.StateDir), "stale original reconciliation")
	absent()
	// Only the distinct explicit user approval of this new operation may run it.
	b91ColdDecision(t, fresh)
	marker, e := os.Lstat(target)
	if e != nil || !marker.Mode().IsRegular() {
		t.Fatal("new approved patch missing", e)
	}
	if raw, e := os.ReadFile(target); e != nil || string(raw) != b91MarkerText {
		t.Fatal("new approved content incorrect", e)
	}
	programAsk := current()
	if programAsk.Workflow.ResumeIndex != 1 || programAsk.Workflow.PendingApproval == nil || programAsk.Workflow.PendingApproval.RunID == workerID ||
		programAsk.Workflow.Steps[0].RunID != workerID || len(programAsk.Workflow.Steps[0].Attempts) != 1 {
		t.Fatal("distinct fixed Program Ask missing")
	}
	workerEvents := read(workerID)
	if len(workerEvents) <= len(afterReconcile) || !reflect.DeepEqual(workerEvents[:len(afterReconcile)], afterReconcile) {
		t.Fatal("original history prefix replaced")
	}
	ops, models, oldStarts, oldSuccesses, newStarts, newSuccesses, oldGrants, newGrants, readSuccess := 0, 0, 0, 0, 0, 0, 0, 0, 0
	var actualPatchSuccess domain.Event
	for _, ev := range workerEvents {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			models++
		case domain.EventApprovalGranted:
			if ev.OperationID != nil && *ev.OperationID == oldOp {
				oldGrants++
			}
			if ev.OperationID != nil && *ev.OperationID == fresh.OperationID {
				newGrants++
			}
		case domain.EventOperationStarted:
			ops++
			if ev.OperationID != nil && *ev.OperationID == oldOp {
				oldStarts++
			}
			if ev.OperationID != nil && *ev.OperationID == fresh.OperationID {
				newStarts++
			}
		case domain.EventOperationSucceeded:
			var x struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if json.Unmarshal(ev.Payload, &x) != nil {
				t.Fatal("invalid original tool result")
			}
			if ev.OperationID != nil && *ev.OperationID == oldOp {
				oldSuccesses++
			}
			if ev.OperationID != nil && *ev.OperationID == fresh.OperationID {
				if x.ToolName != "apply_patch" || !x.Result.OK || x.Result.SHA256 != sha {
					t.Fatal("new patch actual success wrong")
				}
				newSuccesses++
				actualPatchSuccess = ev
			}
			if x.ToolName == "read_file" {
				readSuccess++
			}
		}
	}
	if ops != 3 || models != 4 || oldStarts != 1 || oldSuccesses != 0 || newStarts != 1 || newSuccesses != 1 || oldGrants != 1 || newGrants != 1 || readSuccess != 1 {
		t.Fatal("physical patch repeated or old approval reused", ops, models, oldStarts, oldSuccesses, newStarts, newSuccesses, oldGrants, newGrants, readSuccess)
	}
	programID := programAsk.Workflow.PendingApproval.RunID
	program := decision(programAsk, "program")
	for _, ev := range read(programID) {
		if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventModelRequestStarted {
			t.Fatal("unapproved Program ran")
		}
	}
	b91ColdDecision(t, program)
	gate := current()
	report := gate.Workflow.Verification
	if gate.State != "active" || gate.Workflow.Phase != "waiting_human" || gate.Workflow.ResumeIndex != 3 || report == nil ||
		report.WorkerRunID != workerID || report.ProgramRunID != programID || report.ReviewRunID == "" || report.ReviewRunID == workerID ||
		report.ReviewRunID == programID || report.Evaluation.Verdict != contract.VerdictPassed {
		t.Fatal("missing actual independent verification", gate.Workflow)
	}
	reviewID := report.ReviewRunID
	for i, id := range []domain.RunID{workerID, programID, reviewID} {
		if gate.Workflow.Steps[i].RunID != id || len(gate.Workflow.Steps[i].Attempts) != 1 {
			t.Fatal("duplicate original workflow attempt")
		}
	}
	reviewEvents := read(reviewID)
	reviewRun, e := domain.Replay(reviewEvents)
	_, rawContext, found := strings.Cut(reviewRun.Task, "冻结验证上下文：\n")
	rawContext, _, ended := strings.Cut(rawContext, "\n仅输出一个 JSON 对象")
	var prompt verifierContext
	if e != nil || !found || !ended || json.Unmarshal([]byte(rawContext), &prompt) != nil || len(prompt.HumanReconciledPatches) != 0 {
		t.Fatal("not_applied original operation falsely exposed as applied patch", e)
	}
	matches := 0
	for _, a := range prompt.Artifacts {
		if a.RunID == workerID && a.EventSequence == actualPatchSuccess.Seq && a.EventType == domain.EventOperationSucceeded && a.Path == b91MarkerPath &&
			contract.ValidEvidenceDigest(a.Ref.SHA256) {
			matches++
		}
	}
	if matches != 1 {
		t.Fatal("actual new approved patch original result artifact not in independent review")
	}
	programCommands, reviewModels, reviewReads := 0, 0, 0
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
		if ev.OperationID == nil || *ev.OperationID != program.OperationID || json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "exec_command" || !x.Result.OK || x.Result.Truncated ||
			json.Unmarshal(x.Result.Data, &data) != nil || !reflect.DeepEqual(data.Argv, check.Argv) || data.Stdout != b91MarkerText+"\n" || data.ExitCode != 0 {
			t.Fatal("wrong actual fixed Program")
		}
		programCommands++
	}
	for _, ev := range reviewEvents {
		if ev.Type == domain.EventModelRequestStarted {
			reviewModels++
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
			t.Fatal("review not exact independent new candidate read")
		}
		reviewReads++
	}
	if programCommands != 1 || reviewModels != 2 || reviewReads != 1 {
		t.Fatal("actual Program/Review evidence incomplete")
	}
	early := decision(gate, "complete")
	early.RunID = reviewID
	early.Reject = true
	b91ColdDecision(t, early)
	if !reflect.DeepEqual(current(), gate) {
		t.Fatal("Task accepted before workflow")
	}
	accept := decision(gate, "accept")
	accept.EvidenceDigest, e = workflowVerificationDigest(report)
	if e != nil {
		t.Fatal(e)
	}
	b91ColdDecision(t, accept)
	finished := current()
	if finished.State != "active" || !finished.Workflow.Finished || finished.Workflow.FinishState != "completed" {
		t.Fatal("workflow acceptance conflated with Task")
	}
	complete := decision(finished, "complete")
	complete.RunID = reviewID
	b91ColdDecision(t, complete)
	accepted := current()
	if accepted.State != "completed" || accepted.Revision != finished.Revision+1 || accepted.Completion == nil || accepted.Completion.RunID != reviewID {
		t.Fatal("original Task not explicitly accepted")
	}
	source, _, e := s.ReadAcceptedTaskCriterion(ctx, scope, accepted.ID, accepted.Revision, "criterion")
	if e != nil || source.ReviewRunID != string(reviewID) {
		t.Fatal("accepted original independent evidence missing", e)
	}
	if runs, e := s.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config); e != nil || len(runs) != 3 {
		t.Fatal("new Run/tail unexpectedly appeared", runs, e)
	}
	if info, e := os.Lstat(target); e != nil || !os.SameFile(marker, info) || !info.ModTime().Equal(marker.ModTime()) {
		t.Fatal("new approved patch was repeated/replaced", e)
	}
	if raw, e := os.ReadFile(target); e != nil || string(raw) != b91MarkerText {
		t.Fatal("final marker changed", e)
	}
	if e := VerifyResidentHostDispatch(hostBase, host, expected, proof.digest); e != nil || !reflect.DeepEqual(hostBytes, residentStatusTree(t, host.Name())) {
		t.Fatal("original resident proof changed", e)
	}
	t.Logf("original before-effect not_applied, old Op=%s new Op=%s actual patch=1; original worker logical=4 fixed Program=1 independent Review logical=2 original Task accepted revision=%d", oldOp, fresh.OperationID, accepted.Revision)
}
