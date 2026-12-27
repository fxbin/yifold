package app

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
)

type NativePersonalChatContinuationRequest struct {
	ChatID    string `json:"chat_id"`
	TailRunID string `json:"tail_run_id"`
	Question  string `json:"question"`
}
type NativePersonalChatContinuationPreview struct {
	NativePersonalChatPreview
	TailRunID     string `json:"tail_run_id"`
	HistoryDigest string `json:"history_digest,omitempty"`
	HistoryText   string `json:"history_text,omitempty"`
	HistoryTurns  int    `json:"history_turns,omitempty"`
}
type NativePersonalChatContinuationConfirmRequest struct {
	NativePersonalChatContinuationRequest
	RunID            string    `json:"run_id"`
	HistoryDigest    string    `json:"history_digest"`
	ReviewDigest     string    `json:"review_digest"`
	CreatedAt        time.Time `json:"created_at"`
	ValidUntil       time.Time `json:"valid_until"`
	AllowModelSend   bool      `json:"allow_model_send"`
	AllowHistorySend bool      `json:"allow_history_send"`
}
type NativePersonalChatTurnView struct {
	NativePersonalChatView
	PreviousRunID string `json:"previous_run_id,omitempty"`
	HistoryDigest string `json:"history_digest,omitempty"`
}
type NativePersonalChatConversationView struct {
	ChatID        string                       `json:"chat_id"`
	Status        string                       `json:"status"`
	Role          string                       `json:"role,omitempty"`
	TailRunID     string                       `json:"tail_run_id,omitempty"`
	HistoryDigest string                       `json:"history_digest,omitempty"`
	Reason        string                       `json:"reason,omitempty"`
	Turns         []NativePersonalChatTurnView `json:"turns"`
}

const nativePersonalChatHistoryLimit = 24 << 10
const nativePersonalChatMaxPriorTurns = 4

func nativePersonalChatPriorDigest(prior string) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-personal-chat-prior-v1", prior)
}
func nativePersonalChatHistory(views []NativePersonalChatTurnView) (prior, text, digest string, err error) {
	if len(views) == 0 || len(views) > nativePersonalChatMaxPriorTurns {
		return "", "", "", ErrTaskConflict
	}
	type pair struct {
		Question string `json:"question"`
		Answer   string `json:"answer"`
	}
	pairs := []pair{}
	runs := []string{}
	for _, v := range views {
		if v.Status != "completed" || !nativePersonalChatText(v.Question, AssistantQuestionLimit) || !nativePersonalChatText(v.Answer, nativePersonalChatAnswerLimit) {
			return "", "", "", ErrStateCorrupt
		}
		pairs = append(pairs, pair{v.Question, v.Answer})
		runs = append(runs, v.RunID)
	}
	raw, e := json.Marshal(struct {
		History []pair `json:"history"`
	}{pairs})
	if e != nil {
		return "", "", "", e
	}
	prior = string(raw)
	text = agent.SessionContextBlock(prior)
	if len(text) > nativePersonalChatHistoryLimit {
		return "", "", "", ErrTaskConflict
	}
	digest, e = canonicaljson.Fingerprint("yifold-native-personal-chat-history-v1", struct {
		ChatID, Text string
		Runs         []string
	}{views[0].ChatID, text, runs})
	return prior, text, digest, e
}
func nativePersonalChatSameSetup(a, b nativePersonalChatClaim) bool {
	return a.ChatID == b.ChatID && a.Role == b.Role && a.ConfigFingerprint == b.ConfigFingerprint && a.AgentDigest == b.AgentDigest && a.ProfileFingerprint == b.ProfileFingerprint && a.EndpointDigest == b.EndpointDigest && a.AdmissionMode == b.AdmissionMode && a.AdmissionState == b.AdmissionState && a.AdmissionDecisionDigest == b.AdmissionDecisionDigest && a.ProviderID == b.ProviderID && a.Model == b.Model && a.Protocol == b.Protocol && a.RootDigest == b.RootDigest && a.Synthetic == b.Synthetic && a.MaxRequests == b.MaxRequests && a.MaxInputTokens == b.MaxInputTokens && a.MaxPromptTokens == b.MaxPromptTokens && a.MaxOutputTokens == b.MaxOutputTokens && a.MaxWallSeconds == b.MaxWallSeconds && a.MaxCostUSD == b.MaxCostUSD
}

func validNativePersonalChatContinuationRequest(q NativePersonalChatContinuationRequest) bool {
	return assistantSessionID.MatchString(q.ChatID) && nativePersonalChatRunID.MatchString(q.TailRunID) && nativePersonalChatText(q.Question, AssistantQuestionLimit)
}

type nativePersonalChatContinuationPlan struct {
	view  NativePersonalChatContinuationPreview
	cfg   config.Config
	claim nativePersonalChatContinuationClaim
	prior string
}

func nativePersonalChatHistoryBudget(system, history, question string, p NativePersonalChatPreview) bool {
	// Same pessimistic estimate used by Core for the three fixed messages.
	n := (len("system") + len(system) + 2*len("user") + len(history) + len(question) + 1) / 2
	if n > min(p.MaxInputTokens, p.MaxPromptTokens) {
		return false
	}
	// Bound actual serialized payload even after JSON escapes. Protocol envelopes are small.
	a, _ := json.Marshal(system)
	b, _ := json.Marshal(history)
	c, _ := json.Marshal(question)
	return len(a)+len(b)+len(c)+4096 <= 65536
}

// PreviewNativePersonalChatContinuation freezes all of the explicitly selected chat history and current tail.
func (s Service) PreviewNativePersonalChatContinuation(ctx context.Context, state string, q NativePersonalChatContinuationRequest) (NativePersonalChatContinuationPreview, error) {
	return s.previewNativePersonalChatContinuation(ctx, state, q, loadNativeDiscoveryConfig)
}
func (s Service) previewNativePersonalChatContinuation(ctx context.Context, state string, q NativePersonalChatContinuationRequest, loader nativeDiscoveryConfigLoader) (NativePersonalChatContinuationPreview, error) {
	if !validNativePersonalChatContinuationRequest(q) || loader == nil {
		return NativePersonalChatContinuationPreview{}, errNativePersonalChat
	}
	now := time.Now().UTC()
	p, e := s.prepareNativePersonalChatContinuation(ctx, state, q, string(domain.NewRunID()), now, now, loader, nil)
	return p.view, e
}
func (s Service) prepareNativePersonalChatContinuation(ctx context.Context, state string, q NativePersonalChatContinuationRequest, runID string, created, now time.Time, loader nativeDiscoveryConfigLoader, own *nativePersonalChatContinuationClaim) (nativePersonalChatContinuationPlan, error) {
	var none nativePersonalChatContinuationPlan
	if !validNativePersonalChatContinuationRequest(q) || !nativePersonalChatRunID.MatchString(runID) || runID == q.TailRunID || loader == nil {
		return none, errNativePersonalChat
	}
	if e := ctx.Err(); e != nil {
		return none, e
	}
	p := NativePersonalChatContinuationPreview{NativePersonalChatPreview: NativePersonalChatPreview{ChatID: q.ChatID, Question: q.Question, Status: "blocked", CredentialStatus: "not_checked"}, TailRunID: q.TailRunID}
	block := func(reason string) (nativePersonalChatContinuationPlan, error) {
		p.Reason = reason
		return nativePersonalChatContinuationPlan{view: p}, ctx.Err()
	}
	snap, e := s.readNativePersonalChatConversation(ctx, state, q.ChatID)
	if e != nil {
		return none, e
	}
	p.Role = snap.view.Role
	views := snap.view.Turns
	if len(views) == 0 {
		return block("history_invalid")
	}
	tail := views[len(views)-1].RunID
	if tail != q.TailRunID {
		return block("history_invalid")
	}
	if snap.view.Status != "verified" {
		if own == nil || snap.pending == nil || snap.view.Reason != "continuation_claimed" || !reflect.DeepEqual(*snap.pending, *own) || !nativePersonalChatRunSetMatches(snap.runIDs, views, own.RunID) {
			reason := snap.view.Reason
			if reason != "history_limit" && reason != "continuation_claimed" {
				reason = "history_invalid"
			}
			return block(reason)
		}
	}
	prior, history, digest, e := nativePersonalChatHistory(views)
	if e != nil {
		return block("history_limit")
	}
	if len(views) > nativePersonalChatMaxPriorTurns {
		return block("history_limit")
	}
	first := snap.first
	base, status := loader()
	// Reconstruct the old frozen preview at its original timestamp, solely
	// to compare current full configuration and admission with that exact proof.
	historical, e := prepareNativePersonalChat(ctx, state, NativePersonalChatRequest{Role: first.Role, Question: views[0].Question}, first.ChatID, string(first.RunID), first.CreatedAt, first.CreatedAt, base, status, first.Synthetic)
	if e != nil || historical.view.Status != "reviewable" || first.Synthetic != (s.NewProvider != nil) {
		return block("config_drift")
	}
	historicalProof := historical.view.ReviewDigest
	if first.Memory != nil {
		// 验证旧首轮的冻结选材摘要，不重新读取当前资料，也不附加原记忆。
		historicalProof, e = nativePersonalChatWithMemoryReviewDigest(historicalProof, *first.Memory)
		if e != nil {
			return block("config_drift")
		}
	}
	if historicalProof != first.ReviewDigest {
		return block("config_drift")
	}
	proposed, e := prepareNativePersonalChat(ctx, state, NativePersonalChatRequest{Role: first.Role, Question: q.Question}, q.ChatID, runID, created, now, base, status, first.Synthetic)
	if e != nil {
		return none, e
	}
	if proposed.view.Status != "reviewable" {
		return block(proposed.view.Reason)
	}
	proposed.claim.RootDigest = first.RootDigest
	if !nativePersonalChatSameSetup(proposed.claim, first) {
		return block("config_drift")
	}
	if !nativePersonalChatHistoryBudget(proposed.cfg.Agent.Instructions, history, q.Question, proposed.view) {
		return block("history_limit")
	}
	pd, e := nativePersonalChatPriorDigest(prior)
	if e != nil {
		return none, e
	}
	proof, e := canonicaljson.Fingerprint("yifold-native-personal-chat-continuation-review-v1", struct{ First, Current, History, Prior, Tail string }{first.ReviewDigest, proposed.view.ReviewDigest, digest, pd, q.TailRunID})
	if e != nil {
		return none, e
	}
	proposed.view.ReviewDigest = proof
	proposed.claim.ReviewDigest = proof
	p = NativePersonalChatContinuationPreview{NativePersonalChatPreview: proposed.view, TailRunID: q.TailRunID, HistoryDigest: digest, HistoryText: history, HistoryTurns: len(views)}
	claim := nativePersonalChatContinuationClaim{nativePersonalChatClaim: proposed.claim, PreviousRunID: domain.RunID(q.TailRunID), HistoryDigest: digest, PriorContextDigest: pd, FirstReviewDigest: first.ReviewDigest}
	return nativePersonalChatContinuationPlan{view: p, cfg: proposed.cfg, claim: claim, prior: prior}, ctx.Err()
}

// ConfirmNativePersonalChatContinuation consumes exactly the original tail's
// slot. The two affirmative flags consent to the question and the complete same-chat history.
func (s Service) ConfirmNativePersonalChatContinuation(ctx context.Context, state string, q NativePersonalChatContinuationConfirmRequest) (NativePersonalChatTurnView, error) {
	return s.confirmNativePersonalChatContinuation(ctx, state, q, loadNativeDiscoveryConfig)
}
func (s Service) confirmNativePersonalChatContinuation(ctx context.Context, state string, q NativePersonalChatContinuationConfirmRequest, loader nativeDiscoveryConfigLoader) (out NativePersonalChatTurnView, err error) {
	if !q.AllowHistorySend || !q.AllowModelSend || !validNativePersonalChatContinuationRequest(q.NativePersonalChatContinuationRequest) || !nativePersonalChatRunID.MatchString(q.RunID) || !contract.ValidEvidenceDigest(q.HistoryDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.HistoryDigest == q.ReviewDigest || q.ValidUntil.IsZero() || loader == nil {
		return out, errNativePersonalChat
	}
	reconstruct := func(call context.Context, own *nativePersonalChatContinuationClaim) (nativePersonalChatContinuationPlan, error) {
		p, e := s.prepareNativePersonalChatContinuation(call, state, q.NativePersonalChatContinuationRequest, q.RunID, q.CreatedAt.UTC(), time.Now().UTC(), loader, own)
		if e != nil || p.view.Status != "reviewable" || p.view.ReviewDigest != q.ReviewDigest || p.view.HistoryDigest != q.HistoryDigest || p.view.ValidUntil == nil || !p.view.ValidUntil.Equal(q.ValidUntil) {
			return nativePersonalChatContinuationPlan{}, errNativePersonalChat
		}
		return p, nil
	}
	p, e := reconstruct(ctx, nil)
	if e != nil {
		return out, e
	}
	h, e := claimNativePersonalChatContinuation(ctx, state, p.claim, func() error {
		current, e := reconstruct(ctx, nil)
		if e != nil || !reflect.DeepEqual(current.view, p.view) || !reflect.DeepEqual(current.claim, p.claim) {
			return errNativePersonalChat
		}
		return nil
	})
	if e != nil {
		return out, e
	}
	unknown := nativePersonalChatTurnUnknown(p.claim)
	defer func() {
		if h.Close() != nil {
			out, err = unknown, nil
		}
	}()
	guard := func(call context.Context) error {
		if e := h.Verify(); e != nil {
			return e
		}
		current, e := reconstruct(call, &p.claim)
		if e != nil || !reflect.DeepEqual(current.view, p.view) || !reflect.DeepEqual(current.claim, p.claim) {
			return errNativePersonalChat
		}
		return h.Verify()
	}
	if e = guard(ctx); e != nil {
		return unknown, nil
	}
	runner := s
	runner.nativePersonalChatWire = newNativePersonalChatWire(p.claim.nativePersonalChatClaim, p.cfg.Provider.BaseURL, p.cfg.Agent.Instructions, q.Question)
	runner.nativePersonalChatWire.priorBlock = p.view.HistoryText
	runner.nativePersonalChatWire.priorDigest = p.claim.PriorContextDigest
	runner.nativePersonalChatGuard = guard
	run, cancel := context.WithTimeout(ctx, time.Duration(p.view.MaxWallSeconds)*time.Second)
	defer cancel()
	_, e = runner.askNativePersonalChatContinuation(run, AssistantScope{StateDir: state, Config: p.cfg}, q.Question, p.prior, q.ChatID, domain.RunID(q.TailRunID), domain.RunID(q.RunID))
	if e != nil || h.Verify() != nil {
		return unknown, nil
	}
	result, e := s.ReadNativePersonalChatTurnStatus(ctx, state, q.ChatID, q.RunID)
	if e != nil || result.Status != "completed" || h.Verify() != nil {
		return unknown, nil
	}
	return result, nil
}

func (s Service) askNativePersonalChatContinuation(ctx context.Context, scope AssistantScope, question, prior, id string, previous, run domain.RunID) (RunResult, error) {
	if s.nativePersonalChatWire == nil || s.nativePersonalChatGuard == nil || prior == "" || len(scope.Config.AssistantAccess) != 0 || previous == "" || run == "" || previous == run {
		return RunResult{}, errNativePersonalChat
	}
	root, e := scope.prepare()
	if e != nil {
		return RunResult{}, e
	}
	dir, hash, e := assistantStorage(root, id)
	if e != nil {
		return RunResult{}, e
	}
	if e = enforceAdmissionGate(root, hash, scope.Config); e != nil {
		return RunResult{}, e
	}
	if e = s.nativePersonalChatGuard(ctx); e != nil {
		return RunResult{}, e
	}
	options := RunOptions{Task: question, Config: scope.Config, Workspace: root, StateDir: dir, SessionID: id, PrevRunID: previous, RequireSessionTail: true, PreassignedRunID: run, PriorContext: prior, sideAdmissionStateDir: &root, DisableUserInstructions: true}
	return s.run(ctx, options, func(*Boot, *domain.EventDraft) error { return s.nativePersonalChatGuard(ctx) })
}

func nativePersonalChatTurnUnknown(c nativePersonalChatContinuationClaim) NativePersonalChatTurnView {
	return NativePersonalChatTurnView{NativePersonalChatView: nativePersonalChatUnknown(c.nativePersonalChatClaim), PreviousRunID: string(c.PreviousRunID), HistoryDigest: c.HistoryDigest}
}
