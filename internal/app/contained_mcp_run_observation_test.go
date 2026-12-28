package app

import (
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
	"testing"
)

// 合成已核验事件扫描器边界，不冒称实际物理Journal；原真实CLI另验。
func containedMCPEventDraftFixture(t *testing.T) ([]domain.Event, domain.RunProjection) {
	t.Helper()
	hash := "sha256:" + strings.Repeat("a", 64)
	run := domain.RunID("run-1")
	projection := domain.RunProjection{ID: run, WorkspaceHash: hash, State: domain.RunCompleted}
	var events []domain.Event
	fact := func(session, stage string) contract.ContainedMCPLifecycleFact {
		dig := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
		row := contract.ContainedMCPLifecycleFact{SessionDigest: dig(session), Server: "fixture", ImageID: dig("e"), PrestartInspectionSHA256: dig("d"), RunningInspectionSHA256: dig("c"), Stage: stage}
		if stage == contract.ContainedMCPLifecycleObservedReaped {
			row.TerminalInspectionSHA256 = dig("b")
		}
		return row
	}
	step := func(serial int, name string, args any, result contract.ToolResult, f contract.ContainedMCPLifecycleFact, ask bool) {
		id := domain.OperationID(fmt.Sprintf("op-%d", serial))
		turn := domain.TurnID(fmt.Sprintf("turn-%d", serial))
		fp := "sha256:" + strings.Repeat(fmt.Sprint(serial), 64)
		add := func(typ domain.EventType, payload any) {
			raw, e := json.Marshal(payload)
			if e != nil {
				t.Fatal(e)
			}
			events = append(events, domain.Event{RunID: run, WorkspaceHash: hash, Seq: uint64(len(events) + 1), Type: typ, OperationID: &id, TurnID: &turn, EventHash: fmt.Sprintf("%064x", len(events)+1), Payload: raw})
		}
		callID := fmt.Sprint(serial)
		if name == contract.MCPQuiesceTool {
			callID = "yifold-mcp-close-" + string(id)
		}
		add(domain.EventToolCallProposed, map[string]any{"tool_name": name, "call_id": callID, "arguments": args})
		effect := "allow"
		if ask {
			effect = "ask"
		}
		add(domain.EventPolicyDecided, map[string]any{"effect": effect, "rule": "mcp_tool", "fingerprint": fp})
		if ask {
			add(domain.EventApprovalRequested, map[string]any{"rule": "mcp_tool", "fingerprint": fp})
			add(domain.EventApprovalGranted, map[string]any{"actor": "user", "fingerprint": fp})
			add(domain.EventPolicyDecided, map[string]any{"effect": "allow", "rule": "approved_once", "fingerprint": fp})
		}
		add(domain.EventOperationStarted, map[string]any{"tool_name": name, "side_effect_class": "process", "mutation_barrier": true})
		encoded, e := contract.EncodeRedactedJSON(result)
		if e != nil {
			t.Fatal(e)
		}
		ref := contract.Ref{SHA256: reuseDigest(encoded), Bytes: int64(len(encoded)), MediaType: "application/json"}
		add(domain.EventOperationSucceeded, map[string]any{"tool_name": name, "result": result, "result_ref": ref, "contained_mcp_lifecycle_observation": contract.ContainedMCPLifecycleObservation{Version: 1, Facts: []contract.ContainedMCPLifecycleFact{f}}})
		add(domain.EventToolResultAppended, result)
	}
	step(1, "mcp_discover", map[string]any{"server": "fixture"}, contract.ToolSuccess(map[string]any{"opaque": "fixture-catalog"}, "catalog", 0, "", false), fact("1", contract.ContainedMCPLifecycleObservedRunning), true)
	closeResult := contract.ToolSuccess(map[string]int{"client_sessions_closed": 1, "remote_release_unsupported": 0}, "closed", 0, "", false)
	step(2, contract.MCPQuiesceTool, map[string]any{}, closeResult, fact("1", contract.ContainedMCPLifecycleObservedReaped), false)
	step(3, "mcp__fixture__lookup_abcdef01", map[string]any{"sample": "opaque-private-fixture"}, contract.ToolSuccess(map[string]any{"value": "opaque-result"}, "result", 0, "", false), fact("2", contract.ContainedMCPLifecycleObservedRunning), true)
	step(4, contract.MCPQuiesceTool, map[string]any{}, closeResult, fact("2", contract.ContainedMCPLifecycleObservedReaped), false)
	return events, projection
}
func TestContainedMCPLifecycleOriginalEventPairing(t *testing.T) {
	events, p := containedMCPEventDraftFixture(t)
	got := projectContainedMCPRunObservation(events, p)
	if got.Status != "observed" || got.Coverage != "complete" || len(got.Sessions) != 2 || !got.ReviewOnly || got.ReuseAuthority || !got.ExternalEffectsNotVerified || !got.AcceptanceNotEvaluated {
		t.Fatal("valid original two session facts", got)
	}
	for _, s := range got.Sessions {
		if s.Cleanup == nil || s.Status != "reaped_observed" || len(s.RunningFacts) != 1 || s.RunningFacts[0].Operation.Approval == nil || s.Cleanup.Approval != nil {
			t.Fatal("wrong original operation/cleanup role", s)
		}
	}
	raw, _ := json.Marshal(got)
	for _, forbidden := range []string{"opaque-private-fixture", "opaque-result", "fixture-catalog"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("summary leaked original material")
		}
	}
	// Missing last terminal + appended cannot turn absence into known removal.
	partial := projectContainedMCPRunObservation(events[:len(events)-2], p)
	if partial.Coverage != "partial" || len(partial.Sessions) != 2 || partial.Sessions[1].Cleanup != nil || partial.Sessions[1].Status != "cleanup_unconfirmed" {
		t.Fatal("missing terminal falsely completed", partial)
	}
}
func TestContainedMCPLifecycleAdversarialTerminalProof(t *testing.T) {
	original, p := containedMCPEventDraftFixture(t)
	fields := "contained_mcp_lifecycle_observation"
	for _, tc := range []struct {
		name   string
		serial int
		kind   domain.EventType
		mutate func(*domain.Event)
	}{
		{"wrong actor", 1, domain.EventApprovalGranted, func(e *domain.Event) {
			e.Payload = json.RawMessage(`{"actor":"system","fingerprint":"sha256:` + strings.Repeat("1", 64) + `"}`)
		}},
		{"wrong turn", 1, domain.EventApprovalGranted, func(e *domain.Event) { v := domain.TurnID("other-turn"); e.TurnID = &v }},
		{"human reconciliation", 1, domain.EventOperationSucceeded, func(e *domain.Event) { e.Type = domain.EventOperationReconciled }},
		{"missing close fact", 2, domain.EventOperationSucceeded, func(e *domain.Event) {
			var q map[string]json.RawMessage
			_ = json.Unmarshal(e.Payload, &q)
			delete(q, fields)
			e.Payload, _ = json.Marshal(q)
		}},
		{"mismatched close prior running", 2, domain.EventOperationSucceeded, func(e *domain.Event) {
			var q map[string]json.RawMessage
			_ = json.Unmarshal(e.Payload, &q)
			var o contract.ContainedMCPLifecycleObservation
			_ = json.Unmarshal(q[fields], &o)
			o.Facts[0].RunningInspectionSHA256 = "sha256:" + strings.Repeat("f", 64)
			q[fields], _ = json.Marshal(o)
			e.Payload, _ = json.Marshal(q)
		}},
		{"duplicate typed field", 1, domain.EventOperationSucceeded, func(e *domain.Event) {
			var q map[string]json.RawMessage
			_ = json.Unmarshal(e.Payload, &q)
			raw := string(q[fields])
			q[fields] = json.RawMessage(strings.Replace(raw, `"version":1`, `"version":1,"version":1`, 1))
			e.Payload, _ = json.Marshal(q)
		}},
		{"false close identity", 4, domain.EventOperationSucceeded, func(e *domain.Event) {
			var q map[string]json.RawMessage
			_ = json.Unmarshal(e.Payload, &q)
			var o contract.ContainedMCPLifecycleObservation
			_ = json.Unmarshal(q[fields], &o)
			o.Facts[0].SessionDigest = "sha256:" + strings.Repeat("1", 64)
			q[fields], _ = json.Marshal(o)
			e.Payload, _ = json.Marshal(q)
		}},
		{"barrier removed", 1, domain.EventOperationStarted, func(e *domain.Event) {
			e.Payload = json.RawMessage(`{"tool_name":"mcp_discover","side_effect_class":"process","mutation_barrier":false}`)
		}},
		{"result ref absent", 3, domain.EventOperationSucceeded, func(e *domain.Event) {
			var q map[string]json.RawMessage
			_ = json.Unmarshal(e.Payload, &q)
			q["result_ref"] = json.RawMessage(`null`)
			e.Payload, _ = json.Marshal(q)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append([]domain.Event(nil), original...)
			id := domain.OperationID(fmt.Sprintf("op-%d", tc.serial))
			changed := false
			for i := range rows {
				if rows[i].OperationID != nil && *rows[i].OperationID == id && rows[i].Type == tc.kind {
					tc.mutate(&rows[i])
					changed = true
					break
				}
			}
			if !changed {
				t.Fatal("fixture mutation absent")
			}
			got := projectContainedMCPRunObservation(rows, p)
			if got.Coverage == "complete" || got.ReuseAuthority {
				t.Fatal("adversarial original scope became complete", got)
			}
		})
	}
	old := append([]domain.Event(nil), original...)
	for i := range old {
		if old[i].Type == domain.EventOperationSucceeded {
			var q map[string]json.RawMessage
			_ = json.Unmarshal(old[i].Payload, &q)
			delete(q, fields)
			old[i].Payload, _ = json.Marshal(q)
		}
	}
	if got := projectContainedMCPRunObservation(old, p); len(got.Sessions) != 0 || got.Status == "observed" || got.ReuseAuthority {
		t.Fatal("legacy absent history promoted", got)
	}
}
