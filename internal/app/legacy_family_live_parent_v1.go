package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type legacyFamilyOriginV1 struct {
	boot                                           *Boot
	journal                                        *journalsqlite.Journal
	workspace, stateRoot, hash                     string
	workspacePin, statePin                         os.FileInfo
	lock                                           *lock.Lock
	lockPath, journalPath                          string
	lockPin, journalPin                            os.FileInfo
	root                                           domain.RunID
	createdID, createdHash, startedID, startedHash string
}
type legacyFamilyWitnessV1 struct {
	self                          *legacyFamilyWitnessV1
	origin                        *legacyFamilyOriginV1
	parent, child                 domain.RunID
	delegation                    domain.Event
	taskDigest, configFingerprint string
	used                          atomic.Bool
}

func newLegacyFamilyOriginV1(ctx context.Context, boot *Boot, stateDir string, created, started domain.Event) (*legacyFamilyOriginV1, error) {
	if boot == nil || boot.workspaceLock == nil || boot.Journal == nil || boot.legacyFamilyPinnedJournal == nil || boot.legacyFamilyPinnedJournal.JournalV1() != boot.Journal {
		return nil, ErrWorkflowRunControlled
	}
	if created.RunID == "" || created.Type != domain.EventRunCreated || created.Seq != 1 || created.WorkspaceHash != boot.WorkspaceHash || created.EventID == "" || created.EventHash == "" || started.RunID != created.RunID || started.Type != domain.EventRunStarted || started.Seq != 2 || started.WorkspaceHash != created.WorkspaceHash || started.PrevHash != created.EventHash || started.EventID == "" || started.EventHash == "" {
		return nil, ErrWorkflowRunControlled
	}
	stateDir, e := canonicalLegacyStateRootV1(stateDir)
	if e != nil {
		return nil, e
	}
	path, e := filepath.Abs(workspaceLockPath(stateDir, boot.WorkspaceHash))
	if e != nil {
		return nil, e
	}
	jp := filepath.Join(filepath.Dir(path), "runs.db")
	if jp != boot.legacyFamilyPinnedJournal.PathV1() {
		return nil, ErrWorkflowRunControlled
	}
	if e = boot.legacyFamilyPinnedJournal.RequireCurrentV1(); e != nil {
		return nil, e
	}
	lp, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	j, e := os.Lstat(jp)
	if e != nil {
		return nil, e
	}
	wp, e := os.Lstat(boot.Workspace.Root)
	if e != nil || !wp.IsDir() {
		return nil, errors.Join(ErrStateCorrupt, e)
	}
	sp, e := os.Lstat(stateDir)
	if e != nil || !sp.IsDir() {
		return nil, errors.Join(ErrStateCorrupt, e)
	}
	o := &legacyFamilyOriginV1{boot: boot, journal: boot.Journal, workspace: boot.Workspace.Root, stateRoot: stateDir, hash: boot.WorkspaceHash, workspacePin: wp, statePin: sp, lock: boot.workspaceLock, lockPath: path, journalPath: jp, lockPin: lp, journalPin: j, root: created.RunID, createdID: created.EventID, createdHash: created.EventHash, startedID: started.EventID, startedHash: started.EventHash}
	if e = o.requireOrdinaryParent(ctx, o.root); e != nil {
		return nil, e
	}
	return o, nil
}
func (o *legacyFamilyOriginV1) current() error {
	if o == nil || o.boot == nil || o.boot.closed || o.boot.workspaceLock != o.lock || o.boot.Journal == nil || o.boot.Journal != o.journal || o.boot.Loop.Journal != o.journal || o.boot.Workspace.Root != o.workspace || o.boot.WorkspaceHash != o.hash {
		return ErrWorkflowRunControlled
	}
	if o.boot.legacyFamilyPinnedJournal == nil || o.boot.legacyFamilyPinnedJournal.JournalV1() != o.journal {
		return ErrWorkflowRunControlled
	}
	if e := o.boot.legacyFamilyPinnedJournal.RequireCurrentV1(); e != nil {
		return e
	}
	if e := o.lock.RequireExistingPinned(o.lockPath, o.lockPin); e != nil {
		return e
	}
	for _, root := range []struct {
		path string
		pin  os.FileInfo
	}{{o.workspace, o.workspacePin}, {o.stateRoot, o.statePin}} {
		now, e := os.Lstat(root.path)
		if e != nil || !now.IsDir() || now.Mode() != root.pin.Mode() || !os.SameFile(now, root.pin) {
			return errors.Join(ErrStateCorrupt, e)
		}
	}
	pin, e := os.Lstat(o.journalPath)
	if e != nil || !pin.Mode().IsRegular() || pin.Mode() != o.journalPin.Mode() || !os.SameFile(pin, o.journalPin) {
		return errors.Join(ErrStateCorrupt, e)
	}
	return nil
}
func (o *legacyFamilyOriginV1) witness(parent, child domain.RunID, event domain.Event, task string, cfg config.Config) *legacyFamilyWitnessV1 {
	if o == nil || parent != o.root || child == "" || child == parent || event.RunID != o.root || event.WorkspaceHash != o.hash || event.EventID == "" || event.EventHash == "" || event.Seq <= 2 || event.Type != domain.EventSubagentDelegated {
		return nil
	}
	var delegated DelegatedPayload
	if json.Unmarshal(event.Payload, &delegated) != nil || delegated.ChildRunID != string(child) || delegated.TaskDigest != TaskDigest(task) {
		return nil
	}
	w := &legacyFamilyWitnessV1{origin: o, parent: parent, child: child, delegation: event, taskDigest: TaskDigest(task), configFingerprint: cfg.Fingerprint()}
	w.self = w
	return w
}
func (w *legacyFamilyWitnessV1) validate(ctx context.Context, options RunOptions, begin bool) error {
	if w == nil || w.self != w || w.origin == nil || w.parent != w.origin.root || options.ParentRunID != w.parent || options.PreassignedRunID != w.child || options.PrevRunID != "" || options.ForkSource != nil || TaskDigest(options.Task) != w.taskDigest || options.Config.Fingerprint() != w.configFingerprint {
		return ErrWorkflowRunControlled
	}
	if begin && !w.used.CompareAndSwap(false, true) {
		return ErrWorkflowRunControlled
	}
	if !w.used.Load() {
		return ErrWorkflowRunControlled
	}
	o := w.origin
	if e := o.current(); e != nil {
		return e
	}
	ws, hash, e := workspaceFor(options.Workspace, options.Config)
	if e != nil {
		return e
	}
	stateDir, e := canonicalLegacyStateRootV1(options.StateDir)
	if e != nil {
		return e
	}
	path, e := filepath.Abs(workspaceLockPath(stateDir, hash))
	if e != nil || path != o.lockPath || hash != o.boot.WorkspaceHash || ws.Root != o.boot.Workspace.Root {
		return errors.Join(ErrWorkflowRunControlled, e)
	}
	events, e := o.journal.Load(ctx, w.parent)
	if e != nil {
		return e
	}
	if !o.exactRootBirth(events) || nativeSelectedRunEventsV1(events) {
		return ErrWorkflowRunControlled
	}
	p, e := domain.Replay(events)
	if e != nil || p.ID != w.parent || p.WorkspaceHash != hash || p.ParentRunID != "" || p.State != domain.RunRunning {
		return errors.Join(ErrWorkflowRunControlled, e)
	}
	if e = rejectTaskParallelControlEventsV2(options.StateDir, hash, events); e != nil {
		return e
	}
	exact := false
	for _, event := range events {
		if event.Type == domain.EventSubagentDelegated && event.EventID == w.delegation.EventID && event.EventHash == w.delegation.EventHash && event.Seq == w.delegation.Seq {
			exact = true
			break
		}
	}
	if !exact {
		return ErrWorkflowRunControlled
	}
	if e = validateSubagentRunParent(ctx, o.journal, hash, w.child, options); e != nil {
		return e
	}
	child, e := o.journal.Load(ctx, w.child)
	if e != nil || len(child) != 0 {
		return errors.Join(ErrWorkflowRunControlled, e)
	}
	return o.current()
}

// Resolve the configured existing state root (e.g. macOS /var alias), not the individual Journal or lock leaf.
func canonicalLegacyStateRootV1(stateDir string) (string, error) {
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	abs, e := filepath.Abs(stateDir)
	if e != nil {
		return "", e
	}
	real, e := filepath.EvalSymlinks(abs)
	if errors.Is(e, os.ErrNotExist) {
		return abs, nil
	}
	return real, e
}

// requireOrdinaryParent checks the actual pinned live parent before a new
// delegated fact is appended. It is never a cold permission or public ID token.
func (o *legacyFamilyOriginV1) exactRootBirth(events []domain.Event) bool {
	return o != nil && len(events) >= 2 && events[0].RunID == o.root && events[0].WorkspaceHash == o.hash && events[0].Seq == 1 && events[0].Type == domain.EventRunCreated && events[0].EventID == o.createdID && events[0].EventHash == o.createdHash && events[1].RunID == o.root && events[1].WorkspaceHash == o.hash && events[1].Seq == 2 && events[1].Type == domain.EventRunStarted && events[1].EventID == o.startedID && events[1].EventHash == o.startedHash && events[1].PrevHash == o.createdHash
}

func (o *legacyFamilyOriginV1) requireOrdinaryParent(ctx context.Context, id domain.RunID) error {
	if o == nil || id != o.root {
		return ErrWorkflowRunControlled
	}
	if e := o.current(); e != nil {
		return e
	}
	events, e := o.journal.Load(ctx, id)
	if e != nil {
		return e
	}
	if !o.exactRootBirth(events) || nativeSelectedRunEventsV1(events) {
		return ErrWorkflowRunControlled
	}
	p, e := domain.Replay(events)
	if e != nil || p.ID != id || p.WorkspaceHash != o.hash || p.ParentRunID != "" || p.State != domain.RunRunning {
		return errors.Join(ErrWorkflowRunControlled, e)
	}
	if e = rejectTaskParallelControlEventsV2(o.stateRoot, o.hash, events); e != nil {
		return e
	}
	return o.current()
}
