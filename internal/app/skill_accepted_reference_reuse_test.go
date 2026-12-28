package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"testing"
)

func acceptedReferenceReuseFixture(t *testing.T) (workflow.ManualSkillStartIntentV1, []domain.Event) {
	t.Helper()
	intent, events := acceptedReuseFixture(t)
	var original struct {
		Result contract.ToolResult `json:"result"`
	}
	var content contract.SkillContent
	if json.Unmarshal(events[3].Payload, &original) != nil || json.Unmarshal(original.Result.Data, &content) != nil {
		t.Fatal("fixture")
	}
	const body = "read exact reference"
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
	descriptor := contract.SkillResource{Path: "references/guide.md", Bytes: int64(len(body)), SHA256: sha}
	intent.ReferencePath, intent.ReferenceBytes, intent.ReferenceSHA256 = descriptor.Path, descriptor.Bytes, descriptor.SHA256
	content.Resources = append(content.Resources, descriptor)
	var e error
	intent.ContentDigest, e = skills.ReviewedManualReferenceContentDigest(content)
	if e != nil {
		t.Fatal(e)
	}
	intent.PackageDigest, e = skills.ReviewedReferenceSkillDescriptorDigest(intent.Name, content.Resources[0], descriptor)
	if e != nil {
		t.Fatal(e)
	}
	raw := func(v any) json.RawMessage {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	mainResult := contract.ToolSuccess(content, "loaded", int64(len(content.Instructions)), content.SHA256, false)
	events[3].Payload = raw(map[string]any{"tool_name": "skill", "result": mainResult})
	events[4].Payload = raw(mainResult)
	ref := contract.ToolSuccess(skills.SkillResourceContent{Name: intent.Name, File: descriptor.Path, Content: body, SHA256: sha}, "reference", descriptor.Bytes, sha, false)
	op, turn := domain.OperationID("ref-operation"), domain.TurnID("ref-turn")
	appendEvent := func(n uint64, kind domain.EventType, payload any) {
		events = append(events, domain.Event{RunID: events[0].RunID, OperationID: &op, TurnID: &turn, Seq: n, Type: kind, EventHash: fmt.Sprintf("%064x", n), Payload: raw(payload)})
	}
	appendEvent(6, domain.EventToolCallProposed, map[string]any{"tool_name": "skill", "arguments": map[string]any{"name": intent.Name, "file": descriptor.Path}})
	appendEvent(7, domain.EventOperationStarted, map[string]any{"tool_name": "skill", "side_effect_class": "none"})
	appendEvent(8, domain.EventOperationSucceeded, map[string]any{"tool_name": "skill", "result": ref})
	appendEvent(9, domain.EventToolResultAppended, ref)
	return intent, events
}

func TestAcceptedHistoricalReferenceSkillWitness(t *testing.T) {
	i, e := acceptedReferenceReuseFixture(t)
	m, r, err := acceptedReferenceSkillReuseLoad(&i, e)
	if err != nil || m.OperationID == r.OperationID || m.AppendedSequence != 5 || r.AppendedSequence != 9 || r.File.Path != i.ReferencePath || r.File.SHA256 != i.ReferenceSHA256 {
		t.Fatal("wrong actual two witnesses", err)
	}
	if _, err := acceptedManualSkillReuseLoad(&i, e); err == nil {
		t.Fatal("old single widened")
	}
	for _, n := range []int{1, 4, 5, 6, 7, 8} {
		if _, _, err := acceptedReferenceSkillReuseLoad(&i, e[:n]); err == nil {
			t.Fatalf("missing actual appended reference accepted %d", n)
		}
	}
	for _, kind := range []string{"wrong args", "wrong success", "mismatched append", "changed run", "wrong hash", "wrong package", "reconciled", "missing start", "extra success"} {
		t.Run(kind, func(t *testing.T) {
			i, e := acceptedReferenceReuseFixture(t)
			switch kind {
			case "wrong args":
				candidateSourceModify(t, &e[5], func(m map[string]any) { m["arguments"] = map[string]any{"name": i.Name, "file": "references/wrong.md"} })
			case "wrong success":
				candidateSourceModify(t, &e[7], func(m map[string]any) { m["result"].(map[string]any)["data"].(map[string]any)["content"] = "wrong" })
			case "mismatched append":
				candidateSourceModify(t, &e[8], func(m map[string]any) { m["preview"] = "wrong" })
			case "changed run":
				e[8].RunID = "elsewhere"
			case "wrong hash":
				e[6].EventHash = "bad"
			case "wrong package":
				i.PackageDigest = i.SkillSHA256
			case "reconciled":
				e[7].Type = domain.EventOperationReconciled
			case "missing start":
				e = append(e[:6], e[7:]...)
			case "extra success":
				e = append(e, e[7])
			}
			if m, r, err := acceptedReferenceSkillReuseLoad(&i, e); err == nil || m.OperationID != "" || r.OperationID != "" {
				t.Fatal("unconfirmed evidence accepted")
			}
		})
	}
}
