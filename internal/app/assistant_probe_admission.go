// [INPUT]: 当前本机用户连接配置、原严格合成探测 ID、显式准入核对摘要。
// [OUTPUT]: 独立准入预览、一次性准入决定、只读原探测分区状态。
// [POS]: 不构造 Provider、不读凭据或个人材料、不运行任务；只在明确确认后记录决定。
package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

const assistantStrictProbeAdmissionReason = "用户显式确认个人助手严格连接探测准入"

// AssistantAdmissionPreview is strictly a read-only review of a single,
// completed native synthetic probe. A different digest is required for the
// explicit admission operation; successful probing does not grant admission.
type AssistantAdmissionPreview struct {
	ProbeID             string `json:"probe_id"`
	ProbePreviewDigest  string `json:"probe_preview_digest,omitempty"`
	EvidenceFingerprint string `json:"evidence_fingerprint,omitempty"`
	Status              string `json:"status"`
	Reason              string `json:"reason,omitempty"`
	ProviderID          string `json:"provider_id,omitempty"`
	Model               string `json:"model,omitempty"`
	Protocol            string `json:"protocol,omitempty"`
	EndpointOrigin      string `json:"endpoint_origin,omitempty"`
	EndpointIdentity    string `json:"endpoint_identity,omitempty"`
	AdmissionMode       string `json:"admission_mode,omitempty"`
	CurrentDecision     string `json:"current_decision,omitempty"`
	Supersedes          string `json:"supersedes,omitempty"`
	ReviewDigest        string `json:"review_digest,omitempty"`
}

// AssistantAdmissionView refers only to the original probe's profile. It
// never implies that the current connector (which may have changed) is
// admitted, and it never turns an unconfirmed candidate into a saved result.
type AssistantAdmissionView struct {
	ProbeID             string `json:"probe_id"`
	ReviewDigest        string `json:"review_digest,omitempty"`
	State               string `json:"state"`
	DecisionFingerprint string `json:"decision_fingerprint,omitempty"`
	HeadFingerprint     string `json:"head_fingerprint,omitempty"`
	HeadDecision        string `json:"head_decision,omitempty"`
}

type assistantAdmissionFacts struct {
	probe     AssistantProbeReceipt
	seal      assistantProbeSeal
	claim     *assistantProbeAdmissionClaim
	partition []provider.ProviderAdmissionDecision
	head      *provider.ProviderAdmissionDecision
}

type assistantAdmissionBinding struct {
	facts     assistantAdmissionFacts
	execution config.Config
}

// readAssistantAdmissionFacts only reads the private root, strict receipt,
// its exact original profile partition and the original claim. No ordinary
// probe evidence can substitute for an absent or incomplete strict receipt.
func readAssistantAdmissionFacts(state, id string) (assistantAdmissionFacts, string) {
	receipt, seal, err := readAssistantProbeAdmissionSeal(state, id)
	if err != nil || receipt.ProbeID != id || receipt.State != "completed" || receipt.ReservedLegs != 2 || receipt.Observation == nil || receipt.Observation.Result != ProviderProbePass || receipt.Observation.RequestCount != 2 || len(receipt.Observation.Legs) != 2 ||
		seal.ProbeID != id || seal.PreviewDigest != receipt.PreviewDigest || seal.EvidenceFingerprint == "" || seal.EvidenceFingerprint != receipt.Observation.EvidenceFingerprint {
		return assistantAdmissionFacts{}, "probe_not_completed"
	}
	for i, leg := range receipt.Observation.Legs {
		if leg.Request != i+1 || !leg.UsageKnown || leg.InputTokens <= 0 || leg.OutputTokens <= 0 || leg.TotalTokens-leg.OutputTokens != leg.InputTokens {
			return assistantAdmissionFacts{}, "probe_not_completed"
		}
	}
	facts := assistantAdmissionFacts{probe: receipt, seal: seal}
	claim, err := readAssistantProbeAdmissionClaim(state, seal)
	if err == nil {
		facts.claim = &claim
	} else if !errors.Is(err, os.ErrNotExist) {
		return assistantAdmissionFacts{}, "admission_consumed"
	}
	facts.partition, err = readAssistantProbeAdmissionPartition(state, seal)
	if err != nil {
		return assistantAdmissionFacts{}, "admission_invalid"
	}
	if len(facts.partition) > 0 {
		facts.head, err = provider.ResolveChainHead(facts.partition)
		if err != nil || facts.head == nil {
			return assistantAdmissionFacts{}, "admission_invalid"
		}
		// A valid chain head is a recorded decision, not by itself a
		// successful strict probe. Verify its actual evidence and identity,
		// preserving the preexisting maintainer decision vocabulary.
		root, err := assistantRoot(state)
		if err != nil {
			return assistantAdmissionFacts{}, "admission_invalid"
		}
		evidence, err := readProviderAdmissionEvidencePinned(root, seal.WorkspaceHash, facts.head.EvidenceFingerprint)
		if err != nil || evidence.Selection != seal.Selection {
			return assistantAdmissionFacts{}, "admission_invalid"
		}
	}
	return facts, ""
}

func assistantAdmissionPreview(ctx context.Context, state, id string, base *config.Config, connectorStatus string) (AssistantAdmissionPreview, assistantAdmissionBinding, error) {
	empty := assistantAdmissionBinding{}
	if !validAssistantProbeID(id) {
		return AssistantAdmissionPreview{}, empty, errors.New("invalid assistant probe ID")
	}
	if err := ctx.Err(); err != nil {
		return AssistantAdmissionPreview{}, empty, err
	}
	blocked := func(reason string) (AssistantAdmissionPreview, assistantAdmissionBinding, error) {
		if err := ctx.Err(); err != nil {
			return AssistantAdmissionPreview{}, empty, err
		}
		return AssistantAdmissionPreview{ProbeID: id, Status: "blocked", Reason: reason}, empty, nil
	}
	plan, binding, err := assistantProbePlan(ctx, state, id, base, connectorStatus)
	if err != nil {
		return AssistantAdmissionPreview{}, empty, err
	}
	if plan.Status != "reviewable" {
		switch plan.Reason {
		case "missing_connector", "invalid_connector":
			return blocked(plan.Reason)
		default:
			return blocked("probe_changed")
		}
	}
	facts, reason := readAssistantAdmissionFacts(state, id)
	if reason != "" {
		return blocked(reason)
	}
	profileFingerprint, err := binding.profile.Fingerprint()
	if err != nil || facts.seal.ProfileFingerprint != profileFingerprint || facts.seal.Selection != binding.profile.Selection ||
		facts.seal.PreviewDigest != plan.PreviewDigest || facts.probe.PreviewDigest != plan.PreviewDigest {
		return blocked("probe_changed")
	}
	root, err := assistantRoot(state)
	if err != nil {
		return blocked("admission_invalid")
	}
	hash, err := WorkspaceHash(root, config.Defaults())
	if err != nil || hash != facts.seal.WorkspaceHash {
		return blocked("admission_invalid")
	}
	// Re-read bounded original facts after configuration/chain checks; a
	// concurrent append, claim, or changed receipt requires a fresh preview.
	current, reason := readAssistantAdmissionFacts(state, id)
	if reason != "" {
		return blocked(reason)
	}
	if !reflect.DeepEqual(facts, current) {
		return blocked("admission_invalid")
	}
	if err = ctx.Err(); err != nil {
		return AssistantAdmissionPreview{}, empty, err
	}
	p := AssistantAdmissionPreview{
		ProbeID: id, ProbePreviewDigest: plan.PreviewDigest, EvidenceFingerprint: facts.seal.EvidenceFingerprint,
		ProviderID: plan.ProviderID, Model: plan.Model, Protocol: plan.Protocol, EndpointOrigin: plan.EndpointOrigin, EndpointIdentity: plan.EndpointIdentity,
		AdmissionMode: binding.execution.Provider.Admission, Status: "reviewable", CurrentDecision: "none",
	}
	if facts.head != nil {
		p.CurrentDecision, p.Supersedes = facts.head.Decision, facts.head.DecisionFingerprint
	}
	if facts.claim != nil {
		if facts.head != nil && facts.head.Decision == provider.DecisionAdmitted && facts.head.EvidenceFingerprint == p.EvidenceFingerprint &&
			facts.claim.Candidate.DecisionFingerprint == facts.head.DecisionFingerprint {
			p.Status = "already_admitted"
			return p, empty, nil
		}
		return blocked("admission_consumed")
	}
	if facts.head != nil && facts.head.Decision == provider.DecisionAdmitted && facts.head.EvidenceFingerprint == p.EvidenceFingerprint {
		// A prior ordinary CLI confirmation may already govern this exact
		// evidence, but must never be mistaken for a new native claim.
		p.Status = "already_admitted"
		return p, empty, nil
	}
	for _, existing := range facts.partition {
		if existing.EvidenceFingerprint == p.EvidenceFingerprint {
			return blocked("admission_consumed")
		}
	}
	p.ReviewDigest, err = canonicaljson.Fingerprint("yifold-native-assistant-admission-v1", struct {
		ProbeID, ProbePreviewDigest, ProfileFingerprint, ExecutionConfig, WorkspaceHash, ProbeClaimDigest, ProbeResultDigest, EvidenceFingerprint string
		ProbeLegDigests                                                                                                                           []string
		CurrentDecision, Supersedes, Mode, Operation, Reason                                                                                      string
	}{id, p.ProbePreviewDigest, profileFingerprint, binding.execution.Fingerprint(), facts.seal.WorkspaceHash, facts.seal.ClaimDigest, facts.seal.ResultDigest, p.EvidenceFingerprint,
		facts.seal.LegDigests, p.CurrentDecision, p.Supersedes, p.AdmissionMode, provider.DecisionAdmitted, assistantStrictProbeAdmissionReason})
	if err != nil {
		return AssistantAdmissionPreview{}, empty, errors.New("cannot fingerprint assistant admission review")
	}
	if err = ctx.Err(); err != nil {
		return AssistantAdmissionPreview{}, empty, err
	}
	return p, assistantAdmissionBinding{facts: facts, execution: binding.execution}, nil
}

func (s Service) ReviewAssistantAdmission(ctx context.Context, state, probeID string, base *config.Config, connectorStatus string) (AssistantAdmissionPreview, error) {
	p, _, err := assistantAdmissionPreview(ctx, state, probeID, base, connectorStatus)
	return p, err
}

// ConfirmAssistantAdmission serializes all product/maintainer admission
// mutations under the provider-specific lock, rechecks the exact original
// review, and durably claims one candidate before appending that candidate
// only. A claim without its candidate is unconfirmed, never resumed.
func (s Service) ConfirmAssistantAdmission(ctx context.Context, state, probeID, reviewDigest string, base *config.Config, connectorStatus string) (out AssistantAdmissionView, err error) {
	if !validAssistantProbeID(probeID) || !validAssistantProbeDigest(reviewDigest) {
		return AssistantAdmissionView{}, errors.New("invalid assistant admission confirmation")
	}
	preview, binding, err := assistantAdmissionPreview(ctx, state, probeID, base, connectorStatus)
	if err != nil {
		return AssistantAdmissionView{}, err
	}
	if preview.Status != "reviewable" || preview.ReviewDigest != reviewDigest {
		return AssistantAdmissionView{}, errors.New("assistant admission review changed or blocked")
	}
	root, err := assistantRoot(state)
	if err != nil {
		return AssistantAdmissionView{}, errors.New("assistant admission state unavailable")
	}
	rootInfo, err := os.Lstat(root)
	if err != nil || !probePrivateDirectory(rootInfo) {
		return AssistantAdmissionView{}, errors.New("assistant admission state unavailable")
	}
	mutation, err := acquireProviderMutationLock(root, binding.facts.seal.WorkspaceHash)
	if err != nil {
		return AssistantAdmissionView{}, errors.New("assistant admission mutation unavailable; review again")
	}
	defer func() {
		if mutation.Release() != nil {
			out = AssistantAdmissionView{}
			err = errors.New("assistant admission result uncertain; read original status")
		}
	}()
	current, currentBinding, err := assistantAdmissionPreview(ctx, state, probeID, base, connectorStatus)
	if err != nil {
		return AssistantAdmissionView{}, err
	}
	actualInfo, err := os.Lstat(root)
	if err != nil || !probePrivateDirectory(actualInfo) || !os.SameFile(rootInfo, actualInfo) || current != preview || current.ReviewDigest != reviewDigest ||
		!reflect.DeepEqual(binding.facts, currentBinding.facts) {
		return AssistantAdmissionView{}, errors.New("assistant admission review changed or blocked")
	}
	if err = ctx.Err(); err != nil {
		return AssistantAdmissionView{}, err
	}
	seal := currentBinding.facts.seal
	decision := provider.ProviderAdmissionDecision{
		SchemaVersion: 1, EvidenceFingerprint: seal.EvidenceFingerprint,
		Binding:  provider.AdmissionBinding{RequestProfileFingerprint: seal.ProfileFingerprint, ConfigFingerprint: currentBinding.execution.Fingerprint()},
		Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityInteractiveConfirm,
		Reason: assistantStrictProbeAdmissionReason, SupersedesDecisionFingerprint: current.Supersedes,
	}
	decision.DecisionFingerprint, err = decision.ComputeFingerprint()
	if err != nil {
		return AssistantAdmissionView{}, errors.New("cannot bind assistant admission candidate")
	}
	claim := assistantProbeAdmissionClaim{ProbeID: probeID, ReviewDigest: reviewDigest, ProbeClaimDigest: seal.ClaimDigest, ProbeResultDigest: seal.ResultDigest, ProbeLegDigests: append([]string(nil), seal.LegDigests...), Candidate: decision}
	if err = ctx.Err(); err != nil {
		return AssistantAdmissionView{}, err
	}
	reservation, err := reserveAssistantProbeAdmission(state, seal, claim)
	if err != nil {
		return AssistantAdmissionView{}, errors.New("assistant admission claim unavailable; read original status")
	}
	// Cancellation after the durable claim must not make the ID reusable.
	if err = ctx.Err(); err != nil {
		_ = reservation.Close()
		return AssistantAdmissionView{}, errors.New("assistant admission result uncertain; read original status")
	}
	appendErr := reservation.Append()
	closeErr := reservation.Close()
	if appendErr != nil || closeErr != nil {
		return AssistantAdmissionView{}, errors.New("assistant admission result uncertain; read original status")
	}
	cold, err := readAssistantProbeAdmissionReceipt(state, probeID)
	if err != nil || cold.State != "admitted" || cold.ProbeID != probeID || cold.ReviewDigest != reviewDigest || cold.DecisionFingerprint != decision.DecisionFingerprint || cold.HeadFingerprint != decision.DecisionFingerprint || cold.HeadDecision != provider.DecisionAdmitted {
		return AssistantAdmissionView{}, errors.New("assistant admission result uncertain; read original status")
	}
	return assistantAdmissionView(cold), nil
}

func assistantAdmissionView(cold assistantProbeAdmissionReceiptPrivate) AssistantAdmissionView {
	out := AssistantAdmissionView{ProbeID: cold.ProbeID, State: "unconfirmed"}
	if validAssistantProbeDigest(cold.ReviewDigest) {
		out.ReviewDigest = cold.ReviewDigest
	}
	if cold.HeadDecision == "none" && cold.HeadFingerprint == "" {
		out.HeadDecision = "none"
	}
	if (cold.HeadDecision == provider.DecisionAdmitted || cold.HeadDecision == provider.DecisionRejected) && validAssistantProbeDigest(cold.HeadFingerprint) {
		out.HeadDecision, out.HeadFingerprint = cold.HeadDecision, cold.HeadFingerprint
	}
	switch cold.State {
	case "not_started":
		out.State = "not_applied"
	case "admitted":
		if out.ReviewDigest != "" && validAssistantProbeDigest(cold.DecisionFingerprint) && out.HeadDecision == provider.DecisionAdmitted && out.HeadFingerprint == cold.DecisionFingerprint {
			out.State, out.DecisionFingerprint = "admitted", cold.DecisionFingerprint
		}
	case "historical":
		if out.ReviewDigest != "" && validAssistantProbeDigest(cold.DecisionFingerprint) && out.HeadFingerprint != "" && out.HeadFingerprint != cold.DecisionFingerprint {
			out.State, out.DecisionFingerprint = "superseded", cold.DecisionFingerprint
		}
	}
	return out
}

// ReadAssistantAdmissionStatus is historical to the original strict probe
// profile. It does not reload user connector configuration or credentials,
// and never retries an incomplete claim.
func (s Service) ReadAssistantAdmissionStatus(ctx context.Context, state, probeID string) (AssistantAdmissionView, error) {
	if !validAssistantProbeID(probeID) {
		return AssistantAdmissionView{}, errors.New("invalid assistant probe ID")
	}
	if err := ctx.Err(); err != nil {
		return AssistantAdmissionView{}, err
	}
	cold, err := readAssistantProbeAdmissionReceipt(state, probeID)
	if err != nil || cold.ProbeID != probeID {
		return AssistantAdmissionView{}, errors.New("assistant admission status unavailable")
	}
	if err = ctx.Err(); err != nil {
		return AssistantAdmissionView{}, err
	}
	return assistantAdmissionView(cold), nil
}
