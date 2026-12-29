package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestTaskCoordinatorFixedTopologyTextPromptB109(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		for _, strict := range []bool{false, true} {
			old := taskCoordinatorInstructionsForModeV1(preserve, strict)
			if actual := taskCoordinatorInstructionsForModesV1(preserve, strict, false); actual != old {
				t.Fatal("historical prompt bytes changed")
			}
		}
		fixed := taskCoordinatorInstructionsForModesV1(preserve, false, true)
		lines := strings.Split(fixed, "\n")
		if len(lines) != 4 || fixed == taskCoordinatorInstructionsForV1(preserve) || fixed == taskCoordinatorStrictInstructionsV1(preserve) ||
			strings.Contains(fixed, `"nodes"`) || strings.Contains(fixed, `"kind"`) || strings.Contains(fixed, `"depends_on"`) ||
			!strings.Contains(lines[2], "512 个 UTF-8 字节") || !strings.Contains(lines[2], "宿主") || !strings.Contains(lines[2], "不要请求工具") {
			t.Fatal("fixed topology text prompt still requests model structure")
		}
		var shape map[string]string
		if json.Unmarshal([]byte(lines[1]), &shape) != nil || len(shape) != 2 ||
			shape["analyse_a"] == "" || shape["analyse_b"] == "" || shape["analyse_a"] == shape["analyse_b"] {
			t.Fatal("wrong two root text example")
		}
		compiled, e := workflow.CompileFixedReadOnlyTeamTextV1([]byte(lines[1]))
		if e != nil {
			t.Fatal("actual domain compiler rejects exact prompt example", e)
		}
		review, e := b107StrictReview(string(compiled))
		if e != nil || !review.ReviewOnly || !taskCoordinatorStrictProposalV1(compiled, review.Draft) ||
			!workflow.ValidFixedReadOnlyTeamGraphV1(review.Draft) {
			t.Fatal("compiled host topology did not pass existing generic/strict graph", e)
		}
		if review.Draft.Nodes[0].Goal != shape["analyse_a"] || review.Draft.Nodes[1].Goal != shape["analyse_b"] {
			t.Fatal("host changed original decoded model goals")
		}
		if preserve && !strings.Contains(lines[3], "已明确给出的工作区相对文件路径") || !preserve && lines[3] != "不要添加文件路径。" {
			t.Fatal("wrong path text consent")
		}
		if taskCoordinatorInstructionsForModesV1(preserve, true, true) != "" || taskCoordinatorTopologyModesValidV1(true, true) {
			t.Fatal("mutually exclusive topology modes promoted")
		}
		if !taskCoordinatorTopologyModesValidV1(false, false) || !taskCoordinatorTopologyModesValidV1(false, true) || !taskCoordinatorTopologyModesValidV1(true, false) {
			t.Fatal("valid original mode refused")
		}
	}
}

func TestTaskCoordinatorFixedTopologyTextSourceB109(t *testing.T) {
	raw := []byte(` {"analyse_a":"First topic","analyse_b":"Second topic"} `)
	v, e := taskCoordinatorFixedTopologyTextSourceOfV1(raw)
	if e != nil || v == nil || v.Bytes != len(raw) || v.SHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) || !validTaskCoordinatorFixedTopologyTextSourceV1(true, v) {
		t.Fatalf("wrong original text identity: %v", e)
	}
	body, e := json.Marshal(v)
	if e != nil || strings.Contains(string(body), "First topic") || strings.Contains(string(body), "analyse_a") {
		t.Fatal("raw text retained", e)
	}
	other, e := taskCoordinatorFixedTopologyTextSourceOfV1([]byte(strings.TrimSpace(string(raw))))
	if e != nil || other.SHA256 == v.SHA256 || other.Bytes == v.Bytes {
		t.Fatal("original whitespace silently normalized", e)
	}
	if validTaskCoordinatorFixedTopologyTextSourceV1(false, v) || validTaskCoordinatorFixedTopologyTextSourceV1(true, nil) || !validTaskCoordinatorFixedTopologyTextSourceV1(false, nil) {
		t.Fatal("wrong original mode/presence")
	}
	for _, bad := range []*TaskBuilderCoordinatorFixedTopologyTextSourceV1{
		{SHA256: v.SHA256, Bytes: 0}, {SHA256: v.SHA256, Bytes: workflow.BuilderProposalLimit + 1},
		{SHA256: "sha256:" + strings.Repeat("0", 64), Bytes: 1}, {SHA256: strings.ToUpper(v.SHA256), Bytes: 1},
	} {
		if validTaskCoordinatorFixedTopologyTextSourceV1(true, bad) {
			t.Fatal("invalid provenance shape")
		}
	}
	for _, bad := range [][]byte{nil, {0xff}, []byte(strings.Repeat("x", workflow.BuilderProposalLimit+1))} {
		if v, e := taskCoordinatorFixedTopologyTextSourceOfV1(bad); e == nil || v != nil {
			t.Fatal("invalid source bytes")
		}
	}
}

// Actual local claim/receipt fixture, no real model. A separate physical CLI
// test exercises the full actual model transport and subsequent explicit save.
func TestTaskCoordinatorFixedTopologyTextHistoricalB109(t *testing.T) {
	scope, _, prior := taskCoordinatorSaveFixtureV1(t)
	if _, e := normalizeTaskCoordinatorCandidateV1(prior); e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(prior)
	if e != nil || bytes.Contains(raw, []byte("fixed_topology_text")) {
		t.Fatal("legacy wire shape changed", e)
	}
	var old map[string]json.RawMessage
	if e = json.Unmarshal(raw, &old); e != nil {
		t.Fatal(e)
	}
	old["candidate_digest"] = json.RawMessage(`""`)
	d, e := canonicaljson.Fingerprint("yifold.task-builder-coordinator.candidate.v1", old)
	if e != nil || d != prior.CandidateDigest {
		t.Fatal("legacy candidate digest changed", e)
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
	modelText := []byte(` {"analyse_b":"Second exact topic","analyse_a":"First exact topic"} `)
	compiled, e := workflow.CompileFixedReadOnlyTeamTextV1(modelText)
	if e != nil {
		t.Fatal(e)
	}
	fixed := prior
	fixed.Source.FixedTopologyText = true
	fixed.Source.PreserveReviewedPaths = true
	fixed.Source.Instructions = taskCoordinatorInstructionsForModesV1(true, false, true)
	fixed.FixedTopologyTextSource, e = taskCoordinatorFixedTopologyTextSourceOfV1(modelText)
	if e != nil {
		t.Fatal(e)
	}
	review, e := workflow.ReviewBuilderDraft(fixed.Source.WorkspaceHash, fixed.Source.Intent, compiled)
	if e != nil {
		t.Fatal(e)
	}
	proposal, e := json.Marshal(review.Draft)
	if e != nil {
		t.Fatal(e)
	}
	fixed.Candidate = BuilderAgentDraftCandidate{Review: review, Proposal: proposal}
	fixed = reseal(fixed)
	if fixed.Source.ReviewDigest == prior.Source.ReviewDigest || fixed.CandidateDigest == prior.CandidateDigest ||
		taskCoordinatorClaimOfV1(fixed.Source) == taskCoordinatorClaimOfV1(prior.Source) {
		t.Fatal("fixed provenance not digest-bound")
	}
	if _, e = normalizeTaskCoordinatorCandidateV1(fixed); e != nil {
		t.Fatal("fixed historical shape", e)
	}
	if _, e = (Service{}).PreviewTaskBuilderCoordinatorSaveV1(t.Context(), scope, fixed, fixed.CandidateDigest, "fixed-test"); e == nil {
		t.Fatal("re-sealed fixed shape used old actual receipt")
	}
	// Actual separate local fixture claim and candidate receipt. The original
	// candidate digest now binds both compiled graph and original text metadata.
	fixed.Source.AttemptID = domain.NewAttemptID()
	fixed = reseal(fixed)
	s, _, e := taskCoordinatorScopeV1(scope)
	if e != nil {
		t.Fatal(e)
	}
	h, e := openTaskCoordinatorSendRootV1(s)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.consume(t.Context(), fixed.Source); e != nil {
		h.close()
		t.Fatal(e)
	}
	if e = h.record(t.Context(), fixed); e != nil {
		h.close()
		t.Fatal(e)
	}
	if e = h.close(); e != nil {
		t.Fatal(e)
	}
	if _, e = (Service{}).PreviewTaskBuilderCoordinatorSaveV1(t.Context(), scope, fixed, fixed.CandidateDigest, "fixed-test"); e != nil {
		t.Fatal("actual exact fixed receipt rejected", e)
	}
	for _, tt := range []struct {
		name   string
		mutate func(*TaskBuilderCoordinatorCandidateV1)
	}{
		{"omit-mode", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.FixedTopologyText = false }},
		{"both-modes", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.StrictFourNodeSchema = true }},
		{"wrong-prompt", func(v *TaskBuilderCoordinatorCandidateV1) {
			v.Source.Instructions = taskCoordinatorInstructionsForModeV1(true, true)
		}},
		{"wrong-path-mode", func(v *TaskBuilderCoordinatorCandidateV1) { v.Source.PreserveReviewedPaths = false }},
		{"missing-provenance", func(v *TaskBuilderCoordinatorCandidateV1) { v.FixedTopologyTextSource = nil }},
		{"invalid-provenance", func(v *TaskBuilderCoordinatorCandidateV1) {
			copy := *v.FixedTopologyTextSource
			copy.Bytes = 0
			v.FixedTopologyTextSource = &copy
		}},
		{"wrong-static-name", func(v *TaskBuilderCoordinatorCandidateV1) {
			d := v.Candidate.Review.Draft
			d.Name = "Changed host name"
			raw, _ := json.Marshal(d)
			r, err := workflow.ReviewBuilderDraft(v.Source.WorkspaceHash, v.Source.Intent, raw)
			if err != nil {
				t.Fatal(err)
			}
			v.Candidate = BuilderAgentDraftCandidate{Review: r, Proposal: raw}
		}},
		{"wrong-static-summary", func(v *TaskBuilderCoordinatorCandidateV1) {
			d := v.Candidate.Review.Draft
			d.Nodes = append([]workflow.BuilderNode(nil), d.Nodes...)
			d.Nodes[2].Goal = "Changed host summary"
			raw, _ := json.Marshal(d)
			r, err := workflow.ReviewBuilderDraft(v.Source.WorkspaceHash, v.Source.Intent, raw)
			if err != nil {
				t.Fatal(err)
			}
			v.Candidate = BuilderAgentDraftCandidate{Review: r, Proposal: raw}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := fixed
			tt.mutate(&v)
			v = reseal(v)
			if _, e := normalizeTaskCoordinatorCandidateV1(v); e == nil {
				t.Fatal("fixed historical mismatch accepted")
			}
		})
	}
	// Another well-formed source identity is not reconstructible from the graph.
	// Shape-only verification may pass, but the original receipt MUST reject it.
	other := fixed
	other.FixedTopologyTextSource, e = taskCoordinatorFixedTopologyTextSourceOfV1(bytes.TrimSpace(modelText))
	if e != nil {
		t.Fatal(e)
	}
	other = reseal(other)
	if _, e = normalizeTaskCoordinatorCandidateV1(other); e != nil {
		t.Fatal("shape must not claim raw reconstruction", e)
	}
	if _, e = (Service{}).PreviewTaskBuilderCoordinatorSaveV1(t.Context(), scope, other, other.CandidateDigest, "fixed-test"); e == nil {
		t.Fatal("tampered model text identity matched original physical receipt")
	}
	prior.FixedTopologyTextSource = fixed.FixedTopologyTextSource
	prior = reseal(prior)
	if _, e = normalizeTaskCoordinatorCandidateV1(prior); e == nil {
		t.Fatal("old mode accepted unexpected provenance")
	}
}

func TestTaskCoordinatorFixedTopologyTextDiagnosticB109(t *testing.T) {
	r := b106DiagnosticReview()
	r.FixedTopologyText = true
	for _, tt := range []struct{ raw, issue string }{
		{`{"analyse_a":"First","other":"Second"}`, "text_plan_schema"},
		{`{"analyse_a":" First","analyse_b":"Second"}`, "text_plan_bounds"},
		{`{"analyse_a":"Same","analyse_b":"Same"}`, "text_plan_root_conflict"},
	} {
		_, err := workflow.CompileFixedReadOnlyTeamTextV1([]byte(tt.raw))
		actual := workflow.FixedReadOnlyTeamTextIssue(err)
		if actual != tt.issue {
			t.Fatal("wrong domain fixture issue", actual)
		}
		d := taskCoordinatorDiagnosticV1{review: r}
		d.enter()
		d.observe(ports.ModelEvent{Kind: ports.TextDelta, Text: tt.raw})
		d.observe(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}})
		d.observe(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		d.streamFinished(t.Context(), nil)
		d.proposalIssue = actual
		failure := d.failure(t.Context(), "graph", "candidate_validation_failed")
		o, ok := failure.SafeObservation()
		if !ok || o.ProposalIssue != tt.issue || !validTaskCoordinatorFailureObservationV1(o, r) {
			t.Fatal("actual fixed issue lost")
		}
		legacy := r
		legacy.FixedTopologyText = false
		if validTaskCoordinatorFailureObservationV1(o, legacy) {
			t.Fatal("fixed issue in old mode")
		}
		legacy.StrictFourNodeSchema = true
		if validTaskCoordinatorFailureObservationV1(o, legacy) {
			t.Fatal("fixed issue in strict graph mode")
		}
		both := r
		both.StrictFourNodeSchema = true
		if validTaskCoordinatorFailureObservationV1(o, both) {
			t.Fatal("mutually exclusive original modes accepted")
		}
		if _, ok = (&TaskBuilderCoordinatorFailureErrorV1{Observation: o}).SafeObservation(); ok {
			t.Fatal("external error forged fixed issue")
		}
		o.Stage = "seal"
		o.Reason = "candidate_seal_failed"
		if validTaskCoordinatorFailureObservationV1(o, r) {
			t.Fatal("fixed issue outside graph validation")
		}
	}
}
