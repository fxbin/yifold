package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestTaskBuilderCoordinatorColdStatusB106(t *testing.T) {
	scope, _, candidate := taskCoordinatorSaveFixtureV1(t)
	// This fixture is historical and has no current matching provider/config.
	// The metadata reader must not need either, or the actual Task database.
	input := TaskScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: config.Defaults()}
	service := Service{}
	original := candidate.Source
	v, err := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest)
	if err != nil || v.Status != "candidate_receipt_observed" || !v.ClaimObserved || !v.CandidateReceiptObserved ||
		v.SendIntentObserved || v.HTTPObserved || v.CandidateDigest != candidate.CandidateDigest || v.FailureObservation != nil {
		t.Fatal("historical synthetic candidate metadata", v, err)
	}
	if _, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, taskCoordinatorSHA256V1([]byte("different"))); e == nil {
		t.Fatal("wrong original digest accepted")
	}
	wrong := original
	wrong.Goal = "changed"
	if _, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, wrong, original.ReviewDigest); e == nil {
		t.Fatal("changed original review accepted")
	}
	other := input
	other.Workspace = t.TempDir()
	if _, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), other, original, original.ReviewDigest); e == nil {
		t.Fatal("different physical workspace accepted")
	}

	fresh := func() TaskBuilderCoordinatorReviewV1 {
		r := original
		r.AttemptID = domain.NewAttemptID()
		at := time.Now().UTC().Add(-time.Second)
		r.ReviewedAt, r.ValidUntil = at.Format(time.RFC3339Nano), at.Add(5*time.Minute).Format(time.RFC3339Nano)
		r.ReviewDigest, err = taskCoordinatorReviewDigestV1(r)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := fresh()
	v, err = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, r, r.ReviewDigest)
	if err != nil || v.Status != "not_observed" || v.ClaimObserved || v.SendIntentObserved || v.HTTPObserved || v.CandidateReceiptObserved {
		t.Fatal("absence is only not observed", v, err)
	}
	s, _, e := taskCoordinatorScopeV1(input)
	if e != nil {
		t.Fatal(e)
	}
	h, e := openTaskCoordinatorSendRootModeV1(s, false)
	if e != nil {
		t.Fatal(e)
	}
	defer h.close()
	if e = h.consume(t.Context(), r); e != nil {
		t.Fatal(e)
	}
	v, err = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, r, r.ReviewDigest)
	if err != nil || v.Status != "unconfirmed" || !v.ClaimObserved || v.SendIntentObserved {
		t.Fatal("consumed original not unconfirmed", v, err)
	}

	sends := 0
	transport := modelSendTransport{stateDir: scope.StateDir, protocol: r.Protocol, pinnedRoot: h.sends, guard: h.verifyClaim, next: taskCoordinatorTestTransportV1(func(*http.Request) (*http.Response, error) {
		sends++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("neverExposeSyntheticBody"))}, nil
	})}
	ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: r.AttemptID, RemainingOutput: r.Budget.MaxOutputTokens})
	q, e := http.NewRequestWithContext(ctx, http.MethodPost, "https://synthetic.invalid", strings.NewReader(`{"private":"neverExposeSyntheticSentinel"}`))
	if e != nil {
		t.Fatal(e)
	}
	response, e := transport.RoundTrip(q)
	if e != nil || response == nil || sends != 1 {
		t.Fatal("synthetic one actual RoundTrip", e, sends)
	}
	response.Body.Close()
	v, err = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, r, r.ReviewDigest)
	if err != nil || v.Status != "unconfirmed" || !v.ClaimObserved || !v.SendIntentObserved || !v.HTTPObserved || v.HTTPStatus == nil || *v.HTTPStatus != 200 || v.CandidateReceiptObserved || v.CandidateDigest != "" || v.FailureObservation != nil {
		t.Fatal("HTTP 200 must remain unconfirmed", v, err)
	}
	raw, e := json.Marshal(v)
	if e != nil || bytes.Contains(raw, []byte("neverExposeSynthetic")) || bytes.Contains(raw, []byte("synthetic.invalid")) || bytes.Contains(raw, []byte("body_sha256")) {
		t.Fatal("exposed private wire metadata")
	}
	for i := 0; i < 2; i++ {
		again, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, r, r.ReviewDigest)
		otherRaw, _ := json.Marshal(again)
		if e != nil || !bytes.Equal(otherRaw, raw) || sends != 1 {
			t.Fatal("cold read changed or sent", e, sends)
		}
	}

	// Synthetic locally observed transport failure is a bounded fact, not an
	// inference from the HTTP header or authorization to retry the attempt.
	obs := TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "transport", StreamEntered: true}
	if e = h.recordFailure(t.Context(), r, obs); e != nil {
		t.Fatal(e)
	}
	withObs, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, r, r.ReviewDigest)
	if e != nil || withObs.Status != "unconfirmed" || withObs.FailureObservation == nil || *withObs.FailureObservation != obs || !withObs.HTTPObserved || withObs.CandidateReceiptObserved || sends != 1 {
		t.Fatal("exact durable observation not read as unknown", withObs, e, sends)
	}
	// A mismatched header record while the intent is absent does not become an
	// observed outcome. These are synthetic private fixture records only.
	orphan := fresh()
	h2, e := openTaskCoordinatorSendRootModeV1(s, false)
	if e != nil {
		t.Fatal(e)
	}
	defer h2.close()
	if e = h2.consume(t.Context(), orphan); e != nil {
		t.Fatal(e)
	}
	b, e := json.Marshal(modelHTTPObservation{Attempt: orphan.AttemptID, Status: 200, At: time.Now().UTC()})
	if e != nil || writeSendRecord(h2.sends, orphan.AttemptID, "http", b) != nil {
		t.Fatal("synthetic orphan fixture", e)
	}
	if _, e = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, orphan, orphan.ReviewDigest); e == nil {
		t.Fatal("orphan HTTP header accepted")
	}

	alias := fresh()
	if e = os.WriteFile(filepath.Join(scope.StateDir, modelSendsDir, strings.ToUpper(taskCoordinatorRecordNameV1(alias.AttemptID, taskCoordinatorClaimSuffixV1))), []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, alias, alias.ReviewDigest); e == nil {
		t.Fatal("case alias not rejected")
	}
}

func TestTaskBuilderCoordinatorColdStatusStrictModeB107(t *testing.T) {
	scope, _, candidate := taskCoordinatorSaveFixtureV1(t)
	input := TaskScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: config.Defaults()}
	service := Service{}
	fresh := func(strict bool, preserve bool) TaskBuilderCoordinatorReviewV1 {
		r := candidate.Source
		r.AttemptID = domain.NewAttemptID()
		at := time.Now().UTC().Add(-time.Second)
		r.ReviewedAt, r.ValidUntil = at.Format(time.RFC3339Nano), at.Add(5*time.Minute).Format(time.RFC3339Nano)
		r.StrictFourNodeSchema, r.PreserveReviewedPaths = strict, preserve
		r.Instructions = taskCoordinatorInstructionsForModeV1(preserve, strict)
		digest, err := taskCoordinatorReviewDigestV1(r)
		if err != nil {
			t.Fatal(err)
		}
		r.ReviewDigest = digest
		return r
	}
	s, _, err := taskCoordinatorScopeV1(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name             string
		strict, preserve bool
		issue            string
		allowed          bool
	}{
		{"legacy-domain-issue", false, false, "node_text", true},
		{"strict-domain-issue", true, true, "proposal_unknown_member", true},
		{"strict-contract-issue", true, false, "strict_contract_mismatch", true},
		{"legacy-cannot-claim-strict-issue", false, true, "strict_contract_mismatch", false},
		{"unknown-never-exposed", true, true, "privateSyntheticUnexpectedIssue", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := fresh(tc.strict, tc.preserve)
			v, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest)
			if e != nil || v.Status != "not_observed" || v.ClaimObserved {
				t.Fatal("fresh original", v, e)
			}
			h, e := openTaskCoordinatorSendRootModeV1(s, false)
			if e != nil {
				t.Fatal(e)
			}
			defer h.close()
			if e = h.consume(t.Context(), original); e != nil {
				t.Fatal(e)
			}
			obs := TaskBuilderCoordinatorFailureObservationV1{Stage: "graph", Reason: "candidate_validation_failed", ProposalIssue: tc.issue, StreamEntered: true, StreamCompleted: true, DoneObserved: true, UsageObserved: true, TextBytes: 64, StopReason: "stop", Usage: &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}
			e = h.recordFailure(t.Context(), original, obs)
			if (e == nil) != tc.allowed {
				t.Fatal("receipt allowlist mismatch", e)
			}
			got, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest)
			if e != nil || got.Status != "unconfirmed" || !got.ClaimObserved || got.CandidateReceiptObserved || got.SendIntentObserved || got.HTTPObserved {
				t.Fatal("status changed unknown", got, e)
			}
			raw, e := json.Marshal(got)
			if e != nil || bytes.Contains(raw, []byte("privateSyntheticUnexpectedIssue")) {
				t.Fatal("unexpected issue escaped", e)
			}
			if tc.allowed {
				if got.FailureObservation == nil || got.FailureObservation.ProposalIssue != tc.issue {
					t.Fatal("lost exact issue", got)
				}
			} else if got.FailureObservation != nil {
				t.Fatal("invalid issue accepted", got)
			}
			// A re-sealed contradictory mode/prompt is still invalid historical input.
			bad := original
			bad.StrictFourNodeSchema = !bad.StrictFourNodeSchema
			bad.ReviewDigest, e = taskCoordinatorReviewDigestV1(bad)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, bad, bad.ReviewDigest); e == nil {
				t.Fatal("wrong-mode prompt accepted")
			}
		})
	}
}

func TestTaskBuilderCoordinatorColdStatusOutputCapB108(t *testing.T) {
	scope, _, candidate := taskCoordinatorSaveFixtureV1(t)
	input := TaskScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: config.Defaults()}
	service := Service{}
	fresh := func(requested, actual int) TaskBuilderCoordinatorReviewV1 {
		r := candidate.Source
		r.AttemptID = domain.NewAttemptID()
		at := time.Now().UTC().Add(-time.Second)
		r.ReviewedAt, r.ValidUntil = at.Format(time.RFC3339Nano), at.Add(5*time.Minute).Format(time.RFC3339Nano)
		r.RequestedMaxOutputTokens, r.Budget.MaxOutputTokens = requested, actual
		digest, err := taskCoordinatorReviewDigestV1(r)
		if err != nil {
			t.Fatal(err)
		}
		r.ReviewDigest = digest
		return r
	}
	for _, tc := range []struct {
		name              string
		requested, actual int
	}{
		{"old-no-marker-over4000", 0, 4001}, {"explicit-too-low", 3999, 3999}, {"explicit-too-high", 16385, 16385}, {"changed-down", 16384, 8000}, {"changed-up", 8000, 16384}, {"negative", -1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := fresh(tc.requested, tc.actual)
			if _, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest); e == nil {
				t.Fatal("forged output shape accepted")
			}
		})
	}
	s, _, e := taskCoordinatorScopeV1(input)
	if e != nil {
		t.Fatal(e)
	}
	original := fresh(16384, 16384)
	v, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest)
	if e != nil || v.Status != "not_observed" || v.ClaimObserved {
		t.Fatal("fresh expanded review", v, e)
	}
	h, e := openTaskCoordinatorSendRootModeV1(s, false)
	if e != nil {
		t.Fatal(e)
	}
	defer h.close()
	if e = h.consume(t.Context(), original); e != nil {
		t.Fatal(e)
	}
	expanded := TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "stop_length", StreamEntered: true, DoneObserved: true, UsageObserved: true, StopReason: "length", Usage: &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 16384, TotalTokens: 16385}}
	if e = h.recordFailure(t.Context(), original, expanded); e != nil {
		t.Fatal("valid expanded failure", e)
	}
	got, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest)
	if e != nil || got.Status != "unconfirmed" || !got.ClaimObserved || got.CandidateReceiptObserved || got.SendIntentObserved || got.HTTPObserved || !reflect.DeepEqual(got.FailureObservation, &expanded) {
		t.Fatal("expanded original unknown receipt", got, e)
	}
	// Re-sealing another valid requested cap must not locate the old original claim.
	tampered := original
	tampered.RequestedMaxOutputTokens, tampered.Budget.MaxOutputTokens = 8192, 8192
	tampered.ReviewDigest, e = taskCoordinatorReviewDigestV1(tampered)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, tampered, tampered.ReviewDigest); e == nil {
		t.Fatal("re-sealed lower cap reused original claim")
	}
	// Valid legacy unchanged; absence of optional field remains canonical.
	historical := candidate.Source
	raw, e := json.Marshal(historical)
	if e != nil || bytes.Contains(raw, []byte("requested_max_output_tokens")) {
		t.Fatal("legacy optional field changed")
	}
	old, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, historical, historical.ReviewDigest)
	if e != nil || !old.CandidateReceiptObserved || old.CandidateDigest != candidate.CandidateDigest {
		t.Fatal("legacy original lost", old, e)
	}
}

func TestTaskBuilderCoordinatorColdStatusFixedTopologyB109(t *testing.T) {
	scope, _, candidate := taskCoordinatorSaveFixtureV1(t)
	input := TaskScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: config.Defaults()}
	service := Service{}
	fresh := func(strict, fixed bool) TaskBuilderCoordinatorReviewV1 {
		r := candidate.Source
		r.AttemptID = domain.NewAttemptID()
		at := time.Now().UTC().Add(-time.Second)
		r.ReviewedAt, r.ValidUntil = at.Format(time.RFC3339Nano), at.Add(5*time.Minute).Format(time.RFC3339Nano)
		r.StrictFourNodeSchema, r.FixedTopologyText = strict, fixed
		r.PreserveReviewedPaths = true
		r.Instructions = taskCoordinatorInstructionsForModesV1(true, strict, fixed)
		digest, err := taskCoordinatorReviewDigestV1(r)
		if err != nil {
			t.Fatal(err)
		}
		r.ReviewDigest = digest
		return r
	}
	s, _, e := taskCoordinatorScopeV1(input)
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		name          string
		strict, fixed bool
		issue         string
		allow         bool
	}{
		{"fixed-schema", false, true, "text_plan_schema", true}, {"fixed-root-conflict", false, true, "text_plan_root_conflict", true}, {"fixed-bounds", false, true, "text_plan_bounds", true},
		{"strict-cannot-claim-fixed", true, false, "text_plan_schema", false}, {"legacy-cannot-claim-fixed", false, false, "text_plan_bounds", false}, {"fixed-cannot-claim-strict", false, true, "strict_contract_mismatch", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := fresh(tc.strict, tc.fixed)
			got, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest)
			if e != nil || got.Status != "not_observed" || got.ClaimObserved {
				t.Fatal("new original", got, e)
			}
			h, e := openTaskCoordinatorSendRootModeV1(s, false)
			if e != nil {
				t.Fatal(e)
			}
			defer h.close()
			if e = h.consume(t.Context(), original); e != nil {
				t.Fatal(e)
			}
			obs := TaskBuilderCoordinatorFailureObservationV1{Stage: "graph", Reason: "candidate_validation_failed", ProposalIssue: tc.issue, StreamEntered: true, StreamCompleted: true, DoneObserved: true, UsageObserved: true, TextBytes: 32, StopReason: "stop", Usage: &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}
			e = h.recordFailure(t.Context(), original, obs)
			if (e == nil) != tc.allow {
				t.Fatal("mode-bound issue", e)
			}
			got, e = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, original, original.ReviewDigest)
			if e != nil || got.Status != "unconfirmed" || !got.ClaimObserved || got.SendIntentObserved || got.HTTPObserved || got.CandidateReceiptObserved {
				t.Fatal("cold original", got, e)
			}
			if tc.allow {
				if !reflect.DeepEqual(got.FailureObservation, &obs) {
					t.Fatal("fixed-mode exact failure receipt", got)
				}
			} else if got.FailureObservation != nil {
				t.Fatal("invalid mode-specific observation exposed", got)
			}
			// Old review or changed flags re-sealed with mismatched instruction is invalid.
			bad := original
			bad.FixedTopologyText = !bad.FixedTopologyText
			bad.ReviewDigest, e = taskCoordinatorReviewDigestV1(bad)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, bad, bad.ReviewDigest); e == nil {
				t.Fatal("changed mode accepted")
			}
		})
	}
	conflicting := fresh(true, true)
	if _, e = service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, conflicting, conflicting.ReviewDigest); e == nil {
		t.Fatal("mutually exclusive topology modes accepted")
	}
	old := candidate.Source
	raw, e := json.Marshal(old)
	if e != nil || bytes.Contains(raw, []byte("fixed_topology_text")) {
		t.Fatal("legacy mode marker emitted", e)
	}
	got, e := service.ReadTaskBuilderCoordinatorStatusV1(t.Context(), input, old, old.ReviewDigest)
	if e != nil || !got.CandidateReceiptObserved || got.CandidateDigest != candidate.CandidateDigest {
		t.Fatal("legacy cold candidate changed", got, e)
	}
}
