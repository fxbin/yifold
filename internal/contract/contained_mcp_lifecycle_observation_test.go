package contract

import (
	"encoding/json"
	"strings"
	"testing"
)

func containedLifecycleDraftFact(stage string) ContainedMCPLifecycleFact {
	d := func(v string) string { return "sha256:" + strings.Repeat(v, 64) }
	f := ContainedMCPLifecycleFact{SessionDigest: d("1"), Server: "fixture", ImageID: d("2"), Stage: stage, PrestartInspectionSHA256: d("3"), RunningInspectionSHA256: d("4")}
	if stage == ContainedMCPLifecycleObservedReaped {
		f.TerminalInspectionSHA256 = d("5")
	}
	return f
}

func TestContainedMCPTransientToolResultPreservesOldBytes(t *testing.T) {
	r := ToolResult{OK: true, Code: "ok", Data: json.RawMessage(`{"content":"original"}`), Preview: "original", Bytes: 20, SHA256: "sha256:" + strings.Repeat("a", 64)}
	expected := `{"ok":true,"code":"ok","data":{"content":"original"},"preview":"original","truncated":false,"bytes":20,"sha256":"sha256:` + strings.Repeat("a", 64) + `"}`
	old, e := json.Marshal(r)
	if e != nil || string(old) != expected {
		t.Fatal("legacy ToolResult JSON changed", e, string(old))
	}
	r.ContainedMCPLifecycleObservation = &ContainedMCPLifecycleObservation{Version: 1, Facts: []ContainedMCPLifecycleFact{containedLifecycleDraftFact(ContainedMCPLifecycleObservedRunning)}}
	now, e := json.Marshal(r)
	if e != nil || string(now) != expected {
		t.Fatal("host-only fact leaked to serializable tool result", e, string(now))
	}
	var forged ToolResult
	if e = json.Unmarshal([]byte(`{"ok":true,"code":"ok","data":{"contained_mcp_lifecycle_observation":{"version":1}},"ContainedMCPLifecycleObservation":{"version":1,"facts":[{}]}}`), &forged); e != nil || forged.ContainedMCPLifecycleObservation != nil {
		t.Fatal("untrusted data may not create host observation", e)
	}
}
func TestContainedMCPObservationShape(t *testing.T) {
	running := containedLifecycleDraftFact(ContainedMCPLifecycleObservedRunning)
	close := containedLifecycleDraftFact(ContainedMCPLifecycleObservedReaped)
	valid := &ContainedMCPLifecycleObservation{Version: 1, Facts: []ContainedMCPLifecycleFact{running}}
	got := valid.ValidatedCloneForTool("mcp__fixture__lookup_abcdef01")
	if got == nil {
		t.Fatal("valid original host shape refused")
	}
	got.Facts[0].Server = "changed"
	if valid.Facts[0].Server != "fixture" {
		t.Fatal("mutable host evidence alias")
	}
	for _, tc := range []struct {
		name, tool string
		v          int
		facts      []ContainedMCPLifecycleFact
	}{
		{"wrong tool", "exec_command", 1, []ContainedMCPLifecycleFact{running}},
		{"wrong server", "mcp__other__lookup_abcdef01", 1, []ContainedMCPLifecycleFact{running}},
		{"ordinary search", "tool_search", 1, []ContainedMCPLifecycleFact{running}},
		{"closing lacks terminal", "mcp_close", 1, []ContainedMCPLifecycleFact{running}},
		{"close injected into business", "mcp__fixture__lookup_abcdef01", 1, []ContainedMCPLifecycleFact{close}},
		{"dup session", "mcp_close", 1, []ContainedMCPLifecycleFact{close, close}},
		{"new version", "mcp_close", 2, []ContainedMCPLifecycleFact{close}},
		{"empty", "mcp_close", 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if (&ContainedMCPLifecycleObservation{Version: tc.v, Facts: tc.facts}).ValidatedCloneForTool(tc.tool) != nil {
				t.Fatal("wrong observation accepted")
			}
		})
	}
}
