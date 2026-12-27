// [INPUT]: 固定原生待办提醒身份、已审阅资料版本、有限本机授权。
// [OUTPUT]: 独占登记、精确原号冷读、有限修订转换及耐久检查点。
// [POS]: 只读原待办分区及旧委托元数据；不启动值守、不发送通知。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativeTodoReminderName(id string) string { return "native-todo-reminder-" + id + ".json" }

func readNativeTodoReminderPinned(root *os.Root, canonical, agent, id string, info os.FileInfo) (nativeTodoReminderCheckpoint, []byte, error) {
	fail := func(e error) (nativeTodoReminderCheckpoint, []byte, error) {
		return nativeTodoReminderCheckpoint{}, nil, e
	}
	name := nativeTodoReminderName(id)
	raw, e := readAssistantPrivateBytesPinned(root, name, info, assistantProbeReceiptLimit)
	if e != nil {
		return fail(e)
	}
	var record assistantCheckpoint[nativeTodoReminderCheckpoint]
	if json.Unmarshal(raw, &record) != nil || !nativeTodoReminderCheckpointValid(record.Value) ||
		record.Value.MandateID != id || record.Value.RoleDigest != agent {
		return fail(ErrStateCorrupt)
	}
	digest, e := nativeTodoReminderRootDigest(canonical)
	if e != nil || record.Value.RootDigest != digest {
		return fail(ErrStateCorrupt)
	}
	want, e := checkpointBytes(name, record.Value)
	if e != nil || !bytes.Equal(want, raw) {
		return fail(ErrStateCorrupt)
	}
	return record.Value, raw, nil
}

func nativeTodoReminderOwnLock(info os.FileInfo) bool {
	return nativeTrackLockInfo(info) && info.Size() == 0
}

// True absence requires both the deterministic checkpoint and its consumed
// slot to be absent under the same pinned existing root. Interrupted or
// malformed reservations are never treated as available.
func readNativeTodoReminder(ctx context.Context, state, id string) (out nativeTodoReminderCheckpoint, found bool, err error) {
	if !personal.ValidMandateID(id) {
		return out, false, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return out, false, err
	}
	seed, err := nativeTodoSeed(state)
	if err != nil {
		return out, false, err
	}
	path, err := assistantRoot(state)
	if err != nil {
		return out, false, err
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return out, false, err
	}
	root, info, err := openAssistantProbeRoot(path)
	if errors.Is(err, os.ErrNotExist) {
		cur, ce := canonicalNativePersonalRoot(path)
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) && ce == nil && cur == canonical {
			return out, false, nil
		}
		return out, false, ErrStateCorrupt
	}
	if err != nil {
		return out, false, err
	}
	defer func() {
		if e := root.Close(); e != nil {
			out = nativeTodoReminderCheckpoint{}
			err = errors.Join(err, e)
		}
	}()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	name := nativeTodoReminderName(id)
	lockName := name + ".lock"
	recordInfo, re := root.Lstat(name)
	lockInfo, le := root.Lstat(lockName)
	if errors.Is(re, os.ErrNotExist) && errors.Is(le, os.ErrNotExist) {
		_, re2 := root.Lstat(name)
		_, le2 := root.Lstat(lockName)
		if errors.Is(re2, os.ErrNotExist) && errors.Is(le2, os.ErrNotExist) && current() {
			return out, false, ctx.Err()
		}
		return out, true, ErrStateCorrupt
	}
	found = true
	if re != nil || le != nil || !nativeTodoReminderOwnLock(lockInfo) || !current() {
		return out, true, ErrStateCorrupt
	}
	c, raw, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, recordInfo)
	if e != nil {
		return out, true, e
	}
	actual, again, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, recordInfo)
	actualLock, ale := root.Lstat(lockName)
	if e != nil || ale != nil || !nativeTodoReminderOwnLock(actualLock) || !os.SameFile(lockInfo, actualLock) ||
		!bytes.Equal(raw, again) || !reflect.DeepEqual(c, actual) || !current() {
		return out, true, ErrStateCorrupt
	}
	if e = ctx.Err(); e != nil {
		return out, true, e
	}
	return c, true, nil
}

func nativeTodoReminderLegacyNames(ctx context.Context, root *os.Root) ([]string, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	d, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	names, re := d.Readdirnames(nativeTrackMaxEntries + 1)
	ce := d.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil || len(names) > nativeTrackMaxEntries {
		return nil, ErrStateCorrupt
	}
	return names, nil
}

// Legacy mandates are independently authorized by the old CLI. Reject every
// existing historical match, including exhausted/revoked/pending. We cannot
// infer global serialization against a concurrent legacy creator which does
// not hold the todo lock.
func findLegacyTodoReminder(ctx context.Context, root *os.Root, todoID string) (bool, error) {
	if root == nil || !decisionRecordID.MatchString(todoID) {
		return false, ErrTaskConflict
	}
	names, e := nativeTodoReminderLegacyNames(ctx, root)
	if e != nil {
		return false, e
	}
	count := 0
	var total int64
	found := false
	for _, name := range names {
		if e = ctx.Err(); e != nil {
			return false, e
		}
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !personal.ValidMandateID(id) {
			continue
		}
		count++
		info, e := root.Lstat(name)
		if e != nil || count > nativeTrackMaxCheckpoints || !probePrivateFile(info, personalFileLimit) {
			return false, ErrStateCorrupt
		}
		total += info.Size()
		if total > nativeTrackMaxScanBytes {
			return false, ErrStateCorrupt
		}
		m, e := nativeTrackCheckpoint(root, id, info)
		if e != nil {
			return false, e
		}
		if m.Spec.RemindTodo == todoID {
			found = true
		}
	}
	return found, ctx.Err()
}

func nativeTodoReminderRegistrationRecord(snapshot nativePersonalSnapshot, c nativeTodoReminderCheckpoint, now time.Time) bool {
	if snapshot.absent || snapshot.baseDigest != c.BaseDigest || snapshot.file.Agent != c.RoleDigest || snapshot.file.Category != contract.CapabilityTodo {
		return false
	}
	r, ok := nativeFindMemory(snapshot.file, c.RecordID)
	if !ok || !nativeTodoOpenRecord(r) || r.Created.After(c.CreatedAt) || r.Created.After(now) || r.At == nil || !r.At.Equal(c.DueAt) || !r.At.Before(c.Until) {
		return false
	}
	d, e := nativeTodoReminderRecordDigest(r)
	return e == nil && d == c.RecordDigest
}

func registerNativeTodoReminder(ctx context.Context, state string, c nativeTodoReminderCheckpoint, expectedBase string, clock func() time.Time) (out nativeTodoReminderCheckpoint, err error) {
	if clock == nil || !nativeTodoReminderCheckpointValid(c) || c.State != "armed" || c.Revision != 1 || !c.UpdatedAt.Equal(c.CreatedAt) ||
		c.ReminderCreatedAt != nil || c.BaseDigest != expectedBase || !contract.ValidEvidenceDigest(expectedBase) {
		return out, ErrTaskConflict
	}
	timely := func() bool {
		now := clock().UTC()
		return !now.Before(c.CreatedAt) && now.Before(c.ValidUntil) && now.Before(c.Until)
	}
	if !timely() {
		return out, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	seed, err := nativeTodoSeed(state)
	if err != nil || c.RoleDigest != seed.Agent {
		return out, ErrTaskConflict
	}
	path, err := assistantRoot(state)
	if err != nil {
		return out, err
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return out, err
	}
	digest, err := nativeTodoReminderRootDigest(canonical)
	if err != nil || digest != c.RootDigest {
		return out, ErrTaskConflict
	}
	root, info, err := openAssistantProbeRoot(path)
	if err != nil {
		return out, err
	}
	finish := func(e error) {
		if e != nil {
			out = nativeTodoReminderCheckpoint{}
			err = errors.Join(err, e)
		}
	}
	defer func() { finish(root.Close()) }()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	name := nativeTodoReminderName(c.MandateID)
	lockName := name + ".lock"
	todoLockName := seed.name() + ".lock"
	absent := func() bool { _, e := root.Lstat(name); return errors.Is(e, os.ErrNotExist) }
	// Stale/invalid input, known duplicate, or missing original lock must not
	// consume the permanent native slot.
	pre, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativeTodoReminderRegistrationRecord(pre, c, clock().UTC()) || !current() || !absent() {
		return out, ErrTaskConflict
	}
	if _, e = root.Lstat(lockName); !errors.Is(e, os.ErrNotExist) {
		return out, ErrTaskConflict
	}
	todoLockInfo, e := root.Lstat(todoLockName)
	if e != nil || !nativeTrackLockInfo(todoLockInfo) {
		return out, ErrStateCorrupt
	}
	legacy, e := findLegacyTodoReminder(ctx, root, c.RecordID)
	if e != nil {
		return out, e
	}
	if legacy || !current() || !timely() {
		return out, ErrTaskConflict
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	if e = writeResidentReceipt(root, lockName, nil); e != nil {
		return out, e
	}
	nativeLockInfo, e := root.Lstat(lockName)
	if e != nil || !nativeTodoReminderOwnLock(nativeLockInfo) {
		return out, ErrStateCorrupt
	}
	nativeLease, e := lock.AcquireExistingPinned(filepath.Join(path, lockName), nativeLockInfo)
	if e != nil {
		return out, e
	}
	defer func() { finish(nativeLease.Release()) }()
	todoLease, e := lock.AcquireExistingPinned(filepath.Join(path, todoLockName), todoLockInfo)
	if e != nil {
		return out, e
	}
	defer func() { finish(todoLease.Release()) }()
	locksCurrent := func() bool {
		n, ne := root.Lstat(lockName)
		t, te := root.Lstat(todoLockName)
		return ne == nil && te == nil && nativeTodoReminderOwnLock(n) && nativeTrackLockInfo(t) && os.SameFile(nativeLockInfo, n) && os.SameFile(todoLockInfo, t) && current()
	}
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(pre, first) || !locksCurrent() || !absent() {
		return out, ErrTaskConflict
	}
	legacy, e = findLegacyTodoReminder(ctx, root, c.RecordID)
	if e != nil {
		return out, e
	}
	if legacy {
		return out, ErrTaskConflict
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !nativeTodoReminderRegistrationRecord(last, c, clock().UTC()) || !locksCurrent() || !absent() || !timely() {
		return out, ErrTaskConflict
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	raw, e := writeAssistantProbeRecord(root, name, c)
	if e != nil {
		return out, e
	}
	written, e := root.Lstat(name)
	if e != nil {
		return out, e
	}
	actual, cold, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, c.MandateID, written)
	if e != nil || !bytes.Equal(raw, cold) || !locksCurrent() {
		return out, ErrStateCorrupt
	}
	return actual, nil
}

func nativeTodoReminderMutationAllowed(before, next nativeTodoReminderCheckpoint, writes int, now time.Time) bool {
	if !nativeTodoReminderCheckpointValid(next) || next.Revision != before.Revision+1 || next.Revision > 1<<53-1 ||
		next.UpdatedAt.Before(before.UpdatedAt) || next.UpdatedAt.After(now) {
		return false
	}
	immutable := before
	immutable.UpdatedAt = next.UpdatedAt
	immutable.Revision = next.Revision
	immutable.State = next.State
	immutable.ReminderCreatedAt = next.ReminderCreatedAt
	if !reflect.DeepEqual(immutable, next) {
		return false
	}
	if writes == 1 {
		return before.State == "pending" && next.State == "created" && before.ReminderCreatedAt != nil && next.ReminderCreatedAt != nil &&
			before.ReminderCreatedAt.Equal(*next.ReminderCreatedAt)
	}
	if writes != 0 {
		return false
	}
	if next.State == "pending" {
		return before.State == "armed" && before.ReminderCreatedAt == nil && next.ReminderCreatedAt != nil && next.ReminderCreatedAt.Equal(next.UpdatedAt) &&
			!next.UpdatedAt.Before(before.DueAt) && next.UpdatedAt.Before(before.Until)
	}
	if next.ReminderCreatedAt != nil || before.ReminderCreatedAt != nil {
		return false
	}
	switch before.State {
	case "armed":
		return next.State == "revoked" || next.State == "invalidated" || next.State == "paused" && next.UpdatedAt.Before(before.Until)
	case "paused":
		return next.State == "revoked" || next.State == "armed" && next.UpdatedAt.Before(before.Until)
	}
	return false
}

// Run one precise authorized mutation under the original deterministic lock.
// The callback may publish up to two checkpoints only for pending→created
// within the very same invocation. A cold pending receipt cannot be replayed.
func withNativeTodoReminderMutation(ctx context.Context, state, id string, revision uint64, clock func() time.Time, run func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error) (out nativeTodoReminderCheckpoint, err error) {
	if !personal.ValidMandateID(id) || revision == 0 || revision > 1<<53-1 || clock == nil || run == nil {
		return out, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	seed, err := nativeTodoSeed(state)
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
			out = nativeTodoReminderCheckpoint{}
			err = errors.Join(err, e)
		}
	}
	defer func() { finish(root.Close()) }()
	name := nativeTodoReminderName(id)
	lockName := name + ".lock"
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, rootInfo) }
	recordInfo, e := root.Lstat(name)
	if e != nil {
		return out, ErrStateCorrupt
	}
	initial, raw, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, recordInfo)
	if e != nil || initial.Revision != revision || !current() || initial.State != "armed" && initial.State != "paused" {
		return out, ErrTaskConflict
	}
	lockInfo, e := root.Lstat(lockName)
	if e != nil || !nativeTodoReminderOwnLock(lockInfo) {
		return out, ErrStateCorrupt
	}
	lease, e := lock.AcquireExistingPinned(filepath.Join(path, lockName), lockInfo)
	if e != nil {
		return out, e
	}
	defer func() { finish(lease.Release()) }()
	anchoredInfo, anchored := recordInfo, raw
	healthy := true
	writes := 0
	verify := func() error {
		if !healthy {
			return ErrStateCorrupt
		}
		ni, ne := root.Lstat(name)
		li, le := root.Lstat(lockName)
		if ne != nil || le != nil || !os.SameFile(anchoredInfo, ni) || !nativeTodoReminderOwnLock(li) || !os.SameFile(li, lockInfo) || !current() {
			healthy = false
			return ErrStateCorrupt
		}
		_, got, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, anchoredInfo)
		lastLock, lastErr := root.Lstat(lockName)
		if e != nil || lastErr != nil || !nativeTodoReminderOwnLock(lastLock) || !os.SameFile(lastLock, lockInfo) || !bytes.Equal(got, anchored) || !current() {
			healthy = false
			return ErrStateCorrupt
		}
		return nil
	}
	if err = verify(); err != nil {
		return out, err
	}
	save := func(next nativeTodoReminderCheckpoint) (e error) {
		defer func() {
			if e != nil {
				healthy = false
			}
		}()
		if e = verify(); e != nil {
			return e
		}
		before, _, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, anchoredInfo)
		if e != nil {
			return e
		}
		if !nativeTodoReminderMutationAllowed(before, next, writes, clock().UTC()) {
			return ErrTaskConflict
		}
		// Only the existing receipt can be settled after a cancellation;
		// never begin a new transition after the caller has cancelled.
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
		if !nativeTodoReminderMutationAllowed(before, next, writes, clock().UTC()) {
			return ErrTaskConflict
		}
		if writes == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if e = writeAssistantData(root, name, raw); e != nil {
			return e
		}
		if e = syncAssistantProbeDir(root); e != nil {
			return e
		}
		coldInfo, e := root.Lstat(name)
		if e != nil || os.SameFile(anchoredInfo, coldInfo) || !current() {
			return ErrStateCorrupt
		}
		_, cold, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, coldInfo)
		if e != nil || !bytes.Equal(cold, raw) {
			return ErrStateCorrupt
		}
		anchoredInfo, anchored = coldInfo, cold
		writes++
		return verify()
	}
	if err = run(initial, save, verify, root, canonical); err != nil {
		return out, err
	}
	if writes == 0 {
		return out, ErrTaskConflict
	}
	if err = verify(); err != nil {
		return out, err
	}
	final, _, err := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, anchoredInfo)
	if err != nil {
		return out, err
	}
	return final, nil
}
