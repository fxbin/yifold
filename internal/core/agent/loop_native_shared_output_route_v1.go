package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// The selected native host must also be the exact provider object. It
// independently verifies the original live parent/ledger/Journal and paired
// admission; the durable domain marker alone is never physical authority.
type NativeSharedModelOutputHostV1 interface {
	SharedModelOutputHostV1
	ports.Provider
	VerifyNativeSharedOutputAdmissionV1(context.Context, domain.GoalDAGSharedOutputRouteV1, domain.GoalDAGSharedOutputAdmissionV1, domain.Event, domain.Event, ports.Provider) error
}

type nativeSharedOutputRunV1 struct {
	host             NativeSharedModelOutputHostV1
	journal          ports.Journal
	route            domain.GoalDAGSharedOutputRouteV1
	admission        domain.GoalDAGSharedOutputAdmissionV1
	created, started domain.Event
	maxOutputTokens  int
}

func nativeSharedOutputMarkedV1(events []domain.Event) bool {
	if len(events) == 0 || events[0].Type != domain.EventRunCreated {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(events[0].Payload, &obj) != nil {
		return false
	}
	_, ok := obj[domain.GoalDAGSharedOutputRouteFieldV1]
	return ok
}
func sameNativeSharedOutputObjectV1(a, b any) bool {
	x, y := reflect.ValueOf(a), reflect.ValueOf(b)
	return x.IsValid() && y.IsValid() && x.Kind() == reflect.Ptr && y.Kind() == reflect.Ptr && !x.IsNil() && !y.IsNil() && x.Type() == y.Type() && x.Pointer() == y.Pointer()
}
func (loop *Loop) sharedOutputActiveV1() bool {
	return loop.SharedModelOutputHostV1 != nil || loop.nativeSharedOutputV1 != nil
}
func (loop *Loop) bindNativeSharedOutputV1(ctx context.Context, input RunInput, events []domain.Event, p domain.RunProjection) error {
	r, a, ok := p.GoalDAGSharedOutputFactsV1()
	host, hostOK := loop.SharedModelOutputHostV1.(NativeSharedModelOutputHostV1)
	// Combined execution requires the original combined live owner; its pure
	// Reviewer marker may be factual but this slice does not admit it.
	if !ok || !hostOK || r.SelectedMode != domain.GoalDAGSharedOutputOnlyModeV1 || loop.nativeSharedOutputV1 != nil || ctx.Err() != nil || !time.Now().Before(r.ExpiresAt) || len(events) != 2 || events[0].Type != domain.EventRunCreated || events[1].Type != domain.EventRunStarted || p.State != domain.RunRunning || input.RunID != r.MemberRunID || input.WorkspaceHash != r.WorkspaceHash || input.SessionID != r.SessionID || input.Task != p.Task || input.PrevRunID != "" || input.PriorContext != "" || input.PriorContextRef != nil || input.ResumeFromSeq != 0 || input.ResumeInvocation != "" || input.ResumeObservation != "" || loop.ConfigFingerprint != r.ConfigFingerprint || loop.WorkflowModelRequestAllowance == nil || *loop.WorkflowModelRequestAllowance != r.MaxModelRequests || loop.MaxOutputTokens <= 0 || loop.boundedContinuationV1 || !sameNativeSharedOutputObjectV1(host, loop.Provider) {
		return ErrSharedModelOutputHoldV1
	}
	maxOutput := loop.MaxOutputTokens
	journal := loop.Journal
	if !sameNativeSharedOutputObjectV1(journal, journal) {
		return ErrSharedModelOutputHoldV1
	}
	if e := host.VerifyNativeSharedOutputAdmissionV1(ctx, r, a, events[0], events[1], loop.Provider); e != nil {
		return ErrSharedModelOutputHoldV1
	}
	if !sameNativeSharedOutputObjectV1(journal, loop.Journal) {
		return ErrSharedModelOutputHoldV1
	}
	current, e := loop.Journal.Load(ctx, input.RunID)
	if e != nil || !reflect.DeepEqual(current, events) || !sameNativeSharedOutputObjectV1(journal, loop.Journal) || ctx.Err() != nil || !time.Now().Before(r.ExpiresAt) || !sameNativeSharedOutputObjectV1(host, loop.SharedModelOutputHostV1) || !sameNativeSharedOutputObjectV1(host, loop.Provider) || loop.WorkflowModelRequestAllowance == nil || *loop.WorkflowModelRequestAllowance != r.MaxModelRequests || loop.ConfigFingerprint != r.ConfigFingerprint || loop.MaxOutputTokens != maxOutput {
		return ErrSharedModelOutputHoldV1
	}
	loop.nativeSharedOutputV1 = &nativeSharedOutputRunV1{host: host, journal: journal, route: r, admission: a, created: events[0], started: events[1], maxOutputTokens: maxOutput}
	return nil
}

// The selected binding cannot degrade to the legacy nil host, even after a
// reserve callback or physical error. Exact first events remain immutable;
// the underlying trusted host independently verifies the rolling ledger head.
func (loop *Loop) nativeSharedOutputCurrentV1(ctx context.Context, id domain.RunID, forSend bool) error {
	b := loop.nativeSharedOutputV1
	if b == nil {
		return nil
	}
	if ctx.Err() != nil || !sameNativeSharedOutputObjectV1(b.journal, loop.Journal) || id != b.route.MemberRunID || loop.ConfigFingerprint != b.route.ConfigFingerprint || loop.WorkflowModelRequestAllowance == nil || *loop.WorkflowModelRequestAllowance != b.route.MaxModelRequests || loop.MaxOutputTokens != b.maxOutputTokens || !sameNativeSharedOutputObjectV1(b.host, loop.SharedModelOutputHostV1) || !sameNativeSharedOutputObjectV1(b.host, loop.Provider) || forSend && !time.Now().Before(b.route.ExpiresAt) {
		return ErrSharedModelOutputHoldV1
	}
	ev, e := loop.Journal.Load(ctx, id)
	if e != nil || len(ev) < 2 || !reflect.DeepEqual(ev[0], b.created) || !reflect.DeepEqual(ev[1], b.started) || !sameNativeSharedOutputObjectV1(b.journal, loop.Journal) || ctx.Err() != nil || !sameNativeSharedOutputObjectV1(b.host, loop.SharedModelOutputHostV1) || !sameNativeSharedOutputObjectV1(b.host, loop.Provider) || loop.MaxOutputTokens != b.maxOutputTokens || loop.ConfigFingerprint != b.route.ConfigFingerprint || loop.WorkflowModelRequestAllowance == nil || *loop.WorkflowModelRequestAllowance != b.route.MaxModelRequests || forSend && !time.Now().Before(b.route.ExpiresAt) {
		return ErrSharedModelOutputHoldV1
	}
	return nil
}
