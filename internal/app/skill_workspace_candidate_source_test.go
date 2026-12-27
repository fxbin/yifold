package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// 纯事件形状仅用于窄证据解析器反例；真实 authority 由独立B66/B68集成链验证。
func candidateSourceFixtureEvents(t *testing.T, name, path, body string) []domain.Event {
	t.Helper()
	run := domain.RunID("fixture-source-run")
	op := domain.OperationID("fixture-source-op")
	turn := domain.TurnID("fixture-source-turn")
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
	marshal := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	proposal := map[string]any{"path": path}
	start := map[string]any{"tool_name": name, "side_effect_class": "none"}
	result := map[string]any{"path": path, "content": body, "offset": 0, "total_bytes": len(body)}
	if name == "apply_patch" {
		proposal = map[string]any{"path": path, "mode": "create", "expected_sha256": "absent", "content": body}
		start = map[string]any{"tool_name": name, "side_effect_class": "workspace", "planned_path": path, "planned_before": "absent", "planned_after": sha}
		result = map[string]any{"path": path, "before_hash": "absent", "after_hash": sha}
	}
	got := contract.ToolResult{OK: true, Code: "ok", Bytes: int64(len(body)), SHA256: sha, Data: marshal(result)}
	makeEvent := func(seq uint64, kind domain.EventType, payload any) domain.Event {
		return domain.Event{RunID: run, OperationID: &op, TurnID: &turn, Seq: seq, Type: kind, EventHash: fmt.Sprintf("%064x", seq), Payload: marshal(payload)}
	}
	return []domain.Event{
		makeEvent(1, domain.EventToolCallProposed, map[string]any{"tool_name": name, "arguments": proposal}),
		makeEvent(2, domain.EventOperationStarted, start),
		makeEvent(3, domain.EventOperationSucceeded, map[string]any{"tool_name": name, "result": got}),
		makeEvent(4, domain.EventToolResultAppended, got),
	}
}

func candidateSourceModify(t *testing.T, event *domain.Event, mutate func(map[string]any)) {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(event.Payload, &body); err != nil {
		t.Fatal(err)
	}
	mutate(body)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	event.Payload = raw
}

func TestWorkspaceSkillCandidateSourceWitnesses(t *testing.T) {
	const path = "candidate-skill/fixture/SKILL.md"
	const body = "固定测试内容\n"
	b := int64(len(body))
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
	worker := func() []domain.Event { return candidateSourceFixtureEvents(t, "apply_patch", path, body) }
	reader := func() []domain.Event { return candidateSourceFixtureEvents(t, "read_file", path, body) }
	t.Run("exact creation and full matching read", func(t *testing.T) {
		patch, digest, ok := candidateSourceWorkerPatch(worker(), path, b)
		if !ok || digest != sha || patch.Seq != 3 {
			t.Fatal("exact patch not observed")
		}
		read, ok := candidateSourceReviewRead(reader(), path, sha, b)
		if !ok || read.Seq != 3 {
			t.Fatal("exact full read not observed")
		}
	})
	workerChanges := map[string]func([]domain.Event) []domain.Event{
		"wrong path": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[1], func(m map[string]any) { m["planned_path"] = "other/SKILL.md" })
			return v
		},
		"update": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[0], func(m map[string]any) { m["arguments"].(map[string]any)["mode"] = "update" })
			return v
		},
		"proposal changed": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[0], func(m map[string]any) { m["arguments"].(map[string]any)["content"] = "different" })
			return v
		},
		"not absent": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[1], func(m map[string]any) { m["planned_before"] = sha })
			return v
		},
		"same length changed sha": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[1], func(m map[string]any) { m["planned_after"] = "sha256:" + strings.Repeat("a", 64) })
			return v
		},
		"wrong result": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[2], func(m map[string]any) { m["result"].(map[string]any)["sha256"] = "sha256:" + strings.Repeat("b", 64) })
			return v
		},
		"missing appended": func(v []domain.Event) []domain.Event { return v[:3] },
		"appended drift": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[3], func(m map[string]any) { m["preview"] = "different" })
			return v
		},
		"reconciled":      func(v []domain.Event) []domain.Event { v[2].Type = domain.EventOperationReconciled; return v },
		"extra operation": func(v []domain.Event) []domain.Event { return append(v, v[1]) },
		"hook": func(v []domain.Event) []domain.Event {
			candidateSourceModify(t, &v[2], func(m map[string]any) { m["hook_actions"] = []any{map[string]any{"fixture": 1}} })
			return v
		},
		"unknown event hash": func(v []domain.Event) []domain.Event { v[2].EventHash = "unknown"; return v },
		"wrong turn": func(v []domain.Event) []domain.Event {
			turn := domain.TurnID("different")
			v[2].TurnID = &turn
			return v
		},
	}
	for name, mutate := range workerChanges {
		t.Run(name, func(t *testing.T) {
			if _, _, ok := candidateSourceWorkerPatch(mutate(worker()), path, b); ok {
				t.Fatal("ambiguous or changed create accepted")
			}
		})
	}
	for name, mutate := range map[string]func(map[string]any){
		"partial read": func(m map[string]any) { m["truncated"] = true },
		"offset":       func(m map[string]any) { m["data"].(map[string]any)["offset"] = 1 },
		"wrong total":  func(m map[string]any) { m["data"].(map[string]any)["total_bytes"] = b + 1 },
		"redacted content or same-size forged read": func(m map[string]any) { m["data"].(map[string]any)["content"] = strings.Repeat("X", int(b)) },
		"wrong digest":        func(m map[string]any) { m["sha256"] = "sha256:" + strings.Repeat("c", 64) },
		"wrong response path": func(m map[string]any) { m["data"].(map[string]any)["path"] = "other/SKILL.md" },
	} {
		t.Run(name, func(t *testing.T) {
			v := reader()
			candidateSourceModify(t, &v[2], func(m map[string]any) { mutate(m["result"].(map[string]any)) })
			candidateSourceModify(t, &v[3], mutate)
			if _, ok := candidateSourceReviewRead(v, path, sha, b); ok {
				t.Fatal("incomplete or mismatched read accepted")
			}
		})
	}
	t.Run("duplicate read", func(t *testing.T) {
		v := reader()
		other := reader()
		op := domain.OperationID("other")
		for i := range other {
			other[i].Seq += 4
			other[i].OperationID = &op
		}
		if _, ok := candidateSourceReviewRead(append(v, other...), path, sha, b); ok {
			t.Fatal("ambiguous duplicate read accepted")
		}
	})
	t.Run("review write", func(t *testing.T) {
		v := reader()
		candidateSourceModify(t, &v[1], func(m map[string]any) { m["side_effect_class"] = "workspace" })
		if _, ok := candidateSourceReviewRead(v, path, sha, b); ok {
			t.Fatal("mutating review accepted")
		}
	})
}

func TestWorkspaceSkillCandidateSourcePassedChecks(t *testing.T) {
	accept := contract.AcceptanceContract{Digest: "sha256:" + strings.Repeat("a", 64), Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Required: true, Checks: []string{"first", "second"}}}}
	base := func() *contract.AcceptanceEvidence {
		return &contract.AcceptanceEvidence{
			AcceptanceDigest: accept.Digest, Conclusion: contract.ConclusionPassed, Criteria: []contract.CriterionEvidence{{CriterionID: "criterion", Required: true, Status: contract.CheckPassed, Checks: []contract.CheckEvidence{{CheckID: "first", Status: contract.CheckPassed}, {CheckID: "second", Status: contract.CheckPassed}}}},
		}
	}
	got, ok := candidateSourcePassedChecks(accept, base(), "criterion")
	if !ok || len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatal("exact checks not passed")
	}
	for name, mutate := range map[string]func(*contract.AcceptanceEvidence){
		"wrong digest": func(e *contract.AcceptanceEvidence) { e.AcceptanceDigest = "other" },
		"incomplete":   func(e *contract.AcceptanceEvidence) { e.Conclusion = contract.ConclusionIncomplete },
		"optional":     func(e *contract.AcceptanceEvidence) { e.Criteria[0].Required = false },
		"missing":      func(e *contract.AcceptanceEvidence) { e.Criteria[0].Checks = e.Criteria[0].Checks[:1] },
		"reordered": func(e *contract.AcceptanceEvidence) {
			e.Criteria[0].Checks[0], e.Criteria[0].Checks[1] = e.Criteria[0].Checks[1], e.Criteria[0].Checks[0]
		},
		"not executed": func(e *contract.AcceptanceEvidence) { e.Criteria[0].Checks[1].Status = contract.CheckNotExecuted },
	} {
		t.Run(name, func(t *testing.T) {
			e := base()
			mutate(e)
			if _, ok := candidateSourcePassedChecks(accept, e, "criterion"); ok {
				t.Fatal("unbound check accepted")
			}
		})
	}
	if _, ok := candidateSourcePassedChecks(accept, base(), "other"); ok {
		t.Fatal("other criterion accepted")
	}
}

func TestWorkspaceSkillCandidateSourceRejectInvalidQuery(t *testing.T) {
	svc := Service{}
	if _, err := svc.ReviewWorkspaceSkillCandidateSource(context.Background(), TaskScope{}, WorkspaceSkillCandidateSourceQuery{}); err == nil {
		t.Fatal("empty source implicitly resolved")
	}
	if candidateSourceOrdinary(TaskView{}, WorkspaceSkillCandidateSourceQuery{}) {
		t.Fatal("uncompleted source accepted")
	}
}
