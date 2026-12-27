// [INPUT]: 已结算原提醒、原审阅分区版本和限定已阅动作。
// [OUTPUT]: 精确原提醒读视图、同既有锁CAS仅关闭该记录及耐久回读。
// [POS]: 不读取待办、改委托/值守、重派检查或创建任何锁/根目录。
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeTodoReminderAckAnchor struct {
	path, canonical                        string
	root                                   *os.Root
	rootInfo, mandateInfo, mandateLockInfo os.FileInfo
	checkpoint                             nativeTodoReminderCheckpoint
	checkpointRaw                          []byte
	seed                                   personalFile
}

func (h *nativeTodoReminderAckAnchor) close() error {
	if h == nil || h.root == nil {
		return nil
	}
	return h.root.Close()
}
func (h *nativeTodoReminderAckAnchor) current() bool {
	return h != nil && nativePersonalRootCurrent(h.root, h.path, h.canonical, h.rootInfo)
}
func (h *nativeTodoReminderAckAnchor) verifyMandate() error {
	if !h.current() {
		return ErrStateCorrupt
	}
	name := nativeTodoReminderName(h.checkpoint.MandateID)
	lockName := name + ".lock"
	li, e := h.root.Lstat(lockName)
	if e != nil || !nativeTodoReminderOwnLock(li) || !os.SameFile(li, h.mandateLockInfo) {
		return ErrStateCorrupt
	}
	raw, e := readAssistantProbeBytesPinned(h.root, name, h.mandateInfo)
	last, le := h.root.Lstat(lockName)
	if e != nil || le != nil || !nativeTodoReminderOwnLock(last) || !os.SameFile(last, h.mandateLockInfo) || !bytes.Equal(raw, h.checkpointRaw) || !h.current() {
		return ErrStateCorrupt
	}
	return nil
}

// Exact original reminder from a completed native creation only. A pending
// checkpoint that happens to have a record remains unknown: acknowledging it
// must not settle or hide an interrupted creation.
func openNativeTodoReminderAck(ctx context.Context, state, mandateID, reminderID string) (out *nativeTodoReminderAckAnchor, status string, err error) {
	if !personal.ValidMandateID(mandateID) || !decisionRecordID.MatchString(reminderID) {
		return nil, "unconfirmed", ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return nil, "unconfirmed", e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return nil, "unconfirmed", nil
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return nil, "unconfirmed", nil
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		again, ae := canonicalNativePersonalRoot(path)
		if _, le := os.Lstat(path); errors.Is(le, os.ErrNotExist) && ae == nil && again == canonical {
			return nil, "not_found", ctx.Err()
		}
		return nil, "unconfirmed", nil
	}
	if e != nil {
		return nil, "unconfirmed", nil
	}
	h := &nativeTodoReminderAckAnchor{path: path, canonical: canonical, root: root, rootInfo: info}
	defer func() {
		if out == nil {
			if ce := h.close(); ce != nil {
				status = "unconfirmed"
				err = errors.Join(err, ce)
			}
		}
	}()
	if !h.current() {
		return nil, "unconfirmed", nil
	}
	name := nativeTodoReminderName(mandateID)
	lockName := name + ".lock"
	mi, me := root.Lstat(name)
	li, le := root.Lstat(lockName)
	if errors.Is(me, os.ErrNotExist) && errors.Is(le, os.ErrNotExist) {
		_, ma := root.Lstat(name)
		_, la := root.Lstat(lockName)
		if errors.Is(ma, os.ErrNotExist) && errors.Is(la, os.ErrNotExist) && h.current() {
			return nil, "not_found", ctx.Err()
		}
		return nil, "unconfirmed", nil
	}
	if me != nil || le != nil || !nativeTodoReminderOwnLock(li) {
		return nil, "unconfirmed", nil
	}
	seed, e := nativeTodoReminderSeed(state)
	if e != nil || seed.Category != contract.CapabilityReminder {
		return nil, "unconfirmed", nil
	}
	c, raw, e := readNativeTodoReminderPinned(root, canonical, seed.Agent, mandateID, mi)
	if e != nil || c.ReminderID != reminderID {
		return nil, "unconfirmed", nil
	}
	h.seed, h.checkpoint, h.checkpointRaw, h.mandateInfo, h.mandateLockInfo = seed, c, raw, mi, li
	if h.verifyMandate() != nil {
		return nil, "unconfirmed", nil
	}
	if e = ctx.Err(); e != nil {
		return nil, "unconfirmed", e
	}
	switch c.State {
	case "pending":
		return nil, "unconfirmed", nil
	case "created":
		return h, "created", nil
	default:
		return nil, "not_created", nil
	}
}

func nativeTodoReminderAckRecord(c nativeTodoReminderCheckpoint, r PersonalRecord) bool {
	return nativeTodoReminderCheckpointValid(c) && c.State == "created" && c.ReminderCreatedAt != nil && r.ID == c.ReminderID && r.Category == contract.CapabilityReminder &&
		r.Validate() == nil && r.Text == nativeTodoReminderText(c.RecordID) && r.At != nil && r.At.Equal(*c.ReminderCreatedAt) && r.Created.Equal(*c.ReminderCreatedAt)
}

// A true stable missing exact record is not an acknowledgement. A damaged
// partition or existing partition without its original lock is unconfirmed.
func (h *nativeTodoReminderAckAnchor) readSelection(ctx context.Context) (snapshot nativePersonalSnapshot, record PersonalRecord, lockInfo os.FileInfo, status string, err error) {
	if e := ctx.Err(); e != nil {
		return snapshot, record, nil, "unconfirmed", e
	}
	if h.verifyMandate() != nil {
		return snapshot, record, nil, "unconfirmed", nil
	}
	first, e := readNativePersonalPinned(h.root, h.canonical, h.seed)
	if e != nil {
		return snapshot, record, nil, "unconfirmed", nil
	}
	lockName := h.seed.name() + ".lock"
	li, le := h.root.Lstat(lockName)
	if le != nil && !errors.Is(le, os.ErrNotExist) || le == nil && !nativeTrackLockInfo(li) || !first.absent && le != nil {
		return snapshot, record, nil, "unconfirmed", nil
	}
	last, e := readNativePersonalPinned(h.root, h.canonical, h.seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || h.verifyMandate() != nil {
		return snapshot, record, nil, "unconfirmed", nil
	}
	actualLock, ae := h.root.Lstat(lockName)
	if li == nil {
		if !errors.Is(ae, os.ErrNotExist) {
			return snapshot, record, nil, "unconfirmed", nil
		}
	} else if ae != nil || !nativeTrackLockInfo(actualLock) || !os.SameFile(li, actualLock) {
		return snapshot, record, nil, "unconfirmed", nil
	}
	if e = ctx.Err(); e != nil {
		return snapshot, record, nil, "unconfirmed", e
	}
	r, found := nativeTodoReminderFind(last.file, h.checkpoint.ReminderID)
	if !found {
		return last, record, li, "not_found", nil
	}
	if !nativeTodoReminderAckRecord(h.checkpoint, r) {
		return snapshot, record, nil, "unconfirmed", nil
	}
	status = "open"
	if r.Closed != nil {
		status = "closed"
	}
	return last, r, li, status, nil
}

func readNativeTodoReminderAck(ctx context.Context, state, mandateID, reminderID string) (c nativeTodoReminderCheckpoint, record PersonalRecord, base, status string, err error) {
	h, status, e := openNativeTodoReminderAck(ctx, state, mandateID, reminderID)
	if e != nil || h == nil {
		return c, record, "", status, e
	}
	defer func() {
		if ce := h.close(); ce != nil {
			c = nativeTodoReminderCheckpoint{}
			record = PersonalRecord{}
			base = ""
			status = "unconfirmed"
			err = errors.Join(err, ce)
		}
	}()
	snapshot, r, _, status, e := h.readSelection(ctx)
	if e != nil || status != "open" && status != "closed" {
		return c, record, "", status, e
	}
	return h.checkpoint, r, snapshot.baseDigest, status, nil
}

// The fixed role, original immutable creation checkpoint, original full
// reminder record and original whole-partition CAS are all independently
// anchored before taking the existing locks. The only transition is ClosedAt.
func applyNativeTodoReminderAck(ctx context.Context, state string, expected nativeTodoReminderCheckpoint, base string, record PersonalRecord, reviewed, validUntil time.Time, clock func() time.Time, verify func(time.Time) error) (out PersonalRecord, newDigest string, err error) {
	if clock == nil || verify == nil || !nativeTodoReminderAckRecord(expected, record) || record.Closed != nil ||
		!contract.ValidEvidenceDigest(base) || reviewed.IsZero() || !validUntil.Equal(reviewed.Add(5*time.Minute)) || reviewed.Before(expected.UpdatedAt) {
		return out, "", ErrTaskConflict
	}
	timely := func(now time.Time) bool {
		return !now.Before(reviewed) && now.Before(validUntil) && !now.Before(expected.UpdatedAt) && !now.Before(record.Created)
	}
	initialNow := clock().UTC()
	if !timely(initialNow) {
		return out, "", ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return out, "", e
	}
	h, status, e := openNativeTodoReminderAck(ctx, state, expected.MandateID, expected.ReminderID)
	if e != nil || h == nil || status != "created" {
		return out, "", ErrTaskConflict
	}
	finish := func(e error) {
		if e != nil {
			out = PersonalRecord{}
			newDigest = ""
			err = errors.Join(err, e)
		}
	}
	defer func() { finish(h.close()) }()
	if !reflect.DeepEqual(expected, h.checkpoint) {
		return out, "", ErrTaskConflict
	}
	pre, actual, reminderLockInfo, status, e := h.readSelection(ctx)
	if e != nil || status != "open" || reminderLockInfo == nil || pre.baseDigest != base || !reflect.DeepEqual(record, actual) {
		return out, "", ErrTaskConflict
	}
	mandateLease, e := lock.AcquireExistingPinned(filepath.Join(h.path, nativeTodoReminderName(expected.MandateID)+".lock"), h.mandateLockInfo)
	if e != nil {
		return out, "", e
	}
	defer func() { finish(mandateLease.Release()) }()
	reminderLockName := h.seed.name() + ".lock"
	reminderLease, e := lock.AcquireExistingPinned(filepath.Join(h.path, reminderLockName), reminderLockInfo)
	if e != nil {
		return out, "", e
	}
	defer func() { finish(reminderLease.Release()) }()
	current := func() error {
		if e := h.verifyMandate(); e != nil {
			return e
		}
		li, e := h.root.Lstat(reminderLockName)
		if e != nil || !nativeTrackLockInfo(li) || !os.SameFile(li, reminderLockInfo) || !h.current() {
			return ErrStateCorrupt
		}
		return nil
	}
	first, actual, li, status, e := h.readSelection(ctx)
	if e != nil || status != "open" || li == nil || !os.SameFile(li, reminderLockInfo) || !nativePersonalSnapshotsEqual(pre, first) ||
		!reflect.DeepEqual(actual, record) || current() != nil {
		return out, "", ErrTaskConflict
	}
	now := clock().UTC()
	if now.Before(initialNow) || !timely(now) {
		return out, "", ErrTaskConflict
	}
	// personal.Close retains the original ordered records and never prunes
	// an unrelated reminder. The new revision is a distinct native CAS fact.
	next := first.file
	next.Records, out, e = personal.Close(first.file.Records, record.ID, false, now)
	if e != nil {
		return PersonalRecord{}, "", e
	}
	expectedClosed := record
	expectedClosed.Closed = &now
	if !reflect.DeepEqual(out, expectedClosed) || len(next.Records) != len(first.file.Records) {
		return PersonalRecord{}, "", ErrStateCorrupt
	}
	for i, old := range first.file.Records {
		want := old
		if old.ID == record.ID {
			want = expectedClosed
		}
		if !reflect.DeepEqual(next.Records[i], want) {
			return PersonalRecord{}, "", ErrStateCorrupt
		}
	}
	next.Revision = domain.NewID("revision")
	raw, e := next.prepareWrite()
	if e != nil {
		return PersonalRecord{}, "", e
	}
	decoded := h.seed
	if e = decoded.decode(raw); e != nil || !reflect.DeepEqual(decoded, next) {
		return PersonalRecord{}, "", ErrStateCorrupt
	}
	if e = current(); e != nil {
		return PersonalRecord{}, "", e
	}
	latest, latestRecord, latestLock, status, e := h.readSelection(ctx)
	if e != nil || status != "open" || latestLock == nil || !os.SameFile(latestLock, reminderLockInfo) ||
		!nativePersonalSnapshotsEqual(first, latest) || !reflect.DeepEqual(latestRecord, record) {
		return PersonalRecord{}, "", ErrTaskConflict
	}
	at := clock().UTC()
	if at.Before(now) || !timely(at) || ctx.Err() != nil {
		return PersonalRecord{}, "", ErrTaskConflict
	}
	if e = verify(at); e != nil {
		return PersonalRecord{}, "", e
	}
	// Recheck the exact preimage after the supplied review-proof callback
	// before the sole write, including the last clock and cancellation guard.
	latest, latestRecord, latestLock, status, e = h.readSelection(ctx)
	if e != nil || status != "open" || latestLock == nil || !os.SameFile(latestLock, reminderLockInfo) ||
		!nativePersonalSnapshotsEqual(first, latest) || !reflect.DeepEqual(latestRecord, record) || current() != nil {
		return PersonalRecord{}, "", ErrTaskConflict
	}
	if at2 := clock().UTC(); at2.Before(at) || !timely(at2) || ctx.Err() != nil {
		return PersonalRecord{}, "", ErrTaskConflict
	}
	if e = writeAssistantData(h.root, h.seed.name(), raw); e != nil {
		return PersonalRecord{}, "", e
	}
	if e = syncAssistantProbeDir(h.root); e != nil {
		return PersonalRecord{}, "", e
	}
	cold, r, coldLock, status, e := h.readSelection(context.WithoutCancel(ctx))
	if e != nil || status != "closed" || coldLock == nil || !os.SameFile(coldLock, reminderLockInfo) || cold.absent || os.SameFile(cold.info, first.info) ||
		cold.baseDigest == base || !reflect.DeepEqual(cold.file, next) || !reflect.DeepEqual(r, out) || current() != nil {
		return PersonalRecord{}, "", ErrStateCorrupt
	}
	return r, cold.baseDigest, nil
}
