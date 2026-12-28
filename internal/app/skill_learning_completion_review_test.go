package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func TestLearningCompletionSelectionExact(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	pair := SkillDocumentedPracticeObservation{CommandDigest: d, Help: SkillLearningWitness{OperationID: "help"}, Practice: SkillLearningWitness{OperationID: "practice"}}
	triple := SkillLearningObservation{CommandDigest: d, Failure: SkillLearningWitness{OperationID: "failed"}, Help: pair.Help, Practice: pair.Practice}
	build := func(a []SkillLearningObservation, b []SkillDocumentedPracticeObservation) SkillLearningReview {
		status := func(n int) string {
			if n == 0 {
				return "none_observed"
			}
			return "observed_needs_independent_review"
		}
		return SkillLearningReview{Status: status(len(a)), ReviewOnly: true, EffectNotMeasured: true, Coverage: "complete", Observations: a, DocumentedPractice: &SkillDocumentedPracticeReview{Status: status(len(b)), Coverage: "complete", Observations: b}}
	}
	for _, tc := range []struct {
		name string
		r    SkillLearningReview
		want string
		ids  []domain.OperationID
	}{
		{"empty", build(nil, nil), "none_observed", nil},
		{"exact pair", build(nil, []SkillDocumentedPracticeObservation{pair}), "reviewable", []domain.OperationID{"help", "practice"}},
		{"exact triple", build([]SkillLearningObservation{triple}, nil), "reviewable", []domain.OperationID{"failed", "help", "practice"}},
		{"not rank", build([]SkillLearningObservation{triple}, []SkillDocumentedPracticeObservation{pair}), "ambiguous", nil},
		{"two pairs", build(nil, []SkillDocumentedPracticeObservation{pair, pair}), "ambiguous", nil},
		{"duplicate witness", build(nil, []SkillDocumentedPracticeObservation{{CommandDigest: d, Help: pair.Help, Practice: pair.Help}}), "unconfirmed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ids, status := learningCompletionSelect(tc.r)
			if status != tc.want || !reflect.DeepEqual(ids, tc.ids) || status == "reviewable" && got != d || status != "reviewable" && got != "" {
				t.Fatal("bad selection", status, ids)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		change func(*SkillLearningReview)
	}{
		{"partial", func(r *SkillLearningReview) { r.Coverage = "partial" }},
		{"pair partial", func(r *SkillLearningReview) { r.DocumentedPractice.Coverage = "partial" }},
		{"missing pair projection", func(r *SkillLearningReview) { r.DocumentedPractice = nil }},
		{"wrong observation status", func(r *SkillLearningReview) { r.Status = "observed_needs_independent_review" }},
		{"wrong pair status", func(r *SkillLearningReview) { r.DocumentedPractice.Status = "none_observed" }},
		{"not review", func(r *SkillLearningReview) { r.ReviewOnly = false }},
		{"candidate already", func(r *SkillLearningReview) { r.CandidateCreated = true }},
		{"effect claim", func(r *SkillLearningReview) { r.EffectNotMeasured = false }},
		{"task source", func(r *SkillLearningReview) { r.Source = &AcceptedTaskCriterion{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := build(nil, []SkillDocumentedPracticeObservation{pair})
			tc.change(&r)
			if d, ids, status := learningCompletionSelect(r); d != "" || ids != nil || status != "unconfirmed" {
				t.Fatal("unsafe selected")
			}
		})
	}
	x := (Service{}).ReviewCompletedRunLearningAuthorDraft(context.Background(), nil, "")
	if x.Status != "unconfirmed" || x.Draft != nil || !x.ReviewOnly || !x.EffectNotMeasured {
		t.Fatal("nil preparation gave draft")
	}
	b, e := json.Marshal(x)
	if e != nil || strings.Contains(string(b), "\"draft\"") {
		t.Fatal("unconfirmed produced draft", e)
	}
}

func TestLearningCompletionConfigPinDoesNotAcceptReplacement(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "config.yaml")
	raw := []byte("version: 2\npreset: coding\nprovider:\n  id: custom\n  base_url: http://127.0.0.1:1/v1\n  model: fixture\n")
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(path, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	pin, e := readLearningCompletionConfigPin(path, cfg)
	if e != nil || !pin.current(cfg) {
		t.Fatal("exact config rejected", e)
	}
	replacement := filepath.Join(dir, "replacement.yaml")
	if e := os.WriteFile(replacement, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(replacement, path); e != nil {
		t.Fatal(e)
	}
	if pin.current(cfg) {
		t.Fatal("byte-identical but physically different target config accepted")
	}
	alias := filepath.Join(dir, "alias.yaml")
	if e := os.Symlink(path, alias); e != nil {
		t.Fatal(e)
	}
	if _, e := readLearningCompletionConfigPin(alias, cfg); e == nil {
		t.Fatal("target config symlink accepted")
	}
}

func TestLearningCompletionSelectionInputContract(t *testing.T) {
	q := LearningCompletionReviewSelection{CandidateName: "fixture", CheckID: "check", MaxModelRequests: 4, SourceConfigPath: "/source/config.yaml", TargetConfigPath: "/target/config.yaml"}
	if !q.Valid() {
		t.Fatal("valid exact selection")
	}
	for _, tc := range []func(*LearningCompletionReviewSelection){
		func(q *LearningCompletionReviewSelection) { q.CandidateName = "../foo" },
		func(q *LearningCompletionReviewSelection) { q.CheckID = "bad/check" },
		func(q *LearningCompletionReviewSelection) { q.MaxModelRequests = 0 },
		func(q *LearningCompletionReviewSelection) { q.MaxModelRequests = 65 },
		func(q *LearningCompletionReviewSelection) { q.SourceConfigPath = "relative" },
		func(q *LearningCompletionReviewSelection) { q.TargetConfigPath = "/a/../b" },
	} {
		p := q
		tc(&p)
		if p.Valid() {
			t.Fatal("invalid exact selection accepted")
		}
	}
}
