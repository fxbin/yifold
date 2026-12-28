package policy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/tools"
)

// 真实纯校验仅由同一工具装配注入；无配置时拒绝。
func TestWebFetchPolicyRequiresIndependentApproval(t *testing.T) {
	valid := json.RawMessage(`{"url":"https://public.example/help"}`)
	for _, mode := range []Effect{Ask, Allow, Deny} {
		workspace, err := tools.NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
		if err != nil {
			t.Fatal(err)
		}
		gate, err := New("ask", string(mode), nil, tools.ApplyPatch{Workspace: workspace})
		if err != nil {
			t.Fatal(err)
		}
		off, err := gate.Decide("web_fetch", valid)
		if err != nil || off.Effect != Deny {
			t.Errorf("unconfigured web_fetch allowed: exec=%s decision=%s err=%v", mode, off.Effect, err)
		}
		gate.WebFetchApprovalTarget = tools.WebFetchApprovalTarget

		want := Ask
		if mode == Deny {
			want = Deny
		}
		decision, err := gate.Decide("web_fetch", valid)
		if err != nil || decision.Effect != want || decision.Fingerprint == "" || want == Ask && decision.Summary != "Read public HTTPS once: https://public.example/help" {
			t.Errorf("configured public read: exec=%s wanted %s got %s err=%v", mode, want, decision.Effect, err)
		}
		for _, invalid := range []json.RawMessage{
			json.RawMessage(`{"url":"http://127.0.0.1/"}`), json.RawMessage(`{"url":"https://public.example/","method":"POST"}`),
		} {
			decision, err := gate.Decide("web_fetch", invalid)
			if err != nil || decision.Effect != Deny {
				t.Errorf("invalid proposal allowed: %s %v", decision.Effect, err)
			}
		}
		search, err := gate.Decide("web_search", json.RawMessage(`{"query":"fixture"}`))
		if err != nil || search.Effect != Deny {
			t.Errorf("unconfigured search granted: %s %v", search.Effect, err)
		}
		exec, err := gate.Decide("exec_command", json.RawMessage(`{"argv":["fixture-tool","--help"]}`))
		if err != nil || exec.Effect != mode {
			t.Fatalf("original exec changed: %s %v", exec.Effect, err)
		}
	}
}

// 真实工具的纯校验必须拒绝短值路径，不能作为有效地址显示并请求审批。
func TestWebFetchPolicyRejectsCredentialAssignmentPaths(t *testing.T) {
	for _, mode := range []Effect{Ask, Allow} {
		gate, err := New("ask", string(mode), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		gate.WebFetchApprovalTarget = tools.WebFetchApprovalTarget
		for _, suffix := range []string{"password=hunter2", "api_key=abc", "token:xyz"} {
			raw, _ := json.Marshal(map[string]string{"url": "https://public.example/" + suffix})
			decision, err := gate.Decide("web_fetch", raw)
			if err != nil || decision.Effect != Deny || strings.Contains(decision.Summary, suffix) {
				t.Errorf("short assignment reached approval: mode=%s effect=%s", mode, decision.Effect)
			}
		}
	}
}
