package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b292Raw = "PRIVATE_SYNTHETIC_SEND_GUARD_MARKER"

type b292RoundTrip func(*http.Request) (*http.Response, error)

func (f b292RoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func b292Request(t *testing.T, ctx context.Context, id domain.AttemptID) *http.Request {
	t.Helper()
	ctx = ports.WithModelAttempt(ctx, ports.ModelAttempt{ID: id, RunID: domain.NewRunID(), RemainingOutput: 17})
	r, e := http.NewRequestWithContext(ctx, http.MethodPost, "https://synthetic.invalid", strings.NewReader(`{"synthetic":true}`))
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestModelSendLocalOriginB292(t *testing.T) {
	state := t.TempDir()
	id := domain.NewAttemptID()
	calls := 0
	tr := modelSendTransport{stateDir: state, protocol: "openai-chat-completions", guard: func(context.Context) error { return fmt.Errorf(b292Raw+": %w", ErrTaskConflict) }, next: b292RoundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected synthetic send")
	})}
	_, e := tr.RoundTrip(b292Request(t, t.Context(), id))
	entries, _ := os.ReadDir(filepath.Join(state, modelSendsDir))
	raw := e != nil && strings.Contains(e.Error(), b292Raw)
	t.Logf("old/new guard observation: raw=%v sends=%d records=%d", raw, calls, len(entries))
	if e == nil || raw || !errors.Is(e, ErrTaskConflict) || calls != 0 || len(entries) != 1 {
		t.Fatal("local guard raw/identity/intent boundary failed")
	}
	var class interface{ ErrorClass() string }
	if !errors.As(e, &class) || class.ErrorClass() != "model_send_guard_after_intent" {
		t.Fatal("closed local origin unavailable")
	}
}

func b292Assert(t *testing.T, e error, kind ports.ModelSendFailureKindV1, conflict, canceled bool) {
	t.Helper()
	var d *ports.ModelSendDiagnosticV1
	if !errors.As(e, &d) || d.Kind() != kind || strings.Contains(e.Error(), b292Raw) || errors.Is(e, ErrTaskConflict) != conflict || errors.Is(e, context.Canceled) != canceled {
		t.Fatal("closed local reason or known sentinel mismatch", kind)
	}
}
func b292ExactRequest(t *testing.T, ctx context.Context, a ports.ModelAttempt, url string) *http.Request {
	t.Helper()
	r, e := http.NewRequestWithContext(ports.WithModelAttempt(ctx, a), http.MethodPost, url, strings.NewReader(`{"synthetic":true}`))
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func b292Record(t *testing.T, root string, id domain.AttemptID, suffix string) []byte {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(root, fmt.Sprintf("%x.%s.json", sha256.Sum256([]byte(id)), suffix)))
	if e != nil {
		t.Fatal(e)
	}
	return raw
}

type b292CloseBody struct {
	io.ReadCloser
	closed *atomic.Bool
}

func (b b292CloseBody) Close() error { b.closed.Store(true); return b.ReadCloser.Close() }

func TestModelSendTLSNativeReceiptsB292(t *testing.T) {
	for _, mode := range []string{"known", "receipt_collision"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			a := ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: 17}
			var hits atomic.Int32
			var closed atomic.Bool
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				// Exact intent already exists when the local TLS listener sees the request.
				if _, e := os.Stat(filepath.Join(state, modelSendsDir, fmt.Sprintf("%x.intent.json", sha256.Sum256([]byte(a.ID))))); e != nil {
					t.Error("intent missing before physical request")
				}
				fmt.Fprint(w, "synthetic response")
			}))
			defer srv.Close()
			tr := modelSendTransport{stateDir: state, protocol: "openai-chat-completions", next: b292RoundTrip(func(req *http.Request) (*http.Response, error) {
				response, e := srv.Client().Transport.RoundTrip(req)
				if e != nil {
					return nil, e
				}
				response.Body = b292CloseBody{response.Body, &closed}
				if mode == "receipt_collision" {
					path := filepath.Join(state, modelSendsDir, fmt.Sprintf("%x.http.json", sha256.Sum256([]byte(a.ID))))
					f, fe := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
					if fe != nil {
						t.Fatal(fe)
					}
					_, fe = f.Write([]byte("existing synthetic receipt sentinel"))
					if fe = errors.Join(fe, f.Close()); fe != nil {
						t.Fatal(fe)
					}
				}
				return response, nil
			})}
			root := filepath.Join(state, modelSendsDir)
			req := func() *http.Request { return b292ExactRequest(t, t.Context(), a, srv.URL) }
			response, e := tr.RoundTrip(req())
			if mode == "known" {
				if e != nil || response == nil || response.StatusCode != 200 {
					t.Fatal("known native response lost", e)
				}
				response.Body.Close()
			} else {
				if response != nil {
					t.Fatal("unconfirmed response exposed")
				}
				b292Assert(t, e, ports.ModelSendFailureHTTPReceiptV1, false, false)
			}
			if hits.Load() != 1 || !closed.Load() {
				t.Fatal("physical request or close mismatch")
			}
			intent := b292Record(t, root, a.ID, "intent")
			var i modelSendIntent
			if json.Unmarshal(intent, &i) != nil || i.Attempt != a.ID || i.Run != a.RunID || i.Protocol != "openai-chat-completions" || i.Remaining != 17 || i.BodySHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(`{"synthetic":true}`))) {
				t.Fatal("native intent format changed")
			}
			http := b292Record(t, root, a.ID, "http")
			if mode == "known" {
				var h modelHTTPObservation
				if json.Unmarshal(http, &h) != nil || h.Attempt != a.ID || h.Status != 200 {
					t.Fatal("native HTTP observation changed")
				}
			} else if string(http) != "existing synthetic receipt sentinel" {
				t.Fatal("occupied receipt overwritten")
			}
			_, e = tr.RoundTrip(req())
			b292Assert(t, e, ports.ModelSendFailureIntentV1, false, false)
			if hits.Load() != 1 || string(b292Record(t, root, a.ID, "intent")) != string(intent) || string(b292Record(t, root, a.ID, "http")) != string(http) {
				t.Fatal("duplicate original send/record changed")
			}
			t.Logf("native TLS physical=%d mode=%s original records preserved", hits.Load(), mode)
		})
	}
}
func TestModelSendLocalBoundariesB292(t *testing.T) {
	for _, mode := range []string{"request", "attempt", "body", "directory", "pinned_guard", "context_digest", "post_guard", "post_cancel"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			a := ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: 17}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := b292ExactRequest(t, ctx, a, "https://synthetic.invalid")
			var sends atomic.Int32
			tr := modelSendTransport{stateDir: state, protocol: "openai-chat-completions", next: b292RoundTrip(func(*http.Request) (*http.Response, error) {
				sends.Add(1)
				return nil, errors.New("unexpected synthetic send")
			})}
			want := ports.ModelSendFailureRequestV1
			conflict := true
			canceled := false
			intentExpected := false
			switch mode {
			case "request":
				req.Method = http.MethodGet
			case "attempt":
				want = ports.ModelSendFailureAttemptV1
				req = req.WithContext(ctx)
				root, e := os.OpenRoot(state)
				if e != nil {
					t.Fatal(e)
				}
				defer root.Close()
				tr.pinnedRoot = root
				tr.guard = func(context.Context) error { return nil }
			case "body":
				want = ports.ModelSendFailureBodyV1
				req.GetBody = func() (io.ReadCloser, error) { return nil, errors.New(b292Raw) }
			case "directory":
				want = ports.ModelSendFailureDirectoryV1
				conflict = false
				if e := os.WriteFile(filepath.Join(state, modelSendsDir), []byte("occupied"), 0600); e != nil {
					t.Fatal(e)
				}
			case "pinned_guard":
				want = ports.ModelSendFailureGuardBeforeIntentV1
				root, e := os.OpenRoot(state)
				if e != nil {
					t.Fatal(e)
				}
				defer root.Close()
				tr.pinnedRoot = root
				tr.guard = func(context.Context) error { return errors.New(b292Raw) }
			case "context_digest":
				want = ports.ModelSendFailureContextDigestV1
				tr.personalContextDigest = b292Raw
			case "post_guard":
				want = ports.ModelSendFailureGuardAfterIntentV1
				intentExpected = true
				tr.guard = func(context.Context) error { return errors.Join(ErrTaskConflict, errors.New(b292Raw)) }
			case "post_cancel":
				want = ports.ModelSendFailureContextAfterIntentV1
				intentExpected = true
				conflict = false
				canceled = true
				tr.guard = func(context.Context) error { cancel(); return nil }
			}
			_, e := tr.RoundTrip(req)
			b292Assert(t, e, want, conflict, canceled)
			if sends.Load() != 0 {
				t.Fatal("local hold sent data")
			}
			paths, _ := filepath.Glob(filepath.Join(state, modelSendsDir, "*.json"))
			if intentExpected {
				if len(paths) != 1 || !strings.HasSuffix(paths[0], ".intent.json") {
					t.Fatal("original intent not retained")
				}
				tr.guard = nil
				_, e = tr.RoundTrip(b292ExactRequest(t, t.Context(), a, "https://synthetic.invalid"))
				b292Assert(t, e, ports.ModelSendFailureIntentV1, false, false)
			} else if len(paths) != 0 {
				t.Fatal("pre-intent failure recorded send")
			}
			if sends.Load() != 0 {
				t.Fatal("duplicate sent after hold")
			}
		})
	}
}
func TestModelSendFourProtocolOuterB292(t *testing.T) {
	for _, protocol := range []string{config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolGeminiGenerate, config.ProtocolOpenAIResponses} {
		t.Run(protocol, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(500) }))
			defer srv.Close()
			state := t.TempDir()
			if e := os.WriteFile(filepath.Join(state, modelSendsDir), []byte("occupied"), 0600); e != nil {
				t.Fatal(e)
			}
			cfg := config.Defaults()
			cfg.Provider.ID = "custom"
			cfg.Provider.BaseURL = srv.URL
			cfg.Provider.Protocol = protocol
			cfg.Provider.Model = "fake"
			cfg.Provider.APIKeyEnv = "YIFOLD_B292_SYNTHETIC_KEY"
			cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true}
			t.Setenv("YIFOLD_B292_SYNTHETIC_KEY", "synthetic-test-only")
			client, e := (Service{}).withModelState(state).provider(cfg, t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: 17})
			e = client.Stream(ctx, ports.ModelRequest{Model: "fake"}, func(ports.ModelEvent) error { return nil })
			var outer ports.ClassifiedError
			var local *ports.ModelSendDiagnosticV1
			if !errors.As(e, &outer) || outer.ErrorClass() != "transport" || !outer.IsRetryable() || !errors.As(e, &local) || local.Kind() != ports.ModelSendFailureDirectoryV1 || hits.Load() != 0 {
				t.Fatal("outer owner, retryability or native provenance lost")
			}
		})
	}
}

func TestModelSendPinnedPostGuardB292(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	fallback := filepath.Join(t.TempDir(), "no-fallback")
	id := domain.NewAttemptID()
	a := ports.ModelAttempt{ID: id, RunID: domain.NewRunID(), RemainingOutput: 17}
	guards, sends := 0, 0
	tr := modelSendTransport{stateDir: fallback, protocol: "openai-chat-completions", pinnedRoot: root, guard: func(context.Context) error {
		guards++
		if guards == 1 {
			return nil
		}
		return errors.Join(ErrTaskConflict, context.DeadlineExceeded, errors.New(b292Raw))
	}, next: b292RoundTrip(func(*http.Request) (*http.Response, error) { sends++; return nil, errors.New("unexpected send") })}
	req := func() *http.Request { return b292ExactRequest(t, t.Context(), a, "https://synthetic.invalid") }
	_, e = tr.RoundTrip(req())
	b292Assert(t, e, ports.ModelSendFailureGuardAfterIntentV1, true, false)
	if !errors.Is(e, context.DeadlineExceeded) || guards != 2 || sends != 0 {
		t.Fatal("pinned guard ordering or deadline identity lost")
	}
	original := b292Record(t, dir, id, "intent")
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 1 {
		t.Fatal("pinned prewire ledger shape changed")
	}
	if _, e = os.Lstat(fallback); !os.IsNotExist(e) {
		t.Fatal("absolute fallback unexpectedly created")
	}
	tr.guard = func(context.Context) error { return nil }
	_, e = tr.RoundTrip(req())
	b292Assert(t, e, ports.ModelSendFailureIntentV1, false, false)
	if sends != 0 || string(b292Record(t, dir, id, "intent")) != string(original) {
		t.Fatal("pinned intent replay or mutate")
	}
}
func TestModelSendDownstreamStatusZeroB292(t *testing.T) {
	state := t.TempDir()
	a := ports.ModelAttempt{ID: domain.NewAttemptID(), RunID: domain.NewRunID(), RemainingOutput: 17}
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h, ok := w.(http.Hijacker)
		if !ok {
			t.Error("synthetic HTTP1 close unavailable")
			return
		}
		c, _, e := h.Hijack()
		if e != nil {
			t.Error("synthetic close failed")
			return
		}
		c.Close()
	}))
	defer srv.Close()
	tr := modelSendTransport{stateDir: state, protocol: "openai-chat-completions", next: srv.Client().Transport}
	req := func() *http.Request { return b292ExactRequest(t, t.Context(), a, srv.URL) }
	res, e := tr.RoundTrip(req())
	var local *ports.ModelSendDiagnosticV1
	if e == nil || res != nil || errors.As(e, &local) || hits.Load() != 1 {
		t.Fatal("actual downstream error falsely assigned pre-send origin")
	}
	dir := filepath.Join(state, modelSendsDir)
	intent := b292Record(t, dir, a.ID, "intent")
	http := b292Record(t, dir, a.ID, "http")
	var observation modelHTTPObservation
	if json.Unmarshal(http, &observation) != nil || observation.Attempt != a.ID || observation.Status != 0 {
		t.Fatal("native unknown status changed")
	}
	_, e = tr.RoundTrip(req())
	b292Assert(t, e, ports.ModelSendFailureIntentV1, false, false)
	if hits.Load() != 1 || string(intent) != string(b292Record(t, dir, a.ID, "intent")) || string(http) != string(b292Record(t, dir, a.ID, "http")) {
		t.Fatal("unknown physical attempt replayed")
	}
}
