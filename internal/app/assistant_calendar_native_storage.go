// [INPUT]: 固定本机组织角色日程、原分区版本和明确新增/取消计划。
// [OUTPUT]: 同原CLI资料锁下完整CAS、精确单条变更及耐久冷读。
// [POS]: 不访问其他分区、外部日历、模型或执行任务。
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

// Only the fixed built-in organizer/calendar partition can enter this
// storage path. No caller-supplied seed may select another role or category.
func nativeCalendarSeed(state string) (personalFile, error) {
	for _, role := range assistant.Roles() {
		if role.ID != "organizer" {
			continue
		}
		resolved, e := config.ResolveAssistantDefinition(role)
		if e != nil {
			return personalFile{}, e
		}
		scope := PersonalScope{StateDir: state, Agent: resolved, Category: contract.CapabilityCalendar}
		_, seed, e := scope.locate()
		return seed, e
	}
	return personalFile{}, ErrTaskConflict
}
func nativeCalendarValidSeed(state string, seed personalFile) bool {
	actual, e := nativeCalendarSeed(state)
	return e == nil && reflect.DeepEqual(actual, seed)
}

func readNativeCalendarFile(state string, seed personalFile) (out personalFile, base string, absent bool, err error) {
	fail := func(e error) (personalFile, string, bool, error) { return personalFile{}, "", false, e }
	if !nativeCalendarValidSeed(state, seed) {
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
		digest, e := nativePersonalBaseDigest(canonical, seed, true)
		if e != nil {
			return fail(e)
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
	defer func() {
		if ce := root.Close(); ce != nil {
			out, base, absent, err = fail(errors.Join(err, ce))
		}
	}()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, pinned) }
	if !os.SameFile(info, pinned) || !current() {
		return fail(ErrStateCorrupt)
	}
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return fail(e)
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !current() {
		return fail(errors.Join(ErrStateCorrupt, e))
	}
	return last.file, last.baseDigest, last.absent, nil
}

func nativeCalendarStorageTimeValid(t *time.Time) bool {
	return t != nil && !t.IsZero() && t.UTC().Year() >= 1 && t.UTC().Year() <= 9999
}
func nativeCalendarStorageOpen(r PersonalRecord) bool {
	return r.Category == contract.CapabilityCalendar && r.Closed == nil && r.Validate() == nil && nativeCalendarStorageTimeValid(&r.Created) && nativeCalendarStorageTimeValid(r.At) &&
		nativeCalendarStorageTimeValid(r.Until) && r.Until.After(*r.At)
}
func nativeCalendarStorageTimely(action string, r PersonalRecord, reviewed, validUntil, now time.Time) bool {
	if !nativeCalendarStorageOpen(r) || !nativeCalendarStorageTimeValid(&reviewed) || !nativeCalendarStorageTimeValid(&validUntil) || reviewed.Before(r.Created) || now.Before(reviewed) || !now.Before(validUntil) ||
		!validUntil.Equal(reviewed.Add(5*time.Minute)) || validUntil.UTC().Year() > 9999 {
		return false
	}
	switch action {
	case "add":
		// New event times are absolute canonical UTC. Old records may carry
		// a legal explicit offset, which is kept exactly on cancellation.
		return r.Created.Equal(reviewed) && r.Created.Location() == time.UTC && r.At.Location() == time.UTC && r.Until.Location() == time.UTC && nativeSourceText(r.Text, 1024)
	case "cancel":
		return true // even a safe-to-store but opaque legacy text is cancellable by exact ID
	}
	return false
}
func nativeCalendarStorageTransition(f personalFile, action string, r PersonalRecord, now time.Time) ([]PersonalRecord, PersonalRecord, error) {
	if f.Category != contract.CapabilityCalendar || !nativeCalendarStorageOpen(r) {
		return nil, PersonalRecord{}, ErrTaskConflict
	}
	switch action {
	case "add":
		if len(f.Records) >= personal.MaxRecords {
			return nil, PersonalRecord{}, ErrTaskConflict
		}
		for _, old := range f.Records {
			if old.ID == r.ID || old.Closed == nil && old.Text == r.Text && old.At != nil && old.Until != nil && old.At.Equal(*r.At) && old.Until.Equal(*r.Until) {
				return nil, PersonalRecord{}, ErrTaskConflict
			}
		}
		out := append([]PersonalRecord{}, f.Records...)
		return append(out, r), r, nil
	case "cancel":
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

// A reschedule is one local record replacement *operation*, not a mutation of
// the old record's original identity. Only the old actual ClosedAt changes;
// the separately preallocated new row carries the original visible title.
func nativeCalendarReschedulePairValid(old, replacement PersonalRecord) bool {
	return nativeCalendarStorageOpen(old) && nativeCalendarStorageOpen(replacement) &&
		old.ID != replacement.ID && old.Text == replacement.Text && nativeSourceText(old.Text, 1024) &&
		replacement.Created.Location() == time.UTC && replacement.At.Location() == time.UTC &&
		replacement.Until.Location() == time.UTC && !replacement.Created.Before(old.Created) &&
		(!old.At.Equal(*replacement.At) || !old.Until.Equal(*replacement.Until))
}

// The ordinary cancel and add transitions operate only on a local slice,
// with zero storage writes. The closed old row is ignored by duplicate and
// overlap calculations for the replacement; all prior history is retained.
func nativeCalendarRescheduleTransition(f personalFile, old, replacement PersonalRecord, now time.Time) ([]PersonalRecord, PersonalRecord, PersonalRecord, error) {
	fail := func(e error) ([]PersonalRecord, PersonalRecord, PersonalRecord, error) {
		return nil, PersonalRecord{}, PersonalRecord{}, e
	}
	if !nativeCalendarReschedulePairValid(old, replacement) || replacement.Created.After(now) || len(f.Records) >= personal.MaxRecords {
		return fail(ErrTaskConflict)
	}
	rows, closed, e := nativeCalendarStorageTransition(f, "cancel", old, now)
	if e != nil {
		return fail(e)
	}
	working := f
	working.Records = rows
	rows, saved, e := nativeCalendarStorageTransition(working, "add", replacement, now)
	if e != nil {
		return fail(e)
	}
	return rows, closed, saved, nil
}

var errNativeCalendarRescheduleUnconfirmed = errors.New("local calendar reschedule publication unconfirmed")

func applyNativeCalendarChange(ctx context.Context, state string, seed personalFile, base, action string, record PersonalRecord, reviewed, validUntil time.Time, clock func() time.Time, verify func(time.Time) error) (personalFile, PersonalRecord, string, error) {
	return applyNativeCalendarChangeWithReplacement(ctx, state, seed, base, action, record, nil, reviewed, validUntil, clock, verify)
}

func applyNativeCalendarReschedule(ctx context.Context, state, expectedBase string, old, replacement PersonalRecord, reviewed, validUntil time.Time, clock func() time.Time, verify func(time.Time) error) (personalFile, PersonalRecord, PersonalRecord, string, error) {
	fail := func(e error) (personalFile, PersonalRecord, PersonalRecord, string, error) {
		return personalFile{}, PersonalRecord{}, PersonalRecord{}, "", e
	}
	if ctx == nil {
		return fail(ErrTaskConflict)
	}
	seed, e := nativeCalendarSeed(state)
	if e != nil {
		return fail(e)
	}
	f, closed, base, e := applyNativeCalendarChangeWithReplacement(ctx, state, seed, expectedBase, "reschedule", old, &replacement, reviewed, validUntil, clock, verify)
	if e != nil {
		return fail(e)
	}
	saved, ok := nativeFindMemory(f, replacement.ID)
	prior, priorOK := nativeFindMemory(f, old.ID)
	expected := old
	expected.Closed = closed.Closed
	if !ok || !priorOK || closed.Closed == nil || !reflect.DeepEqual(expected, closed) ||
		!reflect.DeepEqual(prior, closed) || !reflect.DeepEqual(saved, replacement) || base == expectedBase {
		return fail(errNativeCalendarRescheduleUnconfirmed)
	}
	return f, closed, saved, base, nil
}

func applyNativeCalendarChangeWithReplacement(ctx context.Context, state string, seed personalFile, base, action string, record PersonalRecord, replacement *PersonalRecord, reviewed, validUntil time.Time, clock func() time.Time, verify func(time.Time) error) (out personalFile, changed PersonalRecord, newDigest string, err error) {
	fail := func(e error) (personalFile, PersonalRecord, string, error) {
		return personalFile{}, PersonalRecord{}, "", e
	}
	if clock == nil || verify == nil || !nativeCalendarValidSeed(state, seed) || !contract.ValidEvidenceDigest(base) ||
		(action == "reschedule") != (replacement != nil) {
		return fail(ErrTaskConflict)
	}
	attempted := false
	defer func() {
		if attempted && action == "reschedule" && err != nil {
			err = errors.Join(errNativeCalendarRescheduleUnconfirmed, err)
		}
	}()
	initialNow := clock().UTC()
	timely := func(now time.Time) bool {
		if replacement != nil {
			return nativeCalendarReschedulePairValid(record, *replacement) &&
				nativeCalendarStorageTimely("cancel", record, reviewed, validUntil, now) &&
				nativeCalendarStorageTimely("add", *replacement, reviewed, validUntil, now)
		}
		return nativeCalendarStorageTimely(action, record, reviewed, validUntil, now)
	}
	transition := func(f personalFile, now time.Time) ([]PersonalRecord, PersonalRecord, error) {
		if replacement != nil {
			rows, closed, _, e := nativeCalendarRescheduleTransition(f, record, *replacement, now)
			return rows, closed, e
		}
		return nativeCalendarStorageTransition(f, action, record, now)
	}
	if !timely(initialNow) {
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
	// Reject stale and invalid reviews before creating any directory or lock.
	pre, prior, absent, e := readNativeCalendarFile(state, seed)
	if e != nil || prior != base {
		return fail(ErrTaskConflict)
	}
	if _, _, e = transition(pre, initialNow); e != nil {
		return fail(e)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return fail(e)
	}
	if originalRoot == nil {
		if action != "add" || !absent || ctx.Err() != nil {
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
	if errors.Is(e, os.ErrNotExist) && absent && action == "add" {
		if !current() || ctx.Err() != nil {
			return fail(ErrTaskConflict)
		}
		// Create the first lock exclusively under the already pinned root.
		// A simultaneous ordinary writer may create the same name first.
		if e = writeResidentReceipt(root, lockName, nil); e != nil && !errors.Is(e, os.ErrExist) {
			return fail(e)
		}
		observed, e = root.Lstat(lockName)
	}
	if e != nil || !nativeTrackLockInfo(observed) || !current() {
		return fail(ErrStateCorrupt)
	}
	lease, e := lock.AcquireExistingPinned(filepath.Join(path, lockName), observed)
	if e != nil {
		return fail(e)
	}
	defer func() { finish(lease.Release()) }()
	verifyCurrent := func() error {
		li, e := root.Lstat(lockName)
		if e != nil || !nativeTrackLockInfo(li) || !os.SameFile(li, observed) || !current() {
			return ErrStateCorrupt
		}
		latest, e := readNativePersonalPinned(root, canonical, seed)
		finalLock, le := root.Lstat(lockName)
		if e != nil || le != nil || !nativeTrackLockInfo(finalLock) || !os.SameFile(finalLock, observed) || !nativePersonalSnapshotsEqual(pinned, latest) || !current() {
			return ErrStateCorrupt
		}
		return nil
	}
	if e = verifyCurrent(); e != nil {
		return fail(e)
	}
	now := clock().UTC()
	if now.Before(initialNow) || !timely(now) || ctx.Err() != nil {
		return fail(ErrTaskConflict)
	}
	next := pinned.file
	next.Records, changed, e = transition(pinned.file, now)
	if e != nil {
		return fail(e)
	}
	// Exact shape and preservation of every original record, including
	// previously cancelled events. Ordinary changes still affect only one
	// record. Reschedule changes ClosedAt on exactly one original and
	// appends exactly one reviewed replacement, in a single partition write.
	switch action {
	case "add":
		if len(next.Records) != len(pinned.file.Records)+1 || !reflect.DeepEqual(next.Records[len(next.Records)-1], record) || !reflect.DeepEqual(changed, record) {
			return fail(ErrStateCorrupt)
		}
		for i, old := range pinned.file.Records {
			if !reflect.DeepEqual(old, next.Records[i]) {
				return fail(ErrStateCorrupt)
			}
		}
	case "cancel":
		expected := record
		expected.Closed = &now
		if len(next.Records) != len(pinned.file.Records) || !reflect.DeepEqual(changed, expected) {
			return fail(ErrStateCorrupt)
		}
		for i, old := range pinned.file.Records {
			want := old
			if old.ID == record.ID {
				want = expected
			}
			if !reflect.DeepEqual(want, next.Records[i]) {
				return fail(ErrStateCorrupt)
			}
		}
	case "reschedule":
		expected := record
		expected.Closed = &now
		if replacement == nil || len(next.Records) != len(pinned.file.Records)+1 ||
			!reflect.DeepEqual(changed, expected) || !reflect.DeepEqual(next.Records[len(next.Records)-1], *replacement) {
			return fail(ErrStateCorrupt)
		}
		for i, old := range pinned.file.Records {
			want := old
			if old.ID == record.ID {
				want = expected
			}
			if !reflect.DeepEqual(want, next.Records[i]) {
				return fail(ErrStateCorrupt)
			}
		}
	default:
		return fail(ErrTaskConflict)
	}
	next.Revision = domain.NewID("revision")
	raw, e := next.prepareWrite()
	if e != nil {
		return fail(e)
	}
	decoded := seed
	if e = decoded.decode(raw); e != nil || !reflect.DeepEqual(decoded, next) {
		return fail(ErrStateCorrupt)
	}
	if e = verifyCurrent(); e != nil {
		return fail(e)
	}
	at := clock().UTC()
	if at.Before(now) || !timely(at) || ctx.Err() != nil {
		return fail(ErrTaskConflict)
	}
	if e = verify(at); e != nil {
		return fail(e)
	}
	if e = verifyCurrent(); e != nil {
		return fail(e)
	}
	if at2 := clock().UTC(); at2.Before(at) || !timely(at2) || ctx.Err() != nil {
		return fail(ErrTaskConflict)
	}
	attempted = true
	if e = writeAssistantData(root, seed.name(), raw); e != nil {
		return fail(e)
	}
	if e = syncAssistantProbeDir(root); e != nil {
		return fail(e)
	}
	cold, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || cold.absent || cold.baseDigest == base || !reflect.DeepEqual(cold.file, next) || !current() ||
		!pinned.absent && os.SameFile(cold.info, pinned.info) {
		return fail(ErrStateCorrupt)
	}
	pinned = cold
	if e = verifyCurrent(); e != nil {
		return fail(e)
	}
	actual, ok := nativeFindMemory(cold.file, changed.ID)
	if !ok || !reflect.DeepEqual(actual, changed) {
		return fail(ErrStateCorrupt)
	}
	if replacement != nil {
		saved, ok := nativeFindMemory(cold.file, replacement.ID)
		if !ok || !reflect.DeepEqual(saved, *replacement) {
			return fail(ErrStateCorrupt)
		}
	}
	return cold.file, actual, cold.baseDigest, nil
}
