package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
)

func TestGoalAggregateCLIExactFlagsV1(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	scope := []string{"--workspace", "/workspace", "--state-dir", "/state", "--json"}
	add := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	id := "task_1_AAAAAAAAAAAAAAAAAAAAAA"
	review := add(scope, "/handoff.json", "--integration-task", id, "--lineage", "/old.json", "--lineage", "/repaired.json")
	confirm := add(scope, "/review.json", "--expect-review-digest", sha, "--accepted-at", "2026-12-28T00:00:00Z", "--reason", "explicit human acceptance", "--allow-complete")
	read := add(scope, id, "--result-revision", "2", "--expect-review-digest", sha, "--expect-decision-digest", sha)
	for _, v := range []struct {
		action string
		args   []string
	}{{goalAggregateReviewActionV1, review}, {goalAggregateConfirmActionV1, confirm}, {goalAggregateReadActionV1, read}} {
		if _, ok := parseGoalAggregateCLIArgsV1(v.action, v.args); !ok {
			t.Fatal("exact route rejected", v.action)
		}
	}
	for _, v := range []struct {
		name, action string
		args         []string
	}{
		{"duplicate lineage", goalAggregateReviewActionV1, add(review, "--lineage", "/old.json")},
		{"final same lineage", goalAggregateReviewActionV1, add(review, "--lineage", "/handoff.json")},
		{"extra authorize", goalAggregateReviewActionV1, add(review, "--allow-complete")},
		{"duplicate workspace", goalAggregateReviewActionV1, add(review, "--workspace", "/other")},
		{"no consent", goalAggregateConfirmActionV1, confirm[:len(confirm)-1]},
		{"duplicate consent", goalAggregateConfirmActionV1, add(confirm, "--allow-complete")},
		{"no model flag", goalAggregateConfirmActionV1, add(confirm, "--max-model-requests", "1")},
		{"read no decision", goalAggregateReadActionV1, read[:len(read)-2]},
		{"read no write", goalAggregateReadActionV1, add(read, "--allow-complete")},
		{"extra config", goalAggregateReadActionV1, add(read, "--config", "relative.yaml")},
	} {
		t.Run(v.name, func(t *testing.T) {
			if _, ok := parseGoalAggregateCLIArgsV1(v.action, v.args); ok {
				t.Fatal("invalid shape admitted")
			}
		})
	}
}
func TestGoalAggregateCLIReviewFileStrictV1(t *testing.T) {
	r := app.GoalAggregateAcceptanceReviewV1{Version: 1, ReviewOnly: true, ScopeDigest: "sha256:" + strings.Repeat("a", 64)}
	var e error
	r.Digest, e = canonicaljson.Fingerprint("yifold.goal-aggregate.review.v1", r)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := decodeGoalAggregateReviewV1(raw, r.Digest); !ok {
		t.Fatal("typed review shape")
	}
	for _, s := range []string{strings.Replace(string(raw), "\"version\":1", "\"version\":1,\"version\":1", 1), strings.Replace(string(raw), "\"version\":1", "\"Version\":1", 1),
		strings.Replace(string(raw), "\"review_only\":true", "\"review_only\":false", 1), string(raw) + "{}", string(raw[:len(raw)-1]) + ",\"unknown\":true}"} {
		if _, ok := decodeGoalAggregateReviewV1([]byte(s), r.Digest); ok {
			t.Fatal("changed review admitted")
		}
	}
	broken := append([]byte(nil), raw...)
	broken[2] = 0xff
	if _, ok := decodeGoalAggregateReviewV1(broken, r.Digest); ok {
		t.Fatal("invalid UTF8 admitted")
	}
}
