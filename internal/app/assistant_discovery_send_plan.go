// [INPUT]: 明确选材的离线核对摘要、本机已装配的用户连接配置。
// [OUTPUT]: 可静态核对的目标、独立两阶段预算和在档准入状态。
// [POS]: 不解引用密钥、不装配 Provider、不探测、不写记录；计划摘要不是发送授权。

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

type DiscoverySendPlanRequest struct {
	Selection                        DiscoverySelection
	Trial, InputDigest, ReviewDigest string
}

type DiscoverySendStage struct {
	RoleID                    string  `json:"role_id"`
	MaxTurns                  int     `json:"max_turns"`
	InputTokenBudget          int     `json:"input_token_budget"`
	OutputTokenBudget         int     `json:"output_token_budget"`
	GenerationMaxOutputTokens int     `json:"generation_max_output_tokens,omitempty"`
	EffectiveOutputCap        int     `json:"effective_output_cap"`
	MaxWallTime               string  `json:"max_wall_time"`
	MaxCostUSD                float64 `json:"max_cost_usd"`
	Tools                     int     `json:"tools"`
}

// DiscoverySendPlan 只展示已经静态核对的事实；reviewable 不意味着可连接、可发送。
type DiscoverySendPlan struct {
	ID                      string               `json:"id"`
	MandateID               string               `json:"mandate_id"`
	Revision                uint64               `json:"revision"`
	DecisionVersion         uint64               `json:"decision_version"`
	InputDigest             string               `json:"input_digest"`
	ReviewDigest            string               `json:"review_digest"`
	Status                  string               `json:"status"`
	Reason                  string               `json:"reason,omitempty"`
	ConnectorConfigured     bool                 `json:"connector_configured"`
	ProviderID              string               `json:"provider_id,omitempty"`
	Model                   string               `json:"model,omitempty"`
	Protocol                string               `json:"protocol,omitempty"`
	EndpointOrigin          string               `json:"endpoint_origin,omitempty"`
	EndpointDigest          string               `json:"endpoint_digest,omitempty"`
	CredentialStatus        string               `json:"credential_status"`
	AdmissionMode           string               `json:"admission_mode,omitempty"`
	AdmissionState          string               `json:"admission_state,omitempty"`
	Stages                  []DiscoverySendStage `json:"stages"`
	TotalInputTokenBudget   int                  `json:"total_input_token_budget,omitempty"`
	TotalOutputTokenBudget  int                  `json:"total_output_token_budget,omitempty"`
	TotalEffectiveOutputCap int                  `json:"total_effective_output_cap,omitempty"`
	OuterMaxWallTime        string               `json:"outer_max_wall_time,omitempty"`
	TotalMaxCostUSD         float64              `json:"total_max_cost_usd"`
	PlanReviewDigest        string               `json:"plan_review_digest,omitempty"`
}

func safeDiscoveryPlanLabel(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && strings.TrimSpace(s) == s && !hasMemoryControl(PersonalEntry{Text: s}) && string(contract.Redact([]byte(s))) == s
}

func discoveryPlanOrigin(raw string) (string, error) {
	if _, err := contract.BaseURLIdentityDigest(raw); err != nil {
		return "", err
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	origin := (&url.URL{Scheme: parsed.Scheme, Host: parsed.Host}).String()
	if !safeDiscoveryPlanLabel(origin) {
		return "", errors.New("unsafe connector origin")
	}
	return origin, nil
}
func finiteNonnegative(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 }

func validDiscoveryPlanBudget(cfg config.Config) bool {
	b := cfg.Budget
	_, err := cfg.WallTime()
	return err == nil && b.MaxTurns >= 2 && b.MaxInputTokens >= 2 && b.MaxOutputTokens >= 2 && b.MaxToolCalls >= 1 &&
		finiteNonnegative(b.MaxCostUSD) && finiteNonnegative(cfg.Pricing.InputTokenUSD) && finiteNonnegative(cfg.Pricing.OutputTokenUSD) &&
		(b.MaxCostUSD == 0 || b.MaxCostUSD/2 > 0 && cfg.Pricing.InputTokenUSD > 0 && cfg.Pricing.OutputTokenUSD > 0)
}

// 严格规范 JSON 不包含浮点；成本字面值和完整配置指纹同时绑定。
type discoverySendStageSeal struct {
	RoleID, RoleDigest, ConfigFingerprint, RequestProfile, DecisionFingerprint, EvidenceFingerprint     string
	MaxTurns, InputTokenBudget, OutputTokenBudget, GenerationMaxOutputTokens, EffectiveOutputCap, Tools int
	MaxWallTime, MaxCostUSD                                                                             string
}

func discoveryStageSeal(cfg config.Config, profile contract.ResolvedProviderProfile, seal admissionCheckSeal) (DiscoverySendStage, discoverySendStageSeal) {
	cap := cfg.Budget.MaxOutputTokens
	if declared := profile.Generation.MaxOutputTokens; declared > 0 {
		cap = min(cap, declared)
	}
	stage := DiscoverySendStage{RoleID: cfg.Agent.ID, MaxTurns: cfg.Budget.MaxTurns, InputTokenBudget: cfg.Budget.MaxInputTokens, OutputTokenBudget: cfg.Budget.MaxOutputTokens,
		GenerationMaxOutputTokens: profile.Generation.MaxOutputTokens, EffectiveOutputCap: cap, MaxWallTime: cfg.Budget.MaxWallTime, MaxCostUSD: cfg.Budget.MaxCostUSD, Tools: 0}
	return stage, discoverySendStageSeal{RoleID: stage.RoleID, RoleDigest: cfg.Agent.Fingerprint(), ConfigFingerprint: cfg.Fingerprint(), RequestProfile: seal.ProfileFingerprint,
		DecisionFingerprint: seal.DecisionFingerprint, EvidenceFingerprint: seal.EvidenceFingerprint, MaxTurns: stage.MaxTurns, InputTokenBudget: stage.InputTokenBudget,
		OutputTokenBudget: stage.OutputTokenBudget, GenerationMaxOutputTokens: stage.GenerationMaxOutputTokens, EffectiveOutputCap: stage.EffectiveOutputCap, Tools: stage.Tools,
		MaxWallTime: stage.MaxWallTime, MaxCostUSD: strconv.FormatFloat(stage.MaxCostUSD, 'g', -1, 64)}
}

func discoveryAdmissionState(err error, admitted bool) string {
	if admitted && err == nil {
		return "admitted"
	}
	switch {
	case errors.Is(err, provider.ErrNoAdmissionDecision):
		return "missing"
	case errors.Is(err, provider.ErrAdmissionRejected):
		return "rejected"
	default:
		return "invalid"
	}
}

// ReviewSelectedDiscoverySendPlan 不调用运行、探测或凭据读取入口。连接配置由
// 原生服务从用户级配置装配，不接受调用者任意地址。已有准入证据按真实门核对，
// optional 仍如实显示该模式，但没有可核验 admitted 证据时本计划保守阻断。
func (s Service) ReviewSelectedDiscoverySendPlan(ctx context.Context, state string, q DiscoverySendPlanRequest, base *config.Config, connectorStatus string) (DiscoverySendPlan, error) {
	raw, err := s.PreviewSelectedDiscovery(ctx, state, q.Trial, q.Selection)
	if err != nil {
		return DiscoverySendPlan{}, err
	}
	review, err := discoveryOfflineReviewDigest(raw, q.Selection)
	if err != nil || q.InputDigest != raw.Digest || q.ReviewDigest != review {
		return DiscoverySendPlan{}, errors.Join(errors.New("离线选材或核对摘要已变化"), err)
	}
	initial := DiscoverySendPlan{ID: raw.ID, MandateID: q.Selection.ID, Revision: q.Selection.Revision, DecisionVersion: q.Selection.DecisionVersion,
		InputDigest: raw.Digest, ReviewDigest: review, Status: "blocked", CredentialStatus: "not_checked", Stages: []DiscoverySendStage{}}
	p := initial
	finish := func(out DiscoverySendPlan, reason string) (DiscoverySendPlan, error) {
		// 配置/准入核对期间资料可能撤回，最后重新验证精确原预览。
		current, err := s.PreviewSelectedDiscovery(ctx, state, q.Trial, q.Selection)
		if err != nil || !reflect.DeepEqual(current, raw) {
			return DiscoverySendPlan{}, errors.Join(errors.New("发送计划核对期间资料变化"), err)
		}
		if err = ctx.Err(); err != nil {
			return DiscoverySendPlan{}, err
		}
		out.Reason = reason
		return out, nil
	}
	switch connectorStatus {
	case "missing_connector", "invalid_connector":
		if base != nil {
			return DiscoverySendPlan{}, errors.New("连接状态不一致")
		}
		return finish(p, connectorStatus)
	case "configured":
		if base == nil {
			return DiscoverySendPlan{}, errors.New("连接状态不一致")
		}
	default:
		return DiscoverySendPlan{}, errors.New("连接状态不可识别")
	}
	cfg := *base
	if cfg.Provider.BaseURL == "" || cfg.Provider.Model == "" {
		return finish(p, "missing_connector")
	}
	origin, err := assistantProbeOrigin(cfg.Provider.BaseURL)
	if err != nil || !safeDiscoveryPlanLabel(cfg.Provider.Model) {
		return finish(p, "invalid_connector")
	}
	profile, _, err := admissionProfile(cfg)
	if err != nil || !safeDiscoveryPlanLabel(profile.Selection.ProviderID) {
		return finish(p, "invalid_connector")
	}
	protocol := cfg.Provider.Protocol
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	if timeout, err := cfg.RequestTimeout(); err != nil || timeout <= 0 {
		return finish(p, "invalid_connector")
	}
	if profile.Selection.ProtocolID != protocol {
		return finish(p, "invalid_connector")
	}
	p.ConnectorConfigured, p.ProviderID, p.Model, p.Protocol, p.EndpointOrigin, p.EndpointDigest = true, profile.Selection.ProviderID, cfg.Provider.Model, protocol, origin, profile.Selection.EndpointDigest
	if !validDiscoveryPlanBudget(cfg) {
		return finish(p, "invalid_budget")
	}
	if err = config.Validate(cfg); err != nil {
		return finish(initial, "invalid_connector")
	}
	// Match the existing assistant stage budget/card validation to classify a
	// blocked budget before full stage assembly. Successful display still uses
	// the actual discoveryStageConfig below, never these diagnostic estimates.
	budgetBase := cfg
	budgetBase.Budget.MaxTurns = 1
	budgetBase.Budget.MaxInputTokens /= 2
	budgetBase.Budget.MaxOutputTokens /= 2
	budgetBase.Budget.MaxCostUSD /= 2
	textBudget, err := textRunConfig(budgetBase)
	if err != nil {
		return finish(p, "invalid_budget")
	}
	card, err := resolveProviderCardForProtocol(protocol, cfg.Provider.Model, config.ProviderCapabilityDeclaration(cfg))
	if err != nil || !card.StreamingUsage {
		return finish(initial, "invalid_connector")
	}
	promptLimit := min(budgetBase.Context.MaxPromptTokens, textBudget.Context.MaxPromptTokens, textBudget.Budget.MaxInputTokens)
	if card.ValidateBudget(promptLimit, textBudget.Budget.MaxOutputTokens) != nil {
		return finish(p, "invalid_budget")
	}
	planner, err := discoveryStageConfig(cfg, false)
	if err != nil {
		return finish(initial, "invalid_connector")
	}
	reviewer, err := discoveryStageConfig(cfg, true)
	if err != nil {
		return finish(initial, "invalid_connector")
	}
	// The actual adapters send the minimum stage/explicit generation ceiling.
	// Do not silently send beyond a declared capability or change its identity.
	for _, stageCfg := range []config.Config{planner, reviewer} {
		card, err := resolveProviderCard(stageCfg)
		if err != nil {
			return finish(initial, "invalid_connector")
		}
		cap := stageCfg.Budget.MaxOutputTokens
		if declared := profile.Generation.MaxOutputTokens; declared > 0 {
			cap = min(cap, declared)
		}
		if !card.StreamingUsage || cap <= 0 || (card.MaxOutputTokens > 0 && cap > card.MaxOutputTokens) || (stageCfg.Budget.MaxCostUSD > 0 && !decimalProbeCostFits(stageCfg.Budget.MaxInputTokens, cap, stageCfg.Pricing.InputTokenUSD, stageCfg.Pricing.OutputTokenUSD, stageCfg.Budget.MaxCostUSD)) {
			return finish(p, "invalid_budget")
		}
	}
	root, err := assistantRoot(state)
	if err != nil {
		return DiscoverySendPlan{}, err
	}
	hash, err := WorkspaceHash(root, planner)
	if err != nil {
		return DiscoverySendPlan{}, err
	}
	wall, _ := cfg.WallTime()
	p.OuterMaxWallTime = wall.String()
	p.AdmissionMode = cfg.Provider.Admission
	seals := []discoverySendStageSeal{}
	admissions := []admissionCheckSeal{}
	admissionStates := []string{}
	for _, stageCfg := range []config.Config{planner, reviewer} {
		if err := ctx.Err(); err != nil {
			return DiscoverySendPlan{}, err
		}
		stageProfile, _, err := admissionProfile(stageCfg)
		if err != nil {
			return finish(initial, "invalid_connector")
		}
		status, seal, gateErr := checkDiscoveryPlanAdmissionSnapshot(root, hash, stageCfg)
		state := discoveryAdmissionState(gateErr, status.Admitted)
		stage, sealed := discoveryStageSeal(stageCfg, stageProfile, seal)
		p.Stages = append(p.Stages, stage)
		seals = append(seals, sealed)
		admissions = append(admissions, seal)
		admissionStates = append(admissionStates, state)
		p.TotalInputTokenBudget += stage.InputTokenBudget
		p.TotalOutputTokenBudget += stage.OutputTokenBudget
		p.TotalEffectiveOutputCap += stage.EffectiveOutputCap
		p.TotalMaxCostUSD += stage.MaxCostUSD
	}
	// 两独立阶段使用同一个连接；阶段之间变更的准入证据不能被拼成有效计划。
	p.AdmissionState = admissionStates[0]
	if !reflect.DeepEqual(admissions[0], admissions[1]) || admissionStates[0] != admissionStates[1] {
		p.AdmissionState = "invalid"
	}
	if p.AdmissionState != "admitted" {
		reason := "admission_required"
		if p.AdmissionState == "invalid" {
			reason = "admission_invalid"
		}
		return finish(p, reason)
	}
	// 最后重核真实准入链头；旧证据已取代时不返回本次计划核对摘要。
	for i, stageCfg := range []config.Config{planner, reviewer} {
		status, current, err := checkDiscoveryPlanAdmissionSnapshot(root, hash, stageCfg)
		if err != nil || !status.Admitted || !reflect.DeepEqual(current, admissions[i]) {
			p.AdmissionState = "invalid"
			return finish(p, "admission_invalid")
		}
	}
	selection := q.Selection
	selection.StateDir = ""
	// The plan now authorizes an optional future explicit native dispatch.
	// Bind the entire current configuration in addition to its semantic
	// fingerprint, including request_timeout and other nonsemantic settings.
	full, err := json.Marshal(cfg)
	if err != nil {
		return finish(initial, "invalid_connector")
	}
	fullSum := sha256.Sum256(full)
	digest, err := canonicaljson.Fingerprint("yifold-native-discovery-send-plan-v2", struct {
		InputDigest, ReviewDigest, OriginalConfirmation, BaseConfigFingerprint, FullConfigDigest, WorkspaceHash, ProviderID, Protocol, EndpointDigest, OuterMaxWallTime, AdmissionMode string
		Selection                                                                                                                                                                      DiscoverySelection
		Stages                                                                                                                                                                         []discoverySendStageSeal
	}{raw.Digest, review, raw.ConfirmDigest, cfg.Fingerprint(), hex.EncodeToString(fullSum[:]), hash, p.ProviderID, p.Protocol, p.EndpointDigest, p.OuterMaxWallTime, p.AdmissionMode, selection, seals})
	if err != nil {
		return DiscoverySendPlan{}, err
	}
	p.Status, p.PlanReviewDigest = "reviewable", digest
	return finish(p, "")
}

// checkDiscoveryPlanAdmissionSnapshot is the fail-closed native plan gate.
// Unlike the legacy optional runtime gate, the native user-reviewed plan
// must see a real admitted chain head even when the configured mode is optional.
func checkDiscoveryPlanAdmissionSnapshot(state, hash string, cfg config.Config) (AdmissionHealth, admissionCheckSeal, error) {
	status := AdmissionHealth{Mode: cfg.Provider.Admission}
	var seal admissionCheckSeal
	profile, fp, err := admissionProfile(cfg)
	if err != nil {
		return status, seal, err
	}
	seal.ProfileFingerprint = fp
	rows, err := readProviderAdmissionPartitionPinned(state, hash, fp)
	if err != nil {
		return status, seal, err
	}
	if len(rows) == 0 {
		return status, seal, provider.ErrNoAdmissionDecision
	}
	head, err := provider.ResolveChainHead(rows)
	if err != nil || head == nil {
		return status, seal, ErrStateCorrupt
	}
	seal.DecisionFingerprint, seal.EvidenceFingerprint = head.DecisionFingerprint, head.EvidenceFingerprint
	if head.Decision != provider.DecisionAdmitted {
		return status, seal, provider.ErrAdmissionRejected
	}
	evidence, err := readProviderAdmissionEvidencePinned(state, hash, head.EvidenceFingerprint)
	if err != nil {
		return status, seal, err
	}
	if evidence.Selection != profile.Selection {
		return status, seal, provider.ErrAdmissionSelectionMismatch
	}
	status.Admitted = true
	return status, seal, nil
}
