// [INPUT]: 已显示的原 Agenda Reminder、原授权索引和同一固定本机状态根。
// [OUTPUT]: 有界逐条核验的原授权/提醒编号对，不改变原提醒标题或状态。
// [POS]: 不读取未选角色、待办正文，不创建/持有执行锁，不结算、不执行。
package app

import (
	"context"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

const attentionCreatedReminderLocatorLimit = 24

// The existing physical metadata check is strict on Mac/Linux. The new
// optional locator is withheld on other platforms rather than broadening
// the old Agenda or B32 read contract.
func attentionCreatedReminderPrivateFile(info os.FileInfo) bool {
	return detachedObservationFileInfo(info) && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}
func attentionCreatedReminderPrivateDir(info os.FileInfo) bool {
	return detachedObservationDirectoryInfo(info) && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

// One fixed already-existing reminder partition, pinned to the file identity
// observed before reading. Only two such snapshots are taken for the whole
// bounded set, rather than two whole partition reads for each target.
func attentionCreatedReminderPartition(root *os.Root, canonical string, seed personalFile, expected os.FileInfo) (snapshot nativePersonalSnapshot, err error) {
	if seed.Category != contract.CapabilityReminder || !attentionCreatedReminderPrivateFile(expected) || !probePrivateFile(expected, personalFileLimit) {
		return snapshot, ErrStateCorrupt
	}
	raw, err := readAssistantPrivateBytesPinned(root, seed.name(), expected, personalFileLimit)
	actual, actualErr := root.Lstat(seed.name())
	if err != nil || actualErr != nil || !attentionCreatedReminderPrivateFile(actual) ||
		!adoptedDiscoveryInfoSame(expected, actual) {
		return snapshot, ErrStateCorrupt
	}
	snapshot = nativePersonalSnapshot{file: seed, info: expected}
	if err = snapshot.file.decode(raw); err != nil {
		return nativePersonalSnapshot{}, err
	}
	snapshot.baseDigest, err = nativePersonalBaseDigest(canonical, snapshot.file, false)
	return snapshot, err
}

type attentionCreatedReminderCandidate struct {
	item       personal.Commitment
	checkpoint nativeTodoReminderCheckpoint
}

// Only currently displayed due/open reminder rows can be considered. Treat
// duplicate visible IDs across categories or duplicate checkpoint ReminderIDs
// as ambiguous; no reliance on user text, ordering of the history scan, or
// a guessed mandate ID.
func attentionCreatedReminderCandidates(now time.Time, checkpoints []nativeTodoReminderCheckpoint, items []personal.Commitment) ([]attentionCreatedReminderCandidate, bool) {
	byID := make(map[string]nativeTodoReminderCheckpoint)
	claims := make(map[string]int)
	for _, c := range checkpoints {
		claims[c.ReminderID]++
		if c.State == "created" {
			byID[c.ReminderID] = c
		}
	}
	visible := make(map[string]int)
	for _, item := range items {
		visible[item.ID]++
	}
	var out []attentionCreatedReminderCandidate
	gap := false
	for _, item := range items {
		if item.Category != contract.CapabilityReminder || item.Status != "due" {
			continue
		}
		c, found := byID[item.ID]
		if !found {
			continue
		}
		if visible[item.ID] != 1 || claims[item.ID] != 1 || item.Closed != nil || item.At == nil ||
			item.At.After(now) || item.Created.After(now) || c.UpdatedAt.After(now) ||
			len(item.Conflicts) != 0 || !nativeTodoReminderAckRecord(c, item.Record) {
			gap = true
			continue
		}
		if len(out) == attentionCreatedReminderLocatorLimit {
			gap = true
			break
		}
		out = append(out, attentionCreatedReminderCandidate{item, c})
	}
	return out, gap
}

// Reuse the prior B32 actual original checkpoint verification on the borrowed
// same root. No anchor owns or closes this shared root and no lock is acquired.
func attentionCreatedReminderAnchor(root *os.Root, path, canonical string, rootInfo os.FileInfo, seed personalFile, candidate nativeTodoReminderCheckpoint) *nativeTodoReminderAckAnchor {
	name := nativeTodoReminderName(candidate.MandateID)
	mi, me := root.Lstat(name)
	li, le := root.Lstat(name + ".lock")
	if me != nil || le != nil || !attentionCreatedReminderPrivateFile(mi) ||
		!attentionCreatedReminderPrivateFile(li) || !nativeTodoReminderOwnLock(li) {
		return nil
	}
	c, raw, err := readNativeTodoReminderPinned(root, canonical, seed.Agent, candidate.MandateID, mi)
	if err != nil || !reflect.DeepEqual(c, candidate) {
		return nil
	}
	h := &nativeTodoReminderAckAnchor{path: path, canonical: canonical, root: root, rootInfo: rootInfo,
		mandateInfo: mi, mandateLockInfo: li, checkpoint: c, checkpointRaw: raw, seed: seed}
	if !attentionCreatedReminderVerifyAnchor(h) {
		return nil
	}
	return h
}

func attentionCreatedReminderVerifyAnchor(h *nativeTodoReminderAckAnchor) bool {
	if h == nil || h.verifyMandate() != nil {
		return false
	}
	name := nativeTodoReminderName(h.checkpoint.MandateID)
	mi, me := h.root.Lstat(name)
	li, le := h.root.Lstat(name + ".lock")
	return me == nil && le == nil && attentionCreatedReminderPrivateFile(mi) &&
		attentionCreatedReminderPrivateFile(li) && nativeTodoReminderOwnLock(li) &&
		adoptedDiscoveryInfoSame(mi, h.mandateInfo) && adoptedDiscoveryInfoSame(li, h.mandateLockInfo) && h.current()
}

// attentionCreatedNativeReminderLocators returns only the independently
// rechecked original pair for a previously visible exact due reminder record.
// A locator never indicates delivery completion beyond the persisted created
// fact or authorizes a check, wait, acknowledgement, or original todo action.
func attentionCreatedNativeReminderLocators(ctx context.Context, state, path string, before os.FileInfo, now time.Time, checkpoints []nativeTodoReminderCheckpoint, items []personal.Commitment) (locators map[string]AttentionReminderLocator, gap bool, err error) {
	empty := func() map[string]AttentionReminderLocator { return map[string]AttentionReminderLocator{} }
	if ctx == nil {
		return nil, false, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	// Existing Brief has at most three personal partitions and B31 is already
	// bounded. Reject unexpected excessive inputs before scanning them.
	if now.IsZero() || len(items) > 3*personal.MaxRecords || len(checkpoints) > nativeTodoReminderHistoryCandidateLimit {
		return empty(), true, nil
	}
	candidates, gap := attentionCreatedReminderCandidates(now, checkpoints, items)
	if len(candidates) == 0 {
		return empty(), gap, nil
	}
	if !detachedTaskParallelObservationPlatform() || !attentionCreatedReminderPrivateDir(before) {
		return empty(), true, nil
	}
	actualPath, pathErr := assistantRoot(state)
	canonical, canonicalErr := canonicalNativePersonalRoot(path)
	if pathErr != nil || canonicalErr != nil || actualPath != path {
		return empty(), true, nil
	}
	root, info, err := openAssistantProbeRoot(path)
	if err != nil {
		return empty(), true, nil
	}
	defer func() {
		if e := root.Close(); e != nil && err == nil {
			locators, gap = empty(), true
		}
	}()
	current := func() bool {
		if !os.SameFile(before, info) || !nativePersonalRootCurrent(root, path, canonical, info) {
			return false
		}
		actual, pe := os.Lstat(path)
		pinned, re := root.Stat(".")
		return pe == nil && re == nil && attentionCreatedReminderPrivateDir(actual) && attentionCreatedReminderPrivateDir(pinned)
	}
	if !current() {
		return empty(), true, nil
	}
	seed, err := nativeTodoReminderSeed(state)
	if err != nil || seed.Category != contract.CapabilityReminder {
		return empty(), true, nil
	}
	partitionInfo, pe := root.Lstat(seed.name())
	partitionLockName := seed.name() + ".lock"
	partitionLock, le := root.Lstat(partitionLockName)
	if pe != nil || le != nil || !attentionCreatedReminderPrivateFile(partitionInfo) ||
		!attentionCreatedReminderPrivateFile(partitionLock) || !nativeTrackLockInfo(partitionLock) {
		return empty(), true, nil
	}
	partitionCurrent := func() bool {
		pi, pe := root.Lstat(seed.name())
		li, le := root.Lstat(partitionLockName)
		return pe == nil && le == nil && attentionCreatedReminderPrivateFile(pi) && attentionCreatedReminderPrivateFile(li) &&
			nativeTrackLockInfo(li) && adoptedDiscoveryInfoSame(pi, partitionInfo) &&
			adoptedDiscoveryInfoSame(li, partitionLock) && current()
	}
	first, err := attentionCreatedReminderPartition(root, canonical, seed, partitionInfo)
	if err != nil || !partitionCurrent() {
		return empty(), true, nil
	}
	type proof struct {
		anchor *nativeTodoReminderAckAnchor
		pair   AttentionReminderLocator
	}
	proofs := make([]proof, 0, len(candidates))
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if !partitionCurrent() {
			return empty(), true, nil
		}
		c := candidate.checkpoint
		h := attentionCreatedReminderAnchor(root, path, canonical, info, seed, c)
		if h == nil {
			gap = true
			continue
		}
		r, ok := nativeTodoReminderFind(first.file, c.ReminderID)
		q := NativeTodoReminderAckRequest{MandateID: c.MandateID, ReminderID: c.ReminderID}
		if !ok || !reflect.DeepEqual(r, candidate.item.Record) || r.Closed != nil ||
			!nativeTodoReminderAckRecord(c, r) || !nativeTodoReminderAckRecordValid(q, c, r, first.baseDigest) {
			gap = true
			continue
		}
		proofs = append(proofs, proof{h, AttentionReminderLocator{MandateID: q.MandateID, ReminderID: q.ReminderID}})
	}
	// Any actual reminder partition change during the bounded observation can
	// be retried only by another read; old per-record actions still use B32 CAS.
	last, err := attentionCreatedReminderPartition(root, canonical, seed, partitionInfo)
	if err != nil || !nativePersonalSnapshotsEqual(first, last) || !partitionCurrent() {
		return empty(), true, nil
	}
	locators = empty()
	for _, p := range proofs {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if !attentionCreatedReminderVerifyAnchor(p.anchor) {
			gap = true
			continue
		}
		locators[p.pair.ReminderID] = p.pair
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if !partitionCurrent() {
		return empty(), true, nil
	}
	return locators, gap, nil
}
