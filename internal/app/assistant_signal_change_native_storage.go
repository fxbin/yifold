package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// 只处理原委托尚待核对的变化，绝不改变委托修订或重新确认基准。
func nativeSignalChangeCurrent(m personal.Mandate, f personalFile, now time.Time) bool {
	if m.AgentDigest != f.Agent || m.Spec.Signal == nil || m.State != "active" || m.Phase(now) != personal.SignalReview || !now.Before(m.Spec.Until) || len(m.History) == 0 || !nativeTrackSourceCurrent(f, m, now) {
		return false
	}
	r, ok := nativeFindMemory(f, m.Spec.Signal.RecordID)
	return ok && nativePublicSourceURL(r.Source) && nativeSourceText(r.Text, 512) && nativeSourceText(r.Text[:m.Spec.Signal.MatchBytes], 512)
}

// 已存在的资料只有与本次实际变化完全一致、并在本次检查后建立时才可复用。
func nativeSignalChangeExisting(m personal.Mandate, f personalFile, entry PersonalEntry, now time.Time) (PersonalRecord, bool, error) {
	var found PersonalRecord
	since := m.History[len(m.History)-1].At
	for _, r := range f.Records {
		if r.Entry != entry || r.Created.Before(since) || nativeMemoryState(r, now) != "active" {
			continue
		}
		if found.ID != "" {
			return PersonalRecord{}, false, ErrTaskConflict
		}
		found = r
	}
	return found, found.ID != "", nil
}

// 始终用原已确认的记录限定来源、定位词及变化摘要；不接收外部给出的来源地址。
func nativeSignalChangeEntry(m personal.Mandate, f personalFile, entry PersonalEntry, now time.Time) bool {
	if !nativeSignalChangeCurrent(m, f, now) {
		return false
	}
	original, ok := nativeFindMemory(f, m.Spec.Signal.RecordID)
	if !ok || entry.Kind != "signal" || entry.Source != original.Source || !strings.HasPrefix(entry.Text, original.Text[:m.Spec.Signal.MatchBytes]) || !nativeSourceText(entry.Text, 512) || entry.At != nil || entry.Until != nil {
		return false
	}
	digest, e := signalDigest(f.Agent, entry)
	return e == nil && digest == m.History[len(m.History)-1].Digest
}

// 同一固定根与两份原始快照跨 GET，不占用锁。只有确认回调调用 commit 后才
// 取得两份已存在的锁，保持旧 CLI 的 mandate -> memory 锁序，不补建未知身份。
func withNativeSignalChangeSnapshot(ctx context.Context, state, id string, revision uint64, run func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(entry PersonalEntry) (personalFile, PersonalRecord, string, error)) error) (err error) {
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
	m, err := nativeTrackCheckpoint(root, id, mInfo)
	if err != nil {
		return err
	}
	mBytes, err := checkpointBytes(name, m)
	if err != nil {
		return err
	}
	memory, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil {
		return err
	}
	if memory.absent || m.Revision != revision || !nativeSignalChangeCurrent(m, memory.file, time.Now()) || !current() {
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
	verify := func() error {
		if !healthy {
			return ErrStateCorrupt
		}
		fail := func(e error) error { healthy = false; return e }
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
		nowM, e := nativeTrackCheckpoint(root, id, info)
		if e != nil {
			return fail(e)
		}
		raw, e := checkpointBytes(name, nowM)
		if e != nil || !bytes.Equal(raw, mBytes) {
			return fail(ErrStateCorrupt)
		}
		nowMemory, e := readNativePersonalPinned(root, canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(memory, nowMemory) || !current() {
			return fail(ErrStateCorrupt)
		}
		if !nativeSignalChangeCurrent(nowM, nowMemory.file, time.Now()) {
			return fail(ErrTaskConflict)
		}
		return nil
	}
	if err = verify(); err != nil {
		return err
	}
	attempted := false
	commit := func(entry PersonalEntry) (out personalFile, r PersonalRecord, newBase string, e error) {
		fail := func(err error) (personalFile, PersonalRecord, string, error) {
			healthy = false
			return personalFile{}, PersonalRecord{}, "", err
		}
		finish := func(err error) {
			if err != nil {
				healthy = false
				out = personalFile{}
				r = PersonalRecord{}
				newBase = ""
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
		if !nativeSignalChangeEntry(m, memory.file, entry, time.Now()) {
			return fail(ErrTaskConflict)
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
		now := time.Now().UTC()
		if !nativeSignalChangeEntry(m, memory.file, entry, now) {
			return fail(ErrTaskConflict)
		}
		found, exists, e := nativeSignalChangeExisting(m, memory.file, entry, now)
		if e != nil {
			return fail(e)
		}
		if exists {
			if e = verify(); e != nil || nativeMemoryState(found, time.Now()) != "active" {
				return fail(ErrTaskConflict)
			}
			// Return an independent decoded snapshot so callers cannot mutate our anchor.
			cold, ce := readNativePersonalPinned(root, canonical, seed)
			if ce != nil || !nativePersonalSnapshotsEqual(memory, cold) {
				return fail(ErrStateCorrupt)
			}
			return cold.file, found, cold.baseDigest, nil
		}
		if len(memory.file.Records) >= personal.MaxRecords {
			return fail(ErrTaskConflict)
		}
		fresh, e := readNativePersonalPinned(root, canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(memory, fresh) {
			return fail(ErrStateCorrupt)
		}
		next := fresh.file
		_, record, e := personal.Add(nil, seed.Category, entry, personal.DefaultTTL, now)
		if e != nil {
			return fail(e)
		}
		next.Records = append(next.Records, record)
		if !validNativePersonalChange(memory.file.Records, next.Records, record) {
			return fail(ErrTaskConflict)
		}
		raw, e := next.prepareWrite()
		if e != nil {
			return fail(e)
		}
		encoded := seed
		if e = encoded.decode(raw); e != nil || !reflect.DeepEqual(encoded, next) {
			return fail(ErrStateCorrupt)
		}
		if e = verify(); e != nil {
			return fail(e)
		}
		if e = writeAssistantData(root, seed.name(), raw); e != nil {
			return fail(e)
		}
		if e = syncAssistantProbeDir(root); e != nil {
			return fail(e)
		}
		cold, e := readNativePersonalPinned(root, canonical, seed)
		if e != nil || cold.absent || cold.baseDigest == memory.baseDigest || !reflect.DeepEqual(cold.file, next) || !current() {
			return fail(ErrStateCorrupt)
		}
		// Move the read-only memory anchor to the exact published revision before
		// checking the unchanged mandate once more; never perform another commit.
		memory = cold
		if e = verify(); e != nil {
			return fail(e)
		}
		actual, e := readNativePersonalPinned(root, canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(cold, actual) {
			return fail(ErrStateCorrupt)
		}
		return actual.file, record, actual.baseDigest, nil
	}
	// Supply independent decoded objects, not mutable aliases of the anchors.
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
