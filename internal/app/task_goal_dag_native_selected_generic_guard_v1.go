package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Negative-only raw recognition of either original selected birth coordinate.
func nativeSelectedRunEventsV1(events []domain.Event) bool {
	return domain.HasRawGoalDAGNativeSelectedScopeMarkerV1(events)
}

// Exact bounded original first-two/first-row cold inspection; no generic RO SQLite open, lock,
// sidecars or arbitrary history/body reads. A new explicit preassigned ID
// may continue only on VERIFIED absence, never on read/physical errors.
// Old genuinely checkpointed ordinary rows retain existing generic paths.
func checkColdNativeSelectedRunV1(ctx context.Context, stateDir, hash string, id domain.RunID, required bool) error {
	if id == "" {
		return nil
	}
	if ctx == nil || ctx.Err() != nil {
		return errors.New("original Run marker observation unavailable")
	}
	stateDir, e := canonicalLegacyStateRootV1(stateDir)
	if e != nil {
		return errors.Join(ErrStateCorrupt, e)
	}
	path, e := filepath.Abs(filepath.Join(filepath.Dir(workflowDBPath(stateDir, hash)), "runs.db"))
	if e != nil {
		return errors.Join(ErrStateCorrupt, e)
	}
	pin, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, se := os.Lstat(path + suffix); !errors.Is(se, os.ErrNotExist) {
				return errors.Join(ErrStateCorrupt, se)
			}
		}
		if required {
			return fmt.Errorf("%w: original Run unavailable", ErrSessionContinuation)
		}
		// A genuinely new state directory or absent native Journal, with no
		// orphan sidecar, is not an existing original Run.
		return nil
	}
	if e != nil || !pin.Mode().IsRegular() {
		return errors.Join(ErrStateCorrupt, e)
	}
	// Exact raw selected detection precedes replay. Unknown is never ordinary.
	found, marked, e := journalsqlite.ObserveCheckpointedGoalDAGNativeSelectedRunMarkerV1(ctx, path, pin, hash, id)
	if marked {
		return ErrWorkflowRunControlled
	}
	if e != nil {
		return fmt.Errorf("%w: original Run marker unconfirmed: %v", ErrStateCorrupt, e)
	}
	if !required && found {
		return ErrWorkflowRunControlled
	}
	if required && !found {
		return fmt.Errorf("%w: original Run unavailable", ErrSessionContinuation)
	}
	return nil
}
func checkColdNativeSelectedRunOptionsV1(ctx context.Context, workspace, stateDir string, cfg config.Config, required bool, ids ...domain.RunID) error {
	any := false
	for _, id := range ids {
		if id != "" {
			any = true
			break
		}
	}
	if !any {
		return nil
	}
	_, hash, e := workspaceFor(workspace, cfg)
	if e != nil {
		return e
	}
	for _, id := range ids {
		if e = checkColdNativeSelectedRunV1(ctx, stateDir, hash, id, required); e != nil {
			return e
		}
	}
	return nil
}

// resumeUnknownOriginalLockErrorV1 preserves the old contention sentinel only
// if the exact existing workspace lease really is held. A successful probe
// releases its own lease and never converts unknown Journal evidence to
// permission; no new lock/parent is created and known selected markers never probe.
func resumeUnknownOriginalLockErrorV1(ctx context.Context, options ResumeOptions, original error) error {
	if ctx == nil || ctx.Err() != nil || !errors.Is(original, ErrStateCorrupt) || errors.Is(original, ErrWorkflowRunControlled) {
		return original
	}
	_, hash, e := workspaceFor(options.Workspace, options.Config)
	if e != nil {
		return original
	}
	root, e := canonicalLegacyStateRootV1(options.StateDir)
	if e != nil {
		return original
	}
	path := workspaceLockPath(root, hash)
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return original
	}
	pin, e := os.Lstat(path)
	if e != nil || !pin.Mode().IsRegular() {
		return original
	}
	lease, e := lock.AcquireExistingPinned(path, pin)
	if e == nil {
		if lease != nil {
			return errors.Join(original, lease.Release())
		}
		return original
	}
	if !errors.Is(e, lock.ErrHeld) {
		return original
	}
	after, e := os.Lstat(path)
	if e != nil || after.Mode() != pin.Mode() || !os.SameFile(pin, after) {
		return original
	}
	return errors.Join(original, lock.ErrHeld)
}
