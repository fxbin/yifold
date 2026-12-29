//go:build darwin || linux

package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"sync"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Private synthetic composition bridge. Only explicitly supplied original
// gate and TLS loopback trust are supported; it cannot mint a parent owner,
// resolve credentials, discover providers, or become a production Run route.
type sharedModelOutputCoreBridgeV1 struct {
	self                   *sharedModelOutputCoreBridgeV1
	mu                     sync.Mutex
	owner                  *sharedModelOutputGateV1
	member                 contract.SharedModelOutputParticipantV1
	state                  string
	cfg                    config.Config
	network                *http.Transport
	pending                *sharedModelOutputPermitV1
	dispatched, done, held bool
}

var _ agent.SharedModelOutputHostV1 = (*sharedModelOutputCoreBridgeV1)(nil)
var _ ports.Provider = (*sharedModelOutputCoreBridgeV1)(nil)

func newSharedModelOutputCoreBridgeV1(ctx context.Context, owner *sharedModelOutputGateV1, id, state string, cfg config.Config, roots *x509.CertPool) (*sharedModelOutputCoreBridgeV1, error) {
	if ctx == nil || ctx.Err() != nil || owner == nil || owner.self != owner || roots == nil || cfg.Provider.Protocol != config.ProtocolOpenAIChatCompletions || cfg.Provider.APIKeyEnv != "" || cfg.Agent != nil || len(cfg.AssistantAccess) != 0 {
		return nil, errSharedModelOutputGateHoldV1
	}
	member, ok := owner.memberV1(id)
	if !ok || cfg.Fingerprint() != member.ConfigFingerprint {
		return nil, errSharedModelOutputGateHoldV1
	}
	// Config is a value with pointers/slices. Isolate an exact copy or refuse;
	// do not allow a caller to mutate generation/endpoint while the gate lives.
	raw, e := json.Marshal(cfg)
	var frozen config.Config
	if e != nil || json.Unmarshal(raw, &frozen) != nil || !reflect.DeepEqual(cfg, frozen) || frozen.Fingerprint() != member.ConfigFingerprint {
		return nil, errSharedModelOutputGateHoldV1
	}
	u, e := url.Parse(frozen.Provider.BaseURL)
	if e != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || u.Port() == "" {
		return nil, errSharedModelOutputGateHoldV1
	}
	addr, e := netip.ParseAddr(u.Hostname())
	if e != nil || !addr.IsLoopback() || addr.Zone() != "" {
		return nil, errSharedModelOutputGateHoldV1
	}
	address := net.JoinHostPort(addr.String(), u.Port())
	if address != u.Host {
		return nil, errSharedModelOutputGateHoldV1
	}
	pin, e := projectVerificationPairPrivateDir(state)
	if e != nil {
		return nil, errSharedModelOutputGateHoldV1
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if _, e = owner.readCurrentLockedV1(ctx); e != nil || !owner.memberRootMatchesLockedV1(ctx, member, state, pin) {
		return nil, errSharedModelOutputGateHoldV1
	}
	network := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots.Clone(), MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, DialContext: func(ctx context.Context, network, requested string) (net.Conn, error) {
		if network != "tcp" || requested != address {
			return nil, errSharedModelOutputGateHoldV1
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	b := &sharedModelOutputCoreBridgeV1{owner: owner, member: member, state: state, cfg: frozen, network: network}
	b.self = b
	return b, nil
}
func (b *sharedModelOutputCoreBridgeV1) PrepareOriginalModelAttemptV1(ctx context.Context, a ports.ModelAttempt, event domain.Event) (int, error) {
	if b == nil || b.self != b || ctx == nil || ctx.Err() != nil {
		return 0, errSharedModelOutputGateHoldV1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current, ok := ports.CurrentModelAttempt(ctx)
	if b.held || b.pending != nil || !ok || current != a || a.RunID != b.member.RunID || a.ID == "" || a.RemainingOutput <= 0 || b.cfg.Fingerprint() != b.member.ConfigFingerprint {
		return 0, errSharedModelOutputGateHoldV1
	}
	native, e := b.owner.nativeHeadV1(ctx, b.member, a, domain.EventModelRequestStarted)
	if e != nil || !reflect.DeepEqual(native, event) {
		b.held = true
		return 0, errSharedModelOutputGateHoldV1
	}
	p, e := b.owner.reserveV1(ctx, b.member.ID, b.state, b.cfg)
	if e != nil {
		b.held = true
		return 0, e
	}
	b.pending = p
	if p.reservation.Started.Sequence != event.Seq || p.reservation.Started.Hash != "sha256:"+event.EventHash || event.TurnID == nil || p.reservation.Started.TurnID != *event.TurnID || p.local != a || p.clamped.RunID != a.RunID || p.clamped.ID != a.ID || p.clamped.RemainingOutput <= 0 || p.clamped.RemainingOutput > a.RemainingOutput {
		b.held = true
		return 0, errSharedModelOutputGateHoldV1
	}
	b.dispatched, b.done = false, false
	return p.clamped.RemainingOutput, nil
}
func (b *sharedModelOutputCoreBridgeV1) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if b == nil || b.self != b || ctx == nil || ctx.Err() != nil || emit == nil {
		return errSharedModelOutputGateHoldV1
	}
	b.mu.Lock()
	p := b.pending
	a, ok := ports.CurrentModelAttempt(ctx)
	if b.held || p == nil || b.dispatched || b.done || !ok || a != p.clamped || r.Model != b.cfg.Provider.Model || b.cfg.Fingerprint() != b.member.ConfigFingerprint {
		b.mu.Unlock()
		return errSharedModelOutputGateHoldV1
	}
	b.dispatched = true
	b.mu.Unlock()
	tr, e := p.transportV1(modelSendTransport{stateDir: b.state, protocol: p.protocol, next: b.network})
	if e == nil {
		var client ports.Provider
		// Empty Service forbids injection or default real-credential resolution.
		// Native explicit no-credential + single-attempt factory; B191 owns wire.
		client, e = (Service{}).providerWithReviewedRequestPolicy(b.cfg, "", refuseBuilderRedirect, true, true, nil, tr, "")
		if e == nil && client != nil {
			e = client.Stream(ctx, r, emit)
		} else if e == nil {
			e = errSharedModelOutputGateHoldV1
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if e != nil || ctx.Err() != nil || b.pending != p || b.held {
		b.held = true
		return errSharedModelOutputGateHoldV1
	}
	b.done = true
	return nil
}
func (b *sharedModelOutputCoreBridgeV1) ObserveCommittedModelResponseV1(ctx context.Context, a ports.ModelAttempt, event domain.Event) error {
	if b == nil || b.self != b || ctx == nil || ctx.Err() != nil {
		return errSharedModelOutputGateHoldV1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pending
	current, ok := ports.CurrentModelAttempt(ctx)
	if b.held || p == nil || !b.dispatched || !b.done || !ok || current != a || a != p.clamped {
		return errSharedModelOutputGateHoldV1
	}
	native, e := b.owner.nativeHeadV1(ctx, b.member, a, domain.EventModelResponseFinished)
	if e != nil || !reflect.DeepEqual(native, event) || event.TurnID == nil || *event.TurnID != p.reservation.Started.TurnID {
		b.held = true
		return errSharedModelOutputGateHoldV1
	}
	r, e := p.settleV1(ctx)
	if e != nil {
		b.held = true
		return e
	}
	if !r.Confirmed || r.Attempted.Kind != contract.SharedModelOutputSettlementV1 || r.Attempted.AttemptID != a.ID || r.Attempted.Response == nil || r.Attempted.Response.Sequence != event.Seq || r.Attempted.Response.Hash != "sha256:"+event.EventHash || r.Attempted.ActualOutput == 0 || r.Attempted.ActualOutput > uint64(a.RemainingOutput) {
		b.held = true
		return errSharedModelOutputGateHoldV1
	}
	b.pending = nil
	b.done, b.dispatched = false, false
	return nil
}
