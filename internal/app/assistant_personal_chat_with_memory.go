package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
)

// NativePersonalChatWithMemoryRequest 仅显式选择同一角色的一份原资料版本。
type NativePersonalChatWithMemoryRequest struct {
	NativePersonalChatRequest
	MemoryID   string `json:"memory_id"`
	BaseDigest string `json:"base_digest"`
}

// NativePersonalChatSelectedMemory 供用户核对本地原记录；只有 Kind/Text 发给模型。
type NativePersonalChatSelectedMemory struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	Source    string    `json:"source"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type NativePersonalChatWithMemoryPreview struct {
	NativePersonalChatPreview
	MemoryID     string                            `json:"memory_id"`
	BaseDigest   string                            `json:"base_digest"`
	MemoryDigest string                            `json:"memory_digest,omitempty"`
	Memory       *NativePersonalChatSelectedMemory `json:"memory,omitempty"`
	MemoryText   string                            `json:"memory_text,omitempty"`
}

type NativePersonalChatWithMemoryConfirmRequest struct {
	NativePersonalChatWithMemoryRequest
	ChatID          string    `json:"chat_id"`
	RunID           string    `json:"run_id"`
	CreatedAt       time.Time `json:"created_at"`
	ValidUntil      time.Time `json:"valid_until"`
	ReviewDigest    string    `json:"review_digest"`
	MemoryDigest    string    `json:"memory_digest"`
	AllowModelSend  bool      `json:"allow_model_send"`
	AllowMemorySend bool      `json:"allow_memory_send"`
}

type nativePersonalChatWithMemoryPlan struct {
	view NativePersonalChatWithMemoryPreview
	chat nativePersonalChatPlan
	raw  string
}

func validNativePersonalChatWithMemoryRequest(q NativePersonalChatWithMemoryRequest) bool {
	return validNativePersonalChatRequest(q.NativePersonalChatRequest) &&
		decisionRecordID.MatchString(q.MemoryID) && contract.ValidEvidenceDigest(q.BaseDigest)
}

// PreviewNativePersonalChatWithMemory 只读显式选材，不检索其它资料，不发模型。
func (s Service) PreviewNativePersonalChatWithMemory(ctx context.Context, state string, q NativePersonalChatWithMemoryRequest) (NativePersonalChatWithMemoryPreview, error) {
	return s.previewNativePersonalChatWithMemory(ctx, state, q, loadNativeDiscoveryConfig)
}

func (s Service) previewNativePersonalChatWithMemory(ctx context.Context, state string, q NativePersonalChatWithMemoryRequest, loader nativeDiscoveryConfigLoader) (NativePersonalChatWithMemoryPreview, error) {
	if !validNativePersonalChatWithMemoryRequest(q) || loader == nil {
		return NativePersonalChatWithMemoryPreview{}, errNativePersonalChat
	}
	now := time.Now().UTC()
	p, err := s.prepareNativePersonalChatWithMemory(ctx, state, q, domain.NewID("chat"), string(domain.NewRunID()), now, now, loader)
	return p.view, err
}

func (s Service) prepareNativePersonalChatWithMemory(ctx context.Context, state string, q NativePersonalChatWithMemoryRequest, chatID, runID string, created, now time.Time, loader nativeDiscoveryConfigLoader) (nativePersonalChatWithMemoryPlan, error) {
	var none nativePersonalChatWithMemoryPlan
	if !validNativePersonalChatWithMemoryRequest(q) || loader == nil {
		return none, errNativePersonalChat
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	base, connector := loader()
	chat, err := prepareNativePersonalChat(ctx, state, q.NativePersonalChatRequest, chatID, runID, created, now, base, connector, s.NewProvider != nil)
	if err != nil {
		return none, err
	}
	p := NativePersonalChatWithMemoryPreview{NativePersonalChatPreview: chat.view, MemoryID: q.MemoryID, BaseDigest: q.BaseDigest}
	if chat.view.Status != "reviewable" {
		return nativePersonalChatWithMemoryPlan{view: p}, ctx.Err()
	}
	blocked := func(reason string) (nativePersonalChatWithMemoryPlan, error) {
		p.Status, p.Reason = "blocked", reason
		p.ChatID, p.RunID, p.ReviewDigest = "", "", ""
		p.CreatedAt, p.ValidUntil = nil, nil
		return nativePersonalChatWithMemoryPlan{view: p}, ctx.Err()
	}
	record, binding, raw, err := readNativePersonalChatMemorySelection(ctx, state, q.Role, q.BaseDigest, q.MemoryID)
	if err != nil || record.ID != q.MemoryID || record.Expires == nil || !record.Expires.Equal(binding.ExpiresAt) ||
		!time.Now().UTC().Before(binding.ExpiresAt) || binding.RecordID != q.MemoryID || binding.BaseDigest != q.BaseDigest ||
		!contract.ValidEvidenceDigest(binding.RecordDigest) || !contract.ValidEvidenceDigest(binding.ContextDigest) || binding.ContextDigest == q.BaseDigest {
		return blocked("memory_unavailable")
	}
	digest, err := nativePersonalChatMemoryContextDigest(raw)
	if err != nil || digest != binding.ContextDigest {
		return blocked("memory_unavailable")
	}
	block := agent.PersonalMemoryContextBlock(raw)
	if !nativePersonalChatHistoryBudget(chat.cfg.Agent.Instructions, block, q.Question, chat.view) {
		return blocked("invalid_budget")
	}
	// 原首轮摘要已固定用户问题、模型/准入、全部预算与时间；此处再固定
	// 所选资料版本及完整实际发送文本，不能把旧首轮同意替换为选材同意。
	proof, err := nativePersonalChatWithMemoryReviewDigest(chat.view.ReviewDigest, binding)
	if err != nil || proof == q.BaseDigest || proof == binding.ContextDigest {
		return blocked("memory_unavailable")
	}
	chat.claim.Memory = &binding
	chat.claim.ReviewDigest, chat.view.ReviewDigest = proof, proof
	p.NativePersonalChatPreview = chat.view
	p.MemoryDigest = binding.ContextDigest
	p.MemoryText = block
	p.Memory = &NativePersonalChatSelectedMemory{
		ID: record.ID, Kind: record.Kind, Text: record.Text, Source: record.Source,
		CreatedAt: record.Created.UTC(), ExpiresAt: record.Expires.UTC(),
	}
	return nativePersonalChatWithMemoryPlan{view: p, chat: chat, raw: raw}, ctx.Err()
}

// 原记忆的上下文摘要绑定完整原始字节，固定前缀绑定实际用户消息语义。
// 旧对话继续时可仅从冻结 claim 与当前配置重算，绝不重读或重新发送原记忆。
func nativePersonalChatWithMemoryReviewDigest(baseReview string, binding nativePersonalChatMemoryBinding) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-personal-chat-with-memory-review-v1", struct {
		BaseReview, ContextPrefix string
		Binding                   nativePersonalChatMemoryBinding
	}{baseReview, agent.PersonalMemoryContextBlock(""), binding})
}

// ConfirmNativePersonalChatWithMemory 领取与旧首轮共用的不可重放会话编号。
// 只有用户同时同意模型发送和这一条资料的发送才能执行。
func (s Service) ConfirmNativePersonalChatWithMemory(ctx context.Context, state string, q NativePersonalChatWithMemoryConfirmRequest) (NativePersonalChatView, error) {
	return s.confirmNativePersonalChatWithMemory(ctx, state, q, loadNativeDiscoveryConfig)
}

func (s Service) confirmNativePersonalChatWithMemory(ctx context.Context, state string, q NativePersonalChatWithMemoryConfirmRequest, loader nativeDiscoveryConfigLoader) (out NativePersonalChatView, err error) {
	if !q.AllowModelSend || !q.AllowMemorySend || !validNativePersonalChatWithMemoryRequest(q.NativePersonalChatWithMemoryRequest) ||
		!assistantSessionID.MatchString(q.ChatID) || !nativePersonalChatRunID.MatchString(q.RunID) ||
		!contract.ValidEvidenceDigest(q.ReviewDigest) || !contract.ValidEvidenceDigest(q.MemoryDigest) ||
		q.ReviewDigest == q.BaseDigest || q.ReviewDigest == q.MemoryDigest || q.MemoryDigest == q.BaseDigest || q.ValidUntil.IsZero() || loader == nil {
		return out, errNativePersonalChat
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	reconstruct := func(call context.Context) (nativePersonalChatWithMemoryPlan, error) {
		p, err := s.prepareNativePersonalChatWithMemory(call, state, q.NativePersonalChatWithMemoryRequest, q.ChatID, q.RunID, q.CreatedAt.UTC(), time.Now().UTC(), loader)
		if err != nil || p.view.Status != "reviewable" || p.view.ValidUntil == nil || !q.ValidUntil.Equal(*p.view.ValidUntil) ||
			q.ReviewDigest != p.view.ReviewDigest || q.MemoryDigest != p.view.MemoryDigest || p.chat.claim.Memory == nil {
			return nativePersonalChatWithMemoryPlan{}, errNativePersonalChat
		}
		return p, nil
	}
	p, err := reconstruct(ctx)
	if err != nil {
		return out, err
	}
	b := *p.chat.claim.Memory
	h, err := claimNativePersonalChat(ctx, state, p.chat.claim)
	if err != nil {
		return out, err
	}
	unknown := nativePersonalChatUnknown(p.chat.claim)
	defer func() {
		if e := h.Close(); e != nil {
			out, err = unknown, nil
		}
	}()
	guard := func(call context.Context) error {
		if e := call.Err(); e != nil {
			return e
		}
		if e := h.Verify(); e != nil {
			return e
		}
		current, e := reconstruct(call)
		if e != nil || !reflect.DeepEqual(current.view, p.view) || !reflect.DeepEqual(current.chat.claim, p.chat.claim) || current.raw != p.raw {
			return errNativePersonalChat
		}
		return h.Verify()
	}
	if err = guard(ctx); err != nil {
		return unknown, nil
	}
	runner := s
	runner.nativePersonalChatWire = newNativePersonalChatWire(p.chat.claim, p.chat.cfg.Provider.BaseURL, p.chat.cfg.Agent.Instructions, q.Question)
	runner.nativePersonalChatWire.priorBlock = p.view.MemoryText
	runner.nativePersonalChatWire.priorDigest = b.ContextDigest
	runner.nativePersonalChatWire.dispatchGuard = func(call context.Context) error {
		if err := guard(call); err != nil {
			return err
		}
		// 本次资料授权在实际提交请求之前、同原资料锁内线性化；
		// 不持资料锁等待网络，之后的撤回不能回收已提交的信息。
		return verifyNativePersonalChatMemorySelection(call, state, q.Role, b)
	}
	runner.nativePersonalChatGuard = guard
	run, cancel := context.WithTimeout(ctx, time.Duration(p.view.MaxWallSeconds)*time.Second)
	defer cancel()
	_, err = runner.askNativePersonalChatWithMemory(run, AssistantScope{StateDir: state, Config: p.chat.cfg}, q.Question, p.raw, q.ChatID, domain.RunID(q.RunID))
	if err != nil || h.Verify() != nil {
		return unknown, nil
	}
	result, err := s.ReadNativePersonalChatStatus(ctx, state, q.ChatID)
	if err != nil || result.Status != "completed" || result.RunID != q.RunID || result.MemoryID != q.MemoryID || result.MemoryDigest != q.MemoryDigest || h.Verify() != nil {
		return unknown, nil
	}
	return result, nil
}

func (s Service) askNativePersonalChatWithMemory(ctx context.Context, scope AssistantScope, question, raw, id string, run domain.RunID) (RunResult, error) {
	if s.nativePersonalChatWire == nil || s.nativePersonalChatWire.claim.Memory == nil ||
		s.nativePersonalChatGuard == nil || raw == "" || len(scope.Config.AssistantAccess) != 0 ||
		!assistantSessionID.MatchString(id) || !nativePersonalChatRunID.MatchString(string(run)) ||
		s.nativePersonalChatWire.claim.ChatID != id || s.nativePersonalChatWire.claim.RunID != run {
		return RunResult{}, errNativePersonalChat
	}
	root, err := scope.prepare()
	if err != nil {
		return RunResult{}, err
	}
	dir, hash, err := assistantStorage(root, id)
	if err != nil {
		return RunResult{}, err
	}
	if _, err = os.Lstat(filepath.Join(dir, "workspaces")); !errors.Is(err, os.ErrNotExist) {
		return RunResult{}, ErrSessionContinuation
	}
	if err = enforceAdmissionGate(root, hash, scope.Config); err != nil {
		return RunResult{}, err
	}
	if err = s.nativePersonalChatGuard(ctx); err != nil {
		return RunResult{}, err
	}
	options := RunOptions{Task: question, Config: scope.Config, Workspace: root, StateDir: dir, SessionID: id,
		PreassignedRunID: run, PriorContext: raw, sideAdmissionStateDir: &root, DisableUserInstructions: true, personalMemoryContext: true}
	return s.run(ctx, options, func(*Boot, *domain.EventDraft) error { return s.nativePersonalChatGuard(ctx) })
}
