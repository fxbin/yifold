package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestBuilderProposalIssueB107UnknownMember(t *testing.T) {
	w := builderParallelDigestV1("isolated workspace")
	raw := []byte(`{"name":"Safe","nodes":[{"id":"a","kind":"analyse","goal":"Read first"},{"id":"h","kind":"human","goal":"Review","depends_on":["a"],"unrecognized_fixture_member":"synthetic"}]}`)
	_, err := ReviewBuilderDraft(w, "Inspect fixture only", raw)
	if err == nil || !errors.Is(err, ErrConflict) || err.Error() != fmt.Sprintf("%v: unexpected builder proposal field or shape", ErrConflict) {
		t.Fatal("old rejection contract changed", err)
	}
	var issue interface{ builderProposalIssue() string }
	if !errors.As(err, &issue) || issue.builderProposalIssue() != "proposal_unknown_member" {
		t.Fatal("rejected proposal lacks bounded structural issue")
	}
}

func TestBuilderProposalIssueB107ClosedVocabulary(t *testing.T) {
	w := builderParallelDigestV1("isolated workspace")
	intent := "Inspect fixture only"
	digest := builderParallelDigestV1(intent)
	shape := fmt.Sprintf("%v: unexpected builder proposal field or shape", ErrConflict)
	bounds := fmt.Sprintf("%v: invalid builder bounds", ErrConflict)
	graph := fmt.Sprintf("%v: builder graph needs a valid acyclic dependency and a single terminal human gate", ErrConflict)
	for _, tc := range []struct {
		name, raw, issue, message string
		restore                   bool
	}{
		{"bounds_empty", "", "proposal_bounds", shape, false},
		{"bounds_long", strings.Repeat("x", BuilderProposalLimit+1), "proposal_bounds", shape, false},
		{"bounds_utf8", string([]byte{0xff}), "proposal_bounds", shape, false},
		{"json_invalid", `{"name":`, "proposal_json_members", shape, false},
		{"json_non_object", `[]`, "proposal_json_members", shape, false},
		{"json_duplicate", `{"name":"fixture","name":"hidden_marker_fixture","nodes":[]}`, "proposal_json_members", shape, false},
		{"shape_nodes", `{"name":"fixture","nodes":true}`, "proposal_shape", shape, false},
		{"unknown_top", `{"name":"fixture","nodes":[],"hidden_marker_fixture":true}`, "proposal_unknown_member", shape, false},
		{"typed_name", `{"name":12,"nodes":[]}`, "proposal_typed_schema", shape, false},
		{"typed_goal", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":true}]}`, "proposal_typed_schema", shape, false},
		{"trailing_restore", `{"name":"fixture","nodes":[]} {}`, "proposal_trailing", ErrConflict.Error(), true},
		{"name_empty", `{"name":" ","nodes":[]}`, "draft_name", bounds, false},
		{"node_count", `{"name":"fixture","nodes":[]}`, "draft_node_count", bounds, false},
		{"interval", `{"name":"fixture","suggested_interval_minutes":1441,"nodes":[{},{}]}`, "draft_interval", bounds, false},
		{"bad_id", `{"name":"fixture","nodes":[{"id":"bad ID","kind":"analyse","goal":"Goal"},{"id":"h","kind":"human","goal":"Review","depends_on":["bad ID"]}]}`, "node_id", graph, false},
		{"duplicate_id", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"Goal"},{"id":"a","kind":"human","goal":"Review","depends_on":["a"]}]}`, "node_id", graph, false},
		{"goal_empty", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":""},{"id":"h","kind":"human","goal":"Review","depends_on":["a"]}]}`, "node_text", graph, false},
		{"kind", `{"name":"fixture","nodes":[{"id":"a","kind":"execute","goal":"Goal"},{"id":"h","kind":"human","goal":"Review","depends_on":["a"]}]}`, "node_kind", graph, false},
		{"unknown_dependency", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"Goal"},{"id":"h","kind":"human","goal":"Review","depends_on":["hidden_marker_fixture"]}]}`, "node_dependency", graph, false},
		{"duplicate_dependency", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"One"},{"id":"b","kind":"analyse","goal":"Two"},{"id":"h","kind":"human","goal":"Review","depends_on":["a","a"]}]}`, "node_dependency", graph, false},
		{"human_missing", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"Goal"},{"id":"b","kind":"summarize","goal":"Review","depends_on":["a"]}]}`, "human_gate", graph, false},
		{"human_multiple", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"Goal"},{"id":"h","kind":"human","goal":"Review","depends_on":["a"]},{"id":"h2","kind":"human","goal":"Review again","depends_on":["a"]}]}`, "human_gate", graph, false},
		{"human_root", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"Goal"},{"id":"h","kind":"human","goal":"Review"}]}`, "human_gate", graph, false},
		{"detached_leaf", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"One"},{"id":"b","kind":"analyse","goal":"Two"},{"id":"h","kind":"human","goal":"Review","depends_on":["a"]}]}`, "graph_terminal", graph, false},
		{"cycle", `{"name":"fixture","nodes":[{"id":"a","kind":"analyse","goal":"One","depends_on":["b"]},{"id":"b","kind":"analyse","goal":"Two","depends_on":["a"]},{"id":"h","kind":"human","goal":"Review","depends_on":["a"]}]}`, "graph_cycle", graph, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			if tc.restore {
				_, err = RestoreBuilderDraft(w, digest, []byte(tc.raw))
			} else {
				_, err = ReviewBuilderDraft(w, intent, []byte(tc.raw))
			}
			if err == nil || !errors.Is(err, ErrConflict) || err.Error() != tc.message || strings.Contains(err.Error(), "hidden_marker_fixture") {
				t.Fatal("old safe rejection changed", err)
			}
			if issue := BuilderProposalIssue(fmt.Errorf("outer: %w", err)); issue != tc.issue || !ValidBuilderProposalIssue(issue) {
				t.Fatal("wrong safe issue", issue)
			}
		})
	}
	for _, wrong := range []error{nil, ErrConflict, errors.New("proposal_unknown_member")} {
		if BuilderProposalIssue(wrong) != "" {
			t.Fatal("unrelated error inferred")
		}
	}
	if ValidBuilderProposalIssue("") || ValidBuilderProposalIssue("hidden_marker_fixture") {
		t.Fatal("open issue vocabulary")
	}
	_, err := ReviewBuilderDraft(w, "", []byte(`{}`))
	if err == nil || BuilderProposalIssue(err) != "" {
		t.Fatal("intent failure misattributed to proposal", err)
	}
	_, err = RestoreBuilderDraft("bad", digest, []byte(`{}`))
	if err == nil || BuilderProposalIssue(err) != "" {
		t.Fatal("scope failure misattributed", err)
	}
}

func TestBuilderProposalIssueB107OriginalAcceptedGraph(t *testing.T) {
	w := builderParallelDigestV1("isolated workspace")
	intent := "Inspect fixture only"
	raw := []byte(`{"name":"  Fixture  ","nodes":[{"id":"h","kind":"human","goal":"Review","depends_on":["b","a"]},{"id":"b","kind":"analyse","goal":"Two"},{"id":"a","kind":"analyse","goal":"  One  "}]}`)
	v, err := ReviewBuilderDraft(w, intent, raw)
	if err != nil || BuilderProposalIssue(err) != "" {
		t.Fatal(err)
	}
	// 原旧规范化 body / domain hash 口径的独立实际精确字节。
	want := []byte(`{"name":"Fixture","nodes":[{"id":"a","kind":"analyse","goal":"One"},{"id":"b","kind":"analyse","goal":"Two"},{"id":"h","kind":"human","goal":"Review","depends_on":["a","b"]}]}`)
	got, err := json.Marshal(v.Draft)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("accepted graph bytes drifted", err, string(got))
	}
	wantDigest := builderParallelDigestV1("yifold-builder-graph-v1\x00" + w + "\x00" + strings.TrimPrefix(v.IntentDigest, "sha256:") + "\x00" + string(want))
	if v.Digest != wantDigest || !reflect.DeepEqual(v.Waves, [][]string{{"a", "b"}, {"h"}}) || !v.ReviewOnly {
		t.Fatal("accepted digest/waves drift", v)
	}
	oldRaw := bytes.Replace(raw, []byte(`"name":"  Fixture  "`), []byte(`"name":"old","name":"  Fixture  "`), 1)
	if _, err := ReviewBuilderDraft(w, intent, oldRaw); BuilderProposalIssue(err) != "proposal_json_members" {
		t.Fatal("new proposal duplicate accepted")
	}
	// Restore 是历史另一路，保留旧 typed decode 语义；不要借诊断扩大或收紧旧历史。
	restored, err := RestoreBuilderDraft(w, v.IntentDigest, oldRaw)
	if err != nil || !reflect.DeepEqual(restored, v) {
		t.Fatal("legacy restore contract changed", err)
	}
}
