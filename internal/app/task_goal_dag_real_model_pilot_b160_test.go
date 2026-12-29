//go:build (darwin || linux) && yifold_b160_real_pilot

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/provider/openaicompat"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b160Cap = 48
const b160RequestOutput = 32768
const b160CumulativeOutput = 262144
const b160Input = 524288

// The explicit reviewed route is metadata, never a key/config file or arbitrary
// provider. A second model is a separate reviewed root route, not failover.
type b160Route struct {
	BaseURL       string `json:"base_url"`
	Model         string `json:"model"`
	Protocol      string `json:"protocol"`
	ProviderID    string `json:"provider_id"`
	CredentialRef string `json:"credential_ref"`
}

func (r b160Route) valid() bool {
	return r.BaseURL == "https://api.minimax.cn/v1" && r.Protocol == config.ProtocolOpenAIChatCompletions && r.ProviderID == contract.ProviderIDCustom && r.CredentialRef == "MINIMAX_API_KEY" && (r.Model == "DeepSeek-Flash" || r.Model == "MiniMax-M3.1-Flash")
}

type b160Review struct {
	Version                   int          `json:"version"`
	SourceManifestSHA         string       `json:"source_manifest_sha256"`
	Routes                    [2]b160Route `json:"routes"`
	RequestCap                int          `json:"request_cap_per_root"`
	RequestOutput             int          `json:"request_output_tokens"`
	CumulativeOutput          int          `json:"cumulative_output_tokens_per_root"`
	Input                     int          `json:"input_tokens_per_root"`
	ApprovalWait              int          `json:"approval_wait_seconds"`
	ConfirmSyntheticAdmission bool         `json:"confirm_synthetic_provider_admission"`
}

func (r b160Review) valid() bool {
	return r.Version == 1 && contract.ValidEvidenceDigest(r.SourceManifestSHA) && r.Routes[0].valid() && r.Routes[1].valid() && r.RequestCap == b160Cap && r.RequestOutput == b160RequestOutput && r.CumulativeOutput == b160CumulativeOutput && r.Input == b160Input && r.ApprovalWait == 86400 && r.ConfirmSyntheticAdmission
}
func b160Digest(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }
func b160Read(root *os.Root, name string, max int64) ([]byte, error) {
	info, e := root.Lstat(name)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > max {
		return nil, ErrTaskConflict
	}
	file, e := root.Open(name)
	if e != nil {
		return nil, ErrTaskConflict
	}
	defer file.Close()
	pin, e := file.Stat()
	if e != nil || !os.SameFile(info, pin) {
		return nil, ErrTaskConflict
	}
	raw, e := io.ReadAll(io.LimitReader(file, max+1))
	after, ee := root.Lstat(name)
	if e != nil || ee != nil || int64(len(raw)) != info.Size() || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		return nil, ErrTaskConflict
	}
	return raw, nil
}
func b160ReadReview(root *os.Root, want string) (b160Review, error) {
	var out b160Review
	raw, e := b160Read(root, "review.json", 8192)
	if e != nil || b160Digest(raw) != want {
		return out, ErrTaskConflict
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF || !out.valid() {
		return b160Review{}, ErrTaskConflict
	}
	// Exact canonical single JSON object: reject duplicate keys, alternate
	// spellings and trailing data; review writer uses json.Marshal (plus LF).
	canonical, _ := json.Marshal(out)
	if !bytes.Equal(raw, canonical) && !bytes.Equal(raw, append(canonical, '\n')) {
		return b160Review{}, ErrTaskConflict
	}
	return out, nil
}
func b160VerifySnapshot(root *os.Root, r b160Review) error {
	manifest, e := b160Read(root, "source-manifest.sha256", 2<<20)
	if e != nil || b160Digest(manifest) != r.SourceManifestSHA {
		return ErrTaskConflict
	}
	cwd, e := os.Getwd()
	if e != nil {
		return ErrTaskConflict
	}
	snapshot, e := filepath.EvalSymlinks(filepath.Join(cwd, "../.."))
	if e != nil {
		return ErrTaskConflict
	}
	prefix := snapshot + string(filepath.Separator)
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(manifest)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || len(fields[0]) != 64 || !filepath.IsLocal(fields[1]) || filepath.Clean(fields[1]) != fields[1] || seen[fields[1]] {
			return ErrTaskConflict
		}
		if _, e = hex.DecodeString(fields[0]); e != nil {
			return ErrTaskConflict
		}
		path := filepath.Join(snapshot, fields[1])
		resolved, e := filepath.EvalSymlinks(path)
		if e != nil || resolved != path || !strings.HasPrefix(path, prefix) {
			return ErrTaskConflict
		}
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() > 128<<20 {
			return ErrTaskConflict
		}
		f, e := os.Open(path)
		if e != nil {
			return ErrTaskConflict
		}
		pin, e := f.Stat()
		if e != nil || !os.SameFile(info, pin) {
			f.Close()
			return ErrTaskConflict
		}
		h := sha256.New()
		n, e := io.Copy(h, f)
		e = errors.Join(e, f.Close())
		after, ee := os.Lstat(path)
		if e != nil || ee != nil || n != info.Size() || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) || fmt.Sprintf("%x", h.Sum(nil)) != fields[0] {
			return ErrTaskConflict
		}
		seen[fields[1]] = true
	}
	for _, path := range []string{"go.mod", "internal/app/task_goal_dag_real_model_pilot_b160_test.go", "internal/app/task_goal_dag_initial_roots_v1.go", "internal/app/task_goal_dag_worker_dispatch_v1.go", "internal/app/task_goal_dag_native_e2e_b139_test.go"} {
		if !seen[path] {
			return ErrTaskConflict
		}
	}
	return nil
}

type b160Physical struct {
	Attempt        domain.AttemptID `json:"attempt_id"`
	Run            domain.RunID     `json:"run_id,omitempty"`
	Reserved       time.Time        `json:"reserved_at"`
	BodySHA        string           `json:"body_sha256"`
	Wrote          time.Time        `json:"wrote_request_at,omitempty"`
	Header         time.Time        `json:"response_header_at,omitempty"`
	Closed         time.Time        `json:"body_closed_at,omitempty"`
	Status         int              `json:"http_status,omitempty"`
	WriteCallbacks int              `json:"write_callbacks"`
	Failed         bool             `json:"unconfirmed"`
}
type b160Audit struct {
	mu   sync.Mutex
	rows []b160Physical
}

func (a *b160Audit) snapshot() []b160Physical {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.rows)
}

type b160Transport struct {
	next  http.RoundTripper
	route b160Route
	audit *b160Audit
	cap   int
	probe bool
}
type b160Wire struct {
	Model     string `json:"model"`
	Stream    bool   `json:"stream"`
	MaxTokens int    `json:"max_tokens"`
	Tools     []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

func (t b160Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || req.Method != "POST" || req.URL.String() != t.route.BaseURL+"/chat/completions" || req.GetBody == nil || req.Context().Err() != nil || !t.route.valid() || t.audit == nil || t.next == nil || (!t.probe && t.cap != b160Cap) || (t.probe && t.cap != 2) {
		return nil, ErrTaskConflict
	}
	attempt, ok := ports.CurrentModelAttempt(req.Context())
	if !ok || attempt.ID == "" || attempt.RemainingOutput < 0 || (t.probe != (attempt.RunID == "")) {
		return nil, ErrTaskConflict
	}
	body, e := req.GetBody()
	if e != nil {
		return nil, ErrTaskConflict
	}
	raw, e := io.ReadAll(io.LimitReader(body, 2<<20))
	e = errors.Join(e, body.Close())
	var wire b160Wire
	if e != nil || len(raw) == 2<<20 || json.Unmarshal(raw, &wire) != nil || wire.Model != t.route.Model || !wire.Stream || wire.MaxTokens < 1 || wire.MaxTokens != ports.BoundModelOutput(req.Context(), b160RequestOutput) {
		return nil, ErrTaskConflict
	}
	names := []string{}
	for _, tool := range wire.Tools {
		names = append(names, tool.Function.Name)
	}
	slices.Sort(names)
	want := []string{"apply_patch", "list_files", "read_file", "search_text"}
	if t.probe {
		want = []string{"contract_probe"}
	}
	if !slices.Equal(names, want) {
		return nil, ErrTaskConflict
	}
	t.audit.mu.Lock()
	if len(t.audit.rows) >= t.cap {
		t.audit.mu.Unlock()
		return nil, ErrTaskConflict
	}
	for _, row := range t.audit.rows {
		if row.Attempt == attempt.ID || row.Run != attempt.RunID {
			t.audit.mu.Unlock()
			return nil, ErrTaskConflict
		}
	}
	i := len(t.audit.rows)
	t.audit.rows = append(t.audit.rows, b160Physical{Attempt: attempt.ID, Run: attempt.RunID, Reserved: time.Now().UTC(), BodySHA: b160Digest(raw)})
	t.audit.mu.Unlock()
	update := func(f func(*b160Physical)) { t.audit.mu.Lock(); defer t.audit.mu.Unlock(); f(&t.audit.rows[i]) }
	traced := req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		update(func(row *b160Physical) {
			row.WriteCallbacks++
			if info.Err != nil || row.WriteCallbacks != 1 {
				row.Failed = true
			} else {
				row.Wrote = time.Now().UTC()
			}
		})
	}}))
	resp, e := t.next.RoundTrip(traced)
	if e != nil || resp == nil || resp.Body == nil {
		update(func(row *b160Physical) { row.Failed = true })
		return nil, errors.New("B160 transport unconfirmed")
	}
	update(func(row *b160Physical) { row.Status = resp.StatusCode; row.Header = time.Now().UTC() })
	resp.Body = &b160CloseBody{ReadCloser: resp.Body, end: func(e error) {
		update(func(row *b160Physical) { row.Closed = time.Now().UTC(); row.Failed = row.Failed || e != nil })
	}}
	return resp, nil
}

// Cross-check the anonymous physical observer against the native durable
// O_EXCL attempt intent and HTTP response receipt, not merely in-memory count.
func b160VerifyDurablePhysical(scope TaskScope, row b160Physical) error {
	root, e := os.OpenRoot(filepath.Join(scope.StateDir, modelSendsDir))
	if e != nil {
		return ErrTaskConflict
	}
	defer root.Close()
	stem := fmt.Sprintf("%x", sha256.Sum256([]byte(row.Attempt)))
	raw, e := b160Read(root, stem+".intent.json", 8192)
	if e != nil {
		return ErrTaskConflict
	}
	var intent modelSendIntent
	if json.Unmarshal(raw, &intent) != nil || intent.Attempt != row.Attempt || intent.Run != row.Run || intent.Protocol != scope.Config.Provider.Protocol || intent.BodySHA256 != row.BodySHA || intent.At.After(row.Reserved) {
		return ErrTaskConflict
	}
	raw, e = b160Read(root, stem+".http.json", 8192)
	if e != nil {
		return ErrTaskConflict
	}
	var observed modelHTTPObservation
	if json.Unmarshal(raw, &observed) != nil || observed.Attempt != row.Attempt || observed.Status != row.Status || (!row.Header.IsZero() && observed.At.Before(row.Header)) {
		return ErrTaskConflict
	}
	return nil
}

type b160CloseBody struct {
	io.ReadCloser
	once sync.Once
	end  func(error)
	err  error
}

func (b *b160CloseBody) Close() error {
	b.once.Do(func() { b.err = b.ReadCloser.Close(); b.end(b.err) })
	return b.err
}

type b160RoundTripFunc func(*http.Request) (*http.Response, error)

func (f b160RoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func b160Overlap(a, b b160Physical) time.Duration {
	// Only request-write→response-body-close overlap is claimed, not the
	// provider's scheduling, receipt, compute, or billing.
	if a.Wrote.IsZero() || b.Wrote.IsZero() || a.Closed.IsZero() || b.Closed.IsZero() || a.Failed || b.Failed || a.WriteCallbacks != 1 || b.WriteCallbacks != 1 || a.Status != 200 || b.Status != 200 {
		return 0
	}
	start, end := a.Wrote, a.Closed
	if b.Wrote.After(start) {
		start = b.Wrote
	}
	if b.Closed.Before(end) {
		end = b.Closed
	}
	if end.After(start) {
		return end.Sub(start)
	}
	return 0
}

func TestB160TransportGuardOffline(t *testing.T) {
	route := b160Route{"https://api.minimax.cn/v1", "DeepSeek-Flash", config.ProtocolOpenAIChatCompletions, contract.ProviderIDCustom, "MINIMAX_API_KEY"}
	// The fake RoundTripper cannot dial; explicitly supplies only transport callback evidence.
	count := 0
	a := &b160Audit{}
	tr := b160Transport{route: route, audit: a, cap: 2, probe: true, next: b160RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		count++
		httptrace.ContextClientTrace(r.Context()).WroteRequest(httptrace.WroteRequestInfo{})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("offline"))}, nil
	})}
	reqCapped := func(id domain.AttemptID, endpoint, tool string, wireCap, remaining int) *http.Request {
		raw := fmt.Sprintf(`{"model":"DeepSeek-Flash","stream":true,"max_tokens":%d,"tools":[{"function":{"name":%q}}]}`, wireCap, tool)
		r, e := http.NewRequestWithContext(ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: id, RemainingOutput: remaining}), "POST", endpoint, strings.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	req := func(id domain.AttemptID, endpoint, tool string) *http.Request {
		return reqCapped(id, endpoint, tool, b160RequestOutput, 0)
	}
	endpoint := route.BaseURL + "/chat/completions"
	id := domain.NewAttemptID()
	resp, e := tr.RoundTrip(req(id, endpoint, "contract_probe"))
	if e != nil {
		t.Fatal("offline valid request rejected")
	}
	resp.Body.Close()
	for _, r := range []*http.Request{req(id, endpoint, "contract_probe"), req(domain.NewAttemptID(), "https://example.invalid/chat/completions", "contract_probe"), req(domain.NewAttemptID(), endpoint, "exec_command")} {
		if _, e = tr.RoundTrip(r); e == nil {
			t.Fatal("offline invalid request admitted")
		}
	}
	// A positive remaining allowance is a narrower original attempt bound,
	// not permission to resend the configured 32K. Also reject a silent
	// under-cap wire profile and negative remaining allowance.
	for _, bounds := range [][2]int{{32768, 17}, {18, 17}, {16, 17}, {1, -1}, {0, 17}} {
		if _, e = tr.RoundTrip(reqCapped(domain.NewAttemptID(), endpoint, "contract_probe", bounds[0], bounds[1])); e == nil {
			t.Fatal("offline remaining-output guard bypassed")
		}
	}
	if count != 1 {
		t.Fatal("invalid remaining-output wires consumed physical slots")
	}
	resp, e = tr.RoundTrip(reqCapped(domain.NewAttemptID(), endpoint, "contract_probe", 17, 17))
	if e != nil {
		t.Fatal("second offline slot rejected")
	}
	resp.Body.Close()
	if _, e = tr.RoundTrip(req(domain.NewAttemptID(), endpoint, "contract_probe")); e == nil || count != 2 {
		t.Fatal("offline physical cap bypassed")
	}
	rows := a.snapshot()
	if len(rows) != 2 || rows[0].Wrote.IsZero() || rows[0].Closed.IsZero() || rows[0].WriteCallbacks != 1 || b160Overlap(rows[0], rows[1]) != 0 {
		t.Fatal("offline receipt/overlap incorrect")
	}
	cfg := b160Config(route, "A")
	if config.Validate(cfg) != nil {
		t.Fatal("high-budget preflight rejected")
	}
	if cfg.Provider.Capability.MaxOutputTokens != b160RequestOutput || *cfg.Provider.Generation.MaxOutputTokens != 32768 || cfg.Budget.MaxOutputTokens != 262144 || cfg.Budget.MaxInputTokens != 524288 {
		t.Fatal("capability versus generation/budget confused")
	}
	route.Model = "MiniMax-M3.1-Flash"
	cfg = b160Config(route, "B")
	if config.Validate(cfg) != nil || cfg.Provider.Capability.MaxOutputTokens != b160RequestOutput {
		t.Fatal("second route high-budget config invalid")
	}
}

func TestB160ActivationAndDurableGuardOffline(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	route := b160Route{"https://api.minimax.cn/v1", "DeepSeek-Flash", config.ProtocolOpenAIChatCompletions, contract.ProviderIDCustom, "MINIMAX_API_KEY"}
	review := b160Review{Version: 1, SourceManifestSHA: b160Digest([]byte("offline manifest")), Routes: [2]b160Route{route, route}, RequestCap: b160Cap, RequestOutput: b160RequestOutput, CumulativeOutput: b160CumulativeOutput, Input: b160Input, ApprovalWait: 86400, ConfirmSyntheticAdmission: true}
	raw, e := json.Marshal(review)
	if e != nil || writeResidentReceipt(root, "review.json", raw) != nil {
		t.Fatal("offline descriptor creation")
	}
	if parsed, e := b160ReadReview(root, b160Digest(raw)); e != nil || parsed != review {
		t.Fatal("offline valid review rejected")
	}
	if _, e = b160ReadReview(root, b160Digest([]byte("wrong"))); e == nil {
		t.Fatal("wrong review digest accepted")
	}
	if writeResidentReceipt(root, "claim.json", []byte("offline once")) != nil || writeResidentReceipt(root, "claim.json", []byte("duplicate")) == nil {
		t.Fatal("offline claim may be reused")
	}
	count := 0
	a := &b160Audit{}
	scope := TaskScope{Workspace: dir, StateDir: dir, Config: b160Config(route, "A")}
	guard := modelSendTransport{stateDir: dir, protocol: route.Protocol, next: b160Transport{route: route, audit: a, probe: true, cap: 2, next: b160RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		count++
		httptrace.ContextClientTrace(r.Context()).WroteRequest(httptrace.WroteRequestInfo{})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("offline"))}, nil
	})}}
	raw = []byte(`{"model":"DeepSeek-Flash","stream":true,"max_tokens":32768,"tools":[{"function":{"name":"contract_probe"}}]}`)
	id := domain.NewAttemptID()
	request := func() *http.Request {
		r, e := http.NewRequestWithContext(ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: id}), "POST", route.BaseURL+"/chat/completions", bytes.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	resp, e := guard.RoundTrip(request())
	if e != nil {
		t.Fatal("offline original durable transport blocked")
	}
	resp.Body.Close()
	rows := a.snapshot()
	if len(rows) != 1 || b160VerifyDurablePhysical(scope, rows[0]) != nil {
		t.Fatal("offline native persisted intent/HTTP not verified")
	}
	changed := rows[0]
	changed.BodySHA = b160Digest([]byte("other"))
	if b160VerifyDurablePhysical(scope, changed) == nil {
		t.Fatal("offline modified body evidence accepted")
	}
	if _, e = guard.RoundTrip(request()); e == nil || count != 1 {
		t.Fatal("offline durable intent replay sent")
	}
	t.Log("offline canonical review, exclusive activation, durable send/HTTP exact receipt and same-attempt refusal; zero external model")
}

func b160Config(route b160Route, role string) config.Config {
	cfg := config.Defaults()
	// Conservative local per-request capability declaration for this exact
	// pilot, not a claim about either model's official maximum. Deliberately
	// exercises B163: aggregate Run budget exceeds declared wire bound.
	capacity := b160RequestOutput
	output := b160RequestOutput
	cfg.Provider = config.ProviderConfig{BaseURL: route.BaseURL, Model: route.Model, APIKeyEnv: route.CredentialRef, RequestTimeout: "180s", ID: route.ProviderID, Admission: config.ProviderAdmissionRequired, Protocol: route.Protocol, Capability: &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true, MaxOutputTokens: capacity}, Generation: &config.ProviderGenerationConfig{MaxOutputTokens: &output}}
	cfg.Budget.MaxTurns = b160Cap
	cfg.Budget.MaxOutputTokens = b160CumulativeOutput
	cfg.Budget.MaxInputTokens = b160Input
	cfg.Budget.MaxWallTime = "10m"
	if role == "B" {
		cfg.Budget.MaxWallTime = "11m"
	}
	cfg.Verification.VolatilePaths = nil
	cfg.Verification.AutoAfterPatch = false
	return cfg
}

type b160SafeProvider struct{ next ports.Provider }

func (p b160SafeProvider) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	// Preserve real tool and reasoning protocol contents, sanitize all
	// errors that might otherwise contain provider response text.
	if e := p.next.Stream(ctx, r, emit); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("B160 provider request unconfirmed")
	}
	return nil
}
func b160Provider(cfg config.Config, scope TaskScope, route b160Route, audit *b160Audit, probe bool) (ports.Provider, error) {
	if !route.valid() || cfg.Provider.BaseURL != route.BaseURL || cfg.Provider.Model != route.Model || cfg.Provider.Protocol != route.Protocol || cfg.Provider.ID != route.ProviderID || cfg.Provider.APIKeyEnv != route.CredentialRef || !cfg.Tools.FileEditOnly || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "deny" || cfg.Telemetry.Enabled {
		return nil, ErrTaskConflict
	}
	// Only now resolve the exact existing named credential, no preloaded
	// secret, no config scan or returned error containing credential values.
	secret, e := providerCredential(scope.Workspace, route.CredentialRef)
	if e != nil || secret == "" {
		return nil, errors.New("B160 named credential unavailable")
	}
	card, e := resolveProviderCardForProtocol(cfg.Provider.Protocol, cfg.Provider.Model, config.ProviderCapabilityDeclaration(cfg))
	if e != nil {
		return nil, ErrTaskConflict
	}
	timeout, e := cfg.RequestTimeout()
	if e != nil {
		return nil, ErrTaskConflict
	}
	cap := b160Cap
	if probe {
		cap = 2
	}
	// New verified TLS connections, no proxy, no redirect. Existing native
	// durable Attempt intent/HTTP receipt precedes the observer and wire.
	physical := b160Transport{route: route, cap: cap, probe: probe, audit: audit, next: &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 30 * time.Second}}
	transport := modelSendTransport{stateDir: scope.StateDir, protocol: route.Protocol, next: physical}
	return b160SafeProvider{openaicompat.Client{BaseURL: route.BaseURL, APIKey: secret, DisableRetry: true, HTTPClient: &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: refuseBuilderRedirect}, Requirements: openaicompat.Requirements{RequireUsage: card.StreamingUsage, AllowedStopReasons: card.StopReasons}, Generation: &openaicompat.GenerationOptions{MaxOutputTokens: b160RequestOutput}}}, nil
}

type b160Fixture struct {
	scopes     [3]TaskScope
	items      [2]GoalDAGPreviewItemV1
	derived    [2]config.Config
	parent     Task
	preview    GoalDAGPreviewV1
	executable b139ExecutablePin
}

func b160PrepareFixture(t *testing.T, ctx context.Context, root *os.Root, path string, review b160Review, svc Service) b160Fixture {
	t.Helper()
	argv := b139Program(t)
	exe := b139PinExecutable(t, argv[0])
	var scopes [3]TaskScope
	for i, role := range []string{"A", "B", "parent"} {
		workspace, state := "node-"+role, "state-"+role
		if root.Mkdir(workspace, 0700) != nil || root.Mkdir(state, 0700) != nil {
			t.Fatal("B160 fresh isolated scopes unavailable")
		}
		route := review.Routes[0]
		if i == 1 {
			route = review.Routes[1]
		}
		cfg := b160Config(route, role)
		cfg.Verification.Commands = []config.VerificationCommand{{ID: "check-marker", Argv: slices.Clone(argv), CWD: ".", Timeout: "5s", MaxOutputBytes: 4096}}
		if config.Validate(cfg) != nil {
			t.Fatal("B160 configured capability/budget preflight blocked")
		}
		scopes[i] = TaskScope{Workspace: filepath.Join(path, workspace), StateDir: filepath.Join(path, state), Config: cfg}
		if i < 2 {
			if writeResidentReceipt(root, filepath.Join(workspace, "marker.txt"), []byte(b139Marker(role, false))) != nil {
				t.Fatal("B160 synthetic marker creation failed")
			}
		}
	}
	criteria := []contract.AcceptanceCriterion{{ID: "parent-A", Statement: "Synthetic A marker independently verified", Required: true, Checks: []string{"check-marker"}}, {ID: "parent-B", Statement: "Synthetic B marker independently verified", Required: true, Checks: []string{"check-marker"}}}
	parent, e := svc.CreateTask(ctx, scopes[2], TaskDefinition{Goal: "B160 synthetic isolated two-root Goal", Criteria: criteria})
	if e != nil {
		t.Fatal("B160 parent creation blocked")
	}
	var items [2]GoalDAGPreviewItemV1
	var derived [2]config.Config
	for i, role := range []string{"A", "B"} {
		criterion := criteria[i]
		criterion.ID = "child-" + role
		goal := fmt.Sprintf("Synthetic isolated marker task %s. First call read_file on marker.txt. Then propose exactly one apply_patch update on marker.txt, mode update, expected_sha256 %s, replacing %s with %s and preserving the final newline. This must remain pending user approval; do not execute program or use any other path. If approval is requested, wait.", role, b139SHA(b139Marker(role, false)), strings.TrimSpace(b139Marker(role, false)), strings.TrimSpace(b139Marker(role, true)))
		child, e := svc.CreateTask(ctx, scopes[i], TaskDefinition{Goal: goal, Criteria: []contract.AcceptanceCriterion{criterion}})
		if e != nil {
			t.Fatal("B160 child creation blocked")
		}
		plan, e := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scopes[i], child.ID, 0, b160Cap, WorkerCapabilityProfileFileEditOnly, 86400)
		if e != nil {
			t.Fatal("B160 exact plan preflight blocked")
		}
		saved, e := svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scopes[i], child.ID, child.Revision, 0, plan.Digest, b160Cap, WorkerCapabilityProfileFileEditOnly, 86400)
		if e != nil {
			t.Fatal("B160 exact plan save blocked")
		}
		derived[i], e = workflowConfiguredNode(scopes[i].Config, &saved, saved.Nodes[0])
		if e != nil || derived[i].Budget.MaxApprovalWaitSeconds != 86400 {
			t.Fatal("B160 derived Worker config unavailable")
		}
		items[i] = GoalDAGPreviewItemV1{Scope: scopes[i], TaskID: child.ID, GoalCriterionID: criteria[i].ID, Plan: TaskPlanReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: saved.Revision, Digest: plan.Digest}}
	}
	preview, e := svc.PreviewGoalDAGV1(ctx, scopes[2], parent.ID, parent.Revision, items[:], 2)
	if e != nil || preview.Plan.TotalMaxModelRequests != 96 || preview.Plan.MaxParallel != 2 || derived[0].Fingerprint() == derived[1].Fingerprint() {
		t.Fatal("B160 exact original DAG preflight blocked")
	}
	return b160Fixture{scopes, items, derived, parent, preview, exe}
}

func TestB160HighBudgetNativeOfflinePreflight(t *testing.T) {
	path, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	route := b160Route{"https://api.minimax.cn/v1", "DeepSeek-Flash", config.ProtocolOpenAIChatCompletions, contract.ProviderIDCustom, "MINIMAX_API_KEY"}
	other := route
	other.Model = "MiniMax-M3.1-Flash"
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Error("offline preflight constructed a provider")
		return nil, ErrTaskConflict
	}}
	f := b160PrepareFixture(t, t.Context(), root, path, b160Review{Routes: [2]b160Route{route, other}}, svc)
	for i, config := range f.derived {
		_, hash, e := f.scopes[i].resolve()
		if e != nil {
			t.Fatal("offline scope")
		}
		// Required admission must be blocked before any provider. Both plans
		// and graph have already been validated at the real high-budget shape.
		if enforceAdmissionGate(f.scopes[i].StateDir, hash, config) == nil {
			t.Fatal("offline unadmitted provider could run")
		}
		card, e := resolveRunProviderCard(config)
		if e != nil || card.MaxOutputTokens != b160RequestOutput || config.Budget.MaxOutputTokens != b160CumulativeOutput {
			t.Fatal("B163 exact conservative per-request/cumulative Run preflight failed")
		}
		if _, e = resolveProviderCard(config); e == nil {
			t.Fatal("single-request legacy caller silently accepted cumulative budget")
		}

	}
	f.executable.verify(t)
	t.Log("offline exact mixed-route native plans: cap48+48=96, approval wait86400, provider admission required and absent; zero model/network/Program")
}

// Actual entry is deliberately excluded from ordinary builds and requires a
// private root created for one externally approved exact source snapshot.
// No credentials, network, or writes occur without these gates.
func TestB160RealDAGPilot(t *testing.T) {
	path := os.Getenv("YIFOLD_B160_PILOT_ROOT")
	want := os.Getenv("YIFOLD_B160_PILOT_REVIEW_SHA256")
	if path == "" || !contract.ValidEvidenceDigest(want) || !filepath.IsAbs(path) || !strings.HasPrefix(filepath.Base(path), "b160-real-dag-") {
		t.Fatal("B160 explicit actual run approval missing")
	}
	physical, e := filepath.EvalSymlinks(path)
	info, ee := os.Lstat(path)
	if e != nil || ee != nil || physical != path || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("B160 private exact root required")
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		t.Fatal("B160 private root unavailable")
	}
	defer root.Close()
	pinned, e := root.Stat(".")
	if e != nil || !os.SameFile(info, pinned) {
		t.Fatal("B160 root changed")
	}
	entries, e := os.ReadDir(path)
	if e != nil || len(entries) != 2 || entries[0].Name() != "review.json" || entries[1].Name() != "source-manifest.sha256" {
		t.Fatal("B160 prior or unknown trial state: no replay")
	}
	review, e := b160ReadReview(root, want)
	if e != nil || b160VerifySnapshot(root, review) != nil {
		t.Fatal("B160 reviewed source/route digest mismatch")
	}
	if writeResidentReceipt(root, "claim.json", []byte(want+"\n")) != nil {
		t.Fatal("B160 exclusive activation already taken or unconfirmed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	var probes, workers [2]b160Audit
	phase := "claimed"
	receipt := map[string]any{"review_sha256": want}
	defer func() {
		receipt["phase"] = phase
		receipt["probes"] = [][]b160Physical{probes[0].snapshot(), probes[1].snapshot()}
		receipt["workers"] = [][]b160Physical{workers[0].snapshot(), workers[1].snapshot()}
		raw, e := json.Marshal(receipt)
		if e != nil || writeResidentReceipt(root, "receipt.json", raw) != nil {
			t.Error("B160 metadata receipt unavailable; no replay")
		}
	}()
	svc := Service{}
	fixture := b160PrepareFixture(t, ctx, root, path, review, svc)
	scopes, items, derived, parent, preview, exe := fixture.scopes, fixture.items, fixture.derived, fixture.parent, fixture.preview, fixture.executable
	receipt["graph_digest"] = preview.Digest
	// Explicit approved synthetic provider admission only. Never substitute a
	// probe decision from another state, old request budget or base config.
	phase = "admission"
	for i := range items {
		result, e := svc.checkProviderWithFactory(ctx, CheckProviderOptions{Config: derived[i], Workspace: scopes[i].Workspace, StateDir: scopes[i].StateDir, ProbeTools: true}, func(cfg config.Config, _ string) (ports.Provider, error) {
			if !reflect.DeepEqual(cfg, derived[i]) {
				return nil, ErrTaskConflict
			}
			return b160Provider(cfg, scopes[i], review.Routes[i], &probes[i], true)
		})
		if e != nil || result.Result != ProviderProbePass || result.ToolRoundtrip != ToolRoundtripOK || !result.UsageStreamed || len(probes[i].snapshot()) != 2 {
			t.Fatal("B160 required native admission probe not confirmed")
		}
		for _, row := range probes[i].snapshot() {
			if row.Failed || row.Status != 200 || row.WriteCallbacks != 1 || row.Wrote.IsZero() || row.Closed.IsZero() || b160VerifyDurablePhysical(scopes[i], row) != nil {
				t.Fatal("B160 probe durable physical evidence unconfirmed")
			}
		}
		if _, e = svc.ConfirmProviderAdmission(ctx, ConfirmProviderAdmissionOptions{Workspace: scopes[i].Workspace, StateDir: scopes[i].StateDir, Config: derived[i], ConfigFingerprint: result.ConfigFingerprint, RequestProfileFingerprint: result.RequestProfileFingerprint, EvidenceFingerprint: result.EvidenceFingerprint, Reason: "Explicitly confirmed B160 synthetic provider admission: " + want}); e != nil {
			t.Fatal("B160 native admission decision blocked")
		}
	}
	now := time.Now().UTC()
	grant, e := svc.recordGoalDAGGrantV1(ctx, scopes[2], preview, items[:], goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: want, AcceptedAt: now, ExpiresAt: now.Add(time.Hour)})
	if e != nil {
		t.Fatal("B160 original grant blocked")
	}
	receipt["grant_digest"] = grant.GrantDigest
	svc.NewProvider = func(cfg config.Config) (ports.Provider, error) {
		for i := range derived {
			if reflect.DeepEqual(cfg, derived[i]) {
				return b160Provider(cfg, scopes[i], review.Routes[i], &workers[i], false)
			}
		}
		return nil, ErrTaskConflict
	}
	phase = "native_dispatch"
	outcomes, dispatchErr := svc.runGoalDAGInitialRootsV1(ctx, scopes[2], preview.Plan, grant.GrantDigest, items[:], nil)
	phase = "cold_observation"
	receipt["root_count"] = len(outcomes)
	receipt["dispatch_returned_error"] = dispatchErr != nil
	if len(outcomes) != 2 {
		t.Fatal("B160 original root outcomes incomplete")
	}
	parentScope, parentHash, e := scopes[2].resolve()
	if e != nil {
		t.Fatal("B160 parent scope")
	}
	parentNow, parentAssignments, e := tasksqlite.ReadColdTask(ctx, parentScope.databasePath(parentHash), parent.ID)
	if e != nil || len(parentAssignments) != 0 || !reflect.DeepEqual(parent, parentNow) {
		t.Fatal("B160 original Goal mutated")
	}

	exactAsks := 0
	// Verify original current Task, two original Workflow events, unique Run
	// and exact model attempt/physical joins, not model prose. No resuming Ask.
	for i, role := range []string{"A", "B"} {
		sc, hash, e := scopes[i].resolve()
		if e != nil {
			t.Fatal("B160 scope unavailable")
		}
		row, assign, e := tasksqlite.ReadColdTask(ctx, sc.databasePath(hash), items[i].TaskID)
		if e != nil || len(assign) != 0 || row.State != task.Active || row.Completion != nil || row.WorkflowBinding == nil || row.WorkflowBinding.GoalDAGClaim == nil || row.WorkflowBinding.GoalDAGClaim.Attachment == nil {
			t.Fatal("B160 original Task attachment unavailable")
		}
		binding := row.WorkflowBinding.GoalDAGClaim
		if row.ValidateSchema() != nil || !row.WorkflowBinding.Attached || row.Revision != items[i].Plan.TaskRevision+2 || binding.GraphDigest != preview.Digest || binding.GrantDigest != grant.GrantDigest || binding.MaxModelRequests != b160Cap || binding.ChildTaskID != items[i].TaskID {
			t.Fatal("B160 original graph binding drift")
		}
		a := binding.Attachment
		p := workflowDBPath(sc.StateDir, hash)
		pin, e := os.Lstat(p)
		if e != nil {
			t.Fatal("B160 Workflow unavailable")
		}
		chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, p, pin, hash, workflow.ID(row.WorkflowBinding.WorkflowID), nil)
		if e != nil || len(chain.Events) != 2 || chain.Events[0].EventHash != a.CreatedEventHash || chain.Snapshot == nil || chain.Snapshot.Finished || chain.Events[1].Type != workflow.EventStepStarted || chain.Snapshot.GoalDAGClaimIntent == nil || chain.Snapshot.SessionID != a.SessionID || chain.Snapshot.GoalDAGClaimIntent.WorkerRunID != a.WorkerRunID {
			t.Fatal("B160 original Workflow not at first Worker boundary")
		}
		attempts := chain.Snapshot.Attempts[taskWorkerStepID]
		if len(attempts) != 1 || string(attempts[0].RunID) != a.WorkerRunID || attempts[0].CreationEventID != a.WorkerCreationEventID || attempts[0].ConfigFingerprint != derived[i].Fingerprint() {
			t.Fatal("B160 original Worker identity unavailable")
		}
		j, e := openReadOnlyJournalContext(ctx, sc.StateDir, hash)
		if e != nil {
			t.Fatal("B160 original Run unavailable")
		}
		ids, e := j.RunIDs(ctx)
		run, events, ee := readWorkflowAttempt(ctx, j, hash, a.SessionID, attempts[0])
		j.Close()
		if e != nil || ee != nil || !slices.Equal(ids, []domain.RunID{attempts[0].RunID}) || run.LastMutationSeq != 0 {
			t.Fatal("B160 original singular Run or no-mutation proof unavailable")
		}
		logical := map[domain.AttemptID]domain.Event{}
		closed := map[domain.AttemptID]bool{}
		input, output := 0, 0
		usageUnknown := 0
		exactPatch := false
		readSucceeded := false
		readOps := map[domain.OperationID]bool{}
		for _, event := range events {
			switch event.Type {
			case domain.EventModelRequestStarted:
				if event.AttemptID == nil {
					t.Fatal("B160 missing logical attempt")
				}
				logical[*event.AttemptID] = event
			case domain.EventModelResponseFinished:
				var p struct {
					Usage     *ports.Usage `json:"usage"`
					Estimated bool         `json:"usage_estimated"`
				}
				if event.AttemptID == nil || json.Unmarshal(event.Payload, &p) != nil {
					t.Fatal("B160 invalid response ledger")
				}
				closed[*event.AttemptID] = true
				if p.Usage == nil || p.Estimated || p.Usage.PromptTokens < 0 || p.Usage.CompletionTokens < 0 || p.Usage.PromptTokens > b160Input || p.Usage.CompletionTokens > b160RequestOutput {
					usageUnknown++
				} else {
					input += p.Usage.PromptTokens
					output += p.Usage.CompletionTokens
				}
			case domain.EventModelRequestFailed:
				if event.AttemptID == nil {
					t.Fatal("B160 missing failed attempt")
				}
				closed[*event.AttemptID] = true
				usageUnknown++
			case domain.EventToolCallProposed:
				if event.OperationID != nil {
					var read struct {
						ToolName  string `json:"tool_name"`
						Arguments struct {
							Path string `json:"path"`
						} `json:"arguments"`
					}
					if json.Unmarshal(event.Payload, &read) == nil && read.ToolName == "read_file" && read.Arguments.Path == "marker.txt" {
						readOps[*event.OperationID] = true
					}
				}
				if run.PendingApproval == nil || event.OperationID == nil || *event.OperationID != run.PendingApproval.OperationID {
					continue
				}
				var p struct {
					ToolName  string          `json:"tool_name"`
					Arguments json.RawMessage `json:"arguments"`
				}
				if json.Unmarshal(event.Payload, &p) != nil || p.ToolName != "apply_patch" {
					continue
				}
				var args struct {
					Path, Mode   string
					ExpectedSHA  string `json:"expected_sha256"`
					Replacements []struct{ Old, New string }
				}
				if json.Unmarshal(p.Arguments, &args) == nil && args.Path == "marker.txt" && args.Mode == "update" && args.ExpectedSHA == b139SHA(b139Marker(role, false)) && len(args.Replacements) == 1 && strings.TrimSuffix(args.Replacements[0].Old, "\n") == strings.TrimSpace(b139Marker(role, false)) && strings.TrimSuffix(args.Replacements[0].New, "\n") == strings.TrimSpace(b139Marker(role, true)) && strings.HasSuffix(args.Replacements[0].Old, "\n") == strings.HasSuffix(args.Replacements[0].New, "\n") {
					exactPatch = true
				}
			case domain.EventToolResultAppended:
				if event.OperationID == nil || !readOps[*event.OperationID] {
					continue
				}
				var p struct {
					OK        bool   `json:"ok"`
					Code      string `json:"code"`
					SHA       string `json:"sha256"`
					Bytes     int64  `json:"bytes"`
					Truncated bool   `json:"truncated"`
				}
				if json.Unmarshal(event.Payload, &p) == nil && p.OK && p.Code == "ok" && p.SHA == b139SHA(b139Marker(role, false)) && p.Bytes == int64(len(b139Marker(role, false))) && !p.Truncated {
					readSucceeded = true
				}
			case domain.EventOperationStarted:
				if run.PendingApproval != nil && event.OperationID != nil && *event.OperationID == run.PendingApproval.OperationID {
					t.Fatal("B160 pending operation started")
				}
			case domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventVerificationStarted, domain.EventVerificationCommandProposed, domain.EventSubagentDelegated:
				t.Fatal("B160 prohibited stage/effect")
			}
		}
		rows := workers[i].snapshot()
		if len(rows) > b160Cap || len(logical) > b160Cap || input > b160Input || output > b160CumulativeOutput {
			t.Fatal("B160 reviewed cap exceeded")
		}
		physicalConfirmed := 0
		for _, physical := range rows {
			start, ok := logical[physical.Attempt]
			if !ok || physical.Run != run.ID || physical.Reserved.Before(start.OccurredAt) {
				t.Fatal("B160 physical attempt lacks original Journal start")
			}
			if b160VerifyDurablePhysical(sc, physical) == nil && !physical.Failed && physical.Status == 200 && physical.WriteCallbacks == 1 && !physical.Wrote.IsZero() && !physical.Closed.IsZero() {
				physicalConfirmed++
			}
		}
		marker, e := os.ReadFile(filepath.Join(sc.Workspace, "marker.txt"))
		if e != nil || string(marker) != b139Marker(role, false) {
			t.Fatal("B160 marker effect detected")
		}
		var workerOutcome *goalDAGInitialRootOutcomeV1
		for k := range outcomes {
			if outcomes[k].TaskID == row.ID {
				if workerOutcome != nil {
					t.Fatal("B160 duplicate root outcome")
				}
				workerOutcome = &outcomes[k]
			}
		}
		var waiting *ports.WaitingApprovalError
		pendingOutcome := workerOutcome != nil && workerOutcome.Outcome.ClaimRecorded && workerOutcome.Outcome.ClaimDigest == row.WorkflowBinding.GoalDAGClaim.ClaimDigest && workerOutcome.Outcome.Attachment.Attached && workerOutcome.Outcome.Worker.RunObserved && workerOutcome.Outcome.Worker.AttemptRecorded && workerOutcome.Outcome.Worker.RunID == run.ID && workerOutcome.Outcome.Worker.StepStarted.EventHash == chain.Events[1].EventHash && errors.As(workerOutcome.Err, &waiting) && run.PendingApproval != nil && waiting.RunID == run.ID && waiting.OperationID == run.PendingApproval.OperationID && waiting.Fingerprint == run.PendingApproval.Fingerprint
		if pendingOutcome && run.Phase() == "waiting_approval" && exactPatch && readSucceeded && len(rows) == len(logical) && len(logical) == len(closed) && physicalConfirmed == len(rows) && usageUnknown == 0 {
			exactAsks++
		}
		receipt["root_"+role] = map[string]any{"task_id": row.ID, "workflow_id": row.WorkflowBinding.WorkflowID, "run_id": run.ID, "worker_config_fingerprint": a.WorkerConfigFingerprint, "journal_head": events[len(events)-1].EventHash, "phase": run.Phase(), "logical_requests": len(logical), "logical_closed": len(closed), "physical_intents_observed": len(rows), "physical_http_closed_confirmed": physicalConfirmed, "adapter_normalized_usage_input": input, "adapter_normalized_usage_output": output, "usage_unknown_attempts": usageUnknown, "raw_provider_usage": "unavailable", "billing": "unavailable", "exact_patch_ask": exactPatch, "original_pending_outcome": pendingOutcome, "read_succeeded": readSucceeded}
	}
	receipt["exact_asks"] = exactAsks
	overlap := time.Duration(0)
	for _, a := range workers[0].snapshot() {
		for _, b := range workers[1].snapshot() {
			if d := b160Overlap(a, b); d > overlap {
				overlap = d
			}
		}
	}
	receipt["client_write_to_body_close_overlap_ns"] = int64(overlap)
	exe.verify(t)
	phase = "observed_no_effect"
	if exactAsks != 2 {
		t.Fatal("B160 actual model outcome did not reach two exact patch Ask; hold, never replay")
	}
	t.Logf("B160 two original pending Ask; client-observed overlap %s; no patch, Program, Review or Task acceptance", overlap)
}
