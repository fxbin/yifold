package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestContainedMCPDedicatedOriginalEventCompatibility(t *testing.T) {
	turn, op := TurnID("turn_test"), OperationID("op_test")
	base := EventDraft{RunID: "run_test", WorkspaceHash: "workspace", EventID: "evt_test", OccurredAt: time.Unix(7, 0), TurnID: &turn, OperationID: &op, Type: EventOperationSucceeded}
	base.Payload = json.RawMessage(`{"tool_name":"read_file","result":{"ok":true}}`)
	old, e := NewEvent(base, 1, GenesisHash)
	if e != nil || string(old.Payload) != `{"payload_version":1,"result":{"ok":true},"tool_name":"read_file"}` || VerifyChain([]Event{old}) != nil {
		t.Fatal("legacy bytes or chain changed", e, string(old.Payload))
	}
	d := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	running := ContainedMCPLifecycleFact{SessionDigest: d("1"), Server: "fixture", ImageID: d("2"), Stage: ContainedMCPLifecycleObservedRunning, PrestartInspectionSHA256: d("3"), RunningInspectionSHA256: d("4")}
	closure := running
	closure.Stage = ContainedMCPLifecycleObservedReaped
	closure.TerminalInspectionSHA256 = d("5")
	mk := func(name string, f ContainedMCPLifecycleFact, result json.RawMessage) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"tool_name": name, "result": result, "contained_mcp_lifecycle_observation": ContainedMCPLifecycleObservation{Version: 1, Facts: []ContainedMCPLifecycleFact{f}}})
		return raw
	}
	result := json.RawMessage(`{"ok":true,"code":"ok","truncated":false,"bytes":0}`)
	closeResult := json.RawMessage(`{"ok":true,"code":"ok","truncated":false,"bytes":0,"data":{"client_sessions_closed":1,"remote_release_unsupported":0}}`)
	for _, raw := range []json.RawMessage{mk("mcp_discover", running, result), mk("mcp__fixture__lookup_abcdef01", running, result), mk("mcp_close", closure, closeResult)} {
		draft := base
		draft.Payload = raw
		event, e := NewEvent(draft, 1, GenesisHash)
		if e != nil || VerifyChain([]Event{event}) != nil {
			t.Fatal("new dedicated original success event failed", e, string(event.Payload))
		}
	}
	for _, tc := range []struct {
		name string
		kind EventType
		raw  json.RawMessage
	}{
		{"ordinary tool", EventOperationSucceeded, mk("read_file", running, result)},
		{"wrong alias", EventOperationSucceeded, mk("mcp__other__lookup_abcdef01", running, result)},
		{"wrong stage", EventOperationSucceeded, mk("mcp_close", running, closeResult)},
		{"unknown close count", EventOperationSucceeded, mk("mcp_close", closure, json.RawMessage(`{"ok":true,"code":"ok","truncated":false,"data":{"client_sessions_closed":2,"remote_release_unsupported":0}}`))},
		{"remote cleanup", EventOperationSucceeded, mk("mcp_close", closure, json.RawMessage(`{"ok":true,"code":"ok","truncated":false,"data":{"client_sessions_closed":1,"remote_release_unsupported":1}}`))},
		{"uncertain result", EventOperationSucceeded, mk("mcp_discover", running, json.RawMessage(`{"ok":false,"code":"termination_unconfirmed","truncated":false}`))},
		{"missing result truncation", EventOperationSucceeded, mk("mcp_discover", running, json.RawMessage(`{"ok":true,"code":"ok"}`))},
		{"failed", EventOperationFailed, mk("mcp_discover", running, result)},
		{"reconciled", EventOperationReconciled, mk("mcp_discover", running, result)},
		{"null observation", EventOperationSucceeded, json.RawMessage(`{"tool_name":"mcp_discover","result":{"ok":true,"code":"ok","truncated":false},"contained_mcp_lifecycle_observation":null}`)},
		{"duplicate outer field", EventOperationSucceeded, json.RawMessage(strings.TrimSuffix(string(mk("mcp_discover", running, result)), "}") + `,"contained_mcp_lifecycle_observation":null}`)},
		{"duplicate nested version", EventOperationSucceeded, json.RawMessage(strings.Replace(string(mk("mcp_discover", running, result)), `"version":1`, `"version":1,"version":1`, 1))},
		{"escaped duplicate nested version", EventOperationSucceeded, json.RawMessage(strings.Replace(string(mk("mcp_discover", running, result)), `"version":1`, `"version":1,"vers\u0069on":1`, 1))},
		{"noncanonical count", EventOperationSucceeded, mk("mcp_close", closure, json.RawMessage(`{"ok":true,"code":"ok","truncated":false,"data":{"client_sessions_closed":1,"remote_release_unsupported":-0}}`))},
		{"null count", EventOperationSucceeded, mk("mcp_close", closure, json.RawMessage(`{"ok":true,"code":"ok","truncated":false,"data":{"client_sessions_closed":1,"remote_release_unsupported":null}}`))},
		{"invalid UTF8 anywhere in new payload", EventOperationSucceeded, json.RawMessage(strings.Replace(string(mk("mcp_discover", running, result)), `"bytes":0`, `"bytes":0,"preview":"`+string([]byte{0xff})+`"`, 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := base
			draft.Type = tc.kind
			draft.Payload = tc.raw
			event, e := NewEvent(draft, 1, GenesisHash)
			if e == nil && VerifyChain([]Event{event}) == nil {
				t.Fatal(fmt.Sprintf("invalid new lifecycle event accepted: %s", tc.name))
			}
		})
	}
}
