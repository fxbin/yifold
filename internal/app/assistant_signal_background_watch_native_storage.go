package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errNativeSignalBackgroundWatchLaunchUnconfirmed = errors.New("native signal background watch launch claim unconfirmed")

// Only opaque proof, exact coordinates, bounded times and count. The original
// source URL, match text, personal data and public response are never copied.
type nativeSignalBackgroundWatchGrant struct {
	WatchID, MandateID, ReviewDigest string
	Revision                         uint64
	DurationMinutes, MaxChecks       int
	CreatedAt, Until, ValidUntil     time.Time
}
type nativeSignalBackgroundWatchLaunch struct {
	Grant                                          nativeSignalBackgroundWatchGrant
	ReviewDigest, Mode, RootIdentity, LaunchDigest string
	LaunchedAt                                     time.Time
}
type nativeSignalBackgroundWatchConsume struct {
	WatchID, MandateID, ReviewDigest, RootIdentity, LaunchDigest string
	Revision                                                     uint64
	ConsumedAt                                                   time.Time
}

func nativeSignalBackgroundWatchGrantFromPlan(p NativeSignalWatchPreview) nativeSignalBackgroundWatchGrant {
	return nativeSignalBackgroundWatchGrant{WatchID: p.WatchID, MandateID: p.MandateID, ReviewDigest: p.ReviewDigest, Revision: p.Revision, DurationMinutes: p.DurationMinutes, MaxChecks: p.MaxChecks, CreatedAt: p.CreatedAt, Until: p.Until, ValidUntil: p.ValidUntil}
}
func nativeSignalBackgroundWatchGrantValid(g nativeSignalBackgroundWatchGrant) bool {
	return validNativeSignalWatch(NativeSignalWatchRequest{MandateID: g.MandateID, Revision: g.Revision, DurationMinutes: g.DurationMinutes, MaxChecks: g.MaxChecks}) && g.MaxChecks == 1 && nativeWatchIDPattern.MatchString(g.WatchID) && contract.ValidEvidenceDigest(g.ReviewDigest) && !g.CreatedAt.IsZero() && g.Until.After(g.CreatedAt) && !g.Until.After(g.CreatedAt.Add(time.Duration(g.DurationMinutes)*time.Minute)) && g.ValidUntil.Equal(minSignalBackgroundTime(g.CreatedAt.Add(5*time.Minute), g.Until))
}
func minSignalBackgroundTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
func nativeSignalBackgroundWatchLaunchName(id string) string {
	return "native-signal-watch-background-launch-" + id + ".json"
}
func nativeSignalBackgroundWatchConsumeName(id string) string {
	return "native-signal-watch-background-consume-" + id + ".json"
}
func nativeSignalBackgroundWatchSlotsAbsent(root *os.Root, id string) bool {
	return nativeWatchIDPattern.MatchString(id) && nativeTodoReminderWaitSlotAbsent(root, nativeSignalBackgroundWatchLaunchName(id)) && nativeTodoReminderWaitSlotAbsent(root, nativeSignalBackgroundWatchConsumeName(id))
}
func nativeSignalBackgroundWatchLaunchDigest(l nativeSignalBackgroundWatchLaunch) (string, error) {
	l.LaunchDigest = ""
	return canonicaljson.Fingerprint("yifold-native-signal-background-watch-launch-v1", l)
}
func nativeSignalBackgroundWatchLaunchValid(l nativeSignalBackgroundWatchLaunch) bool {
	g := l.Grant
	if !nativeSignalBackgroundWatchGrantValid(g) || l.Mode != nativeSignalBackgroundWatchMode || !contract.ValidEvidenceDigest(l.RootIdentity) || !contract.ValidEvidenceDigest(l.ReviewDigest) || !contract.ValidEvidenceDigest(l.LaunchDigest) || l.ReviewDigest == g.ReviewDigest || l.ReviewDigest == l.LaunchDigest || l.LaunchedAt.IsZero() || l.LaunchedAt.Before(g.CreatedAt) || !l.LaunchedAt.Before(g.ValidUntil) || !l.LaunchedAt.Before(g.Until) {
		return false
	}
	proof, e := nativeSignalBackgroundWatchReviewDigest(g)
	digest, de := nativeSignalBackgroundWatchLaunchDigest(l)
	return e == nil && de == nil && proof == l.ReviewDigest && digest == l.LaunchDigest
}
func nativeSignalBackgroundWatchConsumeValid(l nativeSignalBackgroundWatchLaunch, c nativeSignalBackgroundWatchConsume) bool {
	g := l.Grant
	return nativeSignalBackgroundWatchLaunchValid(l) && c.WatchID == g.WatchID && c.MandateID == g.MandateID && c.Revision == g.Revision && c.ReviewDigest == l.ReviewDigest && c.LaunchDigest == l.LaunchDigest && c.RootIdentity == l.RootIdentity && !c.ConsumedAt.IsZero() && !c.ConsumedAt.Before(l.LaunchedAt) && c.ConsumedAt.Before(g.ValidUntil) && c.ConsumedAt.Before(g.Until)
}
func nativeSignalBackgroundPrivateData(info os.FileInfo) bool {
	return detachedObservationFileInfo(info) && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

// Old foreground preview/cold uses ordinary existing root, not the detached
// platform gate. Any sibling, even a malformed/partial launch, consumes this
// exact deterministic mode slot and is never interpreted as foreground.
func nativeSignalWatchIsBackground(ctx context.Context, state, id string) (found bool, err error) {
	if ctx == nil || !nativeWatchIDPattern.MatchString(id) {
		return false, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return
	}
	path, e := assistantRoot(state)
	if e != nil {
		return false, e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return false, e
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		next, ne := canonicalNativePersonalRoot(path)
		if _, last := os.Lstat(path); errors.Is(last, os.ErrNotExist) && ne == nil && next == canonical {
			return false, ctx.Err()
		}
		return false, ErrStateCorrupt
	}
	if e != nil {
		return false, e
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if !nativePersonalRootCurrent(root, path, canonical, info) {
		return false, ErrStateCorrupt
	}
	for _, name := range []string{nativeSignalBackgroundWatchLaunchName(id), nativeSignalBackgroundWatchConsumeName(id)} {
		item, e := root.Lstat(name)
		if e == nil {
			found = true
			if !nativeTodoReminderBackgroundPrivateFile(item) {
				return true, ErrStateCorrupt
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return true, e
		}
	}
	if !nativePersonalRootCurrent(root, path, canonical, info) || !found && !nativeSignalBackgroundWatchSlotsAbsent(root, id) {
		return false, ErrStateCorrupt
	}
	return found, ctx.Err()
}
func nativeSignalWatchBackgroundSlotsAvailable(ctx context.Context, state, id string) error {
	found, e := nativeSignalWatchIsBackground(ctx, state, id)
	if e != nil {
		return e
	}
	if found {
		return ErrTaskConflict
	}
	return nil
}

// Both short claims use the same already-existing mandate -> explorer lock
// order as B21. Keep the exact locked preimage pinned and reconstruct the
// full inner plan, without persisting its source body or taking a long lease.
func withNativeSignalBackgroundWatchOriginal(ctx context.Context, state string, a *nativeTodoReminderBackgroundAnchor, g nativeSignalBackgroundWatchGrant, clock func() time.Time, run func(NativeSignalWatchPreview, func() (time.Time, error)) error) (err error) {
	if !nativeSignalBackgroundWatchGrantValid(g) || !a.current() || ctx.Err() != nil {
		return ErrTaskConflict
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return e
	}
	name := g.MandateID + ".json"
	lockNames := []string{name + ".lock", seed.name() + ".lock"}
	lockInfos := make([]os.FileInfo, len(lockNames))
	for i, n := range lockNames {
		lockInfos[i], e = a.root.Lstat(n)
		if e != nil || !nativeSignalBackgroundPrivateData(lockInfos[i]) || !nativeTrackLockInfo(lockInfos[i]) {
			return ErrStateCorrupt
		}
		lease, e := lock.AcquireExistingPinned(filepath.Join(a.path, n), lockInfos[i])
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, lease.Release()) }()
		if !a.current() || ctx.Err() != nil {
			return ErrStateCorrupt
		}
	}
	mi, e := a.root.Lstat(name)
	if e != nil || !nativeSignalBackgroundPrivateData(mi) {
		return ErrStateCorrupt
	}
	fi, e := a.root.Lstat(seed.name())
	if e != nil || !nativeSignalBackgroundPrivateData(fi) {
		return ErrStateCorrupt
	}
	m, e := nativeTrackCheckpoint(a.root, g.MandateID, mi)
	if e != nil || m.AgentDigest != seed.Agent {
		return ErrTaskConflict
	}
	f, e := readNativePersonalPinned(a.root, a.canonical, seed)
	if e != nil || f.absent || !adoptedDiscoveryInfoSame(fi, f.info) {
		return ErrStateCorrupt
	}
	q := NativeSignalWatchRequest{MandateID: g.MandateID, Revision: g.Revision, DurationMinutes: g.DurationMinutes, MaxChecks: 1}
	p, e := prepareNativeSignalWatch(a.canonical, m, f.file, f.baseDigest, q, g.CreatedAt, clock())
	if e != nil || !reflect.DeepEqual(nativeSignalBackgroundWatchGrantFromPlan(p), g) {
		return ErrTaskConflict
	}
	verify := func() (time.Time, error) {
		now := clock()
		if now.IsZero() || now.Before(g.CreatedAt) || !now.Before(g.ValidUntil) || !now.Before(g.Until) || ctx.Err() != nil || !a.current() {
			return time.Time{}, ErrTaskConflict
		}
		for i, n := range lockNames {
			li, e := a.root.Lstat(n)
			if e != nil || !nativeSignalBackgroundPrivateData(li) || !os.SameFile(li, lockInfos[i]) {
				return time.Time{}, ErrStateCorrupt
			}
		}
		latest, e := a.root.Lstat(name)
		if e != nil || !nativeSignalBackgroundPrivateData(latest) || !adoptedDiscoveryInfoSame(mi, latest) {
			return time.Time{}, ErrStateCorrupt
		}
		latestFile, e := a.root.Lstat(seed.name())
		if e != nil || !nativeSignalBackgroundPrivateData(latestFile) || !adoptedDiscoveryInfoSame(fi, latestFile) {
			return time.Time{}, ErrStateCorrupt
		}
		again, e := nativeTrackCheckpoint(a.root, g.MandateID, latest)
		if e != nil || !reflect.DeepEqual(again, m) {
			return time.Time{}, ErrStateCorrupt
		}
		after, e := readNativePersonalPinned(a.root, a.canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(f, after) || !nativeSignalBackgroundPrivateData(after.info) || !a.current() {
			return time.Time{}, ErrStateCorrupt
		}
		now = clock()
		againPlan, e := prepareNativeSignalWatch(a.canonical, again, after.file, after.baseDigest, q, g.CreatedAt, now)
		if e != nil || !reflect.DeepEqual(againPlan, p) || ctx.Err() != nil || !a.current() {
			return time.Time{}, ErrTaskConflict
		}
		// Last physical fence after the actual wall-clock sample.
		for i, n := range lockNames {
			li, e := a.root.Lstat(n)
			if e != nil || !nativeSignalBackgroundPrivateData(li) || !os.SameFile(li, lockInfos[i]) {
				return time.Time{}, ErrStateCorrupt
			}
		}
		lm, me := a.root.Lstat(name)
		lf, fe := a.root.Lstat(seed.name())
		if me != nil || fe != nil || !nativeSignalBackgroundPrivateData(lm) || !nativeSignalBackgroundPrivateData(lf) || !adoptedDiscoveryInfoSame(mi, lm) || !adoptedDiscoveryInfoSame(fi, lf) || !a.current() || ctx.Err() != nil {
			return time.Time{}, ErrStateCorrupt
		}
		return now, nil
	}
	if _, err = verify(); err != nil {
		return err
	}
	return run(p, verify)
}
func readNativeSignalBackgroundWatchLaunchPinned(a *nativeTodoReminderBackgroundAnchor, mandateID string, revision uint64, watchID string) (l nativeSignalBackgroundWatchLaunch, raw []byte, info os.FileInfo, err error) {
	l, raw, info, err = nativeTodoReminderBackgroundReadPinned[nativeSignalBackgroundWatchLaunch](a, nativeSignalBackgroundWatchLaunchName(watchID))
	if err != nil {
		return
	}
	expected, e := nativeSignalWatchID(a.canonical, mandateID, revision)
	if e != nil || expected != watchID || !nativeSignalBackgroundWatchLaunchValid(l) || l.Grant.WatchID != watchID || l.Grant.MandateID != mandateID || l.Grant.Revision != revision || l.RootIdentity != a.identity {
		return nativeSignalBackgroundWatchLaunch{}, nil, nil, ErrStateCorrupt
	}
	return
}
func reserveNativeSignalBackgroundWatchLaunch(ctx context.Context, state string, p NativeSignalWatchPreview, outer string, clock func() time.Time) (out nativeSignalBackgroundWatchLaunch, err error) {
	g := nativeSignalBackgroundWatchGrantFromPlan(p)
	if ctx == nil || clock == nil || !nativeSignalBackgroundWatchGrantValid(g) || !contract.ValidEvidenceDigest(outer) || outer == g.ReviewDigest {
		return out, ErrTaskConflict
	}
	proof, e := nativeSignalBackgroundWatchReviewDigest(g)
	if e != nil || proof != outer {
		return out, ErrTaskConflict
	}
	clock = nativeTodoReminderBackgroundClock(clock)
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil || absent {
		return out, ErrTaskConflict
	}
	attempted := false
	defer func() {
		err = errors.Join(err, a.close())
		if err != nil {
			out = nativeSignalBackgroundWatchLaunch{}
			if attempted {
				err = errors.Join(errNativeSignalBackgroundWatchLaunchUnconfirmed, err)
			}
		}
	}()
	err = withNativeSignalBackgroundWatchOriginal(ctx, state, a, g, clock, func(exact NativeSignalWatchPreview, verify func() (time.Time, error)) error {
		now, e := verify()
		if e != nil || !reflect.DeepEqual(exact, p) || !nativeSignalBackgroundWatchSlotsAbsent(a.root, g.WatchID) || !nativeTodoReminderWaitSlotAbsent(a.root, g.WatchID) {
			return ErrTaskConflict
		}
		l := nativeSignalBackgroundWatchLaunch{Grant: g, ReviewDigest: outer, Mode: nativeSignalBackgroundWatchMode, RootIdentity: a.identity, LaunchedAt: now}
		l.LaunchDigest, e = nativeSignalBackgroundWatchLaunchDigest(l)
		if e != nil || !nativeSignalBackgroundWatchLaunchValid(l) {
			return ErrTaskConflict
		}
		now, e = verify()
		if e != nil || now.Before(l.LaunchedAt) || !nativeSignalBackgroundWatchSlotsAbsent(a.root, g.WatchID) || !nativeTodoReminderWaitSlotAbsent(a.root, g.WatchID) {
			return ErrTaskConflict
		}
		attempted = true
		raw, e := writeAssistantProbeRecord(a.root, nativeSignalBackgroundWatchLaunchName(g.WatchID), l)
		if e != nil {
			return e
		}
		cold, b, _, e := readNativeSignalBackgroundWatchLaunchPinned(a, g.MandateID, g.Revision, g.WatchID)
		if e != nil || !reflect.DeepEqual(cold, l) || !bytes.Equal(b, raw) || !nativeTodoReminderWaitSlotAbsent(a.root, nativeSignalBackgroundWatchConsumeName(g.WatchID)) || !nativeTodoReminderWaitSlotAbsent(a.root, g.WatchID) {
			return ErrStateCorrupt
		}
		if _, e = verify(); e != nil {
			return e
		}
		out = cold
		return nil
	})
	return out, err
}

type nativeSignalBackgroundWatchLaunchHandle struct {
	mu                        sync.Mutex
	anchor                    *nativeTodoReminderBackgroundAnchor
	launch                    nativeSignalBackgroundWatchLaunch
	consume                   nativeSignalBackgroundWatchConsume
	launchInfo, consumeInfo   os.FileInfo
	launchBytes, consumeBytes []byte
	closed, reserveUsed       bool
}

func (h *nativeSignalBackgroundWatchLaunchHandle) verifyLocked(root *os.Root, canonical string) bool {
	if h == nil || h.closed || h.anchor == nil || root == nil || canonical != h.anchor.canonical || !nativeSignalBackgroundWatchConsumeValid(h.launch, h.consume) {
		return false
	}
	info, e := root.Stat(".")
	if e != nil || !os.SameFile(info, h.anchor.info) || nativeTodoReminderBackgroundPhysicalRoot(info) != h.launch.RootIdentity {
		return false
	}
	id := h.launch.Grant.WatchID
	return nativeTodoReminderBackgroundVerifyPinned(h.anchor, nativeSignalBackgroundWatchLaunchName(id), h.launchInfo, h.launchBytes) && nativeTodoReminderBackgroundVerifyPinned(h.anchor, nativeSignalBackgroundWatchConsumeName(id), h.consumeInfo, h.consumeBytes)
}
func (h *nativeSignalBackgroundWatchLaunchHandle) VerifyAgainst(root *os.Root, canonical string) error {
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
func (h *nativeSignalBackgroundWatchLaunchHandle) claimReserve(g nativeSignalBackgroundWatchGrant) error {
	if h == nil {
		return ErrTaskConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.reserveUsed || h.anchor == nil || !reflect.DeepEqual(h.launch.Grant, g) || !h.verifyLocked(h.anchor.root, h.anchor.canonical) {
		return ErrTaskConflict
	}
	h.reserveUsed = true
	return nil
}
func (h *nativeSignalBackgroundWatchLaunchHandle) Close() error {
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
func nativeSignalBackgroundWatchFence(root *os.Root, canonical string, p NativeSignalWatchPreview, h *nativeSignalBackgroundWatchLaunchHandle) error {
	if h == nil {
		if !nativeSignalBackgroundWatchSlotsAbsent(root, p.WatchID) {
			return ErrTaskConflict
		}
		return nil
	}
	if !reflect.DeepEqual(h.launch.Grant, nativeSignalBackgroundWatchGrantFromPlan(p)) {
		return ErrTaskConflict
	}
	return h.VerifyAgainst(root, canonical)
}
func consumeNativeSignalBackgroundWatchLaunch(ctx context.Context, state, mandateID string, revision uint64, watchID, outer, launchDigest string, clock func() time.Time) (out *nativeSignalBackgroundWatchLaunchHandle, err error) {
	if ctx == nil || clock == nil || !validNativeTrackAction(mandateID, revision) || !nativeWatchIDPattern.MatchString(watchID) || !contract.ValidEvidenceDigest(outer) || !contract.ValidEvidenceDigest(launchDigest) {
		return nil, ErrTaskConflict
	}
	clock = nativeTodoReminderBackgroundClock(clock)
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil || absent {
		return nil, ErrTaskConflict
	}
	defer func() {
		if out == nil {
			err = errors.Join(err, a.close())
		}
	}()
	l, raw, li, e := readNativeSignalBackgroundWatchLaunchPinned(a, mandateID, revision, watchID)
	if e != nil || l.ReviewDigest != outer || l.LaunchDigest != launchDigest {
		return nil, ErrTaskConflict
	}
	g := l.Grant
	ln, cn := nativeSignalBackgroundWatchLaunchName(watchID), nativeSignalBackgroundWatchConsumeName(watchID)
	var c nativeSignalBackgroundWatchConsume
	var cb []byte
	var ci os.FileInfo
	err = withNativeSignalBackgroundWatchOriginal(ctx, state, a, g, clock, func(_ NativeSignalWatchPreview, verify func() (time.Time, error)) error {
		now, e := verify()
		if e != nil || now.Before(l.LaunchedAt) || !nativeTodoReminderBackgroundVerifyPinned(a, ln, li, raw) || !nativeTodoReminderWaitSlotAbsent(a.root, cn) || !nativeTodoReminderWaitSlotAbsent(a.root, watchID) {
			return ErrTaskConflict
		}
		c = nativeSignalBackgroundWatchConsume{WatchID: watchID, MandateID: mandateID, Revision: revision, ReviewDigest: outer, LaunchDigest: launchDigest, RootIdentity: a.identity, ConsumedAt: now}
		if !nativeSignalBackgroundWatchConsumeValid(l, c) {
			return ErrTaskConflict
		}
		now, e = verify()
		if e != nil || now.Before(c.ConsumedAt) || !nativeTodoReminderBackgroundVerifyPinned(a, ln, li, raw) || !nativeTodoReminderWaitSlotAbsent(a.root, cn) || !nativeTodoReminderWaitSlotAbsent(a.root, watchID) {
			return ErrTaskConflict
		}
		cb, e = writeAssistantProbeRecord(a.root, cn, c)
		if e != nil {
			return e
		}
		cold, b, i, e := nativeTodoReminderBackgroundReadPinned[nativeSignalBackgroundWatchConsume](a, cn)
		if e != nil || !reflect.DeepEqual(cold, c) || !bytes.Equal(b, cb) || !nativeTodoReminderBackgroundVerifyPinned(a, ln, li, raw) || !nativeTodoReminderWaitSlotAbsent(a.root, watchID) {
			return ErrStateCorrupt
		}
		ci = i
		_, e = verify()
		return e
	})
	if err != nil {
		return nil, err
	}
	h := &nativeSignalBackgroundWatchLaunchHandle{anchor: a, launch: l, consume: c, launchInfo: li, consumeInfo: ci, launchBytes: raw, consumeBytes: cb}
	if h.VerifyAgainst(a.root, a.canonical) != nil {
		return nil, ErrStateCorrupt
	}
	return h, nil
}
func readNativeSignalBackgroundWatchLaunch(ctx context.Context, state, mandateID string, rev uint64, watchID string) (nativeSignalBackgroundWatchLaunch, bool, bool, error) {
	l, f, c, _, e := readNativeSignalBackgroundWatchClaim(ctx, state, mandateID, rev, watchID, false)
	return l, f, c, e
}
func readNativeSignalBackgroundWatchStatus(ctx context.Context, state, mandateID string, rev uint64, watchID string) (nativeSignalBackgroundWatchLaunch, bool, bool, NativeSignalWatchView, error) {
	return readNativeSignalBackgroundWatchClaim(ctx, state, mandateID, rev, watchID, true)
}
func readNativeSignalBackgroundWatchClaim(ctx context.Context, state, mandateID string, rev uint64, watchID string, includeWatch bool) (out nativeSignalBackgroundWatchLaunch, found, consumed bool, view NativeSignalWatchView, err error) {
	if ctx == nil || !validNativeTrackAction(mandateID, rev) || !nativeWatchIDPattern.MatchString(watchID) {
		return out, false, false, view, ErrTaskConflict
	}
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil {
		return out, false, false, view, e
	}
	if absent {
		return out, false, false, view, nil
	}
	defer func() {
		err = errors.Join(err, a.close())
		if err != nil {
			out = nativeSignalBackgroundWatchLaunch{}
			consumed = false
			view = NativeSignalWatchView{}
		}
	}()
	expected, e := nativeSignalWatchID(a.canonical, mandateID, rev)
	if e != nil || expected != watchID {
		return out, false, false, view, ErrTaskConflict
	}
	ln, cn := nativeSignalBackgroundWatchLaunchName(watchID), nativeSignalBackgroundWatchConsumeName(watchID)
	l, raw, li, e := readNativeSignalBackgroundWatchLaunchPinned(a, mandateID, rev, watchID)
	if errors.Is(e, os.ErrNotExist) {
		if nativeSignalBackgroundWatchSlotsAbsent(a.root, watchID) && a.current() {
			marked, me := nativeSignalBackgroundWatchOrphanMarked(a, watchID)
			if me == nil && !marked && nativeSignalBackgroundWatchSlotsAbsent(a.root, watchID) {
				return out, false, false, view, ctx.Err()
			}
		}
		return out, true, false, view, ErrStateCorrupt
	}
	found = true
	if e != nil {
		return out, true, false, view, e
	}
	c, cb, ci, e := nativeTodoReminderBackgroundReadPinned[nativeSignalBackgroundWatchConsume](a, cn)
	if errors.Is(e, os.ErrNotExist) {
		if !nativeTodoReminderWaitSlotAbsent(a.root, cn) {
			return out, true, false, view, ErrStateCorrupt
		}
	} else if e != nil || !nativeSignalBackgroundWatchConsumeValid(l, c) {
		return out, true, false, view, ErrStateCorrupt
	} else {
		consumed = true
	}
	if includeWatch {
		if !consumed && !nativeTodoReminderWaitSlotAbsent(a.root, watchID) {
			return out, true, false, view, ErrStateCorrupt
		}
		view, e = readNativeSignalBackgroundWatchInnerPinned(ctx, a, watchID)
		if e != nil {
			return out, true, false, view, e
		}
		if !consumed && view.Status != "not_found" {
			return out, true, false, view, ErrStateCorrupt
		}
	}
	if !nativeTodoReminderBackgroundVerifyPinned(a, ln, li, raw) || consumed && !nativeTodoReminderBackgroundVerifyPinned(a, cn, ci, cb) || !consumed && !nativeTodoReminderWaitSlotAbsent(a.root, cn) || !a.current() {
		return out, true, false, view, ErrStateCorrupt
	}
	return l, true, consumed, view, ctx.Err()
}

// A new detached one-check cold read is stricter than the legacy general
// B21 reader: at most these four exact files, private regular same-owner
// single-link metadata, canonical reader between two pinned byte/identity
// snapshots. No historical file is repaired or created on ambiguity.
type nativeSignalBackgroundWatchInnerFile struct {
	info os.FileInfo
	raw  []byte
}

func nativeSignalBackgroundWatchInnerSnapshot(dir *os.Root) (map[string]nativeSignalBackgroundWatchInnerFile, error) {
	allowed := map[string]bool{"start.json": true, watchIntentName(1): true, watchResultName(1): true, "final.json": true}
	f, e := dir.Open(".")
	if e != nil {
		return nil, e
	}
	names, re := f.Readdirnames(5)
	ce := f.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil || len(names) > 4 {
		return nil, ErrStateCorrupt
	}
	out := make(map[string]nativeSignalBackgroundWatchInnerFile, len(names))
	for _, name := range names {
		if !allowed[name] {
			return nil, ErrStateCorrupt
		}
		if _, seen := out[name]; seen {
			return nil, ErrStateCorrupt
		}
		info, e := dir.Lstat(name)
		if e != nil || !nativeTodoReminderBackgroundPrivateFile(info) {
			return nil, ErrStateCorrupt
		}
		raw, e := readAssistantProbeBytesPinned(dir, name, info)
		last, le := dir.Lstat(name)
		if e != nil || le != nil || !nativeTodoReminderBackgroundPrivateFile(last) || !adoptedDiscoveryInfoSame(info, last) {
			return nil, ErrStateCorrupt
		}
		out[name] = nativeSignalBackgroundWatchInnerFile{info, raw}
	}
	for name := range allowed {
		if _, found := out[name]; !found && !nativeTodoReminderWaitSlotAbsent(dir, name) {
			return nil, ErrStateCorrupt
		}
	}
	return out, nil
}
func nativeSignalBackgroundWatchInnerSame(before, after map[string]nativeSignalBackgroundWatchInnerFile) bool {
	if len(before) != len(after) {
		return false
	}
	for name, old := range before {
		next, ok := after[name]
		if !ok || !adoptedDiscoveryInfoSame(old.info, next.info) || !bytes.Equal(old.raw, next.raw) {
			return false
		}
	}
	return true
}
func readNativeSignalBackgroundWatchInnerPinned(ctx context.Context, a *nativeTodoReminderBackgroundAnchor, id string) (out NativeSignalWatchView, err error) {
	if !a.current() || ctx.Err() != nil {
		return out, ErrStateCorrupt
	}
	info, e := a.root.Lstat(id)
	if errors.Is(e, os.ErrNotExist) {
		if nativeTodoReminderWaitSlotAbsent(a.root, id) && a.current() {
			return NativeSignalWatchView{WatchID: id, Status: "not_found"}, ctx.Err()
		}
		return out, ErrStateCorrupt
	}
	if e != nil || !detachedObservationDirectoryInfo(info) || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return out, ErrStateCorrupt
	}
	dir, di, e := openAssistantProbeChild(a.root, id)
	if e != nil {
		return out, e
	}
	defer func() {
		err = errors.Join(err, dir.Close())
		if err != nil {
			out = NativeSignalWatchView{}
		}
	}()
	current := func() bool {
		return a.current() && detachedObservationDirectoryInfo(di) && os.SameFile(info, di) && probeChildCurrent(a.root, dir, id, di)
	}
	if !current() {
		return out, ErrStateCorrupt
	}
	before, e := nativeSignalBackgroundWatchInnerSnapshot(dir)
	if e != nil || !current() {
		return out, ErrStateCorrupt
	}
	v, e := readNativeSignalWatchPinnedForMode(ctx, a.root, a.path, a.canonical, a.info, id, di, nativeSignalBackgroundWatchMode)
	if e != nil || v.Status == "not_found" || !current() {
		return out, ErrStateCorrupt
	}
	after, e := nativeSignalBackgroundWatchInnerSnapshot(dir)
	if e != nil || !nativeSignalBackgroundWatchInnerSame(before, after) || !current() || ctx.Err() != nil {
		return out, ErrStateCorrupt
	}
	return v, nil
}

// When both sibling paths disappear, an actual marked start is durable
// evidence of an ambiguous background claim, not absence. A known ordinary
// start remains ordinary; an unverified existing directory is not absence.
func nativeSignalBackgroundWatchOrphanMarked(a *nativeTodoReminderBackgroundAnchor, id string) (marked bool, err error) {
	if !a.current() {
		return false, ErrStateCorrupt
	}
	info, e := a.root.Lstat(id)
	if errors.Is(e, os.ErrNotExist) {
		if nativeTodoReminderWaitSlotAbsent(a.root, id) && a.current() {
			return false, nil
		}
		return false, ErrStateCorrupt
	}
	if e != nil || !detachedObservationDirectoryInfo(info) || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false, ErrStateCorrupt
	}
	dir, di, e := openAssistantProbeChild(a.root, id)
	if e != nil {
		return false, e
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	current := func() bool { return a.current() && os.SameFile(info, di) && probeChildCurrent(a.root, dir, id, di) }
	if !current() {
		return false, ErrStateCorrupt
	}
	ci, e := dir.Lstat("start.json")
	if e != nil || !nativeTodoReminderBackgroundPrivateFile(ci) {
		return false, ErrStateCorrupt
	}
	c, raw, e := readNativeTodoReminderWaitRecord[nativeWatchClaim](dir, "start.json", ci)
	if e != nil || !nativeWatchClaimValid(c, a.canonical, id) || !current() {
		return false, ErrStateCorrupt
	}
	again, e := readAssistantProbeBytesPinned(dir, "start.json", ci)
	last, le := dir.Lstat("start.json")
	if e != nil || le != nil || !nativeTodoReminderBackgroundPrivateFile(last) || !adoptedDiscoveryInfoSame(ci, last) || !bytes.Equal(raw, again) || !current() {
		return false, ErrStateCorrupt
	}
	return c.Mode == nativeSignalBackgroundWatchMode, nil
}
