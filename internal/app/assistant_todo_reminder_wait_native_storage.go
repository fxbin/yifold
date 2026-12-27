// [INPUT]: 明确前台等待授予、原提醒委托及一次性检查槽。
// [OUTPUT]: 独占等待身份和实际所有者租约、检查意图、耐久结束回执。
// [POS]: 不自行执行提醒、不启动宿主；所有冷读不会认领或恢复。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativeTodoReminderWaitDirectory(id string) string { return "native-todo-reminder-wait-" + id }
func nativeTodoReminderWaitOwnerName(id string) string {
	return "native-todo-reminder-wait-owner-" + id + ".lock"
}
func nativeTodoReminderWaitCheckName(id string, revision uint64) string {
	return fmt.Sprintf("native-todo-reminder-wait-check-%s-r%d.json", id, revision)
}

func readNativeTodoReminderWaitRecord[T any](root *os.Root, name string, info os.FileInfo) (out T, raw []byte, err error) {
	b, e := readAssistantProbeBytesPinned(root, name, info)
	if e != nil {
		return out, nil, e
	}
	var envelope assistantCheckpoint[T]
	if json.Unmarshal(b, &envelope) != nil {
		return out, nil, ErrStateCorrupt
	}
	expected, e := checkpointBytes(name, envelope.Value)
	if e != nil || !bytes.Equal(expected, b) {
		return out, nil, ErrStateCorrupt
	}
	return envelope.Value, b, nil
}
func nativeTodoReminderWaitSlotAbsent(root *os.Root, name string) bool {
	_, e := root.Lstat(name)
	if !errors.Is(e, os.ErrNotExist) {
		return false
	}
	_, e = root.Lstat(name)
	return errors.Is(e, os.ErrNotExist)
}
func nativeTodoReminderWaitCheckAvailable(ctx context.Context, state, mandateID string, revision uint64) error {
	return nativeTodoReminderBackgroundWaitCheckAvailable(ctx, state, mandateID, revision, nil)
}

func nativeTodoReminderBackgroundWaitCheckAvailable(ctx context.Context, state, mandateID string, revision uint64, background *nativeTodoReminderBackgroundLaunchHandle) (err error) {
	if !personal.ValidMandateID(mandateID) || revision == 0 || revision > nativeTodoReminderMaxRevision {
		return ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return e
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if !nativeTodoReminderWaitSlotAbsent(root, nativeTodoReminderWaitCheckName(mandateID, revision)) ||
		!nativePersonalRootCurrent(root, path, canonical, info) {
		return ErrTaskConflict
	}
	if background == nil {
		if !nativeTodoReminderBackgroundSlotsAbsent(root, mandateID, revision) {
			return ErrTaskConflict
		}
	} else if background.launch.Grant.MandateID != mandateID || background.launch.Grant.Revision != revision || background.VerifyAgainst(root, canonical) != nil {
		return ErrTaskConflict
	}
	if !nativePersonalRootCurrent(root, path, canonical, info) {
		return ErrStateCorrupt
	}
	return ctx.Err()
}

type nativeTodoReminderWaitHandle struct {
	mu                                                  sync.Mutex
	path, canonical                                     string
	root, dir                                           *os.Root
	rootInfo, dirInfo, ownerInfo, grantInfo, intentInfo os.FileInfo
	owner                                               *lock.Lock
	background                                          *nativeTodoReminderBackgroundLaunchHandle // borrowed exact child consume; child owns Close
	grant                                               nativeTodoReminderWaitGrant
	grantBytes, intentBytes                             []byte
	intent                                              *nativeTodoReminderWaitIntent
	closed, poisoned, finished                          bool
}

// The foreground wait owns only a dedicated owner lease. The original
// mandate's lock is acquired briefly for reserve/check intent preflight.
func (h *nativeTodoReminderWaitHandle) currentLocked() bool {
	if h == nil || h.closed || h.poisoned || h.owner == nil ||
		!nativePersonalRootCurrent(h.root, h.path, h.canonical, h.rootInfo) ||
		!probeChildCurrent(h.root, h.dir, nativeTodoReminderWaitDirectory(h.grant.WaitID), h.dirInfo) {
		return false
	}
	owner, e := h.root.Lstat(nativeTodoReminderWaitOwnerName(h.grant.MandateID))
	return e == nil && nativeTodoReminderOwnLock(owner) && os.SameFile(owner, h.ownerInfo) &&
		(h.background == nil || h.background.VerifyAgainst(h.root, h.canonical) == nil)
}
func (h *nativeTodoReminderWaitHandle) verifyLocked() error {
	if !h.currentLocked() || h.finished || !nativeTodoReminderWaitGrantValid(h.grant, true) {
		return ErrStateCorrupt
	}
	raw, e := readAssistantProbeBytesPinned(h.dir, "start.json", h.grantInfo)
	expected, ce := checkpointBytes("start.json", h.grant)
	if e != nil || ce != nil || !bytes.Equal(raw, h.grantBytes) || !bytes.Equal(expected, raw) ||
		!nativeTodoReminderWaitSlotAbsent(h.dir, "final.json") {
		return ErrStateCorrupt
	}
	name := nativeTodoReminderWaitCheckName(h.grant.MandateID, h.grant.Revision)
	if h.intent == nil {
		if !nativeTodoReminderWaitSlotAbsent(h.root, name) {
			return ErrStateCorrupt
		}
	} else {
		b, e := readAssistantProbeBytesPinned(h.root, name, h.intentInfo)
		want, we := checkpointBytes(name, *h.intent)
		if e != nil || we != nil || !nativeTodoReminderWaitIntentValid(h.grant, *h.intent) || !bytes.Equal(h.intentBytes, b) || !bytes.Equal(want, b) {
			return ErrStateCorrupt
		}
	}
	if !h.currentLocked() {
		return ErrStateCorrupt
	}
	return nil
}
func (h *nativeTodoReminderWaitHandle) Verify() error {
	if h == nil {
		return ErrStateCorrupt
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.verifyLocked()
}

// Borrowed root belongs to the original check's independently acquired
// mandate lock; the actual side-effect path must share this live lease's root.
func (h *nativeTodoReminderWaitHandle) VerifyAgainst(root *os.Root, canonical string) error {
	if h == nil || root == nil {
		return ErrStateCorrupt
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.intent == nil || canonical != h.canonical || h.verifyLocked() != nil {
		return ErrStateCorrupt
	}
	info, e := root.Stat(".")
	if e != nil || !os.SameFile(info, h.rootInfo) || h.verifyLocked() != nil {
		return ErrStateCorrupt
	}
	return nil
}
func (h *nativeTodoReminderWaitHandle) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	h.closed = true
	var e error
	if h.owner != nil {
		e = errors.Join(e, h.owner.Release())
		h.owner = nil
	}
	if h.dir != nil {
		e = errors.Join(e, h.dir.Close())
	}
	if h.root != nil {
		e = errors.Join(e, h.root.Close())
	}
	return e
}

// Exact original mandate checkpoint and its private original lock remain
// independent of this wait. A short acquisition guards the registration or
// check intent; never retain it across sleep or invoke a nested check.
func (h *nativeTodoReminderWaitHandle) withOriginalLocked(clock func() time.Time, requireDue bool, run func(time.Time) error) (err error) {
	if clock == nil || run == nil {
		return ErrTaskConflict
	}
	name := nativeTodoReminderName(h.grant.MandateID)
	lp := name + ".lock"
	lockInfo, e := h.root.Lstat(lp)
	if e != nil || !nativeTodoReminderOwnLock(lockInfo) {
		return ErrStateCorrupt
	}
	lease, e := lock.AcquireExistingPinned(filepath.Join(h.path, lp), lockInfo)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	recordInfo, e := h.root.Lstat(name)
	if e != nil {
		return e
	}
	seed, e := nativeTodoSeed(filepath.Dir(h.path))
	if e != nil {
		return e
	}
	m, raw, e := readNativeTodoReminderPinned(h.root, h.canonical, seed.Agent, h.grant.MandateID, recordInfo)
	if e != nil {
		return e
	}
	d, e := nativeTodoReminderWaitCheckpointDigest(m)
	now := clock().UTC()
	phase := nativeTodoReminderPhase(m, now)
	if e != nil || d != h.grant.CheckpointDigest || m.State != "armed" || m.Revision != h.grant.Revision ||
		m.RecordID != h.grant.RecordID || m.ReminderID != h.grant.ReminderID || !m.DueAt.Equal(h.grant.DueAt) || !m.Until.Equal(h.grant.MandateUntil) ||
		(phase != "waiting" && phase != "due") || requireDue && phase != "due" || now.Before(h.grant.CreatedAt) || !now.Before(h.grant.Until) {
		return ErrTaskConflict
	}
	again, ae := readAssistantProbeBytesPinned(h.root, name, recordInfo)
	actualLock, le := h.root.Lstat(lp)
	if ae != nil || le != nil || !nativeTodoReminderOwnLock(actualLock) || !os.SameFile(lockInfo, actualLock) || !bytes.Equal(raw, again) ||
		!nativePersonalRootCurrent(h.root, h.path, h.canonical, h.rootInfo) {
		return ErrStateCorrupt
	}
	// Recheck absolute timing after the final pinned read.
	now = clock().UTC()
	if now.Before(h.grant.CreatedAt) || now.Before(m.UpdatedAt) || !now.Before(h.grant.Until) || !now.Before(m.Until) || requireDue && !now.After(m.DueAt) {
		return ErrTaskConflict
	}
	return run(now)
}

func reserveNativeTodoReminderWait(ctx context.Context, state string, g nativeTodoReminderWaitGrant, clock func() time.Time) (*nativeTodoReminderWaitHandle, error) {
	return reserveNativeTodoReminderWaitWithBackground(ctx, state, g, clock, nil)
}
func reserveNativeTodoReminderBackgroundWait(ctx context.Context, state string, g nativeTodoReminderWaitGrant, clock func() time.Time, background *nativeTodoReminderBackgroundLaunchHandle) (*nativeTodoReminderWaitHandle, error) {
	if background == nil || background.claimReserve(g) != nil {
		return nil, ErrTaskConflict
	}
	return reserveNativeTodoReminderWaitWithBackground(ctx, state, g, clock, background)
}

func reserveNativeTodoReminderWaitWithBackground(ctx context.Context, state string, g nativeTodoReminderWaitGrant, clock func() time.Time, background *nativeTodoReminderBackgroundLaunchHandle) (out *nativeTodoReminderWaitHandle, err error) {
	if clock == nil || !nativeTodoReminderWaitID.MatchString(g.WaitID) || !nativeTodoReminderWaitGrantValid(g, false) {
		return nil, ErrTaskConflict
	}
	now := clock().UTC()
	if ctx.Err() != nil || now.Before(g.CreatedAt) || !now.Before(g.ValidUntil) || !now.Before(g.Until) {
		return nil, ErrTaskConflict
	}
	path, e := assistantRoot(state)
	if e != nil {
		return nil, e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return nil, e
	}
	digest, e := nativeTodoReminderWaitRootDigest(canonical)
	if e != nil || g.RootDigest != digest {
		return nil, ErrTaskConflict
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return nil, e
	}
	h := &nativeTodoReminderWaitHandle{path: path, canonical: canonical, root: root, rootInfo: info, grant: g, background: background}
	defer func() {
		if err != nil {
			err = errors.Join(err, h.Close())
			out = nil
		}
	}()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	childName := nativeTodoReminderWaitDirectory(g.WaitID)
	checkName := nativeTodoReminderWaitCheckName(g.MandateID, g.Revision)
	if !current() || !nativeTodoReminderWaitSlotAbsent(root, childName) || !nativeTodoReminderWaitSlotAbsent(root, checkName) ||
		nativeTodoReminderBackgroundFence(root, canonical, g, background) != nil {
		return nil, ErrTaskConflict
	}
	// Read-only preflight before creating even the reusable owner lock.
	// Acquiring the original existing lock briefly ensures the reviewed
	// checkpoint is at least currently available. It is not retained.
	if e = h.withOriginalLocked(clock, false, func(time.Time) error {
		if e := nativeTodoReminderBackgroundFence(root, canonical, g, background); e != nil {
			return e
		}
		return ctx.Err()
	}); e != nil {
		return nil, e
	}
	ownerName := nativeTodoReminderWaitOwnerName(g.MandateID)
	ownerInfo, e := root.Lstat(ownerName)
	if errors.Is(e, os.ErrNotExist) {
		if e = writeResidentReceipt(root, ownerName, nil); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, e
		}
		ownerInfo, e = root.Lstat(ownerName)
	}
	if e != nil || !nativeTodoReminderOwnLock(ownerInfo) || !current() {
		return nil, ErrStateCorrupt
	}
	h.ownerInfo = ownerInfo
	h.owner, e = lock.AcquireExistingPinned(filepath.Join(path, ownerName), ownerInfo)
	if e != nil {
		return nil, e
	}
	ownerCurrent := func() bool {
		a, e := root.Lstat(ownerName)
		return e == nil && nativeTodoReminderOwnLock(a) && os.SameFile(a, ownerInfo) && current()
	}
	e = h.withOriginalLocked(clock, false, func(now time.Time) error {
		if ctx.Err() != nil || !now.Before(g.ValidUntil) || !ownerCurrent() ||
			!nativeTodoReminderWaitSlotAbsent(root, childName) || !nativeTodoReminderWaitSlotAbsent(root, checkName) ||
			nativeTodoReminderBackgroundFence(root, canonical, g, background) != nil {
			return ErrTaskConflict
		}
		h.grant.StartedAt = now
		if !nativeTodoReminderWaitGrantValid(h.grant, true) {
			return ErrTaskConflict
		}
		if e := root.Mkdir(childName, 0700); e != nil {
			return e
		}
		if e := syncAssistantProbeDir(root); e != nil {
			return e
		}
		var e error
		h.dir, h.dirInfo, e = openAssistantProbeChild(root, childName)
		if e != nil || !ownerCurrent() || !probeChildCurrent(root, h.dir, childName, h.dirInfo) {
			return ErrStateCorrupt
		}
		at := clock().UTC()
		if at.Before(h.grant.StartedAt) || !at.Before(g.ValidUntil) || !at.Before(g.Until) || ctx.Err() != nil ||
			nativeTodoReminderBackgroundFence(root, canonical, g, background) != nil {
			return ErrTaskConflict
		}
		h.grantBytes, e = writeAssistantProbeRecord(h.dir, "start.json", h.grant)
		if e != nil {
			return e
		}
		h.grantInfo, e = h.dir.Lstat("start.json")
		if e != nil {
			return e
		}
		return h.verifyLocked()
	})
	if e != nil {
		return nil, e
	}
	return h, nil
}

// The global deterministic intent is per original mandate and revision, not
// per fresh grant. An uncertain attempted wait thus cannot re-enter the
// original check under a newly reviewed wait grant with that same revision.
func (h *nativeTodoReminderWaitHandle) ClaimCheck(clock func() time.Time) (err error) {
	if h == nil || clock == nil {
		return ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.verifyLocked(); e != nil {
		return e
	}
	if h.intent != nil {
		return ErrTaskConflict
	}
	attemptedWrite := false
	defer func() {
		if err != nil && attemptedWrite {
			h.poisoned = true
		}
	}()
	err = h.withOriginalLocked(clock, true, func(now time.Time) error {
		if e := h.verifyLocked(); e != nil {
			return e
		}
		i := nativeTodoReminderWaitIntent{WaitID: h.grant.WaitID, MandateID: h.grant.MandateID, ReviewDigest: h.grant.ReviewDigest, RootDigest: h.grant.RootDigest, CheckpointDigest: h.grant.CheckpointDigest, Revision: h.grant.Revision, At: now}
		if !nativeTodoReminderWaitIntentValid(h.grant, i) {
			return ErrTaskConflict
		}
		if t := clock().UTC(); t.Before(now) || !t.Before(h.grant.Until) || !t.Before(h.grant.MandateUntil) {
			return ErrTaskConflict
		}
		name := nativeTodoReminderWaitCheckName(h.grant.MandateID, h.grant.Revision)
		attemptedWrite = true
		raw, e := writeAssistantProbeRecord(h.root, name, i)
		if e != nil {
			return e
		}
		info, e := h.root.Lstat(name)
		if e != nil {
			return e
		}
		h.intent, h.intentInfo, h.intentBytes = &i, info, raw
		return h.verifyLocked()
	})
	return err
}

// A successful attempt receipt must match the actual irreversible original
// checkpoint, independently of the App's callback projection. Observation
// of the current reminder partition remains the existing App read's job.
func (h *nativeTodoReminderWaitHandle) verifyAttemptFinalLocked(f nativeTodoReminderWaitFinal) error {
	if f.Result == nil {
		return ErrTaskConflict
	}
	seed, e := nativeTodoSeed(filepath.Dir(h.path))
	if e != nil {
		return e
	}
	name := nativeTodoReminderName(h.grant.MandateID)
	info, e := h.root.Lstat(name)
	if e != nil {
		return ErrStateCorrupt
	}
	c, raw, e := readNativeTodoReminderPinned(h.root, h.canonical, seed.Agent, h.grant.MandateID, info)
	if e != nil || c.State != "created" && c.State != "invalidated" || c.RecordID != h.grant.RecordID || c.ReminderID != h.grant.ReminderID || !c.DueAt.Equal(h.grant.DueAt) || !c.Until.Equal(h.grant.MandateUntil) ||
		h.intent == nil || c.UpdatedAt.Before(h.intent.At) {
		return ErrStateCorrupt
	}
	want := nativeTodoReminderView(c, f.EndedAt)
	want.ReminderObservation = f.Result.ReminderObservation
	if !reflect.DeepEqual(want, *f.Result) {
		return ErrTaskConflict
	}
	again, e := readAssistantProbeBytesPinned(h.root, name, info)
	if e != nil || !bytes.Equal(raw, again) || h.verifyLocked() != nil {
		return ErrStateCorrupt
	}
	return nil
}

func (h *nativeTodoReminderWaitHandle) Finish(f nativeTodoReminderWaitFinal) (err error) {
	if h == nil {
		return ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.verifyLocked(); e != nil {
		return e
	}
	if !nativeTodoReminderWaitFinalValid(h.grant, f) || f.CheckAttempted != (h.intent != nil) ||
		h.intent != nil && f.EndedAt.Before(h.intent.At) {
		return ErrTaskConflict
	}
	if f.CheckAttempted {
		if e := h.verifyAttemptFinalLocked(f); e != nil {
			return e
		}
	}
	h.finished = true // no retry if exclusive terminal receipt fails or is partial
	raw, e := writeAssistantProbeRecord(h.dir, "final.json", f)
	if e != nil {
		return e
	}
	info, e := h.dir.Lstat("final.json")
	if e != nil {
		return e
	}
	got, cold, e := readNativeTodoReminderWaitRecord[nativeTodoReminderWaitFinal](h.dir, "final.json", info)
	if e != nil || !nativeTodoReminderWaitFinalValid(h.grant, got) || !bytes.Equal(raw, cold) || !h.currentLocked() {
		return ErrStateCorrupt
	}
	return nil
}

// Completed historical waits do not need a live owner. Cold absence means
// only verified directory absence. A partial start or invalid owned intent is
// unknown; neither can be resumed by this read path.
func readNativeTodoReminderWait(ctx context.Context, state, id string) (g nativeTodoReminderWaitGrant, intent *nativeTodoReminderWaitIntent, final *nativeTodoReminderWaitFinal, found bool, err error) {
	if !nativeTodoReminderWaitID.MatchString(id) {
		return g, nil, nil, false, ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return g, nil, nil, false, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return g, nil, nil, false, e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return g, nil, nil, false, e
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		cur, ce := canonicalNativePersonalRoot(path)
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) && ce == nil && cur == canonical {
			return g, nil, nil, false, nil
		}
		return g, nil, nil, false, ErrStateCorrupt
	}
	if e != nil {
		return g, nil, nil, false, e
	}
	defer func() {
		err = errors.Join(err, root.Close())
		if err != nil {
			g = nativeTodoReminderWaitGrant{}
			intent = nil
			final = nil
		}
	}()
	name := nativeTodoReminderWaitDirectory(id)
	child, ci, e := openAssistantProbeChild(root, name)
	if errors.Is(e, os.ErrNotExist) && nativeTodoReminderWaitSlotAbsent(root, name) && nativePersonalRootCurrent(root, path, canonical, info) {
		return g, nil, nil, false, nil
	}
	found = true
	if e != nil {
		return g, nil, nil, true, ErrStateCorrupt
	}
	defer func() { err = errors.Join(err, child.Close()) }()
	current := func() bool {
		return nativePersonalRootCurrent(root, path, canonical, info) && probeChildCurrent(root, child, name, ci)
	}
	si, e := child.Lstat("start.json")
	if e != nil {
		return g, nil, nil, true, e
	}
	g, raw, e := readNativeTodoReminderWaitRecord[nativeTodoReminderWaitGrant](child, "start.json", si)
	rootDigest, de := nativeTodoReminderWaitRootDigest(canonical)
	if e != nil || de != nil || g.WaitID != id || g.RootDigest != rootDigest || !nativeTodoReminderWaitGrantValid(g, true) || !current() {
		return g, nil, nil, true, ErrStateCorrupt
	}
	global := nativeTodoReminderWaitCheckName(g.MandateID, g.Revision)
	ii, ie := root.Lstat(global)
	var intentRaw []byte
	if ie == nil {
		i, b, e := readNativeTodoReminderWaitRecord[nativeTodoReminderWaitIntent](root, global, ii)
		if e != nil || !nativeTodoReminderWaitID.MatchString(i.WaitID) || i.MandateID != g.MandateID || i.Revision != g.Revision ||
			i.RootDigest != g.RootDigest || i.CheckpointDigest != g.CheckpointDigest || !contract.ValidEvidenceDigest(i.ReviewDigest) || i.At.IsZero() {
			return g, nil, nil, true, ErrStateCorrupt
		}
		intentRaw = b
		if i.WaitID == id {
			if !nativeTodoReminderWaitIntentValid(g, i) {
				return g, nil, nil, true, ErrStateCorrupt
			}
			intent = &i
		}
	} else if !errors.Is(ie, os.ErrNotExist) {
		return g, nil, nil, true, ie
	}
	fi, fe := child.Lstat("final.json")
	var finalRaw []byte
	if fe == nil {
		f, b, e := readNativeTodoReminderWaitRecord[nativeTodoReminderWaitFinal](child, "final.json", fi)
		if e != nil || !nativeTodoReminderWaitFinalValid(g, f) || f.CheckAttempted != (intent != nil) || intent != nil && f.EndedAt.Before(intent.At) {
			return g, nil, nil, true, ErrStateCorrupt
		}
		final, finalRaw = &f, b
	} else if !errors.Is(fe, os.ErrNotExist) {
		return g, nil, nil, true, fe
	}
	reread, e := readAssistantProbeBytesPinned(child, "start.json", si)
	if e != nil || !bytes.Equal(reread, raw) || !current() {
		return g, nil, nil, true, ErrStateCorrupt
	}
	if ii != nil {
		b, e := readAssistantProbeBytesPinned(root, global, ii)
		if e != nil || !bytes.Equal(b, intentRaw) {
			return g, nil, nil, true, ErrStateCorrupt
		}
	} else if !nativeTodoReminderWaitSlotAbsent(root, global) {
		return g, nil, nil, true, ErrStateCorrupt
	}
	if fi != nil {
		b, e := readAssistantProbeBytesPinned(child, "final.json", fi)
		if e != nil || !bytes.Equal(b, finalRaw) {
			return g, nil, nil, true, ErrStateCorrupt
		}
	} else if !nativeTodoReminderWaitSlotAbsent(child, "final.json") {
		return g, nil, nil, true, ErrStateCorrupt
	}
	if !current() {
		return g, nil, nil, true, ErrStateCorrupt
	}
	return g, intent, final, true, ctx.Err()
}
