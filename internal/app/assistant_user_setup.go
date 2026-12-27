// [INPUT]: 用户明确填写的初始连接和本机文件创建确认。
// [OUTPUT]: 静态专用配置预览摘要、精确一次创建的本机回执或原摘要冷读。
// [POS]: 不解析凭据、不读取现有连接正文、不加载工作区配置、不构造模型。

package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	yaml "gopkg.in/yaml.v3"
)

// AssistantUserSetupRequest 仅允许用户填写连接、环境变量名称与声明预算。
// 不接受密钥值、配置路径、工作区、工具或模型发送参数。
type AssistantUserSetupRequest struct {
	BaseURL             string  `json:"base_url"`
	Model               string  `json:"model"`
	Protocol            string  `json:"protocol"`
	APIKeyEnv           string  `json:"api_key_env"`
	MaxInputTokens      int     `json:"max_input_tokens"`
	MaxOutputTokens     int     `json:"max_output_tokens"`
	MaxWallSeconds      int     `json:"max_wall_seconds"`
	MaxCostUSD          float64 `json:"max_cost_usd"`
	InputUSDPerMillion  float64 `json:"input_usd_per_million"`
	OutputUSDPerMillion float64 `json:"output_usd_per_million"`
}

// AssistantUserSetupPreview 不回显 URL 路径或凭据名称/值。用户核对的是
// 其明确填写的原请求、实际安全 origin 与独立固定字节/确认摘要。
type AssistantUserSetupPreview struct {
	Status         string     `json:"status"`
	Reason         string     `json:"reason,omitempty"`
	ConfigDigest   string     `json:"config_digest,omitempty"`
	ReviewDigest   string     `json:"review_digest,omitempty"`
	ReviewedAt     *time.Time `json:"reviewed_at,omitempty"`
	ValidUntil     *time.Time `json:"valid_until,omitempty"`
	EndpointOrigin string     `json:"endpoint_origin,omitempty"`
}

type AssistantUserSetupConfirmRequest struct {
	AssistantUserSetupRequest
	ConfigDigest    string    `json:"config_digest"`
	ReviewDigest    string    `json:"review_digest"`
	ReviewedAt      time.Time `json:"reviewed_at"`
	ValidUntil      time.Time `json:"valid_until"`
	AllowLocalSetup bool      `json:"allow_local_setup"`
}

// AssistantUserSetupReceipt 只返回原配置摘要；冷读结果不证明当初是哪次创建。
type AssistantUserSetupReceipt struct {
	Status       string `json:"status"`
	ConfigDigest string `json:"config_digest"`
}

const assistantUserSetupWindow = 5 * time.Minute

var (
	assistantUserSetupModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/+@-]{0,255}$`)
	assistantUserSetupEnvPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	assistantUserSetupDNSLabel     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	assistantUserSetupURLPath      = regexp.MustCompile(`^[A-Za-z0-9_./~-]*$`)
	errAssistantUserSetupInvalid   = errors.New("初始助手连接配置、版本或确认无法核对")
)

// assistantUserSetupOrigin 只解析字面公开 HTTPS 或本机 literal loopback；
// 不做 DNS 查询、规范改写或外部连接，路径不允许歧义、逃逸或凭据式字符。
func assistantUserSetupOrigin(raw string) (string, bool) {
	if !nativeSourceText(raw, 2048) || strings.IndexFunc(raw, unicode.IsSpace) >= 0 || strings.ContainsAny(raw, "%\\") ||
		!strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
		return "", false
	}
	for _, r := range raw {
		if r < 0x21 || r > 0x7e {
			return "", false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil || u.RawPath != "" ||
		u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" ||
		strings.ContainsAny(raw, "?#") || strings.HasSuffix(u.Host, ":") ||
		!assistantUserSetupURLPath.MatchString(u.Path) || strings.Contains(u.Path, "//") {
		return "", false
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", false
		}
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip == nil {
		if strings.ContainsAny(u.Host, "[]") || len(host) > 253 {
			return "", false
		}
		for _, label := range strings.Split(host, ".") {
			if !assistantUserSetupDNSLabel.MatchString(label) {
				return "", false
			}
		}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", false
		}
	}
	origin, err := assistantProbeOrigin(raw)
	return origin, err == nil
}

func assistantUserSetupRate(v float64) (float64, bool) {
	if !finiteNonnegative(v) || math.Signbit(v) {
		return 0, false
	}
	rate := v / 1_000_000
	return rate, v == 0 || rate > 0
}

// ValidAssistantUserSetupRequest checks only the typed local setup request.
// The configured token and dollar totals are independent hard upper limits;
// when money is capped, the existing two-leg capped probe must fit.
func ValidAssistantUserSetupRequest(q AssistantUserSetupRequest) bool {
	if _, ok := assistantUserSetupOrigin(q.BaseURL); !ok ||
		!assistantUserSetupModelPattern.MatchString(q.Model) || !safeDiscoveryPlanLabel(q.Model) ||
		!assistantUserSetupEnvPattern.MatchString(q.APIKeyEnv) || !safeDiscoveryPlanLabel(q.APIKeyEnv) ||
		q.MaxInputTokens < 2 || q.MaxInputTokens > 1_000_000 || q.MaxOutputTokens < 2 || q.MaxOutputTokens > 1_000_000 ||
		q.MaxWallSeconds < 1 || q.MaxWallSeconds > 1800 || !finiteNonnegative(q.MaxCostUSD) || math.Signbit(q.MaxCostUSD) {
		return false
	}
	switch q.Protocol {
	case config.ProtocolOpenAIChatCompletions, config.ProtocolOpenAIResponses, config.ProtocolAnthropicMessages, config.ProtocolGeminiGenerate:
	default:
		return false
	}
	in, iok := assistantUserSetupRate(q.InputUSDPerMillion)
	out, ook := assistantUserSetupRate(q.OutputUSDPerMillion)
	return iok && ook && (q.MaxCostUSD == 0 || in > 0 && out > 0 &&
		decimalProbeCostFits(2*min(4096, q.MaxInputTokens/2), 2*min(1024, q.MaxOutputTokens/2), in, out, q.MaxCostUSD))
}

// 固定 YAML 合同。仅写明确提供的连接、声明能力、预算及价格；不会
// 持久化默认 workspace/tools/policy/prompt/profile/credential 等其他配置。
type assistantUserSetupYAML struct {
	Version  int `yaml:"version"`
	Provider struct {
		ID             string `yaml:"id"`
		Admission      string `yaml:"admission"`
		Protocol       string `yaml:"protocol"`
		BaseURL        string `yaml:"base_url"`
		Model          string `yaml:"model"`
		APIKeyEnv      string `yaml:"api_key_env"`
		RequestTimeout string `yaml:"request_timeout"`
		Capability     struct {
			ToolCalls      bool `yaml:"tool_calls"`
			StreamingUsage bool `yaml:"streaming_usage"`
		} `yaml:"capability"`
	} `yaml:"provider"`
	Budget struct {
		MaxInputTokens  int     `yaml:"max_input_tokens"`
		MaxOutputTokens int     `yaml:"max_output_tokens"`
		MaxWallTime     string  `yaml:"max_wall_time"`
		MaxCostUSD      float64 `yaml:"max_cost_usd"`
	} `yaml:"budget"`
	Pricing config.PricingConfig `yaml:"pricing"`
}

func assistantUserSetupBody(q AssistantUserSetupRequest) ([]byte, string, error) {
	if !ValidAssistantUserSetupRequest(q) {
		return nil, "", errAssistantUserSetupInvalid
	}
	var doc assistantUserSetupYAML
	doc.Version = config.CurrentVersion
	doc.Provider.ID, doc.Provider.Admission, doc.Provider.Protocol = contract.ProviderIDCustom, config.ProviderAdmissionRequired, q.Protocol
	doc.Provider.BaseURL, doc.Provider.Model, doc.Provider.APIKeyEnv, doc.Provider.RequestTimeout = q.BaseURL, q.Model, q.APIKeyEnv, "120s"
	doc.Provider.Capability.ToolCalls, doc.Provider.Capability.StreamingUsage = true, true
	doc.Budget.MaxInputTokens, doc.Budget.MaxOutputTokens = q.MaxInputTokens, q.MaxOutputTokens
	doc.Budget.MaxWallTime, doc.Budget.MaxCostUSD = strconv.Itoa(q.MaxWallSeconds)+"s", q.MaxCostUSD
	doc.Pricing.InputTokenUSD, _ = assistantUserSetupRate(q.InputUSDPerMillion)
	doc.Pricing.OutputTokenUSD, _ = assistantUserSetupRate(q.OutputUSDPerMillion)
	body, err := yaml.Marshal(doc)
	if err != nil || len(body) == 0 || len(body) > 16*1024 {
		return nil, "", errAssistantUserSetupInvalid
	}
	// 只解析刚生成的本机内存字节与静态默认值。严禁 Load、环境覆盖、
	// 实际凭据解析或读任何现有用户/工作区配置。
	cfg := config.Defaults()
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	decoder.KnownFields(true)
	var extra any
	if decoder.Decode(&cfg) != nil || decoder.Decode(&extra) != io.EOF || config.Validate(cfg) != nil ||
		cfg.Provider.ID != doc.Provider.ID || cfg.Provider.Admission != doc.Provider.Admission ||
		cfg.Provider.Protocol != q.Protocol || cfg.Provider.BaseURL != q.BaseURL ||
		cfg.Provider.Model != q.Model || cfg.Provider.APIKeyEnv != q.APIKeyEnv || cfg.Provider.RequestTimeout != "120s" ||
		cfg.Provider.Capability == nil || !cfg.Provider.Capability.ToolCalls || !cfg.Provider.Capability.StreamingUsage ||
		cfg.Budget.MaxInputTokens != q.MaxInputTokens || cfg.Budget.MaxOutputTokens != q.MaxOutputTokens ||
		cfg.Budget.MaxWallTime != doc.Budget.MaxWallTime || cfg.Budget.MaxCostUSD != doc.Budget.MaxCostUSD || cfg.Pricing != doc.Pricing {
		return nil, "", errAssistantUserSetupInvalid
	}
	if _, err := AssistantConfig(cfg, PersonalAssistant()); err != nil {
		return nil, "", errAssistantUserSetupInvalid
	}
	origin, _ := assistantUserSetupOrigin(q.BaseURL)
	return body, origin, nil
}

func assistantUserSetupProof(q AssistantUserSetupRequest, configDigest, identity string, reviewed, until time.Time) (string, error) {
	if !contract.ValidEvidenceDigest(configDigest) || !contract.ValidEvidenceDigest(identity) {
		return "", errAssistantUserSetupInvalid
	}
	// canonicaljson 不接受浮点数。绑定原规范十进制字面值以及完整 YAML
	// 字节摘要，避免浮点归一化或每百万/每 token 换算后被另一个输入替代。
	money := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	return canonicaljson.Fingerprint("yifold-assistant-user-setup-v1", struct {
		ConfigDigest, Identity, BaseURL, Model, Protocol, APIKeyEnv string
		MaxInputTokens, MaxOutputTokens, MaxWallSeconds             int
		MaxCostUSD, InputUSDPerMillion, OutputUSDPerMillion         string
		ReviewedAt, ValidUntil                                      time.Time
	}{
		configDigest, identity, q.BaseURL, q.Model, q.Protocol, q.APIKeyEnv,
		q.MaxInputTokens, q.MaxOutputTokens, q.MaxWallSeconds,
		money(q.MaxCostUSD), money(q.InputUSDPerMillion), money(q.OutputUSDPerMillion), reviewed, until,
	})
}

func assistantUserSetupTime(t time.Time) bool {
	return !t.IsZero() && t.Location() == time.UTC && t.Year() >= 1 && t.Year() <= 9999
}

func assistantUserSetupTimely(reviewed, until, now time.Time) bool {
	return assistantUserSetupTime(reviewed) && assistantUserSetupTime(until) && assistantUserSetupTime(now) &&
		until.Equal(reviewed.Add(assistantUserSetupWindow)) && !now.Before(reviewed) && now.Before(until)
}

func (s Service) PreviewAssistantUserSetup(ctx context.Context, q AssistantUserSetupRequest) (AssistantUserSetupPreview, error) {
	return s.previewAssistantUserSetup(ctx, q, time.Now)
}

func (Service) previewAssistantUserSetup(ctx context.Context, q AssistantUserSetupRequest, clock func() time.Time) (AssistantUserSetupPreview, error) {
	var empty AssistantUserSetupPreview
	if ctx == nil || clock == nil {
		return empty, errAssistantUserSetupInvalid
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	blocked := func(reason string) (AssistantUserSetupPreview, error) {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		return AssistantUserSetupPreview{Status: "blocked", Reason: reason}, nil
	}
	body, origin, err := assistantUserSetupBody(q)
	if err != nil {
		return blocked("invalid")
	}
	obs, err := observeAssistantUserSetup(ctx)
	if err != nil {
		return blocked("unsupported")
	}
	if obs.Status == "exists" {
		return blocked("existing")
	}
	if obs.Status != "missing" || !contract.ValidEvidenceDigest(obs.Identity) {
		return blocked("unsupported")
	}
	reviewed := clock().UTC()
	until := reviewed.Add(assistantUserSetupWindow).UTC()
	if !assistantUserSetupTimely(reviewed, until, reviewed) {
		return blocked("invalid")
	}
	configDigest := assistantUserSetupConfigDigest(body)
	proof, err := assistantUserSetupProof(q, configDigest, obs.Identity, reviewed, until)
	if err != nil || !contract.ValidEvidenceDigest(proof) || proof == configDigest {
		return blocked("invalid")
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	return AssistantUserSetupPreview{Status: "reviewable", ConfigDigest: configDigest, ReviewDigest: proof,
		ReviewedAt: &reviewed, ValidUntil: &until, EndpointOrigin: origin}, nil
}

func (s Service) ConfirmAssistantUserSetup(ctx context.Context, q AssistantUserSetupConfirmRequest) (AssistantUserSetupReceipt, error) {
	return s.confirmAssistantUserSetup(ctx, q, time.Now)
}

func (Service) confirmAssistantUserSetup(ctx context.Context, q AssistantUserSetupConfirmRequest, clock func() time.Time) (AssistantUserSetupReceipt, error) {
	var empty AssistantUserSetupReceipt
	if ctx == nil || clock == nil || !q.AllowLocalSetup ||
		!contract.ValidEvidenceDigest(q.ConfigDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.ConfigDigest == q.ReviewDigest {
		return empty, errAssistantUserSetupInvalid
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	// Same sticky wall-clock observation at preflight and both publication
	// edges. A regression, even within the nominal five-minute window, fails.
	var last time.Time
	regressed := false
	timely := func() bool {
		now := clock().UTC()
		if !assistantUserSetupTime(now) || !last.IsZero() && now.Before(last) {
			regressed = true
		}
		last = now
		return !regressed && assistantUserSetupTimely(q.ReviewedAt, q.ValidUntil, now)
	}
	if !timely() {
		return empty, errAssistantUserSetupInvalid
	}
	body, _, err := assistantUserSetupBody(q.AssistantUserSetupRequest)
	if err != nil || assistantUserSetupConfigDigest(body) != q.ConfigDigest {
		return empty, errAssistantUserSetupInvalid
	}
	obs, err := observeAssistantUserSetup(ctx)
	if err != nil || obs.Status != "missing" || !contract.ValidEvidenceDigest(obs.Identity) {
		return empty, errAssistantUserSetupInvalid
	}
	verify := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !timely() || assistantUserSetupConfigDigest(body) != q.ConfigDigest {
			return errAssistantUserSetupInvalid
		}
		proof, err := assistantUserSetupProof(q.AssistantUserSetupRequest, q.ConfigDigest, obs.Identity, q.ReviewedAt, q.ValidUntil)
		if err != nil || proof != q.ReviewDigest {
			return errAssistantUserSetupInvalid
		}
		return nil
	}
	if err := verify(); err != nil {
		return empty, err
	}
	actual, err := createAssistantUserSetup(ctx, obs.Identity, body, verify)
	unknown := AssistantUserSetupReceipt{Status: "unconfirmed", ConfigDigest: q.ConfigDigest}
	if errors.Is(err, errAssistantUserSetupUnconfirmed) {
		return unknown, nil
	}
	if err != nil {
		return empty, errAssistantUserSetupInvalid
	}
	if ctx.Err() != nil || regressed || actual != q.ConfigDigest {
		return unknown, nil
	}
	return AssistantUserSetupReceipt{Status: "created", ConfigDigest: q.ConfigDigest}, nil
}

// ReadAssistantUserSetupStatus 仅从当前固定用户配置路径比较原摘要。不会
// 暴露当前其它配置的摘要/正文，不重试或创建任何配置。
func (Service) ReadAssistantUserSetupStatus(ctx context.Context, configDigest string) (AssistantUserSetupReceipt, error) {
	var empty AssistantUserSetupReceipt
	if ctx == nil || !contract.ValidEvidenceDigest(configDigest) {
		return empty, errAssistantUserSetupInvalid
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	status, err := readAssistantUserSetupStatus(ctx, configDigest)
	if ce := ctx.Err(); ce != nil {
		return empty, ce
	}
	view := AssistantUserSetupReceipt{Status: "unconfirmed", ConfigDigest: configDigest}
	if err != nil {
		return view, nil
	}
	switch status {
	case "recorded":
		view.Status = "matching"
	case "not_found":
		view.Status = "absent"
	case "other":
		view.Status = "other"
	}
	return view, nil
}
