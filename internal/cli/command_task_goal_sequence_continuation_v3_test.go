package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
)

func TestGoalBoundedSequenceCLIExactFlagsV3(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "review.json")
	common := []string{file, "--workspace", root, "--state-dir", root, "--json"}
	add := func(a []string, v ...string) []string { return append(append([]string(nil), a...), v...) }
	review := add(common, "--total-model-requests", "20")
	sha := "sha256:" + strings.Repeat("a", 64)
	base := add(common, "--expect-review-digest", sha)
	grant := add(base, "--accepted-at", "2026-01-01T00:00:00Z", "--expires-at", "2026-01-01T00:15:00Z", "--reason", "明确原有限许可")
	pinned := add(base, "--expect-grant-digest", sha)
	for _, v := range []struct {
		action string
		args   []string
	}{{goalSequenceReviewActionV3, review}, {goalSequenceGrantActionV3, grant}, {goalSequenceWatchActionV3, pinned}, {goalSequenceReadActionV3, pinned}, {goalSequenceReadActionV3, grant}} {
		if p, ok := parseGoalSequenceCLIArgsV3(v.action, v.args); !ok || p.file != file || !p.json {
			t.Fatal("valid exact route rejected", v.action)
		}
	}
	for _, v := range []struct {
		action string
		args   []string
	}{{goalSequenceReviewActionV3, add(review, "--total-model-requests", "20")}, {goalSequenceReviewActionV3, add(review, "--b-max-model-requests", "5")}, {goalSequenceReviewActionV3, add(common, "--total-model-requests", "1")}, {goalSequenceReviewActionV3, add(common, "--total-model-requests", "9007199254740992")}, {goalSequenceReviewActionV3, add(common, "--total-model-requests", "020")}, {goalSequenceWatchActionV3, grant}, {goalSequenceWatchActionV3, add(pinned, "--duration", "60")}, {goalSequenceReadActionV3, add(grant, "--expect-grant-digest", sha)}, {goalSequenceReadActionV3, base}, {goalSequenceGrantActionV3, pinned}, {goalSequenceGrantActionV3, add(grant, "--allow-model")}} {
		if _, ok := parseGoalSequenceCLIArgsV3(v.action, v.args); ok {
			t.Fatal("unexpected authority/shape admitted", v)
		}
	}
}
func TestGoalBoundedSequenceCLIReviewAndClaimShapeV3(t *testing.T) {
	var r app.GoalSequenceContinuationReviewV3
	if e := json.Unmarshal([]byte(`{"version":3,"review_only":true,"original":{"sequence":{"candidates":[{},{}]}},"tail":[{}]}`), &r); e != nil {
		t.Fatal(e)
	}
	r.ScopeDigest = "sha256:" + strings.Repeat("a", 64)
	var e error
	r.Digest, e = canonicaljson.Fingerprint("yifold.goal-sequence-continuation.review.v3", r)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := decodeGoalSequenceReviewV3(raw, r.Digest); !ok {
		t.Fatal("canonical v3 review rejected")
	}
	for _, bad := range [][]byte{bytes.Replace(raw, []byte(`"version":3`), []byte(`"version":3,"version":3`), 1), bytes.Replace(raw, []byte(`"version":3`), []byte(`"Version":3`), 1), append(bytes.Clone(raw), []byte("{}")...), bytes.Replace(raw, []byte(r.ScopeDigest), []byte("sha256:"+strings.Repeat("b", 64)), 1)} {
		if _, ok := decodeGoalSequenceReviewV3(bad, r.Digest); ok {
			t.Fatal("malformed review accepted")
		}
	}
	r.Tail = []app.GoalSequenceTailItemV2{{TaskID: "b", CriterionID: "b"}, {TaskID: "c", CriterionID: "c"}, {TaskID: "d", CriterionID: "d"}}
	o := app.GoalSequenceContinuationObservationV3{Status: "claims_recorded", ReviewDigest: r.Digest, GrantDigest: r.ScopeDigest, ExpiresAt: time.Now(), Stages: []app.GoalSequenceStageObservationV2{{Ordinal: 2, TaskID: "b", CriterionID: "b", Status: "original_claim_recorded", StageDigest: r.ScopeDigest}, {Ordinal: 3, TaskID: "c", CriterionID: "c", Status: "not_claimed_at_read"}, {Ordinal: 4, TaskID: "d", CriterionID: "d", Status: "not_claimed_at_read"}}}
	if !validGoalSequenceObservationV3(r, o.GrantDigest, o) {
		t.Fatal("exact prefix omitted")
	}
	o.Stages[2].Status = "original_claim_recorded"
	o.Stages[2].StageDigest = r.ScopeDigest
	if validGoalSequenceObservationV3(r, o.GrantDigest, o) {
		t.Fatal("out-of-order claim certified")
	}
	o.Stages = o.Stages[:1]
	if validGoalSequenceObservationV3(r, o.GrantDigest, o) {
		t.Fatal("incomplete cold result certified")
	}
}
