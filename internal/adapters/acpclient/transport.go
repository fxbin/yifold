// [INPUT]: 宿主已授权并受限的 stdio 双向流。
// [OUTPUT]: 串行 JSON-RPC 请求、会话通知与有界取消。
// [POS]: 不选择进程或凭据。协议失败后由宿主回收进程。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package acpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

var (
	ErrProtocol     = errors.New("ACP 协议无效或超出限制")
	ErrDisconnected = errors.New("ACP 连接中断，结果未确认")
	ErrRejected     = errors.New("外部 Agent 拒绝了请求")
	ErrAuth         = errors.New("外部 Agent 需要认证")
	ErrUnconfirmed  = errors.New("未收到取消确认，请核对外部会话")
)

// Client 仅允许一个调用者串行操作。关闭输入输出流由装配方负责。
type Client struct {
	input       chan []byte
	output      io.Writer
	done        chan struct{}
	initialized bool
	seq         uint64
	session     string
	caps        Capabilities
}

// New 启动单个读泵，等待 initialize。Close 只停止投递，宿主须同时关闭管道。
func New(reader io.Reader, writer io.Writer) *Client {
	c := &Client{input: make(chan []byte), output: writer, done: make(chan struct{})}
	go func() {
		defer close(c.input)
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			line := append([]byte(nil), scanner.Bytes()...)
			select {
			case c.input <- line:
			case <-c.done:
				return
			}
		}
	}()
	return c
}

func (c *Client) Close() { close(c.done) }

func (c *Client) send(ctx context.Context, msg map[string]any) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	msg["jsonrpc"] = "2.0"
	raw, err := json.Marshal(msg)
	if err != nil || len(raw) > 1<<20 {
		return ErrProtocol
	}
	result := make(chan error, 1)
	go func() {
		n, err := c.output.Write(append(raw, '\n'))
		if err == nil && n != len(raw)+1 {
			err = io.ErrShortWrite
		}
		result <- err
	}()
	select {
	// 写入开始后先确认帧是否完整交给进程。与取消同时完成时仍须发送 session/cancel。
	case <-time.After(2 * time.Second):
		return ErrDisconnected
	case err := <-result:
		if err != nil {
			return ErrDisconnected
		}
		return nil
	}
}

type message struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

func (c *Client) call(ctx context.Context, method string, params any, dst any, notify func(Update)) error {
	c.seq++
	id := strconv.FormatUint(c.seq, 10)
	if err := c.send(ctx, map[string]any{"id": c.seq, "method": method, "params": params}); err != nil {
		return err
	}
	cancelled := false
	total := 0
	for count := 0; count < 16384; count++ {
		select {
		case <-ctx.Done():
			if cancelled {
				return ErrUnconfirmed
			}
			if method != "session/prompt" {
				return ctx.Err()
			}
			cancelled = true
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if c.send(ctx, map[string]any{"method": "session/cancel", "params": map[string]string{"sessionId": c.session}}) != nil {
				return ErrUnconfirmed
			}
		case line, ok := <-c.input:
			if !ok {
				return ErrDisconnected
			}
			total += len(line)
			if total > 8<<20 {
				return ErrProtocol
			}
			var m message
			if _, err := canonicaljson.NormalizeObjectMembers(line); err != nil || json.Unmarshal(line, &m) != nil || m.Version != "2.0" {
				return ErrProtocol
			}
			if m.Method != "" {
				if m.Result != nil || m.Error != nil {
					return ErrProtocol
				}
				if err := c.receive(context.WithoutCancel(ctx), m, notify); err != nil {
					return err
				}
				continue
			}
			if string(m.ID) != id || (m.Result == nil) == (m.Error == nil) {
				return ErrProtocol
			}
			if m.Error != nil {
				if cancelled {
					return ErrUnconfirmed
				}
				var problem struct{ Code int }
				if json.Unmarshal(m.Error, &problem) != nil {
					return ErrProtocol
				}
				if problem.Code == -32000 {
					return ErrAuth
				}
				return ErrRejected
			}
			if len(m.Result) == 0 || m.Result[0] != '{' || json.Unmarshal(m.Result, dst) != nil {
				return ErrProtocol
			}
			if cancelled {
				var stop struct{ StopReason string }
				if json.Unmarshal(m.Result, &stop) != nil || stop.StopReason != "cancelled" {
					return ErrUnconfirmed
				}
			}
			return nil
		}
	}
	return ErrProtocol
}

func (c *Client) receive(ctx context.Context, m message, notify func(Update)) error {
	if m.ID != nil {
		if len(m.ID) > 256 || (m.ID[0] != '"' && (m.ID[0] < '0' || m.ID[0] > '9') && m.ID[0] != '-') {
			return ErrProtocol
		}
		response := map[string]any{"id": m.ID}
		if m.Method == "session/request_permission" {
			// 不声明文件、终端或持久授权能力。对端不能借反向请求扩大权限。
			response["result"] = map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
			if notify != nil {
				notify(Update{Kind: "permission_denied"})
			}
		} else {
			response["error"] = map[string]any{"code": -32601, "message": "Method not found"}
		}
		return c.send(ctx, response)
	}
	if m.Method != "session/update" {
		return nil
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			Content json.RawMessage
		}
	}
	if json.Unmarshal(m.Params, &p) != nil || p.SessionID == "" || p.Update.Kind == "" {
		return ErrProtocol
	}
	// session/new 在回复前可发出配置通知，此时尚未取得会话 ID。
	if c.session == "" {
		return nil
	}
	if p.SessionID != c.session {
		return ErrProtocol
	}
	if notify == nil {
		return nil
	}
	switch p.Update.Kind {
	case "agent_message_chunk":
		// 工具的 content 是数组，回答分片才是单个内容块。
		var content struct{ Type, Text string }
		if json.Unmarshal(p.Update.Content, &content) != nil || content.Type == "" {
			return ErrProtocol
		}
		if content.Type == "text" {
			notify(Update{Kind: "text", Text: content.Text})
		}
	case "tool_call", "tool_call_update", "plan":
		notify(Update{Kind: p.Update.Kind})
	}
	return nil
}
