package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b351SSE(w http.ResponseWriter, old bool) {
	args := map[string]any{"path": "fixture.txt", "mode": "create", "content": "synthetic"}
	if !old {
		args["expected_sha256"] = "absent"
	}
	raw, _ := json.Marshal(args)
	call := map[string]any{"index": 0, "id": "one", "type": "function", "function": map[string]any{"name": "apply_patch", "arguments": string(raw)}}
	response, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{call}}, "finish_reason": "tool_calls"}}})
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\ndata: [DONE]\n\n", response)
}
func b351WireCfg(base string) config.Config {
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = base + "/v1"
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.Model = "synthetic-wire-only"
	cfg.Budget.MaxOutputTokens = 128
	cfg.Provider.Capability.StopReasons = []string{"tool_calls", "stop"}
	cfg.Provider.Generation = nil
	return cfg
}
func b351Tools() []ports.ToolSpec {
	out := []ports.ToolSpec{}
	for _, n := range []string{"read_file", "list_files", "search_text", "apply_patch"} {
		out = append(out, ports.ToolSpec{Name: n, Description: "test " + n, Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)})
	}
	return out
}
func TestNativeSelectedInitialWireB351Transport(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("native private scope only")
	}
	for _, mode := range []string{"positive", "redirect", "429", "wrong_body", "deny_after_intent", "preexisting", "wrong_cert", "divergent_getbody", "duplicate_wire", "sticky_state", "intent_mode", "http_mode"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			var gotSHA atomic.Value
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("wrong wire request")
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
			defer server.Close()
			cfg := b351WireCfg(server.URL)
			cert := server.Certificate().Raw
			if mode == "wrong_cert" {
				key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if e != nil {
					t.Fatal(e)
				}
				now := time.Now()
				template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
				cert, e = x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
				if e != nil {
					t.Fatal(e)
				}
			}
			review, e := newGoalDAGNativeInitialWireReviewV1(cfg, cert)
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
			if mode == "sticky_state" {
				if e = os.Chmod(state, 0700|os.ModeSticky); e != nil {
					t.Fatal(e)
				}
			}
			pin, e := os.Lstat(state)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "sticky_state" && pin.Mode()&os.ModeSticky == 0 {
				t.Fatal("sticky mode fixture not installed")
			}
			if mode == "preexisting" {
				if e = os.Mkdir(filepath.Join(state, modelSendsDir), 0700); e != nil {
					t.Fatal(e)
				}
			}
			calls := 0
			guard := func(context.Context) error {
				calls++
				if mode == "deny_after_intent" && calls >= 4 {
					return ErrTaskConflict
				}
				if mode == "intent_mode" && calls == 4 {
					records, e := os.ReadDir(filepath.Join(state, modelSendsDir))
					if e != nil || len(records) != 1 {
						t.Fatal("actual intent unavailable", e)
					}
					path := filepath.Join(state, modelSendsDir, records[0].Name())
					if e = os.Chmod(path, 0600|os.ModeSticky); e != nil {
						t.Fatal(e)
					}
					fi, e := os.Lstat(path)
					if e != nil || fi.Mode()&os.ModeSticky == 0 {
						t.Fatal("special intent mode not installed", e)
					}
				}

				return nil
			}
			wire, e := newGoalDAGNativeInitialWireV1(t.Context(), review, cfg, state, pin, guard)
			if mode == "sticky_state" {
				if _, le := os.Lstat(filepath.Join(state, modelSendsDir)); e == nil || !os.IsNotExist(le) || hits.Load() != 0 {
					t.Fatal("invalid full state mode mutated send namespace", e, le, hits.Load())
				}
				return
			}
			if mode == "preexisting" {
				if e == nil || hits.Load() != 0 {
					t.Fatal("existing directory adopted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			defer wire.close()
			a := ports.ModelAttempt{RunID: domain.NewRunID(), ID: domain.NewAttemptID(), RemainingOutput: cfg.Budget.MaxOutputTokens}
			tools := b351Tools()
			request := ports.ModelRequest{Model: cfg.Provider.Model, Messages: []ports.Message{{Role: "system", Content: "system fixture"}, {Role: "user", Content: "task fixture"}}, Tools: tools}
			if e = wire.arm(request, a, time.Now().UTC(), "system fixture", "task fixture", tools); e != nil {
				t.Fatal(e)
			}
			if mode == "wrong_body" {
				request.Messages[1].Content = "other task"
			}
			provider, e := (Service{}).providerWithReviewedRequestPolicy(cfg, "", refuseBuilderRedirect, true, true, nil, wire, "")
			if e != nil {
				t.Fatal(e)
			}
			ctx := ports.WithModelAttempt(t.Context(), a)
			if mode == "divergent_getbody" || mode == "duplicate_wire" {
				raw := bytes.Clone(wire.expected)
				if mode == "duplicate_wire" {
					raw = append([]byte(`{"model":"synthetic-wire-only",`), raw[1:]...)
				}
				req, e := http.NewRequestWithContext(ctx, http.MethodPost, review.endpoint, bytes.NewReader(raw))
				if e != nil {
					t.Fatal(e)
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "text/event-stream")
				if mode == "divergent_getbody" {
					req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(append(raw, byte(' ')))), nil }
				}
				if _, e = wire.RoundTrip(req); e == nil || hits.Load() != 0 || !wire.names(0) {
					t.Fatal("invalid physical raw body forwarded", e)
				}
				return
			}
			callsOut := 0
			e = provider.Stream(ctx, request, func(ev ports.ModelEvent) error {
				if ev.Kind == ports.ToolCallEvent {
					callsOut++
				}
				return nil
			})
			if mode == "positive" || mode == "http_mode" {
				if e != nil || hits.Load() != 1 || callsOut != 1 || !wire.confirmed() || wire.bodySHA != gotSHA.Load() {
					t.Fatal("actual wire", e, hits.Load(), callsOut, wire.confirmed())
				}
			}
			if mode == "http_mode" {
				path := filepath.Join(state, modelSendsDir, taskCoordinatorRecordNameV1(a.ID, "http"))
				if e = os.Chmod(path, 0600|os.ModeSticky); e != nil {
					t.Fatal(e)
				}
				fi, e := os.Lstat(path)
				if e != nil || fi.Mode()&os.ModeSticky == 0 {
					t.Fatal("special receipt mode not installed", e)
				}
				if _, e = wire.readProof(); e == nil {
					t.Fatal("special full HTTP receipt mode accepted")
				}
			}
			if mode != "positive" && mode != "http_mode" {
				want := int32(1)
				if mode == "wrong_body" || mode == "deny_after_intent" || mode == "wrong_cert" || mode == "intent_mode" {
					want = 0
				}
				if e == nil || hits.Load() != want || wire.confirmed() {
					t.Fatal("unexpected transport", mode, e, hits.Load(), want)
				}
			}
			if e = provider.Stream(ctx, request, func(ports.ModelEvent) error { return nil }); e == nil {
				t.Fatal("repeated request")
			}
		})
	}
}
func TestNativeSelectedInitialWireB351ReviewRejects(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected network") }))
	defer server.Close()
	cfg := b351WireCfg(server.URL)
	for _, bad := range []string{strings.Replace(cfg.Provider.BaseURL, "127.0.0.1", "localhost", 1), cfg.Provider.BaseURL + "/", cfg.Provider.BaseURL + "?x=1", strings.Replace(cfg.Provider.BaseURL, "https", "http", 1), "https://example.com/v1"} {
		c := cfg
		c.Provider.BaseURL = bad
		if _, e := newGoalDAGNativeInitialWireReviewV1(c, server.Certificate().Raw); e == nil {
			t.Fatal("nonliteral endpoint accepted")
		}
	}
}
