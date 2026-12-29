package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestTaskCoordinatorReviewWallOptionsB105(t *testing.T) {
	base := withTestProvider(config.Defaults())
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	base.Provider.Admission = config.ProviderAdmissionRequired
	base.Budget.MaxWallTime = "120s"
	base.Provider.RequestTimeout = "120s"
	legacy, err := taskCoordinatorBudgetV1(base)
	if err != nil || legacy.MaxWallSeconds != 20 {
		t.Fatal("original wall bound changed", legacy, err)
	}
	for _, seconds := range []int{20, 30, 120} {
		got, e := taskCoordinatorBudgetWithWallV1(base, seconds)
		want := legacy
		want.MaxWallSeconds = seconds
		if e != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("explicit bound changed other budget", seconds, got, e)
		}
	}
	for _, tc := range []struct {
		name          string
		wall, request string
		choice        int
	}{
		{"negative", "120s", "120s", -1},
		{"too-small", "120s", "120s", 19},
		{"too-large", "120s", "120s", 121},
		{"base-wall", "29s", "120s", 30},
		{"base-request", "120s", "29s", 30},
		{"fractional-cap", "29.999s", "120s", 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			cfg.Budget.MaxWallTime, cfg.Provider.RequestTimeout = tc.wall, tc.request
			if _, e := taskCoordinatorBudgetWithWallV1(cfg, tc.choice); e == nil {
				t.Fatal("invalid or widened wall bound")
			}
		})
	}
	narrower := base
	narrower.Provider.RequestTimeout = "17s"
	got, e := taskCoordinatorBudgetV1(narrower)
	if e != nil || got.MaxWallSeconds != 17 {
		t.Fatal("legacy smaller actual timeout changed", got, e)
	}
}

func TestTaskCoordinatorReviewOptionsHistoryB105(t *testing.T) {
	_, _, prior := taskCoordinatorSaveFixtureV1(t)
	r := prior.Source
	if _, e := normalizeTaskCoordinatorCandidateV1(prior); e != nil {
		t.Fatal("old historical candidate no longer accepted", e)
	}
	original, e := json.Marshal(r)
	if e != nil || bytes.Contains(original, []byte("requested_max_wall_seconds")) || bytes.Contains(original, []byte("preserve_reviewed_paths")) {
		t.Fatal("zero options altered legacy wire shape", e)
	}
	var legacy map[string]json.RawMessage
	if e = json.Unmarshal(original, &legacy); e != nil {
		t.Fatal(e)
	}
	legacy["review_digest"] = json.RawMessage(`""`)
	want, e := canonicaljson.Fingerprint("yifold.task-builder-coordinator.review.v1", legacy)
	if e != nil || want != r.ReviewDigest {
		t.Fatal("legacy digest differs from old object shape", e)
	}
	if taskCoordinatorInstructionsForV1(false) != taskCoordinatorInstructionsV1 || !strings.HasPrefix(taskCoordinatorInstructionsForV1(true), taskCoordinatorInstructionsV1+"\n") {
		t.Fatal("legacy instruction changed")
	}
	reseal := func(v TaskBuilderCoordinatorCandidateV1) TaskBuilderCoordinatorCandidateV1 {
		t.Helper()
		var err error
		v.Source.ReviewDigest, err = taskCoordinatorReviewDigestV1(v.Source)
		if err != nil {
			t.Fatal(err)
		}
		v.CandidateDigest, err = taskCoordinatorCandidateDigestV1(v)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	explicit := prior
	explicit.Source.RequestedMaxWallSeconds = 30
	explicit.Source.PreserveReviewedPaths = true
	explicit.Source.Instructions = taskCoordinatorInstructionsForV1(true)
	explicit = reseal(explicit)
	if explicit.Source.ReviewDigest == prior.Source.ReviewDigest || explicit.CandidateDigest == prior.CandidateDigest || taskCoordinatorClaimOfV1(explicit.Source) == taskCoordinatorClaimOfV1(prior.Source) {
		t.Fatal("explicit review not bound to original receipt identity")
	}
	// Shape-only historical normalization is not authority. This re-sealed
	// synthetic candidate has no corresponding original physical send receipt.
	if _, e = normalizeTaskCoordinatorCandidateV1(explicit); e != nil {
		t.Fatal("new exact option shape", e)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*TaskBuilderCoordinatorReviewV1)
	}{
		{"wrong-wall", func(v *TaskBuilderCoordinatorReviewV1) { v.Budget.MaxWallSeconds = 31 }},
		{"over-cap", func(v *TaskBuilderCoordinatorReviewV1) {
			v.Budget.MaxWallSeconds = 121
			v.RequestedMaxWallSeconds = 121
		}},
		{"under-cap", func(v *TaskBuilderCoordinatorReviewV1) { v.Budget.MaxWallSeconds = 19; v.RequestedMaxWallSeconds = 19 }},
		{"wrong-instructions", func(v *TaskBuilderCoordinatorReviewV1) { v.Instructions = taskCoordinatorInstructionsV1 }},
		{"missing-path-consent", func(v *TaskBuilderCoordinatorReviewV1) { v.PreserveReviewedPaths = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := explicit
			tc.mutate(&v.Source)
			v = reseal(v)
			if _, e := normalizeTaskCoordinatorCandidateV1(v); e == nil {
				t.Fatal("wrong option envelope accepted")
			}
		})
	}
	if _, e := normalizeTaskCoordinatorCandidateV1(prior); e != nil {
		t.Fatal("original historical envelope changed", e)
	}
}

func TestTaskCoordinatorWallStreamBoundaryB105(t *testing.T) {
	for _, tc := range []struct {
		name          string
		inner, caller time.Duration
	}{
		{"legacy", 0, 90 * time.Second},
		{"explicit", 30 * time.Second, 90 * time.Second},
		{"caller-earlier", 90 * time.Second, 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancel := context.WithTimeout(t.Context(), tc.caller)
			defer cancel()
			id := domain.NewAttemptID()
			ctx := ports.WithModelAttempt(parent, ports.ModelAttempt{ID: id, RemainingOutput: 4})
			instructions := taskCoordinatorInstructionsForV1(tc.inner != 0)
			r := TaskBuilderCoordinatorReviewV1{AttemptID: id, Model: "fixture", Instructions: instructions, Intent: "Selected exact local path text: a.txt", Budget: TaskBuilderCoordinatorBudgetV1{MaxRequests: 1, MaxInputTokens: 10, MaxPromptTokens: 8, MaxOutputTokens: 4}}
			calls := 0
			p := &taskCoordinatorProviderV1{review: r, guard: func(context.Context) error { return nil }, next: taskCoordinatorTestProviderV1(func(c context.Context, q ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				calls++
				deadline, ok := c.Deadline()
				want := tc.inner
				if want == 0 {
					want = 20 * time.Second
				}
				want = min(want, tc.caller)
				remaining := time.Until(deadline)
				if !ok || remaining > want || remaining < want-time.Second || q.Messages[0].Content != instructions || q.Messages[1].Content != r.Intent || len(q.Tools) != 0 {
					t.Fatal("actual stream bound or exact wire changed", remaining, want)
				}
				if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "fixture"}); e != nil {
					return e
				}
				u := ports.Usage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}
				if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &u}); e != nil {
					return e
				}
				return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
			})}
			drafter := providerBuilderDrafter{provider: p, model: r.Model, instructions: r.Instructions}
			invoke := func() ([]byte, error) {
				if tc.inner == 0 {
					return drafter.DraftWorkflow(ctx, r.Intent)
				}
				return drafter.draftWorkflowWithin(ctx, r.Intent, tc.inner)
			}
			if b, e := invoke(); e != nil || string(b) != "fixture" || calls != 1 {
				t.Fatal("one exact synthetic stream", e, calls)
			}
			if _, e := invoke(); e == nil || calls != 1 {
				t.Fatal("same attempt reissued", e, calls)
			}
		})
	}
	elapsed, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if e := taskCoordinatorUnconfirmedV1(elapsed); !errors.Is(e, ErrTaskBuilderCoordinatorDeadlineV1) || !errors.Is(e, ErrTaskBuilderCoordinatorUnconfirmedV1) {
		t.Fatal("actual elapsed context not typed", e)
	}
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	if e := taskCoordinatorUnconfirmedV1(cancelled); errors.Is(e, ErrTaskBuilderCoordinatorDeadlineV1) || !errors.Is(e, ErrTaskBuilderCoordinatorUnconfirmedV1) {
		t.Fatal("cancellation misclassified as deadline", e)
	}
	if e := taskCoordinatorUnconfirmedV1(t.Context()); errors.Is(e, ErrTaskBuilderCoordinatorDeadlineV1) || !errors.Is(e, ErrTaskBuilderCoordinatorUnconfirmedV1) {
		t.Fatal("unknown misclassified as deadline", e)
	}
}
