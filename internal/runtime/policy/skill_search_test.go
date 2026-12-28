package policy

import (
	"encoding/json"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/tools"
)

func TestSkillSearchPolicyDoesNotAuthorizeLoadOrProcess(t *testing.T) {
	workspace, err := tools.NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Effect{Ask, Allow, Deny} {
		gate, err := New("ask", string(mode), nil, tools.ApplyPatch{Workspace: workspace})
		if err != nil {
			t.Fatal(err)
		}
		query := json.RawMessage(`{"query":"fixture"}`)
		off, err := gate.Decide("skill_search", query)
		if err != nil || off.Effect != Deny {
			t.Fatal("default policy allowed unregistered search", off, err)
		}
		gate.SkillSearchEnabled = true
		on, err := gate.Decide("skill_search", query)
		if err != nil || on.Effect != Allow || on.Fingerprint == "" {
			t.Fatal("configured metadata query denied", on, err)
		}
		// 既有 skill 可见性和实际读取由同一运行的 Skill 实例检查；搜索不改变普通策略。
		load, err := gate.Decide("skill", json.RawMessage(`{"name":"fixture-method"}`))
		if err != nil || load.Effect != Allow || load.Fingerprint == on.Fingerprint {
			t.Fatal("original skill gate changed", load, err)
		}
		execute, err := gate.Decide("exec_command", json.RawMessage(`{"argv":["fixture-tool","--help"]}`))
		if err != nil || execute.Effect != mode || execute.Fingerprint == on.Fingerprint {
			t.Fatal("original process policy changed", execute, err)
		}
	}
}
