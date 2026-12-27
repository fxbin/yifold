package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/contract"
	"os"
	"path/filepath"
	"slices"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

// ReadNativePersonalChatStatus 冷读原生领取后的精确首轮实际Journal；一般CLI会话、缺用量和未知发送均不能当成回答。
func (s Service) ReadNativePersonalChatStatus(ctx context.Context, state, id string) (NativePersonalChatView, error) {
	if !assistantSessionID.MatchString(id) {
		return NativePersonalChatView{}, errNativePersonalChat
	}
	unknown := NativePersonalChatView{ChatID: id, Status: "unconfirmed"}
	var completed NativePersonalChatView
	found, e := withNativePersonalChatClaimRead(ctx, state, id, func(c nativePersonalChatClaim, verify func() error) error {
		if e := verify(); e != nil {
			return e
		}
		unknown = nativePersonalChatUnknown(c)
		if c.Synthetic && s.NewProvider == nil {
			return ErrStateCorrupt
		}
		v, e := s.verifyNativePersonalChatJournal(ctx, state, c)
		if e != nil {
			return e
		}
		if e = verify(); e != nil {
			return e
		}
		completed = v
		return nil
	})
	if ce := ctx.Err(); ce != nil {
		return NativePersonalChatView{}, ce
	}
	if e != nil {
		return unknown, nil
	}
	if !found {
		return NativePersonalChatView{ChatID: id, Status: "not_found"}, nil
	}
	if completed.Status != "completed" {
		return unknown, nil
	}
	return completed, nil
}

func (s Service) verifyNativePersonalChatJournal(ctx context.Context, state string, c nativePersonalChatClaim) (NativePersonalChatView, error) {
	return s.verifyNativePersonalChatRun(ctx, state, c, "", "")
}

func (s Service) verifyNativePersonalChatRun(ctx context.Context, state string, c nativePersonalChatClaim, previous domain.RunID, priorDigest string) (out NativePersonalChatView, err error) {
	// Claim-time checks froze the then-current built-in definition. A later
	// role-text update cannot reinterpret the exact historical Journal.
	root, e := assistantRoot(state)
	if e != nil {
		return out, e
	}
	dir, hash, e := assistantStorage(root, c.ChatID)
	if e != nil {
		return out, e
	}
	journal, e := openReadOnlyJournalContext(ctx, dir, hash)
	if e != nil {
		return out, e
	}
	defer func() { err = errors.Join(err, journal.Close()) }()
	single := false
	err = journal.WithRunReadSnapshot(ctx, func(snapshot *sqlite.RunReadSnapshot) error {
		ids, e := snapshot.RunIDs(ctx)
		if e != nil || !slices.Contains(ids, c.RunID) {
			return ErrStateCorrupt
		}
		single = len(ids) == 1
		events, e := snapshot.Load(ctx, c.RunID)
		if e != nil {
			return e
		}
		p, e := domain.Replay(events)
		if e != nil || p.ID != c.RunID || p.SessionID != c.ChatID || p.WorkspaceHash != hash || p.PrevRunID != previous || p.ParentRunID != "" || p.ForkSource != nil || p.State != domain.RunCompleted || p.ConfigFingerprint != c.ConfigFingerprint || p.LastMutationSeq != 0 || p.CreatedAt.Before(c.CreatedAt) || !p.CreatedAt.Before(c.ValidUntil) {
			return ErrStateCorrupt
		}
		digest, e := nativePersonalChatQuestionDigest(p.Task)
		if e != nil || digest != c.QuestionDigest || !nativePersonalChatText(p.Task, AssistantQuestionLimit) {
			return ErrStateCorrupt
		}
		if e = checkRunArtifactReferences(events, dir, hash); e != nil {
			return e
		}
		var contextRef struct {
			PriorContextRef *contract.Ref `json:"prior_context_ref"`
		}
		if json.Unmarshal(events[0].Payload, &contextRef) != nil {
			return ErrStateCorrupt
		}
		if previous == "" && c.Memory != nil {
			if priorDigest != "" || contextRef.PriorContextRef == nil || contextRef.PriorContextRef.MediaType != contract.PersonalMemoryContextMediaType || !p.CreatedAt.Before(c.Memory.ExpiresAt) {
				return ErrStateCorrupt
			}
			raw, e := readArtifactContent(manifestArtifactRoot(dir, hash), *contextRef.PriorContextRef)
			if e != nil || len(raw) > 8192 {
				return ErrStateCorrupt
			}
			digest, e := nativePersonalChatMemoryContextDigest(string(raw))
			if e != nil || digest != c.Memory.ContextDigest {
				return ErrStateCorrupt
			}
		} else if previous == "" {
			if contextRef.PriorContextRef != nil || priorDigest != "" {
				return ErrStateCorrupt
			}
		} else {
			if c.Memory != nil || contextRef.PriorContextRef == nil || contextRef.PriorContextRef.MediaType != "text/plain" || !contract.ValidEvidenceDigest(priorDigest) {
				return ErrStateCorrupt
			}
			raw, e := readArtifactContent(manifestArtifactRoot(dir, hash), *contextRef.PriorContextRef)
			if e != nil || len(raw) > nativePersonalChatHistoryLimit {
				return ErrStateCorrupt
			}
			digest, e := nativePersonalChatPriorDigest(string(raw))
			if e != nil || digest != priorDigest {
				return ErrStateCorrupt
			}
		}

		manifest, e := runManifest(events, p, dir, hash)
		if e != nil || manifest.Preset != config.PresetAssistant || manifest.AgentDigest != c.AgentDigest || manifest.ConfigFingerprint != c.ConfigFingerprint || manifest.Provider.Model != c.Model || manifest.Provider.Kind != providerKindForProtocol(c.Protocol) || manifest.Provider.Selection == nil || manifest.Provider.Selection.ProviderID != c.ProviderID || manifest.Provider.Selection.ProtocolID != c.Protocol || manifest.Provider.Selection.EndpointDigest != c.EndpointDigest || manifest.Policy.Write != "deny" || manifest.Policy.Exec != "deny" || manifest.Verification.Commands != 0 {
			return ErrStateCorrupt
		}
		proof := discoveryNativeStageProof{ConfigFingerprint: c.ConfigFingerprint, RoleID: c.Role, Protocol: c.Protocol, Model: c.Model, InputCap: c.MaxPromptTokens, OutputCap: c.MaxOutputTokens, Synthetic: c.Synthetic}
		usage, e := nativeDiscoveryJournalEvidence(events, proof)
		if e != nil || !validNativePersonalChatUsage(c, usage.usage) || !nativePersonalChatText(p.LastAssistantMessage, nativePersonalChatAnswerLimit) {
			return ErrStateCorrupt
		}
		verification := "physical"
		if c.Synthetic {
			verification = "synthetic"
			if _, e = os.Lstat(filepath.Join(dir, modelSendsDir)); !errors.Is(e, os.ErrNotExist) {
				return ErrStateCorrupt
			}
		} else if e = verifyNativePersonalChatWireForRun(dir, c, usage); e != nil {
			return e
		}
		result := nativePersonalChatUnknown(c)
		result.Status = "completed"
		result.Question = p.Task
		result.Answer = p.LastAssistantMessage
		result.Usage = &usage.usage
		result.Verification = verification
		out = result
		return ctx.Err()
	})
	if err != nil {
		return NativePersonalChatView{}, err
	}
	// Single-run history shares the original projection. With later native or
	// CLI runs, this exact-turn endpoint must not expose or require their text.
	if !single {
		return out, nil
	}
	history, e := s.AssistantHistory(ctx, state, c.ChatID)
	if e != nil || len(history) != 1 || history[0].RunID != c.RunID || history[0].SessionID != c.ChatID || history[0].State != domain.RunCompleted || history[0].ConfigFingerprint != c.ConfigFingerprint || history[0].AgentDigest != c.AgentDigest || history[0].Question != out.Question || history[0].Response != out.Answer {
		return NativePersonalChatView{}, ErrStateCorrupt
	}
	return out, nil
}
