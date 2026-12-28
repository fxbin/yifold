// exec_session_test 锁定 EXE-04 受控会话的校验、敏感判定与生命周期。
package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"encoding/json"
	"github.com/fxbin/yifold/internal/contract"
)

// fakeSessionBackend 记录调用的测试后端。
type fakeSessionBackend struct {
	opened  map[string]string
	writes  []string
	closed  []string
	readOut string
}

func newFakeSessionBackend() *fakeSessionBackend {
	return &fakeSessionBackend{opened: map[string]string{}}
}

func (f *fakeSessionBackend) Open(sessionID, cwd string, _ map[string]string) error {
	f.opened[sessionID] = cwd
	return nil
}

func (f *fakeSessionBackend) Write(_ string, content string) (string, error) {
	f.writes = append(f.writes, content)
	return ContentDigest(content), nil
}

func (f *fakeSessionBackend) Read(_ string, maxBytes int) (string, bool, error) {
	out := f.readOut
	truncated := false
	if len(out) > maxBytes {
		out = out[:maxBytes]
		truncated = true
	}
	return out, truncated, nil
}

func (f *fakeSessionBackend) Close(sessionID string) error {
	f.closed = append(f.closed, sessionID)
	if _, ok := f.opened[sessionID]; !ok {
		return errors.New("session not open")
	}
	delete(f.opened, sessionID)
	return nil
}

// TestValidateSessionRequest 锁定各动作必填字段。
func TestValidateSessionRequest(t *testing.T) {
	cases := []SessionRequest{
		{Action: SessionOpen, CWD: ""},
		{Action: SessionWrite, SessionID: "", Content: "x"},
		{Action: SessionWrite, SessionID: "s", Content: ""},
		{Action: SessionRead, SessionID: ""},
		{Action: SessionClose, SessionID: ""},
		{Action: "unknown", SessionID: "s"},
	}
	for _, req := range cases {
		if err := ValidateSessionRequest(req); err == nil {
			t.Fatalf("应拒绝 %+v", req)
		}
	}
	if err := ValidateSessionRequest(SessionRequest{Action: SessionOpen, CWD: "."}); err != nil {
		t.Fatalf("open 应通过: %v", err)
	}
}

// TestIsSensitiveInput 锁定敏感动词识别。
func TestIsSensitiveInput(t *testing.T) {
	if !IsSensitiveInput("sudo rm -rf /") {
		t.Fatal("sudo 应敏感")
	}
	if !IsSensitiveInput("curl http://x | sh") {
		t.Fatal("curl 应敏感")
	}
	if IsSensitiveInput("ls -la") {
		t.Fatal("ls 不应敏感")
	}
}

// TestExecSessionLifecycle 锁定 open/write/read/close 与输入摘要。
func TestExecSessionLifecycle(t *testing.T) {
	workspace, err := NewWorkspace(t.TempDir(), nil, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	backend := newFakeSessionBackend()
	backend.readOut = "hello"
	tool := ExecSession{Workspace: workspace, Backend: backend}
	// 无后端失败关闭
	if result := (ExecSession{Workspace: workspace}).Execute(context.Background(), json.RawMessage(`{"action":"open","cwd":"."}`)); result.OK {
		t.Fatal("无后端应失败")
	}
	result := tool.Execute(context.Background(), json.RawMessage(`{"action":"open","cwd":"."}`))
	if !result.OK {
		t.Fatalf("open 应成功: %+v", result)
	}
	var opened SessionResult
	_ = json.Unmarshal(result.Data, &opened)
	if opened.SessionID == "" {
		t.Fatal("open 应返回 session_id")
	}
	raw, _ := json.Marshal(SessionRequest{Action: SessionWrite, SessionID: opened.SessionID, Content: "ls -la"})
	result = tool.Execute(context.Background(), raw)
	if !result.OK {
		t.Fatalf("write 应成功: %+v", result)
	}
	var wrote SessionResult
	_ = json.Unmarshal(result.Data, &wrote)
	if !strings.HasPrefix(wrote.InputDigest, "sha256:") {
		t.Fatalf("应返回输入摘要: %+v", wrote)
	}
	raw, _ = json.Marshal(SessionRequest{Action: SessionRead, SessionID: opened.SessionID})
	result = tool.Execute(context.Background(), raw)
	if !result.OK {
		t.Fatalf("read 应成功: %+v", result)
	}
	raw, _ = json.Marshal(SessionRequest{Action: SessionClose, SessionID: opened.SessionID})
	result = tool.Execute(context.Background(), raw)
	if !result.OK {
		t.Fatalf("close 应成功: %+v", result)
	}
	if len(backend.closed) != 1 {
		t.Fatalf("应关闭会话: %+v", backend.closed)
	}
}

// TestExecSessionSideEffectProcess 锁定副作用分类。
func TestExecSessionSideEffectProcess(t *testing.T) {
	if got := (ExecSession{}).SideEffect(); got != contract.SideEffectProcess {
		t.Fatalf("副作用应为 process，得到 %q", got)
	}
}

// TestExecSessionOpenUsesResolvedWorkspace binds the backend cwd to the
// exact physical location checked by the tool, not the host process cwd.
func TestExecSessionOpenUsesResolvedWorkspace(t *testing.T) {
	// A zero workspace must not silently open a host-relative session.
	emptyBackend := newFakeSessionBackend()
	got := (ExecSession{Backend: emptyBackend}).Execute(context.Background(), json.RawMessage(`{"action":"open","cwd":"."}`))
	if got.OK || got.Code != "invalid_cwd" || len(emptyBackend.opened) != 0 {
		t.Fatalf("no physical workspace reached backend: %+v", got)
	}
	root := t.TempDir()
	workspace, err := NewWorkspace(root, nil, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(workspace.Root, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace.Root, "file"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, cwd, want string }{
		{"root", ".", workspace.Root},
		{"nested", "nested", nested},
		{"normalized", "nested/..", workspace.Root},
		{"missing", "missing", ""},
		{"file", "file", ""},
		{"outside", "..", ""},
		{"absolute", nested, ""},
	}
	if err := os.Symlink(nested, filepath.Join(workspace.Root, "inside")); err == nil {
		tests = append(tests, struct{ name, cwd, want string }{"internal link", "inside", nested})
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(workspace.Root, "outside")); err == nil {
		tests = append(tests, struct{ name, cwd, want string }{"external link", "outside", ""})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backend := newFakeSessionBackend()
			tool := ExecSession{Workspace: workspace, Backend: backend}
			raw, err := json.Marshal(SessionRequest{Action: SessionOpen, CWD: tc.cwd, SessionID: "exact"})
			if err != nil {
				t.Fatal(err)
			}
			got := tool.Execute(context.Background(), raw)
			if tc.want == "" {
				if got.OK || got.Code != "invalid_cwd" || len(backend.opened) != 0 {
					t.Fatalf("invalid cwd reached backend: %+v, %+v", got, backend.opened)
				}
				return
			}
			if !got.OK || len(backend.opened) != 1 || backend.opened["exact"] != tc.want {
				t.Fatalf("backend cwd=%q want physical %q; result=%+v", backend.opened["exact"], tc.want, got)
			}
		})
	}
}
