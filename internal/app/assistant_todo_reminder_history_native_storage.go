// [INPUT]: 固定本机助手状态根，或一个明确选择的原提醒委托编号。
// [OUTPUT]: 有界已核授权/等待领取索引及覆盖缺口。
// [POS]: 只读原checkpoint/start元数据，不读个人正文、等待终态或实际所有者。
package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

const (
	nativeTodoReminderHistoryRootLimit         = 4096
	nativeTodoReminderHistoryCandidateLimit    = 128
	nativeTodoReminderHistoryGapRoot           = "root_unavailable"
	nativeTodoReminderHistoryGapRootLimit      = "root_limit"
	nativeTodoReminderHistoryGapCandidateLimit = "candidate_limit"
	nativeTodoReminderHistoryGapCandidate      = "candidate_unverified"
	nativeTodoReminderHistoryGapChanged        = "changed"
)

type nativeTodoReminderHistoryCandidate struct {
	id, name string
	info     os.FileInfo
}
type nativeTodoReminderHistoryObservation[T any] struct {
	value   T
	include bool
	verify  func() bool
}

func nativeTodoReminderHistoryRelevant(name string, wait bool) bool {
	if wait {
		return strings.HasPrefix(name, "native-todo-reminder-wait-wait_")
	}
	return strings.HasPrefix(name, "native-todo-reminder-mandate_")
}
func nativeTodoReminderHistoryNames(root *os.Root, wait bool) ([]string, bool, error) {
	d, e := root.Open(".")
	if e != nil {
		return nil, false, e
	}
	names, re := d.Readdirnames(nativeTodoReminderHistoryRootLimit + 1)
	ce := d.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil {
		return nil, false, ErrStateCorrupt
	}
	if len(names) > nativeTodoReminderHistoryRootLimit {
		return nil, true, nil
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !nativeTodoReminderHistoryRelevant(name, wait) })
	slices.Sort(names)
	return names, false, nil
}
func nativeTodoReminderHistoryCandidateID(name string, wait bool) (string, bool) {
	if wait {
		id, ok := strings.CutPrefix(name, "native-todo-reminder-wait-")
		return id, ok && nativeTodoReminderWaitID.MatchString(id) && nativeTodoReminderWaitDirectory(id) == name
	}
	base := strings.TrimSuffix(name, ".lock")
	id, ok := strings.CutPrefix(base, "native-todo-reminder-")
	if !ok {
		return "", false
	}
	id, ok = strings.CutSuffix(id, ".json")
	return id, ok && personal.ValidMandateID(id) && nativeTodoReminderName(id) == base && (name == base || name == base+".lock")
}

func observeNativeTodoReminderHistoryCheckpoint(root *os.Root, path, canonical string, rootInfo os.FileInfo, agent string, candidate nativeTodoReminderHistoryCandidate) (ob nativeTodoReminderHistoryObservation[nativeTodoReminderCheckpoint], gap string) {
	if candidate.info == nil || !probePrivateFile(candidate.info, assistantProbeReceiptLimit) {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, rootInfo) }
	lockName := candidate.name + ".lock"
	lockInfo, e := root.Lstat(lockName)
	if e != nil || !nativeTodoReminderOwnLock(lockInfo) {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	if !current() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	c, raw, e := readNativeTodoReminderPinned(root, canonical, agent, candidate.id, candidate.info)
	if e != nil {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	// Both the actual checkpoint and reusable original lock identity have to
	// remain stable. No acquisition: a historical read must not block any owner.
	verify := func() bool {
		if !current() {
			return false
		}
		nowLock, e := root.Lstat(lockName)
		if e != nil || !nativeTodoReminderOwnLock(nowLock) || !os.SameFile(lockInfo, nowLock) {
			return false
		}
		again, e := readAssistantProbeBytesPinned(root, candidate.name, candidate.info)
		lastLock, le := root.Lstat(lockName)
		return e == nil && le == nil && nativeTodoReminderOwnLock(lastLock) && os.SameFile(lastLock, lockInfo) && bytes.Equal(raw, again) && current()
	}
	if !verify() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	return nativeTodoReminderHistoryObservation[nativeTodoReminderCheckpoint]{value: c, include: true, verify: verify}, ""
}

func observeNativeTodoReminderWaitHistoryGrant(root *os.Root, path, canonical string, rootInfo os.FileInfo, mandateID string, candidate nativeTodoReminderHistoryCandidate) (ob nativeTodoReminderHistoryObservation[nativeTodoReminderWaitGrant], gap string) {
	if candidate.info == nil || !probePrivateDirectory(candidate.info) {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, rootInfo) }
	if !current() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	child, info, e := openAssistantProbeChild(root, candidate.name)
	if e != nil {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	defer func() {
		if ce := child.Close(); ce != nil && gap == "" {
			gap = nativeTodoReminderHistoryGapCandidate
			ob = nativeTodoReminderHistoryObservation[nativeTodoReminderWaitGrant]{}
		}
	}()
	if !os.SameFile(info, candidate.info) || !probeChildCurrent(root, child, candidate.name, candidate.info) || !current() {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	startInfo, e := child.Lstat("start.json")
	if e != nil {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	g, raw, e := readNativeTodoReminderWaitRecord[nativeTodoReminderWaitGrant](child, "start.json", startInfo)
	rd, de := nativeTodoReminderWaitRootDigest(canonical)
	if e != nil || de != nil || g.WaitID != candidate.id || g.RootDigest != rd || !nativeTodoReminderWaitGrantValid(g, true) {
		return ob, nativeTodoReminderHistoryGapCandidate
	}
	verifyChild := func(c *os.Root) bool {
		if !current() || !probeChildCurrent(root, c, candidate.name, candidate.info) {
			return false
		}
		again, e := readAssistantProbeBytesPinned(c, "start.json", startInfo)
		return e == nil && bytes.Equal(raw, again) && probeChildCurrent(root, c, candidate.name, candidate.info) && current()
	}
	if !verifyChild(child) {
		return ob, nativeTodoReminderHistoryGapChanged
	}
	verify := func() (ok bool) {
		if !current() {
			return false
		}
		c, actual, e := openAssistantProbeChild(root, candidate.name)
		if e != nil {
			return false
		}
		defer func() {
			if c.Close() != nil {
				ok = false
			}
		}()
		return os.SameFile(actual, candidate.info) && verifyChild(c)
	}
	// Even a currently unrelated complete grant is reverified at the end:
	// a changed child must not silently hide a grant for the selected mandate.
	return nativeTodoReminderHistoryObservation[nativeTodoReminderWaitGrant]{value: g, include: g.MandateID == mandateID, verify: verify}, ""
}

func listNativeTodoReminderHistoryIndex[T any](ctx context.Context, state string, wait bool, observe func(*os.Root, string, string, os.FileInfo, nativeTodoReminderHistoryCandidate) (nativeTodoReminderHistoryObservation[T], string)) (rows []T, coverage string, gaps []string, err error) {
	unavailable := func(gap string) ([]T, string, []string, error) { return []T{}, "unavailable", []string{gap}, nil }
	if e := ctx.Err(); e != nil {
		return nil, "", nil, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) {
			cur, ce := canonicalNativePersonalRoot(path)
			if ce == nil && cur == canonical {
				if e := ctx.Err(); e != nil {
					return nil, "", nil, e
				}
				return []T{}, "complete", []string{}, nil
			}
		}
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	defer func() {
		if ce := root.Close(); ce != nil && err == nil {
			rows, coverage, gaps, err = unavailable(nativeTodoReminderHistoryGapRoot)
		}
	}()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	if !current() {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	names, over, e := nativeTodoReminderHistoryNames(root, wait)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	rows = []T{}
	coverage = "complete"
	gaps = []string{}
	partial := func(gap string) {
		coverage = "partial"
		if !slices.Contains(gaps, gap) {
			gaps = append(gaps, gap)
		}
	}
	seen := make(map[string]bool)
	candidates := make([]nativeTodoReminderHistoryCandidate, 0, len(names))
	for _, name := range names {
		if e = ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		id, ok := nativeTodoReminderHistoryCandidateID(name, wait)
		if !ok {
			partial(nativeTodoReminderHistoryGapCandidate)
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		candidateName := nativeTodoReminderName(id)
		if wait {
			candidateName = nativeTodoReminderWaitDirectory(id)
		}
		file, ce := root.Lstat(candidateName)
		valid := ce == nil && (wait && probePrivateDirectory(file) || !wait && probePrivateFile(file, assistantProbeReceiptLimit))
		if !valid {
			partial(nativeTodoReminderHistoryGapCandidate)
			file = nil
		}
		candidates = append(candidates, nativeTodoReminderHistoryCandidate{id: id, name: candidateName, info: file})
	}
	// Cap valid-ID candidate slots and only use mtime to choose which recent
	// candidates to inspect; a directory timestamp is never an event time.
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if (a.info == nil) != (b.info == nil) {
			return a.info != nil
		}
		if a.info != nil && !a.info.ModTime().Equal(b.info.ModTime()) {
			return a.info.ModTime().After(b.info.ModTime())
		}
		return a.id < b.id
	})
	if len(candidates) > nativeTodoReminderHistoryCandidateLimit {
		candidates = candidates[:nativeTodoReminderHistoryCandidateLimit]
		partial(nativeTodoReminderHistoryGapCandidateLimit)
	}
	observations := make([]nativeTodoReminderHistoryObservation[T], 0, len(candidates))
	for _, candidate := range candidates {
		if e = ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !current() {
			return unavailable(nativeTodoReminderHistoryGapRoot)
		}
		ob, gap := observe(root, path, canonical, info, candidate)
		if gap != "" {
			partial(gap)
			continue
		}
		observations = append(observations, ob)
	}
	if !current() {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	again, over, e := nativeTodoReminderHistoryNames(root, wait)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	if !slices.Equal(names, again) {
		partial(nativeTodoReminderHistoryGapChanged)
	}
	for _, ob := range observations {
		if e = ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !ob.verify() {
			partial(nativeTodoReminderHistoryGapChanged)
			continue
		}
		if ob.include {
			rows = append(rows, ob.value)
		}
	}
	if e = ctx.Err(); e != nil {
		return nil, "", nil, e
	}
	// A new/vanished relevant name during the final file-revalidation pass
	// cannot masquerade as an exhaustive index.
	latest, over, e := nativeTodoReminderHistoryNames(root, wait)
	if e != nil {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	if over {
		return unavailable(nativeTodoReminderHistoryGapRootLimit)
	}
	if !slices.Equal(names, latest) {
		partial(nativeTodoReminderHistoryGapChanged)
	}
	if !current() {
		return unavailable(nativeTodoReminderHistoryGapRoot)
	}
	return rows, coverage, gaps, nil
}
func listNativeTodoReminderHistory(ctx context.Context, state string) ([]nativeTodoReminderCheckpoint, string, []string, error) {
	if e := ctx.Err(); e != nil {
		return nil, "", nil, e
	}
	seed, e := nativeTodoSeed(state)
	if e != nil {
		return []nativeTodoReminderCheckpoint{}, "unavailable", []string{nativeTodoReminderHistoryGapRoot}, nil
	}
	return listNativeTodoReminderHistoryIndex(ctx, state, false, func(root *os.Root, path, canonical string, info os.FileInfo, candidate nativeTodoReminderHistoryCandidate) (nativeTodoReminderHistoryObservation[nativeTodoReminderCheckpoint], string) {
		return observeNativeTodoReminderHistoryCheckpoint(root, path, canonical, info, seed.Agent, candidate)
	})
}
func listNativeTodoReminderWaitHistory(ctx context.Context, state, mandateID string) ([]nativeTodoReminderWaitGrant, string, []string, error) {
	if !personal.ValidMandateID(mandateID) {
		return nil, "", nil, ErrTaskConflict
	}
	return listNativeTodoReminderHistoryIndex(ctx, state, true, func(root *os.Root, path, canonical string, info os.FileInfo, candidate nativeTodoReminderHistoryCandidate) (nativeTodoReminderHistoryObservation[nativeTodoReminderWaitGrant], string) {
		return observeNativeTodoReminderWaitHistoryGrant(root, path, canonical, info, mandateID, candidate)
	})
}
