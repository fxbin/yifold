// [INPUT]: 内存双向管道、合成的 ACP 请求和回包。
// [OUTPUT]: 固定握手、恢复、回放隔离、取消与反向授权边界。
// [POS]: 仅验证协议，不调用模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package acpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func scripted(t *testing.T, lines ...string) (*Client, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	c := New(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out)
	t.Cleanup(c.Close)
	return c, &out
}

func TestACPCapabilityAndHistory(t *testing.T) {
	for _, tc := range []struct{ caps, method string }{
		{`{"loadSession":true}`, "session/load"},
		{`{"sessionCapabilities":{"resume":{}}}`, "session/resume"},
		{`{}`, ""},
	} {
		c, out := scripted(t,
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":`+tc.caps+`}}`,
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"old","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"history"}}}}`,
			`{"jsonrpc":"2.0","id":2,"result":{}}`,
			`{"jsonrpc":"2.0","id":"perm","method":"session/request_permission","params":{"sessionId":"old"}}`,
			`{"jsonrpc":"2.0","id":45,"method":"terminal/create","params":{}}`,
			`{"jsonrpc":"2.0","id":46,"method":"fs/write_text_file","params":{}}`,
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"old","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"answer"}}}}`,
			`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
		if _, err := c.Initialize(t.Context()); err != nil {
			t.Fatal(err)
		}
		id, err := c.Open(t.Context(), "/repo", "old")
		if tc.method == "" {
			if !errors.Is(err, ErrUnsupported) || strings.Contains(out.String(), "session/") {
				t.Fatal("unexpected fallback", out.String())
			}
			continue
		}
		if err != nil || id != "old" {
			t.Fatal(id, err)
		}
		var updates []Update
		stop, err := c.Prompt(t.Context(), "go", func(u Update) { updates = append(updates, u) })
		if err != nil || stop != "end_turn" || len(updates) != 2 || updates[0].Kind != "permission_denied" || updates[1].Text != "answer" {
			t.Fatal(stop, err, updates)
		}
		for _, match := range []string{tc.method, `"clientCapabilities":{}`, `"mcpServers":[]`, `"outcome":"cancelled"`, `"id":"perm"`} {
			if !strings.Contains(out.String(), match) {
				t.Fatal(match, out.String())
			}
		}
		if strings.Contains(out.String(), "session/new") || strings.Count(out.String(), "-32601") != 2 {
			t.Fatal(out.String())
		}
	}
}

func TestACPRejectsInvalidFrames(t *testing.T) {
	for _, raw := range []string{
		`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":2,"agentCapabilities":{}}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"protocolVersion":1,"agentCapabilities":{}}}`,
		`{"jsonrpc":"2.0","id":1,"id":1,"result":{}}`,
		`{"jsonrpc":"2.0","id":1,"result":{},"error":{}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"secret-response"}}`,
		strings.Repeat("a", 1<<20),
	} {
		c, _ := scripted(t, raw)
		if _, err := c.Initialize(t.Context()); err == nil || strings.Contains(err.Error(), "secret-response") {
			t.Fatal(err)
		}
	}
	c, _ := scripted(t, `{"jsonrpc":"2.0","id":1,"result":{"sessionId":"one"}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"two","update":{"sessionUpdate":"tool_call"}}}`)
	c.initialized = true
	if _, err := c.Open(t.Context(), "/repo", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Prompt(t.Context(), "q", func(Update) { t.Fatal("foreign update") }); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
}

func TestACPCancelRequiresReply(t *testing.T) {
	for _, stop := range []string{"cancelled", "end_turn"} {
		conn, peer := net.Pipe()
		_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
		c := New(conn, conn)
		c.initialized = true
		c.session = "session-7"
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { _, err := c.Prompt(ctx, "slow", nil); result <- err }()
		d := json.NewDecoder(peer)
		var prompt, notification message
		if d.Decode(&prompt) != nil || prompt.Method != "session/prompt" {
			t.Fatal(prompt)
		}
		cancel()
		if d.Decode(&notification) != nil || notification.Method != "session/cancel" || notification.ID != nil || string(notification.Params) != `{"sessionId":"session-7"}` {
			t.Fatal(notification)
		}
		_, _ = peer.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"stopReason":"` + stop + `"}}` + "\n"))
		err := <-result
		if stop == "cancelled" && err != nil || stop != "cancelled" && !errors.Is(err, ErrUnconfirmed) {
			t.Fatal(stop, err)
		}
		c.Close()
		_ = conn.Close()
		_ = peer.Close()
	}
}

func TestACPToolContentDoesNotBecomeAssistantText(t *testing.T) {
	c, _ := scripted(t,
		`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{}}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"abc"}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"abc","update":{"sessionUpdate":"tool_call","toolCallId":"read","title":"Read","content":[]}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"abc","update":{"sessionUpdate":"tool_call_update","toolCallId":"read","status":"completed","content":[{"type":"content","content":{"type":"text","text":"private"}}]}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"abc","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"answer"}}}}`,
		`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	if _, err := c.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Open(t.Context(), "/repo", ""); err != nil {
		t.Fatal(err)
	}
	var updates []Update
	stop, err := c.Prompt(t.Context(), "ask", func(u Update) { updates = append(updates, u) })
	if err != nil || stop != "end_turn" || len(updates) != 3 || updates[0] != (Update{Kind: "tool_call"}) || updates[1] != (Update{Kind: "tool_call_update"}) || updates[2] != (Update{Kind: "text", Text: "answer"}) {
		t.Fatal(stop, err, updates)
	}
}
