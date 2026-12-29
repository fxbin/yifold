package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/ports"
)

func b106DiagnosticReview() TaskBuilderCoordinatorReviewV1 {
	return TaskBuilderCoordinatorReviewV1{Budget: TaskBuilderCoordinatorBudgetV1{
		MaxInputTokens: 100, MaxPromptTokens: 90, MaxOutputTokens: 40,
	}}
}

type b106DiagnosticProviderError struct{ class string }

func (e b106DiagnosticProviderError) Error() string {
	return "private-response-credential@example.invalid"
}
func (e b106DiagnosticProviderError) ErrorClass() string { return e.class }
func (e b106DiagnosticProviderError) IsRetryable() bool  { return true }

func TestTaskCoordinatorDiagnosticB106ObservedFailure(t *testing.T) {
	usage := ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30}}
	invalidUsage := ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 91, CompletionTokens: 1, TotalTokens: 92}}
	text := ports.ModelEvent{Kind: ports.TextDelta, Text: "private-response-body"}
	done := ports.ModelEvent{Kind: ports.Done, StopReason: "stop"}
	for _, tt := range []struct {
		name                            string
		events                          []ports.ModelEvent
		err                             error
		reason, stop                    string
		done, used, validated, complete bool
		bytes                           int64
		overflow                        bool
	}{
		{name: "observed-length", events: []ports.ModelEvent{text, usage, {Kind: ports.Done, StopReason: "length"}}, err: ErrTaskConflict, reason: "stop_length", stop: "length", done: true, used: true, validated: true, bytes: 21},
		{name: "complete-no-usage", events: []ports.ModelEvent{text, done}, reason: "usage_not_observed", stop: "stop", done: true, complete: true, bytes: 21},
		{name: "adapter-rejects-after-done", events: []ports.ModelEvent{text, done}, err: b106DiagnosticProviderError{"invalid_response"}, reason: "invalid_response", stop: "stop", done: true, bytes: 21},
		{name: "incomplete-no-usage", events: []ports.ModelEvent{text}, err: b106DiagnosticProviderError{"transport"}, reason: "transport", bytes: 21},
		{name: "no-done", events: []ports.ModelEvent{text, usage}, reason: "stream_incomplete", used: true, validated: true, complete: true, bytes: 21},
		{name: "invalid-usage", events: []ports.ModelEvent{invalidUsage}, err: ErrTaskConflict, reason: "invalid_usage", used: true},
		{name: "duplicate-usage", events: []ports.ModelEvent{usage, usage}, err: ErrTaskConflict, reason: "invalid_usage", used: true},
		{name: "arbitrary-stop", events: []ports.ModelEvent{{Kind: ports.Done, StopReason: "private-reason-token"}}, err: ErrTaskConflict, reason: "stop_not_accepted", stop: "other", done: true},
		{name: "empty", events: []ports.ModelEvent{usage, done}, reason: "empty_text", stop: "stop", done: true, used: true, validated: true, complete: true},
		{name: "overflow", events: []ports.ModelEvent{{Kind: ports.TextDelta, Text: strings.Repeat("x", workflow.BuilderProposalLimit+1)}}, err: ErrTaskConflict, reason: "text_limit", bytes: workflow.BuilderProposalLimit, overflow: true},
		{name: "tool", events: []ports.ModelEvent{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{Name: "private-tool"}}}, err: ErrTaskConflict, reason: "unexpected_event"},
		{name: "unrecognized-error", err: b106DiagnosticProviderError{"private-unknown-class"}, reason: "unknown"},
		{name: "rate-limited", err: b106DiagnosticProviderError{"rate_limited"}, reason: "provider_rejected"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := taskCoordinatorDiagnosticV1{review: b106DiagnosticReview()}
			d.enter()
			for _, e := range tt.events {
				d.observe(e)
			}
			d.streamFinished(t.Context(), tt.err)
			actual := d.failure(t.Context(), "stream", "")
			o := actual.Observation
			if !validTaskCoordinatorFailureObservationV1(o, d.review) || o.Stage != "stream" || o.Reason != tt.reason || o.StopReason != tt.stop || !o.StreamEntered ||
				o.DoneObserved != tt.done || o.UsageObserved != tt.used || (o.Usage != nil) != tt.validated || o.StreamCompleted != tt.complete ||
				o.TextBytes != tt.bytes || o.TextOverflow != tt.overflow || o.ContextDeadline || actual.OuterDeadline {
				t.Fatalf("unexpected sanitized observation: %+v", o)
			}
			if !errors.Is(actual, ErrTaskBuilderCoordinatorUnconfirmedV1) || errors.Is(actual, ErrTaskBuilderCoordinatorDeadlineV1) {
				t.Fatalf("original unknown contract lost")
			}
			body, e := json.Marshal(o)
			if e != nil || strings.Contains(string(body), "private-") || strings.Contains(actual.Error(), "private-") {
				t.Fatal("diagnostic exposed payload")
			}
		})
	}
}

func TestTaskCoordinatorDiagnosticB106DeadlinesAndPhases(t *testing.T) {
	d := taskCoordinatorDiagnosticV1{review: b106DiagnosticReview()}
	d.enter()
	child, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	d.streamFinished(child, child.Err())
	e := d.failure(t.Context(), "stream", "")
	if e.Observation.Reason != "context_deadline" || !e.Observation.ContextDeadline || e.OuterDeadline || errors.Is(e, ErrTaskBuilderCoordinatorDeadlineV1) {
		t.Fatalf("child context mislabeled outer deadline: %+v", e.Observation)
	}
	e = d.failure(child, "stream", "")
	if !e.OuterDeadline || !errors.Is(e, ErrTaskBuilderCoordinatorDeadlineV1) || !errors.Is(e, ErrTaskBuilderCoordinatorUnconfirmedV1) {
		t.Fatal("actual outer deadline lost")
	}
	// A typed network timeout is not evidence the local context expired.
	d = taskCoordinatorDiagnosticV1{review: b106DiagnosticReview()}
	d.enter()
	d.streamFinished(t.Context(), b106DiagnosticProviderError{"transport"})
	if o := d.failure(t.Context(), "stream", "").Observation; o.ContextDeadline || o.Reason != "transport" {
		t.Fatalf("%+v", o)
	}
	// Later stages require the actual successful complete collector facts, not a guessed candidate.
	d = taskCoordinatorDiagnosticV1{review: b106DiagnosticReview()}
	d.enter()
	d.observe(ports.ModelEvent{Kind: ports.TextDelta, Text: "{}"})
	d.observe(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}})
	d.observe(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
	d.streamFinished(t.Context(), nil)
	for _, p := range []struct{ stage, reason string }{{"graph", "candidate_validation_failed"}, {"graph", "invalid_graph"}, {"seal", "candidate_seal_failed"}, {"record", "candidate_record_failed"}, {"guard", "guard_rejected"}} {
		o := d.failure(t.Context(), p.stage, p.reason).Observation
		if o.Stage != p.stage || o.Reason != p.reason || !o.DoneObserved || !o.StreamCompleted || o.Usage == nil || o.TextBytes != 2 {
			t.Fatalf("%+v", o)
		}
	}
}

func TestTaskCoordinatorDiagnosticB106StrictColdShape(t *testing.T) {
	r := b106DiagnosticReview()
	baseline := TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "transport", StreamEntered: true}
	if !validTaskCoordinatorFailureObservationV1(baseline, r) {
		t.Fatal("baseline")
	}
	for _, tt := range []struct {
		name   string
		change func(*TaskBuilderCoordinatorFailureObservationV1)
	}{
		{"raw-stage", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.Stage = "private" }},
		{"raw-reason", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.Reason = "secret" }},
		{"raw-stop", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.DoneObserved = true; v.StopReason = "unknown" }},
		{"missing-done", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.StopReason = "length" }},
		{"over-bytes", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.TextBytes = workflow.BuilderProposalLimit + 1 }},
		{"negative-bytes", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.TextBytes = -1 }},
		{"overflow-unsaturated", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.TextOverflow = true }},
		{"unentered-stream", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.StreamEntered = false; v.StreamCompleted = true }},
		{"false-missing-usage", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.Reason = "usage_not_observed" }},
		{"false-deadline", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.Reason = "context_deadline" }},
		{"invalid-counts", func(v *TaskBuilderCoordinatorFailureObservationV1) {
			v.UsageObserved = true
			v.Usage = &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 3}
		}},
		{"over-cap", func(v *TaskBuilderCoordinatorFailureObservationV1) {
			v.UsageObserved = true
			v.Usage = &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 91, CompletionTokens: 1, TotalTokens: 92}
		}},
		{"unobserved-counts", func(v *TaskBuilderCoordinatorFailureObservationV1) {
			v.Usage = &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}
		}},
		{"incomplete-graph", func(v *TaskBuilderCoordinatorFailureObservationV1) { v.Stage = "graph"; v.Reason = "invalid_graph" }},
		{"false-length", func(v *TaskBuilderCoordinatorFailureObservationV1) {
			v.Reason = "stop_length"
			v.DoneObserved = true
			v.StopReason = "stop"
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := baseline
			tt.change(&v)
			if validTaskCoordinatorFailureObservationV1(v, r) {
				t.Fatalf("invalid shape accepted: %+v", v)
			}
		})
	}
}

func TestTaskCoordinatorDiagnosticB106SafeObservation(t *testing.T) {
	u := &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3}
	e := &TaskBuilderCoordinatorFailureErrorV1{Observation: TaskBuilderCoordinatorFailureObservationV1{
		Stage: "stream", Reason: "transport", StreamEntered: true, UsageObserved: true, Usage: u,
	}}
	v, ok := e.SafeObservation()
	if !ok || v.Usage == nil || v.Usage == u {
		t.Fatal("not a safe numeric copy")
	}
	v.Usage.PromptTokens = 42
	if u.PromptTokens != 1 {
		t.Fatal("shared mutable count")
	}
	e.Observation.Reason = "private-secret-unknown"
	if _, ok := e.SafeObservation(); ok {
		t.Fatal("arbitrary reason exposed")
	}
	e.Observation.Reason = "transport"
	e.OuterDeadline = true
	if _, ok := e.SafeObservation(); ok {
		t.Fatal("invented outer deadline exposed")
	}
	e.Observation.ContextDeadline = true
	if _, ok := e.SafeObservation(); !ok {
		t.Fatal("actual outer deadline rejected")
	}
	if _, ok := (*TaskBuilderCoordinatorFailureErrorV1)(nil).SafeObservation(); ok {
		t.Fatal("nil")
	}
}
