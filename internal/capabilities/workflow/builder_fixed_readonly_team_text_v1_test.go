package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestCompileFixedReadOnlyTeamTextV1Deterministic(t *testing.T) {
	raw := []byte(` {"analyse_b":"核对 second  value","analyse_a":"Read \"quoted\" first"} `)
	// JSON quoted text is input data, not a new node or instruction.
	out, err := CompileFixedReadOnlyTeamTextV1(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte(`{"name":"Read-only team evidence review","nodes":[{"id":"analyse-a","kind":"analyse","goal":"Read \"quoted\" first"},{"id":"analyse-b","kind":"analyse","goal":"核对 second  value"},{"id":"summarize","kind":"summarize","goal":"Summarize and compare evidence from both independent read-only analyses. Identify disagreements and unverified claims; do not claim acceptance.","depends_on":["analyse-a","analyse-b"]},{"id":"human","kind":"human","goal":"Review the combined evidence and explicitly decide whether to accept or reject it.","depends_on":["summarize"]}]}`)
	if !bytes.Equal(out, want) {
		t.Fatal("host compiled different graph", string(out))
	}
	other, err := CompileFixedReadOnlyTeamTextV1([]byte(`{"analyse_a":"Read \"quoted\" first","analyse_b":"核对 second  value"}`))
	if err != nil || !bytes.Equal(out, other) {
		t.Fatal("semantic member order changed", err)
	}
	w := builderParallelDigestV1("synthetic isolated workspace")
	intent := "Review the synthetic selected sources"
	// 原通用入口仍拒绝两文本输入；只有显式新合同先编译，且仍经过通用图审阅。
	if _, err := ReviewBuilderDraft(w, intent, raw); err == nil {
		t.Fatal("generic proposal contract unexpectedly enlarged")
	}
	review, err := ReviewBuilderDraft(w, intent, out)
	if err != nil || !review.ReviewOnly || !ValidFixedReadOnlyTeamGraphV1(review.Draft) || !reflect.DeepEqual(review.Waves, [][]string{{"analyse-a", "analyse-b"}, {"summarize"}, {"human"}}) {
		t.Fatal("fixed draft fails original review", err)
	}
	restored, err := RestoreBuilderDraft(w, review.IntentDigest, out)
	if err != nil || !reflect.DeepEqual(restored, review) {
		t.Fatal("historical exact graph mismatch", err)
	}
	for _, mutate := range []func(*BuilderDraft){
		func(d *BuilderDraft) { d.Name = "other" },
		func(d *BuilderDraft) { d.Nodes[0].Goal = " leading" },
		func(d *BuilderDraft) { d.Nodes[1].Goal = d.Nodes[0].Goal },
		func(d *BuilderDraft) { d.Nodes[0].DependsOn = []string{"analyse-b"} },
		func(d *BuilderDraft) { d.Nodes[0].ID = "different" },
		func(d *BuilderDraft) { d.Nodes[2].Goal = "different summary" },
		func(d *BuilderDraft) { d.Nodes[2].DependsOn = []string{"analyse-b"} },
		func(d *BuilderDraft) { d.Nodes[3].Goal = "approved already" },
		func(d *BuilderDraft) { d.SuggestedIntervalMinutes = 1 },
	} {
		var d BuilderDraft
		if err = json.Unmarshal(out, &d); err != nil {
			t.Fatal(err)
		}
		mutate(&d)
		if ValidFixedReadOnlyTeamGraphV1(d) {
			t.Fatal("tampered historical topology accepted")
		}
	}
}

func TestCompileFixedReadOnlyTeamTextV1Bounds(t *testing.T) {
	for _, tc := range []struct{ name, raw, issue string }{
		{"empty", "", "text_plan_bounds"},
		{"raw_over", strings.Repeat("x", BuilderProposalLimit+1), "text_plan_bounds"},
		{"bad_utf8", string([]byte{0xff}), "text_plan_bounds"},
		{"malformed", `{"analyse_a":`, "text_plan_schema"},
		{"array", `["A","B"]`, "text_plan_schema"},
		{"null", `null`, "text_plan_schema"},
		{"missing", `{"analyse_a":"A"}`, "text_plan_schema"},
		{"extra", `{"analyse_a":"A","analyse_b":"B","unknown_fixture_marker":"C"}`, "text_plan_schema"},
		{"wrong_key", `{"analyse_a":"A","unknown_fixture_marker":"B"}`, "text_plan_schema"},
		{"duplicate", `{"analyse_a":"A","analyse_a":"hidden_fixture_marker","analyse_b":"B"}`, "text_plan_schema"},
		{"trailing", `{"analyse_a":"A","analyse_b":"B"}{}`, "text_plan_schema"},
		{"null_root", `{"analyse_a":null,"analyse_b":"B"}`, "text_plan_schema"},
		{"number", `{"analyse_a":1,"analyse_b":"B"}`, "text_plan_schema"},
		{"object", `{"analyse_a":{"goal":"A"},"analyse_b":"B"}`, "text_plan_schema"},
		{"empty_root", `{"analyse_a":"","analyse_b":"B"}`, "text_plan_bounds"},
		{"leading_space", `{"analyse_a":" A","analyse_b":"B"}`, "text_plan_bounds"},
		{"trailing_space", `{"analyse_a":"A ","analyse_b":"B"}`, "text_plan_bounds"},
		{"control", `{"analyse_a":"A\nC","analyse_b":"B"}`, "text_plan_bounds"},
		{"bidi", `{"analyse_a":"A\u202eC","analyse_b":"B"}`, "text_plan_bounds"},
		{"line_separator", `{"analyse_a":"A\u2028C","analyse_b":"B"}`, "text_plan_bounds"},
		{"paragraph_separator", `{"analyse_a":"A","analyse_b":"B\u2029C"}`, "text_plan_bounds"},
		{"surrogate", `{"analyse_a":"A\ud800C","analyse_b":"B"}`, "text_plan_bounds"},
		{"redacted", `{"analyse_a":"sk-abcdefghijklmnop","analyse_b":"B"}`, "text_plan_bounds"},
		{"too_long", `{"analyse_a":"` + strings.Repeat("x", BuilderNodeTextLimit+1) + `","analyse_b":"B"}`, "text_plan_bounds"},
		{"same", `{"analyse_a":"Same","analyse_b":"S\u0061me"}`, "text_plan_root_conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := CompileFixedReadOnlyTeamTextV1([]byte(tc.raw))
			if err == nil || out != nil || !errors.Is(err, ErrConflict) || FixedReadOnlyTeamTextIssue(err) != tc.issue || !ValidFixedReadOnlyTeamTextIssue(tc.issue) ||
				strings.Contains(err.Error(), "fixture_marker") || strings.Contains(err.Error(), "sk-") {
				t.Fatal("unsafe fixed text rejection", err)
			}
		})
	}
	if ValidFixedReadOnlyTeamTextIssue("") || ValidFixedReadOnlyTeamTextIssue("arbitrary_provider_reason") || FixedReadOnlyTeamTextIssue(ErrConflict) != "" {
		t.Fatal("open issue vocabulary")
	}
	limit := strings.Repeat("中", 170) + "ab"
	if len(limit) != 512 {
		t.Fatal("fixture byte length", len(limit))
	}
	raw, _ := json.Marshal(map[string]string{"analyse_a": limit, "analyse_b": "B"})
	out, err := CompileFixedReadOnlyTeamTextV1(raw)
	var d BuilderDraft
	if err != nil || json.Unmarshal(out, &d) != nil || d.Nodes[0].Goal != limit || !ValidFixedReadOnlyTeamGraphV1(d) {
		t.Fatal("exact UTF8 bound rejected or truncated", err)
	}
}
