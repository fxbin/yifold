// Explicit global background launch-history metadata index. Watch IDs are
// deterministic hashes, so filtering per mandate before reading the stored
// metadata is impossible. Never open original mandate, source, inner watch
// directory or result body, never create or mutate any state.
package app

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
)

type nativeSignalBackgroundHistoryCandidate struct {
	id                      string
	slots                   nativeWatchHistoryBackgroundSlots
	launchInfo, consumeInfo os.FileInfo
}
type nativeSignalBackgroundHistoryObservation struct {
	launch    nativeSignalBackgroundWatchLaunch
	candidate nativeSignalBackgroundHistoryCandidate
	verify    func() bool
}

func nativeSignalBackgroundHistoryNames(a *nativeTodoReminderBackgroundAnchor) ([]string, bool, error) {
	if !a.current() {
		return nil, false, ErrStateCorrupt
	}
	dir, e := a.root.Open(".")
	if e != nil {
		return nil, false, e
	}
	names, re := dir.Readdirnames(nativeTodoReminderHistoryRootLimit + 1)
	ce := dir.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil || !a.current() {
		return nil, false, ErrStateCorrupt
	}
	if len(names) > nativeTodoReminderHistoryRootLimit {
		return nil, true, nil
	}
	names = slices.DeleteFunc(names, func(name string) bool {
		n := strings.ToLower(name)
		return !strings.HasPrefix(n, "native-signal-watch-background-launch-") && !strings.HasPrefix(n, "native-signal-watch-background-consume-")
	})
	slices.Sort(names)
	return names, false, nil
}
func observeNativeSignalBackgroundWatchHistory(a *nativeTodoReminderBackgroundAnchor, c nativeSignalBackgroundHistoryCandidate) (ob nativeSignalBackgroundHistoryObservation, gap string) {
	if c.slots.alias || !c.slots.launch || !nativeTodoReminderBackgroundPrivateFile(c.launchInfo) || c.slots.consume && !nativeTodoReminderBackgroundPrivateFile(c.consumeInfo) {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	if !a.current() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	ln, cn := nativeSignalBackgroundWatchLaunchName(c.id), nativeSignalBackgroundWatchConsumeName(c.id)
	l, raw, info, e := nativeTodoReminderBackgroundReadPinned[nativeSignalBackgroundWatchLaunch](a, ln)
	if e != nil || !adoptedDiscoveryInfoSame(info, c.launchInfo) || !nativeSignalBackgroundWatchLaunchValid(l) || l.Grant.WatchID != c.id || l.RootIdentity != a.identity {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	want, e := nativeSignalWatchID(a.canonical, l.Grant.MandateID, l.Grant.Revision)
	if e != nil || want != c.id {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	var ci os.FileInfo
	var cb []byte
	if c.slots.consume {
		claim, b, i, e := nativeTodoReminderBackgroundReadPinned[nativeSignalBackgroundWatchConsume](a, cn)
		if e != nil || !adoptedDiscoveryInfoSame(i, c.consumeInfo) || !nativeSignalBackgroundWatchConsumeValid(l, claim) {
			return ob, nativeTodoReminderHistoryGapCandidate
		}
		ci, cb = i, b
	} else if !nativeTodoReminderWaitSlotAbsent(a.root, cn) {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	verify := func() bool {
		if !nativeTodoReminderBackgroundVerifyPinned(a, ln, info, raw) {
			return false
		}
		if c.slots.consume {
			if !nativeTodoReminderBackgroundVerifyPinned(a, cn, ci, cb) {
				return false
			}
		} else if !nativeTodoReminderWaitSlotAbsent(a.root, cn) {
			return false
		}
		return a.current()
	}
	if !verify() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	return nativeSignalBackgroundHistoryObservation{launch: l, candidate: c, verify: verify}, ""
}

func listNativeSignalBackgroundWatchHistory(ctx context.Context, state string) ([]nativeSignalBackgroundWatchLaunch, string, []string, error) {
	return listNativeSignalBackgroundWatchHistoryIndex(ctx, state, observeNativeSignalBackgroundWatchHistory)
}
func listNativeSignalBackgroundWatchHistoryIndex(ctx context.Context, state string, observe func(*nativeTodoReminderBackgroundAnchor, nativeSignalBackgroundHistoryCandidate) (nativeSignalBackgroundHistoryObservation, string)) (rows []nativeSignalBackgroundWatchLaunch, coverage string, gaps []string, err error) {
	unavailable := func(gap string) ([]nativeSignalBackgroundWatchLaunch, string, []string, error) {
		return []nativeSignalBackgroundWatchLaunch{}, "unavailable", []string{gap}, nil
	}
	if ctx == nil || observe == nil {
		return nil, "", nil, ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return nil, "", nil, e
	}
	a, absent, e := openNativeTodoReminderBackgroundRoot(ctx, state)
	if e != nil {
		if ce := ctx.Err(); ce != nil {
			return nil, "", nil, ce
		}
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if absent {
		return []nativeSignalBackgroundWatchLaunch{}, "complete", []string{}, ctx.Err()
	}
	defer func() {
		if a.close() != nil && err == nil {
			rows, coverage, gaps, err = unavailable(nativeTodoReminderHistoryGapRoot)
		}
	}()
	names, over, e := nativeSignalBackgroundHistoryNames(a)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	rows = []nativeSignalBackgroundWatchLaunch{}
	coverage = "complete"
	gaps = []string{}
	partial := func(gap string) {
		coverage = "partial"
		if !slices.Contains(gaps, gap) {
			gaps = append(gaps, gap)
		}
	}
	slots, malformed := nativeWatchHistoryBackgroundNames(names)
	if malformed {
		partial(nativeTodoReminderHistoryGapCandidate)
	}
	candidates := make([]nativeSignalBackgroundHistoryCandidate, 0, len(slots))
	for id, slot := range slots {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		c := nativeSignalBackgroundHistoryCandidate{id: id, slots: slot}
		if !slot.alias && slot.launch {
			info, e := a.root.Lstat(nativeSignalBackgroundWatchLaunchName(id))
			if e == nil && nativeTodoReminderBackgroundPrivateFile(info) {
				c.launchInfo = info
			}
		}
		if !slot.alias && slot.consume {
			info, e := a.root.Lstat(nativeSignalBackgroundWatchConsumeName(id))
			if e == nil && nativeTodoReminderBackgroundPrivateFile(info) {
				c.consumeInfo = info
			}
		}
		if c.launchInfo == nil || slot.consume && c.consumeInfo == nil {
			partial(nativeTodoReminderHistoryGapCandidate)
		}
		candidates = append(candidates, c)
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if (a.launchInfo == nil) != (b.launchInfo == nil) {
			return a.launchInfo != nil
		}
		if a.launchInfo != nil && !a.launchInfo.ModTime().Equal(b.launchInfo.ModTime()) {
			return a.launchInfo.ModTime().After(b.launchInfo.ModTime())
		}
		return a.id < b.id
	})
	if len(candidates) > nativeTodoReminderHistoryCandidateLimit {
		candidates = candidates[:nativeTodoReminderHistoryCandidateLimit]
		partial(nativeTodoReminderHistoryGapCandidateLimit)
	}
	observations := make([]nativeSignalBackgroundHistoryObservation, 0, len(candidates))
	for _, c := range candidates {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !a.current() {
			return unavailable(nativeTodoReminderHistoryGapRoot)
		}
		ob, gap := observe(a, c)
		if gap != "" {
			partial(gap)
			continue
		}
		observations = append(observations, ob)
	}
	again, over, e := nativeSignalBackgroundHistoryNames(a)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	if !slices.Equal(names, again) {
		partial(nativeTodoReminderHistoryGapChanged)
	}
	againSlots, _ := nativeWatchHistoryBackgroundNames(again)
	verified := make([]nativeSignalBackgroundHistoryObservation, 0, len(observations))
	for _, ob := range observations {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if againSlots[ob.candidate.id] != ob.candidate.slots || ob.verify == nil || !ob.verify() {
			partial(nativeTodoReminderHistoryGapChanged)
			continue
		}
		verified = append(verified, ob)
	}
	latest, over, e := nativeSignalBackgroundHistoryNames(a)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	if !slices.Equal(names, latest) {
		partial(nativeTodoReminderHistoryGapChanged)
	}
	latestSlots, _ := nativeWatchHistoryBackgroundNames(latest)
	for _, ob := range verified {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if latestSlots[ob.candidate.id] != ob.candidate.slots || !ob.verify() {
			partial(nativeTodoReminderHistoryGapChanged)
			continue
		}
		rows = append(rows, ob.launch)
	}
	// Stable output independent of directory enumeration and map order. The
	// application sorts actual LaunchedAt, imposes the 24 display cap and emits
	// only minimal coordinates; mtime above was merely a truncation heuristic.
	if !a.current() {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	slices.Sort(gaps)
	return rows, coverage, gaps, ctx.Err()
}
