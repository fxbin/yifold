// [INPUT]: 本机用户级连接配置、显式探测 ID 与单次预览摘要。
// [OUTPUT]: 合成工具回路的静态预算计划和一次领取后的原始冷读回执。
// [POS]: 预览不解引用凭据或写状态，确认只发固定合成内容；探测成功不代表准入。
package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// AssistantProbePlan is a static preview of two fixed synthetic requests;
// input budgets are observed post-use limits, not guaranteed pre-token counts.
// It never exposes the endpoint path, environment slot, raw configuration,
// or credential values, and it is separate from model-send/admission plans.
type AssistantProbePlan struct {
	ProbeID                   string  `json:"probe_id"`
	Status                    string  `json:"status"`
	Reason                    string  `json:"reason,omitempty"`
	PreviewDigest             string  `json:"preview_digest,omitempty"`
	ProviderID                string  `json:"provider_id,omitempty"`
	Model                     string  `json:"model,omitempty"`
	Protocol                  string  `json:"protocol,omitempty"`
	EndpointOrigin            string  `json:"endpoint_origin,omitempty"`
	EndpointIdentity          string  `json:"endpoint_identity,omitempty"`
	CredentialStatus          string  `json:"credential_status"`
	MaxRequests               int     `json:"max_requests"`
	PerRequestMaxOutputTokens int     `json:"per_request_max_output_tokens"`
	TotalMaxOutputTokens      int     `json:"total_max_output_tokens"`
	PerRequestMaxInputTokens  int     `json:"per_request_max_input_tokens"`
	TotalMaxInputTokens       int     `json:"total_max_input_tokens"`
	MaxWallSeconds            int     `json:"max_wall_seconds"`
	TotalMaxCostUSD           float64 `json:"total_max_cost_usd"`
}

func validAssistantProbeID(id string) bool {
	if len(id) != len("probe_")+32 || !strings.HasPrefix(id, "probe_") {
		return false
	}
	for _, c := range id[len("probe_"):] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func newAssistantProbeID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("cannot allocate probe ID")
	}
	return "probe_" + hex.EncodeToString(b[:]), nil
}

func validAssistantProbeDigest(digest string) bool {
	return len(digest) == len("sha256:")+64 && strings.HasPrefix(digest, "sha256:") && strings.TrimLeft(digest[len("sha256:"):], "0123456789abcdef") == ""
}

func assistantProbeOrigin(raw string) (string, error) {
	origin, err := discoveryPlanOrigin(raw)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || strings.Contains(raw, "#") {
		return "", errors.New("unsafe probe endpoint")
	}
	// Plaintext is only permitted to a literal loopback address. A DNS name
	// (even localhost) must not resolve a plaintext credential to another host.
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !(ip != nil && ip.IsLoopback()) {
			return "", errors.New("insecure probe endpoint")
		}
	}
	return origin, nil
}

// decimalProbeCostFits uses the configured decimal rates and the full two-leg
// caps, so a missing price or an overflowing estimate cannot silently pass.
func decimalProbeCostFits(input, output int, inputRate, outputRate, budget float64) bool {
	rat := func(v float64) *big.Rat {
		n, _ := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
		return n
	}
	in, out, limit := rat(inputRate), rat(outputRate), rat(budget)
	if in == nil || out == nil || limit == nil {
		return false
	}
	in.Mul(in, big.NewRat(int64(input), 1))
	out.Mul(out, big.NewRat(int64(output), 1))
	return in.Add(in, out).Cmp(limit) <= 0
}

// ReviewAssistantProbe allows a user to inspect a fixed, synthetic probe
// for their assistant connector without looking up a credential or provider.
func (s Service) ReviewAssistantProbe(ctx context.Context, state, probeID string, base *config.Config, connectorStatus string) (AssistantProbePlan, error) {
	if probeID == "" {
		var err error
		probeID, err = newAssistantProbeID()
		if err != nil {
			return AssistantProbePlan{}, err
		}
	}
	p, _, err := assistantProbePlan(ctx, state, probeID, base, connectorStatus)
	return p, err
}

type assistantProbePlanBinding struct {
	profile   contract.ResolvedProviderProfile
	execution config.Config
}

func assistantProbePlan(ctx context.Context, state, probeID string, base *config.Config, connectorStatus string) (AssistantProbePlan, assistantProbePlanBinding, error) {
	empty := assistantProbePlanBinding{}
	if !validAssistantProbeID(probeID) {
		return AssistantProbePlan{}, empty, errors.New("invalid assistant probe ID")
	}
	if err := ctx.Err(); err != nil {
		return AssistantProbePlan{}, empty, err
	}
	initial := AssistantProbePlan{ProbeID: probeID, Status: "blocked", CredentialStatus: "not_checked"}
	p := initial
	blocked := func(plan AssistantProbePlan, reason string) (AssistantProbePlan, assistantProbePlanBinding, error) {
		if err := ctx.Err(); err != nil {
			return AssistantProbePlan{}, empty, err
		}
		plan.Reason = reason
		return plan, empty, nil
	}
	switch connectorStatus {
	case "missing_connector", "invalid_connector":
		if base != nil {
			return AssistantProbePlan{}, empty, errors.New("inconsistent assistant connector state")
		}
		return blocked(initial, connectorStatus)
	case "configured":
		if base == nil {
			return AssistantProbePlan{}, empty, errors.New("inconsistent assistant connector state")
		}
	default:
		return AssistantProbePlan{}, empty, errors.New("invalid assistant connector state")
	}
	cfg := *base
	if cfg.Provider.BaseURL == "" || cfg.Provider.Model == "" {
		return blocked(initial, "missing_connector")
	}
	origin, err := assistantProbeOrigin(cfg.Provider.BaseURL)
	if err != nil || !safeDiscoveryPlanLabel(cfg.Provider.Model) {
		return blocked(initial, "invalid_connector")
	}
	profile, profileFingerprint, err := admissionProfile(cfg)
	if err != nil || !safeDiscoveryPlanLabel(profile.Selection.ProviderID) {
		return blocked(initial, "invalid_connector")
	}
	protocol := cfg.Provider.Protocol
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	if profile.Selection.ProtocolID != protocol {
		return blocked(initial, "invalid_connector")
	}
	switch protocol {
	case config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses, config.ProtocolGeminiGenerate:
	default:
		return blocked(initial, "invalid_connector")
	}
	if profile.Generation.ToolChoice != "" && profile.Generation.ToolChoice != contract.GenerationToolChoiceAuto {
		return blocked(initial, "invalid_connector")
	}
	timeout, err := cfg.RequestTimeout()
	if err != nil || timeout <= 0 {
		return blocked(initial, "invalid_connector")
	}
	p.ProviderID, p.Model, p.Protocol, p.EndpointOrigin, p.EndpointIdentity = profile.Selection.ProviderID, cfg.Provider.Model, protocol, origin, profile.Selection.EndpointDigest
	b := cfg.Budget
	wall, err := cfg.WallTime()
	if err != nil || wall < time.Second || b.MaxTurns < 2 || b.MaxToolCalls < 1 || b.MaxInputTokens < 2 || b.MaxOutputTokens < 2 || !finiteNonnegative(b.MaxCostUSD) || !finiteNonnegative(cfg.Pricing.InputTokenUSD) || !finiteNonnegative(cfg.Pricing.OutputTokenUSD) {
		return blocked(p, "invalid_budget")
	}
	inCap, outCap := min(4096, b.MaxInputTokens/2), min(1024, b.MaxOutputTokens/2)
	if generation := profile.Generation.MaxOutputTokens; generation > 0 {
		outCap = min(outCap, generation)
	}
	card, err := resolveProviderCardForProtocol(protocol, cfg.Provider.Model, config.ProviderCapabilityDeclaration(cfg))
	if err != nil || !card.ToolCalls || !card.StreamingUsage {
		return blocked(initial, "invalid_connector")
	}
	if inCap < 1 || outCap < 1 || card.ValidateBudget(inCap, outCap) != nil || card.ContextWindowTokens > 0 && inCap+outCap > card.ContextWindowTokens {
		return blocked(p, "invalid_budget")
	}
	if b.MaxCostUSD > 0 {
		if cfg.Pricing.InputTokenUSD <= 0 || cfg.Pricing.OutputTokenUSD <= 0 {
			return blocked(p, "pricing_unavailable")
		}
		if !decimalProbeCostFits(2*inCap, 2*outCap, cfg.Pricing.InputTokenUSD, cfg.Pricing.OutputTokenUSD, b.MaxCostUSD) {
			return blocked(p, "insufficient_budget")
		}
	}
	if config.Validate(cfg) != nil {
		return blocked(initial, "invalid_connector")
	}
	// The normalized semantic fingerprint is retained; also bind the complete
	// supplied configuration (including timeout and otherwise nonsemantic
	// details) to prevent stale review from being used after a connector edit.
	full, err := json.Marshal(cfg)
	if err != nil {
		return blocked(initial, "invalid_connector")
	}
	fullSum := sha256.Sum256(full)
	// The loader returns the user connector base, not an assistant role.
	// Assemble a private, tool-free assistant config before claiming anything;
	// the probe still sends only its fixed synthetic prompt and one no-op tool.
	normalized := cfg
	normalized.Provider.Protocol = protocol
	execution, err := AssistantConfig(normalized, PersonalAssistant())
	if err != nil || execution.Preset != config.PresetAssistant {
		return blocked(initial, "invalid_connector")
	}
	actualProfile, actualFingerprint, err := admissionProfile(execution)
	if err != nil || actualFingerprint != profileFingerprint {
		return blocked(initial, "invalid_connector")
	}
	refSum := sha256.Sum256([]byte(cfg.Provider.APIKeyEnv))
	root, err := assistantRoot(state)
	if err != nil {
		return AssistantProbePlan{}, empty, errors.New("assistant probe state is unavailable")
	}
	p.Status = "reviewable"
	p.MaxRequests, p.PerRequestMaxOutputTokens, p.TotalMaxOutputTokens, p.PerRequestMaxInputTokens, p.TotalMaxInputTokens = 2, outCap, 2*outCap, inCap, 2*inCap
	p.MaxWallSeconds, p.TotalMaxCostUSD = int(min(wall, 180*time.Second)/time.Second), b.MaxCostUSD
	p.PreviewDigest, err = canonicaljson.Fingerprint("yifold-native-assistant-probe-v1", struct {
		ProbeID, StateRoot, ConfigFingerprint, FullConfig, ExecutionFingerprint, Profile, CredentialRef string
		MaxRequests, OutputPerRequest, OutputTotal, InputPerRequest, InputTotal, WallSeconds            int
		CostUSD, SyntheticContract                                                                      string
	}{probeID, root, cfg.Fingerprint(), hex.EncodeToString(fullSum[:]), execution.Fingerprint(), profileFingerprint, hex.EncodeToString(refSum[:]), p.MaxRequests, outCap, 2 * outCap, inCap, 2 * inCap, p.MaxWallSeconds, strconv.FormatFloat(b.MaxCostUSD, 'g', -1, 64), "contract_probe-value-7-final-ok-v1"})
	if err != nil {
		return AssistantProbePlan{}, empty, errors.New("cannot fingerprint assistant probe plan")
	}
	if err = ctx.Err(); err != nil {
		return AssistantProbePlan{}, empty, err
	}
	return p, assistantProbePlanBinding{profile: actualProfile, execution: execution}, nil
}

// ConfirmAssistantProbe revalidates the exact preview, then exclusively claims
// its ID before reading credentials, constructing any Provider or requesting
// anything. Unconfirmed claims are never resumed or automatically repeated.
func (s Service) ConfirmAssistantProbe(ctx context.Context, state, probeID, previewDigest string, base *config.Config, connectorStatus string) (AssistantProbeReceipt, error) {
	if !validAssistantProbeID(probeID) || !validAssistantProbeDigest(previewDigest) {
		return AssistantProbeReceipt{}, errors.New("invalid assistant probe confirmation")
	}
	p, binding, err := assistantProbePlan(ctx, state, probeID, base, connectorStatus)
	if err != nil {
		return AssistantProbeReceipt{}, err
	}
	if p.Status != "reviewable" || p.PreviewDigest != previewDigest {
		return AssistantProbeReceipt{}, errors.New("assistant probe review has changed or is blocked")
	}
	if err = ctx.Err(); err != nil {
		return AssistantProbeReceipt{}, err
	}
	reservation, err := reserveAssistantProbe(state, p, binding.profile)
	if err != nil {
		return AssistantProbeReceipt{}, errors.New("assistant probe claim unavailable; read original receipt")
	}
	// Nothing before this point may construct a Provider. The strict runner
	// uses the frozen configuration and bounds every physical request.
	if ctx.Err() == nil {
		runCtx, cancel := context.WithTimeout(ctx, time.Duration(p.MaxWallSeconds)*time.Second)
		ob, runErr := s.runStrictAssistantProbe(runCtx, reservation.Root(), binding.execution, p, reservation.recordLeg)
		cancel()
		if runErr == nil {
			finishState := ""
			switch ob.Result {
			case ProviderProbePass:
				finishState = "completed"
			case ProviderProbeFail:
				finishState = "failed"
			}
			if finishState != "" {
				// Failed settlement is intentionally not repaired/replayed;
				// the receipt's actual durable state is authoritative.
				_ = reservation.finish(ob, finishState)
			}
		}
	}
	if err = reservation.Close(); err != nil {
		return AssistantProbeReceipt{}, errors.New("assistant probe settlement uncertain; read original receipt")
	}
	out, err := readAssistantProbeReceipt(state, probeID)
	if err != nil || out.ProbeID != probeID || out.PreviewDigest != previewDigest || out.State == "not_started" {
		return AssistantProbeReceipt{}, errors.New("assistant probe result uncertain; read original receipt")
	}
	return out, nil
}

// ReadAssistantProbeStatus never reloads configuration, creates directories,
// requests a model, or reconstructs a missing result from later evidence.
func (s Service) ReadAssistantProbeStatus(ctx context.Context, state, probeID string) (AssistantProbeReceipt, error) {
	if !validAssistantProbeID(probeID) {
		return AssistantProbeReceipt{}, errors.New("invalid assistant probe ID")
	}
	if err := ctx.Err(); err != nil {
		return AssistantProbeReceipt{}, err
	}
	receipt, err := readAssistantProbeReceipt(state, probeID)
	if err != nil {
		return AssistantProbeReceipt{}, errors.New("assistant probe receipt unavailable")
	}
	if err = ctx.Err(); err != nil {
		return AssistantProbeReceipt{}, err
	}
	return receipt, nil
}
