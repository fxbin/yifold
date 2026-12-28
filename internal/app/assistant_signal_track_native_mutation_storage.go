package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// 从实际旧版本重演唯一允许的状态转换，而不是信任调用者传入的新历史。
func nativeTrackMutationTransition(before, next personal.Mandate, writes int, began bool, now time.Time) (bool, bool) {
	if next.Validate() != nil || next.Updated.After(now) {
		return false, false
	}
	same := func(m personal.Mandate) bool {
		a, e := checkpointBytes(before.ID+".json", m)
		b, be := checkpointBytes(before.ID+".json", next)
		return e == nil && be == nil && bytes.Equal(a, b)
	}
	copyBefore := func() personal.Mandate { m := before; m.History = slices.Clone(before.History); return m }
	if writes == 0 {
		for _, action := range []string{"pause", "resume", "revoke"} {
			m := copyBefore()
			if m.Change(action, before.Revision, next.Updated) == nil && same(m) {
				return true, false
			}
		}
		if len(before.History) > 0 && before.History[len(before.History)-1].Signal == personal.SignalPending {
			return false, false
		}
		m := copyBefore()
		if m.BeginSignal(next.Updated) == nil && same(m) {
			return true, true
		}
		return false, false
	}
	if writes != 1 || !began || len(next.History) == 0 {
		return false, false
	}
	last := next.History[len(next.History)-1]
	switch last.Signal {
	case personal.SignalSame, personal.SignalChanged, personal.SignalLost, personal.SignalUnavailable:
	default:
		return false, false
	}
	m := copyBefore()
	if m.FinishSignal(last.Signal, last.Digest) == nil && same(m) {
		return true, false
	}
	return false, false
}

// 与旧 CLI 保持同一委托锁。仅在已存在的根和确切 checkpoint 上操作，不补建身份。
// 一次控制只有一个提交，一次检查最多提交 pending 和最终结果；失败后任何额外保存均拒绝。
func withNativeSignalMandateMutation(ctx context.Context, state, id string, revision uint64, run func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error) (personal.Mandate, error) {
	return withNativeSignalMandateMutationGuarded(ctx, state, id, revision, nil, run)
}

// Only the bounded detached watch provides a borrowed-root guard; ordinary
// action/Check uses the unchanged nil path. Guard the actual opened root,
// not an independent same-path handle.
func withNativeSignalMandateMutationGuarded(ctx context.Context, state, id string, revision uint64, guard func(*os.Root, string) error, run func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error) (out personal.Mandate, err error) {
	if !personal.ValidMandateID(id) || revision == 0 || run == nil {
		return out, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	_, seed, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil {
		return out, err
	}
	path, err := assistantRoot(state)
	if err != nil {
		return out, err
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return out, err
	}
	root, rootInfo, err := openAssistantProbeRoot(path)
	if err != nil {
		return out, err
	}
	finish := func(e error) {
		if e != nil {
			out = personal.Mandate{}
			err = errors.Join(err, e)
		}
	}
	defer func() { finish(root.Close()) }()
	name := id + ".json"
	lockName := name + ".lock"
	currentRoot := func() bool {
		return nativePersonalRootCurrent(root, path, canonical, rootInfo) && (guard == nil || guard(root, canonical) == nil)
	}
	if guard != nil && !currentRoot() {
		return out, ErrStateCorrupt
	}
	observed, err := root.Lstat(name)
	if err != nil || guard != nil && !nativeSignalBackgroundPrivateData(observed) {
		return out, ErrStateCorrupt
	}
	initial, err := nativeTrackCheckpoint(root, id, observed)
	if err != nil || initial.AgentDigest != seed.Agent || initial.Spec.Signal == nil || initial.Revision != revision || !currentRoot() {
		return out, ErrTaskConflict
	}
	observedLock, err := root.Lstat(lockName)
	if err != nil || !nativeTrackLockInfo(observedLock) || guard != nil && !nativeSignalBackgroundPrivateData(observedLock) {
		return out, ErrStateCorrupt
	}
	lease, err := lock.AcquireExistingPinned(filepath.Join(path, lockName), observedLock)
	if err != nil {
		return out, err
	}
	defer func() { finish(lease.Release()) }()

	anchoredInfo := observed
	anchored, err := checkpointBytes(name, initial)
	if err != nil {
		return out, err
	}
	healthy := true
	writes := 0
	began := false
	verify := func() error {
		if !healthy {
			return ErrStateCorrupt
		}
		sameLock, le := root.Lstat(lockName)
		current, ce := root.Lstat(name)
		if le != nil || ce != nil || !nativeTrackLockInfo(sameLock) || !os.SameFile(observedLock, sameLock) || !os.SameFile(anchoredInfo, current) || guard != nil && (!nativeSignalBackgroundPrivateData(sameLock) || !nativeSignalBackgroundPrivateData(current)) || !currentRoot() {
			healthy = false
			return ErrStateCorrupt
		}
		m, e := nativeTrackCheckpoint(root, id, current)
		if e != nil {
			healthy = false
			return e
		}
		raw, e := checkpointBytes(name, m)
		if e != nil || !bytes.Equal(anchored, raw) || !currentRoot() {
			healthy = false
			return ErrStateCorrupt
		}
		return nil
	}
	if err = verify(); err != nil {
		return out, err
	}
	save := func(next personal.Mandate) (e error) {
		// A callback cannot ignore a failed write and attempt another one.
		defer func() {
			if e != nil {
				healthy = false
			}
		}()
		if e = verify(); e != nil {
			return e
		}
		before, e := nativeTrackCheckpoint(root, id, anchoredInfo)
		if e != nil {
			return e
		}
		now := time.Now().UTC()
		ok, starts := nativeTrackMutationTransition(before, next, writes, began, now)
		if !ok {
			return ErrTaskConflict
		}
		// A terminal receipt for an already reserved check should still be
		// committed when cancellation caused the read failure. New effects may not.
		if writes == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		raw, e := checkpointBytes(name, next)
		if e != nil {
			return e
		}
		if e = verify(); e != nil {
			return e
		}
		if e = writeAssistantData(root, name, raw); e != nil {
			return e
		}
		if e = syncAssistantProbeDir(root); e != nil {
			return e
		}
		coldInfo, e := root.Lstat(name)
		if e != nil || os.SameFile(coldInfo, anchoredInfo) || guard != nil && !nativeSignalBackgroundPrivateData(coldInfo) || !currentRoot() {
			return ErrStateCorrupt
		}
		cold, e := nativeTrackCheckpoint(root, id, coldInfo)
		if e != nil {
			return e
		}
		coldRaw, e := checkpointBytes(name, cold)
		if e != nil || !bytes.Equal(coldRaw, raw) {
			return ErrStateCorrupt
		}
		anchored, anchoredInfo = coldRaw, coldInfo
		began = starts
		writes++
		return verify()
	}
	// initial is independent of the canonical baseline; in-place callback edits
	// to History or Signal cannot change the transaction anchor.
	if err = run(initial, save, verify); err != nil {
		return out, err
	}
	if writes == 0 || began {
		return out, ErrTaskConflict
	}
	if err = verify(); err != nil {
		return out, err
	}
	final, err := nativeTrackCheckpoint(root, id, anchoredInfo)
	if err != nil {
		return out, err
	}
	if guard != nil && !currentRoot() {
		return out, ErrStateCorrupt
	}
	return final, nil
}

func nativeTrackLockInfo(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm() == 0600)
}
