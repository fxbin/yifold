package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/adapters/provider/openaicompat"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	goalDAGNativeInitialRemoteBaseV1          = "https://api.minimax.cn/v1"
	goalDAGNativeInitialRemoteEndpointV1      = goalDAGNativeInitialRemoteBaseV1 + "/chat/completions"
	goalDAGNativeInitialRemoteAddressV1       = "api.minimax.cn:443"
	goalDAGNativeInitialRemoteCredentialRefV1 = "MINIMAX_API_KEY"
	// A deliberately nonsecret literal. The mode cannot read any env slot.
	goalDAGNativeInitialFixtureRefV1    = "YIFOLD_NATIVE_WIRE_FIXTURE_ONLY"
	goalDAGNativeInitialFixtureBearerV1 = "yifold-local-synthetic-fixture-not-a-secret"
)

// Factual review only. The future original live owner must rederive every
// supplied identity and admission seal from the authoritative stores; a
// digest or deserialized review alone never gives transport or credentials.
type goalDAGNativeInitialRemoteReviewFactsV1 struct {
	Version                                                          int
	TrialID                                                          string
	SourceDigest, BinaryDigest, FixtureDigest                        string
	GraphDigest, MandateDigest, RosterDigest, SelectionDigest        string
	Subject                                                          contract.ScopedPermissionSubjectV1
	CreationEventID, ReviewedPlanDigest, PhysicalScopeDigest         string
	LiteralPath, LiteralMode, InitialPreimage                        string
	MaxRequests                                                      uint64
	MaxInputTokens, MaxOutputTokens, MaxRequestOutputTokens          int
	ReviewedAt, ExpiresAt                                            time.Time
	HumanReviewDigest                                                string
	SystemPromptDigest, TaskPromptDigest, RequestCanonicalBodyDigest string
	RequestCanonicalBodyBytes                                        int
}

type goalDAGNativeInitialRemoteReviewV1 struct {
	Facts                                                                       goalDAGNativeInitialRemoteReviewFactsV1
	ProviderID, Protocol, Model, Endpoint                                       string
	ConfigFingerprint, CredentialRefDigest, ProfileFingerprint, CardFingerprint string
	Admission                                                                   admissionCheckSeal
	Digest                                                                      string
}

func newGoalDAGNativeInitialRemoteReviewV1(cfg config.Config, facts goalDAGNativeInitialRemoteReviewFactsV1, admission admissionCheckSeal, now time.Time) (goalDAGNativeInitialRemoteReviewV1, error) {
	return newGoalDAGNativeInitialReviewedWireFactsV1(cfg, facts, admission, now, nil)
}

// Separate literal local synthetic review framing. The direct remote
// constructor above never accepts this fixture or its distinct digest.
func newGoalDAGNativeInitialReviewedWireFactsV1(cfg config.Config, facts goalDAGNativeInitialRemoteReviewFactsV1, admission admissionCheckSeal, now time.Time, fixture *goalDAGNativeInitialCredentialedLoopbackV1) (goalDAGNativeInitialRemoteReviewV1, error) {
	var zero goalDAGNativeInitialRemoteReviewV1
	p := cfg.Provider
	endpoint, framing := goalDAGNativeInitialRemoteEndpointV1, "yifold.goal-dag.native-initial-remote-review.v1"
	if fixture == nil {
		if p.BaseURL != goalDAGNativeInitialRemoteBaseV1 || p.APIKeyEnv != goalDAGNativeInitialRemoteCredentialRefV1 ||
			(p.Model != "MiniMax-M3.1-Flash" && p.Model != "DeepSeek-Flash") {
			return zero, ErrTaskConflict
		}
	} else {
		if !fixture.valid(cfg, fixture.review) {
			return zero, ErrTaskConflict
		}
		endpoint, framing = fixture.review.endpoint, "yifold.goal-dag.native-initial-credentialed-fixture-review.v1"
	}
	if p.Protocol != config.ProtocolOpenAIChatCompletions || p.ID != contract.ProviderIDCustom ||
		p.Admission != config.ProviderAdmissionRequired || p.Use != "" || len(p.Presets) != 0 ||
		cfg.Preset != config.PresetCoding || cfg.Prompt != (config.PromptConfig{}) || cfg.Context.TaskHandoff != nil || cfg.Agent != nil || len(cfg.AssistantAccess) != 0 || !cfg.Tools.FileEditOnly || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "deny" ||
		cfg.Context.AutoCompact || cfg.Context.AdaptiveProtectedPrefix || cfg.Budget.MaxApprovalWaitSeconds != 0 ||
		len(cfg.Verification.Commands) != 0 || cfg.Verification.AutoAfterPatch ||
		(cfg.Context.DecisionCheckpoint != nil && cfg.Context.DecisionCheckpoint.Enabled) ||
		config.Validate(cfg) != nil {
		return zero, ErrTaskConflict
	}
	// B351 supports the closed OpenAI body with only an optional max token
	// declaration. A remote review may not silently add sampling or tool choice.
	g := p.Generation
	if g != nil && (g.TemperatureMilli != nil || g.TopPMilli != nil || g.ReasoningEffort != "" || g.ToolChoice != "" || g.MaxOutputTokens != nil && *g.MaxOutputTokens <= 0) {
		return zero, ErrTaskConflict
	}
	out := cfg.Budget.MaxOutputTokens
	reqOut := out
	if g != nil && g.MaxOutputTokens != nil {
		reqOut = min(reqOut, *g.MaxOutputTokens)
	}
	timeout, e := cfg.RequestTimeout()
	if e != nil || timeout <= 0 || timeout > 120*time.Second || facts.Version != 1 ||
		!facts.Subject.Valid() || facts.Subject.Role != "worker" || facts.Subject.ConfigFingerprint != cfg.Fingerprint() ||
		!validNativeInitialRemoteIdentifierV1(facts.TrialID, "trial_") || !validNativeInitialRemoteIdentifierV1(facts.CreationEventID, "evt_") ||
		!validNativeInitialRemoteIdentifierV1(facts.Subject.RunID, "run_") || !validNativeInitialRemoteIdentifierV1(facts.Subject.SessionID, "session_") ||
		!validNativeInitialRemoteIdentifierV1(facts.Subject.TaskID, "task_") || facts.CreationEventID == facts.Subject.RunID ||
		!contract.ValidScopedPermissionPathV1(facts.LiteralPath) || facts.LiteralMode != "create" || facts.InitialPreimage != "absent" ||
		facts.MaxRequests != 1 || facts.MaxInputTokens != cfg.Budget.MaxInputTokens || facts.MaxInputTokens <= 0 ||
		facts.MaxOutputTokens != out || out <= 0 || facts.MaxRequestOutputTokens != reqOut || reqOut <= 0 || facts.RequestCanonicalBodyBytes <= 0 || facts.RequestCanonicalBodyBytes > goalDAGNativeInitialWireMaxV1 ||
		now.IsZero() || facts.ReviewedAt.IsZero() || facts.ReviewedAt.Location() != time.UTC || facts.ExpiresAt.Location() != time.UTC ||
		facts.ReviewedAt.After(now) || !facts.ExpiresAt.After(now) || facts.ExpiresAt.Sub(facts.ReviewedAt) > 24*time.Hour {
		return zero, ErrTaskConflict
	}
	for _, d := range []string{facts.SourceDigest, facts.BinaryDigest, facts.FixtureDigest, facts.GraphDigest, facts.MandateDigest, facts.RosterDigest, facts.SelectionDigest, facts.ReviewedPlanDigest, facts.PhysicalScopeDigest, facts.HumanReviewDigest, facts.SystemPromptDigest, facts.TaskPromptDigest, facts.RequestCanonicalBodyDigest, admission.ProfileFingerprint, admission.DecisionFingerprint, admission.EvidenceFingerprint} {
		if !contract.ValidEvidenceDigest(d) {
			return zero, ErrTaskConflict
		}
	}
	card, e := resolveRunProviderCard(cfg)
	if e != nil || !card.ToolCalls || !card.StreamingUsage || len(card.StopReasons) == 0 || card.MaxOutputTokens <= 0 || reqOut > card.MaxOutputTokens || card.ContextWindowTokens <= 0 {
		return zero, ErrTaskConflict
	}
	profile, pf, e := admissionProfile(cfg)
	if e != nil || pf != admission.ProfileFingerprint || !contract.ValidEvidenceDigest(profile.CapabilityFingerprint) {
		return zero, ErrTaskConflict
	}
	r := goalDAGNativeInitialRemoteReviewV1{
		Facts: facts, ProviderID: p.ID, Protocol: p.Protocol, Model: p.Model, Endpoint: endpoint,
		ConfigFingerprint: cfg.Fingerprint(), CredentialRefDigest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(p.APIKeyEnv))),
		ProfileFingerprint: pf, CardFingerprint: profile.CapabilityFingerprint, Admission: admission,
	}
	if fixture == nil {
		r.Digest, e = canonicaljson.Fingerprint(framing, r)
	} else {
		r.Digest, e = canonicaljson.Fingerprint(framing, struct {
			Review            goalDAGNativeInitialRemoteReviewV1
			CertificateSHA256 string
		}{r, fmt.Sprintf("sha256:%x", sha256.Sum256(fixture.review.certDER))})
	}
	if e != nil {
		return zero, ErrTaskConflict
	}
	return r, nil
}
func (r goalDAGNativeInitialRemoteReviewV1) matches(cfg config.Config, observed goalDAGNativeInitialRemoteReviewFactsV1, actual admissionCheckSeal, expected string, now time.Time) bool {
	if !contract.ValidEvidenceDigest(expected) || r.Digest != expected {
		return false
	}
	x, e := newGoalDAGNativeInitialRemoteReviewV1(cfg, observed, actual, now)
	return e == nil && reflect.DeepEqual(x, r)
}

// Re-derive the exact canonical body from the original reviewed request and
// durable Attempt. The caller still must prove current live authority.
func (r goalDAGNativeInitialRemoteReviewV1) matchesInitialRequest(cfg config.Config, req ports.ModelRequest, attempt ports.ModelAttempt, system, task string, tools []ports.ToolSpec) bool {
	if r.ConfigFingerprint != cfg.Fingerprint() || r.Model != cfg.Provider.Model || r.Facts.Subject.RunID != string(attempt.RunID) ||
		attempt.RemainingOutput != r.Facts.MaxOutputTokens || fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(system))) != r.Facts.SystemPromptDigest ||
		fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(task))) != r.Facts.TaskPromptDigest {
		return false
	}
	raw, e := goalDAGNativeInitialWireExpectedV1(cfg, req, attempt, system, task, tools)
	return e == nil && len(raw) == r.Facts.RequestCanonicalBodyBytes && fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) == r.Facts.RequestCanonicalBodyDigest
}
func validNativeInitialRemoteIdentifierV1(s, prefix string) bool {
	if !strings.HasPrefix(s, prefix) || len(s) <= len(prefix) || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Pure address selection, not a resolver or transport. The future live
// direct transport may call one DNS lookup for this exact reviewed hostname,
// reject the entire answer if any entry is not public IPv4, and dial the
// returned literal once. No aliases, IPv6, or second-choice retry here.
func goalDAGNativeInitialRemoteDialTargetV1(address string, answers []netip.Addr) (string, error) {
	if address != goalDAGNativeInitialRemoteAddressV1 || len(answers) == 0 || len(answers) > 32 {
		return "", ErrTaskConflict
	}
	seen := map[netip.Addr]bool{}
	for _, ip := range answers {
		if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || seen[ip] {
			return "", ErrTaskConflict
		}
		for _, b := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
			if netip.MustParsePrefix(b).Contains(ip) {
				return "", ErrTaskConflict
			}
		}
		seen[ip] = true
	}
	return netip.AddrPortFrom(answers[0], 443).String(), nil
}

// Pure resolver seam for fixtures; the caller supplies a resolver. No default
// system lookup, actual remote dial, or fallback is available in this slice.
func goalDAGNativeInitialRemoteResolveOnceV1(ctx context.Context, address string, lookup func(context.Context, string, string) ([]netip.Addr, error)) (string, error) {
	if ctx == nil || ctx.Err() != nil || address != goalDAGNativeInitialRemoteAddressV1 || lookup == nil {
		return "", ErrTaskConflict
	}
	answers, e := lookup(ctx, "ip4", "api.minimax.cn")
	if e != nil || ctx.Err() != nil {
		return "", ErrTaskConflict
	}
	return goalDAGNativeInitialRemoteDialTargetV1(address, answers)
}

// Explicit fixture discriminant, never usable as a direct remote review.
// It has no secret resolver and holds the existing exact loopback certificate.
type goalDAGNativeInitialCredentialedLoopbackV1 struct {
	self   *goalDAGNativeInitialCredentialedLoopbackV1
	review *goalDAGNativeInitialWireReviewV1
}

func newGoalDAGNativeInitialCredentialedLoopbackV1(cfg config.Config, cert []byte) (*goalDAGNativeInitialCredentialedLoopbackV1, error) {
	if cfg.Provider.APIKeyEnv != goalDAGNativeInitialFixtureRefV1 {
		return nil, ErrTaskConflict
	}
	r, e := newGoalDAGNativeInitialWireReviewV1(cfg, cert)
	if e != nil {
		return nil, e
	}
	f := &goalDAGNativeInitialCredentialedLoopbackV1{review: r}
	f.self = f
	return f, nil
}
func (f *goalDAGNativeInitialCredentialedLoopbackV1) valid(cfg config.Config, r *goalDAGNativeInitialWireReviewV1) bool {
	return f != nil && f.self == f && cfg.Provider.APIKeyEnv == goalDAGNativeInitialFixtureRefV1 && f.review == r && r.valid(cfg)
}
func (w *goalDAGNativeInitialWireV1) initialHeadersV1(h http.Header) bool {
	if w == nil || len(h.Values("Content-Type")) != 1 || len(h.Values("Accept")) != 1 {
		return false
	}
	if w.credentialFixture == nil {
		return len(h) == 2 && h.Get("Authorization") == ""
	}
	a := h.Values("Authorization")
	return w.credentialFixture.valid(w.cfg, w.review) && len(h) == 3 && len(a) == 1 &&
		subtle.ConstantTimeCompare([]byte(a[0]), []byte("Bearer "+goalDAGNativeInitialFixtureBearerV1)) == 1
}

// Only the local fixed-token fixture can reach this constructor in B367.
// Actual production credential resolution and owner binding remain absent.
func newGoalDAGNativeInitialCredentialedFixtureProviderV1(cfg config.Config, w *goalDAGNativeInitialWireV1) (ports.Provider, error) {
	if w == nil || w.dualSession != nil || !w.current() || w.credentialFixture == nil || !w.credentialFixture.valid(cfg, w.review) {
		return nil, ErrTaskConflict
	}
	card, e := resolveRunProviderCard(cfg)
	if e != nil || !card.ToolCalls || !card.StreamingUsage {
		return nil, ErrTaskConflict
	}
	timeout, e := cfg.RequestTimeout()
	if e != nil || timeout <= 0 {
		return nil, ErrTaskConflict
	}
	c := openaicompat.Client{BaseURL: cfg.Provider.BaseURL, APIKey: goalDAGNativeInitialFixtureBearerV1, DisableRetry: true,
		HTTPClient:   &http.Client{Timeout: timeout, CheckRedirect: refuseBuilderRedirect, Transport: w},
		Requirements: openaicompat.Requirements{RequireUsage: card.StreamingUsage, AllowedStopReasons: append([]string(nil), card.StopReasons...)}}
	if g := cfg.Provider.Generation; g != nil && g.MaxOutputTokens != nil {
		c.Generation = &openaicompat.GenerationOptions{MaxOutputTokens: *g.MaxOutputTokens}
	}
	return c, nil
}

// The live selected fixture binds the approved prospective request to the
// original native transport. B367 transport-only fixture tests remain
// explicitly independent and do not create this additional review binding.
func (w *goalDAGNativeInitialWireV1) credentialedReviewedV1() bool {
	if w == nil || w.credentialFixture == nil || w.dualSession != nil || w.credentialedReview == nil ||
		!w.credentialFixture.valid(w.cfg, w.review) {
		return false
	}
	r := *w.credentialedReview
	got, e := newGoalDAGNativeInitialReviewedWireFactsV1(w.cfg, r.Facts, r.Admission, time.Now().UTC(), w.credentialFixture)
	return e == nil && reflect.DeepEqual(got, r)
}
