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

const nativeTodoReminderControlLockWait = 250 * time.Millisecond
const nativeTodoReminderControlLockPoll = 10 * time.Millisecond

// Only this exact unjoined sentinel proves the control callback was never
// reached due to a short wait on the same still-eligible original lock.
var errNativeTodoReminderControlBusy = errors.New("native todo reminder original control lock busy")

// On Windows the existing lock helper can return errors.Join(ErrHeld,
// closeErr). Retry only a sole held cause (including a sole wrapper),
// never a combined cleanup or other failure.
func nativeTodoReminderControlHeld(err error) bool {
	if err == lock.ErrHeld {
		return true
	}
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		causes := many.Unwrap()
		return len(causes) == 1 && nativeTodoReminderControlHeld(causes[0])
	}
	if one, ok := err.(interface{ Unwrap() error }); ok {
		return nativeTodoReminderControlHeld(one.Unwrap())
	}
	return false
}

// Retry acquisition only, not a mutation. The invoked verification is
// pinned to the original snapshot and action; no new lock or preimage is
// discovered. The monotonic retry window starts on actual ErrHeld, not on
// an injectable wall clock. No new acquire is issued after its deadline.
func acquireNativeTodoReminderControlLease(ctx context.Context, path string, info os.FileInfo, verify func() error) (*lock.Lock, error) {
	if e := verify(); e != nil {
		return nil, e
	}
	lease, e := lock.AcquireExistingPinned(path, info)
	if !nativeTodoReminderControlHeld(e) {
		return lease, e
	}
	deadline := time.Now().Add(nativeTodoReminderControlLockWait)
	for {
		if e = verify(); e != nil {
			return nil, e
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, errNativeTodoReminderControlBusy
		}
		timer := time.NewTimer(min(remaining, nativeTodoReminderControlLockPoll))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
			timer.Stop()
		}
		if e = verify(); e != nil {
			return nil, e
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !time.Now().Before(deadline) {
			return nil, errNativeTodoReminderControlBusy
		}
		lease, e = lock.AcquireExistingPinned(path, info)
		if e == nil {
			if time.Now().Before(deadline) {
				return lease, nil
			}
			// Even if the kernel acquisition straddled the deadline, no
			// callback may run once this bounded wait has elapsed.
			if releaseErr := lease.Release(); releaseErr != nil {
				return nil, releaseErr
			}
			if e = verify(); e != nil {
				return nil, e
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errNativeTodoReminderControlBusy
		}
		if !nativeTodoReminderControlHeld(e) {
			return nil, e
		}
	}
}

func withNativeTodoReminderMutation(ctx context.Context, state, id string, revision uint64, clock func() time.Time, run func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error) (nativeTodoReminderCheckpoint, error) {
	return withNativeTodoReminderMutationControlMode(ctx, state, id, revision, "", clock, run)
}

func withNativeTodoReminderControlMutation(ctx context.Context, state, id string, revision uint64, action string, clock func() time.Time, run func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error) (nativeTodoReminderCheckpoint, error) {
	if ctx == nil || clock == nil || (action != "pause" && action != "resume" && action != "revoke") {
		return nativeTodoReminderCheckpoint{}, ErrTaskConflict
	}
	return withNativeTodoReminderMutationControlMode(ctx, state, id, revision, action, trackedNativeTodoReminderBackgroundClock(clock), run)
}

// Run one precise authorized mutation under the original deterministic lock.
// The old empty control mode may publish up to two checkpoints only for
// pending→created in that very same invocation. The dedicated control mode
// may wait briefly for the original lock and may publish only its precise
// one action, never pending/created or a second write.
func withNativeTodoReminderMutationControlMode(ctx context.Context, state, id string, revision uint64, controlAction string, clock func() time.Time, run func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error) (out nativeTodoReminderCheckpoint, err error) {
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
	var lease *lock.Lock
	if controlAction == "" {
		lease, e = lock.AcquireExistingPinned(filepath.Join(path, lockName), lockInfo)
	} else {
		// During the wait retain the exact old record inode, complete raw
		// bytes and original revision. Releasing another lock holder cannot
		// authorize a different checkpoint, even one with equal contents.
		eligibleOriginal := func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			checkOriginal := func() error {
				ni, ne := root.Lstat(name)
				li, le := root.Lstat(lockName)
				if ne != nil || le != nil || !os.SameFile(recordInfo, ni) || !nativeTodoReminderOwnLock(li) || !os.SameFile(lockInfo, li) || !current() {
					return ErrStateCorrupt
				}
				c, got, re := readNativeTodoReminderPinned(root, canonical, seed.Agent, id, recordInfo)
				last, la := root.Lstat(lockName)
				if re != nil || la != nil || !nativeTodoReminderOwnLock(last) || !os.SameFile(lockInfo, last) || !reflect.DeepEqual(c, initial) ||
					!bytes.Equal(got, raw) || !current() {
					return ErrStateCorrupt
				}
				return nil
			}
			if !nativeTodoReminderControlOK(initial, controlAction, clock().UTC()) {
				return ErrTaskConflict
			}
			if e := checkOriginal(); e != nil {
				return e
			}
			if !nativeTodoReminderControlOK(initial, controlAction, clock().UTC()) {
				return ErrTaskConflict
			}
			if e := checkOriginal(); e != nil {
				return e
			}
			return ctx.Err()
		}
		lease, e = acquireNativeTodoReminderControlLease(ctx, filepath.Join(path, lockName), lockInfo, eligibleOriginal)
	}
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
	if controlAction != "" && (!nativeTodoReminderControlOK(initial, controlAction, clock().UTC()) || ctx.Err() != nil) {
		return out, ErrTaskConflict
	}
	allowed := func(before, next nativeTodoReminderCheckpoint, writes int, now time.Time) bool {
		if !nativeTodoReminderMutationAllowed(before, next, writes, now) {
			return false
		}
		if controlAction == "" {
			return true
		}
		if writes != 0 || !nativeTodoReminderControlOK(before, controlAction, now) {
			return false
		}
		switch controlAction {
		case "pause":
			return next.State == "paused"
		case "resume":
			return next.State == "armed"
		case "revoke":
			return next.State == "revoked"
		}
		return false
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
		if !allowed(before, next, writes, clock().UTC()) {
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
		if !allowed(before, next, writes, clock().UTC()) {
			return ErrTaskConflict
		}
		if writes == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if controlAction != "" {
			// Keep the final exact preimage check after the control-only
			// action/clock sample as well as before it.
			if e = verify(); e != nil {
				return e
			}
			if e = ctx.Err(); e != nil {
				return e
			}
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
