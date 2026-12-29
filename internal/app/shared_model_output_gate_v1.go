//go:build darwin || linux

// Private shared output accounting seam; deliberately not connected to any
// Service, Core, provider factory, Resume or effect authorization route.
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/fxbin/yifold/internal/canonicaljson"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

var errSharedModelOutputGateHoldV1 = errors.New("shared model output original attempt held; no automatic retry or effect")

const sharedModelOutputWireMaxV1 = 2 << 20

// Trusted parent issuance/current-head bridge. A future B190 native parent
// must authenticate original owner, stable issuance pin, and review before each
// operation and durably CAS+read back exact head before returning from advance.
// The accounting gate cannot mint this authority or recover it from a file.
type sharedModelOutputParentIdentityV1 struct {
	ParentTaskID, OwnerScopeDigest, ReviewDigest, LedgerPath string
	Pin                                                      workflowsqlite.SharedModelOutputLedgerPinV1
}
type sharedModelOutputParentGateV1 interface {
	verifySharedOutputHeadV1(context.Context, sharedModelOutputParentIdentityV1, contract.SharedModelOutputBudgetHeadV1) error
	verifySharedOutputMemberV1(context.Context, sharedModelOutputParentIdentityV1, contract.SharedModelOutputParticipantV1, string, os.FileInfo) error
	advanceSharedOutputHeadV1(context.Context, sharedModelOutputParentIdentityV1, contract.SharedModelOutputBudgetHeadV1, workflowsqlite.SharedModelOutputLedgerReceiptV1) error
}

// Optional native parent mutation owner. Entry must not already carry a
// parent lease; mutation is invoked only while the existing gate.mu is held.
// Physical send and ordinary verify never run inside this mutation callback.
type sharedModelOutputParentMutationGateV1 interface {
	permitsSharedOutputMutationEntryV1(context.Context) bool
	withSharedOutputMutationV1(context.Context, func(context.Context) error) error
}

func (o *sharedModelOutputGateV1) permitsMutationEntryV1(ctx context.Context) bool {
	if o == nil || o.self != o || ctx == nil {
		return false
	}
	if p, ok := o.parent.(sharedModelOutputParentMutationGateV1); ok {
		return p.permitsSharedOutputMutationEntryV1(ctx)
	}
	return true
}

// Single synchronous callback, gate.mu already held by caller. A parent
// success followed by wrapper/readback/release error exposes no permit.
func runSharedOutputMutationLockedV1[T any](ctx context.Context, o *sharedModelOutputGateV1, fn func(context.Context) (T, error)) (T, error) {
	p, ok := o.parent.(sharedModelOutputParentMutationGateV1)
	if !ok {
		return fn(ctx)
	}
	var zero, out T
	var inner error
	called, duplicate := false, false
	e := p.withSharedOutputMutationV1(ctx, func(scoped context.Context) error {
		if called {
			duplicate = true
			return errSharedModelOutputGateHoldV1
		}
		called = true
		out, inner = fn(scoped)
		return inner
	})
	if duplicate || (!called && e == nil) || (called && inner != nil && e == nil) {
		o.held = true
		return zero, errSharedModelOutputGateHoldV1
	}
	if e != nil {
		if called && inner == nil {
			o.held = true
			return zero, errSharedModelOutputGateHoldV1
		}
		return out, e
	}
	return out, nil
}

type sharedModelOutputGateV1 struct {
	self     *sharedModelOutputGateV1
	mu       sync.Mutex
	identity sharedModelOutputParentIdentityV1
	review   contract.SharedModelOutputBudgetReviewV1
	head     contract.SharedModelOutputBudgetHeadV1
	reader   workflowsqlite.SharedModelOutputLedgerSourceReaderV1
	parent   sharedModelOutputParentGateV1
	held     bool
	permits  map[domain.AttemptID]*sharedModelOutputPermitV1
}
type sharedModelOutputPermitV1 struct {
	self                                                *sharedModelOutputPermitV1
	owner                                               *sharedModelOutputGateV1
	member                                              contract.SharedModelOutputParticipantV1
	reservation                                         contract.SharedModelOutputBudgetEventV1
	local, clamped                                      ports.ModelAttempt
	cfgFingerprint, protocol, model, endpoint, stateDir string
	generation                                          int
	statePin                                            os.FileInfo
	used                                                atomic.Bool
	mu                                                  sync.Mutex
	bodySHA                                             string
	sendDirPin                                          os.FileInfo
	physical                                            *sharedModelOutputWireProofV1
}
type sharedModelOutputWireProofV1 struct {
	intent                   modelSendIntent
	observation              modelHTTPObservation
	root, intentPin, httpPin os.FileInfo
}

func newSharedModelOutputGateV1(ctx context.Context, path, parentTask string, pin workflowsqlite.SharedModelOutputLedgerPinV1, r contract.SharedModelOutputBudgetReviewV1, head contract.SharedModelOutputBudgetHeadV1, reader workflowsqlite.SharedModelOutputLedgerSourceReaderV1, parent sharedModelOutputParentGateV1) (*sharedModelOutputGateV1, error) {
	digest, e := r.Digest()
	if ctx == nil || ctx.Err() != nil || e != nil || parent == nil || reader == nil || pin.ParentTaskID != parentTask || pin.ReviewDigest != digest {
		return nil, errSharedModelOutputGateHoldV1
	}
	r.Participants = append([]contract.SharedModelOutputParticipantV1(nil), r.Participants...)
	o := &sharedModelOutputGateV1{identity: sharedModelOutputParentIdentityV1{ParentTaskID: parentTask, OwnerScopeDigest: r.OwnerScopeDigest, ReviewDigest: digest, LedgerPath: path, Pin: pin}, review: r, head: head, reader: reader, parent: parent, permits: map[domain.AttemptID]*sharedModelOutputPermitV1{}}
	o.self = o
	if _, e = o.readCurrentLockedV1(ctx); e != nil {
		return nil, e
	}
	return o, nil
}
func (o *sharedModelOutputGateV1) readCurrentLockedV1(ctx context.Context) (workflowsqlite.SharedModelOutputLedgerReadV1, error) {
	var zero workflowsqlite.SharedModelOutputLedgerReadV1
	if o == nil || o.self != o || o.held || ctx == nil || ctx.Err() != nil || o.parent == nil || o.reader == nil {
		return zero, errSharedModelOutputGateHoldV1
	}
	if e := o.parent.verifySharedOutputHeadV1(ctx, o.identity, o.head); e != nil {
		o.held = true
		return zero, errSharedModelOutputGateHoldV1
	}
	read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(ctx, o.identity.LedgerPath, o.identity.Pin, o.identity.ParentTaskID, o.review, o.head, o.reader)
	if e != nil || read.Snapshot.Head != o.head || o.parent.verifySharedOutputHeadV1(ctx, o.identity, o.head) != nil {
		o.held = true
		return zero, errSharedModelOutputGateHoldV1
	}
	return read, nil
}
func (o *sharedModelOutputGateV1) publishLockedV1(ctx context.Context, r workflowsqlite.SharedModelOutputLedgerReceiptV1) error {
	old := o.head
	if !r.Confirmed || r.Attempted.ReviewDigest != o.identity.ReviewDigest || r.Attempted.PrevHash != old.Hash || r.Attempted.Sequence != old.Sequence+1 || r.Head.Sequence != r.Attempted.Sequence || r.Head.Hash != r.Attempted.EventHash || o.parent.advanceSharedOutputHeadV1(ctx, o.identity, old, r) != nil || o.parent.verifySharedOutputHeadV1(ctx, o.identity, r.Head) != nil {
		o.held = true
		return errSharedModelOutputGateHoldV1
	}
	o.head = r.Head
	return nil
}
func (o *sharedModelOutputGateV1) memberV1(id string) (contract.SharedModelOutputParticipantV1, bool) {
	if o == nil || o.self != o {
		return contract.SharedModelOutputParticipantV1{}, false
	}
	for _, p := range o.review.Participants {
		if p.ID == id {
			return p, true
		}
	}
	return contract.SharedModelOutputParticipantV1{}, false
}

// Only current exact same native head, never supplied usage/count nor a
// historical Attempt ID. B185 additionally replays every member in transaction.
func (o *sharedModelOutputGateV1) nativeHeadV1(ctx context.Context, member contract.SharedModelOutputParticipantV1, attempt ports.ModelAttempt, kind domain.EventType) (domain.Event, error) {
	var zero domain.Event
	sources, e := o.reader(ctx)
	if e != nil || len(sources) != len(o.review.Participants) {
		return zero, errSharedModelOutputGateHoldV1
	}
	found := false
	for _, s := range sources {
		if s.ParticipantID != member.ID {
			continue
		}
		if found || s.PhysicalScopeDigest != member.PhysicalScopeDigest || s.State != workflowsqlite.SharedModelOutputLedgerSourcePresentV1 || len(s.Events) == 0 || len(s.Events) > 65536 {
			return zero, errSharedModelOutputGateHoldV1
		}
		found = true
		total := 0
		for _, ev := range s.Events {
			if len(ev.Payload) > 1<<20 || len(ev.Payload) > (64<<20)-total {
				return domain.Event{}, errSharedModelOutputGateHoldV1
			}
			total += len(ev.Payload)
		}
		run, e := domain.Replay(s.Events)
		last := s.Events[len(s.Events)-1]
		if e != nil || run.ID != member.RunID || run.ConfigFingerprint != member.ConfigFingerprint || run.WorkspaceHash != member.WorkspaceHash || s.Events[0].EventID != member.CreationEventID || run.State != domain.RunRunning || run.CurrentTurn == nil || last.Type != kind || last.RunID != attempt.RunID || last.AttemptID == nil || *last.AttemptID != attempt.ID || last.TurnID == nil || *last.TurnID != *run.CurrentTurn {
			return zero, errSharedModelOutputGateHoldV1
		}
		zero = last
	}
	if !found {
		return domain.Event{}, errSharedModelOutputGateHoldV1
	}
	return zero, nil
}
func sharedModelOutputEndpointV1(cfg config.Config, protocol string) (string, error) {
	u, e := url.Parse(strings.TrimRight(cfg.Provider.BaseURL, "/"))
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawFragment != "" {
		return "", errSharedModelOutputGateHoldV1
	}
	switch protocol {
	case config.ProtocolOpenAIChatCompletions:
		u.Path = strings.TrimRight(u.Path, "/") + "/chat/completions"
	case config.ProtocolAnthropicMessages:
		u.Path = strings.TrimRight(u.Path, "/") + "/v1/messages"
	case config.ProtocolOpenAIResponses:
		u.Path = strings.TrimRight(u.Path, "/") + "/v1/responses"
	case config.ProtocolGeminiGenerate:
		u.Path = strings.TrimRight(u.Path, "/") + "/v1beta/models/" + url.PathEscape(cfg.Provider.Model) + ":streamGenerateContent"
		u.RawQuery = "alt=sse"
	default:
		return "", errSharedModelOutputGateHoldV1
	}
	return u.String(), nil
}

func sharedOutputNativeModelMatchesV1(start domain.Event, protocol, model string) bool {
	var payload struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	norm, e := canonicaljson.NormalizeObjectMembers(start.Payload)
	return e == nil && json.Unmarshal(norm, &payload) == nil && providerKindForProtocol(protocol) != "" && payload.Provider == providerKindForProtocol(protocol) && payload.Model == model
}
func (o *sharedModelOutputGateV1) memberRootMatchesLockedV1(ctx context.Context, m contract.SharedModelOutputParticipantV1, stateDir string, pin os.FileInfo) bool {
	current, e := projectVerificationPairPrivateDir(stateDir)
	return e == nil && pin != nil && os.SameFile(current, pin) && current.Mode() == pin.Mode() && o.parent.verifySharedOutputMemberV1(ctx, o.identity, m, stateDir, pin) == nil
}

// Call only after original native Started has been committed. Known denied
// candidates remain parked at that exact head; nonconfirmed ledger/parent
// CAS burns this live gate, never refreshes a latest head or retries.
func (o *sharedModelOutputGateV1) reserveV1(ctx context.Context, participant, stateDir string, cfg config.Config) (*sharedModelOutputPermitV1, error) {
	if ctx == nil || ctx.Err() != nil || !o.permitsMutationEntryV1(ctx) {
		return nil, errSharedModelOutputGateHoldV1
	}
	m, ok := o.memberV1(participant)
	a, has := ports.CurrentModelAttempt(ctx)
	if !ok || !has || a.RunID != m.RunID || a.ID == "" || a.RemainingOutput <= 0 || cfg.Budget.MaxOutputTokens <= 0 || a.RemainingOutput > cfg.Budget.MaxOutputTokens || cfg.Fingerprint() != m.ConfigFingerprint || cfg.Provider.Generation == nil || cfg.Provider.Generation.MaxOutputTokens == nil || cfg.Provider.Capability == nil || cfg.Provider.Capability.MaxOutputTokens <= 0 {
		return nil, errSharedModelOutputGateHoldV1
	}
	configured := *cfg.Provider.Generation.MaxOutputTokens
	if configured <= 0 || configured > cfg.Provider.Capability.MaxOutputTokens || cfg.Provider.Model == "" {
		return nil, errSharedModelOutputGateHoldV1
	}
	card, e := resolveRunProviderCard(cfg)
	if e != nil || card.MaxOutputTokens <= 0 || configured > card.MaxOutputTokens {
		return nil, errSharedModelOutputGateHoldV1
	}
	protocol := cfg.Provider.Protocol
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	endpoint, e := sharedModelOutputEndpointV1(cfg, protocol)
	if e != nil {
		return nil, e
	}
	pin, e := projectVerificationPairPrivateDir(stateDir)
	if e != nil {
		return nil, errSharedModelOutputGateHoldV1
	}
	requested := min(uint64(ports.BoundModelOutput(ctx, configured)), m.MaxRequestOutput)
	if requested == 0 || requested < m.MinRequestOutput {
		return nil, errSharedModelOutputGateHoldV1
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return runSharedOutputMutationLockedV1(ctx, o, func(ctx context.Context) (*sharedModelOutputPermitV1, error) {
		pre, e := o.readCurrentLockedV1(ctx)
		if e != nil {
			return nil, e
		}
		if pre.Snapshot.Breached || o.permits[a.ID] != nil || !o.memberRootMatchesLockedV1(ctx, m, stateDir, pin) {
			return nil, errSharedModelOutputGateHoldV1
		}
		start, e := o.nativeHeadV1(ctx, m, a, domain.EventModelRequestStarted)
		if e != nil || !sharedOutputNativeModelMatchesV1(start, protocol, cfg.Provider.Model) {
			return nil, errSharedModelOutputGateHoldV1
		}
		r, e := workflowsqlite.ReserveSharedModelOutputLedgerV1(ctx, o.identity.LedgerPath, o.identity.Pin, o.identity.ParentTaskID, o.review, o.head, o.reader, m.ID, requested)
		if e != nil {
			if r.Attempted.EventHash != "" || errors.Is(e, workflowsqlite.ErrSharedModelOutputLedgerUnconfirmedV1) {
				o.held = true
			}
			if errors.Is(e, contract.ErrSharedModelOutputExhaustedV1) {
				return nil, errors.Join(errSharedModelOutputGateHoldV1, contract.ErrSharedModelOutputExhaustedV1)
			}
			return nil, errSharedModelOutputGateHoldV1
		}
		ev := r.Attempted
		if ev.Kind != contract.SharedModelOutputReservationV1 || ev.ParticipantID != m.ID || ev.RunID != a.RunID || ev.AttemptID != a.ID || ev.RequestedOutput != requested || ev.ReservedOutput == 0 || ev.ReservedOutput > requested || ev.Started.Sequence != start.Seq || ev.Started.Hash != "sha256:"+start.EventHash || start.TurnID == nil || ev.Started.TurnID != *start.TurnID {
			o.held = true
			return nil, errSharedModelOutputGateHoldV1
		}
		if e = o.publishLockedV1(ctx, r); e != nil {
			return nil, e
		}
		if !o.memberRootMatchesLockedV1(ctx, m, stateDir, pin) {
			o.held = true
			return nil, errSharedModelOutputGateHoldV1
		}
		clamped := a
		clamped.RemainingOutput = int(ev.ReservedOutput)
		p := &sharedModelOutputPermitV1{owner: o, member: m, reservation: ev, local: a, clamped: clamped, cfgFingerprint: cfg.Fingerprint(), generation: configured, protocol: protocol, model: cfg.Provider.Model, endpoint: endpoint, stateDir: stateDir, statePin: pin}
		p.self = p
		o.permits[a.ID] = p
		return p, nil
	})
}
func (p *sharedModelOutputPermitV1) clampedContextV1(ctx context.Context) (context.Context, error) {
	if p == nil || p.self != p || ctx == nil {
		return nil, errSharedModelOutputGateHoldV1
	}
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a != p.local || p.clamped.RunID != a.RunID || p.clamped.ID != a.ID || p.clamped.RemainingOutput <= 0 || p.clamped.RemainingOutput > a.RemainingOutput {
		return nil, errSharedModelOutputGateHoldV1
	}
	return ports.WithModelAttempt(ctx, p.clamped), nil
}

func (p *sharedModelOutputPermitV1) checkPhysicalV1(ctx context.Context) error {
	if p == nil || p.self != p || p.owner == nil || !p.used.Load() || ctx == nil || ctx.Err() != nil || !p.owner.permitsMutationEntryV1(ctx) {
		return errSharedModelOutputGateHoldV1
	}
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a != p.clamped || ports.BoundModelOutput(ctx, p.generation) != p.clamped.RemainingOutput {
		return errSharedModelOutputGateHoldV1
	}
	state, e := projectVerificationPairPrivateDir(p.stateDir)
	if e != nil || !os.SameFile(p.statePin, state) || p.statePin.Mode() != state.Mode() {
		return errSharedModelOutputGateHoldV1
	}
	p.mu.Lock()
	sendPin := p.sendDirPin
	p.mu.Unlock()
	if sendPin != nil {
		live, info, e := p.openSendRootV1(false)
		if e != nil {
			return errSharedModelOutputGateHoldV1
		}
		ce := live.Close()
		if ce != nil || !os.SameFile(info, sendPin) || info.Mode() != sendPin.Mode() {
			return errSharedModelOutputGateHoldV1
		}
	}
	o := p.owner
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.permits[a.ID] != p || !o.memberRootMatchesLockedV1(ctx, p.member, p.stateDir, p.statePin) {
		return errSharedModelOutputGateHoldV1
	}
	read, e := o.readCurrentLockedV1(ctx)
	if e != nil {
		return e
	}
	if read.Snapshot.Breached {
		return errSharedModelOutputGateHoldV1
	}
	found := false
	for _, ev := range read.Events {
		if ev.AttemptID == a.ID {
			if found || !reflect.DeepEqual(ev, p.reservation) {
				return errSharedModelOutputGateHoldV1
			}
			found = true
		}
	}
	if !found {
		return errSharedModelOutputGateHoldV1
	}
	current, e := o.nativeHeadV1(ctx, p.member, a, domain.EventModelRequestStarted)
	if e != nil || current.Seq != p.reservation.Started.Sequence || "sha256:"+current.EventHash != p.reservation.Started.Hash {
		return errSharedModelOutputGateHoldV1
	}
	return nil
}

func sharedOutputNormalizedKeyV1(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(s, "_", ""), "-", ""))
}
func sharedOutputCapKeyV1(s string) bool {
	n := sharedOutputNormalizedKeyV1(s)
	return n == "maxtokens" || n == "maxoutputtokens" || n == "maxcompletiontokens"
}
func validateSharedModelOutputWireV1(protocol, model string, cap int, raw []byte) error {
	if cap <= 0 || len(raw) == 0 || len(raw) > sharedModelOutputWireMaxV1 {
		return errSharedModelOutputGateHoldV1
	}
	norm, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil {
		return errSharedModelOutputGateHoldV1
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(norm, &fields) != nil || fields == nil {
		return errSharedModelOutputGateHoldV1
	}
	expected := "max_tokens"
	switch protocol {
	case config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages:
	case config.ProtocolOpenAIResponses:
		expected = "max_output_tokens"
	case config.ProtocolGeminiGenerate:
		expected = "maxOutputTokens"
		for k := range fields {
			if sharedOutputCapKeyV1(k) || sharedOutputNormalizedKeyV1(k) == "generationconfig" && k != "generationConfig" {
				return errSharedModelOutputGateHoldV1
			}
		}
		var generation map[string]json.RawMessage
		if json.Unmarshal(fields["generationConfig"], &generation) != nil || generation == nil {
			return errSharedModelOutputGateHoldV1
		}
		fields = generation
	default:
		return errSharedModelOutputGateHoldV1
	}
	if protocol != config.ProtocolGeminiGenerate {
		var got string
		var stream bool
		if json.Unmarshal(fields["model"], &got) != nil || got != model || json.Unmarshal(fields["stream"], &stream) != nil || !stream {
			return errSharedModelOutputGateHoldV1
		}
		for k := range fields {
			if (strings.EqualFold(k, "model") && k != "model") || (strings.EqualFold(k, "stream") && k != "stream") || sharedOutputNormalizedKeyV1(k) == "generationconfig" {
				return errSharedModelOutputGateHoldV1
			}
		}
	}
	for k := range fields {
		if sharedOutputCapKeyV1(k) && k != expected {
			return errSharedModelOutputGateHoldV1
		}
	}
	var amount int
	if json.Unmarshal(fields[expected], &amount) != nil || amount != cap {
		return errSharedModelOutputGateHoldV1
	}
	return nil
}

type sharedModelOutputTransportV1 struct {
	permit *sharedModelOutputPermitV1
	native modelSendTransport
}

// The ordinary native intent/HTTP receipt transport remains the exclusive
// physical send owner. This wrapper adds exact reviewed cap and live receipt
// checks; it never grants endpoint/credential/tool authority.
func (p *sharedModelOutputPermitV1) transportV1(t modelSendTransport) (http.RoundTripper, error) {
	if p == nil || p.self != p || t.stateDir != p.stateDir || t.protocol != p.protocol || t.next == nil || t.personalContextDigest != "" || t.pinnedRoot != nil {
		return nil, errSharedModelOutputGateHoldV1
	}
	return sharedModelOutputTransportV1{permit: p, native: t}, nil
}
func (t sharedModelOutputTransportV1) RoundTrip(req *http.Request) (res *http.Response, err error) {
	p := t.permit
	reject := func() (*http.Response, error) {
		if req != nil && req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errSharedModelOutputGateHoldV1
	}
	if p == nil || p.self != p || !p.used.CompareAndSwap(false, true) || req == nil || req.Method != http.MethodPost || req.URL == nil || req.URL.String() != p.endpoint || (req.Host != "" && req.Host != req.URL.Host) || req.Body == nil || req.GetBody == nil || req.ContentLength <= 0 || req.ContentLength > sharedModelOutputWireMaxV1 {
		return reject()
	}
	body, e := req.GetBody()
	if e != nil {
		return reject()
	}
	cloneRaw, e := io.ReadAll(io.LimitReader(body, sharedModelOutputWireMaxV1+1))
	e = errors.Join(e, body.Close())
	if e != nil {
		return reject()
	}
	// GetBody alone is not the physical body. Reject divergence, then
	// forward one immutable verified byte slice for both native hash and IO.
	raw, e := io.ReadAll(io.LimitReader(req.Body, sharedModelOutputWireMaxV1+1))
	e = errors.Join(e, req.Body.Close())
	if e != nil || int64(len(raw)) != req.ContentLength || !bytes.Equal(raw, cloneRaw) || validateSharedModelOutputWireV1(p.protocol, p.model, p.clamped.RemainingOutput, raw) != nil {
		return reject()
	}
	verified := req.Clone(req.Context())
	verified.Body = io.NopCloser(bytes.NewReader(raw))
	verified.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	p.mu.Lock()
	p.bodySHA = sha
	p.mu.Unlock()
	if p.checkPhysicalV1(req.Context()) != nil {
		return reject()
	}
	// Open/create only under the original state directory descriptor; the
	// native transport borrows this exact root and rechecks before/after intent.
	sendRoot, sendPin, e := p.openSendRootV1(true)
	if e != nil {
		_ = verified.Body.Close()
		return reject()
	}
	defer sendRoot.Close()
	p.mu.Lock()
	p.sendDirPin = sendPin
	p.mu.Unlock()
	native := t.native
	native.pinnedRoot = sendRoot
	prior := native.guard
	native.guard = func(ctx context.Context) error {
		if prior != nil {
			if e := prior(ctx); e != nil {
				return e
			}
		}
		return p.checkPhysicalV1(ctx)
	}
	res, e = native.RoundTrip(verified)
	if e != nil {
		return res, e
	}
	if res == nil || res.StatusCode != http.StatusOK {
		return res, nil
	} // no positive wire proof; retain reservation
	proof, e := p.readWireProofV1(sha)
	if e != nil {
		if res.Body != nil {
			_ = res.Body.Close()
		}
		return nil, errSharedModelOutputGateHoldV1
	}
	p.mu.Lock()
	p.physical = &proof
	p.mu.Unlock()
	return res, nil
}
func (p *sharedModelOutputPermitV1) openSendRootV1(create bool) (*os.Root, os.FileInfo, error) {
	info, e := projectVerificationPairPrivateDir(p.stateDir)
	if e != nil || !os.SameFile(info, p.statePin) || info.Mode() != p.statePin.Mode() {
		return nil, nil, errSharedModelOutputGateHoldV1
	}
	root, e := os.OpenRoot(p.stateDir)
	if e != nil {
		return nil, nil, errSharedModelOutputGateHoldV1
	}
	defer root.Close()
	actual, e := root.Stat(".")
	if e != nil || !os.SameFile(actual, p.statePin) {
		return nil, nil, errSharedModelOutputGateHoldV1
	}
	if create {
		if e = root.Mkdir(modelSendsDir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, nil, errSharedModelOutputGateHoldV1
		}
	}
	sends, dir, e := OpenRuntimeHostPrivateDirectory(root, modelSendsDir)
	if e != nil {
		return nil, nil, errSharedModelOutputGateHoldV1
	}
	return sends, dir, nil
}
func (p *sharedModelOutputPermitV1) readWireProofV1(sha string) (sharedModelOutputWireProofV1, error) {
	var zero sharedModelOutputWireProofV1
	sends, dir, e := p.openSendRootV1(false)
	if e != nil {
		return zero, e
	}
	defer sends.Close()
	p.mu.Lock()
	expected := p.sendDirPin
	p.mu.Unlock()
	if expected == nil || !os.SameFile(expected, dir) || expected.Mode() != dir.Mode() {
		return zero, errSharedModelOutputGateHoldV1
	}
	stem := fmt.Sprintf("%x", sha256.Sum256([]byte(p.clamped.ID)))
	in, ie := sends.Lstat(stem + ".intent.json")
	hr, he := sends.Lstat(stem + ".http.json")
	if ie != nil || he != nil {
		return zero, errSharedModelOutputGateHoldV1
	}
	var sent modelSendIntent
	var observed modelHTTPObservation
	if readNativeDiscoveryWire(sends, stem+".intent.json", &sent) != nil || readNativeDiscoveryWire(sends, stem+".http.json", &observed) != nil || sent.Attempt != p.clamped.ID || sent.Run != p.clamped.RunID || sent.Protocol != p.protocol || sent.Remaining != p.clamped.RemainingOutput || sent.BodySHA256 != sha || sent.PersonalContextDigest != "" || observed.Attempt != p.clamped.ID || observed.Status != http.StatusOK || sent.At.IsZero() || observed.At.Before(sent.At) {
		return zero, errSharedModelOutputGateHoldV1
	}
	ia, ie := sends.Lstat(stem + ".intent.json")
	ha, he := sends.Lstat(stem + ".http.json")
	if ie != nil || he != nil || !sameExperienceFileV1(in, ia) || !sameExperienceFileV1(hr, ha) {
		return zero, errSharedModelOutputGateHoldV1
	}
	return sharedModelOutputWireProofV1{intent: sent, observation: observed, root: dir, intentPin: in, httpPin: hr}, nil
}

// Only called after original native ResponseFinished committed and before
// consuming response or effects in the future Core hook. Unknown output is
// retained. Confirmed overrun is recorded, then returns HOLD, never authority.
func (p *sharedModelOutputPermitV1) settleV1(ctx context.Context) (workflowsqlite.SharedModelOutputLedgerReceiptV1, error) {
	var zero workflowsqlite.SharedModelOutputLedgerReceiptV1
	if p == nil || p.self != p || p.owner == nil || !p.used.Load() || ctx == nil || ctx.Err() != nil || !p.owner.permitsMutationEntryV1(ctx) {
		return zero, errSharedModelOutputGateHoldV1
	}
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a != p.clamped {
		return zero, errSharedModelOutputGateHoldV1
	}
	p.mu.Lock()
	proof, sha := p.physical, p.bodySHA
	p.mu.Unlock()
	if proof == nil {
		return zero, errSharedModelOutputGateHoldV1
	}
	actual, e := p.readWireProofV1(sha)
	if e != nil || !reflect.DeepEqual(actual.intent, proof.intent) || !reflect.DeepEqual(actual.observation, proof.observation) || !os.SameFile(actual.root, proof.root) || !sameExperienceFileV1(actual.intentPin, proof.intentPin) || !sameExperienceFileV1(actual.httpPin, proof.httpPin) {
		return zero, errSharedModelOutputGateHoldV1
	}
	o := p.owner
	o.mu.Lock()
	defer o.mu.Unlock()
	return runSharedOutputMutationLockedV1(ctx, o, func(ctx context.Context) (workflowsqlite.SharedModelOutputLedgerReceiptV1, error) {
		if o.permits[a.ID] != p || !o.memberRootMatchesLockedV1(ctx, p.member, p.stateDir, p.statePin) {
			return zero, errSharedModelOutputGateHoldV1
		}
		if _, e = o.readCurrentLockedV1(ctx); e != nil {
			return zero, e
		}
		last, e := o.nativeHeadV1(ctx, p.member, a, domain.EventModelResponseFinished)
		if e != nil || last.Seq <= p.reservation.Started.Sequence || last.TurnID == nil || *last.TurnID != p.reservation.Started.TurnID {
			return zero, errSharedModelOutputGateHoldV1
		}
		r, e := workflowsqlite.SettleSharedModelOutputLedgerV1(ctx, o.identity.LedgerPath, o.identity.Pin, o.identity.ParentTaskID, o.review, o.head, o.reader, a.ID)
		if e != nil {
			if r.Attempted.EventHash != "" || errors.Is(e, workflowsqlite.ErrSharedModelOutputLedgerUnconfirmedV1) {
				o.held = true
			}
			if errors.Is(e, contract.ErrSharedModelOutputUnknownUsageV1) {
				return r, errors.Join(errSharedModelOutputGateHoldV1, contract.ErrSharedModelOutputUnknownUsageV1)
			}
			return r, errSharedModelOutputGateHoldV1
		}
		ev := r.Attempted
		if ev.AttemptID != a.ID || ev.ParticipantID != p.member.ID || ev.ReservedOutput != p.reservation.ReservedOutput || ev.Response == nil || ev.Response.Sequence != last.Seq || ev.Response.Hash != "sha256:"+last.EventHash || ev.ActualOutput == 0 {
			o.held = true
			return r, errSharedModelOutputGateHoldV1
		}
		if e = o.publishLockedV1(ctx, r); e != nil {
			return r, e
		}
		if !o.memberRootMatchesLockedV1(ctx, p.member, p.stateDir, p.statePin) {
			o.held = true
			return r, errSharedModelOutputGateHoldV1
		}
		delete(o.permits, a.ID)
		if ev.Kind == contract.SharedModelOutputBreachV1 {
			return r, errors.Join(errSharedModelOutputGateHoldV1, contract.ErrSharedModelOutputExhaustedV1)
		}
		if ev.Kind != contract.SharedModelOutputSettlementV1 {
			o.held = true
			return r, errSharedModelOutputGateHoldV1
		}
		return r, nil
	})
}
