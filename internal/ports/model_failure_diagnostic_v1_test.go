package ports

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestModelFailureDiagnosticClosedB283(t *testing.T) {
	cases := []struct {
		k                 ModelFailureKindV1
		s                 int
		retry             bool
		want              string
		statusOK, retryOK bool
	}{
		{ModelFailureUnknownV1, 429, true, "model_failure_unknown", false, false},
		{ModelFailureKindV1(255), 499, true, "model_failure_unknown", false, false},
		{ModelFailureCallbackEventV1, 429, true, "model_callback_event_invalid", false, false},
		{ModelFailureCallbackAfterDoneV1, 500, true, "model_callback_after_done", false, false},
		{ModelFailureCallbackToolV1, 0, true, "model_callback_tool_invalid", false, false},
		{ModelFailureCallbackDuplicateToolV1, 0, true, "model_callback_tool_duplicate", false, false},
		{ModelFailureCallbackUsageV1, 0, true, "model_callback_usage_invalid", false, false},
		{ModelFailureCallbackUsageAccountingV1, 0, true, "provider_capability_mismatch", false, false},
		{ModelFailureCallbackUsageNegativeV1, 0, true, "provider_capability_mismatch", false, false},
		{ModelFailureCallbackUsageTotalMismatchV1, 0, true, "provider_capability_mismatch", false, false},
		{ModelFailureStreamIncompleteV1, 0, true, "model_stream_incomplete", false, false},
		{ModelFailureStreamUsageMissingV1, 0, true, "provider_capability_mismatch", false, false},
		{ModelFailureStreamStopMissingV1, 0, true, "provider_capability_mismatch", false, false},
		{ModelFailureStreamStopUndeclaredV1, 0, true, "provider_capability_mismatch", false, false},
		{ModelFailureProviderTransportV1, 200, true, "transport", false, true},
		{ModelFailureProviderTransportV1, 0, false, "transport", false, false},
		{ModelFailureProviderRequestV1, 400, true, "invalid_request", false, false},
		{ModelFailureProviderResponseV1, 200, true, "invalid_response", false, false},
		{ModelFailureProviderHTTPV1, 429, true, "rate_limited", true, true},
		{ModelFailureProviderHTTPV1, 503, false, "server", true, false},
		{ModelFailureProviderHTTPV1, 500, true, "server", true, true},
		{ModelFailureProviderHTTPV1, 401, true, "auth", true, false},
		{ModelFailureProviderHTTPV1, 402, true, "payment_required", true, false},
		{ModelFailureProviderHTTPV1, 404, true, "invalid_request", true, false},
		{ModelFailureProviderHTTPV1, 200, true, "provider_http_rejected", false, false},
		{ModelFailureProviderHTTPV1, 999, true, "provider_http_rejected", false, false},
		{ModelFailureContextCanceledV1, 0, true, "cancelled", false, false},
		{ModelFailureContextDeadlineV1, 0, true, "timeout", false, false},
	}
	for i, c := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			e := NewModelFailureDiagnosticV1(c.k, c.s, c.retry)
			s, ok := e.HTTPStatus()
			if e.ErrorClass() != c.want || ok != c.statusOK || e.IsRetryable() != c.retryOK || ok && s != c.s || !ok && s != 0 {
				t.Fatal("unsafe or incorrect diagnostic")
			}
			if strings.Contains(e.Error(), "999") || strings.Contains(e.Error(), "255") {
				t.Fatal("unknown enum/status escaped")
			}
		})
	}
	var n *ModelFailureDiagnosticV1
	if n.ErrorClass() != "model_failure_unknown" || n.IsRetryable() || n.Unwrap() != nil {
		t.Fatal("nil diagnostic unsafe")
	}
}
func TestModelFailureSafeKnownSentinelsB283(t *testing.T) {
	for _, k := range []ModelFailureKindV1{ModelFailureCallbackUsageAccountingV1, ModelFailureCallbackUsageNegativeV1, ModelFailureCallbackUsageTotalMismatchV1, ModelFailureStreamUsageMissingV1, ModelFailureStreamStopMissingV1, ModelFailureStreamStopUndeclaredV1} {
		e := NewModelFailureDiagnosticV1(k, 0, false)
		var mismatch *ProviderCapabilityMismatchError
		if !errors.As(e, &mismatch) || mismatch.Requirement == "" || mismatch.Observed == "" {
			t.Fatal("safe capability class no longer inspectable")
		}
	}
	for k, observed := range map[ModelFailureKindV1]string{ModelFailureCallbackUsageNegativeV1: "negative token count", ModelFailureCallbackUsageTotalMismatchV1: "total does not equal prompt plus completion"} {
		e := NewModelFailureDiagnosticV1(k, 0, false)
		var mismatch *ProviderCapabilityMismatchError
		if !errors.As(e, &mismatch) || mismatch.Observed != observed {
			t.Fatal("existing safe usage diagnosis changed")
		}
	}
	if !errors.Is(NewModelFailureDiagnosticV1(ModelFailureContextCanceledV1, 0, false), context.Canceled) || !errors.Is(NewModelFailureDiagnosticV1(ModelFailureContextDeadlineV1, 0, false), context.DeadlineExceeded) {
		t.Fatal("known context identity changed")
	}
	if NewModelFailureDiagnosticV1(ModelFailureProviderResponseV1, 0, false).Unwrap() != nil {
		t.Fatal("unknown upstream cause exposed")
	}
}
