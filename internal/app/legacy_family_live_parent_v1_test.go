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
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestLegacyNativeLiveParentB316NoPublicHotBorrow(t *testing.T) {
	workspace, state, cfg, parent, child := prepareLatestDelegation(t)
	_, hash, e := workspaceFor(workspace, cfg)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := acquireWorkspaceLock(state, hash)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	j, e := openJournal(state, hash)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	events, e := j.Load(t.Context(), parent)
	if e != nil {
		t.Fatal(e)
	}
	// Actual additional persisted parent event with the owning writer connection
	// retained: the WAL now contains uncheckpointed bytes, not the stable RO pair.
	_, e = RecordSubagentDelegated(t.Context(), j, parent, hash, DelegateOptions{ParentRunID: parent, ChildRunID: domain.NewRunID(), Task: "other synthetic child"}, events[len(events)-1].OccurredAt.Add(time.Nanosecond))
	if e != nil {
		t.Fatal(e)
	}
	wal, e := os.Lstat(filepath.Join(filepath.Dir(workspaceLockPath(state, hash)), "runs.db-wal"))
	if e != nil || wal.Size() == 0 {
		t.Fatal("positive nonempty WAL requirement", e)
	}
	t.Logf("actual unrelated held owner WAL bytes=%d", wal.Size())
	before := b384Files(t, state)
	calls := 0
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected assembly") }}
	_, e = svc.Run(t.Context(), RunOptions{Workspace: workspace, StateDir: state, Config: cfg, Task: "patch", ParentRunID: parent, PreassignedRunID: child, ParentTools: []string{"read_file"}})
	if e == nil || calls != 0 || !reflect.DeepEqual(before, b384Files(t, state)) {
		t.Fatal("public hot parent bypass", e, calls)
	}
}

func TestLegacyNativeLiveParentB316ExactOneUse(t *testing.T) {
	workspace, state, cfg := t.TempDir(), t.TempDir(), delegateTestConfig()
	parent, child := domain.NewRunID(), domain.NewRunID()
	svc := Service{legacyFamilyRoot: true, NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	boot, e := svc.assembleBoot(workspace, state, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer boot.Close()
	created, started := b384SeedLiveFamilyRoot(t, boot, parent)
	if _, e = RecordSubagentDelegated(t.Context(), boot.Journal, parent, boot.WorkspaceHash, DelegateOptions{ParentRunID: parent, ChildRunID: child, Task: "patch"}, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	origin, e := newLegacyFamilyOriginV1(t.Context(), boot, state, created, started)
	if e != nil {
		t.Fatal(e)
	}
	events, e := boot.Journal.Load(t.Context(), parent)
	if e != nil {
		t.Fatal(e)
	}
	var delegated domain.Event
	for _, event := range events {
		if event.Type == domain.EventSubagentDelegated {
			delegated = event
		}
	}
	o := RunOptions{Workspace: workspace, StateDir: state, Config: cfg, Task: "patch", ParentRunID: parent, PreassignedRunID: child}
	w := origin.witness(parent, child, delegated, o.Task, cfg)
	if e = w.validate(t.Context(), o, true); e != nil {
		t.Fatal(e)
	}
	if e = w.validate(t.Context(), o, false); e != nil {
		t.Fatal(e)
	}
	if e = w.validate(t.Context(), o, true); e == nil {
		t.Fatal("reissued witness")
	}
	wrong := o
	wrong.Task = "different"
	if e = w.validate(t.Context(), wrong, false); e == nil {
		t.Fatal("wrong delegated task")
	}
	if e = boot.Close(); e != nil {
		t.Fatal(e)
	}
	if e = w.validate(t.Context(), o, false); e == nil {
		t.Fatal("released original owner")
	}
}

func TestLegacyNativeLiveParentB316ReplacedBeforeMint(t *testing.T) {
	workspace, state, cfg := t.TempDir(), t.TempDir(), delegateTestConfig()
	svc := Service{legacyFamilyRoot: true, NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	boot, e := svc.assembleBoot(workspace, state, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer boot.Close()
	created, started := b384SeedLiveFamilyRoot(t, boot, domain.NewRunID())
	path := filepath.Join(filepath.Dir(workspaceLockPath(state, boot.WorkspaceHash)), "runs.db")
	original, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	oldPin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".held-original"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, original, oldPin.Mode().Perm()); e != nil {
		t.Fatal(e)
	}
	current, e := os.Lstat(path)
	if e != nil || os.SameFile(oldPin, current) {
		t.Fatal("actual distinct physical DB required", e)
	}
	if _, e = newLegacyFamilyOriginV1(t.Context(), boot, state, created, started); e == nil {
		t.Fatal("post-open same-byte original DB namespace replacement accepted before mint")
	}
}

func TestLegacyNativeLiveParentB326BorrowCloseAndDrift(t *testing.T) {
	workspace, state, cfg := t.TempDir(), t.TempDir(), delegateTestConfig()
	parent, child := domain.NewRunID(), domain.NewRunID()
	parentSvc := Service{legacyFamilyRoot: true, NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	parentBoot, e := parentSvc.assembleBoot(workspace, state, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer parentBoot.Close()
	created, started := b384SeedLiveFamilyRoot(t, parentBoot, parent)
	if _, e = RecordSubagentDelegated(t.Context(), parentBoot.Journal, parent, parentBoot.WorkspaceHash, DelegateOptions{ParentRunID: parent, ChildRunID: child, Task: "patch"}, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	origin, e := newLegacyFamilyOriginV1(t.Context(), parentBoot, state, created, started)
	if e != nil {
		t.Fatal(e)
	}
	events, e := parentBoot.Journal.Load(t.Context(), parent)
	if e != nil {
		t.Fatal(e)
	}
	var delegated domain.Event
	for _, event := range events {
		if event.Type == domain.EventSubagentDelegated {
			delegated = event
		}
	}
	options := RunOptions{Workspace: workspace, StateDir: state, Config: cfg, Task: "patch", ParentRunID: parent, PreassignedRunID: child}
	witness := origin.witness(parent, child, delegated, options.Task, cfg)
	if e = witness.validate(t.Context(), options, true); e != nil {
		t.Fatal(e)
	}
	childSvc := Service{legacyFamilyChild: witness, legacyChildRole: true, NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	borrowed, e := childSvc.assembleBoot(workspace, state, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	if borrowed.Journal != parentBoot.Journal || borrowed.workspaceLock != nil || borrowed.legacyFamilyPinnedJournal != nil {
		t.Fatal("child did not borrow sole owned Journal")
	}
	if e = borrowed.Close(); e != nil {
		t.Fatal(e)
	}
	if e = origin.current(); e != nil {
		t.Fatal("borrow closed original owner", e)
	}
	if _, e = parentBoot.Journal.Load(t.Context(), parent); e != nil {
		t.Fatal("borrow closed original Journal", e)
	}
	path := origin.journalPath
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".held-original"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, raw, pin.Mode().Perm()); e != nil {
		t.Fatal(e)
	}
	calls := 0
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		calls++
		return nil, errors.New("unexpected child provider")
	}}
	options.legacyFamilyWitness = origin.witness(parent, child, delegated, options.Task, cfg)
	if _, e = svc.Run(t.Context(), options); e == nil || calls != 0 {
		t.Fatal("replacement drift reached child", e, calls)
	}
}

type familyToolManifestProbeB326 struct {
	calls            int
	childOnly        bool
	childSawDelegate bool
}

func (p *familyToolManifestProbeB326) Stream(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	hasDelegate := false
	for _, tool := range request.Tools {
		if tool.Name == "delegate_task" {
			hasDelegate = true
		}
	}
	if p.childOnly || p.calls == 2 {
		p.childSawDelegate = hasDelegate
		return (finalProvider{}).Stream(ctx, request, emit)
	}
	if p.calls == 1 {
		if !hasDelegate {
			return errors.New("root delegate missing")
		}
		if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "synthetic-delegate", Name: "delegate_task", Arguments: json.RawMessage(`{"task":"child work"}`)}}); e != nil {
			return e
		}
		return emitTestCompletion(emit)
	}
	return (finalProvider{}).Stream(ctx, request, emit)
}
func TestLegacyNativeLiveParentB326NestedToolAbsent(t *testing.T) {
	t.Run("live", func(t *testing.T) {
		p := &familyToolManifestProbeB326{}
		svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return p, nil }}
		_, e := svc.Run(t.Context(), RunOptions{Task: "parent task", Workspace: t.TempDir(), StateDir: t.TempDir(), Config: delegateTestConfig()})
		if e != nil || p.calls < 3 || p.childSawDelegate {
			t.Fatal("live nested delegate became visible", e, p.calls, p.childSawDelegate)
		}
	})
	t.Run("checkpointed", func(t *testing.T) {
		workspace, state, cfg, parent, child := prepareLatestDelegation(t)
		p := &familyToolManifestProbeB326{childOnly: true}
		svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return p, nil }}
		_, e := svc.Run(t.Context(), RunOptions{Workspace: workspace, StateDir: state, Config: cfg, Task: "patch", ParentRunID: parent, PreassignedRunID: child})
		if e != nil || p.calls != 1 || p.childSawDelegate {
			t.Fatal("cold nested delegate became visible", e, p.calls, p.childSawDelegate)
		}
	})
}

func b384SeedLiveFamilyRoot(t *testing.T, boot *Boot, id domain.RunID) (domain.Event, domain.Event) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Millisecond)
	first, e := boot.Journal.Append(t.Context(), 0, domain.EventDraft{RunID: id, WorkspaceHash: boot.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: at, Payload: b384JSON(t, domain.RunCreatedPayload{Task: "live root", Workspace: boot.Workspace.Root, ConfigFingerprint: boot.Config.Fingerprint()})})
	if e != nil {
		t.Fatal(e)
	}
	second, e := boot.Journal.Append(t.Context(), 1, domain.EventDraft{RunID: id, WorkspaceHash: boot.WorkspaceHash, Type: domain.EventRunStarted, OccurredAt: at.Add(time.Nanosecond)})
	if e != nil {
		t.Fatal(e)
	}
	return first, second
}
func TestLegacyNativeLiveParentB384ExactCurrentRoot(t *testing.T) {
	ws, state, cfg := t.TempDir(), t.TempDir(), delegateTestConfig()
	calls := 0
	service := Service{legacyFamilyRoot: true, NewProvider: func(config.Config) (ports.Provider, error) { calls++; return finalProvider{}, nil }}
	boot, e := service.assembleBoot(ws, state, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer boot.Close()
	a, b := domain.NewRunID(), domain.NewRunID()
	first, second := b384SeedLiveFamilyRoot(t, boot, a)
	b384SeedLiveFamilyRoot(t, boot, b)
	otherBefore, e := boot.Journal.Load(t.Context(), b)
	if e != nil {
		t.Fatal(e)
	}
	ownBefore, e := boot.Journal.Load(t.Context(), a)
	if e != nil {
		t.Fatal(e)
	}
	countBefore := calls
	// Same actual physical original Journal, both running roots: callback captured for A
	// must never delegate on B, regardless of public IDs or task data.
	callback := service.delegatorFor(t.Context(), boot, RunOptions{Workspace: ws, StateDir: state, Config: cfg}, nil, first, second)
	result := callback(t.Context(), b, json.RawMessage(`{"task":"must not dispatch"}`))
	ownAfter, e := boot.Journal.Load(t.Context(), a)
	if e != nil {
		t.Fatal(e)
	}
	otherAfter, e := boot.Journal.Load(t.Context(), b)
	if e != nil {
		t.Fatal(e)
	}
	if result.OK || calls != countBefore || !reflect.DeepEqual(ownBefore, ownAfter) || !reflect.DeepEqual(otherBefore, otherAfter) {
		t.Fatal("captured original root escaped", result.Code, calls, countBefore)
	}
	origin, e := newLegacyFamilyOriginV1(t.Context(), boot, state, first, second)
	if e != nil {
		t.Fatal(e)
	}
	if e = origin.requireOrdinaryParent(t.Context(), a); e != nil {
		t.Fatal("exact own running root unavailable", e)
	}
	if e = origin.requireOrdinaryParent(t.Context(), b); e == nil {
		t.Fatal("foreign running root admitted")
	}
	if w := origin.witness(b, domain.NewRunID(), domain.Event{RunID: b, Type: domain.EventSubagentDelegated, Seq: 3}, "wrong", cfg); w != nil {
		t.Fatal("foreign witness minted")
	}

	// Even the exact original callback can no longer dispatch after its own
	// durable terminal state. Retain the same physical owner and both histories.
	if _, e = boot.Journal.Append(t.Context(), 2, domain.EventDraft{RunID: a, WorkspaceHash: boot.WorkspaceHash, Type: domain.EventRunFailed, Payload: json.RawMessage(`{"error":"synthetic terminal"}`)}); e != nil {
		t.Fatal(e)
	}
	terminalBefore, e := boot.Journal.Load(t.Context(), a)
	if e != nil {
		t.Fatal(e)
	}
	finished := callback(t.Context(), a, json.RawMessage(`{"task":"late forbidden"}`))
	terminalAfter, e := boot.Journal.Load(t.Context(), a)
	if e != nil || finished.OK || calls != countBefore || !reflect.DeepEqual(terminalBefore, terminalAfter) {
		t.Fatal("terminal original callback escaped", e, finished.Code, calls)
	}
}
