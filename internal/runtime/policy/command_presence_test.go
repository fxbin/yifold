package policy

import (
	"encoding/json"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/tools"
)

// 纯元数据观察不能为下一个真实进程借用审批豁免。
func TestCommandPresencePolicy(t *testing.T) {
	workspace, err := tools.NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Effect{Ask, Allow, Deny} {
		gate, err := New("ask", string(mode), nil, tools.ApplyPatch{Workspace: workspace})
		if err != nil {
			t.Fatal(err)
		}
		denied, err := gate.Decide("command_presence", json.RawMessage(`{"names":["fixture-tool"]}`))
		if err != nil || denied.Effect != Deny {
			t.Fatalf("unconfigured observation allowed %s: %+v %v", mode, denied, err)
		}
		gate.CommandPresenceEnabled = true
		want := Allow
		if mode == Deny {
			want = Deny
		}
		presence, err := gate.Decide("command_presence", json.RawMessage(`{"names":["fixture-tool"]}`))
		if err != nil || presence.Effect != want || presence.Fingerprint == "" {
			t.Fatalf("observation %s: %+v %v", mode, presence, err)
		}
		execDecision, err := gate.Decide("exec_command", json.RawMessage(`{"argv":["fixture-tool","--help"]}`))
		if err != nil || execDecision.Effect != mode || execDecision.Fingerprint == presence.Fingerprint {
			t.Fatalf("process permission changed %s: %+v %v", mode, execDecision, err)
		}
	}
}
