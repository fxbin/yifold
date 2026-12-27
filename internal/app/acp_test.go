//go:build darwin || linux

// [INPUT]: 临时 PATH 下的合成 ACP 进程和隔离用户目录。
// [OUTPUT]: 覆盖五个入口、启动选择、沙箱、审批、连续回合与记录。
// [POS]: 不打开网络，不访问个人 Agent 配置。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/runtime/tools"
)

func acpFixture(t *testing.T) (string, string) {
	t.Helper()
	root, bin, home := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "never-inherit-this-marker")
	for _, name := range []string{"codex-acp", "dsh", "gemini", "claude-agent-acp", "pi-acp"} {
		script := `#!/bin/sh
set -eu
test -z "${OPENAI_API_KEY:-}" || exit 1
case "$0" in
  */gemini) test "$*" = "--acp";;
  */dsh) test "$*" = "--profile acp";;
  *) test "$#" = 0;;
esac
n=0
while IFS= read -r line; do
 n=$((n+1))
 case "$line" in
  *initialize*) echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}';;
  *session/new*) echo '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"fixture-1"}}';;
  *session/prompt*)
   if (echo forbidden >./unexpected-write) 2>/dev/null; then exit 2; fi
   echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}}'
   echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" world"}}}}'
   echo '{"jsonrpc":"2.0","id":'"$n"',"result":{"stopReason":"end_turn"}}';;
  *) exit 1;;
 esac
done
`
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	canonical, err := filepath.EvalSymlinks(bin)
	if err != nil {
		t.Fatal(err)
	}
	return root, canonical
}

func acpWait(t *testing.T, c *ACPConnection, id string) ACPView {
	t.Helper()
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		v, err := c.Read(id)
		if err != nil {
			t.Fatal(err)
		}
		if !v.Running {
			return v
		}
	}
	t.Fatal("外部进程未退出")
	return ACPView{}
}

func TestACPExternalConversations(t *testing.T) {
	if !tools.OSSandboxAvailable() {
		t.Skip("当前环境无可用原生沙箱，另测拒绝启动")
	}
	root, bin := acpFixture(t)
	rows, err := (Service{}).ACPAgents(root)
	if err != nil || len(rows) != 5 {
		t.Fatal(rows, err)
	}
	for _, r := range rows {
		if filepath.Dir(r.Executable) != bin || r.Digest == "" {
			t.Fatal(r)
		}
		var c ACPConnection
		q := ACPRequest{Agent: r.ID, Digest: r.Digest, Workspace: root, Text: "private-question"}
		started, err := c.Start(q)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.Start(q); err == nil {
			t.Fatal("重复启动")
		}
		v := acpWait(t, &c, started.ID)
		if v.Answer != "hello world" || !v.Connected || v.Session != "fixture-1" || v.StopReason != "end_turn" {
			t.Fatalf("%+v", v)
		}
		q.Session = v.Session
		q.Previous = v.ID
		q.Network = true
		if _, err = c.Start(q); err == nil {
			t.Fatal("续聊扩大权限")
		}
		q.Network = false
		second, err := c.Start(q)
		if err != nil {
			t.Fatal(err)
		}
		if c.Stop(v.ID) == nil {
			t.Fatal("旧编号停止了新回合")
		}
		if v = acpWait(t, &c, second.ID); v.Answer != "hello world" || !v.Connected {
			t.Fatal(v)
		}
		if err = c.Shutdown(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".yifold", "acp-runs", second.ID+".jsonl"))
		if err != nil || strings.Count(string(data), "\n") != 2 || strings.Contains(string(data), "private-question") || strings.Contains(string(data), "hello world") {
			t.Fatal(err, string(data))
		}
	}
	if _, err := os.Stat(filepath.Join(root, "unexpected-write")); !os.IsNotExist(err) {
		t.Fatal("项目被写入")
	}
}

func TestACPPolicyAndSelection(t *testing.T) {
	root, bin := acpFixture(t)
	rows, err := (Service{}).ACPAgents(root)
	if !tools.OSSandboxAvailable() {
		if err == nil {
			t.Fatal("缺少沙箱时开放启动")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	q := ACPRequest{Workspace: root, Agent: rows[0].ID, Digest: rows[0].Digest}
	if err = os.WriteFile(filepath.Join(bin, "codex-acp"), []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = resolveACP(q); err == nil {
		t.Fatal("启动项变化仍可使用旧确认")
	}
	if err = os.Mkdir(filepath.Join(root, ".agent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, ".agent", "config.yaml"), []byte("version: 2\nprovider:\n  base_url: https://example.invalid\n  model: test\npolicy:\n  exec: deny\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = (Service{}).ACPAgents(root); err == nil {
		t.Fatal("执行禁令未生效")
	}
}
