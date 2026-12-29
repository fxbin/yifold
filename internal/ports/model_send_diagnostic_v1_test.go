package ports

import (
	"errors"
	"testing"
)

func TestModelSendDiagnosticClosedB292(t *testing.T) {
	cases := []struct {
		k     ModelSendFailureKindV1
		class string
	}{
		{ModelSendFailureUnknownV1, "model_send_failure_unknown"}, {ModelSendFailureKindV1(255), "model_send_failure_unknown"},
		{ModelSendFailureRequestV1, "model_send_request_invalid"}, {ModelSendFailureAttemptV1, "model_send_attempt_invalid"}, {ModelSendFailureBodyV1, "model_send_body_invalid"},
		{ModelSendFailureDirectoryV1, "model_send_directory_unavailable"}, {ModelSendFailureGuardBeforeIntentV1, "model_send_guard_before_intent"}, {ModelSendFailureContextDigestV1, "model_send_context_digest_invalid"},
		{ModelSendFailureIntentV1, "model_send_intent_unavailable"}, {ModelSendFailureGuardAfterIntentV1, "model_send_guard_after_intent"}, {ModelSendFailureContextAfterIntentV1, "model_send_context_after_intent"}, {ModelSendFailureHTTPReceiptV1, "model_send_http_receipt_unconfirmed"},
	}
	for _, c := range cases {
		d := NewModelSendDiagnosticV1(c.k)
		if d.ErrorClass() != c.class || d.Error() != c.class {
			t.Fatal("closed send reason changed")
		}
		var classified ClassifiedError
		if errors.As(d, &classified) || errors.Unwrap(d) != nil {
			t.Fatal("local reason gained retry or raw cause")
		}
	}
	var nilDiag *ModelSendDiagnosticV1
	if nilDiag.Error() != "model_send_failure_unknown" {
		t.Fatal("nil diagnostic unsafe")
	}
}
