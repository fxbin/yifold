// Package-private synthetic loopback wire only; no generic Boot, provider credentials,
// new authority, or external route. The native App owner supplies exact phase facts.
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

const goalDAGNativeInitialWireMaxV1 = 64 * 1024

type goalDAGNativeInitialWireReviewV1 struct {
	// Only the synthetic TLS leaf is supplied by the fixture, before original claims.
	certDER                     []byte
	endpoint, configFingerprint string
}

func newGoalDAGNativeInitialWireReviewV1(cfg config.Config, certDER []byte) (*goalDAGNativeInitialWireReviewV1, error) {
	u, e := url.Parse(cfg.Provider.BaseURL)
	if e != nil || u == nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Path != "/v1" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.Opaque != "" || u.String() != cfg.Provider.BaseURL || cfg.Provider.Protocol != config.ProtocolOpenAIChatCompletions || cfg.Provider.Model == "" || cfg.Budget.MaxOutputTokens <= 0 || len(certDER) == 0 || len(certDER) > 16*1024 {
		return nil, ErrTaskConflict
	}
	port, e := strconv.Atoi(u.Port())
	if e != nil || port < 1 || port > 65535 || u.Host != net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) {
		return nil, ErrTaskConflict
	}
	// This initial fixture opts into no generation override other than an explicit cap.
	if g := cfg.Provider.Generation; g != nil && (g.TemperatureMilli != nil || g.TopPMilli != nil || g.ReasoningEffort != "" || g.ToolChoice != "" || (g.MaxOutputTokens != nil && *g.MaxOutputTokens <= 0)) {
		return nil, ErrTaskConflict
	}
	cert, e := x509.ParseCertificate(certDER)
	if e != nil || cert.VerifyHostname("127.0.0.1") != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
		return nil, ErrTaskConflict
	}
	return &goalDAGNativeInitialWireReviewV1{certDER: bytes.Clone(certDER), endpoint: u.String() + "/chat/completions", configFingerprint: cfg.Fingerprint()}, nil
}
func (r *goalDAGNativeInitialWireReviewV1) valid(cfg config.Config) bool {
	if r == nil {
		return false
	}
	x, e := newGoalDAGNativeInitialWireReviewV1(cfg, r.certDER)
	return e == nil && reflect.DeepEqual(x, r)
}
func (r *goalDAGNativeInitialWireReviewV1) transport() (*http.Transport, error) {
	if r == nil {
		return nil, ErrTaskConflict
	}
	cert, e := x509.ParseCertificate(r.certDER)
	if e != nil {
		return nil, ErrTaskConflict
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	u, e := url.Parse(r.endpoint)
	if e != nil || u.Hostname() != "127.0.0.1" {
		return nil, ErrTaskConflict
	}
	expected := bytes.Clone(r.certDER)
	return &http.Transport{
		Proxy: nil, DisableKeepAlives: true, ForceAttemptHTTP2: false, DisableCompression: true,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != u.Host {
				return nil, ErrTaskConflict
			}
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp4", address)
		},
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "127.0.0.1", NextProtos: []string{"http/1.1"}, VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.VerifiedChains) == 0 || len(s.PeerCertificates) != 1 || !bytes.Equal(s.PeerCertificates[0].Raw, expected) {
				return ErrTaskConflict
			}
			return nil
		}},
	}, nil
}
func goalDAGNativeInitialWireExpectedV1(cfg config.Config, r ports.ModelRequest, a ports.ModelAttempt, system, task string, tools []ports.ToolSpec) ([]byte, error) {
	if r.Model != cfg.Provider.Model || a.RunID == "" || a.ID == "" || a.RemainingOutput <= 0 || a.RemainingOutput != cfg.Budget.MaxOutputTokens || system == "" || task == "" || len(r.Messages) != 2 || !reflect.DeepEqual(r.Messages, []ports.Message{{Role: "system", Content: system}, {Role: "user", Content: task}}) || len(tools) != 4 || !reflect.DeepEqual(r.Tools, tools) {
		return nil, ErrTaskConflict
	}
	cap := a.RemainingOutput
	if g := cfg.Provider.Generation; g != nil && g.MaxOutputTokens != nil {
		cap = min(cap, *g.MaxOutputTokens)
	}
	if cap <= 0 {
		return nil, ErrTaskConflict
	}
	wireTools := make([]any, 0, len(tools))
	for _, t := range tools {
		parameters, e := canonicaljson.NormalizeObjectMembers(t.Parameters)
		if e != nil || t.Name == "" {
			return nil, ErrTaskConflict
		}
		f := map[string]any{"name": t.Name, "parameters": parameters}
		if t.Description != "" {
			f["description"] = t.Description
		}
		wireTools = append(wireTools, map[string]any{"type": "function", "function": f})
	}
	raw, e := json.Marshal(map[string]any{"model": r.Model, "messages": r.Messages, "tools": wireTools, "stream": true, "stream_options": map[string]any{"include_usage": true}, "max_tokens": cap})
	if e != nil || len(raw) == 0 || len(raw) > goalDAGNativeInitialWireMaxV1 {
		return nil, ErrTaskConflict
	}
	return canonicaljson.NormalizeObjectMembers(raw)
}

type goalDAGNativeInitialWireV1 struct {
	self                    *goalDAGNativeInitialWireV1
	review                  *goalDAGNativeInitialWireReviewV1
	credentialFixture       *goalDAGNativeInitialCredentialedLoopbackV1
	credentialedReview      *goalDAGNativeInitialRemoteReviewV1
	credentialedAfterIntent func(context.Context) error
	cfg                     config.Config
	statePath               string
	statePin, dirPin        os.FileInfo
	state, dir              *os.Root
	tls                     *http.Transport
	guard                   func(context.Context) error
	used                    atomic.Bool
	attempt                 ports.ModelAttempt
	started                 time.Time
	expected                []byte
	bodySHA                 string
	guardCalls              int
	proof                   *goalDAGNativeInitialWireProofV1
	dualSession             *goalDAGScopedNativeInitialAskSessionV1
}
type goalDAGNativeInitialWireProofV1 struct {
	intent             modelSendIntent
	observation        modelHTTPObservation
	intentPin, httpPin os.FileInfo
}

// Full mode is part of the original owner pin; permission bits alone omit
// special flags. Validate both descriptor and literal path before any mkdir.
func goalDAGNativeInitialWireDirV1(info os.FileInfo) bool {
	return info != nil && info.Mode() == (os.ModeDir|0700) && detachedObservationDirectoryInfo(info)
}
func goalDAGNativeInitialWireFileV1(info os.FileInfo) bool {
	return info != nil && info.Mode() == 0600 && detachedObservationFileInfo(info)
}
func goalDAGNativeInitialWireRootCurrentV1(root *os.Root, path string, pin os.FileInfo) bool {
	if root == nil || !goalDAGNativeInitialWireDirV1(pin) {
		return false
	}
	fd, fe := root.Stat(".")
	literal, le := os.Lstat(path)
	resolved, re := filepath.EvalSymlinks(path)
	return fe == nil && le == nil && re == nil && resolved == path && goalDAGNativeInitialWireDirV1(fd) && goalDAGNativeInitialWireDirV1(literal) && os.SameFile(pin, fd) && os.SameFile(pin, literal)
}
func goalDAGNativeInitialWireAbsentV1(state string, pin os.FileInfo) bool {
	root, info, e := openAssistantProbeRoot(state)
	if e != nil {
		return false
	}
	defer root.Close()
	_, e = root.Lstat(modelSendsDir)
	return goalDAGNativeInitialWireDirV1(pin) && goalDAGNativeInitialWireDirV1(info) && os.SameFile(info, pin) && errors.Is(e, os.ErrNotExist) && goalDAGNativeInitialWireRootCurrentV1(root, state, pin)
}
func newGoalDAGNativeInitialWireV1(ctx context.Context, r *goalDAGNativeInitialWireReviewV1, cfg config.Config, state string, pin os.FileInfo, guard func(context.Context) error) (*goalDAGNativeInitialWireV1, error) {
	return newGoalDAGNativeInitialLoopbackWireV1(ctx, r, nil, cfg, state, pin, guard)
}

// Only the explicitly distinct credentialed *synthetic loopback* fixture can
// select a bearer in this slice. A remote review is not a wire or authority.
func newGoalDAGNativeInitialLoopbackWireV1(ctx context.Context, r *goalDAGNativeInitialWireReviewV1, fixture *goalDAGNativeInitialCredentialedLoopbackV1, cfg config.Config, state string, pin os.FileInfo, guard func(context.Context) error) (*goalDAGNativeInitialWireV1, error) {
	if ctx == nil || ctx.Err() != nil || !r.valid(cfg) || fixture != nil && !fixture.valid(cfg, r) || guard == nil || guard(ctx) != nil || !goalDAGNativeInitialWireAbsentV1(state, pin) {
		return nil, ErrTaskConflict
	}
	root, info, e := openAssistantProbeRoot(state)
	if e != nil {
		return nil, e
	}
	w := &goalDAGNativeInitialWireV1{review: r, credentialFixture: fixture, cfg: cfg, statePath: state, statePin: info, state: root, guard: guard}
	w.self = w
	fail := func(err error) (*goalDAGNativeInitialWireV1, error) { return nil, errors.Join(err, w.close()) }
	if !goalDAGNativeInitialWireDirV1(info) || !goalDAGNativeInitialWireDirV1(pin) || !os.SameFile(info, pin) || !goalDAGNativeInitialWireRootCurrentV1(root, state, pin) {
		return fail(ErrTaskConflict)
	}
	if _, e = root.Lstat(modelSendsDir); !errors.Is(e, os.ErrNotExist) {
		return fail(ErrTaskConflict)
	}
	if !goalDAGNativeInitialWireRootCurrentV1(root, state, pin) {
		return fail(ErrTaskConflict)
	}
	if e = root.Mkdir(modelSendsDir, 0700); e != nil {
		return fail(e)
	} // exclusive: never adopt
	df, e := root.Open(".")
	if e != nil {
		return fail(e)
	}
	if e = errors.Join(df.Sync(), df.Close()); e != nil {
		return fail(e)
	}
	w.dir, w.dirPin, e = OpenRuntimeHostPrivateDirectory(root, modelSendsDir)
	if e != nil || !w.current() {
		return fail(ErrTaskConflict)
	}
	w.tls, e = r.transport()
	if e != nil {
		return fail(e)
	}
	return w, nil
}
func (w *goalDAGNativeInitialWireV1) close() error {
	if w == nil {
		return nil
	}
	if w.tls != nil {
		w.tls.CloseIdleConnections()
	}
	var e error
	if w.dir != nil {
		e = w.dir.Close()
	}
	if w.state != nil {
		e = errors.Join(e, w.state.Close())
	}
	return e
}
func (w *goalDAGNativeInitialWireV1) current() bool {
	if w == nil || w.self != w || !w.review.valid(w.cfg) || (w.credentialedReview == nil) != (w.credentialedAfterIntent == nil) || w.credentialedReview != nil && !w.credentialedReviewedV1() || w.credentialFixture != nil && (!w.credentialFixture.valid(w.cfg, w.review) || w.dualSession != nil) || !goalDAGNativeInitialWireRootCurrentV1(w.state, w.statePath, w.statePin) || !goalDAGNativeInitialWireRootCurrentV1(w.dir, filepath.Join(w.statePath, modelSendsDir), w.dirPin) {
		return false
	}
	direct, e := w.state.Lstat(modelSendsDir)
	return e == nil && goalDAGNativeInitialWireDirV1(direct) && os.SameFile(direct, w.dirPin)
}
func (w *goalDAGNativeInitialWireV1) arm(r ports.ModelRequest, a ports.ModelAttempt, started time.Time, system, task string, tools []ports.ToolSpec) error {
	if w != nil && w.credentialedReview != nil && !w.credentialedReview.matchesInitialRequest(w.cfg, r, a, system, task, tools) {
		return ErrTaskConflict
	}
	if !w.current() || w.expected != nil || w.used.Load() || started.IsZero() {
		return ErrTaskConflict
	}
	raw, e := goalDAGNativeInitialWireExpectedV1(w.cfg, r, a, system, task, tools)
	if e != nil {
		return e
	}
	w.expected = raw
	w.attempt = a
	w.started = started
	return nil
}
func (w *goalDAGNativeInitialWireV1) names(n int) bool {
	if !w.current() {
		return false
	}
	f, e := w.dir.Open(".")
	if e != nil {
		return false
	}
	defer f.Close()
	names, e := f.ReadDir(n + 1)
	return (e == nil || errors.Is(e, io.EOF)) && len(names) == n
}
func (w *goalDAGNativeInitialWireV1) intent() (modelSendIntent, os.FileInfo, error) {
	var v modelSendIntent
	name := taskCoordinatorRecordNameV1(w.attempt.ID, "intent")
	pin, e := w.dir.Lstat(name)
	if e != nil || !goalDAGNativeInitialWireFileV1(pin) || readNativeDiscoveryWire(w.dir, name, &v) != nil || v.Attempt != w.attempt.ID || v.Run != w.attempt.RunID || v.Protocol != config.ProtocolOpenAIChatCompletions || v.BodySHA256 != w.bodySHA || v.Remaining != w.attempt.RemainingOutput || v.PersonalContextDigest != "" || v.At.Before(w.started) || v.At.After(time.Now().UTC()) {
		return v, nil, ErrTaskConflict
	}
	after, e := w.dir.Lstat(name)
	if e != nil || !goalDAGNativeInitialWireFileV1(after) || !sameGoalDAGNativeInitialWireFileV1(pin, after) {
		return v, nil, ErrTaskConflict
	}
	return v, pin, nil
}
func (w *goalDAGNativeInitialWireV1) readProof() (goalDAGNativeInitialWireProofV1, error) {
	var p goalDAGNativeInitialWireProofV1
	if !w.names(2) {
		return p, ErrTaskConflict
	}
	intent, ip, e := w.intent()
	if e != nil {
		return p, e
	}
	name := taskCoordinatorRecordNameV1(w.attempt.ID, "http")
	hp, e := w.dir.Lstat(name)
	if e != nil || !goalDAGNativeInitialWireFileV1(hp) || readNativeDiscoveryWire(w.dir, name, &p.observation) != nil || p.observation.Attempt != w.attempt.ID || p.observation.Status != http.StatusOK || p.observation.At.Before(intent.At) || p.observation.At.After(time.Now().UTC()) {
		return p, ErrTaskConflict
	}
	after, e := w.dir.Lstat(name)
	if e != nil || !goalDAGNativeInitialWireFileV1(after) || !sameGoalDAGNativeInitialWireFileV1(hp, after) || !w.names(2) {
		return p, ErrTaskConflict
	}
	p.intent, p.intentPin, p.httpPin = intent, ip, hp
	return p, nil
}
func (w *goalDAGNativeInitialWireV1) confirmed() bool {
	if w == nil || w.proof == nil || w.guardCalls != 2 {
		return false
	}
	p, e := w.readProof()
	return e == nil && reflect.DeepEqual(p.intent, w.proof.intent) && reflect.DeepEqual(p.observation, w.proof.observation) && sameGoalDAGNativeInitialWireFileV1(p.intentPin, w.proof.intentPin) && sameGoalDAGNativeInitialWireFileV1(p.httpPin, w.proof.httpPin)
}
func sameGoalDAGNativeInitialWireFileV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func (w *goalDAGNativeInitialWireV1) failDualWireV1() {
	if w != nil && w.dualSession != nil {
		w.dualSession.failInitialWireV1()
	}
}
func (w *goalDAGNativeInitialWireV1) RoundTrip(req *http.Request) (resOut *http.Response, retErr error) {
	defer func() {
		if retErr != nil {
			w.failDualWireV1()
		}
	}()
	reject := func() (*http.Response, error) {
		if req != nil && req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, ErrTaskConflict
	}
	if w == nil || !w.current() || !w.used.CompareAndSwap(false, true) || w.expected == nil || req == nil || req.Method != http.MethodPost || req.URL == nil || req.URL.String() != w.review.endpoint || req.Host != "" && req.Host != req.URL.Host || req.Body == nil || req.GetBody == nil || req.ContentLength <= 0 || req.ContentLength > goalDAGNativeInitialWireMaxV1 || !w.initialHeadersV1(req.Header) || req.Header.Get("Cookie") != "" || req.Header.Get("Proxy-Authorization") != "" || req.Header.Get("Content-Type") != "application/json" || req.Header.Get("Accept") != "text/event-stream" {
		return reject()
	}
	if len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 {
		return reject()
	}
	a, ok := ports.CurrentModelAttempt(req.Context())
	if !ok || a != w.attempt || w.guard(req.Context()) != nil {
		return reject()
	}
	clone, e := req.GetBody()
	if e != nil {
		return reject()
	}
	alternate, e := io.ReadAll(io.LimitReader(clone, goalDAGNativeInitialWireMaxV1+1))
	e = errors.Join(e, clone.Close())
	if e != nil {
		return reject()
	}
	raw, e := io.ReadAll(io.LimitReader(req.Body, goalDAGNativeInitialWireMaxV1+1))
	e = errors.Join(e, req.Body.Close())
	norm, ne := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil || ne != nil || int64(len(raw)) != req.ContentLength || !bytes.Equal(raw, alternate) || !bytes.Equal(norm, w.expected) {
		return reject()
	}
	verified := req.Clone(req.Context())
	verified.Body = io.NopCloser(bytes.NewReader(raw))
	verified.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	w.bodySHA = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	native := modelSendTransport{protocol: config.ProtocolOpenAIChatCompletions, pinnedRoot: w.dir, next: w.tls, guard: func(ctx context.Context) error {
		if !w.current() || w.guard(ctx) != nil || w.guardCalls >= 2 {
			return ErrTaskConflict
		}
		w.guardCalls++
		if w.guardCalls == 1 && !w.names(0) {
			return ErrTaskConflict
		}
		if w.guardCalls == 2 {
			if !w.names(1) {
				return ErrTaskConflict
			}
			if _, _, e := w.intent(); e != nil {
				return e
			}
			// Credentialed local mode re-proves current original admission
			// after the durable intent is observed and before this delegate.
			// A later revoke cannot undo an already admitted physical send.
			if w.credentialedReview != nil && (w.credentialedAfterIntent == nil || w.credentialedAfterIntent(ctx) != nil) {
				return ErrTaskConflict
			}
			if w.dualSession != nil {
				if w.credentialFixture != nil {
					return ErrTaskConflict
				}
				return w.dualSession.admitInitialWireV1(ctx, w)
			}
		}
		return nil
	}}
	res, e := native.RoundTrip(verified)
	if e != nil {
		return res, e
	}
	if res == nil || res.StatusCode != http.StatusOK {
		w.failDualWireV1()
		return res, nil
	}
	p, e := w.readProof()
	if e != nil {
		if res.Body != nil {
			_ = res.Body.Close()
		}
		return nil, ErrTaskConflict
	}
	w.proof = &p
	return res, nil
}
