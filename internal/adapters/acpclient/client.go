// [INPUT]: 串行 ACP v1 连接与显式工作目录、会话和文本。
// [OUTPUT]: 能力、会话编号、有限事件及回合停止原因。
// [POS]: 外部会话不对应 YiFold Run。历史回放不混入本次回答。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package acpclient

import (
	"context"
	"errors"
	"regexp"
)

type Capabilities struct {
	Load   bool `json:"load"`
	Resume bool `json:"resume"`
	List   bool `json:"list"`
}
type Update struct{ Kind, Text string }

var sessionID = regexp.MustCompile(`^[a-zA-Z0-9_.:/+-]{1,256}$`)
var ErrUnsupported = errors.New("该 Agent 未声明会话恢复能力")

func ValidSession(id string) bool { return sessionID.MatchString(id) }

// Initialize 不声明客户机文件、终端、登录或扩展能力。
func (c *Client) Initialize(ctx context.Context) (Capabilities, error) {
	if c.initialized {
		return Capabilities{}, ErrProtocol
	}
	var reply struct {
		ProtocolVersion   int
		AgentCapabilities *struct {
			LoadSession         bool
			SessionCapabilities struct{ Resume, List *struct{} }
		}
	}
	params := map[string]any{"protocolVersion": 1, "clientCapabilities": struct{}{}, "clientInfo": map[string]string{"name": "yifold", "version": "1"}}
	if err := c.call(ctx, "initialize", params, &reply, nil); err != nil {
		return Capabilities{}, err
	}
	a := reply.AgentCapabilities
	if reply.ProtocolVersion != 1 || a == nil {
		return Capabilities{}, ErrProtocol
	}
	c.initialized = true
	c.caps = Capabilities{Load: a.LoadSession, Resume: a.SessionCapabilities.Resume != nil, List: a.SessionCapabilities.List != nil}
	return c.caps, nil
}

// Open 只执行所选路径。恢复失败不会派生新会话。
func (c *Client) Open(ctx context.Context, cwd, existing string) (string, error) {
	if !c.initialized || c.session != "" {
		return "", ErrProtocol
	}
	params := map[string]any{"cwd": cwd, "mcpServers": []string{}}
	method := "session/new"
	if existing != "" {
		if !ValidSession(existing) {
			return "", ErrProtocol
		}
		switch {
		case c.caps.Resume:
			method = "session/resume"
		case c.caps.Load:
			method = "session/load"
		default:
			return "", ErrUnsupported
		}
		params["sessionId"] = existing
		c.session = existing
	}
	var reply struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, method, params, &reply, nil); err != nil {
		return "", err
	}
	if existing == "" {
		c.session = reply.SessionID
	} else if reply.SessionID != "" && reply.SessionID != existing {
		return "", ErrProtocol
	}
	if !ValidSession(c.session) {
		return "", ErrProtocol
	}
	return c.session, nil
}

func (c *Client) Prompt(ctx context.Context, text string, notify func(Update)) (string, error) {
	if !c.initialized || c.session == "" {
		return "", ErrProtocol
	}
	params := map[string]any{"sessionId": c.session, "prompt": []map[string]string{{"type": "text", "text": text}}}
	var reply struct {
		StopReason string `json:"stopReason"`
	}
	if err := c.call(ctx, "session/prompt", params, &reply, notify); err != nil {
		return "", err
	}
	switch reply.StopReason {
	case "end_turn", "max_tokens", "max_turn_requests", "refusal", "cancelled":
		return reply.StopReason, nil
	}
	return "", ErrProtocol
}
