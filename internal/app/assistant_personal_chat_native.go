package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// NativePersonalChatRequest sends one explicit question to one built-in role; it cannot grant any other sources.
type NativePersonalChatRequest struct {
	Role     string `json:"role"`
	Question string `json:"question"`
}
type NativePersonalChatPreview struct {
	ChatID           string     `json:"chat_id,omitempty"`
	RunID            string     `json:"run_id,omitempty"`
	Role             string     `json:"role"`
	Question         string     `json:"question"`
	Status           string     `json:"status"`
	Reason           string     `json:"reason,omitempty"`
	ProviderID       string     `json:"provider_id,omitempty"`
	Model            string     `json:"model,omitempty"`
	Protocol         string     `json:"protocol,omitempty"`
	EndpointOrigin   string     `json:"endpoint_origin,omitempty"`
	EndpointDigest   string     `json:"endpoint_digest,omitempty"`
	AdmissionMode    string     `json:"admission_mode,omitempty"`
	AdmissionState   string     `json:"admission_state,omitempty"`
	CredentialStatus string     `json:"credential_status"`
	ReviewDigest     string     `json:"review_digest,omitempty"`
	CreatedAt        *time.Time `json:"created_at,omitempty"`
	ValidUntil       *time.Time `json:"valid_until,omitempty"`
	MaxRequests      int        `json:"max_requests,omitempty"`
	MaxInputTokens   int        `json:"max_input_tokens,omitempty"`
	MaxPromptTokens  int        `json:"max_prompt_tokens,omitempty"`
	MaxOutputTokens  int        `json:"max_output_tokens,omitempty"`
	MaxWallSeconds   int        `json:"max_wall_seconds,omitempty"`
	MaxCostUSD       float64    `json:"max_cost_usd"`
}
type NativePersonalChatConfirmRequest struct {
	NativePersonalChatRequest
	ChatID         string    `json:"chat_id"`
	RunID          string    `json:"run_id"`
	CreatedAt      time.Time `json:"created_at"`
	ValidUntil     time.Time `json:"valid_until"`
	ReviewDigest   string    `json:"review_digest"`
	AllowModelSend bool      `json:"allow_model_send"`
}
type NativePersonalChatView struct {
	ChatID       string       `json:"chat_id"`
	Status       string       `json:"status"`
	Role         string       `json:"role,omitempty"`
	ReviewDigest string       `json:"review_digest,omitempty"`
	RunID        string       `json:"run_id,omitempty"`
	Question     string       `json:"question,omitempty"`
	Answer       string       `json:"answer,omitempty"`
	ProviderID   string       `json:"provider_id,omitempty"`
	Model        string       `json:"model,omitempty"`
	Protocol     string       `json:"protocol,omitempty"`
	Verification string       `json:"verification,omitempty"`
	Usage        *ports.Usage `json:"usage,omitempty"`
	MemoryID     string       `json:"memory_id,omitempty"`
	MemoryDigest string       `json:"memory_digest,omitempty"`
}

const nativePersonalChatAnswerLimit = 128 << 10

var nativePersonalChatRunID = regexp.MustCompile("^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")
var errNativePersonalChat = errors.New("原生对话的连接、准入、问题或确认已变化，请重新核对")

func nativePersonalChatText(s string, limit int) bool {
	if len(s) > limit || !utf8.ValidString(s) || strings.TrimSpace(s) == "" || string(contract.Redact([]byte(s))) != s {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		return unicode.In(r, unicode.Bidi_Control) || unicode.IsControl(r) && r != '\n' && r != '\t'
	}) < 0
}
func validNativePersonalChatRequest(q NativePersonalChatRequest) bool {
	return (q.Role == "organizer" || q.Role == "explorer") && nativePersonalChatText(q.Question, AssistantQuestionLimit)
}
func nativePersonalChatRole(role string) (contract.AgentDefinition, error) {
	if role != "organizer" && role != "explorer" {
		return contract.AgentDefinition{}, errNativePersonalChat
	}
	for _, d := range assistant.Roles() {
		if d.ID == role {
			return config.ResolveAssistantDefinition(d)
		}
	}
	return contract.AgentDefinition{}, errNativePersonalChat
}
func nativePersonalChatExecution(base config.Config, role string) (config.Config, error) {
	d, e := nativePersonalChatRole(role)
	if e != nil {
		return config.Config{}, e
	}
	if base.Budget.MaxTurns < 1 {
		return config.Config{}, errNativePersonalChat
	}
	base.Budget.MaxTurns = 1
	if base.Provider.Protocol == "" {
		base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	}
	return AssistantConfig(base, d)
}
func nativePersonalChatQuestionDigest(question string) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-personal-chat-question-v1", question)
}

type nativePersonalChatPlan struct {
	view  NativePersonalChatPreview
	cfg   config.Config
	claim nativePersonalChatClaim
}

func prepareNativePersonalChat(ctx context.Context, state string, q NativePersonalChatRequest, chatID, runID string, created, now time.Time, base *config.Config, connector string, synthetic bool) (nativePersonalChatPlan, error) {
	var none nativePersonalChatPlan
	if !validNativePersonalChatRequest(q) || !assistantSessionID.MatchString(chatID) || !nativePersonalChatRunID.MatchString(runID) || created.IsZero() || created.After(now) || !now.Before(created.Add(5*time.Minute)) {
		return none, errNativePersonalChat
	}
	if e := ctx.Err(); e != nil {
		return none, e
	}
	p := NativePersonalChatPreview{Role: q.Role, Question: q.Question, Status: "blocked", CredentialStatus: "not_checked"}
	blocked := func(reason string) (nativePersonalChatPlan, error) {
		p.Reason = reason
		return nativePersonalChatPlan{view: p}, ctx.Err()
	}
	if connector == "missing_connector" || connector == "invalid_connector" {
		if base != nil {
			return none, errNativePersonalChat
		}
		return blocked(connector)
	}
	if connector != "configured" || base == nil {
		return none, errNativePersonalChat
	}
	if base.Provider.BaseURL == "" || base.Provider.Model == "" {
		return blocked("missing_connector")
	}
	origin, e := assistantProbeOrigin(base.Provider.BaseURL)
	if e != nil || !safeDiscoveryPlanLabel(base.Provider.Model) {
		return blocked("invalid_connector")
	}
	profile, fp, e := admissionProfile(*base)
	if e != nil || (!safeDiscoveryPlanLabel(profile.Selection.ProviderID) || len(profile.Selection.ProviderID) > 128) {
		return blocked("invalid_connector")
	}
	protocol := base.Provider.Protocol
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	if profile.Selection.ProtocolID != protocol || strictAssistantProbeStops(protocol, 2) == "" {
		return blocked("invalid_connector")
	}
	if timeout, e := base.RequestTimeout(); e != nil || timeout <= 0 {
		return blocked("invalid_connector")
	}
	p.ProviderID, p.Model, p.Protocol, p.EndpointOrigin, p.EndpointDigest, p.AdmissionMode = profile.Selection.ProviderID, base.Provider.Model, protocol, origin, profile.Selection.EndpointDigest, base.Provider.Admission
	if base.Budget.MaxTurns < 1 || base.Budget.MaxInputTokens < 1 || base.Budget.MaxOutputTokens < 1 || !finiteNonnegative(base.Budget.MaxCostUSD) || !finiteNonnegative(base.Pricing.InputTokenUSD) || !finiteNonnegative(base.Pricing.OutputTokenUSD) {
		return blocked("invalid_budget")
	}
	if config.Validate(*base) != nil {
		return blocked("invalid_connector")
	}
	if gen := base.Provider.Generation; gen != nil && gen.ToolChoice != "" && gen.ToolChoice != "auto" && gen.ToolChoice != "none" {
		return blocked("invalid_connector")
	}
	cfg, e := nativePersonalChatExecution(*base, q.Role)
	if e != nil {
		return blocked("invalid_budget")
	}
	effective := cfg.Budget.MaxOutputTokens
	if profile.Generation.MaxOutputTokens > 0 {
		effective = min(effective, profile.Generation.MaxOutputTokens)
	}
	wall, e := cfg.WallTime()
	seconds := int(wall / time.Second)
	card, ce := resolveProviderCard(cfg)
	if e != nil || ce != nil || !card.StreamingUsage || cfg.Agent == nil || cfg.Budget.MaxTurns != 1 || cfg.Budget.MaxInputTokens < 1 || cfg.Budget.MaxInputTokens > 24000 || cfg.Context.MaxPromptTokens < 1 || cfg.Context.MaxPromptTokens > cfg.Budget.MaxInputTokens || effective < 1 || effective > 4000 || seconds < 1 || seconds > 180 || card.ValidateBudget(cfg.Context.MaxPromptTokens, effective) != nil {
		return blocked("invalid_budget")
	}
	if cfg.Budget.MaxCostUSD > 0 && (cfg.Pricing.InputTokenUSD <= 0 || cfg.Pricing.OutputTokenUSD <= 0 || !decimalProbeCostFits(cfg.Budget.MaxInputTokens, effective, cfg.Pricing.InputTokenUSD, cfg.Pricing.OutputTokenUSD, cfg.Budget.MaxCostUSD)) {
		return blocked("invalid_budget")
	}
	p.MaxRequests, p.MaxInputTokens, p.MaxPromptTokens, p.MaxOutputTokens, p.MaxWallSeconds, p.MaxCostUSD = 1, cfg.Budget.MaxInputTokens, cfg.Context.MaxPromptTokens, effective, seconds, cfg.Budget.MaxCostUSD
	root, e := assistantRoot(state)
	if e != nil {
		return none, e
	}
	if info, e := os.Lstat(root); errors.Is(e, os.ErrNotExist) {
		p.AdmissionState = "missing"
		return blocked("admission_required")
	} else if e != nil || !probePrivateDirectory(info) {
		p.AdmissionState = "invalid"
		return blocked("admission_invalid")
	}
	hash, e := WorkspaceHash(root, cfg)
	if e != nil {
		return none, e
	}
	health, seal, gateErr := checkDiscoveryPlanAdmissionSnapshot(root, hash, cfg)
	p.AdmissionState = discoveryAdmissionState(gateErr, health.Admitted)
	if p.AdmissionState != "admitted" {
		if p.AdmissionState == "invalid" {
			return blocked("admission_invalid")
		}
		return blocked("admission_required")
	}
	again, current, e := checkDiscoveryPlanAdmissionSnapshot(root, hash, cfg)
	if e != nil || !again.Admitted || !reflect.DeepEqual(current, seal) || seal.ProfileFingerprint != fp {
		return blocked("admission_invalid")
	}
	full, e := json.Marshal(base)
	if e != nil {
		return none, e
	}
	execution, e := json.Marshal(cfg)
	if e != nil {
		return none, e
	}
	questionDigest, e := nativePersonalChatQuestionDigest(q.Question)
	if e != nil {
		return none, e
	}
	canonical, e := canonicalNativePersonalRoot(root)
	if e != nil {
		return none, e
	}
	created = created.UTC()
	until := created.Add(5 * time.Minute)
	p.Status = "reviewable"
	p.ChatID = chatID
	p.RunID = runID
	p.CreatedAt = &created
	p.ValidUntil = &until
	proof, e := canonicaljson.Fingerprint("yifold-native-personal-chat-review-v1", struct {
		Root, Chat, Run, Role, Question, FullBase, Execution, Config, Agent, Profile, Endpoint, Admission, Decision, Evidence, Provider, Model, Protocol string
		Created, Until                                                                                                                                   time.Time
		Input, Prompt, Output, Wall                                                                                                                      int
		Cost                                                                                                                                             string
		Synthetic                                                                                                                                        bool
	}{canonical, chatID, runID, q.Role, questionDigest, fmt.Sprintf("%x", sha256.Sum256(full)), fmt.Sprintf("%x", sha256.Sum256(execution)), cfg.Fingerprint(), cfg.Agent.Fingerprint(), fp, p.EndpointDigest, p.AdmissionMode, seal.DecisionFingerprint, seal.EvidenceFingerprint, p.ProviderID, p.Model, p.Protocol, created, until, p.MaxInputTokens, p.MaxPromptTokens, p.MaxOutputTokens, p.MaxWallSeconds, strconv.FormatFloat(p.MaxCostUSD, 'g', -1, 64), synthetic})
	if e != nil {
		return none, e
	}
	p.ReviewDigest = proof
	claim := nativePersonalChatClaim{ChatID: chatID, RunID: domain.RunID(runID), Role: q.Role, QuestionDigest: questionDigest, ReviewDigest: proof, ConfigFingerprint: cfg.Fingerprint(), AgentDigest: cfg.Agent.Fingerprint(), ProfileFingerprint: fp, EndpointDigest: p.EndpointDigest, AdmissionMode: p.AdmissionMode, AdmissionState: p.AdmissionState, AdmissionDecisionDigest: seal.DecisionFingerprint, ProviderID: p.ProviderID, Model: p.Model, Protocol: p.Protocol, CreatedAt: created, ValidUntil: until, MaxRequests: p.MaxRequests, MaxInputTokens: p.MaxInputTokens, MaxPromptTokens: p.MaxPromptTokens, MaxOutputTokens: p.MaxOutputTokens, MaxWallSeconds: p.MaxWallSeconds, MaxCostUSD: p.MaxCostUSD, Synthetic: synthetic}
	return nativePersonalChatPlan{view: p, cfg: cfg, claim: claim}, ctx.Err()
}

// PreviewNativePersonalChat 核对当前用户级模型配置、准入及实际有效限额；不会解析凭据、写文件或调用模型。
func (s Service) PreviewNativePersonalChat(ctx context.Context, state string, q NativePersonalChatRequest) (NativePersonalChatPreview, error) {
	return s.previewNativePersonalChat(ctx, state, q, loadNativeDiscoveryConfig)
}
func (s Service) previewNativePersonalChat(ctx context.Context, state string, q NativePersonalChatRequest, loader nativeDiscoveryConfigLoader) (NativePersonalChatPreview, error) {
	if !validNativePersonalChatRequest(q) || loader == nil {
		return NativePersonalChatPreview{}, errNativePersonalChat
	}
	if e := ctx.Err(); e != nil {
		return NativePersonalChatPreview{}, e
	}
	base, status := loader()
	now := time.Now().UTC()
	p, e := prepareNativePersonalChat(ctx, state, q, domain.NewID("chat"), string(domain.NewRunID()), now, now, base, status, s.NewProvider != nil)
	return p.view, e
}

// ConfirmNativePersonalChat 领取明确的一次首轮；失去结果只能冷读原编号。
func (s Service) ConfirmNativePersonalChat(ctx context.Context, state string, q NativePersonalChatConfirmRequest) (NativePersonalChatView, error) {
	return s.confirmNativePersonalChat(ctx, state, q, loadNativeDiscoveryConfig)
}
func (s Service) confirmNativePersonalChat(ctx context.Context, state string, q NativePersonalChatConfirmRequest, loader nativeDiscoveryConfigLoader) (out NativePersonalChatView, err error) {
	if !q.AllowModelSend || !validNativePersonalChatRequest(q.NativePersonalChatRequest) || !assistantSessionID.MatchString(q.ChatID) || !nativePersonalChatRunID.MatchString(q.RunID) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.ValidUntil.IsZero() || loader == nil {
		return out, errNativePersonalChat
	}
	if e := ctx.Err(); e != nil {
		return out, e
	}
	reconstruct := func(call context.Context) (nativePersonalChatPlan, error) {
		base, status := loader()
		p, e := prepareNativePersonalChat(call, state, q.NativePersonalChatRequest, q.ChatID, q.RunID, q.CreatedAt.UTC(), time.Now().UTC(), base, status, s.NewProvider != nil)
		if e != nil || p.view.Status != "reviewable" || p.view.ValidUntil == nil || !q.ValidUntil.Equal(*p.view.ValidUntil) || p.view.ReviewDigest != q.ReviewDigest {
			return nativePersonalChatPlan{}, errNativePersonalChat
		}
		return p, nil
	}
	p, e := reconstruct(ctx)
	if e != nil {
		return out, e
	}
	h, e := claimNativePersonalChat(ctx, state, p.claim)
	if e != nil {
		return out, e
	}
	unknown := nativePersonalChatUnknown(p.claim)
	defer func() {
		if e := h.Close(); e != nil {
			out, err = unknown, nil
		}
	}()
	guard := func(call context.Context) error {
		if e := call.Err(); e != nil {
			return e
		}
		if e := h.Verify(); e != nil {
			return e
		}
		current, e := reconstruct(call)
		if e != nil || !reflect.DeepEqual(current.view, p.view) || !reflect.DeepEqual(current.claim, p.claim) {
			return errNativePersonalChat
		}
		return h.Verify()
	}
	if e = guard(ctx); e != nil {
		return unknown, nil
	}
	runner := s
	runner.nativePersonalChatWire = newNativePersonalChatWire(p.claim, p.cfg.Provider.BaseURL, p.cfg.Agent.Instructions, q.Question)
	runner.nativePersonalChatGuard = guard
	run, cancel := context.WithTimeout(ctx, time.Duration(p.view.MaxWallSeconds)*time.Second)
	defer cancel()
	_, e = runner.askAssistantFirst(run, AssistantScope{StateDir: state, Config: p.cfg}, q.Question, q.ChatID, domain.RunID(q.RunID))
	if e != nil || h.Verify() != nil {
		return unknown, nil
	}
	result, e := s.ReadNativePersonalChatStatus(ctx, state, q.ChatID)
	if e != nil || result.Status != "completed" || h.Verify() != nil {
		return unknown, nil
	}
	return result, nil
}

func nativePersonalChatUnknown(c nativePersonalChatClaim) NativePersonalChatView {
	v := NativePersonalChatView{ChatID: c.ChatID, Role: c.Role, ReviewDigest: c.ReviewDigest, RunID: string(c.RunID), Status: "unconfirmed", ProviderID: c.ProviderID, Model: c.Model, Protocol: c.Protocol}
	if c.Memory != nil {
		v.MemoryID, v.MemoryDigest = c.Memory.RecordID, c.Memory.ContextDigest
	}
	return v
}
