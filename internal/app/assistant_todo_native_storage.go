package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Fixed built-in organizer only. Do not expand the authorization of the
// native memory mutation helper or read any user-defined assistant registry.
func nativeTodoSeed(state string) (personalFile, error) {
	for _, role := range assistant.Roles() {
		if role.ID != "organizer" {
			continue
		}
		resolved, e := config.ResolveAssistantDefinition(role)
		if e != nil {
			return personalFile{}, e
		}
		scope := PersonalScope{StateDir: state, Agent: resolved, Category: contract.CapabilityTodo}
		_, seed, e := scope.locate()
		return seed, e
	}
	return personalFile{}, ErrTaskConflict
}

func nativeTodoValidSeed(state string, seed personalFile) bool {
	actual, e := nativeTodoSeed(state)
	return e == nil && reflect.DeepEqual(actual, seed)
}

// The absence flag represents the actual partition, not an empty projection.
// A malformed file can never become an absent or empty todo list.
func readNativeTodoFile(state string, seed personalFile) (personalFile, string, bool, error) {
	fail := func(e error) (personalFile, string, bool, error) { return personalFile{}, "", false, e }
	if !nativeTodoValidSeed(state, seed) {
		return fail(ErrTaskConflict)
	}
	path, e := assistantRoot(state)
	if e != nil {
		return fail(e)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return fail(e)
	}
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := os.Lstat(path); !errors.Is(again, os.ErrNotExist) {
			return fail(ErrStateCorrupt)
		}
		current, ce := canonicalNativePersonalRoot(path)
		if ce != nil || current != canonical {
			return fail(ErrStateCorrupt)
		}
		digest, de := nativePersonalBaseDigest(canonical, seed, true)
		if de != nil {
			return fail(de)
		}
		return seed, digest, true, nil
	}
	if e != nil {
		return fail(e)
	}
	root, pinned, e := openAssistantProbeRoot(path)
	if e != nil {
		return fail(e)
	}
	defer root.Close()
	if !os.SameFile(info, pinned) || !nativePersonalRootCurrent(root, path, canonical, pinned) {
		return fail(ErrStateCorrupt)
	}
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return fail(e)
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !nativePersonalRootCurrent(root, path, canonical, pinned) {
		return fail(ErrStateCorrupt)
	}
	return last.file, last.baseDigest, last.absent, nil
}

func nativeTodoOpenRecord(r PersonalRecord) bool {
	return r.Category == contract.CapabilityTodo && r.Closed == nil && r.Validate() == nil
}
func nativeTodoSameDue(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}
func nativeTodoTimely(action string, r PersonalRecord, validUntil, now time.Time) bool {
	if !nativeTodoOpenRecord(r) || r.Created.After(now) || !now.Before(validUntil) {
		return false
	}
	switch action {
	case "add":
		// Newly authored content is strict; a valid legacy record can instead be
		// completed by precise ID without exposing or rewriting its original text.
		return nativeSourceText(r.Text, 1024) && validUntil.Equal(r.Created.Add(5*time.Minute))
	case "complete":
		return !validUntil.After(now.Add(5 * time.Minute))
	}
	return false
}

func nativeTodoTransition(f personalFile, action string, r PersonalRecord, now time.Time) ([]PersonalRecord, PersonalRecord, error) {
	switch action {
	case "add":
		if len(f.Records) >= personal.MaxRecords {
			return nil, PersonalRecord{}, ErrTaskConflict
		}
		for _, old := range f.Records {
			if old.ID == r.ID || old.Closed == nil && old.Text == r.Text && nativeTodoSameDue(old.At, r.At) {
				return nil, PersonalRecord{}, ErrTaskConflict
			}
		}
		out := append([]PersonalRecord{}, f.Records...)
		return append(out, r), r, nil
	case "complete":
		for _, old := range f.Records {
			if old.ID != r.ID {
				continue
			}
			if !reflect.DeepEqual(old, r) {
				return nil, PersonalRecord{}, ErrTaskConflict
			}
			return personal.Close(f.Records, r.ID, false, now)
		}
	}
	return nil, PersonalRecord{}, ErrTaskConflict
}

// Confirmation performs exactly one append or one close in the original local
// todo partition, under the same lock used by CLI, follow-up and reminders.
func applyNativeTodoChange(ctx context.Context, state string, seed personalFile, base, action string, record PersonalRecord, validUntil time.Time) (out personalFile, changed PersonalRecord, newDigest string, err error) {
	fail := func(e error) (personalFile, PersonalRecord, string, error) {
		return personalFile{}, PersonalRecord{}, "", e
	}
	if !nativeTodoValidSeed(state, seed) || !contract.ValidEvidenceDigest(base) || !nativeTodoTimely(action, record, validUntil, time.Now()) {
		return fail(ErrTaskConflict)
	}
	if e := ctx.Err(); e != nil {
		return fail(e)
	}
	path, e := assistantRoot(state)
	if e != nil {
		return fail(e)
	}
	originalRoot, e := os.Lstat(path)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return fail(e)
	}
	var originalPartition os.FileInfo
	if originalRoot != nil {
		originalPartition, e = os.Lstat(filepath.Join(path, seed.name()))
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return fail(e)
		}
	}
	// Reject stale or invalid candidates before creating even a lock or root.
	pre, prior, absent, e := readNativeTodoFile(state, seed)
	if e != nil || prior != base {
		return fail(ErrTaskConflict)
	}
	if _, _, e = nativeTodoTransition(pre, action, record, time.Now()); e != nil {
		return fail(e)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return fail(e)
	}
	if originalRoot == nil {
		if action != "add" || !absent {
			return fail(ErrTaskConflict)
		}
		if e = ensureAssistantProbeDirectory(path); e != nil {
			return fail(e)
		}
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return fail(e)
	}
	finish := func(e error) {
		if e != nil {
			out, changed, newDigest, err = fail(errors.Join(err, e))
		}
	}
	defer func() { finish(root.Close()) }()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	if originalRoot != nil && !os.SameFile(originalRoot, info) || !current() {
		return fail(ErrStateCorrupt)
	}
	pinned, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || pinned.baseDigest != base || pinned.absent != absent || !reflect.DeepEqual(pinned.file, pre) ||
		(originalPartition == nil) != pinned.absent || originalPartition != nil && !os.SameFile(originalPartition, pinned.info) {
		return fail(ErrTaskConflict)
	}
	lockName := seed.name() + ".lock"
	observed, e := root.Lstat(lockName)
	var lease *lock.Lock
	if errors.Is(e, os.ErrNotExist) && absent && action == "add" {
		lease, e = lock.AcquirePrivate(filepath.Join(path, lockName))
		if e == nil {
			observed, e = root.Lstat(lockName)
		}
	} else if e == nil && nativeTrackLockInfo(observed) {
		lease, e = lock.AcquireExistingPinned(filepath.Join(path, lockName), observed)
	} else {
		return fail(ErrStateCorrupt)
	}
	if lease != nil {
		defer func() { finish(lease.Release()) }()
	}
	if e != nil || !nativeTrackLockInfo(observed) {
		return fail(ErrStateCorrupt)
	}
	verify := func() error {
		lockInfo, le := root.Lstat(lockName)
		if le != nil || !nativeTrackLockInfo(lockInfo) || !os.SameFile(lockInfo, observed) || !current() {
			return ErrStateCorrupt
		}
		latest, e := readNativePersonalPinned(root, canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(pinned, latest) || !current() {
			return ErrStateCorrupt
		}
		return ctx.Err()
	}
	if e = verify(); e != nil {
		return fail(e)
	}
	now := time.Now().UTC()
	if !nativeTodoTimely(action, record, validUntil, now) {
		return fail(ErrTaskConflict)
	}
	next := pinned.file
	next.Records, changed, e = nativeTodoTransition(pinned.file, action, record, now)
	if e != nil {
		return fail(e)
	}
	// All earlier todo records stay byte-equivalent except for the precise ClosedAt.
	// A fresh native revision also prevents the old native preimage from recurring
	// after an ordinary CLI deletion of the newly added record.
	next.Revision = domain.NewID("revision")
	raw, e := next.prepareWrite()
	if e != nil {
		return fail(e)
	}
	decoded := seed
	if e = decoded.decode(raw); e != nil || !reflect.DeepEqual(decoded, next) {
		return fail(ErrStateCorrupt)
	}
	if e = verify(); e != nil {
		return fail(e)
	}
	if !nativeTodoTimely(action, record, validUntil, time.Now()) {
		return fail(ErrTaskConflict)
	}
	if e = writeAssistantData(root, seed.name(), raw); e != nil {
		return fail(e)
	}
	if e = syncAssistantProbeDir(root); e != nil {
		return fail(e)
	}
	cold, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || cold.absent || cold.baseDigest == base || !reflect.DeepEqual(cold.file, next) || !current() {
		return fail(ErrStateCorrupt)
	}
	pinned = cold
	if e = verify(); e != nil {
		return fail(e)
	}
	actual, ok := nativeFindMemory(cold.file, changed.ID)
	if !ok || !reflect.DeepEqual(actual, changed) {
		return fail(ErrStateCorrupt)
	}
	return cold.file, changed, cold.baseDigest, nil
}
