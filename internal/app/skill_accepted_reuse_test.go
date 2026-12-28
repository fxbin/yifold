package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func acceptedReuseFixture(t *testing.T) (workflow.ManualSkillStartIntentV1, []domain.Event) {
	t.Helper()
	sha := func(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
	content := contract.SkillContent{Version: contract.SkillContentVersion, Name: "fixture-method", Description: "a bounded fixture method", Scope: "workspace", SourceDigest: sha("source"), SHA256: sha("raw"), Instructions: "check the fixture", Resources: []contract.SkillResource{{Path: "SKILL.md", Bytes: 100, SHA256: sha("raw")}}}
	digest, err := skills.ReviewedManualContentDigest(content)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := skills.ReviewedSingleFileSkillPackageDigest(content.Name, content.SHA256, content.Resources[0].Bytes)
	if err != nil {
		t.Fatal(err)
	}
	intent := workflow.ManualSkillStartIntentV1{PreparedRevision: 3, ReviewDigest: sha("review"), Name: content.Name, PackageDigest: pkg, SkillSHA256: content.SHA256, ContentDigest: digest, SourceDigest: content.SourceDigest}
	raw := func(v any) json.RawMessage {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	run, op, turn := domain.RunID("fixture-run"), domain.OperationID("fixture-operation"), domain.TurnID("fixture-turn")
	event := func(seq uint64, kind domain.EventType, payload any) domain.Event {
		return domain.Event{RunID: run, TurnID: &turn, OperationID: &op, Seq: seq, Type: kind, EventHash: fmt.Sprintf("%064x", seq), Payload: raw(payload)}
	}
	result := contract.ToolSuccess(content, "loaded", int64(len(content.Instructions)), content.SHA256, false)
	return intent, []domain.Event{
		{RunID: run, Seq: 1, Type: domain.EventRunCreated, EventHash: fmt.Sprintf("%064x", 1), Payload: raw(domain.RunCreatedPayload{Task: "explicitly selected fixture"})},
		event(2, domain.EventToolCallProposed, map[string]any{"tool_name": "skill", "arguments": map[string]any{"name": content.Name}}),
		event(3, domain.EventOperationStarted, map[string]any{"tool_name": "skill", "side_effect_class": "none"}),
		event(4, domain.EventOperationSucceeded, map[string]any{"tool_name": "skill", "result": result}),
		event(5, domain.EventToolResultAppended, result),
	}
}

func TestAcceptedManualSkillReuseWitness(t *testing.T) {
	intent, events := acceptedReuseFixture(t)
	got, err := acceptedManualSkillReuseLoad(&intent, events)
	if err != nil || got.operationID != *events[3].OperationID || got.succeededSeq != 4 || got.succeededHash != events[3].EventHash || got.appendedSeq != 5 || got.appendedHash != events[4].EventHash || got.packageBytes != 100 {
		t.Fatalf("wrong exact selected load: %+v %v", got, err)
	}
	// The selected intent alone, even with a proposed or successful operation,
	// cannot imply an actually accepted original tool result.
	for _, n := range []int{1, 2, 3, 4} {
		if _, err := acceptedManualSkillReuseLoad(&intent, events[:n]); err == nil {
			t.Fatalf("unconfirmed load %d accepted", n)
		}
	}
}

func TestAcceptedManualSkillReuseRejectForgedWitness(t *testing.T) {
	for _, name := range []string{"wrong proposal", "wrong file", "wrong content", "mismatched append", "reconciled", "missing started", "wrong package", "wrong appended event hash", "wrong run"} {
		t.Run(name, func(t *testing.T) {
			i, e := acceptedReuseFixture(t)
			switch name {
			case "wrong proposal":
				candidateSourceModify(t, &e[1], func(m map[string]any) { m["arguments"] = map[string]any{"name": "other-method"} })
			case "wrong file":
				candidateSourceModify(t, &e[1], func(m map[string]any) { m["arguments"] = map[string]any{"name": i.Name, "file": "SKILL.md"} })
			case "wrong content":
				candidateSourceModify(t, &e[3], func(m map[string]any) {
					m["result"].(map[string]any)["data"].(map[string]any)["instructions"] = "different"
				})
			case "mismatched append":
				candidateSourceModify(t, &e[4], func(m map[string]any) { m["preview"] = "different" })
			case "reconciled":
				e[3].Type = domain.EventOperationReconciled
			case "missing started":
				e = e[:2+copy(e[2:], e[3:])]
			case "wrong package":
				i.PackageDigest = "sha256:" + strings.Repeat("a", 64)
			case "wrong appended event hash":
				e[4].EventHash = "different"
			case "wrong run":
				e[4].RunID = "other-run"
			}
			if _, err := acceptedManualSkillReuseLoad(&i, e); err == nil {
				t.Fatal("forged selection/result accepted")
			}
		})
	}
}

func TestAcceptedManualSkillReuseInvalidQueries(t *testing.T) {
	base := AcceptedManualSkillReuseQuery{WorkspaceHash: "sha256:" + strings.Repeat("a", 64), TaskID: TaskID(domain.NewID("task")), TaskRevision: 4, CriterionID: "criterion", Name: "fixture-method", PackageDigest: "sha256:" + strings.Repeat("b", 64)}
	if !base.Valid() {
		t.Fatal("valid exact query rejected")
	}
	for _, change := range []func(*AcceptedManualSkillReuseQuery){
		func(q *AcceptedManualSkillReuseQuery) { q.WorkspaceHash = "" },
		func(q *AcceptedManualSkillReuseQuery) { q.TaskID = "task_other" },
		func(q *AcceptedManualSkillReuseQuery) { q.TaskRevision = 0 },
		func(q *AcceptedManualSkillReuseQuery) { q.CriterionID = "../criterion" },
		func(q *AcceptedManualSkillReuseQuery) { q.Name = "bad/name" },
		func(q *AcceptedManualSkillReuseQuery) { q.PackageDigest = "sha256:" + strings.Repeat("0", 64) },
	} {
		q := base
		change(&q)
		if q.Valid() {
			t.Fatalf("invalid query accepted: %+v", q)
		}
		if out, err := (Service{}).ReadAcceptedManualSkillReuse(context.Background(), TaskScope{}, q); err == nil || out.HistoricalOnly {
			t.Fatal("invalid request yielded receipt", err)
		}
	}
}
