package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// NativePersonalChatMemoryRequest 仅选择当前已核验原生会话的一条用户发言。
type NativePersonalChatMemoryRequest struct {
	ChatID        string `json:"chat_id"`
	RunID         string `json:"run_id"`
	Role          string `json:"role"`
	HistoryDigest string `json:"history_digest"`
}

type NativePersonalChatMemoryPreview struct {
	NativePersonalChatMemoryRequest
	Status       string                   `json:"status"`
	Reason       string                   `json:"reason,omitempty"`
	BaseDigest   string                   `json:"base_digest,omitempty"`
	RecordID     string                   `json:"record_id,omitempty"`
	ReviewDigest string                   `json:"review_digest,omitempty"`
	ReviewedAt   *time.Time               `json:"reviewed_at,omitempty"`
	ValidUntil   *time.Time               `json:"valid_until,omitempty"`
	Candidate    *PersonalMemoryCandidate `json:"candidate,omitempty"`
}

type NativePersonalChatMemoryConfirmRequest struct {
	NativePersonalChatMemoryRequest
	BaseDigest      string    `json:"base_digest"`
	RecordID        string    `json:"record_id"`
	ReviewDigest    string    `json:"review_digest"`
	ReviewedAt      time.Time `json:"reviewed_at"`
	ValidUntil      time.Time `json:"valid_until"`
	AllowMemorySave bool      `json:"allow_memory_save"`
}

type NativePersonalChatMemoryReceipt struct {
	NativePersonalChatMemoryRequest
	BaseDigest   string     `json:"base_digest"`
	RecordID     string     `json:"record_id"`
	ReviewDigest string     `json:"review_digest"`
	State        string     `json:"state"`
	NewDigest    string     `json:"new_digest,omitempty"`
	CreatedAt    *time.Time `json:"created_at,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

const nativeChatMemoryReviewTTL = 5 * time.Minute

var errNativePersonalChatMemory = errors.New("原生自述、资料版本或确认已变化，请重新核对")

func validNativePersonalChatMemoryRequest(q NativePersonalChatMemoryRequest) bool {
	return assistantSessionID.MatchString(q.ChatID) &&
		nativePersonalChatRunID.MatchString(q.RunID) &&
		(q.Role == "organizer" || q.Role == "explorer") &&
		contract.ValidEvidenceDigest(q.HistoryDigest)
}

func nativeChatMemoryTimely(reviewed, until, now time.Time) bool {
	return !reviewed.IsZero() && until.Equal(reviewed.Add(nativeChatMemoryReviewTTL)) &&
		!now.Before(reviewed) && now.Before(until)
}

// 不从多句原文截取孤立自述。复用原候选规则，同时保留整句话的限定语，
// 避免把问题、模型回答或局部引语自动变成用户资料。
func nativePersonalChatMemoryStatement(q NativePersonalChatMemoryRequest, question string) (PersonalEntry, bool) {
	entry, err := selfStatement(question)
	if err != nil {
		return PersonalEntry{}, false
	}
	whole := strings.TrimSpace(question)
	if whole == "" {
		return PersonalEntry{}, false
	}
	last, size := utf8.DecodeLastRuneInString(whole)
	if strings.ContainsRune("。！!；;", last) {
		whole = strings.TrimSpace(whole[:len(whole)-size])
	}
	if whole != entry.Text || strings.ContainsAny(whole, "。！？!?\n；;") {
		return PersonalEntry{}, false
	}
	entry.Source = "用户自述 " + q.ChatID + " / " + q.RunID
	if hasMemoryControl(entry) {
		return PersonalEntry{}, false
	}
	return entry, true
}

type nativeChatMemoryBound struct {
	first          nativePersonalChatClaim
	seed           personalFile
	canonical      string
	questionDigest string
	turnReview     string
	entry          PersonalEntry
}

type nativeChatMemoryPlan struct {
	preview NativePersonalChatMemoryPreview
	bound   nativeChatMemoryBound
}

// Recheck the complete native chain, not a verified prefix of a blocked/legacy
// conversation. Never grant authority based solely on the selected turn.
func (s Service) bindNativeChatMemory(ctx context.Context, state string, q NativePersonalChatMemoryRequest) (nativeChatMemoryBound, string, error) {
	var out nativeChatMemoryBound
	snap, err := s.readNativePersonalChatConversation(ctx, state, q.ChatID)
	if err != nil {
		return out, "", err
	}
	if snap.view.Status != "verified" || snap.view.ChatID != q.ChatID || snap.view.HistoryDigest != q.HistoryDigest || snap.pending != nil {
		return out, "history_invalid", nil
	}
	if snap.view.Role != q.Role || snap.first.Role != q.Role {
		return out, "role_drift", nil
	}
	scope, seed, err := nativePersonalMemoryScope(state, q.Role)
	if err != nil {
		return out, "state_unavailable", nil
	}
	if scope.Agent.Fingerprint() != snap.first.AgentDigest || seed.Agent != snap.first.AgentDigest {
		return out, "role_drift", nil
	}
	var selected *NativePersonalChatTurnView
	for i := range snap.view.Turns {
		turn := &snap.view.Turns[i]
		if turn.RunID == q.RunID {
			if selected != nil || turn.ChatID != q.ChatID || turn.Role != q.Role || turn.Status != "completed" {
				return out, "history_invalid", nil
			}
			selected = turn
		}
	}
	if selected == nil {
		return out, "history_invalid", nil
	}
	if !contract.ValidEvidenceDigest(selected.ReviewDigest) || !contract.ValidEvidenceDigest(snap.first.ReviewDigest) {
		return out, "history_invalid", nil
	}
	entry, ok := nativePersonalChatMemoryStatement(q, selected.Question)
	if !ok || !slices.Contains(nativePersonalMemoryKinds(scope), entry.Kind) {
		return out, "not_statement", nil
	}
	questionDigest, err := nativePersonalChatQuestionDigest(selected.Question)
	if err != nil {
		return out, "history_invalid", nil
	}
	path, err := assistantRoot(state)
	if err != nil {
		return out, "state_unavailable", nil
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return out, "state_unavailable", nil
	}
	digest, err := nativePersonalChatRootDigest(canonical)
	if err != nil || snap.first.RootDigest != digest {
		return out, "state_unavailable", nil
	}
	return nativeChatMemoryBound{first: snap.first, seed: seed, canonical: canonical, questionDigest: questionDigest, turnReview: selected.ReviewDigest, entry: entry}, "", ctx.Err()
}

func nativeChatMemoryBlocked(q NativePersonalChatMemoryRequest, reason string) nativeChatMemoryPlan {
	return nativeChatMemoryPlan{preview: NativePersonalChatMemoryPreview{NativePersonalChatMemoryRequest: q, Status: "blocked", Reason: reason}}
}

func nativeChatMemoryProof(q NativePersonalChatMemoryRequest, b nativeChatMemoryBound, base, recordID string, reviewed, until time.Time) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-personal-chat-memory-v1", struct {
		Request                                        NativePersonalChatMemoryRequest
		Root, Agent, FirstReview, TurnReview, Question string
		Base, RecordID                                 string
		ReviewedAt, ValidUntil                         time.Time
		Entry                                          PersonalEntry
		TTLHours                                       int
	}{q, b.canonical, b.seed.Agent, b.first.ReviewDigest, b.turnReview, b.questionDigest, base, recordID, reviewed, until, b.entry, int(personal.DefaultTTL / time.Hour)})
}

func (s Service) prepareNativeChatMemory(ctx context.Context, state string, q NativePersonalChatMemoryRequest, recordID string, reviewed, now time.Time) (nativeChatMemoryPlan, error) {
	if !validNativePersonalChatMemoryRequest(q) || !decisionRecordID.MatchString(recordID) || !nativeChatMemoryTimely(reviewed, reviewed.Add(nativeChatMemoryReviewTTL), now) {
		return nativeChatMemoryPlan{}, errNativePersonalChatMemory
	}
	if err := ctx.Err(); err != nil {
		return nativeChatMemoryPlan{}, err
	}
	b, reason, err := s.bindNativeChatMemory(ctx, state, q)
	if err != nil {
		return nativeChatMemoryPlan{}, err
	}
	if reason != "" {
		return nativeChatMemoryBlocked(q, reason), nil
	}
	expiry := reviewed.Add(personal.DefaultTTL)
	// Pure validation only, not a persisted candidate or replacement.
	candidate := PersonalRecord{ID: recordID, Category: contract.CapabilityMemory, Entry: b.entry, Created: reviewed, Expires: &expiry}
	if !nativeMemoryDisplayable(candidate) {
		return nativeChatMemoryBlocked(q, "not_statement"), nil
	}
	f, base, err := readNativePersonalFile(state, b.seed)
	if err != nil || !contract.ValidEvidenceDigest(base) {
		return nativeChatMemoryBlocked(q, "state_unavailable"), nil
	}
	for _, r := range f.Records {
		if r.Source == b.entry.Source {
			return nativeChatMemoryBlocked(q, "already_reviewed"), nil
		}
		if r.ID == recordID {
			return nativeChatMemoryBlocked(q, "state_unavailable"), nil
		}
	}
	if slices.Contains(f.Reviewed, turnKey(b.entry.Source)) {
		return nativeChatMemoryBlocked(q, "already_reviewed"), nil
	}
	// Do not prune unrelated expired rows or evict the old provenance ledger.
	if len(f.Records) >= personal.MaxRecords || len(f.Reviewed) >= maxReviewedTurns {
		return nativeChatMemoryBlocked(q, "limit"), nil
	}
	until := reviewed.Add(nativeChatMemoryReviewTTL)
	proof, err := nativeChatMemoryProof(q, b, base, recordID, reviewed, until)
	if err != nil {
		return nativeChatMemoryBlocked(q, "state_unavailable"), nil
	}
	p := NativePersonalChatMemoryPreview{
		NativePersonalChatMemoryRequest: q, Status: "reviewable", BaseDigest: base, RecordID: recordID,
		ReviewDigest: proof, ReviewedAt: &reviewed, ValidUntil: &until,
		Candidate: &PersonalMemoryCandidate{Kind: b.entry.Kind, Text: b.entry.Text, Source: b.entry.Source, TTLHours: int(personal.DefaultTTL / time.Hour)},
	}
	return nativeChatMemoryPlan{preview: p, bound: b}, ctx.Err()
}

// PreviewNativePersonalChatMemory 纯只读，不调用模型，不写资料或处置历史。
func (s Service) PreviewNativePersonalChatMemory(ctx context.Context, state string, q NativePersonalChatMemoryRequest) (NativePersonalChatMemoryPreview, error) {
	now := time.Now().UTC()
	p, err := s.prepareNativeChatMemory(ctx, state, q, domain.NewID("item"), now, now)
	return p.preview, err
}

// ConfirmNativePersonalChatMemory 原会话运行锁与同角色资料锁共同封闭交叉竞态；
// 一次原子保存只新增候选及原话已审阅标记。不重试未核实的保存。
func (s Service) ConfirmNativePersonalChatMemory(ctx context.Context, state string, q NativePersonalChatMemoryConfirmRequest) (out NativePersonalChatMemoryReceipt, err error) {
	if !q.AllowMemorySave || !validNativePersonalChatMemoryRequest(q.NativePersonalChatMemoryRequest) ||
		!contract.ValidEvidenceDigest(q.BaseDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.BaseDigest == q.ReviewDigest ||
		!decisionRecordID.MatchString(q.RecordID) || !nativeChatMemoryTimely(q.ReviewedAt, q.ValidUntil, time.Now().UTC()) {
		return out, errNativePersonalChatMemory
	}
	q.ReviewedAt, q.ValidUntil = q.ReviewedAt.UTC(), q.ValidUntil.UTC()
	p, e := s.prepareNativeChatMemory(ctx, state, q.NativePersonalChatMemoryRequest, q.RecordID, q.ReviewedAt, time.Now().UTC())
	if e != nil || p.preview.Status != "reviewable" || p.preview.BaseDigest != q.BaseDigest || p.preview.ReviewDigest != q.ReviewDigest || p.preview.ValidUntil == nil || !p.preview.ValidUntil.Equal(q.ValidUntil) {
		return out, errNativePersonalChatMemory
	}
	unknown := NativePersonalChatMemoryReceipt{NativePersonalChatMemoryRequest: q.NativePersonalChatMemoryRequest,
		BaseDigest: q.BaseDigest, RecordID: q.RecordID, ReviewDigest: q.ReviewDigest, State: "unconfirmed"}
	invoked := false
	releaseError := func(e error) {
		if e != nil {
			if invoked {
				out, err = unknown, nil
			} else {
				out, err = NativePersonalChatMemoryReceipt{}, errNativePersonalChatMemory
			}
		}
	}
	first, found, e := openNativePersonalChatForContinuation(ctx, state, q.ChatID)
	if e != nil || !found {
		return out, errNativePersonalChatMemory
	}
	defer func() { releaseError(first.Close()) }()
	if !reflect.DeepEqual(first.claim, p.bound.first) || first.canonical != p.bound.canonical || first.Verify() != nil {
		return out, errNativePersonalChatMemory
	}
	dir, hash, e := assistantStorage(first.path, q.ChatID)
	if e != nil {
		return out, errNativePersonalChatMemory
	}
	lp := workspaceLockPath(dir, hash)
	info, e := os.Lstat(lp)
	if e != nil || !nativeTrackLockInfo(info) {
		return out, errNativePersonalChatMemory
	}
	lease, e := lock.AcquireExistingPinned(lp, info)
	if e != nil {
		return out, errNativePersonalChatMemory
	}
	defer func() { releaseError(lease.Release()) }()
	current := func() bool {
		actual, e := os.Lstat(lp)
		return e == nil && nativeTrackLockInfo(actual) && os.SameFile(info, actual) && first.Verify() == nil
	}
	verify := func(now time.Time) error {
		if !current() || ctx.Err() != nil || !nativeChatMemoryTimely(q.ReviewedAt, q.ValidUntil, now) {
			return errNativePersonalChatMemory
		}
		b, reason, e := s.bindNativeChatMemory(ctx, state, q.NativePersonalChatMemoryRequest)
		if e != nil || reason != "" || !reflect.DeepEqual(b, p.bound) || !current() || !nativeChatMemoryTimely(q.ReviewedAt, q.ValidUntil, time.Now().UTC()) {
			return errNativePersonalChatMemory
		}
		return ctx.Err()
	}
	if e = verify(time.Now().UTC()); e != nil {
		return out, errNativePersonalChatMemory
	}
	invoked = true
	actual, record, newDigest, e := withNativeStatementAdoption(ctx, state, q.Role, q.BaseDigest, q.ChatID, q.RunID, q.RecordID, p.bound.entry, q.ReviewedAt, q.ValidUntil, verify)
	if e != nil || !current() || ctx.Err() != nil || !contract.ValidEvidenceDigest(newDigest) || newDigest == q.BaseDigest ||
		record.ID != q.RecordID || record.Entry != p.bound.entry || record.Replaces != "" || record.Category != contract.CapabilityMemory ||
		record.Created.Before(q.ReviewedAt) || !record.Created.Before(q.ValidUntil) || record.Expires == nil || !record.Expires.Equal(record.Created.Add(personal.DefaultTTL)) ||
		!nativeMemoryDisplayable(record) || actual.Agent != p.bound.seed.Agent || !slices.Contains(actual.Reviewed, turnKey(p.bound.entry.Source)) {
		return unknown, nil
	}
	r, ok := nativeFindMemory(actual, q.RecordID)
	if !ok || !reflect.DeepEqual(r, record) {
		return unknown, nil
	}
	created, expires := record.Created.UTC(), record.Expires.UTC()
	out = unknown
	out.State, out.NewDigest, out.CreatedAt, out.ExpiresAt = "applied", newDigest, &created, &expires
	return out, nil
}
