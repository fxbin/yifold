package app

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const nativePersonalChatClaimName = "native-first-turn.json"

var nativePersonalChatClaimRunID = regexp.MustCompile("^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

// One-off native first-turn admission stores only the frozen identities,
// digests and caps, never the question, provider endpoint URL or credentials.
type nativePersonalChatClaim struct {
	ChatID, Role, QuestionDigest, ReviewDigest, ConfigFingerprint, AgentDigest, ProfileFingerprint, EndpointDigest, AdmissionMode, AdmissionState, AdmissionDecisionDigest, ProviderID, Model, Protocol, RootDigest string
	RunID                                                                                                                                                                                                           domain.RunID
	CreatedAt, ValidUntil                                                                                                                                                                                           time.Time
	MaxRequests, MaxInputTokens, MaxPromptTokens, MaxOutputTokens, MaxWallSeconds                                                                                                                                   int
	MaxCostUSD                                                                                                                                                                                                      float64
	Synthetic                                                                                                                                                                                                       bool
	Memory                                                                                                                                                                                                          *nativePersonalChatMemoryBinding `json:",omitempty"`
}

// The checkpoint's canonical JSON contract rejects Go floating-point kinds.
// Persist the reviewed finite decimal in its exact canonical string form.
type nativePersonalChatClaimRecord struct {
	ChatID, Role, QuestionDigest, ReviewDigest, ConfigFingerprint, AgentDigest, ProfileFingerprint, EndpointDigest, AdmissionMode, AdmissionState, AdmissionDecisionDigest, ProviderID, Model, Protocol, RootDigest string
	RunID                                                                                                                                                                                                           domain.RunID
	CreatedAt, ValidUntil                                                                                                                                                                                           time.Time
	MaxRequests, MaxInputTokens, MaxPromptTokens, MaxOutputTokens, MaxWallSeconds                                                                                                                                   int
	MaxCostUSD                                                                                                                                                                                                      string
	Synthetic                                                                                                                                                                                                       bool
	Memory                                                                                                                                                                                                          *nativePersonalChatMemoryBinding `json:",omitempty"`
}

func nativePersonalChatRecord(c nativePersonalChatClaim) nativePersonalChatClaimRecord {
	return nativePersonalChatClaimRecord{c.ChatID, c.Role, c.QuestionDigest, c.ReviewDigest, c.ConfigFingerprint, c.AgentDigest, c.ProfileFingerprint, c.EndpointDigest, c.AdmissionMode, c.AdmissionState, c.AdmissionDecisionDigest, c.ProviderID, c.Model, c.Protocol, c.RootDigest, c.RunID, c.CreatedAt, c.ValidUntil, c.MaxRequests, c.MaxInputTokens, c.MaxPromptTokens, c.MaxOutputTokens, c.MaxWallSeconds, strconv.FormatFloat(c.MaxCostUSD, 'g', -1, 64), c.Synthetic, cloneNativePersonalChatMemoryBinding(c.Memory)}
}
func (c nativePersonalChatClaimRecord) claim() (nativePersonalChatClaim, error) {
	cost, e := strconv.ParseFloat(c.MaxCostUSD, 64)
	if e != nil || math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 || strconv.FormatFloat(cost, 'g', -1, 64) != c.MaxCostUSD {
		return nativePersonalChatClaim{}, ErrStateCorrupt
	}
	return nativePersonalChatClaim{c.ChatID, c.Role, c.QuestionDigest, c.ReviewDigest, c.ConfigFingerprint, c.AgentDigest, c.ProfileFingerprint, c.EndpointDigest, c.AdmissionMode, c.AdmissionState, c.AdmissionDecisionDigest, c.ProviderID, c.Model, c.Protocol, c.RootDigest, c.RunID, c.CreatedAt, c.ValidUntil, c.MaxRequests, c.MaxInputTokens, c.MaxPromptTokens, c.MaxOutputTokens, c.MaxWallSeconds, cost, c.Synthetic, cloneNativePersonalChatMemoryBinding(c.Memory)}, nil
}

type nativePersonalChatHandle struct {
	path, canonical                string
	root, child                    *os.Root
	rootInfo, childInfo, claimInfo os.FileInfo
	claim                          nativePersonalChatClaim
	raw                            []byte
	closed                         bool
}

func nativePersonalChatRootDigest(canonical string) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-chat-root-v1", canonical)
}

func nativePersonalChatClaimValid(c nativePersonalChatClaim, canonical string) bool {
	expected, e := nativePersonalChatRootDigest(canonical)
	if e != nil || c.RootDigest != expected || !assistantSessionID.MatchString(c.ChatID) || !nativePersonalChatClaimRunID.MatchString(string(c.RunID)) ||
		c.Role != "organizer" && c.Role != "explorer" || c.AdmissionMode != config.ProviderAdmissionOptional && c.AdmissionMode != config.ProviderAdmissionRequired || c.AdmissionState != "admitted" ||
		c.CreatedAt.IsZero() || !c.ValidUntil.Equal(c.CreatedAt.Add(5*time.Minute)) || c.MaxRequests != 1 || c.MaxInputTokens <= 0 || c.MaxInputTokens > 24000 ||
		c.MaxPromptTokens <= 0 || c.MaxPromptTokens > c.MaxInputTokens || c.MaxOutputTokens <= 0 || c.MaxOutputTokens > 4000 || c.MaxWallSeconds <= 0 || c.MaxWallSeconds > 180 ||
		math.IsNaN(c.MaxCostUSD) || math.IsInf(c.MaxCostUSD, 0) || c.MaxCostUSD < 0 || !nativeSourceText(c.ProviderID, 128) || !nativeSourceText(c.Model, 256) {
		return false
	}
	if c.Memory != nil && (!nativePersonalChatMemoryBindingValid(*c.Memory) || !c.CreatedAt.Before(c.Memory.ExpiresAt)) {
		return false
	}
	switch c.Protocol {
	case config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses, config.ProtocolGeminiGenerate:
	default:
		return false
	}
	for _, d := range []string{c.QuestionDigest, c.ReviewDigest, c.ConfigFingerprint, c.AgentDigest, c.ProfileFingerprint, c.EndpointDigest, c.AdmissionDecisionDigest, c.RootDigest} {
		if !contract.ValidEvidenceDigest(d) {
			return false
		}
	}
	return true
}
func (h *nativePersonalChatHandle) current() bool {
	return h != nil && !h.closed && nativePersonalRootCurrent(h.root, h.path, h.canonical, h.rootInfo) && probeChildCurrent(h.root, h.child, h.claim.ChatID, h.childInfo)
}
func (h *nativePersonalChatHandle) Verify() error {
	if !h.current() || !nativePersonalChatClaimValid(h.claim, h.canonical) {
		return ErrStateCorrupt
	}
	b, e := readAssistantProbeBytesPinned(h.child, nativePersonalChatClaimName, h.claimInfo)
	canonical, ce := checkpointBytes(nativePersonalChatClaimName, nativePersonalChatRecord(h.claim))
	if e != nil || ce != nil || !bytes.Equal(canonical, h.raw) || !bytes.Equal(b, h.raw) || !h.current() {
		return ErrStateCorrupt
	}
	return nil
}
func (h *nativePersonalChatHandle) Close() error {
	if h == nil || h.closed {
		return nil
	}
	h.closed = true
	var e error
	if h.child != nil {
		e = h.child.Close()
	}
	if h.root != nil {
		e = errors.Join(e, h.root.Close())
	}
	return e
}

// The native session directory is the permanent consumed slot. The ordinary
// assistant journal remains under this exact directory and is never removed or
// created by this reservation. Even a partially published claim cannot be retried.
func claimNativePersonalChat(ctx context.Context, state string, c nativePersonalChatClaim) (out *nativePersonalChatHandle, err error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return nil, e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return nil, e
	}
	digest, e := nativePersonalChatRootDigest(canonical)
	if e != nil {
		return nil, e
	}
	if c.RootDigest != "" && c.RootDigest != digest {
		return nil, ErrTaskConflict
	}
	c.RootDigest = digest
	c.Memory = cloneNativePersonalChatMemoryBinding(c.Memory)
	timely := func() bool {
		now := time.Now().UTC()
		return !now.Before(c.CreatedAt) && now.Before(c.ValidUntil) && (c.Memory == nil || now.Before(c.Memory.ExpiresAt))
	}
	if !nativePersonalChatClaimValid(c, canonical) || !timely() {
		return nil, ErrTaskConflict
	}
	// At claim time the selected role must be the current built-in definition.
	// Cold history retains its original frozen identity even after a future update.
	role, e := nativePersonalChatRole(c.Role)
	if e != nil || role.Fingerprint() != c.AgentDigest {
		return nil, ErrTaskConflict
	}
	pre, e := os.Lstat(path)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e = ensureAssistantProbeDirectory(path); e != nil {
		return nil, e
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return nil, e
	}
	h := &nativePersonalChatHandle{path: path, canonical: canonical, root: root, rootInfo: info, claim: c}
	defer func() {
		if err != nil {
			err = errors.Join(err, h.Close())
			out = nil
		}
	}()
	if pre != nil && !os.SameFile(pre, info) || !nativePersonalRootCurrent(root, path, canonical, info) || ctx.Err() != nil || !timely() {
		return nil, errors.Join(ErrStateCorrupt, errors.New("native chat root changed"))
	}
	if e = root.Mkdir(c.ChatID, 0700); e != nil {
		return nil, ErrTaskConflict
	}
	if e = syncAssistantProbeDir(root); e != nil {
		return nil, e
	}
	h.child, h.childInfo, e = openAssistantProbeChild(root, c.ChatID)
	if e != nil || !h.current() {
		return nil, errors.Join(ErrStateCorrupt, errors.New("native chat session directory changed"), e)
	}
	if ctx.Err() != nil || !timely() {
		return nil, ErrTaskConflict
	}
	h.raw, e = writeAssistantProbeRecord(h.child, nativePersonalChatClaimName, nativePersonalChatRecord(c))
	if e != nil {
		return nil, errors.Join(errors.New("native chat claim write uncertain"), e)
	}
	h.claimInfo, e = h.child.Lstat(nativePersonalChatClaimName)
	if e != nil {
		return nil, e
	}
	if e = h.Verify(); e != nil {
		return nil, errors.Join(errors.New("native chat claim readback uncertain"), e)
	}
	return h, nil
}

// The cold reader holds the same private root, session directory and precise
// claim inode during the caller's independently verified Journal projection.
// Only true absence produces found=false and no error.
func withNativePersonalChatClaimRead(ctx context.Context, state, id string, visit func(nativePersonalChatClaim, func() error) error) (found bool, err error) {
	if !assistantSessionID.MatchString(id) || visit == nil {
		return false, ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return false, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return false, e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return false, e
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) {
			cur, ce := canonicalNativePersonalRoot(path)
			if ce == nil && cur == canonical {
				return false, nil
			}
		}
		return false, ErrStateCorrupt
	}
	if e != nil {
		return false, e
	}
	h := &nativePersonalChatHandle{path: path, canonical: canonical, root: root, rootInfo: info}
	defer func() { err = errors.Join(err, h.Close()) }()
	if !nativePersonalRootCurrent(root, path, canonical, info) {
		return false, ErrStateCorrupt
	}
	h.child, h.childInfo, e = openAssistantProbeChild(root, id)
	if errors.Is(e, os.ErrNotExist) {
		if _, again := root.Lstat(id); errors.Is(again, os.ErrNotExist) && nativePersonalRootCurrent(root, path, canonical, info) {
			return false, nil
		}
		return true, ErrStateCorrupt
	}
	if e != nil {
		return true, ErrStateCorrupt
	}
	found = true
	h.claimInfo, e = h.child.Lstat(nativePersonalChatClaimName)
	if e != nil {
		return true, ErrStateCorrupt
	}
	record, b, e := readAssistantProbeRecord[nativePersonalChatClaimRecord](h.child, nativePersonalChatClaimName)
	c, ce := record.claim()
	if e != nil || ce != nil || c.ChatID != id || !nativePersonalChatClaimValid(c, canonical) {
		return true, ErrStateCorrupt
	}
	h.claim, h.raw = c, b
	if e = h.Verify(); e != nil {
		return true, e
	}
	verify := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		return h.Verify()
	}
	if e = visit(c, verify); e != nil {
		return true, e
	}
	return true, verify()
}

func readNativePersonalChatClaim(ctx context.Context, state, id string) (out nativePersonalChatClaim, found bool, err error) {
	found, err = withNativePersonalChatClaimRead(ctx, state, id, func(c nativePersonalChatClaim, _ func() error) error { out = c; return nil })
	if err != nil {
		out = nativePersonalChatClaim{}
	}
	return out, found, err
}
