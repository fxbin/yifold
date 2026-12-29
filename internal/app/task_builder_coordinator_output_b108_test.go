package app

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestTaskCoordinatorOutputCapB108(t *testing.T) {
	base := config.Defaults()
	base.Budget.MaxOutputTokens = 16384
	declared := contract.ProviderCapabilityCard{MaxOutputTokens: 16384, ContextWindowTokens: 65536}
	integer := func(n int) *int { return &n }
	for _, tt := range []struct {
		name                                  string
		base, card, window, prompt, requested int
		generation                            *int
		toolChoice                            string
		want                                  int
	}{
		{"legacy", 16384, 16384, 65536, 24000, 0, nil, "", 4000},
		{"legacy-unknown-limits", 16384, 0, 0, 24000, 0, nil, "", 4000},
		{"legacy-base-smaller", 3999, 16384, 65536, 24000, 0, nil, "", 3999},
		{"legacy-card-smaller", 16384, 3000, 65536, 24000, 0, nil, "", 3000},
		{"legacy-generation-smaller", 16384, 16384, 65536, 24000, 0, integer(2500), "auto", 2500},
		{"legacy-individual-window-unchanged", 16384, 16384, 24000, 24000, 0, nil, "", 4000},
		{"explicit-minimum", 16384, 16384, 65536, 24000, 4000, nil, "", 4000},
		{"explicit-middle", 16384, 16384, 65536, 24000, 8192, integer(12000), "none", 8192},
		{"explicit-maximum", 16384, 16384, 65536, 24000, 16384, integer(16384), "", 16384},
		{"explicit-exact-context", 16384, 16384, 40384, 24000, 16384, nil, "", 16384},
		{"explicit-context-one-short", 16384, 16384, 40383, 24000, 16384, nil, "", 0},
		{"explicit-unknown-context", 16384, 16384, 0, 24000, 16384, nil, "", 0},
		{"explicit-unknown-output", 16384, 0, 65536, 24000, 16384, nil, "", 0},
		{"explicit-base-short", 16383, 16384, 65536, 24000, 16384, nil, "", 0},
		{"explicit-card-short", 16384, 16383, 65536, 24000, 16384, nil, "", 0},
		{"explicit-generation-short", 16384, 16384, 65536, 24000, 16384, integer(16383), "auto", 0},
		{"explicit-out-of-range-small", 16384, 16384, 65536, 24000, 3999, nil, "", 0},
		{"explicit-out-of-range-large", 20000, 20000, 65536, 24000, 16385, nil, "", 0},
		{"explicit-negative", 16384, 16384, 65536, 24000, -1, nil, "", 0},
		{"explicit-overflow-proof", 16384, 16384, math.MaxInt, math.MaxInt, 16384, nil, "", 0},
		{"forbidden-tool-choice", 16384, 16384, 65536, 24000, 16384, integer(16384), "required", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base
			cfg.Budget.MaxOutputTokens = tt.base
			cfg.Provider.Generation = nil
			if tt.generation != nil || tt.toolChoice != "" {
				cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: tt.generation, ToolChoice: tt.toolChoice}
			}
			c := declared
			c.MaxOutputTokens = tt.card
			c.ContextWindowTokens = tt.window
			got, e := taskCoordinatorOutputCapV1(cfg, c, tt.prompt, tt.requested)
			if tt.want == 0 {
				if e == nil || got != 0 {
					t.Fatalf("unreviewed output accepted: %d %v", got, e)
				}
			} else if e != nil || got != tt.want {
				t.Fatalf("wrong exact reviewed cap %d want %d: %v", got, tt.want, e)
			}
		})
	}
}

func TestTaskCoordinatorHistoricalOutputB108(t *testing.T) {
	for _, tt := range []struct {
		requested, actual int
		want              bool
	}{
		{0, 1, true}, {0, 4000, true}, {0, 0, false}, {0, 4001, false},
		{3999, 3999, false}, {4000, 4000, true}, {4000, 3999, false},
		{8192, 8192, true}, {8192, 4000, false}, {8192, 8193, false},
		{16384, 16384, true}, {16385, 16385, false}, {-1, -1, false},
	} {
		if got := taskCoordinatorHistoricalOutputValidV1(tt.requested, tt.actual); got != tt.want {
			t.Fatalf("historical requested=%d actual=%d got=%v", tt.requested, tt.actual, got)
		}
	}
}

func TestTaskCoordinatorOutputCostB108(t *testing.T) {
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.Admission = config.ProviderAdmissionRequired
	cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true, ContextWindowTokens: 65536, MaxOutputTokens: 16384}
	cap := 16384
	cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: &cap}
	cfg.Budget.MaxInputTokens = 10000
	cfg.Context.MaxPromptTokens = 8000
	cfg.Budget.MaxOutputTokens = 16384
	cfg.Budget.MaxWallTime = "120s"
	cfg.Provider.RequestTimeout = "120s"
	cfg.Pricing.InputTokenUSD = .000001
	cfg.Pricing.OutputTokenUSD = .000002
	cfg.Budget.MaxCostUSD = .042768
	legacy, e := taskCoordinatorBudgetWithWallV1(cfg, 60)
	if e != nil || legacy.MaxOutputTokens != 4000 {
		t.Fatal("legacy cap", legacy, e)
	}
	explicit, e := taskCoordinatorBudgetWithOptionsV1(cfg, 60, 16384)
	want := legacy
	want.MaxOutputTokens = 16384
	if e != nil || !reflect.DeepEqual(explicit, want) {
		t.Fatal("exact explicit cap and full cost", explicit, e)
	}
	// Full input+expanded output at decimal configured price exactly fits;
	// reducing one tiny unit must reject, not shrink the reviewed output.
	cfg.Budget.MaxCostUSD = .0427679
	if _, e = taskCoordinatorBudgetWithOptionsV1(cfg, 60, 16384); e == nil {
		t.Fatal("expanded cost exceeds original budget")
	}
	if _, e = taskCoordinatorBudgetWithWallV1(cfg, 60); e != nil {
		t.Fatal("legacy cost erroneously widened", e)
	}
	cfg.Pricing.OutputTokenUSD = 0
	if _, e = taskCoordinatorBudgetWithOptionsV1(cfg, 60, 16384); e == nil {
		t.Fatal("missing priced output rate")
	}
	cfg.Budget.MaxCostUSD = 0
	if v, e := taskCoordinatorBudgetWithOptionsV1(cfg, 60, 16384); e != nil || v.MaxOutputTokens != 16384 {
		t.Fatal("existing zero cost budget semantics changed", e)
	}
}

func TestTaskCoordinatorOutputHistoricalReceiptB108(t *testing.T) {
	scope, _, prior := taskCoordinatorSaveFixtureV1(t)
	if _, e := normalizeTaskCoordinatorCandidateV1(prior); e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(prior.Source)
	if e != nil || bytes.Contains(raw, []byte("requested_max_output_tokens")) {
		t.Fatal("legacy wire shape changed", e)
	}
	var old map[string]json.RawMessage
	if e = json.Unmarshal(raw, &old); e != nil {
		t.Fatal(e)
	}
	old["review_digest"] = json.RawMessage(`""`)
	d, e := canonicaljson.Fingerprint("yifold.task-builder-coordinator.review.v1", old)
	if e != nil || d != prior.Source.ReviewDigest {
		t.Fatal("legacy digest changed", e)
	}
	reseal := func(v TaskBuilderCoordinatorCandidateV1) TaskBuilderCoordinatorCandidateV1 {
		t.Helper()
		var e error
		v.Source.ReviewDigest, e = taskCoordinatorReviewDigestV1(v.Source)
		if e != nil {
			t.Fatal(e)
		}
		v.CandidateDigest, e = taskCoordinatorCandidateDigestV1(v)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	expanded := prior
	expanded.Source.RequestedMaxOutputTokens = 16384
	expanded.Source.Budget.MaxOutputTokens = 16384
	expanded.Usage = ports.Usage{PromptTokens: 1, CompletionTokens: 6000, TotalTokens: 6001}
	expanded = reseal(expanded)
	if expanded.Source.ReviewDigest == prior.Source.ReviewDigest || expanded.CandidateDigest == prior.CandidateDigest ||
		taskCoordinatorClaimOfV1(expanded.Source) == taskCoordinatorClaimOfV1(prior.Source) {
		t.Fatal("expanded review did not bind exact claim")
	}
	if _, e = normalizeTaskCoordinatorCandidateV1(expanded); e != nil {
		t.Fatal("exact historical expanded shape", e)
	}
	if _, e = (Service{}).PreviewTaskBuilderCoordinatorSaveV1(t.Context(), scope, expanded, expanded.CandidateDigest, "expanded-test"); e == nil {
		t.Fatal("re-sealed expanded shape used old actual receipt")
	}
	for _, tt := range []struct {
		name   string
		mutate func(*TaskBuilderCoordinatorCandidateV1)
	}{
		{"omit-marker", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.RequestedMaxOutputTokens = 0 }},
		{"mismatched-effective", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.Budget.MaxOutputTokens = 12000 }},
		{"mismatched-requested", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.RequestedMaxOutputTokens = 12000 }},
		{"over-limit", func(v *TaskBuilderCoordinatorCandidateV1) {
			v.Source.RequestedMaxOutputTokens = 16385
			v.Source.Budget.MaxOutputTokens = 16385
		}},
		{"under-limit", func(v *TaskBuilderCoordinatorCandidateV1) {
			v.Source.RequestedMaxOutputTokens = 3999
			v.Source.Budget.MaxOutputTokens = 3999
		}},
		{"over-observed", func(v *TaskBuilderCoordinatorCandidateV1) {
			v.Usage.CompletionTokens = 16385
			v.Usage.TotalTokens = 16386
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := expanded
			tt.mutate(&v)
			v = reseal(v)
			if _, e := normalizeTaskCoordinatorCandidateV1(v); e == nil {
				t.Fatal("historical invalid output accepted")
			}
		})
	}
}

func TestTaskCoordinatorOutputDiagnosticB108(t *testing.T) {
	r := b106DiagnosticReview()
	r.Budget.MaxOutputTokens = 16384
	r.RequestedMaxOutputTokens = 16384
	d := taskCoordinatorDiagnosticV1{review: r}
	d.enter()
	d.observe(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 6000, TotalTokens: 6001}})
	d.observe(ports.ModelEvent{Kind: ports.Done, StopReason: "length"})
	d.streamFinished(t.Context(), ErrTaskConflict)
	e := d.failure(t.Context(), "stream", "")
	v, ok := e.SafeObservation()
	if !ok || v.Usage == nil || v.Usage.CompletionTokens != 6000 || v.Reason != "stop_length" || !validTaskCoordinatorFailureObservationV1(v, r) {
		t.Fatal("actual expanded usage lost")
	}
	legacy := r
	legacy.RequestedMaxOutputTokens = 0
	legacy.Budget.MaxOutputTokens = 4000
	if validTaskCoordinatorFailureObservationV1(v, legacy) {
		t.Fatal("old legacy cap accepts expanded observation")
	}
	if _, ok = (&TaskBuilderCoordinatorFailureErrorV1{Observation: v}).SafeObservation(); ok {
		t.Fatal("external error claimed expanded cap")
	}
	mismatch := r
	mismatch.RequestedMaxOutputTokens = 8192
	if validTaskCoordinatorFailureObservationV1(v, mismatch) {
		t.Fatal("mismatched historical cap")
	}
	// The exact requested cap, not the new global maximum, limits original usage.
	e.Observation.Usage = &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 16385, TotalTokens: 16386}
	if _, ok = e.SafeObservation(); ok {
		t.Fatal("over original cap observed")
	}
	d = taskCoordinatorDiagnosticV1{review: legacy}
	d.enter()
	d.observe(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 6000, TotalTokens: 6001}})
	d.streamFinished(t.Context(), ErrTaskConflict)
	e = d.failure(t.Context(), "stream", "")
	v, ok = e.SafeObservation()
	if !ok || v.Reason != "invalid_usage" || !v.UsageObserved || v.Usage != nil {
		t.Fatal("legacy over-budget provider count fabricated")
	}
}
