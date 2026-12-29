// 一次原 Coordinator 尝试的有界、无正文失败观测；不代表远端结果或新授权。
package app

import (
	"context"
	"errors"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/ports"
)

// TaskBuilderCoordinatorUsageObservationV1 仅保留已核对的提供方计数，不估算用量。
type TaskBuilderCoordinatorUsageObservationV1 struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// TaskBuilderCoordinatorFailureObservationV1 是本地一次观测，不是响应或计费证明。
// StreamEntered 指已调用 Provider.Stream；StreamCompleted 指该调用返回 nil，
// 不等同于已接收有效候选。DoneObserved 仅指端口实际传递了 Done。
type TaskBuilderCoordinatorFailureObservationV1 struct {
	Stage           string                                    `json:"stage"`
	Reason          string                                    `json:"reason"`
	StreamEntered   bool                                      `json:"stream_entered"`
	StreamCompleted bool                                      `json:"stream_completed"`
	DoneObserved    bool                                      `json:"done_observed"`
	UsageObserved   bool                                      `json:"usage_observed"`
	ContextDeadline bool                                      `json:"context_deadline"`
	TextBytes       int64                                     `json:"text_bytes"`
	TextOverflow    bool                                      `json:"text_overflow"`
	StopReason      string                                    `json:"stop_reason"`
	ProposalIssue   string                                    `json:"proposal_issue,omitempty"`
	Usage           *TaskBuilderCoordinatorUsageObservationV1 `json:"usage,omitempty"`
}

// TaskBuilderCoordinatorFailureErrorV1 不保留底层错误或其正文；仍是原一次未知。
type TaskBuilderCoordinatorFailureErrorV1 struct {
	Observation              TaskBuilderCoordinatorFailureObservationV1
	OuterDeadline            bool
	strictFourNodeSchema     bool
	fixedTopologyText        bool
	requestedMaxOutputTokens int
	reviewedMaxOutputTokens  int
}

func (e *TaskBuilderCoordinatorFailureErrorV1) Error() string {
	return e.Unwrap().Error()
}

func (e *TaskBuilderCoordinatorFailureErrorV1) Unwrap() error {
	if e != nil && e.OuterDeadline {
		return ErrTaskBuilderCoordinatorDeadlineV1
	}
	return ErrTaskBuilderCoordinatorUnconfirmedV1
}

// SafeObservation returns a bounded copy for the CLI. Storage also checks the
// exact original reviewed budget, which may be smaller than these maxima.
func (e *TaskBuilderCoordinatorFailureErrorV1) SafeObservation() (TaskBuilderCoordinatorFailureObservationV1, bool) {
	if e == nil || e.OuterDeadline && !e.Observation.ContextDeadline {
		return TaskBuilderCoordinatorFailureObservationV1{}, false
	}
	output := e.reviewedMaxOutputTokens
	if output == 0 && e.requestedMaxOutputTokens == 0 {
		// 外部构造的旧错误没有原审阅额度，不能借新扩展额度显示计数。
		output = taskCoordinatorLegacyOutputCapV1
	}
	maximum := TaskBuilderCoordinatorReviewV1{StrictFourNodeSchema: e.strictFourNodeSchema, FixedTopologyText: e.fixedTopologyText, RequestedMaxOutputTokens: e.requestedMaxOutputTokens, Budget: TaskBuilderCoordinatorBudgetV1{
		MaxInputTokens: 24000, MaxPromptTokens: 24000, MaxOutputTokens: output,
	}}
	v := e.Observation
	if !validTaskCoordinatorFailureObservationV1(v, maximum) {
		return TaskBuilderCoordinatorFailureObservationV1{}, false
	}
	if v.Usage != nil {
		copy := *v.Usage
		v.Usage = &copy
	}
	return v, true
}

func taskCoordinatorDiagnosticStopV1(reason string) string {
	// 不存储任意提供方字符串，包括未识别的结束原因。
	if len(reason) > 32 {
		return "other"
	}
	switch strings.ToLower(reason) {
	case "", "stop", "end_turn", "completed", "length", "max_tokens", "content_filter", "tool_calls":
		return strings.ToLower(reason)
	default:
		return "other"
	}
}

func taskCoordinatorDiagnosticUsageValidV1(u *TaskBuilderCoordinatorUsageObservationV1, r TaskBuilderCoordinatorReviewV1) bool {
	return u != nil && u.PromptTokens > 0 && u.PromptTokens <= r.Budget.MaxInputTokens &&
		u.PromptTokens <= r.Budget.MaxPromptTokens && u.CompletionTokens > 0 &&
		u.CompletionTokens <= r.Budget.MaxOutputTokens && u.TotalTokens > u.PromptTokens &&
		u.TotalTokens-u.PromptTokens == u.CompletionTokens
}

// validTaskCoordinatorFailureObservationV1 限制持久化与回读的固定词表及原审阅计数。
func validTaskCoordinatorFailureObservationV1(v TaskBuilderCoordinatorFailureObservationV1, r TaskBuilderCoordinatorReviewV1) bool {
	if !taskCoordinatorHistoricalOutputValidV1(r.RequestedMaxOutputTokens, r.Budget.MaxOutputTokens) || !taskCoordinatorTopologyModesValidV1(r.StrictFourNodeSchema, r.FixedTopologyText) {
		return false
	}
	if v.ProposalIssue != "" && (v.Stage != "graph" || v.Reason != "candidate_validation_failed" ||
		!workflow.ValidBuilderProposalIssue(v.ProposalIssue) && !(r.StrictFourNodeSchema && v.ProposalIssue == taskCoordinatorStrictProposalIssueV1) &&
			!(r.FixedTopologyText && workflow.ValidFixedReadOnlyTeamTextIssue(v.ProposalIssue))) {
		return false
	}
	if v.TextBytes < 0 || v.TextBytes > workflow.BuilderProposalLimit ||
		v.TextOverflow && v.TextBytes != workflow.BuilderProposalLimit ||
		!v.StreamEntered && (v.StreamCompleted || v.DoneObserved || v.UsageObserved || v.TextBytes != 0 || v.TextOverflow) ||
		!v.DoneObserved && v.StopReason != "" || v.StopReason != taskCoordinatorDiagnosticStopV1(v.StopReason) ||
		v.Usage != nil && (!v.UsageObserved || !taskCoordinatorDiagnosticUsageValidV1(v.Usage, r)) {
		return false
	}
	switch v.Stage {
	case "provider_setup":
		if v.StreamEntered {
			return false
		}
	case "stream", "guard":
	case "graph", "seal", "record":
		if !v.StreamCompleted || !v.DoneObserved || !builderDraftCompleted(v.StopReason) ||
			v.Usage == nil || v.TextBytes == 0 || v.TextOverflow {
			return false
		}
	default:
		return false
	}
	switch v.Reason {
	case "context_deadline":
		return v.ContextDeadline
	case "context_cancelled", "unknown":
		return true
	case "provider_setup_failed":
		return v.Stage == "provider_setup"
	case "guard_rejected":
		return v.Stage == "guard" || v.Stage == "stream"
	case "unexpected_event", "transport", "invalid_response", "provider_rejected":
		return v.Stage == "stream" && v.StreamEntered
	case "invalid_usage":
		return v.Stage == "stream" && v.UsageObserved && v.Usage == nil
	case "usage_not_observed":
		return v.Stage == "stream" && v.StreamCompleted && v.DoneObserved && !v.UsageObserved
	case "text_limit":
		return v.Stage == "stream" && v.TextOverflow
	case "stop_length":
		return v.Stage == "stream" && v.DoneObserved && (v.StopReason == "length" || v.StopReason == "max_tokens")
	case "stop_not_accepted":
		return v.Stage == "stream" && v.DoneObserved && !builderDraftCompleted(v.StopReason) &&
			v.StopReason != "length" && v.StopReason != "max_tokens"
	case "stream_incomplete":
		return v.Stage == "stream" && v.StreamCompleted && !v.DoneObserved
	case "empty_text":
		return v.Stage == "stream" && v.StreamCompleted && v.DoneObserved && v.TextBytes == 0
	case "candidate_validation_failed", "invalid_graph":
		return v.Stage == "graph"
	case "candidate_seal_failed":
		return v.Stage == "seal"
	case "candidate_record_failed":
		return v.Stage == "record"
	default:
		return false
	}
}

// taskCoordinatorDiagnosticV1 借用原一次同步流；只观察事件，不改变验收或发送。
type taskCoordinatorDiagnosticV1 struct {
	review        TaskBuilderCoordinatorReviewV1
	observation   TaskBuilderCoordinatorFailureObservationV1
	firstReason   string
	proposalIssue string
}

func (d *taskCoordinatorDiagnosticV1) reject(reason string) {
	if d.firstReason == "" {
		d.firstReason = reason
	}
}

func (d *taskCoordinatorDiagnosticV1) enter() {
	d.observation.StreamEntered = true
}

func (d *taskCoordinatorDiagnosticV1) observe(ev ports.ModelEvent) {
	o := &d.observation
	if len(ev.ProtocolBlocks) != 0 || ev.Kind == ports.ToolCallEvent || ev.ToolCall != nil {
		d.reject("unexpected_event")
	}
	switch ev.Kind {
	case ports.UsageEvent:
		prior := o.UsageObserved
		o.UsageObserved = true
		if prior || ev.Usage == nil {
			o.Usage = nil
			d.reject("invalid_usage")
			return
		}
		u := &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: ev.Usage.PromptTokens, CompletionTokens: ev.Usage.CompletionTokens, TotalTokens: ev.Usage.TotalTokens}
		if !taskCoordinatorDiagnosticUsageValidV1(u, d.review) {
			d.reject("invalid_usage")
			return
		}
		o.Usage = u
	case ports.TextDelta:
		if int64(len(ev.Text)) > workflow.BuilderProposalLimit-o.TextBytes {
			o.TextBytes = workflow.BuilderProposalLimit
			o.TextOverflow = true
			if !o.DoneObserved {
				d.reject("text_limit")
			}
		} else {
			o.TextBytes += int64(len(ev.Text))
		}
		if o.DoneObserved {
			d.reject("unexpected_event")
		}
	case ports.Done:
		if o.DoneObserved {
			d.reject("unexpected_event")
			return
		}
		o.DoneObserved = true
		o.StopReason = taskCoordinatorDiagnosticStopV1(ev.StopReason)
		if !builderDraftCompleted(ev.StopReason) {
			if o.StopReason == "length" || o.StopReason == "max_tokens" {
				d.reject("stop_length")
			} else {
				d.reject("stop_not_accepted")
			}
		}
	default:
		d.reject("unexpected_event")
	}
}

// streamFinished 只能在实际流返回后、取消流上下文之前调用。
func (d *taskCoordinatorDiagnosticV1) streamFinished(ctx context.Context, err error) {
	o := &d.observation
	o.StreamCompleted = err == nil
	if ctx != nil && ctx.Err() == context.DeadlineExceeded {
		o.ContextDeadline = true
	}
	if d.firstReason != "" {
		return
	}
	if o.ContextDeadline {
		d.reject("context_deadline")
		return
	}
	if ctx != nil && ctx.Err() == context.Canceled {
		d.reject("context_cancelled")
		return
	}
	if err != nil {
		var classified ports.ClassifiedError
		if errors.As(err, &classified) {
			switch classified.ErrorClass() {
			case "transport":
				d.reject("transport")
			case "invalid_response", "provider_capability_mismatch":
				d.reject("invalid_response")
			case "auth", "payment_required", "rate_limited", "server", "invalid_request":
				d.reject("provider_rejected")
			default:
				d.reject("unknown")
			}
		} else {
			d.reject("unknown")
		}
		return
	}
	if !o.DoneObserved {
		d.reject("stream_incomplete")
	} else if !o.UsageObserved {
		d.reject("usage_not_observed")
	} else if o.TextBytes == 0 {
		d.reject("empty_text")
	}
}

func (d *taskCoordinatorDiagnosticV1) failure(ctx context.Context, stage, reason string) *TaskBuilderCoordinatorFailureErrorV1 {
	v := d.observation
	v.Stage, v.Reason = stage, reason
	if stage == "graph" && reason == "candidate_validation_failed" {
		v.ProposalIssue = d.proposalIssue
	}
	deadline := ctx != nil && ctx.Err() == context.DeadlineExceeded
	v.ContextDeadline = v.ContextDeadline || deadline
	if v.Reason == "" {
		switch {
		case stage == "stream" && d.firstReason != "":
			v.Reason = d.firstReason
		case v.ContextDeadline:
			v.Reason = "context_deadline"
		case ctx != nil && ctx.Err() == context.Canceled:
			v.Reason = "context_cancelled"
		default:
			v.Reason = "unknown"
		}
	}
	if !validTaskCoordinatorFailureObservationV1(v, d.review) {
		// 若内部观察不自洽，不把任意数据发布为可核事实。
		v = TaskBuilderCoordinatorFailureObservationV1{}
	}
	return &TaskBuilderCoordinatorFailureErrorV1{Observation: v, OuterDeadline: deadline, strictFourNodeSchema: d.review.StrictFourNodeSchema, fixedTopologyText: d.review.FixedTopologyText,
		requestedMaxOutputTokens: d.review.RequestedMaxOutputTokens, reviewedMaxOutputTokens: d.review.Budget.MaxOutputTokens}
}
