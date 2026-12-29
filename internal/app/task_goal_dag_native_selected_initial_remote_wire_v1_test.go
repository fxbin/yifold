package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b367RemoteFixture(t *testing.T) (config.Config, goalDAGNativeInitialRemoteReviewFactsV1, admissionCheckSeal, time.Time) {
	t.Helper()
	cfg := b351WireCfg("https://synthetic.invalid")
	cfg.Provider.BaseURL = goalDAGNativeInitialRemoteBaseV1
	cfg.Provider.ID = contract.ProviderIDCustom
	cfg.Provider.Model = "DeepSeek-Flash"
	cfg.Provider.APIKeyEnv = goalDAGNativeInitialRemoteCredentialRefV1
	cfg.Provider.Admission = config.ProviderAdmissionRequired
	cfg.Provider.Capability.ContextWindowTokens = 1000000
	cfg.Provider.Capability.MaxOutputTokens = 131072
	cfg.Tools.FileEditOnly = true
	cfg.Policy.Write = "ask"
	cfg.Policy.Exec = "deny"
	cfg.Policy.EnvAllow = nil
	cfg.Context.AutoCompact = false
	cfg.Context.AdaptiveProtectedPrefix = false
	cfg.Provider.Generation = nil
	cfg.Verification.Commands = nil
	cfg.Verification.AutoAfterPatch = false
	d := func(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
	now := time.Now().UTC()
	_, pf, e := admissionProfile(cfg)
	if e != nil {
		t.Fatal(e)
	}
	f := goalDAGNativeInitialRemoteReviewFactsV1{
		Version: 1, TrialID: "trial_synthetic", SourceDigest: d("source"), BinaryDigest: d("binary"), FixtureDigest: d("fixture"),
		GraphDigest: d("graph"), MandateDigest: d("parent"), RosterDigest: d("roster"), SelectionDigest: d("selection"),
		Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: d("workspace"), TaskID: "task_synthetic", TaskRevision: 3,
			SessionID: "session_synthetic", RunID: "run_synthetic", Role: "worker", ConfigFingerprint: cfg.Fingerprint(), ToolManifestDigest: d("tools")},
		CreationEventID: "evt_synthetic", ReviewedPlanDigest: d("plan"), PhysicalScopeDigest: d("scope"),
		LiteralPath: "fixture.txt", LiteralMode: "create", InitialPreimage: "absent", MaxRequests: 1,
		MaxInputTokens: cfg.Budget.MaxInputTokens, MaxOutputTokens: cfg.Budget.MaxOutputTokens, MaxRequestOutputTokens: cfg.Budget.MaxOutputTokens,
		ReviewedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute), HumanReviewDigest: d("synthetic human review"), SystemPromptDigest: d("system"), TaskPromptDigest: d("task"), RequestCanonicalBodyDigest: d("canonical body"), RequestCanonicalBodyBytes: 128,
	}
	req := ports.ModelRequest{Model: cfg.Provider.Model, Messages: []ports.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "task"}}, Tools: b351Tools()}
	attempt := ports.ModelAttempt{RunID: domain.RunID(f.Subject.RunID), ID: domain.AttemptID("attempt_fixture"), RemainingOutput: cfg.Budget.MaxOutputTokens}
	raw, e := goalDAGNativeInitialWireExpectedV1(cfg, req, attempt, "system", "task", b351Tools())
	if e != nil {
		t.Fatal(e)
	}
	f.RequestCanonicalBodyDigest = d(string(raw))
	f.RequestCanonicalBodyBytes = len(raw)
	return cfg, f, admissionCheckSeal{ProfileFingerprint: pf, DecisionFingerprint: d("decision"), EvidenceFingerprint: d("evidence")}, now
}
func TestNativeSelectedRemoteReviewB367(t *testing.T) {
	cfg, f, a, now := b367RemoteFixture(t)
	r, e := newGoalDAGNativeInitialRemoteReviewV1(cfg, f, a, now)
	if e != nil || !r.matches(cfg, f, a, r.Digest, now) || r.Endpoint != goalDAGNativeInitialRemoteEndpointV1 {
		t.Fatal("exact review facts fail", e)
	}
	raw, _ := json.Marshal(r)
	if bytes.Contains(raw, []byte(goalDAGNativeInitialRemoteCredentialRefV1)) || bytes.Contains(raw, []byte(goalDAGNativeInitialFixtureBearerV1)) {
		t.Fatal("reference/token exposed")
	}
	request := ports.ModelRequest{Model: cfg.Provider.Model, Messages: []ports.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "task"}}, Tools: b351Tools()}
	attempt := ports.ModelAttempt{RunID: domain.RunID(f.Subject.RunID), ID: domain.AttemptID("attempt_fixture"), RemainingOutput: cfg.Budget.MaxOutputTokens}
	if !r.matchesInitialRequest(cfg, request, attempt, "system", "task", b351Tools()) {
		t.Fatal("exact reviewed body unavailable")
	}
	badAttempt := attempt
	badAttempt.RunID = "run_foreign"
	if r.matchesInitialRequest(cfg, request, badAttempt, "system", "task", b351Tools()) {
		t.Fatal("foreign attempt authorized")
	}
	badRequest := request
	badRequest.Messages = append([]ports.Message(nil), request.Messages...)
	badRequest.Messages[1].Content = "foreign"
	if r.matchesInitialRequest(cfg, badRequest, attempt, "system", "task", b351Tools()) {
		t.Fatal("changed request accepted")
	}
	// Review is only factual. No function in this slice opens a remote transport.
	for n, change := range map[string]func(*config.Config, *goalDAGNativeInitialRemoteReviewFactsV1, *admissionCheckSeal){
		"endpoint": func(c *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			c.Provider.BaseURL = "https://api.minimax.cn:443/v1"
		},
		"alias": func(c *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			c.Provider.BaseURL = "https://API.minimax.cn/v1"
		},
		"loopback": func(c *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			c.Provider.BaseURL = "https://127.0.0.1:443/v1"
		},
		"model": func(c *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			c.Provider.Model = "MiniMax-M3.1-Flash"
		},
		"ref": func(c *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			c.Provider.APIKeyEnv = "OTHER_API_KEY"
		},
		"optional": func(c *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			c.Provider.Admission = config.ProviderAdmissionOptional
		},
		"run": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.Subject.RunID = "run_other"
		},
		"role": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.Subject.Role = "reviewer"
		},
		"expiry": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.ExpiresAt = now
		},
		"cap": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.MaxRequests = 2
		},
		"output": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.MaxRequestOutputTokens++
		},
		"leaf": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.InitialPreimage = "present"
		},
		"body_digest": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.RequestCanonicalBodyDigest = f.SystemPromptDigest
		},
		"body_bytes": func(_ *config.Config, f *goalDAGNativeInitialRemoteReviewFactsV1, _ *admissionCheckSeal) {
			f.RequestCanonicalBodyBytes++
		},
		"decision": func(_ *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, a *admissionCheckSeal) {
			a.DecisionFingerprint = a.EvidenceFingerprint
		},
		"profile": func(_ *config.Config, _ *goalDAGNativeInitialRemoteReviewFactsV1, a *admissionCheckSeal) {
			a.ProfileFingerprint = a.EvidenceFingerprint
		},
	} {
		t.Run(n, func(t *testing.T) {
			c, ff, aa := cfg, f, a
			change(&c, &ff, &aa)
			if r.matches(c, ff, aa, r.Digest, now) {
				t.Fatal("drift accepted")
			}
		})
	}
	if r.matches(cfg, f, a, r.Digest, f.ExpiresAt) {
		t.Fatal("expired review accepted")
	}
	// Second static model can be reviewed independently; never fallback.
	cfg.Provider.Model = "MiniMax-M3.1-Flash"
	f.Subject.ConfigFingerprint = cfg.Fingerprint()
	_, a.ProfileFingerprint, e = admissionProfile(cfg)
	request.Model = cfg.Provider.Model
	raw2, e := goalDAGNativeInitialWireExpectedV1(cfg, request, attempt, "system", "task", b351Tools())
	if e != nil {
		t.Fatal(e)
	}
	f.RequestCanonicalBodyDigest = fmt.Sprintf("sha256:%x", sha256.Sum256(raw2))
	f.RequestCanonicalBodyBytes = len(raw2)
	r2, e := newGoalDAGNativeInitialRemoteReviewV1(cfg, f, a, now)
	if e != nil || r2.Digest == r.Digest || r.matches(cfg, f, a, r.Digest, now) {
		t.Fatal("independent model review", e)
	}
}
func TestNativeSelectedRemoteDNSPolicyB367(t *testing.T) {
	parse := func(v ...string) []netip.Addr {
		out := []netip.Addr{}
		for _, s := range v {
			out = append(out, netip.MustParseAddr(s))
		}
		return out
	}
	x, e := goalDAGNativeInitialRemoteDialTargetV1(goalDAGNativeInitialRemoteAddressV1, parse("8.8.8.8", "1.1.1.1"))
	if e != nil || x != "8.8.8.8:443" {
		t.Fatal("exact one literal", e)
	}
	calls := 0
	lookup := func(_ context.Context, network, host string) ([]netip.Addr, error) {
		calls++
		if network != "ip4" || host != "api.minimax.cn" {
			t.Fatal("unexpected lookup")
		}
		return parse("8.8.8.8", "1.1.1.1"), nil
	}
	target, e := goalDAGNativeInitialRemoteResolveOnceV1(t.Context(), goalDAGNativeInitialRemoteAddressV1, lookup)
	if e != nil || target != "8.8.8.8:443" || calls != 1 {
		t.Fatal("single pinned lookup", e, calls)
	}
	if _, e = goalDAGNativeInitialRemoteResolveOnceV1(t.Context(), "example.com:443", lookup); e == nil || calls != 1 {
		t.Fatal("alias resolved")
	}
	failed := 0
	if _, e = goalDAGNativeInitialRemoteResolveOnceV1(t.Context(), goalDAGNativeInitialRemoteAddressV1, func(context.Context, string, string) ([]netip.Addr, error) { failed++; return nil, ErrTaskConflict }); e == nil || failed != 1 {
		t.Fatal("DNS failure retried")
	}
	for _, bad := range [][]netip.Addr{nil, parse("127.0.0.1"), parse("8.8.8.8", "10.1.1.1"), parse("100.64.1.1"), parse("192.0.2.1"), parse("169.254.1.1"), parse("198.18.0.1"), parse("224.0.0.1"), parse("::ffff:8.8.8.8"), parse("2001:4860:4860::8888"), parse("8.8.8.8", "8.8.8.8")} {
		if target, e := goalDAGNativeInitialRemoteDialTargetV1(goalDAGNativeInitialRemoteAddressV1, bad); e == nil || target != "" {
			t.Fatal("invalid DNS answer accepted")
		}
	}
	for _, bad := range []string{"API.minimax.cn:443", "api.minimax.cn:80", "api.minimax.cn.:443", "8.8.8.8:443", "example.com:443"} {
		if _, e := goalDAGNativeInitialRemoteDialTargetV1(bad, parse("8.8.8.8")); e == nil {
			t.Fatal("address alias accepted")
		}
	}
}
func TestNativeSelectedCredentialedWireB367(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("native private scope only")
	}
	for _, mode := range []string{"positive", "redirect", "429", "missing_auth", "wrong_auth", "duplicate_auth", "header_alias", "extra_header", "wrong_endpoint", "wrong_body", "wrong_cap", "duplicate_body", "divergent_getbody", "wrong_attempt", "wrong_pin", "wrong_review", "deny_after_intent", "replay", "mixed_dual_credential"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			var gotSHA atomic.Value
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" || len(r.Header.Values("Authorization")) != 1 || r.Header.Get("Authorization") != "Bearer "+goalDAGNativeInitialFixtureBearerV1 {
					t.Error("wrong credentialed fixture request")
				}
				raw, e := io.ReadAll(r.Body)
				if e != nil {
					t.Error(e)
				}
				gotSHA.Store(fmt.Sprintf("sha256:%x", sha256.Sum256(raw)))
				if mode == "redirect" {
					http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
					return
				}
				if mode == "429" {
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				b351SSE(w, false)
			}))
			defer srv.Close()
			cfg := b351WireCfg(srv.URL)
			cfg.Provider.APIKeyEnv = goalDAGNativeInitialFixtureRefV1
			f, e := newGoalDAGNativeInitialCredentialedLoopbackV1(cfg, srv.Certificate().Raw)
			if e != nil {
				t.Fatal(e)
			}
			state, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			if e = os.Chmod(state, 0700); e != nil {
				t.Fatal(e)
			}
			pin, e := os.Lstat(state)
			if e != nil {
				t.Fatal(e)
			}
			calls := 0
			guard := func(context.Context) error {
				calls++
				if mode == "deny_after_intent" && calls >= 4 {
					return ErrTaskConflict
				}
				return nil
			}
			w, e := newGoalDAGNativeInitialLoopbackWireV1(t.Context(), f.review, f, cfg, state, pin, guard)
			if e != nil {
				t.Fatal(e)
			}
			defer w.close()
			a := ports.ModelAttempt{RunID: domain.NewRunID(), ID: domain.NewAttemptID(), RemainingOutput: cfg.Budget.MaxOutputTokens}
			tools := b351Tools()
			input := ports.ModelRequest{Model: cfg.Provider.Model, Messages: []ports.Message{{Role: "system", Content: "fixture system"}, {Role: "user", Content: "fixture task"}}, Tools: tools}
			if e = w.arm(input, a, time.Now().UTC(), "fixture system", "fixture task", tools); e != nil {
				t.Fatal(e)
			}
			ctx := ports.WithModelAttempt(t.Context(), a)
			if mode == "mixed_dual_credential" {
				w.dualSession = &goalDAGScopedNativeInitialAskSessionV1{}
				if w.current() {
					t.Fatal("mixed local credential and dual coordinator current")
				}
				if _, e = newGoalDAGNativeInitialCredentialedFixtureProviderV1(cfg, w); e == nil {
					t.Fatal("mixed provider admitted")
				}
				req, e := http.NewRequestWithContext(ctx, http.MethodPost, w.review.endpoint, bytes.NewReader(w.expected))
				if e != nil {
					t.Fatal(e)
				}
				req.Header.Set("Accept", "text/event-stream")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+goalDAGNativeInitialFixtureBearerV1)
				if res, e := w.RoundTrip(req); e == nil || res != nil || hits.Load() != 0 {
					t.Fatal("mixed mode sent", e, hits.Load())
				}
				names, e := os.ReadDir(filepath.Join(state, modelSendsDir))
				if e != nil || len(names) != 0 {
					t.Fatal("mixed mode wrote receipt", e)
				}
				return
			}

			if mode == "positive" || mode == "redirect" || mode == "429" || mode == "replay" {
				p, e := newGoalDAGNativeInitialCredentialedFixtureProviderV1(cfg, w)
				if e != nil {
					t.Fatal(e)
				}
				count := 0
				e = p.Stream(ctx, input, func(ev ports.ModelEvent) error {
					if ev.Kind == ports.ToolCallEvent {
						count++
					}
					return nil
				})
				if mode == "positive" || mode == "replay" {
					if e != nil || count != 1 || hits.Load() != 1 || !w.confirmed() || w.bodySHA != gotSHA.Load() {
						t.Fatal("exact fixture failure", e, hits.Load(), count)
					}
					// Native receipt bodies must not contain fixture bearer.
					for _, kind := range []string{"intent", "http"} {
						raw, e := os.ReadFile(filepath.Join(state, modelSendsDir, taskCoordinatorRecordNameV1(a.ID, kind)))
						if e != nil || bytes.Contains(raw, []byte(goalDAGNativeInitialFixtureBearerV1)) {
							t.Fatal("credential in receipt", e)
						}
					}
				} else if e == nil || hits.Load() != 1 || w.confirmed() {
					t.Fatal("unexpected retry/confirmation", e, hits.Load())
				}
				if e = p.Stream(ctx, input, func(ports.ModelEvent) error { return nil }); e == nil || hits.Load() != 1 {
					t.Fatal("second physical send", e, hits.Load())
				}
				return
			}
			raw := bytes.Clone(w.expected)
			endpoint := f.review.endpoint
			if mode == "wrong_endpoint" {
				endpoint += "?x=1"
			}
			if mode == "wrong_body" {
				raw = bytes.Replace(raw, []byte("fixture task"), []byte("foreign task"), 1)
			}
			if mode == "wrong_cap" {
				raw = bytes.Replace(raw, []byte(`"max_tokens":128`), []byte(`"max_tokens":129`), 1)
			}
			if mode == "duplicate_body" {
				raw = append([]byte(`{"model":"synthetic-wire-only",`), raw[1:]...)
			}
			if mode == "wrong_attempt" {
				a.ID = domain.NewAttemptID()
				ctx = ports.WithModelAttempt(t.Context(), a)
			}
			req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
			if e != nil {
				t.Fatal(e)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "text/event-stream")
			req.Header.Set("Authorization", "Bearer "+goalDAGNativeInitialFixtureBearerV1)
			switch mode {
			case "missing_auth":
				req.Header.Del("Authorization")
			case "wrong_auth":
				req.Header.Set("Authorization", "Bearer synthetic-wrong")
			case "duplicate_auth":
				req.Header.Add("Authorization", "Bearer "+goalDAGNativeInitialFixtureBearerV1)
			case "header_alias":
				req.Header["authorization"] = []string{"Bearer synthetic-wrong"}
			case "extra_header":
				req.Header.Set("Cookie", "fixture=x")
			case "divergent_getbody":
				req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(append(raw, ' '))), nil }
			case "wrong_pin":
				if e = os.Chmod(filepath.Join(state, modelSendsDir), 0700|os.ModeSticky); e != nil {
					t.Fatal(e)
				}
			case "wrong_review":
				f.self = nil
			}
			res, e := w.RoundTrip(req)
			if res != nil && res.Body != nil {
				res.Body.Close()
			}
			if e == nil || hits.Load() != 0 || w.confirmed() {
				t.Fatal("invalid wire physically delegated", mode, e, hits.Load())
			}
			if mode != "wrong_pin" && mode != "wrong_review" && mode != "deny_after_intent" && !w.names(0) {
				t.Fatal("malformed request produced intent")
			}
		})
	}
}
func TestNativeSelectedCredentialedLoopbackCannotRemoteB367(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected network") }))
	defer srv.Close()
	cfg := b351WireCfg(srv.URL)
	cfg.Provider.APIKeyEnv = goalDAGNativeInitialFixtureRefV1
	if _, e := newGoalDAGNativeInitialCredentialedLoopbackV1(cfg, srv.Certificate().Raw); e != nil {
		t.Fatal(e)
	}
	for _, base := range []string{goalDAGNativeInitialRemoteBaseV1, strings.Replace(cfg.Provider.BaseURL, "127.0.0.1", "localhost", 1)} {
		c := cfg
		c.Provider.BaseURL = base
		if _, e := newGoalDAGNativeInitialCredentialedLoopbackV1(c, srv.Certificate().Raw); e == nil {
			t.Fatal("nonliteral synthetic endpoint accepted")
		}
	}
	cfg.Provider.APIKeyEnv = goalDAGNativeInitialRemoteCredentialRefV1
	if _, e := newGoalDAGNativeInitialCredentialedLoopbackV1(cfg, srv.Certificate().Raw); e == nil {
		t.Fatal("real reference accepted in synthetic fixture")
	}
}
