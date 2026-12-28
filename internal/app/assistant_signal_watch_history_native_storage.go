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

const (
	nativeWatchHistoryRootLimit         = 4096
	nativeWatchHistoryCandidateLimit    = 128
	nativeWatchHistoryGapRoot           = "值守记录位置暂不可核对"
	nativeWatchHistoryGapRootLimit      = "值守记录所在目录超出本次扫描上限"
	nativeWatchHistoryGapCandidateLimit = "仅核对最近更新的 128 份值守记录，旧记录未全部核对"
	nativeWatchHistoryGapCandidate      = "部分值守记录位置或内容未核对"
	nativeWatchHistoryGapChanged        = "读取期间值守记录发生变化，请重新查看"
)

type nativeWatchHistoryCandidate struct {
	id   string
	info os.FileInfo
}

func nativeWatchHistoryNames(root *os.Root) ([]string, bool, error) {
	d, e := root.Open(".")
	if e != nil {
		return nil, false, e
	}
	names, re := d.Readdirnames(nativeWatchHistoryRootLimit + 1)
	ce := d.Close()
	if (re != nil && !errors.Is(re, io.EOF)) || ce != nil {
		return nil, false, ErrStateCorrupt
	}
	if len(names) > nativeWatchHistoryRootLimit {
		return nil, true, nil
	}
	// Preserve only the relevant directory names for the final comparison.
	names = slices.DeleteFunc(names, func(name string) bool {
		lower := strings.ToLower(name)
		return !strings.HasPrefix(name, "watch_") && !strings.HasPrefix(lower, "native-signal-watch-background-launch-") &&
			!strings.HasPrefix(lower, "native-signal-watch-background-consume-")
	})
	slices.Sort(names)
	return names, false, nil
}

type nativeWatchHistoryBackgroundSlots struct {
	launch, consume, alias bool
}

// 即使大小写不敏感，也只把字面规范兄弟路径当作可验证的后台证据。
// 不明确的槽不能把相同 watch_id 归为前台。
func nativeWatchHistoryBackgroundNames(names []string) (map[string]nativeWatchHistoryBackgroundSlots, bool) {
	out := map[string]nativeWatchHistoryBackgroundSlots{}
	bad := false
	for _, name := range names {
		lower := strings.ToLower(name)
		launch := strings.HasPrefix(lower, "native-signal-watch-background-launch-")
		consume := strings.HasPrefix(lower, "native-signal-watch-background-consume-")
		if !launch && !consume {
			continue
		}
		prefix := "native-signal-watch-background-consume-"
		if launch {
			prefix = "native-signal-watch-background-launch-"
		}
		id := strings.TrimSuffix(strings.TrimPrefix(lower, prefix), ".json")
		if !strings.HasSuffix(lower, ".json") || !nativeWatchIDPattern.MatchString(id) {
			bad = true
			continue
		}
		slot := out[id]
		slot.launch, slot.consume = slot.launch || launch, slot.consume || consume
		slot.alias = slot.alias || lower != name
		out[id] = slot
	}
	for _, slot := range out {
		if slot.alias || slot.consume && !slot.launch {
			bad = true
		}
	}
	return out, bad
}

func nativeWatchHistoryBackgroundPresent(root *os.Root, id string, slots nativeWatchHistoryBackgroundSlots) (present, exact bool) {
	_, le := root.Lstat(nativeSignalBackgroundWatchLaunchName(id))
	_, ce := root.Lstat(nativeSignalBackgroundWatchConsumeName(id))
	launch, consume := le == nil, ce == nil
	if slots.alias || (le != nil && !errors.Is(le, os.ErrNotExist)) || (ce != nil && !errors.Is(ce, os.ErrNotExist)) ||
		launch != slots.launch || consume != slots.consume {
		return true, false
	}
	return launch || consume, true
}

type nativeWatchHistoryBackgroundProof struct {
	id                      string
	launchInfo, consumeInfo os.FileInfo
	launchRaw, consumeRaw   []byte
}

func nativeWatchHistoryReadBackgroundProof(a *nativeTodoReminderBackgroundAnchor, id string) (nativeWatchHistoryBackgroundProof, bool) {
	var out nativeWatchHistoryBackgroundProof
	l, lb, li, e := nativeTodoReminderBackgroundReadPinned[nativeSignalBackgroundWatchLaunch](a, nativeSignalBackgroundWatchLaunchName(id))
	if e != nil || !nativeSignalBackgroundWatchLaunchValid(l) || l.Grant.WatchID != id || l.RootIdentity != a.identity {
		return out, false
	}
	want, e := nativeSignalWatchID(a.canonical, l.Grant.MandateID, l.Grant.Revision)
	if e != nil || want != id {
		return out, false
	}
	c, cb, ci, e := nativeTodoReminderBackgroundReadPinned[nativeSignalBackgroundWatchConsume](a, nativeSignalBackgroundWatchConsumeName(id))
	if e != nil || !nativeSignalBackgroundWatchConsumeValid(l, c) {
		return out, false
	}
	out = nativeWatchHistoryBackgroundProof{id: id, launchInfo: li, consumeInfo: ci, launchRaw: lb, consumeRaw: cb}
	return out, out.current(a)
}

func (p nativeWatchHistoryBackgroundProof) current(a *nativeTodoReminderBackgroundAnchor) bool {
	return nativeTodoReminderBackgroundVerifyPinned(a, nativeSignalBackgroundWatchLaunchName(p.id), p.launchInfo, p.launchRaw) &&
		nativeTodoReminderBackgroundVerifyPinned(a, nativeSignalBackgroundWatchConsumeName(p.id), p.consumeInfo, p.consumeRaw)
}

// listNativeSignalWatchHistory 不按原委托、个人资料或源码路径搜索，只列取固定状态根
// 的已知值守身份。mtime 仅是超额时的扫描优先级，结束时间仍由持久回执核对。
func listNativeSignalWatchHistory(ctx context.Context, state string) (rows []NativeSignalWatchView, observed *int, coverage string, gaps []string, err error) {
	unavailable := func(gap string) ([]NativeSignalWatchView, *int, string, []string, error) {
		return []NativeSignalWatchView{}, nil, "unavailable", []string{gap}, nil
	}
	if e := ctx.Err(); e != nil {
		return nil, nil, "", nil, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	root, rootInfo, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		if _, last := os.Lstat(path); errors.Is(last, os.ErrNotExist) {
			again, ce := canonicalNativePersonalRoot(path)
			if ce == nil && again == canonical {
				count := 0
				return []NativeSignalWatchView{}, &count, "complete", []string{}, nil
			}
		}
		return unavailable(nativeWatchHistoryGapRoot)
	}
	if e != nil {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	defer func() {
		if ce := root.Close(); ce != nil && err == nil {
			rows, observed, coverage, gaps, err = unavailable(nativeWatchHistoryGapRoot)
		}
	}()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, rootInfo) }
	if !current() {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	names, over, e := nativeWatchHistoryNames(root)
	if e != nil {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	if over {
		return unavailable(nativeWatchHistoryGapRootLimit)
	}
	rows = []NativeSignalWatchView{}
	gaps = []string{}
	coverage = "complete"
	partial := func(gap string) {
		coverage = "partial"
		if !slices.Contains(gaps, gap) {
			gaps = append(gaps, gap)
		}
	}
	bgSlots, malformed := nativeWatchHistoryBackgroundNames(names)
	if malformed {
		partial(nativeWatchHistoryGapCandidate)
	}
	// 借用旧历史扫描的同一物理根；独立的后台证据也至多核对128份。
	anchor := &nativeTodoReminderBackgroundAnchor{root: root, path: path, canonical: canonical, info: rootInfo, identity: nativeTodoReminderBackgroundPhysicalRoot(rootInfo)}
	var backgroundProofs []nativeWatchHistoryBackgroundProof
	backgroundChecked := 0
	candidates := make([]nativeWatchHistoryCandidate, 0, len(names))
	for _, id := range names {
		if e = ctx.Err(); e != nil {
			return nil, nil, "", nil, e
		}
		if !strings.HasPrefix(id, "watch_") {
			continue
		}
		if !nativeWatchIDPattern.MatchString(id) {
			partial(nativeWatchHistoryGapCandidate)
			continue
		}
		slot := bgSlots[id]
		background, exact := nativeWatchHistoryBackgroundPresent(root, id, slot)
		if background {
			switch {
			case !exact:
				partial(nativeWatchHistoryGapCandidate)
			case !slot.launch || !slot.consume:
				// 有内层 watch 目录时，后台必须已有两份原领取。
				partial(nativeWatchHistoryGapCandidate)
			case backgroundChecked >= nativeWatchHistoryCandidateLimit:
				partial(nativeWatchHistoryGapCandidateLimit)
			default:
				backgroundChecked++
				proof, valid := nativeWatchHistoryReadBackgroundProof(anchor, id)
				if !valid {
					partial(nativeWatchHistoryGapCandidate)
				} else {
					backgroundProofs = append(backgroundProofs, proof)
				}
			}
			continue
		}
		st, se := root.Lstat(id)
		if se != nil || !probePrivateDirectory(st) {
			partial(nativeWatchHistoryGapCandidate)
			st = nil
		}
		candidates = append(candidates, nativeWatchHistoryCandidate{id: id, info: st})
	}
	n := len(candidates)
	observed = &n
	// Unreadable candidates are always prioritized for explicit unknown rows.
	// Valid directory mtimes are only an ordering hint; do not claim full coverage.
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if (a.info == nil) != (b.info == nil) {
			return a.info == nil
		}
		if a.info != nil && !a.info.ModTime().Equal(b.info.ModTime()) {
			return a.info.ModTime().After(b.info.ModTime())
		}
		return a.id < b.id
	})
	if len(candidates) > nativeWatchHistoryCandidateLimit {
		candidates = candidates[:nativeWatchHistoryCandidateLimit]
		partial(nativeWatchHistoryGapCandidateLimit)
	}
	hidden := map[string]bool{}
	for _, candidate := range candidates {
		if e = ctx.Err(); e != nil {
			return nil, nil, "", nil, e
		}
		if !current() {
			return unavailable(nativeWatchHistoryGapRoot)
		}
		unknown := NativeSignalWatchView{WatchID: candidate.id, Status: "unconfirmed"}
		if background, _ := nativeWatchHistoryBackgroundPresent(root, candidate.id, bgSlots[candidate.id]); background {
			hidden[candidate.id] = true
			rows = append(rows, unknown)
			partial(nativeWatchHistoryGapChanged)
			continue
		}
		if candidate.info == nil {
			rows = append(rows, unknown)
			continue
		}
		v, ve := readNativeSignalWatchPinned(ctx, root, path, canonical, rootInfo, candidate.id, candidate.info)
		if errors.Is(ve, errNativeSignalWatchBackgroundMode) {
			// 内层持久模式仍能证明这是后台；兄弟领取缺失不等于前台。
			hidden[candidate.id] = true
			rows = append(rows, unknown)
			partial(nativeWatchHistoryGapCandidate)
			continue
		}
		if ve != nil {
			return nil, nil, "", nil, ve
		}
		actual, ae := root.Lstat(candidate.id)
		if ae != nil || !probePrivateDirectory(actual) || !os.SameFile(actual, candidate.info) || !actual.ModTime().Equal(candidate.info.ModTime()) {
			v = unknown
			partial(nativeWatchHistoryGapChanged)
		} else if v.Status != "ended" && v.Status != "unconfirmed" || v.StartedAt == nil {
			v = unknown
			partial(nativeWatchHistoryGapCandidate)
		}
		rows = append(rows, v)
	}
	if !current() {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	again, over, e := nativeWatchHistoryNames(root)
	if e != nil {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	if over {
		return unavailable(nativeWatchHistoryGapRootLimit)
	}
	if !slices.Equal(names, again) {
		partial(nativeWatchHistoryGapChanged)
	}
	againSlots, malformed := nativeWatchHistoryBackgroundNames(again)
	if malformed {
		partial(nativeWatchHistoryGapCandidate)
	}
	for _, proof := range backgroundProofs {
		if againSlots[proof.id] != bgSlots[proof.id] || !proof.current(anchor) {
			partial(nativeWatchHistoryGapChanged)
		}
	}
	// Confirm the selected directory identities again because a later candidate's
	// scan may have taken time. A vanished row must remain visible as unknown.
	for i, candidate := range candidates {
		if e = ctx.Err(); e != nil {
			return nil, nil, "", nil, e
		}
		if background, _ := nativeWatchHistoryBackgroundPresent(root, candidate.id, againSlots[candidate.id]); background {
			hidden[candidate.id] = true
			partial(nativeWatchHistoryGapChanged)
		}
		if hidden[candidate.id] || candidate.info == nil {
			continue
		}
		actual, e := root.Lstat(candidate.id)
		if e != nil || !probePrivateDirectory(actual) || !os.SameFile(actual, candidate.info) || !actual.ModTime().Equal(candidate.info.ModTime()) {
			rows[i] = NativeSignalWatchView{WatchID: candidate.id, Status: "unconfirmed"}
			partial(nativeWatchHistoryGapChanged)
		}
	}
	// 扫描期间出现后台兄弟槽的候选不回退到前台不明行，也不计入前台数。
	rows = slices.DeleteFunc(rows, func(v NativeSignalWatchView) bool { return hidden[v.WatchID] })
	n -= len(hidden)
	if !current() {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	return rows, observed, coverage, gaps, nil
}
