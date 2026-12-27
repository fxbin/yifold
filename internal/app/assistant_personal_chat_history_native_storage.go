package app

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
)

const (
	nativePersonalChatHistoryRootLimit         = 4096
	nativePersonalChatHistoryCandidateLimit    = 128
	nativePersonalChatHistoryGapRoot           = "root_unavailable"
	nativePersonalChatHistoryGapRootLimit      = "root_limit"
	nativePersonalChatHistoryGapCandidateLimit = "candidate_limit"
	nativePersonalChatHistoryGapCandidate      = "candidate_unverified"
	nativePersonalChatHistoryGapChanged        = "changed"
)

type nativePersonalChatHistoryCandidate struct {
	id   string
	info os.FileInfo
}
type nativePersonalChatHistoryObservation struct {
	candidate nativePersonalChatHistoryCandidate
	claim     nativePersonalChatClaim
	claimInfo os.FileInfo
	raw       []byte
	absent    bool
}

func nativePersonalChatHistoryNames(root *os.Root) ([]string, bool, error) {
	d, e := root.Open(".")
	if e != nil {
		return nil, false, e
	}
	names, re := d.Readdirnames(nativePersonalChatHistoryRootLimit + 1)
	ce := d.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil {
		return nil, false, ErrStateCorrupt
	}
	if len(names) > nativePersonalChatHistoryRootLimit {
		return nil, true, nil
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !assistantSessionID.MatchString(name) })
	slices.Sort(names)
	return names, false, nil
}

// Read only the native claim, never a regular CLI chat's Journal, provider
// configuration or personal dialogue. The root descriptor belongs to the
// enclosing list operation and is not closed by these temporary handles.
func observeNativePersonalChatHistoryCandidate(root *os.Root, path, canonical string, rootInfo os.FileInfo, candidate nativePersonalChatHistoryCandidate) (ob nativePersonalChatHistoryObservation, gap string) {
	ob.candidate = candidate
	if candidate.info == nil || !probePrivateDirectory(candidate.info) {
		return ob, nativePersonalChatHistoryGapCandidate
	}
	if !nativePersonalRootCurrent(root, path, canonical, rootInfo) {
		return ob, nativePersonalChatHistoryGapChanged
	}
	child, info, e := openAssistantProbeChild(root, candidate.id)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			return ob, nativePersonalChatHistoryGapChanged
		}
		return ob, nativePersonalChatHistoryGapCandidate
	}
	defer func() {
		if ce := child.Close(); ce != nil && gap == "" {
			gap = nativePersonalChatHistoryGapCandidate
		}
	}()
	current := func() bool {
		now, e := root.Lstat(candidate.id)
		return e == nil && probePrivateDirectory(now) && os.SameFile(candidate.info, info) && os.SameFile(candidate.info, now) && candidate.info.ModTime().Equal(now.ModTime()) && nativePersonalRootCurrent(root, path, canonical, rootInfo) && probeChildCurrent(root, child, candidate.id, info)
	}
	if !current() {
		return ob, nativePersonalChatHistoryGapChanged
	}
	claimInfo, e := child.Lstat(nativePersonalChatClaimName)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := child.Lstat(nativePersonalChatClaimName); errors.Is(again, os.ErrNotExist) && current() {
			ob.absent = true
			return ob, ""
		}
		return ob, nativePersonalChatHistoryGapChanged
	}
	if e != nil {
		return ob, nativePersonalChatHistoryGapCandidate
	}
	record, raw, e := readAssistantProbeRecord[nativePersonalChatClaimRecord](child, nativePersonalChatClaimName)
	claim, ce := record.claim()
	if e != nil || ce != nil || claim.ChatID != candidate.id || !nativePersonalChatClaimValid(claim, canonical) {
		return ob, nativePersonalChatHistoryGapCandidate
	}
	h := nativePersonalChatHandle{path: path, canonical: canonical, root: root, child: child, rootInfo: rootInfo, childInfo: info, claimInfo: claimInfo, claim: claim, raw: raw}
	if h.Verify() != nil || !current() {
		return ob, nativePersonalChatHistoryGapChanged
	}
	ob.claim, ob.claimInfo, ob.raw = claim, claimInfo, raw
	return ob, ""
}

// Recheck both confirmed metadata and ordinary CLI absence while the same
// parent root remains open. Changes to an earlier child cannot masquerade as
// an empty or complete later projection.
func verifyNativePersonalChatHistoryObservation(root *os.Root, path, canonical string, rootInfo os.FileInfo, ob nativePersonalChatHistoryObservation) bool {
	candidate := ob.candidate
	if !nativePersonalRootCurrent(root, path, canonical, rootInfo) || candidate.info == nil {
		return false
	}
	child, info, e := openAssistantProbeChild(root, candidate.id)
	if e != nil {
		return false
	}
	defer child.Close()
	current := func() bool {
		now, e := root.Lstat(candidate.id)
		return e == nil && probePrivateDirectory(now) && os.SameFile(candidate.info, info) && os.SameFile(now, candidate.info) && now.ModTime().Equal(candidate.info.ModTime()) && nativePersonalRootCurrent(root, path, canonical, rootInfo) && probeChildCurrent(root, child, candidate.id, info)
	}
	if !current() {
		return false
	}
	if ob.absent {
		_, first := child.Lstat(nativePersonalChatClaimName)
		_, again := child.Lstat(nativePersonalChatClaimName)
		return errors.Is(first, os.ErrNotExist) && errors.Is(again, os.ErrNotExist) && current()
	}
	h := nativePersonalChatHandle{path: path, canonical: canonical, root: root, child: child, rootInfo: rootInfo, childInfo: info, claimInfo: ob.claimInfo, claim: ob.claim, raw: ob.raw}
	return h.Verify() == nil && current()
}

func listNativePersonalChatHistoryClaims(ctx context.Context, state string) (claims []nativePersonalChatClaim, coverage string, gaps []string, err error) {
	unavailable := func(gap string) ([]nativePersonalChatClaim, string, []string, error) {
		return []nativePersonalChatClaim{}, "unavailable", []string{gap}, nil
	}
	if e := ctx.Err(); e != nil {
		return nil, "", nil, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) {
			current, ce := canonicalNativePersonalRoot(path)
			if ce == nil && current == canonical {
				return []nativePersonalChatClaim{}, "complete", []string{}, nil
			}
		}
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	if e != nil {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	defer func() {
		if ce := root.Close(); ce != nil && err == nil {
			claims, coverage, gaps, err = unavailable(nativePersonalChatHistoryGapRoot)
		}
	}()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	if !current() {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	names, over, e := nativePersonalChatHistoryNames(root)
	if e != nil {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	if over {
		return unavailable(nativePersonalChatHistoryGapRootLimit)
	}
	claims = []nativePersonalChatClaim{}
	coverage = "complete"
	gaps = []string{}
	partial := func(gap string) {
		coverage = "partial"
		if !slices.Contains(gaps, gap) {
			gaps = append(gaps, gap)
		}
	}
	candidates := make([]nativePersonalChatHistoryCandidate, 0, len(names))
	for _, id := range names {
		if e = ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		child, ce := root.Lstat(id)
		if ce != nil || !probePrivateDirectory(child) {
			partial(nativePersonalChatHistoryGapCandidate)
			continue
		}
		candidates = append(candidates, nativePersonalChatHistoryCandidate{id, child})
	}
	// The limit counts all syntactically valid candidates, including the
	// unreadable ones. mtime is only a scan hint, not a conversation timestamp.
	if len(names) > nativePersonalChatHistoryCandidateLimit {
		sort.Slice(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if !a.info.ModTime().Equal(b.info.ModTime()) {
				return a.info.ModTime().After(b.info.ModTime())
			}
			return a.id < b.id
		})
		if len(candidates) > nativePersonalChatHistoryCandidateLimit {
			candidates = candidates[:nativePersonalChatHistoryCandidateLimit]
		}
		partial(nativePersonalChatHistoryGapCandidateLimit)
	}
	observations := make([]nativePersonalChatHistoryObservation, 0, len(candidates))
	for _, candidate := range candidates {
		if e = ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !current() {
			return unavailable(nativePersonalChatHistoryGapRoot)
		}
		ob, gap := observeNativePersonalChatHistoryCandidate(root, path, canonical, info, candidate)
		if gap != "" {
			partial(gap)
			continue
		}
		observations = append(observations, ob)
	}
	if !current() {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	again, over, e := nativePersonalChatHistoryNames(root)
	if e != nil {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	if over {
		return unavailable(nativePersonalChatHistoryGapRootLimit)
	}
	if !slices.Equal(names, again) {
		partial(nativePersonalChatHistoryGapChanged)
	}
	for _, ob := range observations {
		if e = ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !verifyNativePersonalChatHistoryObservation(root, path, canonical, info, ob) {
			partial(nativePersonalChatHistoryGapChanged)
			continue
		}
		if !ob.absent {
			claims = append(claims, ob.claim)
		}
	}
	if e = ctx.Err(); e != nil {
		return nil, "", nil, e
	}
	if !current() {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	finalNames, over, e := nativePersonalChatHistoryNames(root)
	if e != nil || !current() {
		return unavailable(nativePersonalChatHistoryGapRoot)
	}
	if over {
		return unavailable(nativePersonalChatHistoryGapRootLimit)
	}
	if !slices.Equal(names, finalNames) {
		partial(nativePersonalChatHistoryGapChanged)
	}
	// Only the time frozen in the verified claim is a semantic display value.
	sort.Slice(claims, func(i, j int) bool {
		a, b := claims[i], claims[j]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ChatID < b.ChatID
	})
	return claims, coverage, gaps, nil
}
