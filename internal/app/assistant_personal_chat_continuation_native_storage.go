package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const nativePersonalChatContinuationPrefix = "native-turn-"
const nativePersonalChatContinuationMaxClaims = 64
const nativePersonalChatContinuationMaxEntries = 512

type nativePersonalChatContinuationClaim struct {
	nativePersonalChatClaim
	PreviousRunID                                        domain.RunID
	HistoryDigest, PriorContextDigest, FirstReviewDigest string
}
type nativePersonalChatContinuationRecord struct {
	Claim                                                nativePersonalChatClaimRecord
	PreviousRunID                                        domain.RunID
	HistoryDigest, PriorContextDigest, FirstReviewDigest string
}

func nativeContinuationRecord(c nativePersonalChatContinuationClaim) nativePersonalChatContinuationRecord {
	return nativePersonalChatContinuationRecord{nativePersonalChatRecord(c.nativePersonalChatClaim), c.PreviousRunID, c.HistoryDigest, c.PriorContextDigest, c.FirstReviewDigest}
}
func (r nativePersonalChatContinuationRecord) claim() (nativePersonalChatContinuationClaim, error) {
	c, e := r.Claim.claim()
	return nativePersonalChatContinuationClaim{c, r.PreviousRunID, r.HistoryDigest, r.PriorContextDigest, r.FirstReviewDigest}, e
}
func nativeContinuationName(previous domain.RunID) string {
	return nativePersonalChatContinuationPrefix + string(previous) + ".json"
}
func nativeContinuationNameID(name string) (domain.RunID, bool) {
	rest, ok := strings.CutPrefix(name, nativePersonalChatContinuationPrefix)
	if !ok {
		return "", false
	}
	id, ok := strings.CutSuffix(rest, ".json")
	return domain.RunID(id), ok && nativePersonalChatClaimRunID.MatchString(id)
}
func nativeContinuationClaimValid(c nativePersonalChatContinuationClaim, first nativePersonalChatClaim, canonical string) bool {
	return c.Memory == nil && nativePersonalChatClaimValid(c.nativePersonalChatClaim, canonical) && nativePersonalChatClaimRunID.MatchString(string(c.PreviousRunID)) && c.PreviousRunID != c.RunID && c.RunID != first.RunID &&
		c.ChatID == first.ChatID && c.RootDigest == first.RootDigest && c.FirstReviewDigest == first.ReviewDigest && !c.CreatedAt.Before(first.CreatedAt) &&
		c.Role == first.Role && c.ConfigFingerprint == first.ConfigFingerprint && c.AgentDigest == first.AgentDigest && c.ProfileFingerprint == first.ProfileFingerprint && c.EndpointDigest == first.EndpointDigest &&
		c.ProviderID == first.ProviderID && c.Model == first.Model && c.Protocol == first.Protocol && c.AdmissionMode == first.AdmissionMode && c.Synthetic == first.Synthetic &&
		c.MaxRequests == first.MaxRequests && c.MaxInputTokens == first.MaxInputTokens && c.MaxPromptTokens == first.MaxPromptTokens && c.MaxOutputTokens == first.MaxOutputTokens && c.MaxWallSeconds == first.MaxWallSeconds && c.MaxCostUSD == first.MaxCostUSD &&
		contract.ValidEvidenceDigest(c.HistoryDigest) && contract.ValidEvidenceDigest(c.PriorContextDigest)
}

// Open only an existing verified native first-turn claim. A generic or partly
// established CLI session is not an eligible native continuation.
func openNativePersonalChatForContinuation(ctx context.Context, state, id string) (out *nativePersonalChatHandle, found bool, err error) {
	if !assistantSessionID.MatchString(id) {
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
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) {
			current, ce := canonicalNativePersonalRoot(path)
			if ce == nil && current == canonical {
				return nil, false, nil
			}
		}
		return nil, false, ErrStateCorrupt
	}
	if e != nil {
		return nil, false, e
	}
	h := &nativePersonalChatHandle{path: path, canonical: canonical, root: root, rootInfo: info}
	defer func() {
		if err != nil || !found {
			err = errors.Join(err, h.Close())
			out = nil
		}
	}()
	if !nativePersonalRootCurrent(root, path, canonical, info) {
		return nil, false, ErrStateCorrupt
	}
	h.child, h.childInfo, e = openAssistantProbeChild(root, id)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := root.Lstat(id); errors.Is(again, os.ErrNotExist) && nativePersonalRootCurrent(root, path, canonical, info) {
			return nil, false, nil
		}
		return nil, true, ErrStateCorrupt
	}
	if e != nil {
		return nil, true, ErrStateCorrupt
	}
	h.claimInfo, e = h.child.Lstat(nativePersonalChatClaimName)
	if e != nil {
		return nil, true, ErrStateCorrupt
	}
	record, b, e := readAssistantProbeRecord[nativePersonalChatClaimRecord](h.child, nativePersonalChatClaimName)
	c, ce := record.claim()
	if e != nil || ce != nil || c.ChatID != id || !nativePersonalChatClaimValid(c, canonical) {
		return nil, true, ErrStateCorrupt
	}
	h.claim, h.raw = c, b
	if e = h.Verify(); e != nil {
		return nil, true, e
	}
	return h, true, nil
}

type nativePersonalChatContinuationHandle struct {
	first *nativePersonalChatHandle
	claim nativePersonalChatContinuationClaim
	info  os.FileInfo
	raw   []byte
}

func (h *nativePersonalChatContinuationHandle) Verify() error {
	if h == nil || h.first == nil || !nativeContinuationClaimValid(h.claim, h.first.claim, h.first.canonical) {
		return ErrStateCorrupt
	}
	if e := h.first.Verify(); e != nil {
		return e
	}
	raw, e := readAssistantProbeBytesPinned(h.first.child, nativeContinuationName(h.claim.PreviousRunID), h.info)
	if e != nil || !bytes.Equal(h.raw, raw) {
		return ErrStateCorrupt
	}
	return h.first.Verify()
}
func (h *nativePersonalChatContinuationHandle) Close() error {
	if h == nil {
		return nil
	}
	return h.first.Close()
}
func readNativeContinuationPinned(h *nativePersonalChatHandle, previous domain.RunID) (out *nativePersonalChatContinuationHandle, found bool, err error) {
	if !nativePersonalChatClaimRunID.MatchString(string(previous)) {
		return nil, false, ErrTaskConflict
	}
	if e := h.Verify(); e != nil {
		return nil, false, e
	}
	name := nativeContinuationName(previous)
	info, e := h.child.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := h.child.Lstat(name); errors.Is(again, os.ErrNotExist) && h.Verify() == nil {
			return nil, false, nil
		}
		return nil, true, ErrStateCorrupt
	}
	if e != nil {
		return nil, true, e
	}
	record, raw, e := readAssistantProbeRecord[nativePersonalChatContinuationRecord](h.child, name)
	c, ce := record.claim()
	if e != nil || ce != nil || c.PreviousRunID != previous || !nativeContinuationClaimValid(c, h.claim, h.canonical) {
		return nil, true, ErrStateCorrupt
	}
	out = &nativePersonalChatContinuationHandle{h, c, info, raw}
	if e = out.Verify(); e != nil {
		return nil, true, e
	}
	return out, true, nil
}
func nativeContinuationEntries(h *nativePersonalChatHandle) ([]domain.RunID, error) {
	if e := h.Verify(); e != nil {
		return nil, e
	}
	d, e := h.child.Open(".")
	if e != nil {
		return nil, e
	}
	names, re := d.Readdirnames(nativePersonalChatContinuationMaxEntries + 1)
	ce := d.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil || len(names) > nativePersonalChatContinuationMaxEntries {
		return nil, ErrStateCorrupt
	}
	result := make([]domain.RunID, 0)
	for _, name := range names {
		if !strings.HasPrefix(name, nativePersonalChatContinuationPrefix) {
			continue
		}
		id, ok := nativeContinuationNameID(name)
		if !ok {
			return nil, ErrStateCorrupt
		}
		result = append(result, id)
		if len(result) > nativePersonalChatContinuationMaxClaims {
			return nil, ErrStateCorrupt
		}
	}
	if e = h.Verify(); e != nil {
		return nil, e
	}
	slices.Sort(result)
	return result, nil
}

// Under the ordinary session workspace lock, the exact current completed tail
// must be independently visible and accepted by the App's native-chain proof.
// The deterministic prior-run slot then consumes this authorization forever.
func claimNativePersonalChatContinuation(ctx context.Context, state string, c nativePersonalChatContinuationClaim, verifyTail func() error) (out *nativePersonalChatContinuationHandle, err error) {
	if verifyTail == nil || !nativePersonalChatClaimRunID.MatchString(string(c.PreviousRunID)) {
		return nil, ErrTaskConflict
	}
	first, found, e := openNativePersonalChatForContinuation(ctx, state, c.ChatID)
	if e != nil || !found {
		return nil, ErrTaskConflict
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, first.Close())
			out = nil
		}
	}()
	if c.RootDigest != "" && c.RootDigest != first.claim.RootDigest {
		return nil, ErrTaskConflict
	}
	c.RootDigest = first.claim.RootDigest
	timely := func() bool { now := time.Now().UTC(); return !now.Before(c.CreatedAt) && now.Before(c.ValidUntil) }
	if !nativeContinuationClaimValid(c, first.claim, first.canonical) || !timely() {
		return nil, ErrTaskConflict
	}
	role, e := nativePersonalChatRole(c.Role)
	if e != nil || role.Fingerprint() != c.AgentDigest {
		return nil, ErrTaskConflict
	}
	dir, hash, e := assistantStorage(first.path, c.ChatID)
	if e != nil {
		return nil, e
	}
	lp := workspaceLockPath(dir, hash)
	lockInfo, e := os.Lstat(lp)
	if e != nil || !nativeTrackLockInfo(lockInfo) {
		return nil, ErrStateCorrupt
	}
	lease, e := lock.AcquireExistingPinned(lp, lockInfo)
	if e != nil {
		return nil, e
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	currentLock := func() bool {
		now, e := os.Lstat(lp)
		return e == nil && nativeTrackLockInfo(now) && os.SameFile(now, lockInfo) && first.Verify() == nil
	}
	if !currentLock() || ctx.Err() != nil || !timely() {
		return nil, ErrStateCorrupt
	}
	history, e := readAssistantHistory(ctx, dir, hash, c.ChatID)
	if e != nil || len(history) == 0 {
		return nil, ErrTaskConflict
	}
	tail := history[len(history)-1]
	if tail.RunID != c.PreviousRunID || tail.State != domain.RunCompleted || tail.ConfigFingerprint != c.ConfigFingerprint || tail.AgentDigest != c.AgentDigest || tail.CreatedAt.After(c.CreatedAt) {
		return nil, ErrTaskConflict
	}
	for _, turn := range history {
		if turn.RunID == c.RunID || turn.ConfigFingerprint != c.ConfigFingerprint || turn.AgentDigest != c.AgentDigest || turn.State != domain.RunCompleted {
			return nil, ErrTaskConflict
		}
	}
	entries, e := nativeContinuationEntries(first)
	if e != nil || len(entries) >= nativePersonalChatContinuationMaxClaims {
		return nil, ErrTaskConflict
	}
	for _, previous := range entries {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		prior, found, pe := readNativeContinuationPinned(first, previous)
		if pe != nil || !found || prior.claim.RunID == c.RunID {
			return nil, ErrTaskConflict
		}
	}
	// Even an interrupted existing deterministic slot is not available.
	if _, e = first.child.Lstat(nativeContinuationName(c.PreviousRunID)); !errors.Is(e, os.ErrNotExist) {
		return nil, ErrTaskConflict
	}
	if e = verifyTail(); e != nil {
		return nil, e
	}
	if !currentLock() || ctx.Err() != nil || !timely() {
		return nil, ErrStateCorrupt
	}
	name := nativeContinuationName(c.PreviousRunID)
	b, e := writeAssistantProbeRecord(first.child, name, nativeContinuationRecord(c))
	if e != nil {
		return nil, e
	}
	info, e := first.child.Lstat(name)
	if e != nil {
		return nil, e
	}
	h := &nativePersonalChatContinuationHandle{first, c, info, b}
	if e = h.Verify(); e != nil {
		return nil, e
	}
	return h, nil
}

func nativePersonalChatContinuationAvailable(ctx context.Context, state, chatID string, tailRunID domain.RunID) (available bool, err error) {
	if !nativePersonalChatClaimRunID.MatchString(string(tailRunID)) {
		return false, ErrTaskConflict
	}
	first, found, e := openNativePersonalChatForContinuation(ctx, state, chatID)
	if e != nil || !found {
		return false, ErrTaskConflict
	}
	defer func() { err = errors.Join(err, first.Close()) }()
	name := nativeContinuationName(tailRunID)
	_, e = first.child.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := first.child.Lstat(name); errors.Is(again, os.ErrNotExist) && first.Verify() == nil {
			return true, nil
		}
		return false, ErrStateCorrupt
	}
	if e != nil {
		return false, e
	}
	return false, first.Verify()
}

func readNativePersonalChatContinuationForPrevious(ctx context.Context, state, chatID string, previous domain.RunID) (out nativePersonalChatContinuationClaim, found bool, err error) {
	first, found, e := openNativePersonalChatForContinuation(ctx, state, chatID)
	if e != nil || !found {
		return out, found, e
	}
	defer func() {
		err = errors.Join(err, first.Close())
		if err != nil {
			out = nativePersonalChatContinuationClaim{}
		}
	}()
	h, found, e := readNativeContinuationPinned(first, previous)
	if e != nil || !found {
		return out, found, e
	}
	return h.claim, true, h.Verify()
}

// Lookup exactly one preallocated new run across a bounded number of
// deterministic predecessor slots. Any unreadable candidate may be the
// requested run; it must not become a false not-found answer.
func withNativePersonalChatContinuationRead(ctx context.Context, state, chatID string, runID domain.RunID, visit func(nativePersonalChatContinuationClaim, func() error) error) (found bool, err error) {
	if !nativePersonalChatClaimRunID.MatchString(string(runID)) || visit == nil {
		return false, ErrTaskConflict
	}
	first, found, e := openNativePersonalChatForContinuation(ctx, state, chatID)
	if e != nil || !found {
		return found, e
	}
	defer func() { err = errors.Join(err, first.Close()) }()
	entries, e := nativeContinuationEntries(first)
	if e != nil {
		return true, e
	}
	var selected *nativePersonalChatContinuationHandle
	for _, prev := range entries {
		if e = ctx.Err(); e != nil {
			return true, e
		}
		h, found, e := readNativeContinuationPinned(first, prev)
		if e != nil || !found {
			return true, ErrStateCorrupt
		}
		if h.claim.RunID == runID {
			if selected != nil {
				return true, ErrStateCorrupt
			}
			selected = h
		}
	}
	again, e := nativeContinuationEntries(first)
	if e != nil || !slices.Equal(entries, again) {
		return true, ErrStateCorrupt
	}
	if selected == nil {
		return false, first.Verify()
	}
	verify := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		return selected.Verify()
	}
	if e = verify(); e != nil {
		return true, e
	}
	if e = visit(selected.claim, verify); e != nil {
		return true, e
	}
	return true, verify()
}
