package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b289Raw = "UNTRUSTED_SYNTHETIC_PROVIDER_MARKER"

type b289ClassifiedError struct {
	class string
	retry bool
	cause error
}

func (e b289ClassifiedError) Error() string      { return b289Raw }
func (e b289ClassifiedError) ErrorClass() string { return e.class }
func (e b289ClassifiedError) IsRetryable() bool  { return e.retry }
func (e b289ClassifiedError) Unwrap() error      { return e.cause }

func TestModelPersistenceNativeB289(t *testing.T) {
	rawCause := errors.New(b289Raw)
	for _, c := range []struct {
		name                    string
		err                     error
		class                   string
		retry, deadline, cancel bool
	}{
		{"known_permanent", b289ClassifiedError{"invalid_response", false, rawCause}, "invalid_response", false, false, false},
		{"known_retryable", b289ClassifiedError{"rate_limited", true, rawCause}, "rate_limited", true, false, false},
		{"unknown_permanent", b289ClassifiedError{b289Raw, false, rawCause}, "agent", false, false, false},
		{"unknown_retryable", b289ClassifiedError{b289Raw, true, rawCause}, "agent", true, false, false},
		{"unclassified", rawCause, "agent", false, false, false},
		{"transport_deadline", b289ClassifiedError{"transport", true, errors.Join(rawCause, context.DeadlineExceeded)}, "transport", true, true, false},
		{"transport_cancel", b289ClassifiedError{"transport", true, errors.Join(rawCause, context.Canceled)}, "transport", true, false, true},
		{"known_delivery", b289ClassifiedError{"decision_delivery_tool_unexpected", false, rawCause}, "decision_delivery_tool_unexpected", false, false, false},
		{"delivery_prefix_impostor", b289ClassifiedError{"decision_delivery_" + b289Raw, false, rawCause}, "agent", false, false, false},
		{"wrapped_callback", fmt.Errorf(b289Raw+": %w", ports.NewModelFailureDiagnosticV1(ports.ModelFailureCallbackEventV1, 0, false)), "model_callback_event_invalid", false, false, false},
		{"raw_capability", &ports.ProviderCapabilityMismatchError{Requirement: b289Raw, Observed: b289Raw}, "provider_capability_mismatch", false, false, false},
		{"known_capability", &ports.ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: "negative token count"}, "provider_capability_mismatch", false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			l := b283Loop(t, b283ProviderFunc(func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error { calls++; return c.err }))
			j := memory.New()
			id := domain.NewRunID()
			appendInitialRunningEvents(t, j, id, "synthetic upstream failure")
			l.Journal = j
			_, ret := l.Run(t.Context(), RunInput{RunID: id, Task: "synthetic upstream failure", WorkspaceHash: "workspace"})
			events, e := j.Load(t.Context(), id)
			if e != nil {
				t.Fatal(e)
			}
			persistedRaw := false
			var failure modelRequestFailedPayload
			for _, ev := range events {
				if strings.Contains(string(ev.Payload), b289Raw) {
					persistedRaw = true
				}
				if ev.Type == domain.EventModelRequestFailed {
					if json.Unmarshal(ev.Payload, &failure) != nil {
						t.Fatal("invalid model failure")
					}
				}
			}
			returnedRaw := ret != nil && strings.Contains(ret.Error(), b289Raw)
			t.Logf("old/new failure observation: returned_raw=%v persisted_raw=%v calls=%d", returnedRaw, persistedRaw, calls)
			if ret == nil || returnedRaw || persistedRaw || errors.Is(ret, rawCause) {
				t.Fatal("untrusted error or chain escaped")
			}
			var classified ports.ClassifiedError
			if !errors.As(ret, &classified) || classified.ErrorClass() != c.class || classified.IsRetryable() != c.retry || failure.ErrorClass != c.class || failure.Retryable != c.retry {
				t.Fatal("closed class or resumability changed")
			}
			if errors.Is(ret, context.DeadlineExceeded) != c.deadline || errors.Is(ret, context.Canceled) != c.cancel {
				t.Fatal("safe context sentinel changed")
			}
			if c.name == "raw_capability" || c.name == "known_capability" {
				var mismatch *ports.ProviderCapabilityMismatchError
				if !errors.As(ret, &mismatch) || strings.Contains(mismatch.Error(), b289Raw) {
					t.Fatal("unsafe capability detail")
				}
				if c.name == "known_capability" && mismatch.Observed != "negative token count" {
					t.Fatal("known safe capability observation lost")
				}
			}
			if calls != 1 || countEvent(events, domain.EventModelRequestFailed) != 1 || countEvent(events, domain.EventModelResponseFinished) != 0 || countEvent(events, domain.EventToolCallProposed) != 0 || countEvent(events, domain.EventOperationStarted) != 0 {
				t.Fatal("attempt or tool effects changed")
			}
			run, e := domain.Replay(events)
			if e != nil {
				t.Fatal("replay failed")
			}
			if c.retry {
				if run.State == domain.RunFailed || run.State == domain.RunCompleted || run.State == domain.RunCancelled || run.CurrentTurn != nil || countEvent(events, domain.EventRunFailed) != 0 {
					t.Fatal("retryable run incorrectly terminal/turn not closed")
				}
			} else if run.State != domain.RunFailed || countEvent(events, domain.EventRunFailed) != 1 {
				t.Fatal("nonretryable run not terminal")
			}
		})
	}
}

type b289NoRawError struct{ class string }

func (e b289NoRawError) Error() string      { panic("original Error must not be evaluated") }
func (e b289NoRawError) ErrorClass() string { return e.class }
func (e b289NoRawError) IsRetryable() bool  { return false }

func TestModelPersistenceClassVocabularyB289(t *testing.T) {
	for _, class := range []string{
		"transport", "network", "invalid_request", "invalid_response", "auth", "server", "rate_limited", "payment_required", "provider_capability_mismatch", "timeout", "cancelled", "agent",
		"decision_delivery_physical_unconfirmed", "decision_delivery_context_canceled", "decision_delivery_context_deadline", "decision_delivery_event_after_done", "decision_delivery_event_invalid",
		"decision_delivery_text_limit", "decision_delivery_tool_unexpected", "decision_delivery_usage_missing", "decision_delivery_usage_duplicate", "decision_delivery_usage_nonpositive",
		"decision_delivery_usage_above_cap", "decision_delivery_usage_total_mismatch", "decision_delivery_stop_missing", "decision_delivery_stop_role_mismatch",
		"decision_delivery_stop_role_mismatch_max_tokens", "decision_delivery_stop_role_mismatch_stop_sequence", "decision_delivery_stop_role_mismatch_tool_use",
		"decision_delivery_stop_role_mismatch_pause_turn", "decision_delivery_stop_role_mismatch_refusal", "decision_delivery_stop_role_mismatch_model_context_window_exceeded",
		"decision_delivery_stop_role_mismatch_end_turn", "decision_delivery_stream_incomplete", "decision_delivery_text_utf8", "decision_delivery_redaction_changed", "decision_delivery_exact_credential_echo",
		"decision_delivery_root_content_bounds", "decision_delivery_root_json_invalid", "decision_delivery_root_shape_invalid", "decision_delivery_root_text_invalid",
		"decision_delivery_root_noncanonical", "decision_delivery_root_contract_rejected", "decision_delivery_writer_proposal_rejected", "decision_delivery_core_event_rejected", "decision_delivery_adapter_stream_unconfirmed",
	} {
		t.Run(class, func(t *testing.T) {
			safe := safeModelFailureFromV1(b289NoRawError{class})
			if safe.ErrorClass() != class || safe.IsRetryable() || strings.Contains(safe.Error(), b289Raw) {
				t.Fatal("known class unavailable")
			}
		})
	}
	for _, class := range []string{"decision_delivery_", "decision_delivery_tool_unexpected_extra", "model_callback_event_invalid", b289Raw, ""} {
		safe := safeModelFailureFromV1(b289NoRawError{class})
		if safe.ErrorClass() != "agent" || safe.Error() != "model_failure_unknown" {
			t.Fatal("arbitrary class accepted")
		}
	}
}
func TestModelPersistenceNoRawChainB289(t *testing.T) {
	// Outer classified owner remains the same even if it contains a different
	// known inner diagnostic. Context sentinels are reconstructed independently.
	inner := ports.NewModelFailureDiagnosticV1(ports.ModelFailureCallbackEventV1, 0, false)
	safe := safeModelFailureFromV1(b289ClassifiedError{"transport", true, errors.Join(inner, context.DeadlineExceeded, errors.New(b289Raw))})
	if safe.ErrorClass() != "transport" || !safe.IsRetryable() || !errors.Is(safe, context.DeadlineExceeded) || errors.Is(safe, inner) || strings.Contains(safe.Error(), b289Raw) {
		t.Fatal("outer classification or safe sentinel changed")
	}
	var parsed *ports.ModelFailureDiagnosticV1
	if errors.As(safe, &parsed) {
		t.Fatal("unowned nested diagnostic retained")
	}
	// A consumer mutating errors.As result cannot make the returned safe error
	// disclose a new arbitrary string.
	cap := safeModelFailureFromV1(&ports.ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: "negative token count"})
	var m *ports.ProviderCapabilityMismatchError
	if !errors.As(cap, &m) {
		t.Fatal("known safe type missing")
	}
	m.Observed = b289Raw
	var m2 *ports.ProviderCapabilityMismatchError
	if !errors.As(cap, &m2) || m2.Observed != "negative token count" || strings.Contains(cap.Error(), b289Raw) {
		t.Fatal("mutable error alias escaped")
	}
}

func TestModelPersistenceTypedAliasB289(t *testing.T) {
	original := ports.NewModelFailureDiagnosticV1(ports.ModelFailureCallbackEventV1, 0, false)
	safe := safeModelFailureFromV1(original)
	want := safe.Error()
	*original = *ports.NewModelFailureDiagnosticV1(ports.ModelFailureStreamIncompleteV1, 0, false)
	if safe.Error() != want {
		t.Fatal("classified snapshot changed through original typed alias")
	}
	var extracted *ports.ModelFailureDiagnosticV1
	if !errors.As(safe, &extracted) {
		t.Fatal("safe typed diagnostic unavailable")
	}
	*extracted = *ports.NewModelFailureDiagnosticV1(ports.ModelFailureStreamIncompleteV1, 0, false)
	if safe.Error() != want || safe.ErrorClass() != "model_callback_event_invalid" {
		t.Fatal("classified snapshot changed through errors.As alias")
	}
}

func TestModelPersistenceLocalScopeB289(t *testing.T) {
	l, _, registry, input := newResultObserverLoop(t, false)
	local := errors.New(b289Raw)
	scope := &scopeAuthorizerProbe{Authorizer: l.Gate, captureError: local}
	l.Gate, l.Tools = scope, &requiredScopeRegistry{ToolRegistry: l.Tools}
	_, ret := l.Run(t.Context(), input)
	if !errors.Is(ret, local) || strings.Contains(ret.Error(), b289Raw) {
		t.Fatal("local scope identity lost or raw string exposed")
	}
	var c ports.ClassifiedError
	if !errors.As(ret, &c) || c.ErrorClass() != "model_request_scope_unavailable" || c.IsRetryable() {
		t.Fatal("local scope classified as upstream")
	}
	if registry.calls != 0 || len(l.Provider.(*scriptedProvider).requests) != 0 {
		t.Fatal("scope refusal crossed provider or tool boundary")
	}
	events, e := l.Journal.Load(t.Context(), input.RunID)
	if e != nil {
		t.Fatal(e)
	}
	if countEvent(events, domain.EventModelRequestFailed) != 1 || countEvent(events, domain.EventRunFailed) != 1 || countEvent(events, domain.EventModelResponseFinished) != 0 || countEvent(events, domain.EventOperationStarted) != 0 {
		t.Fatal("local scope lifecycle changed")
	}
	for _, ev := range events {
		if strings.Contains(string(ev.Payload), b289Raw) {
			t.Fatal("raw local scope persisted")
		}
	}
	if !containsEventPayload(events, domain.EventModelRequestFailed, `"error_class":"model_request_scope_unavailable"`) {
		t.Fatal("local origin lost")
	}
}

func TestModelSendCorePersistenceB292(t *testing.T) {
	for _, c := range []struct {
		name, outer            string
		retry, local, deadline bool
	}{
		{"transport_retry", "transport", true, true, false}, {"transport_stop", "transport", false, true, false}, {"unrelated_outer", "invalid_response", false, false, false}, {"decision_outer", "decision_delivery_physical_unconfirmed", false, false, false}, {"direct", "", false, true, false}, {"transport_deadline", "transport", true, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			origin := ports.NewModelSendDiagnosticV1(ports.ModelSendFailureHTTPReceiptV1)
			var source error = origin
			if c.outer != "" {
				cause := errors.Join(origin, errors.New(b289Raw))
				if c.deadline {
					cause = errors.Join(cause, context.DeadlineExceeded)
				}
				source = b289ClassifiedError{c.outer, c.retry, cause}
			}
			want := c.outer
			if c.local {
				want = origin.ErrorClass()
			}
			calls := 0
			l := b283Loop(t, b283ProviderFunc(func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error { calls++; return source }))
			j := memory.New()
			id := domain.NewRunID()
			appendInitialRunningEvents(t, j, id, "synthetic send diagnostic")
			l.Journal = j
			_, ret := l.Run(t.Context(), RunInput{RunID: id, Task: "synthetic send diagnostic", WorkspaceHash: "workspace"})
			var classified ports.ClassifiedError
			var local *ports.ModelSendDiagnosticV1
			if !errors.As(ret, &classified) || classified.ErrorClass() != want || classified.IsRetryable() != c.retry || errors.As(ret, &local) != c.local || errors.Is(ret, context.DeadlineExceeded) != c.deadline || strings.Contains(ret.Error(), b289Raw) {
				t.Fatal("local origin or outer owner/retry changed")
			}
			events, e := j.Load(t.Context(), id)
			if e != nil {
				t.Fatal(e)
			}
			if calls != 1 || countEvent(events, domain.EventModelRequestFailed) != 1 || countEvent(events, domain.EventModelResponseFinished) != 0 || countEvent(events, domain.EventOperationStarted) != 0 || !containsEventPayload(events, domain.EventModelRequestFailed, `"error_class":"`+want+`"`) {
				t.Fatal("native failure lifecycle changed")
			}
			for _, ev := range events {
				if strings.Contains(string(ev.Payload), b289Raw) {
					t.Fatal("raw local error persisted")
				}
			}
			run, e := domain.Replay(events)
			if e != nil {
				t.Fatal(e)
			}
			if c.retry {
				if run.State == domain.RunFailed || run.CurrentTurn != nil || countEvent(events, domain.EventRunFailed) != 0 {
					t.Fatal("outer retryable no longer open")
				}
			} else if run.State != domain.RunFailed {
				t.Fatal("outer permanent no longer failed")
			}
			if c.local {
				before := ret.Error()
				*origin = *ports.NewModelSendDiagnosticV1(ports.ModelSendFailureRequestV1)
				*local = *ports.NewModelSendDiagnosticV1(ports.ModelSendFailureBodyV1)
				if ret.Error() != before || classified.ErrorClass() != want {
					t.Fatal("local diagnostic alias changed")
				}
			}
		})
	}
}
