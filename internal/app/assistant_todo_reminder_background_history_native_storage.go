// [INPUT]: 一个明确选择的原提醒委托编号、固定本机助手状态根。
// [OUTPUT]: 有界已核后台启动索引及覆盖缺口，包括尚无内层等待的启动领取。
// [POS]: 只读所选原委托的launch/consume，不读正文、内层等待、所有者或终态。
package app

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

type nativeTodoReminderBackgroundHistoryCandidate struct {
	revision                uint64
	launchName, consumeName string
	hasLaunch, hasConsume   bool
	info                    os.FileInfo
}
type nativeTodoReminderBackgroundHistoryObservation struct {
	launch    nativeTodoReminderBackgroundLaunch
	candidate nativeTodoReminderBackgroundHistoryCandidate
	verify    func() bool
}

func nativeTodoReminderBackgroundHistoryPrefixes(id string) (string, string) {
	return "native-todo-reminder-background-launch-" + id + "-r", "native-todo-reminder-background-consume-" + id + "-r"
}

// Only one explicit mandate prefix is scanned. Case-folded aliases are
// relevant to coverage, never accepted as literal coordinates. No bodies
// of another mandate or ordinary entries are opened.
func nativeTodoReminderBackgroundHistoryNames(a *nativeTodoReminderBackgroundAnchor, id string) ([]string, bool, error) {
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
	lp, cp := nativeTodoReminderBackgroundHistoryPrefixes(id)
	lp, cp = strings.ToLower(lp), strings.ToLower(cp)
	names = slices.DeleteFunc(names, func(name string) bool {
		fold := strings.ToLower(name)
		return !strings.HasPrefix(fold, lp) && !strings.HasPrefix(fold, cp)
	})
	slices.Sort(names)
	return names, false, nil
}
func nativeTodoReminderBackgroundHistoryCoordinate(id, name string) (rev uint64, consume, ok bool) {
	lp, cp := nativeTodoReminderBackgroundHistoryPrefixes(id)
	suffix, has := strings.CutPrefix(name, lp)
	if !has {
		suffix, has = strings.CutPrefix(name, cp)
		consume = true
	}
	if !has {
		return 0, false, false
	}
	raw, has := strings.CutSuffix(suffix, ".json")
	if !has {
		return 0, false, false
	}
	rev, e := strconv.ParseUint(raw, 10, 64)
	if e != nil || !nativeTodoReminderBackgroundCoordinates(id, rev) {
		return 0, false, false
	}
	expected := nativeTodoReminderBackgroundLaunchName(id, rev)
	if consume {
		expected = nativeTodoReminderBackgroundConsumeName(id, rev)
	}
	return rev, consume, name == expected
}
func nativeTodoReminderBackgroundHistoryNameSet(names []string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}
func (c nativeTodoReminderBackgroundHistoryCandidate) namesMatch(names map[string]bool) bool {
	return names[c.launchName] == c.hasLaunch && names[c.consumeName] == c.hasConsume
}

// Read the exact selected launch and, if a literal matching consume exists,
// verify it too. No need to read the original currently-mutated mandate or
// the old child start/final. An unconsumed launch is still a durable fact.
func observeNativeTodoReminderBackgroundHistory(a *nativeTodoReminderBackgroundAnchor, id string, c nativeTodoReminderBackgroundHistoryCandidate) (ob nativeTodoReminderBackgroundHistoryObservation, gap string) {
	if !c.hasLaunch || !nativeTodoReminderBackgroundPrivateFile(c.info) {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	if !a.current() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	l, raw, info, e := nativeTodoReminderBackgroundReadPinned[nativeTodoReminderBackgroundLaunch](a, c.launchName)
	digest, de := nativeTodoReminderWaitRootDigest(a.canonical)
	if e != nil || de != nil || !adoptedDiscoveryInfoSame(info, c.info) || !nativeTodoReminderBackgroundLaunchValid(l) ||
		l.Grant.MandateID != id || l.Grant.Revision != c.revision || l.Grant.RootDigest != digest || l.RootIdentity != a.identity {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	var cInfo os.FileInfo
	var cRaw []byte
	if c.hasConsume {
		claim, b, i, e := nativeTodoReminderBackgroundReadPinned[nativeTodoReminderBackgroundConsume](a, c.consumeName)
		if e != nil || !nativeTodoReminderBackgroundConsumeValid(l, claim) {
			return ob, nativeTodoReminderHistoryGapCandidate
		}
		cInfo, cRaw = i, b
	} else if !nativeTodoReminderWaitSlotAbsent(a.root, c.consumeName) {
		// Alias or new consume appeared after name observation: never infer
		// complete unconsumed state from an unverified actual slot.
		return ob, nativeTodoReminderHistoryGapChanged
	}
	verify := func() bool {
		if !nativeTodoReminderBackgroundVerifyPinned(a, c.launchName, info, raw) {
			return false
		}
		if c.hasConsume {
			if !nativeTodoReminderBackgroundVerifyPinned(a, c.consumeName, cInfo, cRaw) {
				return false
			}
		} else if !nativeTodoReminderWaitSlotAbsent(a.root, c.consumeName) {
			return false
		}
		return a.current()
	}
	if !verify() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	return nativeTodoReminderBackgroundHistoryObservation{launch: l, candidate: c, verify: verify}, ""
}

func listNativeTodoReminderBackgroundWaitHistory(ctx context.Context, state, mandateID string) ([]nativeTodoReminderBackgroundLaunch, string, []string, error) {
	return listNativeTodoReminderBackgroundWaitHistoryIndex(ctx, state, mandateID, observeNativeTodoReminderBackgroundHistory)
}

// Same finite history coverage discipline as B31, with exact selected
// revision filenames rather than global random wait directories.
func listNativeTodoReminderBackgroundWaitHistoryIndex(ctx context.Context, state, id string, observe func(*nativeTodoReminderBackgroundAnchor, string, nativeTodoReminderBackgroundHistoryCandidate) (nativeTodoReminderBackgroundHistoryObservation, string)) (rows []nativeTodoReminderBackgroundLaunch, coverage string, gaps []string, err error) {
	unavailable := func(gap string) ([]nativeTodoReminderBackgroundLaunch, string, []string, error) {
		return []nativeTodoReminderBackgroundLaunch{}, "unavailable", []string{gap}, nil
	}
	if ctx == nil || !personal.ValidMandateID(id) || observe == nil {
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
		return []nativeTodoReminderBackgroundLaunch{}, "complete", []string{}, ctx.Err()
	}
	defer func() {
		if a.close() != nil && err == nil {
			rows, coverage, gaps, err = unavailable(nativeTodoReminderHistoryGapRoot)
		}
	}()
	names, over, e := nativeTodoReminderBackgroundHistoryNames(a, id)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	rows = []nativeTodoReminderBackgroundLaunch{}
	coverage = "complete"
	gaps = []string{}
	partial := func(gap string) {
		coverage = "partial"
		if !slices.Contains(gaps, gap) {
			gaps = append(gaps, gap)
		}
	}
	byRevision := map[uint64]nativeTodoReminderBackgroundHistoryCandidate{}
	for _, name := range names {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		rev, consume, ok := nativeTodoReminderBackgroundHistoryCoordinate(id, name)
		if !ok {
			partial(nativeTodoReminderHistoryGapCandidate)
			continue
		}
		c := byRevision[rev]
		c.revision = rev
		c.launchName = nativeTodoReminderBackgroundLaunchName(id, rev)
		c.consumeName = nativeTodoReminderBackgroundConsumeName(id, rev)
		if consume {
			c.hasConsume = true
		} else {
			c.hasLaunch = true
		}
		byRevision[rev] = c
	}
	candidates := make([]nativeTodoReminderBackgroundHistoryCandidate, 0, len(byRevision))
	for _, c := range byRevision {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if c.hasLaunch {
			info, e := a.root.Lstat(c.launchName)
			if e == nil && nativeTodoReminderBackgroundPrivateFile(info) {
				c.info = info
			}
		}
		if c.info == nil {
			partial(nativeTodoReminderHistoryGapCandidate)
		}
		candidates = append(candidates, c)
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if (a.info == nil) != (b.info == nil) {
			return a.info != nil
		}
		if a.info != nil && !a.info.ModTime().Equal(b.info.ModTime()) {
			return a.info.ModTime().After(b.info.ModTime())
		}
		return a.revision < b.revision
	})
	if len(candidates) > nativeTodoReminderHistoryCandidateLimit {
		candidates = candidates[:nativeTodoReminderHistoryCandidateLimit]
		partial(nativeTodoReminderHistoryGapCandidateLimit)
	}
	observations := make([]nativeTodoReminderBackgroundHistoryObservation, 0, len(candidates))
	for _, c := range candidates {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !a.current() {
			return unavailable(nativeTodoReminderHistoryGapRoot)
		}
		ob, gap := observe(a, id, c)
		if gap != "" {
			partial(gap)
			continue
		}
		observations = append(observations, ob)
	}
	again, over, e := nativeTodoReminderBackgroundHistoryNames(a, id)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	if !slices.Equal(names, again) {
		partial(nativeTodoReminderHistoryGapChanged)
	}
	againSet := nativeTodoReminderBackgroundHistoryNameSet(again)
	verified := make([]nativeTodoReminderBackgroundHistoryObservation, 0, len(observations))
	for _, ob := range observations {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !ob.candidate.namesMatch(againSet) || !ob.verify() {
			partial(nativeTodoReminderHistoryGapChanged)
			continue
		}
		verified = append(verified, ob)
	}
	latest, over, e := nativeTodoReminderBackgroundHistoryNames(a, id)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	if !slices.Equal(names, latest) {
		partial(nativeTodoReminderHistoryGapChanged)
	}
	latestSet := nativeTodoReminderBackgroundHistoryNameSet(latest)
	// Wait IDs are intended unique. A structurally valid but duplicated
	// claim across distinct revisions is not a precise locator.
	counts := map[string]int{}
	for _, ob := range verified {
		counts[ob.launch.Grant.WaitID]++
	}
	for _, ob := range verified {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if counts[ob.launch.Grant.WaitID] != 1 {
			partial(nativeTodoReminderHistoryGapCandidate)
			continue
		}
		if !ob.candidate.namesMatch(latestSet) {
			partial(nativeTodoReminderHistoryGapChanged)
			continue
		}
		rows = append(rows, ob.launch)
	}
	if !a.current() {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	return rows, coverage, gaps, ctx.Err()
}
