package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Pure reducer fixture: actual Journal/artifact binding is covered by the real
// headless exploration E2E; these rows test rejection after replay.
func learningTestStep(base uint64, argv []string, exit int, serial int) []domain.Event {
	id := domain.OperationID(fmt.Sprintf("op-%d", serial))
	turn := domain.TurnID("turn-1")
	result := contract.ToolResult{OK: exit == 0, Code: "ok"}
	if exit != 0 {
		result.Code = "exit_nonzero"
	}
	result.Data, _ = json.Marshal(map[string]any{"argv": argv, "cwd": ".", "exit_code": exit, "output_capped": false})
	encoded, err := contract.EncodeRedactedJSON(result)
	if err != nil {
		panic(err)
	}
	resultRef := contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(encoded)), Bytes: int64(len(encoded)), MediaType: "application/json"}
	makeEvent := func(n uint64, kind domain.EventType, payload any) domain.Event {
		raw, _ := json.Marshal(payload)
		return domain.Event{RunID: "run-1", WorkspaceHash: "sha256:" + strings.Repeat("a", 64), Seq: base + n, Type: kind, OperationID: &id, TurnID: &turn, EventHash: strings.Repeat("a", 64), Payload: raw}
	}
	terminal := domain.EventOperationSucceeded
	if exit != 0 {
		terminal = domain.EventOperationFailed
	}
	return []domain.Event{
		makeEvent(0, domain.EventToolCallProposed, map[string]any{"tool_name": "exec_command", "arguments": contract.ExecArguments{Argv: argv, CWD: ".", TimeoutMS: 1000, MaxOutputBytes: 1024}}),
		makeEvent(1, domain.EventOperationStarted, map[string]any{"tool_name": "exec_command", "side_effect_class": "process"}),
		makeEvent(2, terminal, map[string]any{"tool_name": "exec_command", "result": result, "result_ref": resultRef}),
		makeEvent(3, domain.EventToolResultAppended, result),
	}
}

func TestLearningOpportunitiesEvidenceBoundaries(t *testing.T) {
	valid := func() []domain.Event {
		e := learningTestStep(1, []string{"./unknown-cli", "--old"}, 5, 1)
		e = append(e, learningTestStep(5, []string{"./unknown-cli", "--help"}, 0, 2)...)
		return append(e, learningTestStep(9, []string{"./unknown-cli", "--new"}, 0, 3)...)
	}
	e := valid()
	got, coverage := learningObservations(e)
	if coverage != "complete" || len(got) != 1 || got[0].Failure.TerminalSequence != 3 || got[0].Help.TerminalSequence != 7 || got[0].Practice.TerminalSequence != 11 {
		t.Fatalf("unexpected pure observation %+v %s", got, coverage)
	}
	tests := map[string]func([]domain.Event) []domain.Event{
		"no failure": func(e []domain.Event) []domain.Event { return e[4:] },
		"no help":    func(e []domain.Event) []domain.Event { return append(e[:4], e[8:]...) },
		"different command": func(e []domain.Event) []domain.Event {
			return append(e[:8], learningTestStep(9, []string{"./other", "--new"}, 0, 3)...)
		},
		"same failed arguments": func(e []domain.Event) []domain.Event {
			return append(e[:8], learningTestStep(9, []string{"./unknown-cli", "--old"}, 0, 3)...)
		},
		"missing append":     func(e []domain.Event) []domain.Event { return e[:11] },
		"duplicate append":   func(e []domain.Event) []domain.Event { return append(e, e[11]) },
		"cancelled practice": func(e []domain.Event) []domain.Event { e[10].Type = domain.EventOperationCancelled; return e },
		"missing terminal artifact": func(e []domain.Event) []domain.Event {
			var p map[string]any
			_ = json.Unmarshal(e[10].Payload, &p)
			delete(p, "result_ref")
			e[10].Payload, _ = json.Marshal(p)
			return e
		},
		"different appended result": func(e []domain.Event) []domain.Event { e[11].Payload = []byte(`{"ok":false}`); return e },
		"secret env reference": func(e []domain.Event) []domain.Event {
			var p map[string]any
			_ = json.Unmarshal(e[8].Payload, &p)
			a := p["arguments"].(map[string]any)
			a["env_refs"] = map[string]string{"API_KEY": "synthetic"}
			e[8].Payload, _ = json.Marshal(p)
			return e
		},
		"shell wrapper": func(e []domain.Event) []domain.Event {
			x := learningTestStep(1, []string{"/bin/sh", "--old"}, 5, 1)
			x = append(x, learningTestStep(5, []string{"/bin/sh", "--help"}, 0, 2)...)
			return append(x, learningTestStep(9, []string{"/bin/sh", "--new"}, 0, 3)...)
		},
	}
	for _, field := range []string{"sha256", "bytes", "media_type"} {
		field := field
		tests["wrong_result_ref_"+field] = func(e []domain.Event) []domain.Event {
			var payload map[string]any
			_ = json.Unmarshal(e[10].Payload, &payload)
			ref := payload["result_ref"].(map[string]any)
			switch field {
			case "sha256":
				ref[field] = "sha256:" + strings.Repeat("b", 64)
			case "bytes":
				ref[field] = ref[field].(float64) + 1
			case "media_type":
				ref[field] = "text/plain"
			}
			e[10].Payload, _ = json.Marshal(payload)
			return e
		}
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			g, c := learningObservations(mutate(valid()))
			if len(g) != 0 || c != "complete" {
				t.Fatalf("false learning opportunity %+v %s", g, c)
			}
		})
	}
	if g, c := learningObservations(make([]domain.Event, maxLearningObservationEvents+1)); len(g) != 0 || c != "unconfirmed" {
		t.Fatal("unbounded source classified complete")
	}
}
