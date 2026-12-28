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

// 合成 reducer 输入仅验证边界；真实两份帮助、Journal、制品和独立许可由E2E核实。
func nestedPracticeHelpFixture(t *testing.T, seq uint64, argv []string, help string, id int) []domain.Event {
	t.Helper()
	es := learningTestStep(seq, argv, 0, id)
	var terminal struct {
		ToolName  string              `json:"tool_name"`
		Result    contract.ToolResult `json:"result"`
		ResultRef contract.Ref        `json:"result_ref"`
	}
	if json.Unmarshal(es[2].Payload, &terminal) != nil {
		t.Fatal("fixture terminal")
	}
	var data map[string]any
	if json.Unmarshal(terminal.Result.Data, &data) != nil {
		t.Fatal("fixture output")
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
func nestedPracticeFixture(t *testing.T, root, middle string, mid, practice []string) []domain.Event {
	t.Helper()
	events := documentedPracticeHelpStep(t, 1, "./fixture", root, 1)
	events = append(events, nestedPracticeHelpFixture(t, 5, mid, middle, 2)...)
	return append(events, learningTestStep(9, practice, 0, 3)...)
}
func TestDocumentedNestedPracticeExactTwoLevels(t *testing.T) {
	const root = "Usage: fixture GROUP COMMAND ARG\nCommands:\n  catalog  Browse routines\n"
	const middle = "Usage: fixture catalog COMMAND ARG\nCommands:\n  measure  Measure lines\n"
	mid := []string{"./fixture", "catalog", "--help"}
	practice := []string{"./fixture", "catalog", "measure", "private-demo", "--literal", "other"}
	g := nestedPracticeFixture(t, root, middle, mid, practice)
	new := documentedPracticeObservations(g)
	old, c := learningObservations(g)
	if len(old) != 0 || c != "complete" || new.Coverage != "complete" || new.Status != "observed_needs_independent_review" || len(new.Observations) != 1 {
		t.Fatalf("exact three success observation %+v", new)
	}
	w := new.Observations[0]
	if w.CommandDigest != documentedNestedPracticeDigest("./fixture") || w.CommandDigest == documentedPracticeDigest("./fixture") || w.GroupHelp == nil || w.Help.TerminalSequence != 3 || w.GroupHelp.TerminalSequence != 7 || w.Practice.TerminalSequence != 11 {
		t.Fatal("wrong independent receipt or witnesses")
	}
	if shape, ok := documentedNestedPracticeArgumentShape(practice, root, middle); !ok || !reflect.DeepEqual(shape, []string{"./fixture", "catalog", "measure", "<ARG_1>", "<ARG_2>", "<ARG_3>"}) {
		t.Fatal("wrong two literal safe shape", shape)
	}
	if shape, ok := documentedNestedPracticeArgumentShape(practice[:3], root, middle); !ok || !reflect.DeepEqual(shape, []string{"./fixture", "catalog", "measure"}) {
		t.Fatal("documented direct leaf without later args no shape")
	}
	raw, e := json.Marshal(new)
	if e != nil || strings.Contains(string(raw), "failure") || strings.Contains(string(raw), "private-demo") || strings.Contains(string(raw), "catalog") || strings.Contains(string(raw), "Measure lines") {
		t.Fatal("raw help/args or invented failure leaked")
	}
	args := contract.ExecArguments{Argv: practice, CWD: "."}
	if got, ok := documentedPracticeGroupHelp(g, *w.GroupHelp, args); !ok || got != middle {
		t.Fatal("exact group recheck missing")
	}
	bad := *w.GroupHelp
	bad.TerminalEventHash = strings.Repeat("b", 64)
	if _, ok := documentedPracticeGroupHelp(g, bad, args); ok {
		t.Fatal("wrong group help hash accepted")
	}
	bad = *w.GroupHelp
	bad.AppendedSequence++
	if _, ok := documentedPracticeGroupHelp(g, bad, args); ok {
		t.Fatal("wrong group append accepted")
	}
	wrong := args
	wrong.Argv = append([]string{}, practice...)
	wrong.Argv[1] = "other"
	if _, ok := documentedPracticeGroupHelp(g, *w.GroupHelp, wrong); ok {
		t.Fatal("other group help used")
	}
	for _, tc := range []struct {
		name, root, midhelp string
		mid, practice       []string
	}{
		{"root prose", "Usage: catalog", middle, mid, practice},
		{"root wrong", "Commands:\n  catalogs  Other\n", middle, mid, practice},
		{"root duplicate", root + "  catalog  Another\n", middle, mid, practice},
		{"group case", root, middle, []string{"./fixture", "Catalog", "--help"}, practice},
		{"group different", root, middle, []string{"./fixture", "other", "--help"}, practice},
		{"group help extra arg", root, middle, []string{"./fixture", "catalog", "--help", "extra"}, practice},
		{"group help flags", root, middle, []string{"./fixture", "--help", "catalog"}, practice},
		{"group help prose", root, "Usage: measure lines", mid, practice},
		{"leaf prefix", root, "Commands:\n  measurement  Other\n", mid, practice},
		{"leaf case", root, "Commands:\n  Measure  Other\n", mid, practice},
		{"leaf duplicate", root, middle + "  measure  Duplicate\n", mid, practice},
		{"leaf alias", root, "Commands:\n  measure, m  Other\n", mid, practice},
		{"leaf sensitive", root, "Commands:\n  authkey  Other\n", mid, []string{"./fixture", "catalog", "authkey", "x"}},
		{"group sensitive", "Commands:\n  token  Other\n", middle, []string{"./fixture", "token", "--help"}, []string{"./fixture", "token", "measure", "x"}},
		{"leaf help", root, "Commands:\n  help  Other\n", mid, []string{"./fixture", "catalog", "help"}},
		{"second help", root, middle, mid, []string{"./fixture", "catalog", "measure", "--help"}},
		{"assigned help", root, middle, mid, []string{"./fixture", "catalog", "measure", "--help=true"}},
		{"assigned version", root, middle, mid, []string{"./fixture", "catalog", "measure", "--version=1"}},
		{"leaf assignment", root, middle, mid, []string{"./fixture", "catalog", "measure=secret", "x"}},
		{"undocumented hidden", root, middle, mid, []string{"./fixture", "catalog", "hidden", "x"}},
		{"different executable", root, middle, []string{"./other", "catalog", "--help"}, practice},
		{"too deep without leaf", root, "Commands:\n  another  Other\n", mid, practice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := documentedPracticeObservations(nestedPracticeFixture(t, tc.root, tc.midhelp, tc.mid, tc.practice))
			for _, o := range got.Observations {
				if o.GroupHelp != nil {
					t.Fatalf("unsafe nested row: %+v", o)
				}
			}
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func([]domain.Event) []domain.Event
	}{
		{"no middle", func(e []domain.Event) []domain.Event { return append(e[:4], e[8:]...) }},
		{"duplicate group", func(e []domain.Event) []domain.Event {
			return append(e, nestedPracticeHelpFixture(t, 13, mid, middle, 4)...)
		}},
		{"other same exec", func(e []domain.Event) []domain.Event {
			return append(e, learningTestStep(13, []string{"./fixture", "unknown", "x"}, 0, 4)...)
		}},
		{"failed group", func(e []domain.Event) []domain.Event {
			return append(append(e[:4], learningTestStep(5, mid, 2, 2)...), e[8:]...)
		}},
		{"missing append", func(e []domain.Event) []domain.Event { return append(e[:7], e[8:]...) }},
		{"group reconciled", func(e []domain.Event) []domain.Event { e[6].Type = domain.EventOperationReconciled; return e }},
		{"group duplicate terminal", func(e []domain.Event) []domain.Event { return append(e, e[6]) }},
		{"group overlapped", func(e []domain.Event) []domain.Event { e[7].Seq = 10; return e }},
		{"group different cwd", func(e []domain.Event) []domain.Event {
			var p struct {
				ToolName  string                 `json:"tool_name"`
				Arguments contract.ExecArguments `json:"arguments"`
			}
			_ = json.Unmarshal(e[4].Payload, &p)
			p.Arguments.CWD = "different"
			e[4].Payload, _ = json.Marshal(p)
			return e
		}},
		{"extra unknown proposal", func(e []domain.Event) []domain.Event {
			return append(e, learningTestStep(13, []string{"./fixture", "catalog", "measure", "later"}, 0, 4)[:1]...)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := documentedPracticeObservations(tc.mutate(nestedPracticeFixture(t, root, middle, mid, practice)))
			for _, o := range got.Observations {
				if o.GroupHelp != nil {
					t.Fatal("ambiguous/incomplete nested row")
				}
			}
		})
	}
	// No middle help: old B98 may still observe a first-level hint but not infer/claim the second.
	pair := append(g[:4], learningTestStep(5, practice, 0, 4)...)
	r := documentedPracticeObservations(pair)
	if len(r.Observations) != 1 || r.Observations[0].GroupHelp != nil || r.Observations[0].CommandDigest != documentedPracticeDigest("./fixture") {
		t.Fatal("old two-step selection changed")
	}
	type oldWire struct {
		CommandDigest string               `json:"command_digest"`
		Help          SkillLearningWitness `json:"help"`
		Practice      SkillLearningWitness `json:"practice"`
	}
	row := r.Observations[0]
	before, _ := json.Marshal(oldWire{row.CommandDigest, row.Help, row.Practice})
	after, _ := json.Marshal(row)
	if !bytes.Equal(before, after) {
		t.Fatal("old B98 observation/draft bytes changed")
	}
	triple := append(learningTestStep(1, []string{"./fixture", "obsolete", "x"}, 2, 5), append(documentedPracticeHelpStep(t, 5, "./fixture", root, 6), learningTestStep(9, practice, 0, 7)...)...)
	legacy, c := learningObservations(triple)
	if len(legacy) != 1 || c != "complete" || len(documentedPracticeObservations(triple).Observations) != 0 {
		t.Fatal("old triple or claim separation changed")
	}
}
