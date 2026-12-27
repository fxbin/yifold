package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// 只有本次变化发生后、经用户保存且仍有效的指定信号才可以成为确认依据。
func nativeSignalBaselineCandidate(m personal.Mandate, f personalFile, signalID string, now time.Time) (PersonalRecord, error) {
	if signalID == "" || !nativeSignalChangeCurrent(m, f, now) || signalID == m.Spec.Signal.RecordID {
		return PersonalRecord{}, ErrTaskConflict
	}
	r, ok := nativeFindMemory(f, signalID)
	if !ok || !nativeMemoryDisplayable(r) || nativeMemoryState(r, now) != "active" || r.Created.Before(m.History[len(m.History)-1].At) || !nativeSignalChangeEntry(m, f, r.Entry, now) {
		return PersonalRecord{}, ErrTaskConflict
	}
	return r, nil
}

// 预览不加锁；确认按原 mandate -> memory 的锁序取得两个已存在的 inode。
// 只允许重演一次 AcknowledgeSignal，不改变原授权来源、其他资料、检查额度和期限。
func withNativeSignalBaselineSnapshot(ctx context.Context, state, id string, revision uint64, run func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(signalID string) (personal.Mandate, error)) error) (err error) {
	if !personal.ValidMandateID(id) || revision == 0 || run == nil {
		return ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	_, seed, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil {
		return err
	}
	path, err := assistantRoot(state)
	if err != nil {
		return err
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return err
	}
	root, rootInfo, err := openAssistantProbeRoot(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, rootInfo) }
	name := id + ".json"
	mInfo, err := root.Lstat(name)
	if err != nil {
		return err
	}
	original, err := nativeTrackCheckpoint(root, id, mInfo)
	if err != nil {
		return err
	}
	mBytes, err := checkpointBytes(name, original)
	if err != nil {
		return err
	}
	memory, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil {
		return err
	}
	if memory.absent || original.Revision != revision || !nativeSignalChangeCurrent(original, memory.file, time.Now()) || !current() {
		return ErrTaskConflict
	}
	files := []string{name + ".lock", seed.name() + ".lock"}
	observedLocks := make([]os.FileInfo, len(files))
	for i, file := range files {
		info, e := root.Lstat(file)
		if e != nil || !nativeTrackLockInfo(info) {
			return ErrStateCorrupt
		}
		observedLocks[i] = info
	}
	healthy := true
	selected := ""
	committed := false
	verify := func() error {
		fail := func(e error) error { healthy = false; return e }
		if !healthy {
			return ErrStateCorrupt
		}
		if e := ctx.Err(); e != nil {
			return fail(e)
		}
		if !current() {
			return fail(ErrStateCorrupt)
		}
		for i, file := range files {
			info, e := root.Lstat(file)
			if e != nil || !nativeTrackLockInfo(info) || !os.SameFile(info, observedLocks[i]) {
				return fail(ErrStateCorrupt)
			}
		}
		info, e := root.Lstat(name)
		if e != nil || !os.SameFile(info, mInfo) {
			return fail(ErrStateCorrupt)
		}
		m, e := nativeTrackCheckpoint(root, id, info)
		if e != nil {
			return fail(e)
		}
		raw, e := checkpointBytes(name, m)
		if e != nil || !bytes.Equal(raw, mBytes) {
			return fail(ErrStateCorrupt)
		}
		nowMemory, e := readNativePersonalPinned(root, canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(memory, nowMemory) || !current() {
			return fail(ErrStateCorrupt)
		}
		now := time.Now()
		if !committed && !nativeSignalChangeCurrent(m, nowMemory.file, now) {
			return fail(ErrTaskConflict)
		}
		if selected != "" {
			if _, e = nativeSignalBaselineCandidate(original, nowMemory.file, selected, now); e != nil {
				return fail(e)
			}
		}
		return nil
	}
	if err = verify(); err != nil {
		return err
	}
	attempted := false
	commit := func(signalID string) (out personal.Mandate, e error) {
		fail := func(err error) (personal.Mandate, error) { healthy = false; return personal.Mandate{}, err }
		finish := func(err error) {
			if err != nil {
				healthy = false
				out = personal.Mandate{}
				e = errors.Join(e, err)
			}
		}
		if attempted {
			return fail(ErrTaskConflict)
		}
		attempted = true
		if e = verify(); e != nil {
			return fail(e)
		}
		if _, e = nativeSignalBaselineCandidate(original, memory.file, signalID, time.Now()); e != nil {
			return fail(e)
		}
		for i, file := range files {
			lease, le := lock.AcquireExistingPinned(filepath.Join(path, file), observedLocks[i])
			if le != nil {
				return fail(le)
			}
			defer func() { finish(lease.Release()) }()
			if e = verify(); e != nil {
				return fail(e)
			}
		}
		selected = signalID
		if e = verify(); e != nil {
			return fail(e)
		}
		proposed, e := nativeTrackCheckpoint(root, id, mInfo)
		if e != nil {
			return fail(e)
		}
		now := time.Now().UTC()
		if _, e = nativeSignalBaselineCandidate(original, memory.file, selected, now); e != nil {
			return fail(e)
		}
		change := original.History[len(original.History)-1].Digest
		if e = proposed.AcknowledgeSignal(revision, change, now); e != nil {
			return fail(e)
		}
		raw, e := checkpointBytes(name, proposed)
		if e != nil {
			return fail(e)
		}
		if e = verify(); e != nil {
			return fail(e)
		}
		if e = writeAssistantData(root, name, raw); e != nil {
			return fail(e)
		}
		if e = syncAssistantProbeDir(root); e != nil {
			return fail(e)
		}
		coldInfo, e := root.Lstat(name)
		if e != nil || os.SameFile(coldInfo, mInfo) || !current() {
			return fail(ErrStateCorrupt)
		}
		cold, e := nativeTrackCheckpoint(root, id, coldInfo)
		if e != nil {
			return fail(e)
		}
		coldBytes, e := checkpointBytes(name, cold)
		if e != nil || !bytes.Equal(raw, coldBytes) {
			return fail(ErrStateCorrupt)
		}
		mInfo, mBytes = coldInfo, coldBytes
		committed = true
		if e = verify(); e != nil {
			return fail(e)
		}
		return cold, nil
	}
	// Callback receives separately decoded values; the frozen preimage remains
	// private and cannot be changed through History or Record pointer aliases.
	initialM, err := nativeTrackCheckpoint(root, id, mInfo)
	if err != nil {
		return err
	}
	initialF, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil || !nativePersonalSnapshotsEqual(memory, initialF) {
		return ErrStateCorrupt
	}
	initialBytes, err := checkpointBytes(name, initialM)
	if err != nil || !bytes.Equal(mBytes, initialBytes) {
		return ErrStateCorrupt
	}
	if err = run(initialM, initialF.file, memory.baseDigest, verify, commit); err != nil {
		return err
	}
	return verify()
}
