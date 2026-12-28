package agent

import (
	"encoding/json"
	"github.com/fxbin/yifold/internal/contract"
	"strings"
	"testing"
)

func TestContainedMCPLifecycleOnlyOriginalTerminalPayload(t *testing.T) {
	r := contract.ToolResult{OK: true, Code: "ok", Data: json.RawMessage(`{"content":"original"}`)}
	loop := &Loop{}
	old, e := json.Marshal(loop.resultPayload("mcp__fixture__lookup_abcdef01", r))
	if e != nil {
		t.Fatal(e)
	}
	expected := `{"tool_name":"mcp__fixture__lookup_abcdef01","result":{"ok":true,"code":"ok","data":{"content":"original"},"truncated":false,"bytes":0}}`
	if string(old) != expected {
		t.Fatalf("legacy original terminal envelope changed: %s", old)
	}
	digest := func(v string) string { return "sha256:" + strings.Repeat(v, 64) }
	r.ContainedMCPLifecycleObservation = &contract.ContainedMCPLifecycleObservation{Version: 1, Facts: []contract.ContainedMCPLifecycleFact{{SessionDigest: digest("1"), Server: "fixture", ImageID: digest("2"), Stage: contract.ContainedMCPLifecycleObservedRunning, PrestartInspectionSHA256: digest("3"), RunningInspectionSHA256: digest("4")}}}
	p := loop.resultPayload("mcp__fixture__lookup_abcdef01", r)
	if p.ContainedMCPLifecycleObservation == nil {
		t.Fatal("original observed terminal lost actual host fact")
	}
	var outer map[string]json.RawMessage
	raw, e := json.Marshal(p)
	if e != nil || json.Unmarshal(raw, &outer) != nil || string(outer["result"]) != `{"ok":true,"code":"ok","data":{"content":"original"},"truncated":false,"bytes":0}` {
		t.Fatal("business result bytes changed", e)
	}
	if len(outer["contained_mcp_lifecycle_observation"]) == 0 {
		t.Fatal("no dedicated original terminal fact")
	}
	for _, name := range []string{"exec_command", "tool_search", "mcp__other__lookup_abcdef01", "mcp_close"} {
		if loop.resultPayload(name, r).ContainedMCPLifecycleObservation != nil {
			t.Fatal("wrong tool gained lifecycle evidence", name)
		}
	}
	r.OK = false
	r.Code = contract.CodeTerminationUnconfirmed
	if loop.resultPayload("mcp__fixture__lookup_abcdef01", r).ContainedMCPLifecycleObservation != nil {
		t.Fatal("uncertain operation became observed")
	}
}
