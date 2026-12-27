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
	names = slices.DeleteFunc(names, func(name string) bool { return !strings.HasPrefix(name, "watch_") })
	slices.Sort(names)
	return names, false, nil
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
	candidates := make([]nativeWatchHistoryCandidate, 0, len(names))
	for _, id := range names {
		if e = ctx.Err(); e != nil {
			return nil, nil, "", nil, e
		}
		if !nativeWatchIDPattern.MatchString(id) {
			partial(nativeWatchHistoryGapCandidate)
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
	for _, candidate := range candidates {
		if e = ctx.Err(); e != nil {
			return nil, nil, "", nil, e
		}
		if !current() {
			return unavailable(nativeWatchHistoryGapRoot)
		}
		unknown := NativeSignalWatchView{WatchID: candidate.id, Status: "unconfirmed"}
		if candidate.info == nil {
			rows = append(rows, unknown)
			continue
		}
		v, ve := readNativeSignalWatchPinned(ctx, root, path, canonical, rootInfo, candidate.id, candidate.info)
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
	// Confirm the selected directory identities again because a later candidate's
	// scan may have taken time. A vanished row must remain visible as unknown.
	for i, candidate := range candidates {
		if e = ctx.Err(); e != nil {
			return nil, nil, "", nil, e
		}
		if candidate.info == nil {
			continue
		}
		actual, e := root.Lstat(candidate.id)
		if e != nil || !probePrivateDirectory(actual) || !os.SameFile(actual, candidate.info) || !actual.ModTime().Equal(candidate.info.ModTime()) {
			rows[i] = NativeSignalWatchView{WatchID: candidate.id, Status: "unconfirmed"}
			partial(nativeWatchHistoryGapChanged)
		}
	}
	if !current() {
		return unavailable(nativeWatchHistoryGapRoot)
	}
	return rows, observed, coverage, gaps, nil
}
