// [INPUT]: 严格探测原始回执 seal、已核链头与独立确认候选决定。
// [OUTPUT]: 单次独占准入领取，以及原分区内精确决定的冷读状态。
// [POS]: 不发送模型、不恢复旧领取；调用方须持共有 Provider mutation lock。
package app

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"sync"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

const assistantProbeAdmissionClaimName = "admission-claim.json"

type assistantProbeAdmissionClaim struct {
	ProbeID, ReviewDigest, ProbeClaimDigest, ProbeResultDigest string
	ProbeLegDigests                                            []string
	Candidate                                                  provider.ProviderAdmissionDecision
}

type assistantProbeAdmissionReceiptPrivate struct {
	State, ProbeID, ProbePreviewDigest, ReviewDigest, DecisionFingerprint, HeadFingerprint, HeadDecision, EvidenceFingerprint string
	CandidateFingerprint                                                                                                      string
}

type assistantProbeAdmissionReservation struct {
	mu         sync.Mutex
	h          *assistantProbeReadHandle
	seal       assistantProbeSeal
	claim      assistantProbeAdmissionClaim
	claimBytes []byte
	used       bool
}

func probeAdmissionSealMatches(h *assistantProbeReadHandle, seal assistantProbeSeal) bool {
	receipt, current := h.snapshot()
	return receipt.State == "completed" && reflect.DeepEqual(current, seal) && h.current()
}
func probeAdmissionClaimValid(seal assistantProbeSeal, c assistantProbeAdmissionClaim) bool {
	if c.ProbeID != seal.ProbeID || !contract.ValidEvidenceDigest(c.ReviewDigest) || (c.ReviewDigest == seal.PreviewDigest || c.ReviewDigest == seal.ClaimDigest || c.ReviewDigest == seal.ResultDigest || c.ReviewDigest == seal.EvidenceFingerprint || c.ReviewDigest == seal.ProfileFingerprint) || c.ProbeClaimDigest != seal.ClaimDigest || c.ProbeResultDigest != seal.ResultDigest || !reflect.DeepEqual(c.ProbeLegDigests, seal.LegDigests) || len(c.ProbeLegDigests) != 2 {
		return false
	}
	d := c.Candidate
	if d.EvidenceFingerprint != seal.EvidenceFingerprint || d.Binding.RequestProfileFingerprint != seal.ProfileFingerprint || !contract.ValidEvidenceDigest(d.Binding.ConfigFingerprint) || d.Decision != provider.DecisionAdmitted || d.Authority != provider.AuthorityInteractiveConfirm || d.Reason != assistantStrictProbeAdmissionReason || d.DecidedAt.Before(seal.FinishedAt) {
		return false
	}
	fp, err := d.ComputeFingerprint()
	return err == nil && contract.ValidEvidenceDigest(fp) && d.DecisionFingerprint == fp
}

func readAssistantProbeAdmissionClaimFromHandle(h *assistantProbeReadHandle, seal assistantProbeSeal) (assistantProbeAdmissionClaim, []byte, error) {
	var zero assistantProbeAdmissionClaim
	if !probeAdmissionSealMatches(h, seal) {
		return zero, nil, ErrStateCorrupt
	}
	claim, raw, err := readAssistantProbeRecord[assistantProbeAdmissionClaim](h.receipt, assistantProbeAdmissionClaimName)
	if errors.Is(err, os.ErrNotExist) {
		if _, last := h.receipt.Lstat(assistantProbeAdmissionClaimName); errors.Is(last, os.ErrNotExist) && probeAdmissionSealMatches(h, seal) {
			return zero, nil, os.ErrNotExist
		}
		return zero, nil, ErrStateCorrupt
	}
	if err != nil || !probeAdmissionClaimValid(seal, claim) || !probeAdmissionSealMatches(h, seal) {
		return zero, nil, ErrStateCorrupt
	}
	current, err := readAssistantProbeBytes(h.receipt, assistantProbeAdmissionClaimName)
	if err != nil || !bytes.Equal(current, raw) || !h.current() {
		return zero, nil, ErrStateCorrupt
	}
	return claim, raw, nil
}
func readAssistantProbeAdmissionClaim(state string, seal assistantProbeSeal) (assistantProbeAdmissionClaim, error) {
	h, err := openAssistantProbeReadHandle(state, seal.ProbeID)
	if err != nil {
		return assistantProbeAdmissionClaim{}, ErrStateCorrupt
	}
	defer h.Close()
	claim, _, err := readAssistantProbeAdmissionClaimFromHandle(h, seal)
	return claim, err
}
func readAssistantProbeAdmissionPartition(state string, seal assistantProbeSeal) ([]provider.ProviderAdmissionDecision, error) {
	h, err := openAssistantProbeReadHandle(state, seal.ProbeID)
	if err != nil {
		return nil, ErrStateCorrupt
	}
	defer h.Close()
	if !probeAdmissionSealMatches(h, seal) {
		return nil, ErrStateCorrupt
	}
	rows, err := readProviderAdmissionPartitionFromProbe(h, seal)
	if err != nil || !probeAdmissionSealMatches(h, seal) {
		return nil, ErrStateCorrupt
	}
	return rows, nil
}
func assistantProbeAdmissionCAS(rows []provider.ProviderAdmissionDecision, claim assistantProbeAdmissionClaim) bool {
	head, err := pinnedAdmissionHead(rows)
	if err != nil {
		return false
	}
	if (head == nil && claim.Candidate.SupersedesDecisionFingerprint != "") || (head != nil && head.DecisionFingerprint != claim.Candidate.SupersedesDecisionFingerprint) {
		return false
	}
	// Each probe receipt is consumable at most once even if a generic admitted/rejected decision
	// already used its exact evidence. A revoked or superseded status must use a new probe.
	for _, row := range rows {
		if row.EvidenceFingerprint == claim.Candidate.EvidenceFingerprint {
			return false
		}
	}
	return true
}

// Only the fresh handle returned after this exclusive durable claim may publish its fixed candidate.
// Existing or partially written claims are never repaired/replayed, including after a process exit.
func reserveAssistantProbeAdmission(state string, seal assistantProbeSeal, claim assistantProbeAdmissionClaim) (*assistantProbeAdmissionReservation, error) {
	if !probeAdmissionClaimValid(seal, claim) {
		return nil, ErrTaskConflict
	}
	h, err := openAssistantProbeReadHandle(state, seal.ProbeID)
	if err != nil {
		return nil, ErrStateCorrupt
	}
	fail := func(e error) (*assistantProbeAdmissionReservation, error) { _ = h.Close(); return nil, e }
	if !probeAdmissionSealMatches(h, seal) {
		return fail(ErrStateCorrupt)
	}
	rows, err := readProviderAdmissionPartitionFromProbe(h, seal)
	if err != nil || !assistantProbeAdmissionCAS(rows, claim) || !probeAdmissionSealMatches(h, seal) {
		return fail(ErrTaskConflict)
	}
	raw, err := writeAssistantProbeRecord(h.receipt, assistantProbeAdmissionClaimName, claim)
	if err != nil || !probeAdmissionSealMatches(h, seal) {
		return fail(ErrStateCorrupt)
	}
	return &assistantProbeAdmissionReservation{h: h, seal: seal, claim: claim, claimBytes: raw}, nil
}
func (r *assistantProbeAdmissionReservation) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.h == nil {
		return nil
	}
	err := r.h.Close()
	r.h = nil
	r.used = true
	return err
}
func (r *assistantProbeAdmissionReservation) Append() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.used || r.h == nil {
		return ErrTaskConflict
	}
	r.used = true
	h := r.h
	current, raw, err := readAssistantProbeAdmissionClaimFromHandle(h, r.seal)
	if err != nil || !reflect.DeepEqual(current, r.claim) || !bytes.Equal(raw, r.claimBytes) {
		return ErrStateCorrupt
	}
	rows, err := readProviderAdmissionPartitionFromProbe(h, r.seal)
	if err != nil || !assistantProbeAdmissionCAS(rows, r.claim) || !probeAdmissionSealMatches(h, r.seal) {
		return ErrTaskConflict
	}
	store, err := openPinnedProviderStoreFromBase(h.base, h.baseInfo, h.dir, r.seal.WorkspaceHash, "admission", true)
	if err != nil {
		return err
	}
	defer store.Close()
	rows, err = store.partition(r.seal.ProfileFingerprint)
	if err != nil || !assistantProbeAdmissionCAS(rows, r.claim) || !probeAdmissionSealMatches(h, r.seal) {
		return ErrTaskConflict
	}
	current, raw, err = readAssistantProbeAdmissionClaimFromHandle(h, r.seal)
	if err != nil || !reflect.DeepEqual(current, r.claim) || !bytes.Equal(raw, r.claimBytes) {
		return ErrStateCorrupt
	}
	if err = store.appendDecision(r.claim.Candidate); err != nil {
		return err
	}
	if !probeAdmissionSealMatches(h, r.seal) {
		return ErrStateCorrupt
	}
	rows, err = store.partition(r.seal.ProfileFingerprint)
	if err != nil {
		return err
	}
	head, err := pinnedAdmissionHead(rows)
	if err != nil || head == nil || !reflect.DeepEqual(*head, r.claim.Candidate) {
		return ErrStateCorrupt
	}
	current, raw, err = readAssistantProbeAdmissionClaimFromHandle(h, r.seal)
	if err != nil || !reflect.DeepEqual(current, r.claim) || !bytes.Equal(raw, r.claimBytes) || !store.current() {
		return ErrStateCorrupt
	}
	return nil
}

// Cold status never creates anything. It reads exactly the pre-claimed candidate and current original
// profile chain. It cannot reconstruct a missing claim from any matching historical evidence/decision.
func readAssistantProbeAdmissionReceipt(state, id string) (assistantProbeAdmissionReceiptPrivate, error) {
	if !validAssistantProbeID(id) {
		return assistantProbeAdmissionReceiptPrivate{}, ErrTaskConflict
	}
	out := assistantProbeAdmissionReceiptPrivate{State: "unconfirmed", ProbeID: id}
	h, err := openAssistantProbeReadHandle(state, id)
	if err != nil {
		return out, nil
	}
	defer h.Close()
	probe, seal := h.snapshot()
	if probe.State != "completed" || seal.ProbeID != id {
		return out, nil
	}
	out.ProbePreviewDigest = seal.PreviewDigest
	out.EvidenceFingerprint = seal.EvidenceFingerprint
	claim, raw, claimErr := readAssistantProbeAdmissionClaimFromHandle(h, seal)
	if claimErr != nil && !errors.Is(claimErr, os.ErrNotExist) {
		return out, nil
	}
	if claimErr == nil {
		out.ReviewDigest = claim.ReviewDigest
		out.CandidateFingerprint = claim.Candidate.DecisionFingerprint
	}
	rows, err := readProviderAdmissionPartitionFromProbe(h, seal)
	if err != nil {
		return out, nil
	}
	head, err := pinnedAdmissionHead(rows)
	if err != nil {
		return out, nil
	}
	if head != nil {
		// The latest chain head is meaningful only with its actual bounded evidence and original selection.
		store, err := openPinnedProviderStoreFromBase(h.base, h.baseInfo, h.dir, seal.WorkspaceHash, "evidence", false)
		if err != nil {
			return out, nil
		}
		ev, e := store.evidence(head.EvidenceFingerprint)
		store.Close()
		if e != nil || ev.Selection != seal.Selection {
			return out, nil
		}
		// A legacy maintenance head can record a weaker observation; this is only its recorded choice.
	}
	last, err := readProviderAdmissionPartitionFromProbe(h, seal)
	if err != nil || !reflect.DeepEqual(last, rows) || !probeAdmissionSealMatches(h, seal) {
		return out, nil
	}
	if head == nil {
		out.HeadDecision = "none"
	} else {
		out.HeadDecision = head.Decision
		out.HeadFingerprint = head.DecisionFingerprint
	}
	current, latestRaw, err := readAssistantProbeAdmissionClaimFromHandle(h, seal)
	if errors.Is(claimErr, os.ErrNotExist) {
		if errors.Is(err, os.ErrNotExist) {
			out.State = "not_started"
		}
		return out, nil
	}
	if err != nil || !reflect.DeepEqual(current, claim) || !bytes.Equal(raw, latestRaw) {
		return out, nil
	}
	for _, row := range rows {
		if row.DecisionFingerprint != claim.Candidate.DecisionFingerprint {
			continue
		}
		if !reflect.DeepEqual(row, claim.Candidate) || head == nil {
			return out, nil
		}
		out.DecisionFingerprint = row.DecisionFingerprint
		if head.DecisionFingerprint == row.DecisionFingerprint {
			out.State = "admitted"
		} else {
			out.State = "historical"
		}
		return out, nil
	}
	return out, nil
}
