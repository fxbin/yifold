package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// 合成 reducer 输入；真实 Journal/制品/审批由 independent E2E 核验。
func documentedPracticeHelpStep(t *testing.T, seq uint64, command, help string, id int) []domain.Event {
	t.Helper()
	es := learningTestStep(seq, []string{command, "--help"}, 0, id)
	var terminal struct {
		ToolName  string              `json:"tool_name"`
		Result    contract.ToolResult `json:"result"`
		ResultRef contract.Ref        `json:"result_ref"`
	}
	if json.Unmarshal(es[2].Payload, &terminal) != nil {
		t.Fatal("help fixture")
	}
	var data map[string]any
	if json.Unmarshal(terminal.Result.Data, &data) != nil {
		t.Fatal("help fixture data")
	}
	data["stdout"] = help
	terminal.Result.Data, _ = json.Marshal(data)
	encoded, e := contract.EncodeRedactedJSON(terminal.Result)
	if e != nil {
		t.Fatal(e)
	}
	terminal.ResultRef.SHA256 = fmt.Sprintf("sha256:%x", sha256.Sum256(encoded))
	terminal.ResultRef.Bytes = int64(len(encoded))
	es[2].Payload, _ = json.Marshal(terminal)
	es[3].Payload, _ = json.Marshal(terminal.Result)
	return es
}
func TestDocumentedPracticeObservationExactTwoOnly(t *testing.T) {
	const help = "Usage: unknown-cli COMMAND ARG\nCommands:\n  measure  Measure lines\n"
	good := func() []domain.Event {
		return append(documentedPracticeHelpStep(t, 1, "./unknown-cli", help, 1), learningTestStep(5, []string{"./unknown-cli", "measure", "sample"}, 0, 2)...)
	}
	g := good()
	old, c := learningObservations(g)
	if len(old) != 0 || c != "complete" {
		t.Fatal("old default must not change")
	}
	new := documentedPracticeObservations(g)
	if new.Status != "observed_needs_independent_review" || new.Coverage != "complete" || len(new.Observations) != 1 || new.Observations[0].CommandDigest != documentedPracticeDigest("./unknown-cli") || new.Observations[0].Help.TerminalSequence != 3 || new.Observations[0].Practice.TerminalSequence != 7 {
		t.Fatalf("new exact pair %+v", new)
	}
	raw, e := json.Marshal(new)
	if e != nil || strings.Contains(string(raw), "failure") || strings.Contains(string(raw), "sample") || strings.Contains(string(raw), "Measure lines") {
		t.Fatal("raw input/help or invented failure leaked")
	}
	withCWD := func(e []domain.Event) []domain.Event {
		var p struct {
			ToolName  string                 `json:"tool_name"`
			Arguments contract.ExecArguments `json:"arguments"`
		}
		_ = json.Unmarshal(e[4].Payload, &p)
		p.Arguments.CWD = "other"
		e[4].Payload, _ = json.Marshal(p)
		return e
	}
	cases := map[string]func() []domain.Event{
		"failure first": func() []domain.Event {
			return append(learningTestStep(1, []string{"./unknown-cli", "old"}, 2, 3), append(documentedPracticeHelpStep(t, 5, "./unknown-cli", help, 1), learningTestStep(9, []string{"./unknown-cli", "measure", "sample"}, 0, 2)...)...)
		},
		"failed practice": func() []domain.Event {
			return append(good()[:4], learningTestStep(5, []string{"./unknown-cli", "measure", "sample"}, 5, 2)...)
		},
		"undocumented practice": func() []domain.Event {
			return append(good()[:4], learningTestStep(5, []string{"./unknown-cli", "secretly-works", "sample"}, 0, 2)...)
		},
		"different executable": func() []domain.Event {
			return append(good()[:4], learningTestStep(5, []string{"./different", "measure", "sample"}, 0, 2)...)
		},
		"different cwd": func() []domain.Event { return withCWD(good()) },
		"duplicate practice": func() []domain.Event {
			return append(good(), learningTestStep(9, []string{"./unknown-cli", "measure", "other"}, 0, 3)...)
		},
		"duplicate help": func() []domain.Event {
			return append(good(), documentedPracticeHelpStep(t, 9, "./unknown-cli", help, 3)...)
		},
		"missing append":     func() []domain.Event { return good()[:7] },
		"duplicate terminal": func() []domain.Event { e := good(); return append(e, e[6]) },
		"unknown":            func() []domain.Event { e := good(); e[6].Type = domain.EventOperationReconciled; return e },
		"no help":            func() []domain.Event { return good()[4:] },
		"prose": func() []domain.Event {
			return append(documentedPracticeHelpStep(t, 1, "./unknown-cli", "Example: measure lines", 1), good()[4:]...)
		},
		"second help": func() []domain.Event {
			return append(good()[:4], learningTestStep(5, []string{"./unknown-cli", "measure", "--help"}, 0, 2)...)
		},
		"root option": func() []domain.Event {
			return append(documentedPracticeHelpStep(t, 1, "./unknown-cli", "--measure ARG", 1), learningTestStep(5, []string{"./unknown-cli", "--measure", "sample"}, 0, 2)...)
		},
		"other unfinished proposal": func() []domain.Event {
			return append(good(), learningTestStep(9, []string{"./unknown-cli", "measure", "other"}, 0, 3)[:1]...)
		},
		"overlapped append": func() []domain.Event { e := good(); e[3].Seq = 8; return e },
	}
	for name, fn := range cases {
		t.Run(name, func(t *testing.T) {
			e := fn()
			r := documentedPracticeObservations(e)
			if len(r.Observations) != 0 {
				t.Fatalf("unsafe dual selection %+v", r)
			}
		})
	}
	// 3段与双段选择不能同时出现，原3段结果完全不变。
	triple := cases["failure first"]()
	legacy, coverage := learningObservations(triple)
	if coverage != "complete" || len(legacy) != 1 || legacy[0].CommandDigest == new.Observations[0].CommandDigest || len(documentedPracticeObservations(triple).Observations) != 0 {
		t.Fatal("same old command claim duplicated")
	}
	if again := documentedPracticeObservations(g); !reflect.DeepEqual(new, again) {
		t.Fatal("nondeterministic selector")
	}
	// 旧未选择模式JSON没有任何新字段；已有非零Original仍保留。
	var b map[string]json.RawMessage
	x, _ := json.Marshal(SkillAuthorDraft{Original: legacy[0]})
	_ = json.Unmarshal(x, &b)
	if b["original"] == nil || b["documented_practice"] != nil {
		t.Fatal("old author wire changed")
	}
	b = nil
	x, _ = json.Marshal(SkillAuthorDraft{DocumentedPractice: &new.Observations[0]})
	_ = json.Unmarshal(x, &b)
	if b["original"] != nil || b["documented_practice"] == nil {
		t.Fatal("new author invented failure")
	}
}

// Exact deployed old JSON order/field names. Existing review proof hashes are over
// these bytes, so absence of a field is not enough to establish compatibility.
func TestDocumentedPracticeLegacyWireBytes(t *testing.T) {
	type oldDraft struct {
		ReviewOnly        bool                     `json:"review_only"`
		CandidateCreated  bool                     `json:"candidate_created"`
		TaskCreated       bool                     `json:"task_created"`
		ReviewDigest      string                   `json:"review_digest"`
		CandidatePath     string                   `json:"candidate_path"`
		ConfigFingerprint string                   `json:"config_fingerprint"`
		MaxModelRequests  uint64                   `json:"max_model_requests"`
		Definition        TaskDefinition           `json:"task_definition"`
		ArgumentShape     []string                 `json:"argument_shape"`
		Original          SkillLearningObservation `json:"original"`
		SourceRunID       domain.RunID             `json:"source_run_id"`
		Source            *AcceptedTaskCriterion   `json:"source,omitempty"`
		SourceScopeDigest string                   `json:"source_scope_digest"`
		TargetScopeDigest string                   `json:"target_scope_digest"`
	}
	type oldReview struct {
		MCPLearning       *SkillMCPLearningReview    `json:"mcp_learning,omitempty"`
		RunID             domain.RunID               `json:"run_id"`
		WorkspaceHash     string                     `json:"workspace_hash"`
		Status            string                     `json:"status"`
		ReviewOnly        bool                       `json:"review_only"`
		EffectNotMeasured bool                       `json:"effect_not_measured"`
		CandidateCreated  bool                       `json:"candidate_created"`
		Coverage          string                     `json:"coverage"`
		Source            *AcceptedTaskCriterion     `json:"source,omitempty"`
		Observations      []SkillLearningObservation `json:"observations"`
	}
	old := SkillLearningObservation{CommandDigest: "sha256:" + strings.Repeat("a", 64), Failure: SkillLearningWitness{OperationID: "op-old", TerminalSequence: 3}, Help: SkillLearningWitness{OperationID: "op-help", TerminalSequence: 7}, Practice: SkillLearningWitness{OperationID: "op-practice", TerminalSequence: 11}}
	d := SkillAuthorDraft{ReviewOnly: true, CandidatePath: "candidate-skill/example/SKILL.md", ConfigFingerprint: "sha256:" + strings.Repeat("b", 64), MaxModelRequests: 4, ArgumentShape: []string{"./example", "--new", "<ARG_1>"}, Original: old, SourceRunID: "run-fixture", SourceScopeDigest: "sha256:" + strings.Repeat("c", 64), TargetScopeDigest: "sha256:" + strings.Repeat("d", 64)}
	legacy := oldDraft{d.ReviewOnly, d.CandidateCreated, d.TaskCreated, d.ReviewDigest, d.CandidatePath, d.ConfigFingerprint, d.MaxModelRequests, d.Definition, d.ArgumentShape, d.Original, d.SourceRunID, d.Source, d.SourceScopeDigest, d.TargetScopeDigest}
	x, e := json.Marshal(d)
	y, e2 := json.Marshal(legacy)
	if e != nil || e2 != nil || !bytes.Equal(x, y) {
		t.Fatal("old prepared draft JSON bytes changed")
	}
	for _, mcp := range []*SkillMCPLearningReview{nil, {}} {
		r := SkillLearningReview{MCPLearning: mcp, RunID: d.SourceRunID, WorkspaceHash: d.ConfigFingerprint, Status: "observed_needs_independent_review", ReviewOnly: true, EffectNotMeasured: true, Coverage: "complete", Observations: []SkillLearningObservation{old}}
		o := oldReview{r.MCPLearning, r.RunID, r.WorkspaceHash, r.Status, r.ReviewOnly, r.EffectNotMeasured, r.CandidateCreated, r.Coverage, r.Source, r.Observations}
		x, e = json.Marshal(r)
		y, e2 = json.Marshal(o)
		if e != nil || e2 != nil || !bytes.Equal(x, y) {
			t.Fatal("old CLI-only/MCP observation JSON bytes changed")
		}
	}
}

func TestDocumentedPracticeObservationBounds(t *testing.T) {
	var es []domain.Event
	for i := 0; i < maxLearningObservations+1; i++ {
		name := fmt.Sprintf("./fixture-%d", i)
		seq := uint64(i*8 + 1)
		es = append(es, documentedPracticeHelpStep(t, seq, name, "Commands:\n  measure  Measure lines\n", i*2+1)...)
		es = append(es, learningTestStep(seq+4, []string{name, "measure", "sample"}, 0, i*2+2)...)
	}
	r := documentedPracticeObservations(es)
	if r.Coverage != "partial" || len(r.Observations) != maxLearningObservations || r.Status != "observed_needs_independent_review" {
		t.Fatal("bounded result not explicit partial")
	}
	r = documentedPracticeObservations(make([]domain.Event, maxLearningObservationEvents+1))
	if r.Coverage != "unconfirmed" || len(r.Observations) != 0 {
		t.Fatal("over-limit source falsely confirmed")
	}
}
