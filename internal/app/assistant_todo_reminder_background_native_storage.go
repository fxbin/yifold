// [INPUT]: 原提醒授权/修订、独立后台审阅摘要、原等待编号和物理根。
// [OUTPUT]: 一次性后台启动意图、一次性子进程领取、精确冷读事实。
// [POS]: 不创建进程，不运行提醒，不读取凭据；未知不清槽/重派。
package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errNativeTodoReminderBackgroundLaunchUnconfirmed = errors.New("native reminder background launch claim unconfirmed")

// The inner B30 grant is unchanged: the new explicit outer proof is bound
// to background mode. LaunchedAt is a durable permission-consumption fact,
// not evidence that any process has actually started.
type nativeTodoReminderBackgroundLaunch struct {
	Grant                                          nativeTodoReminderWaitGrant
	ReviewDigest, Mode, RootIdentity, LaunchDigest string
	LaunchedAt                                     time.Time
}
type nativeTodoReminderBackgroundConsume struct {
	MandateID, WaitID, ReviewDigest, LaunchDigest, RootIdentity string
	Revision                                                    uint64
	ConsumedAt                                                  time.Time
}

func nativeTodoReminderBackgroundLaunchName(id string, rev uint64) string {
	return fmt.Sprintf("native-todo-reminder-background-launch-%s-r%d.json", id, rev)
}
func nativeTodoReminderBackgroundConsumeName(id string, rev uint64) string {
	return fmt.Sprintf("native-todo-reminder-background-consume-%s-r%d.json", id, rev)
}
func nativeTodoReminderBackgroundCoordinates(id string, rev uint64) bool {
	return personal.ValidMandateID(id) && rev > 0 && rev <= nativeTodoReminderMaxRevision-2
}
func nativeTodoReminderBackgroundLaunchDigest(l nativeTodoReminderBackgroundLaunch) (string, error) {
	l.LaunchDigest = ""
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-background-launch-v1", l)
}
func nativeTodoReminderBackgroundLaunchValid(l nativeTodoReminderBackgroundLaunch) bool {
	g := l.Grant
	if l.Mode != nativeTodoReminderBackgroundMode || !contract.ValidEvidenceDigest(l.RootIdentity) || !nativeTodoReminderWaitGrantValid(g, false) ||
		!contract.ValidEvidenceDigest(l.ReviewDigest) || !contract.ValidEvidenceDigest(l.LaunchDigest) ||
		l.ReviewDigest == g.ReviewDigest || l.ReviewDigest == l.LaunchDigest || l.LaunchedAt.IsZero() ||
		l.LaunchedAt.Before(g.CreatedAt) || !l.LaunchedAt.Before(g.ValidUntil) || !l.LaunchedAt.Before(g.Until) {
		return false
	}
	proof, e := nativeTodoReminderBackgroundReviewDigest(g)
	digest, de := nativeTodoReminderBackgroundLaunchDigest(l)
	return e == nil && de == nil && proof == l.ReviewDigest && digest == l.LaunchDigest
}
func nativeTodoReminderBackgroundConsumeValid(l nativeTodoReminderBackgroundLaunch, c nativeTodoReminderBackgroundConsume) bool {
	g := l.Grant
	return nativeTodoReminderBackgroundLaunchValid(l) && c.MandateID == g.MandateID && c.WaitID == g.WaitID && c.Revision == g.Revision &&
		c.ReviewDigest == l.ReviewDigest && c.LaunchDigest == l.LaunchDigest && c.RootIdentity == l.RootIdentity &&
		!c.ConsumedAt.IsZero() && !c.ConsumedAt.Before(l.LaunchedAt) && c.ConsumedAt.Before(g.ValidUntil) && c.ConsumedAt.Before(g.Until)
}
func nativeTodoReminderBackgroundSlotsAbsent(root *os.Root, id string, rev uint64) bool {
	return personal.ValidMandateID(id) && rev > 0 && rev <= nativeTodoReminderMaxRevision && nativeTodoReminderWaitSlotAbsent(root, nativeTodoReminderBackgroundLaunchName(id, rev)) &&
		nativeTodoReminderWaitSlotAbsent(root, nativeTodoReminderBackgroundConsumeName(id, rev))
}
func nativeTodoReminderBackgroundPrivateFile(info os.FileInfo) bool {
	return detachedObservationFileInfo(info) && probePrivateFile(info, assistantProbeReceiptLimit) &&
		info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

func nativeTodoReminderBackgroundPhysicalRoot(info os.FileInfo) string {
	physical := assistantUserSetupDirectoryIdentity(info, true)
	if physical == "" {
		return ""
	}
	digest, e := canonicaljson.Fingerprint("yifold-native-todo-reminder-background-root-identity-v1", physical)
	if e != nil || !contract.ValidEvidenceDigest(digest) {
		return ""
	}
	return digest
}

type nativeTodoReminderBackgroundAnchor struct {
	path, canonical, identity string
	root                      *os.Root
	info                      os.FileInfo
}

func (a *nativeTodoReminderBackgroundAnchor) current() bool {
	if a == nil || a.root == nil || a.info == nil || a.identity == "" || !nativePersonalRootCurrent(a.root, a.path, a.canonical, a.info) {
		return false
	}
	p, pe := os.Lstat(a.path)
	r, re := a.root.Stat(".")
	return pe == nil && re == nil && nativeTodoReminderBackgroundPhysicalRoot(p) == a.identity && nativeTodoReminderBackgroundPhysicalRoot(r) == a.identity
}
func (a *nativeTodoReminderBackgroundAnchor) close() error {
	if a == nil || a.root == nil {
		return nil
	}
	return a.root.Close()
}
func openNativeTodoReminderBackgroundRoot(ctx context.Context, state string) (a *nativeTodoReminderBackgroundAnchor, absent bool, err error) {
	if ctx == nil || !detachedTaskParallelObservationPlatform() {
		return nil, false, ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return nil, false, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return nil, false, e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return nil, false, e
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		cur, ce := canonicalNativePersonalRoot(path)
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) && ce == nil && cur == canonical {
			return nil, true, nil
		}
		return nil, false, ErrStateCorrupt
	}
	if e != nil {
		return nil, false, e
	}
	a = &nativeTodoReminderBackgroundAnchor{path: path, canonical: canonical, root: root, info: info, identity: nativeTodoReminderBackgroundPhysicalRoot(info)}
	if !a.current() {
		_ = a.close()
		return nil, false, ErrStateCorrupt
	}
	return a, false, nil
}
func (a *nativeTodoReminderBackgroundAnchor) originalLocked(g nativeTodoReminderWaitGrant, clock func() time.Time, run func(time.Time) error) error {
	// The original B30 lock/read contract does not need an owner or wait
	// directory for this short checkpoint verification. The temporary
	// holder borrows the anchored root; it never closes or creates it.
	h := &nativeTodoReminderWaitHandle{path: a.path, canonical: a.canonical, root: a.root, rootInfo: a.info, grant: g}
	return h.withOriginalLocked(clock, false, run)
}
func nativeTodoReminderBackgroundClock(clock func() time.Time) func() time.Time {
	var last time.Time
	regressed := false
	return func() time.Time {
		now := clock().UTC()
		if now.IsZero() || (!last.IsZero() && now.Before(last)) {
			regressed = true
		}
		if regressed {
			return time.Time{}
		}
		last = now
		return now
	}
}

func nativeTodoReminderBackgroundReadPinned[T any](a *nativeTodoReminderBackgroundAnchor, name string) (out T, raw []byte, info os.FileInfo, err error) {
	fail := func(e error) (T, []byte, os.FileInfo, error) { var zero T; return zero, nil, nil, e }
	if !a.current() {
		return fail(ErrStateCorrupt)
	}
	info, e := a.root.Lstat(name)
	if e != nil {
		return fail(e)
	}
	if !nativeTodoReminderBackgroundPrivateFile(info) {
		return fail(ErrStateCorrupt)
	}
	out, raw, e = readNativeTodoReminderWaitRecord[T](a.root, name, info)
	last, le := a.root.Lstat(name)
	if e != nil || le != nil || !nativeTodoReminderBackgroundPrivateFile(last) || !adoptedDiscoveryInfoSame(info, last) || !a.current() {
		return fail(ErrStateCorrupt)
	}
	return out, raw, info, nil
}
func nativeTodoReminderBackgroundVerifyPinned(a *nativeTodoReminderBackgroundAnchor, name string, info os.FileInfo, raw []byte) bool {
	if !a.current() || !nativeTodoReminderBackgroundPrivateFile(info) {
		return false
	}
	actual, e := a.root.Lstat(name)
	if e != nil || !nativeTodoReminderBackgroundPrivateFile(actual) || !adoptedDiscoveryInfoSame(info, actual) {
		return false
	}
	got, e := readAssistantProbeBytesPinned(a.root, name, info)
	last, le := a.root.Lstat(name)
	return e == nil && le == nil && nativeTodoReminderBackgroundPrivateFile(last) && adoptedDiscoveryInfoSame(info, last) &&
		bytes.Equal(got, raw) && a.current()
}

func (a *nativeTodoReminderBackgroundAnchor) readLaunch(id string, rev uint64, waitID string) (l nativeTodoReminderBackgroundLaunch, raw []byte, info os.FileInfo, err error) {
	l, raw, info, err = nativeTodoReminderBackgroundReadPinned[nativeTodoReminderBackgroundLaunch](a, nativeTodoReminderBackgroundLaunchName(id, rev))
	if err != nil {
		return l, nil, nil, err
	}
	rootDigest, e := nativeTodoReminderWaitRootDigest(a.canonical)
	if e != nil || !nativeTodoReminderBackgroundLaunchValid(l) || l.Grant.MandateID != id || l.Grant.Revision != rev ||
		l.Grant.WaitID != waitID || l.Grant.RootDigest != rootDigest || l.RootIdentity != a.identity {
		return nativeTodoReminderBackgroundLaunch{}, nil, nil, ErrStateCorrupt
	}
	return l, raw, info, nil
}

// Claim before *any* process launch. There is one permanent slot per
// original mandate/revision, not one per proposed random wait ID. Neither
// an unknown launch nor a different new wait ID can replace it.
func reserveNativeTodoReminderBackgroundLaunch(ctx context.Context, state string, g nativeTodoReminderWaitGrant, outer string, clock func() time.Time) (out nativeTodoReminderBackgroundLaunch, err error) {
	if ctx == nil || clock == nil || !nativeTodoReminderWaitGrantValid(g, false) || !nativeTodoReminderBackgroundCoordinates(g.MandateID, g.Revision) ||
		!contract.ValidEvidenceDigest(outer) || outer == g.ReviewDigest {
		return out, ErrTaskConflict
	}
	proof, e := nativeTodoReminderBackgroundReviewDigest(g)
	if e != nil || proof != outer {
		return out, ErrTaskConflict
	}
	clock = nativeTodoReminderBackgroundClock(clock)
	at := clock()
	if ctx.Err() != nil || at.Before(g.CreatedAt) || !at.Before(g.ValidUntil) || !at.Before(g.Until) {
		return out, ErrTaskConflict
	}
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil || absent {
		return out, ErrTaskConflict
	}
	attempted := false
	defer func() {
		err = errors.Join(err, a.close())
		if err != nil {
			out = nativeTodoReminderBackgroundLaunch{}
			if attempted {
				err = errors.Join(errNativeTodoReminderBackgroundLaunchUnconfirmed, err)
			}
		}
	}()
	d, e := nativeTodoReminderWaitRootDigest(a.canonical)
	if e != nil || d != g.RootDigest {
		return out, ErrTaskConflict
	}
	err = a.originalLocked(g, clock, func(now time.Time) (e error) {
		if ctx.Err() != nil || !a.current() || !now.Before(g.ValidUntil) ||
			!nativeTodoReminderBackgroundSlotsAbsent(a.root, g.MandateID, g.Revision) ||
			!nativeTodoReminderWaitSlotAbsent(a.root, nativeTodoReminderWaitDirectory(g.WaitID)) ||
			!nativeTodoReminderWaitSlotAbsent(a.root, nativeTodoReminderWaitCheckName(g.MandateID, g.Revision)) {
			return ErrTaskConflict
		}
		ownerName := nativeTodoReminderWaitOwnerName(g.MandateID)
		ownerInfo, oe := a.root.Lstat(ownerName)
		var owner *lock.Lock
		if oe == nil {
			if !nativeTodoReminderOwnLock(ownerInfo) {
				return ErrStateCorrupt
			}
			// Nonblocking probe under the existing original mandate lock.
			// Never wait for a foreground owner or create its lock here.
			owner, oe = lock.AcquireExistingPinned(filepath.Join(a.path, ownerName), ownerInfo)
			if oe != nil {
				return oe
			}
			defer func() { e = errors.Join(e, owner.Release()) }()
		} else if !errors.Is(oe, os.ErrNotExist) {
			return oe
		}
		ownerCurrent := func() bool {
			if owner == nil {
				return nativeTodoReminderWaitSlotAbsent(a.root, ownerName)
			}
			actual, e := a.root.Lstat(ownerName)
			return e == nil && nativeTodoReminderOwnLock(actual) && os.SameFile(actual, ownerInfo)
		}
		now = clock()
		if ctx.Err() != nil || now.Before(g.CreatedAt) || !now.Before(g.ValidUntil) || !now.Before(g.Until) ||
			!a.current() || !ownerCurrent() || !nativeTodoReminderBackgroundSlotsAbsent(a.root, g.MandateID, g.Revision) ||
			!nativeTodoReminderWaitSlotAbsent(a.root, nativeTodoReminderWaitDirectory(g.WaitID)) ||
			!nativeTodoReminderWaitSlotAbsent(a.root, nativeTodoReminderWaitCheckName(g.MandateID, g.Revision)) {
			return ErrTaskConflict
		}
		l := nativeTodoReminderBackgroundLaunch{Grant: g, ReviewDigest: outer, Mode: nativeTodoReminderBackgroundMode, RootIdentity: a.identity, LaunchedAt: now}
		l.LaunchDigest, e = nativeTodoReminderBackgroundLaunchDigest(l)
		if e != nil || !nativeTodoReminderBackgroundLaunchValid(l) {
			return ErrTaskConflict
		}
		name := nativeTodoReminderBackgroundLaunchName(g.MandateID, g.Revision)
		latest := clock()
		if latest.Before(l.LaunchedAt) || !latest.Before(g.ValidUntil) || !latest.Before(g.Until) || ctx.Err() != nil || !a.current() || !ownerCurrent() {
			return ErrTaskConflict
		}
		attempted = true
		raw, e := writeAssistantProbeRecord(a.root, name, l)
		if e != nil {
			return e
		}
		cold, actual, _, e := a.readLaunch(g.MandateID, g.Revision, g.WaitID)
		if e != nil || !reflect.DeepEqual(cold, l) || !bytes.Equal(actual, raw) || !a.current() ||
			!nativeTodoReminderWaitSlotAbsent(a.root, nativeTodoReminderBackgroundConsumeName(g.MandateID, g.Revision)) || ctx.Err() != nil {
			return ErrStateCorrupt
		}
		latest = clock()
		if latest.Before(l.LaunchedAt) || !latest.Before(g.ValidUntil) || !latest.Before(g.Until) || ctx.Err() != nil {
			return ErrStateCorrupt
		}
		out = cold
		return nil
	})
	return out, err
}

type nativeTodoReminderBackgroundLaunchHandle struct {
	mu                        sync.Mutex
	anchor                    *nativeTodoReminderBackgroundAnchor
	launch                    nativeTodoReminderBackgroundLaunch
	consume                   nativeTodoReminderBackgroundConsume
	launchInfo, consumeInfo   os.FileInfo
	launchBytes, consumeBytes []byte
	closed, reserveUsed       bool
}

func (h *nativeTodoReminderBackgroundLaunchHandle) verifyLocked(root *os.Root, canonical string) bool {
	if h == nil || h.closed || h.anchor == nil || root == nil || canonical != h.anchor.canonical || !nativeTodoReminderBackgroundConsumeValid(h.launch, h.consume) {
		return false
	}
	info, e := root.Stat(".")
	if e != nil || !os.SameFile(info, h.anchor.info) || nativeTodoReminderBackgroundPhysicalRoot(info) != h.launch.RootIdentity {
		return false
	}
	g := h.launch.Grant
	return nativeTodoReminderBackgroundVerifyPinned(h.anchor, nativeTodoReminderBackgroundLaunchName(g.MandateID, g.Revision), h.launchInfo, h.launchBytes) &&
		nativeTodoReminderBackgroundVerifyPinned(h.anchor, nativeTodoReminderBackgroundConsumeName(g.MandateID, g.Revision), h.consumeInfo, h.consumeBytes)
}
func (h *nativeTodoReminderBackgroundLaunchHandle) VerifyAgainst(root *os.Root, canonical string) error {
	if h == nil {
		return ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.verifyLocked(root, canonical) {
		return ErrStateCorrupt
	}
	return nil
}

// The in-process handle is also one-use. A failed reserve after consumption
// is unknown and cannot be retried even by retaining this private handle.
func (h *nativeTodoReminderBackgroundLaunchHandle) claimReserve(g nativeTodoReminderWaitGrant) error {
	if h == nil {
		return ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.reserveUsed || h.anchor == nil || !reflect.DeepEqual(g, h.launch.Grant) ||
		!h.verifyLocked(h.anchor.root, h.anchor.canonical) {
		return ErrTaskConflict
	}
	h.reserveUsed = true
	return nil
}

func (h *nativeTodoReminderBackgroundLaunchHandle) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	h.closed = true
	return h.anchor.close()
}

// The exact child entry consumes a separate one-use record *before* acquiring
// the existing B30 owner. A parent crash with a launch slot but no child,
// or a child crash after this slot, is not retry authority.
func consumeNativeTodoReminderBackgroundLaunch(ctx context.Context, state, mandateID string, revision uint64, waitID, outer, launchDigest string, clock func() time.Time) (out *nativeTodoReminderBackgroundLaunchHandle, err error) {
	if ctx == nil || clock == nil || !nativeTodoReminderBackgroundCoordinates(mandateID, revision) || !nativeTodoReminderWaitID.MatchString(waitID) ||
		!contract.ValidEvidenceDigest(outer) || !contract.ValidEvidenceDigest(launchDigest) {
		return nil, ErrTaskConflict
	}
	clock = nativeTodoReminderBackgroundClock(clock)
	at := clock()
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil || absent {
		return nil, ErrTaskConflict
	}
	defer func() {
		if out == nil {
			err = errors.Join(err, a.close())
		}
	}()
	l, raw, li, e := a.readLaunch(mandateID, revision, waitID)
	if e != nil || l.ReviewDigest != outer || l.LaunchDigest != launchDigest || at.Before(l.LaunchedAt) || !at.Before(l.Grant.ValidUntil) || !at.Before(l.Grant.Until) {
		return nil, ErrTaskConflict
	}
	g := l.Grant
	launchName, consumeName := nativeTodoReminderBackgroundLaunchName(mandateID, revision), nativeTodoReminderBackgroundConsumeName(mandateID, revision)
	var c nativeTodoReminderBackgroundConsume
	var ci os.FileInfo
	var cRaw []byte
	err = a.originalLocked(g, clock, func(now time.Time) error {
		if ctx.Err() != nil || now.Before(l.LaunchedAt) || !now.Before(g.ValidUntil) || !nativeTodoReminderBackgroundVerifyPinned(a, launchName, li, raw) ||
			!nativeTodoReminderWaitSlotAbsent(a.root, consumeName) || !nativeTodoReminderWaitSlotAbsent(a.root, nativeTodoReminderWaitDirectory(waitID)) ||
			!nativeTodoReminderWaitSlotAbsent(a.root, nativeTodoReminderWaitCheckName(mandateID, revision)) {
			return ErrTaskConflict
		}
		c = nativeTodoReminderBackgroundConsume{MandateID: mandateID, WaitID: waitID, ReviewDigest: outer, LaunchDigest: launchDigest, RootIdentity: a.identity, Revision: revision, ConsumedAt: now}
		if !nativeTodoReminderBackgroundConsumeValid(l, c) {
			return ErrTaskConflict
		}
		latest := clock()
		if latest.Before(c.ConsumedAt) || !latest.Before(g.ValidUntil) || !latest.Before(g.Until) || ctx.Err() != nil ||
			!nativeTodoReminderBackgroundVerifyPinned(a, launchName, li, raw) {
			return ErrTaskConflict
		}
		var e error
		cRaw, e = writeAssistantProbeRecord(a.root, consumeName, c)
		if e != nil {
			return e
		}
		cold, actual, info, e := nativeTodoReminderBackgroundReadPinned[nativeTodoReminderBackgroundConsume](a, consumeName)
		if e != nil || !reflect.DeepEqual(cold, c) || !bytes.Equal(actual, cRaw) || !nativeTodoReminderBackgroundVerifyPinned(a, launchName, li, raw) || ctx.Err() != nil {
			return ErrStateCorrupt
		}
		latest = clock()
		if latest.Before(c.ConsumedAt) || !latest.Before(g.ValidUntil) || !latest.Before(g.Until) || ctx.Err() != nil {
			return ErrTaskConflict
		}
		ci = info
		return nil
	})
	if err != nil {
		return nil, err
	}
	h := &nativeTodoReminderBackgroundLaunchHandle{anchor: a, launch: l, consume: c, launchInfo: li, consumeInfo: ci, launchBytes: raw, consumeBytes: cRaw}
	if h.VerifyAgainst(a.root, a.canonical) != nil {
		return nil, ErrStateCorrupt
	}
	return h, nil
}

// Cold read reports durable claims for the exact requested triple. A slot
// belonging to another wait ID, partial record, root drift or orphaned
// consumption is unknown, not an empty available slot or live process.
func readNativeTodoReminderBackgroundLaunch(ctx context.Context, state, mandateID string, revision uint64, waitID string) (out nativeTodoReminderBackgroundLaunch, found, consumed bool, err error) {
	if ctx == nil || !nativeTodoReminderBackgroundCoordinates(mandateID, revision) || !nativeTodoReminderWaitID.MatchString(waitID) {
		return out, false, false, ErrTaskConflict
	}
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil {
		return out, false, false, e
	}
	if absent {
		return out, false, false, nil
	}
	defer func() {
		err = errors.Join(err, a.close())
		if err != nil {
			out = nativeTodoReminderBackgroundLaunch{}
			consumed = false
		}
	}()
	launchName, consumeName := nativeTodoReminderBackgroundLaunchName(mandateID, revision), nativeTodoReminderBackgroundConsumeName(mandateID, revision)
	l, raw, li, e := a.readLaunch(mandateID, revision, waitID)
	if errors.Is(e, os.ErrNotExist) {
		if nativeTodoReminderBackgroundSlotsAbsent(a.root, mandateID, revision) && a.current() {
			return out, false, false, ctx.Err()
		}
		return out, true, false, ErrStateCorrupt
	}
	found = true
	if e != nil {
		return out, true, false, e
	}
	c, cRaw, ci, e := nativeTodoReminderBackgroundReadPinned[nativeTodoReminderBackgroundConsume](a, consumeName)
	if errors.Is(e, os.ErrNotExist) {
		if !nativeTodoReminderWaitSlotAbsent(a.root, consumeName) {
			return out, true, false, ErrStateCorrupt
		}
	} else if e != nil || !nativeTodoReminderBackgroundConsumeValid(l, c) {
		return out, true, false, ErrStateCorrupt
	} else {
		consumed = true
	}
	if !nativeTodoReminderBackgroundVerifyPinned(a, launchName, li, raw) ||
		consumed && !nativeTodoReminderBackgroundVerifyPinned(a, consumeName, ci, cRaw) ||
		!consumed && !nativeTodoReminderWaitSlotAbsent(a.root, consumeName) || !a.current() {
		return out, true, false, ErrStateCorrupt
	}
	return l, true, consumed, ctx.Err()
}

// The child must use its exact consumed handle in the same pinned root.
// Foreground may not reuse ANY wait ID for this original revision after a
// background slot exists, even if the launch result is unknown.
func nativeTodoReminderBackgroundFence(root *os.Root, canonical string, g nativeTodoReminderWaitGrant, h *nativeTodoReminderBackgroundLaunchHandle) error {
	if h == nil {
		if !nativeTodoReminderBackgroundSlotsAbsent(root, g.MandateID, g.Revision) {
			return ErrTaskConflict
		}
		return nil
	}
	g.StartedAt = time.Time{}
	if !reflect.DeepEqual(h.launch.Grant, g) {
		return ErrTaskConflict
	}
	return h.VerifyAgainst(root, canonical)
}

// Existing B30 public single-wait cold read must never expose the private
// background inner proof. A verified background slot for another wait ID
// is unrelated to a prior foreground at that revision; malformed/orphan
// slots or a mismatched same ID are not evidence of foreground origin.
func nativeTodoReminderWaitIsBackground(ctx context.Context, state string, g nativeTodoReminderWaitGrant) (isBackground bool, err error) {
	if ctx == nil || !nativeTodoReminderWaitGrantValid(g, true) {
		return false, ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return false, e
	}
	// Preserve the existing foreground reader on unsupported platforms when
	// both background slots are genuinely absent. Imported/unknown slots are
	// not interpreted as foreground and are not read with weaker metadata.
	if !detachedTaskParallelObservationPlatform() {
		path, e := assistantRoot(state)
		if e != nil {
			return false, e
		}
		canonical, e := canonicalNativePersonalRoot(path)
		if e != nil {
			return false, e
		}
		root, info, e := openAssistantProbeRoot(path)
		if e != nil {
			return false, e
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		if !nativeTodoReminderBackgroundSlotsAbsent(root, g.MandateID, g.Revision) || !nativePersonalRootCurrent(root, path, canonical, info) {
			return false, ErrStateCorrupt
		}
		return false, ctx.Err()
	}
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil || absent {
		return false, ErrStateCorrupt
	}
	defer func() {
		err = errors.Join(err, a.close())
		if err != nil {
			isBackground = false
		}
	}()
	name := nativeTodoReminderBackgroundLaunchName(g.MandateID, g.Revision)
	l, raw, li, e := nativeTodoReminderBackgroundReadPinned[nativeTodoReminderBackgroundLaunch](a, name)
	if errors.Is(e, os.ErrNotExist) {
		if nativeTodoReminderBackgroundSlotsAbsent(a.root, g.MandateID, g.Revision) && a.current() {
			return false, ctx.Err()
		}
		return false, ErrStateCorrupt
	}
	rootDigest, de := nativeTodoReminderWaitRootDigest(a.canonical)
	if e != nil || de != nil || !nativeTodoReminderBackgroundLaunchValid(l) || l.Grant.MandateID != g.MandateID || l.Grant.Revision != g.Revision ||
		l.RootIdentity != a.identity || l.Grant.RootDigest != rootDigest {
		return false, ErrStateCorrupt
	}
	consumeName := nativeTodoReminderBackgroundConsumeName(g.MandateID, g.Revision)
	c, cRaw, ci, e := nativeTodoReminderBackgroundReadPinned[nativeTodoReminderBackgroundConsume](a, consumeName)
	consumed := false
	if errors.Is(e, os.ErrNotExist) {
		if !nativeTodoReminderWaitSlotAbsent(a.root, consumeName) {
			return false, ErrStateCorrupt
		}
	} else if e != nil || !nativeTodoReminderBackgroundConsumeValid(l, c) {
		return false, ErrStateCorrupt
	} else {
		consumed = true
	}
	if !nativeTodoReminderBackgroundVerifyPinned(a, name, li, raw) ||
		consumed && !nativeTodoReminderBackgroundVerifyPinned(a, consumeName, ci, cRaw) ||
		!consumed && !nativeTodoReminderWaitSlotAbsent(a.root, consumeName) || !a.current() {
		return false, ErrStateCorrupt
	}
	if l.Grant.WaitID != g.WaitID {
		return false, ctx.Err()
	}
	normal := g
	normal.StartedAt = time.Time{}
	if !consumed || !reflect.DeepEqual(normal, l.Grant) || g.StartedAt.Before(c.ConsumedAt) {
		return false, ErrStateCorrupt
	}
	return true, ctx.Err()
}
