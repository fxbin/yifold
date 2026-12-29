package ports

// ModelSendFailureKindV1 描述原生发送器观察到的本地边界失败。
// 这些事实不证明历史尝试是否曾出网、远端结果、计费或重新发送权限。
type ModelSendFailureKindV1 uint8

const (
	ModelSendFailureUnknownV1 ModelSendFailureKindV1 = iota
	ModelSendFailureRequestV1
	ModelSendFailureAttemptV1
	ModelSendFailureBodyV1
	ModelSendFailureDirectoryV1
	ModelSendFailureGuardBeforeIntentV1
	ModelSendFailureContextDigestV1
	ModelSendFailureIntentV1
	ModelSendFailureGuardAfterIntentV1
	ModelSendFailureContextAfterIntentV1
	ModelSendFailureHTTPReceiptV1
)

// ModelSendDiagnosticV1 只承载闭合本地原因；没有请求内容、地址、状态码、
// 原始错误或重试属性。原外层 Provider 的重试分类仍由其原 owner 给出。
type ModelSendDiagnosticV1 struct{ kind ModelSendFailureKindV1 }

func NewModelSendDiagnosticV1(kind ModelSendFailureKindV1) *ModelSendDiagnosticV1 {
	if kind > ModelSendFailureHTTPReceiptV1 {
		kind = ModelSendFailureUnknownV1
	}
	return &ModelSendDiagnosticV1{kind: kind}
}
func (d *ModelSendDiagnosticV1) Kind() ModelSendFailureKindV1 {
	if d == nil || d.kind > ModelSendFailureHTTPReceiptV1 {
		return ModelSendFailureUnknownV1
	}
	return d.kind
}
func (d *ModelSendDiagnosticV1) ErrorClass() string {
	switch d.Kind() {
	case ModelSendFailureRequestV1:
		return "model_send_request_invalid"
	case ModelSendFailureAttemptV1:
		return "model_send_attempt_invalid"
	case ModelSendFailureBodyV1:
		return "model_send_body_invalid"
	case ModelSendFailureDirectoryV1:
		return "model_send_directory_unavailable"
	case ModelSendFailureGuardBeforeIntentV1:
		return "model_send_guard_before_intent"
	case ModelSendFailureContextDigestV1:
		return "model_send_context_digest_invalid"
	case ModelSendFailureIntentV1:
		return "model_send_intent_unavailable"
	case ModelSendFailureGuardAfterIntentV1:
		return "model_send_guard_after_intent"
	case ModelSendFailureContextAfterIntentV1:
		return "model_send_context_after_intent"
	case ModelSendFailureHTTPReceiptV1:
		return "model_send_http_receipt_unconfirmed"
	default:
		return "model_send_failure_unknown"
	}
}
func (d *ModelSendDiagnosticV1) Error() string { return d.ErrorClass() }
