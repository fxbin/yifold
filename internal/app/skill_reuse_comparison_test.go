package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func reuseComparisonQueryFixture() SkillReuseRunComparisonQuery {
	return SkillReuseRunComparisonQuery{WorkspaceHash: reuseDigest([]byte("workspace")), BaselineRunID: domain.RunID(domain.NewID("run")), VariantRunID: domain.RunID(domain.NewID("run")), SkillName: "fixture-method", SkillSHA256: reuseDigest([]byte("skill")), SkillSourceDigest: reuseDigest([]byte("source"))}
}

// Pure shape fixtures test the exact reducer only. Real Journal, frozen config
// and actual subprocess/approval evidence belong to the existing matched E2E.
func reuseComparisonEvents(t *testing.T, q SkillReuseRunComparisonQuery, variant bool) []domain.Event {
	t.Helper()
	run := q.BaselineRunID
	task := "selected fixture input"
	if variant {
		run = q.VariantRunID
		task = "$" + q.SkillName + " selected fixture input"
	}
	events := []domain.Event{}
	appendEvent := func(kind domain.EventType, turn *domain.TurnID, op *domain.OperationID, attempt *domain.AttemptID, payload any) {
		raw, e := json.Marshal(payload)
		if e != nil {
			t.Fatal(e)
		}
		seq := uint64(len(events) + 1)
		events = append(events, domain.Event{RunID: run, WorkspaceHash: q.WorkspaceHash, Seq: seq, EventHash: fmt.Sprintf("%064x", seq), Type: kind, TurnID: turn, OperationID: op, AttemptID: attempt, Payload: raw})
	}
	appendEvent(domain.EventRunCreated, nil, nil, nil, domain.RunCreatedPayload{Task: task})
	model := func(turn domain.TurnID, i int) {
		attempt := domain.AttemptID(fmt.Sprintf("attempt-%d", i))
		appendEvent(domain.EventModelRequestStarted, &turn, nil, &attempt, map[string]any{"provider": "fixture"})
		appendEvent(domain.EventModelResponseFinished, &turn, nil, &attempt, map[string]any{"text": "fixture"})
	}
	turn := domain.TurnID("turn-1")
	tool := func(i int, name string, args any, result contract.ToolResult, approve bool, fingerprint string) {
		op := domain.OperationID(fmt.Sprintf("op-%d", i))
		encoded, e := contract.EncodeRedactedJSON(result)
		if e != nil {
			t.Fatal(e)
		}
		appendEvent(domain.EventToolCallProposed, &turn, &op, nil, map[string]any{"tool_name": name, "arguments": args})
		sideEffect := "none"
		if approve {
			sideEffect = "process"
			appendEvent(domain.EventPolicyDecided, &turn, &op, nil, map[string]any{"fingerprint": fingerprint, "rule": "process_execution", "effect": "ask"})
			appendEvent(domain.EventApprovalRequested, &turn, &op, nil, map[string]any{"fingerprint": fingerprint, "rule": "process_execution"})
			appendEvent(domain.EventApprovalGranted, &turn, &op, nil, map[string]any{"fingerprint": fingerprint, "actor": "user"})
			appendEvent(domain.EventPolicyDecided, &turn, &op, nil, map[string]any{"fingerprint": fingerprint, "rule": "approved_once", "effect": "allow"})
		} else {
			appendEvent(domain.EventPolicyDecided, &turn, &op, nil, map[string]any{"fingerprint": reuseDigest([]byte("skill read")), "rule": "read_only", "effect": "allow"})
		}
		appendEvent(domain.EventOperationStarted, &turn, &op, nil, map[string]any{"tool_name": name, "side_effect_class": sideEffect})
		appendEvent(domain.EventOperationSucceeded, &turn, &op, nil, map[string]any{"tool_name": name, "result": result, "result_ref": contract.Ref{SHA256: reuseDigest(encoded), Bytes: int64(len(encoded)), MediaType: "application/json"}})
		appendEvent(domain.EventToolResultAppended, &turn, &op, nil, result)
	}
	execStep := func(i int, argv []string, stdout, fingerprint string) {
		args := contract.ExecArguments{Argv: argv, CWD: ".", TimeoutMS: 1000, MaxOutputBytes: 1024}
		out := map[string]any{"argv": argv, "cwd": ".", "backend": "host", "stdout": stdout, "stderr": "", "exit_code": 0, "output_capped": false}
		tool(i, "exec_command", args, contract.ToolSuccess(out, "done", int64(len(stdout)), reuseDigest([]byte(stdout)), false), true, fingerprint)
	}
	model(turn, 1)
	if variant {
		content := contract.SkillContent{Version: contract.SkillContentVersion, Name: q.SkillName, Description: "fixture", Scope: "user", SourceDigest: q.SkillSourceDigest, SHA256: q.SkillSHA256, Instructions: "fixture only", Resources: []contract.SkillResource{{Path: "SKILL.md", SHA256: q.SkillSHA256, Bytes: 100}}}
		tool(1, "skill", map[string]string{"name": q.SkillName}, contract.ToolSuccess(content, "loaded", int64(len(content.Instructions)), content.SHA256, false), false, "")
	} else {
		execStep(1, []string{"./fixture-cli", "--help"}, "help", reuseDigest([]byte("help basis")))
	}
	model(turn, 2)
	execStep(2, []string{"./fixture-cli", "--fixed", "b.txt"}, "alpha-b\nmarket-b\n", reuseDigest([]byte("practice basis")))
	model(turn, 3)
	appendEvent(domain.EventRunCompleted, nil, nil, nil, map[string]any{})
	return events
}

func TestSkillReuseComparisonReducer(t *testing.T) {
	q := reuseComparisonQueryFixture()
	a, ok := reduceSkillReuseComparisonArm(reuseComparisonEvents(t, q, false), q, false)
	if !ok || len(a.result.HumanApprovals) != 2 || a.result.ExternalCommands != 2 || a.result.RecordedModelAttempts != 3 || a.result.Help == nil || a.result.SkillLoad != nil {
		t.Fatalf("baseline rejected %+v", a)
	}
	b, ok := reduceSkillReuseComparisonArm(reuseComparisonEvents(t, q, true), q, true)
	if !ok || len(b.result.HumanApprovals) != 1 || b.result.ExternalCommands != 1 || b.result.RecordedModelAttempts != 3 || b.result.Help != nil || b.result.SkillLoad == nil || !matchedSkillReusePractice(a, b) {
		t.Fatalf("variant rejected %+v", b)
	}
	for _, change := range []func(*reuseComparisonArm){
		func(v *reuseComparisonArm) { v.practiceArgs.Argv = []string{"./fixture-cli", "--other", "b.txt"} },
		func(v *reuseComparisonArm) { v.practiceArgs.CWD = "other" },
		func(v *reuseComparisonArm) { v.practiceFingerprint = reuseDigest([]byte("wrong basis")) },
		func(v *reuseComparisonArm) { v.stdout = reuseDigest([]byte("other output")) },
		func(v *reuseComparisonArm) { v.stderr = reuseDigest([]byte("other error")) },
		func(v *reuseComparisonArm) { v.backend = "other" },
		func(v *reuseComparisonArm) { v.resultBytes++ },
	} {
		other := b
		change(&other)
		if matchedSkillReusePractice(a, other) {
			t.Fatal("unmatched practice accepted")
		}
	}
}

func TestSkillReuseComparisonRejectUnknownAndDrift(t *testing.T) {
	q := reuseComparisonQueryFixture()
	for _, name := range []string{"different source", "wrong original selection", "wrong approval actor", "wrong approval fingerprint", "unknown operation", "missing model terminal", "wrong run", "wrong output artifact", "duplicate operation", "no load append", "workflow-owned"} {
		t.Run(name, func(t *testing.T) {
			e := reuseComparisonEvents(t, q, true)
			query := q
			find := func(kind domain.EventType) int {
				for i, v := range e {
					if v.Type == kind {
						return i
					}
				}
				t.Fatalf("missing %s", kind)
				return -1
			}
			switch name {
			case "different source":
				query.SkillSourceDigest = reuseDigest([]byte("other"))
			case "wrong original selection":
				candidateSourceModify(t, &e[0], func(m map[string]any) { m["task"] = "no explicit skill" })
			case "wrong approval actor":
				candidateSourceModify(t, &e[find(domain.EventApprovalGranted)], func(m map[string]any) { m["actor"] = "system" })
			case "wrong approval fingerprint":
				candidateSourceModify(t, &e[find(domain.EventApprovalGranted)], func(m map[string]any) { m["fingerprint"] = reuseDigest([]byte("other")) })
			case "unknown operation":
				e[find(domain.EventOperationSucceeded)].Type = domain.EventOperationReconciled
			case "missing model terminal":
				i := find(domain.EventModelResponseFinished)
				e = append(e[:i], e[i+1:]...)
			case "wrong run":
				e[1].RunID = q.BaselineRunID
			case "wrong output artifact":
				candidateSourceModify(t, &e[find(domain.EventOperationSucceeded)], func(m map[string]any) { m["result_ref"].(map[string]any)["sha256"] = reuseDigest([]byte("different")) })
			case "duplicate operation":
				e = append(e[:len(e)-1], e[find(domain.EventOperationStarted)], e[len(e)-1])
			case "no load append":
				i := find(domain.EventToolResultAppended)
				e = append(e[:i], e[i+1:]...)
			case "workflow-owned":
				candidateSourceModify(t, &e[0], func(m map[string]any) { m["task_ref"] = map[string]string{"sha256": reuseDigest([]byte("linked"))} })
			}
			if _, ok := reduceSkillReuseComparisonArm(e, query, true); ok {
				t.Fatal("unverified comparison arm accepted")
			}
		})
	}
	if !q.Valid() {
		t.Fatal("valid explicit pair rejected")
	}
	bad := q
	bad.VariantRunID = bad.BaselineRunID
	if bad.Valid() {
		t.Fatal("same Run accepted")
	}
	bad = q
	bad.SkillSHA256 = "sha256:" + strings.Repeat("0", 64)
	if bad.Valid() {
		t.Fatal("zero skill digest accepted")
	}
}

func TestSkillReuseComparisonRejectPolicyEvidenceDrift(t *testing.T) {
	q := reuseComparisonQueryFixture()
	for _, tc := range []string{"missing process policy", "wrong original ask effect", "wrong original ask fingerprint", "wrong allowed rule", "wrong allow fingerprint", "policy wrong turn", "allow before grant", "duplicate policy", "missing skill policy", "wrong skill policy"} {
		t.Run(tc, func(t *testing.T) {
			events := reuseComparisonEvents(t, q, true)
			var policies []int
			for i, e := range events {
				if e.Type == domain.EventPolicyDecided {
					policies = append(policies, i)
				}
			}
			if len(policies) != 3 {
				t.Fatal("fixture policy evidence missing")
			}
			skill, ask, allow := policies[0], policies[1], policies[2]
			switch tc {
			case "missing process policy":
				events = append(events[:ask], events[ask+1:]...)
			case "wrong original ask effect":
				candidateSourceModify(t, &events[ask], func(m map[string]any) { m["effect"] = "allow" })
			case "wrong original ask fingerprint":
				candidateSourceModify(t, &events[ask], func(m map[string]any) { m["fingerprint"] = reuseDigest([]byte("other")) })
			case "wrong allowed rule":
				candidateSourceModify(t, &events[allow], func(m map[string]any) { m["rule"] = "process_execution" })
			case "wrong allow fingerprint":
				candidateSourceModify(t, &events[allow], func(m map[string]any) { m["fingerprint"] = reuseDigest([]byte("other")) })
			case "policy wrong turn":
				turn := domain.TurnID("different-turn")
				events[allow].TurnID = &turn
			case "allow before grant":
				events[allow].Seq = events[allow-1].Seq - 1
			case "duplicate policy":
				events = append(events[:len(events)-1], events[allow], events[len(events)-1])
			case "missing skill policy":
				events = append(events[:skill], events[skill+1:]...)
			case "wrong skill policy":
				candidateSourceModify(t, &events[skill], func(m map[string]any) { m["rule"] = "approved_once" })
			}
			if _, ok := reduceSkillReuseComparisonArm(events, q, true); ok {
				t.Fatal("unverified policy decision accepted")
			}
		})
	}
}
