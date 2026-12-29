package ports

import "context"

// ModelFailureKindV1 是不携带模型正文、工具名称、参数、凭据或底层错误的闭合诊断词表。
// 原因由观察该边界的调用者提供；本类型不证明 HTTP 已实际发送或授予重试权限。
type ModelFailureKindV1 uint8

const (
	ModelFailureUnknownV1 ModelFailureKindV1 = iota
	ModelFailureCallbackEventV1
	ModelFailureCallbackAfterDoneV1
	ModelFailureCallbackToolV1
	ModelFailureCallbackDuplicateToolV1
	ModelFailureCallbackUsageV1
	ModelFailureCallbackUsageAccountingV1
	ModelFailureStreamIncompleteV1
	ModelFailureStreamUsageMissingV1
	ModelFailureStreamStopMissingV1
	ModelFailureStreamStopUndeclaredV1
	ModelFailureProviderTransportV1
	ModelFailureProviderRequestV1
	ModelFailureProviderResponseV1
	ModelFailureProviderHTTPV1
	ModelFailureContextCanceledV1
	ModelFailureContextDeadlineV1
	ModelFailureCallbackUsageNegativeV1
	ModelFailureCallbackUsageTotalMismatchV1
)

// ModelFailureDiagnosticV1 只保存闭合枚举和受限 HTTP 状态；无法包装原始 Cause。
type ModelFailureDiagnosticV1 struct {
	kind      ModelFailureKindV1
	status    int
	retryable bool
}

// NewModelFailureDiagnosticV1 构造安全诊断。status 仅用于已知 HTTP 拒绝，
// retryable 只是分类信息；即使为 true 也不是重新发起物理请求的授权。
func NewModelFailureDiagnosticV1(kind ModelFailureKindV1, status int, retryable bool) *ModelFailureDiagnosticV1 {
	if kind > ModelFailureCallbackUsageTotalMismatchV1 {
		kind = ModelFailureUnknownV1
	}
	if kind != ModelFailureProviderHTTPV1 || status < 300 || status > 599 {
		status = 0
	}
	retryable = retryable && (kind == ModelFailureProviderTransportV1 || kind == ModelFailureProviderHTTPV1 && (status == 429 || status >= 500))
	return &ModelFailureDiagnosticV1{kind: kind, status: status, retryable: retryable}
}

func (e *ModelFailureDiagnosticV1) Kind() ModelFailureKindV1 {
	if e == nil || e.kind > ModelFailureCallbackUsageTotalMismatchV1 {
		return ModelFailureUnknownV1
	}
	return e.kind
}

// HTTPStatus 仅报告调用者提供的受限 HTTP 拒绝状态；不替代发送回执。
func (e *ModelFailureDiagnosticV1) HTTPStatus() (int, bool) {
	if e.Kind() != ModelFailureProviderHTTPV1 || e.status < 300 || e.status > 599 {
		return 0, false
	}
	return e.status, true
}

func (e *ModelFailureDiagnosticV1) ErrorClass() string {
	switch e.Kind() {
	case ModelFailureCallbackEventV1:
		return "model_callback_event_invalid"
	case ModelFailureCallbackAfterDoneV1:
		return "model_callback_after_done"
	case ModelFailureCallbackToolV1:
		return "model_callback_tool_invalid"
	case ModelFailureCallbackDuplicateToolV1:
		return "model_callback_tool_duplicate"
	case ModelFailureCallbackUsageV1:
		return "model_callback_usage_invalid"
	case ModelFailureCallbackUsageAccountingV1, ModelFailureCallbackUsageNegativeV1, ModelFailureCallbackUsageTotalMismatchV1, ModelFailureStreamUsageMissingV1, ModelFailureStreamStopMissingV1, ModelFailureStreamStopUndeclaredV1:
		return "provider_capability_mismatch"
	case ModelFailureStreamIncompleteV1:
		return "model_stream_incomplete"
	case ModelFailureProviderTransportV1:
		return "transport"
	case ModelFailureProviderRequestV1:
		return "invalid_request"
	case ModelFailureProviderResponseV1:
		return "invalid_response"
	case ModelFailureProviderHTTPV1:
		status, _ := e.HTTPStatus()
		switch {
		case status == 401 || status == 403:
			return "auth"
		case status == 402:
			return "payment_required"
		case status == 429:
			return "rate_limited"
		case status >= 500:
			return "server"
		case status != 0:
			return "invalid_request"
		default:
			return "provider_http_rejected"
		}
	case ModelFailureContextCanceledV1:
		return "cancelled"
	case ModelFailureContextDeadlineV1:
		return "timeout"
	default:
		return "model_failure_unknown"
	}
}

func (e *ModelFailureDiagnosticV1) Error() string {
	// 能力合同的既有分类保留，消息只加固定的来源原因。
	switch e.Kind() {
	case ModelFailureCallbackUsageAccountingV1:
		return "model callback usage accounting mismatch"
	case ModelFailureCallbackUsageNegativeV1:
		return "model callback usage accounting: negative token count"
	case ModelFailureCallbackUsageTotalMismatchV1:
		return "model callback usage accounting: total does not equal prompt plus completion"
	case ModelFailureStreamUsageMissingV1:
		return "model stream required usage missing"
	case ModelFailureStreamStopMissingV1:
		return "model stream required stop missing"
	case ModelFailureStreamStopUndeclaredV1:
		return "model stream stop not declared"
	default:
		return e.ErrorClass()
	}
}

func (e *ModelFailureDiagnosticV1) IsRetryable() bool {
	if e == nil || !e.retryable {
		return false
	}
	k := e.Kind()
	s, _ := e.HTTPStatus()
	return k == ModelFailureProviderTransportV1 || k == ModelFailureProviderHTTPV1 && (s == 429 || s >= 500)
}

// Unwrap 仅重建已知安全的既有分类哨兵，保持能力不匹配和取消类型兼容。
// 不保留且不暴露任何调用方原始错误。
func (e *ModelFailureDiagnosticV1) Unwrap() error {
	switch e.Kind() {
	case ModelFailureCallbackUsageAccountingV1:
		return &ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: "invalid counts"}
	case ModelFailureCallbackUsageNegativeV1:
		return &ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: "negative token count"}
	case ModelFailureCallbackUsageTotalMismatchV1:
		return &ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: "total does not equal prompt plus completion"}
	case ModelFailureStreamUsageMissingV1:
		return &ProviderCapabilityMismatchError{Requirement: "streaming usage", Observed: "missing"}
	case ModelFailureStreamStopMissingV1:
		return &ProviderCapabilityMismatchError{Requirement: "finish reason", Observed: "missing"}
	case ModelFailureStreamStopUndeclaredV1:
		return &ProviderCapabilityMismatchError{Requirement: "declared finish reason", Observed: "not declared"}
	case ModelFailureContextCanceledV1:
		return context.Canceled
	case ModelFailureContextDeadlineV1:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

var _ ClassifiedError = (*ModelFailureDiagnosticV1)(nil)
