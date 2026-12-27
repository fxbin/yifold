// [INPUT]: 用户选定的工作区、ACP 入口、确认摘要与单轮文本。
// [OUTPUT]: 同进程多轮会话、只读进度快照、停止和受限关闭。
// [POS]: 独立于内置 Run 和任务验收。每次发送重新核对授权，不自动重试。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/adapters/acpclient"
	"github.com/fxbin/yifold/internal/contract"
)

type ACPRequest struct {
	Workspace string `json:"workspace"`
	Agent     string `json:"agent"`
	Digest    string `json:"digest"`
	Session   string `json:"session"`
	Text      string `json:"text"`
	Probe     bool   `json:"probe"`
	Network   bool   `json:"network"`
	UseKey    bool   `json:"use_key"`
	// 续聊一次性引用已完成的上一轮。空值只用于首次连接。
	Previous string `json:"previous"`
}

// ACPView 仅表示外部回合的投影，不提供已验收或已批准标志。
type ACPView struct {
	ID           string                 `json:"id"`
	Agent        string                 `json:"agent"`
	Session      string                 `json:"session"`
	Phase        string                 `json:"phase"`
	StopReason   string                 `json:"stop_reason"`
	Answer       string                 `json:"answer"`
	Detail       string                 `json:"detail"`
	Tools        int                    `json:"tools"`
	Denied       int                    `json:"denied"`
	Capabilities acpclient.Capabilities `json:"capabilities"`
	Connected    bool                   `json:"connected"`
	Running      bool                   `json:"running"`
}

var errACPBusy = errors.New("ACP 会话忙碌或选择已过期")
var errACPClosed = errors.New("ACP 连接已关闭，请重新选择")

// ACPConnection 的零值可使用。每个桌面窗口或 CLI 独占一个连接。
type ACPConnection struct {
	mu     sync.Mutex
	view   ACPView
	owner  ACPRequest
	link   *acpLink
	cancel context.CancelFunc
	done   chan struct{}
	idle   *time.Timer
	closed bool
}

func (c *ACPConnection) Start(q ACPRequest) (ACPView, error) {
	if !contract.ValidEvidenceDigest(q.Digest) || !slices.ContainsFunc(acpRecipes, func(r acpRecipe) bool { return r.id == q.Agent }) || len(q.Workspace) > 4096 || q.Workspace == "" || (q.Session != "" && !acpclient.ValidSession(q.Session)) ||
		len(q.Text) > 64<<10 || !utf8.ValidString(q.Text) || strings.ContainsRune(q.Text, 0) ||
		q.Probe && (q.Text != "" || q.Session != "" || q.Network || q.UseKey || q.Previous != "") ||
		!q.Probe && (strings.TrimSpace(q.Text) == "" || q.UseKey && !q.Network) {
		return ACPView{}, errors.New("请核对 ACP 会话、网络选择与输入")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ACPView{}, errACPClosed
	}
	if c.view.Running {
		return ACPView{}, errACPBusy
	}
	if q.Previous != "" {
		if c.link == nil || c.view.ID != q.Previous || c.owner.Workspace != q.Workspace || c.owner.Agent != q.Agent || c.owner.Digest != q.Digest ||
			q.Session != c.view.Session || c.owner.Network != q.Network || c.owner.UseKey != q.UseKey {
			return ACPView{}, errACPBusy
		}
	} else if c.link != nil {
		return ACPView{}, errACPBusy
	}
	if c.idle != nil {
		c.idle.Stop()
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ACPView{}, errACPSelection
	}
	v := ACPView{ID: hex.EncodeToString(nonce[:]), Agent: q.Agent, Phase: "starting", Running: true}
	if c.link != nil {
		v.Capabilities = c.view.Capabilities
		v.Session = c.view.Session
		v.Connected = true
	}
	c.view = v
	c.owner = q
	c.owner.Text = ""
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	c.cancel = cancel
	c.done = make(chan struct{})
	go c.run(ctx, q, v, c.link)
	return v, nil
}

// Read 只按发起方持有的本轮编号读取，防止旧页面误取新会话。
func (c *ACPConnection) Read(id string) (ACPView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" || c.view.ID != id {
		return ACPView{}, errACPBusy
	}
	return c.view, nil
}

// Stop 只停止指定回合。空闲时直接释放外部进程。
func (c *ACPConnection) Stop(id string) error {
	c.mu.Lock()
	if id == "" || c.view.ID != id {
		c.mu.Unlock()
		return errACPBusy
	}
	if c.view.Running {
		c.cancel()
		c.mu.Unlock()
		return nil
	}
	if c.idle != nil {
		c.idle.Stop()
	}
	link := c.link
	if link == nil {
		c.mu.Unlock()
		return nil
	}
	c.link = nil
	c.view.Connected = false
	c.view.Running = true
	c.done = make(chan struct{})
	c.mu.Unlock()
	err := link.close()
	c.mu.Lock()
	c.view.Running = false
	if err != nil {
		c.view.Phase = "unknown"
		c.view.Detail = err.Error()
		c.closed = true
	}
	close(c.done)
	c.mu.Unlock()
	return err
}

func (c *ACPConnection) Shutdown(timeout time.Duration) error {
	c.mu.Lock()
	c.closed = true
	id := c.view.ID
	c.mu.Unlock()
	if id == "" {
		return nil
	}
	if err := c.Stop(id); err != nil {
		return err
	}
	c.mu.Lock()
	done := c.done
	c.mu.Unlock()
	select {
	case <-done:
		c.mu.Lock()
		failed := c.view.Phase == "unknown"
		c.mu.Unlock()
		if failed {
			return acpclient.ErrUnconfirmed
		}
		return nil
	case <-time.After(timeout):
		return acpclient.ErrUnconfirmed
	}
}

func (c *ACPConnection) publish(v ACPView) { c.mu.Lock(); c.view = v; c.mu.Unlock() }

func (c *ACPConnection) run(ctx context.Context, q ACPRequest, v ACPView, link *acpLink) {
	var err error
	var receipt *acpRecord
	// 运行期间只有本协程持有管道。终态必须在回收或转入空闲后发布。
	defer func() {
		c.mu.Lock()
		keep := err == nil && !q.Probe && v.StopReason == "end_turn" && ctx.Err() == nil && !c.closed
		if !keep {
			c.mu.Unlock()
			if link != nil {
				if closeErr := link.close(); closeErr != nil {
					err = closeErr
					c.mu.Lock()
					c.closed = true
					c.mu.Unlock()
				}
				link = nil
			}
			c.mu.Lock()
		}
		c.cancel()
		v.Running = false
		v.Connected = keep
		switch {
		case err != nil:
			v.Phase = "failed"
			if errors.Is(err, acpclient.ErrAuth) {
				v.Phase = "auth_required"
			}
			if errors.Is(err, context.Canceled) {
				v.Phase = "cancelled"
			}
			v.Detail = err.Error()
			if errors.Is(err, acpclient.ErrProtocol) || errors.Is(err, acpclient.ErrUnconfirmed) || errors.Is(err, acpclient.ErrDisconnected) || errors.Is(err, context.DeadlineExceeded) {
				v.Phase = "unknown"
			}
		case q.Probe:
			v.Phase = "ready"
		case v.StopReason == "cancelled":
			v.Phase = "cancelled"
		default:
			v.Phase = "finished"
		}
		if receipt != nil && receipt.finish(v) != nil {
			v.Phase = "unknown"
			v.Detail = "本地结果记录失败，请勿重发"
			if link != nil {
				_ = link.close()
				link = nil
				v.Connected = false
			}
		}
		c.view = v
		c.link = link
		if link != nil {
			c.idle = time.AfterFunc(5*time.Minute, func() { _ = c.Stop(v.ID) })
		}
		close(c.done)
		c.mu.Unlock()
	}()
	spec, err := resolveACP(q)
	if err != nil {
		return
	}
	if ctx.Err() != nil {
		err = ctx.Err()
		return
	}
	receipt, err = startACPRecord(q, v.ID)
	if err != nil {
		return
	}
	if link == nil {
		link, err = spec.launch(q)
		if err != nil {
			return
		}
		setup, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		v.Phase = "initializing"
		c.publish(v)
		v.Capabilities, err = link.client.Initialize(setup)
		if err != nil || q.Probe {
			return
		}
		v.Phase = "opening"
		c.publish(v)
		v.Session, err = link.client.Open(setup, spec.workspace.Root, q.Session)
		if err != nil {
			return
		}
		if link.sanitize(v.Session) != v.Session {
			v.Session = ""
			err = acpclient.ErrProtocol
			return
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
		return
	}
	v.Phase = "responding"
	v.Connected = true
	c.publish(v)
	var answer strings.Builder
	var over bool
	var last time.Time
	turn, cancel := context.WithCancel(ctx)
	defer cancel()
	v.StopReason, err = link.client.Prompt(turn, q.Text, func(u acpclient.Update) {
		switch u.Kind {
		case "text":
			if answer.Len()+len(u.Text) > 256<<10 {
				over = true
				cancel()
				return
			}
			answer.WriteString(u.Text)
		case "tool_call":
			v.Tools++
		case "permission_denied":
			v.Denied++
		}
		if time.Since(last) >= 100*time.Millisecond {
			// 含显式凭据的会话先拼完所有分片，避免泄出跨分片密钥。
			if link.secret == "" {
				v.Answer = link.sanitize(answer.String())
			}
			c.publish(v)
			last = time.Now()
		}
	})
	v.Answer = link.sanitize(answer.String())
	if ctx.Err() != nil && v.StopReason != "cancelled" {
		err = acpclient.ErrUnconfirmed
	}
	if over {
		err = acpclient.ErrProtocol
	}
}
