package agent

import (
	"context"
	"errors"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// safeModelFailureV1 只含已封闭分类及可重建的安全哨兵，不持有原始 Provider
// 错误。retryable 延续原本的可恢复状态语义，不是新一次请求的授权。
type safeModelFailureV1 struct {
	class              string
	retryable          bool
	diagnostic         *ports.ModelFailureDiagnosticV1
	send               *ports.ModelSendDiagnosticV1
	capability         *ports.ProviderCapabilityMismatchError
	canceled, deadline bool
}

func (f *safeModelFailureV1) ErrorClass() string { return f.class }
func (f *safeModelFailureV1) IsRetryable() bool  { return f.retryable }
func (f *safeModelFailureV1) Error() string {
	if f.diagnostic != nil {
		return f.diagnostic.Error()
	}
	if f.send != nil {
		return f.send.Error()
	}
	if f.class == contract.FailureProviderCapabilityMismatch && f.capability != nil {
		return f.capability.Error()
	}
	if f.class == contract.FailureAgent {
		return "model_failure_unknown"
	}
	return f.class
}
func (f *safeModelFailureV1) Unwrap() []error {
	var out []error
	if f.diagnostic != nil {
		copy := *f.diagnostic
		out = append(out, &copy)
	}
	if f.send != nil {
		copy := *f.send
		out = append(out, &copy)
	}
	if f.capability != nil {
		// errors.As 调用方只能修改独立副本，不能污染安全错误本身。
		copy := *f.capability
		out = append(out, &copy)
	}
	if f.canceled {
		out = append(out, context.Canceled)
	}
	if f.deadline {
		out = append(out, context.DeadlineExceeded)
	}
	return out
}

// knownModelFailureClassV1 接受既有 Provider/专项交付的精确闭合分类。
// 不允许前缀或任意 ErrorClass 文本进入持久化诊断。
func knownModelFailureClassV1(class string) bool {
	switch class {
	case "transport", "network", "invalid_request", "invalid_response", "auth", "server",
		contract.FailureRateLimited, contract.FailurePaymentRequired, contract.FailureProviderCapabilityMismatch, contract.FailureTimeout, contract.FailureCancelled, contract.FailureAgent:
		return true
	case "decision_delivery_physical_unconfirmed",
		"decision_delivery_context_canceled",
		"decision_delivery_context_deadline",
		"decision_delivery_event_after_done",
		"decision_delivery_event_invalid",
		"decision_delivery_text_limit",
		"decision_delivery_tool_unexpected",
		"decision_delivery_usage_missing",
		"decision_delivery_usage_duplicate",
		"decision_delivery_usage_nonpositive",
		"decision_delivery_usage_above_cap",
		"decision_delivery_usage_total_mismatch",
		"decision_delivery_stop_missing",
		"decision_delivery_stop_role_mismatch",
		"decision_delivery_stop_role_mismatch_max_tokens",
		"decision_delivery_stop_role_mismatch_stop_sequence",
		"decision_delivery_stop_role_mismatch_tool_use",
		"decision_delivery_stop_role_mismatch_pause_turn",
		"decision_delivery_stop_role_mismatch_refusal",
		"decision_delivery_stop_role_mismatch_model_context_window_exceeded",
		"decision_delivery_stop_role_mismatch_end_turn",
		"decision_delivery_stream_incomplete",
		"decision_delivery_text_utf8",
		"decision_delivery_redaction_changed",
		"decision_delivery_exact_credential_echo",
		"decision_delivery_root_content_bounds",
		"decision_delivery_root_json_invalid",
		"decision_delivery_root_shape_invalid",
		"decision_delivery_root_text_invalid",
		"decision_delivery_root_noncanonical",
		"decision_delivery_root_contract_rejected",
		"decision_delivery_writer_proposal_rejected",
		"decision_delivery_core_event_rejected",
		"decision_delivery_adapter_stream_unconfirmed":
		return true
	default:
		return false
	}
}

// safeCapabilityFailureV1 保留已知固定的原观察语义，但不透传任何未知
// Requirement 或 Observed（其中可能包含模型输出、自定义停止原因等）。
func safeCapabilityFailureV1(original *ports.ProviderCapabilityMismatchError) *ports.ProviderCapabilityMismatchError {
	if original == nil {
		return nil
	}
	switch original.Requirement {
	case "usage accounting":
		switch original.Observed {
		case "negative token count", "total does not equal prompt plus completion", "invalid counts":
			return &ports.ProviderCapabilityMismatchError{Requirement: "usage accounting", Observed: original.Observed}
		}
	case "streaming usage", "finish reason":
		if original.Observed == "missing" {
			return &ports.ProviderCapabilityMismatchError{Requirement: original.Requirement, Observed: "missing"}
		}
	case "declared finish reason":
		if original.Observed == "not declared" {
			return &ports.ProviderCapabilityMismatchError{Requirement: "declared finish reason", Observed: "not declared"}
		}
	}
	return &ports.ProviderCapabilityMismatchError{Requirement: "provider capability contract", Observed: "declared requirement not met"}
}

// safeModelFailureFromV1 提取可持久化错误，不调用原始 Error()。仅已知的
// 本地闭合类型、分类和 context 哨兵可重建；未知分类降为稳定 agent 兜底。
func safeModelFailureFromV1(err error) ports.ClassifiedError {
	// 仅 callModel 真实本地 capture 点构造此私有类型。不要让任意
	// 上游错误通过 As 声称自己是本地授权拒绝。
	if local, ok := err.(*requestScopeCaptureFailureV1); ok && local != nil {
		return local
	}
	f := &safeModelFailureV1{class: contract.FailureAgent, canceled: errors.Is(err, context.Canceled), deadline: errors.Is(err, context.DeadlineExceeded)}
	var classified ports.ClassifiedError
	hasClassified := errors.As(err, &classified)
	outerClass := ""
	if hasClassified {
		outerClass = classified.ErrorClass()
		f.retryable = classified.IsRetryable()
		// B283 的类型封闭且无原始 Cause。只在它是原分类 owner 时沿用，
		// 不让嵌套的类型覆盖外层 Provider 的原可恢复语义。
		if typed, ok := classified.(*ports.ModelFailureDiagnosticV1); ok && typed != nil {
			copy := *typed
			f.diagnostic = &copy
			f.class = copy.ErrorClass()
			f.retryable = copy.IsRetryable()
		} else if knownModelFailureClassV1(outerClass) {
			f.class = outerClass
		}
	}
	// HTTP 适配器把原生本地发送失败包装为 transport。只收窄其
	// 原因，不改外层旧 retryable，且不覆盖其他分类 owner。
	if f.diagnostic == nil && (!hasClassified || outerClass == "transport") {
		var local *ports.ModelSendDiagnosticV1
		if errors.As(err, &local) && local != nil {
			copy := *local
			f.send = &copy
			f.class = copy.ErrorClass()
		}
	}
	// 保留 errors.As 的已知能力不匹配类型，但只构造安全内容。
	if f.diagnostic == nil && f.send == nil {
		var mismatch *ports.ProviderCapabilityMismatchError
		if errors.As(err, &mismatch) {
			f.capability = safeCapabilityFailureV1(mismatch)
		}
	}
	return f
}

// requestScopeCaptureFailureV1 属于本地授权捕获（尚未调用 Provider），
// 与供应商失败分开。仅保留既有 errors.Is 本地哨兵身份，不公开原始
// Cause/Unwrap 或错误文本；retryable 延续原语义，不授权新请求。
type requestScopeCaptureFailureV1 struct {
	matches   func(error) bool
	retryable bool
}

func newRequestScopeCaptureFailureV1(err error) *requestScopeCaptureFailureV1 {
	var classified ports.ClassifiedError
	retry := errors.As(err, &classified) && classified.IsRetryable()
	return &requestScopeCaptureFailureV1{matches: func(target error) bool { return errors.Is(err, target) }, retryable: retry}
}
func (*requestScopeCaptureFailureV1) Error() string       { return "model_request_scope_unavailable" }
func (*requestScopeCaptureFailureV1) ErrorClass() string  { return "model_request_scope_unavailable" }
func (f *requestScopeCaptureFailureV1) IsRetryable() bool { return f != nil && f.retryable }
func (f *requestScopeCaptureFailureV1) Is(target error) bool {
	return f != nil && f.matches != nil && f.matches(target)
}

var _ ports.ClassifiedError = (*safeModelFailureV1)(nil)
var _ ports.ClassifiedError = (*requestScopeCaptureFailureV1)(nil)
