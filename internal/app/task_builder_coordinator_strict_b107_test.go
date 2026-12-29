package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/ports"
)

const b107StrictProposal = `{"name":"Review selected evidence","nodes":[{"id":"analyse-a","kind":"analyse","goal":"Review first topic"},{"id":"analyse-b","kind":"analyse","goal":"Review second topic"},{"id":"summarize","kind":"summarize","goal":"Summarize evidence","depends_on":["analyse-a","analyse-b"]},{"id":"human","kind":"human","goal":"Review findings","depends_on":["summarize"]}]}`

func b107StrictReview(raw string) (workflow.ReviewedBuilderDraft, error) {
	return workflow.ReviewBuilderDraft("sha256:"+strings.Repeat("a", 64), "Review the selected synthetic evidence", []byte(raw))
}

func TestTaskCoordinatorStrictPromptB107(t *testing.T) {
	legacy := taskCoordinatorInstructionsForV1(false)
	legacyPaths := taskCoordinatorInstructionsForV1(true)
	if legacy != taskCoordinatorInstructionsV1 || legacyPaths != taskCoordinatorPreserveReviewedPathsInstructionsV1 {
		t.Fatal("legacy prompt changed")
	}
	for _, preserve := range []bool{false, true} {
		p := taskCoordinatorStrictInstructionsV1(preserve)
		lines := strings.Split(p, "\n")
		if len(lines) != 4 || p == legacy || p == legacyPaths || strings.Contains(p, "2 至 8") || strings.Contains(p, `"kind":"verify"`) ||
			!strings.Contains(lines[2], "512 个 UTF-8 字节") || !strings.Contains(lines[2], "不要请求工具") {
			t.Fatal("strict prompt inherited a conflicting legacy contract")
		}
		if preserve && !strings.Contains(lines[3], "已明确给出的工作区相对文件路径") || !preserve && lines[3] != "不要添加文件路径。" {
			t.Fatal("path text exception misbound")
		}
		var proposal workflow.BuilderDraft
		if json.Unmarshal([]byte(lines[1]), &proposal) != nil {
			t.Fatal("prompt example invalid JSON")
		}
		reviewed, e := b107StrictReview(lines[1])
		if e != nil || !taskCoordinatorStrictProposalV1([]byte(lines[1]), reviewed.Draft) || !reviewed.ReviewOnly {
			t.Fatalf("actual generic domain rejected fixed prompt example: %v", e)
		}
	}
}

func TestTaskCoordinatorStrictProposalB107(t *testing.T) {
	original, e := b107StrictReview(b107StrictProposal)
	if e != nil || !taskCoordinatorStrictProposalV1([]byte(b107StrictProposal), original.Draft) {
		t.Fatalf("actual old verifier rejected valid example: %v", e)
	}
	const reordered = ` { "nodes" : [
      {"depends_on":["summarize"],"goal":"Review findings","kind":"human","id":"human"},
      {"goal":"Review second topic","kind":"analyse","id":"analyse-b","depends_on":[]},
      {"depends_on":["analyse-b","analyse-a"],"id":"summarize","goal":"Summarize evidence","kind":"summarize"},
      {"kind":"analyse","goal":"Review first topic","id":"analyse-a"}
    ],"name":"Review selected evidence" } `
	r, e := b107StrictReview(reordered)
	if e != nil || r.Digest != original.Digest || !taskCoordinatorStrictProposalV1([]byte(reordered), r.Draft) {
		t.Fatalf("semantic order/empty-root-deps equivalence rejected: %v", e)
	}
	for _, tt := range []struct {
		name, raw    string
		genericValid bool
	}{
		{"wrong-fixed-id", strings.ReplaceAll(b107StrictProposal, "analyse-a", "root-x"), true},
		{"explicit-interval-zero", strings.Replace(b107StrictProposal, `{"name"`, `{"suggested_interval_minutes":0,"name"`, 1), true},
		{"null-root-deps", strings.Replace(b107StrictProposal, `"goal":"Review first topic"`, `"goal":"Review first topic","depends_on":null`, 1), true},
		{"raw-overlong-trimmed-goal", strings.Replace(b107StrictProposal, "Review first topic", strings.Repeat(" ", 513)+"Review first topic", 1), true},
		{"raw-control-trimmed-goal", strings.Replace(b107StrictProposal, "Review first topic", `\tReview first topic`, 1), true},
		{"same-goals", strings.Replace(b107StrictProposal, "Review second topic", "Review first topic", 1), true},
		{"wrong-final-kind", strings.Replace(b107StrictProposal, `"kind":"human"`, `"kind":"analyse"`, 1), false},
		{"unknown-extra-field", strings.Replace(b107StrictProposal, `"goal":"Review first topic"`, `"goal":"Review first topic","command":"false"`, 1), false},
		{"duplicate-json-member", strings.Replace(b107StrictProposal, `"goal":"Review first topic"`, `"goal":"Review first topic","goal":"Review first topic"`, 1), false},
		{"markdown-wrapper", "```json\n" + b107StrictProposal + "\n```", false},
		{"overlong-goal", strings.Replace(b107StrictProposal, "Review first topic", strings.Repeat("中", 172), 1), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			review, e := b107StrictReview(tt.raw)
			if (e == nil) != tt.genericValid {
				t.Fatalf("old verifier unexpected result: %v", e)
			}
			if taskCoordinatorStrictProposalV1([]byte(tt.raw), review.Draft) {
				t.Fatal("strict contract accepted mismatched proposal")
			}
		})
	}
	if taskCoordinatorStrictProposalV1([]byte(reordered), workflow.BuilderDraft{}) {
		t.Fatal("raw cannot supply its own unverified normalized graph")
	}
}

// The historical fixture includes a real original local claim and candidate
// receipt. Re-sealed test copies are only shape witnesses, not authority.
func TestTaskCoordinatorStrictHistoricalB107(t *testing.T) {
	scope, _, prior := taskCoordinatorSaveFixtureV1(t)
	if _, e := normalizeTaskCoordinatorCandidateV1(prior); e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(prior.Source)
	if e != nil || bytes.Contains(raw, []byte("strict_four_node_schema")) {
		t.Fatal("legacy zero option changed", e)
	}
	var old map[string]json.RawMessage
	if e = json.Unmarshal(raw, &old); e != nil {
		t.Fatal(e)
	}
	old["review_digest"] = json.RawMessage(`""`)
	d, e := canonicaljson.Fingerprint("yifold.task-builder-coordinator.review.v1", old)
	if e != nil || d != prior.Source.ReviewDigest {
		t.Fatal("legacy digest", e)
	}
	for _, preserve := range []bool{false, true} {
		if taskCoordinatorInstructionsForModeV1(preserve, false) != taskCoordinatorInstructionsForV1(preserve) {
			t.Fatal("old prompt bytes changed")
		}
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
	strict := prior
	strict.Source.StrictFourNodeSchema = true
	strict.Source.PreserveReviewedPaths = true
	strict.Source.Instructions = taskCoordinatorInstructionsForModeV1(true, true)
	review, e := workflow.ReviewBuilderDraft(strict.Source.WorkspaceHash, strict.Source.Intent, []byte(b107StrictProposal))
	if e != nil {
		t.Fatal(e)
	}
	proposal, e := json.Marshal(review.Draft)
	if e != nil {
		t.Fatal(e)
	}
	strict.Candidate = BuilderAgentDraftCandidate{Review: review, Proposal: proposal}
	strict = reseal(strict)
	if strict.Source.ReviewDigest == prior.Source.ReviewDigest || strict.CandidateDigest == prior.CandidateDigest ||
		taskCoordinatorClaimOfV1(strict.Source) == taskCoordinatorClaimOfV1(prior.Source) {
		t.Fatal("strict review not bound")
	}
	if _, e = normalizeTaskCoordinatorCandidateV1(strict); e != nil {
		t.Fatal("strict historical shape", e)
	}
	if _, e = (Service{}).PreviewTaskBuilderCoordinatorSaveV1(t.Context(), scope, strict, strict.CandidateDigest, "strict-test"); e == nil {
		t.Fatal("re-sealed strict shape promoted without original matching physical receipt")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*TaskBuilderCoordinatorCandidateV1)
	}{
		{"omit-mode", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.StrictFourNodeSchema = false }},
		{"old-prompt", func(v *TaskBuilderCoordinatorCandidateV1) {
			v.Source.Instructions = taskCoordinatorInstructionsForV1(true)
		}},
		{"other-path-mode", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.PreserveReviewedPaths = false }},
		{"old-graph", func(v *TaskBuilderCoordinatorCandidateV1) { v.Candidate = prior.Candidate }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := strict
			tc.mutate(&v)
			v = reseal(v)
			if _, e := normalizeTaskCoordinatorCandidateV1(v); e == nil {
				t.Fatal("strict historical mismatch")
			}
		})
	}
	if _, e = normalizeTaskCoordinatorCandidateV1(prior); e != nil {
		t.Fatal("old candidate no longer normalizes", e)
	}
}

func TestTaskCoordinatorStrictProposalIssueB107(t *testing.T) {
	r := b106DiagnosticReview()
	d := taskCoordinatorDiagnosticV1{review: r}
	d.enter()
	d.observe(ports.ModelEvent{Kind: ports.TextDelta, Text: "{}"})
	d.observe(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}})
	d.observe(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
	d.streamFinished(t.Context(), nil)
	old := d.failure(t.Context(), "graph", "candidate_validation_failed")
	body, e := json.Marshal(old.Observation)
	if e != nil || bytes.Contains(body, []byte("proposal_issue")) {
		t.Fatal("old observation wire changed", e)
	}
	if v, ok := old.SafeObservation(); !ok || v.ProposalIssue != "" {
		t.Fatal("old observation invalid")
	}
	// Actual domain parser error, not a text-derived guess.
	_, e = b107StrictReview("bad-json")
	d.proposalIssue = workflow.BuilderProposalIssue(e)
	if d.proposalIssue == "" {
		t.Fatal("domain issue missing")
	}
	domainFailure := d.failure(t.Context(), "graph", "candidate_validation_failed")
	v, ok := domainFailure.SafeObservation()
	if !ok || v.ProposalIssue != d.proposalIssue || !validTaskCoordinatorFailureObservationV1(v, r) {
		t.Fatal("domain issue did not survive bounded observation")
	}
	d.proposalIssue = taskCoordinatorStrictProposalIssueV1
	bad := d.failure(t.Context(), "graph", "candidate_validation_failed")
	if _, ok := bad.SafeObservation(); ok {
		t.Fatal("strict-only issue on legacy original")
	}
	d.review.StrictFourNodeSchema = true
	strict := d.failure(t.Context(), "graph", "candidate_validation_failed")
	v, ok = strict.SafeObservation()
	if !ok || v.ProposalIssue != taskCoordinatorStrictProposalIssueV1 || validTaskCoordinatorFailureObservationV1(v, r) {
		t.Fatal("strict issue unbound")
	}
	if !validTaskCoordinatorFailureObservationV1(v, d.review) {
		t.Fatal("strict issue rejected")
	}
	v.Stage = "seal"
	v.Reason = "candidate_seal_failed"
	if validTaskCoordinatorFailureObservationV1(v, d.review) {
		t.Fatal("issue outside graph validation")
	}
	v.Stage = "graph"
	v.Reason = "candidate_validation_failed"
	v.ProposalIssue = "private-response"
	if validTaskCoordinatorFailureObservationV1(v, d.review) {
		t.Fatal("arbitrary proposal issue exposed")
	}
	// An external manually constructed error cannot label a strict-only issue
	// without the original tracker provenance.
	fake := &TaskBuilderCoordinatorFailureErrorV1{Observation: strict.Observation}
	if _, ok = fake.SafeObservation(); ok {
		t.Fatal("invented strict observation")
	}
}
