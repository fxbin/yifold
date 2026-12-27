package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// MemoryReview 只预览候选。确认后返回新编号，纠错保留原到期时间。
type MemoryReview struct {
	Previous *PersonalRecord `json:"previous,omitempty"`
	Entry    PersonalEntry   `json:"entry"`
	TTL      time.Duration   `json:"ttl_ns,omitempty"`
	Digest   string          `json:"digest,omitempty"`
	RecordID string          `json:"record_id,omitempty"`
}

// MemoryCandidate 只在用户指定会话内查找。列出同类旧记录供人工判断，不推断冲突。
type MemoryCandidate struct {
	Run     string           `json:"run_id"`
	At      time.Time        `json:"at"`
	Entry   PersonalEntry    `json:"entry"`
	Related []PersonalRecord `json:"related,omitempty"`
}

func statementForTurn(t AssistantTurn, d contract.AgentDefinition) (PersonalEntry, error) {
	if t.State != domain.RunCompleted || t.AgentDigest != d.Fingerprint() {
		return PersonalEntry{}, errors.New("请选择同一角色已完成的会话轮次")
	}
	e, err := selfStatement(t.Question)
	if err != nil {
		return PersonalEntry{}, err
	}
	e.Source = fmt.Sprintf("用户自述 %s / %s", t.SessionID, t.RunID)
	return e, nil
}

// 只保留最近的来源摘要。拒绝、忘记或替换后，不再通过普通候选列表展示旧发言。
const maxReviewedTurns = 4096

func (f *personalFile) markReviewed(key string) {
	if i := slices.Index(f.Reviewed, key); i >= 0 {
		f.Reviewed = slices.Delete(f.Reviewed, i, i+1)
	}
	if len(f.Reviewed) == maxReviewedTurns {
		f.Reviewed = f.Reviewed[1:]
	}
	f.Reviewed = append(f.Reviewed, key)
}

// 旧数据也在忘记、替换和过期清理时补记来源，避免早期自述重新进入待选列表。
func (f *personalFile) markRemoved(before []PersonalRecord) {
	active := make(map[string]bool, len(f.Records))
	for _, r := range f.Records {
		active[r.ID] = true
	}
	for _, old := range before {
		if !active[old.ID] && strings.HasPrefix(old.Source, "用户自述 ") {
			f.markReviewed(turnKey(old.Source))
		}
	}
}

func turnKey(source string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-assistant-turn-v1\x00"+source)))
}

// MemoryCandidates 展示最近八条尚未处理的自述。
func (svc Service) MemoryCandidates(ctx context.Context, s PersonalScope, session string) ([]MemoryCandidate, error) {
	return svc.ReviewCandidates(ctx, s, session, "", false)
}

// ReviewCandidates 仅在用户明确要求时重看已处理但未生效的自述。
func (svc Service) ReviewCandidates(ctx context.Context, s PersonalScope, session, before string, includeReviewed bool) ([]MemoryCandidate, error) {
	if s.Category != contract.CapabilityMemory {
		return nil, errors.New("需要记忆分区")
	}
	turns, err := svc.AssistantHistory(ctx, s.StateDir, session)
	if err != nil {
		return nil, err
	}
	if len(turns) == 0 || turns[0].AgentDigest != s.Agent.Fingerprint() {
		return nil, ErrConfigDrift
	}
	if before != "" {
		i := slices.IndexFunc(turns, func(t AssistantTurn) bool { return string(t.RunID) == before })
		if i < 0 {
			return nil, errors.New("翻页位置不属于当前会话")
		}
		turns = turns[:i]
	}
	_, file, err := s.locate()
	if err != nil {
		return nil, err
	}
	err = withAssistantState(s.StateDir, file.name(), false, file.read)
	if err != nil {
		return nil, err
	}
	rows := personal.Visible(file.Records, time.Now(), false)
	seen := make(map[string]bool)
	for _, r := range rows {
		seen[r.Source] = true
	}
	const maxRelated = 3
	out := []MemoryCandidate{}
	for i := len(turns) - 1; i >= 0 && len(out) < assistantMemoryLimit; i-- {
		t := turns[i]
		e, err := statementForTurn(t, s.Agent)
		if err != nil || seen[e.Source] || hasMemoryControl(e) || (!includeReviewed && slices.Contains(file.Reviewed, turnKey(e.Source))) {
			continue
		}
		if _, _, err = personal.Add(nil, s.Category, e, 0, t.CreatedAt); err != nil {
			continue
		}
		out = append(out, MemoryCandidate{Run: string(t.RunID), At: t.CreatedAt, Entry: e, Related: personal.SelectMemories([]string{e.Kind}, rows, maxRelated)})
	}
	return out, nil
}

func (svc Service) candidateEntry(ctx context.Context, s PersonalScope, session, run string) (PersonalEntry, error) {
	if s.Category != contract.CapabilityMemory {
		return PersonalEntry{}, errors.New("需要记忆分区")
	}
	turns, err := svc.AssistantHistory(ctx, s.StateDir, session)
	if err != nil {
		return PersonalEntry{}, err
	}
	for _, t := range turns {
		if string(t.RunID) == run {
			return statementForTurn(t, s.Agent)
		}
	}
	return PersonalEntry{}, errors.New("未找到指定轮次")
}

// DismissCandidate 仅隐藏指定轮次的候选，不改会话和已确认记忆。
func (svc Service) DismissCandidate(ctx context.Context, s PersonalScope, session, run string) error {
	e, err := svc.candidateEntry(ctx, s, session, run)
	if err != nil {
		return err
	}
	_, f, err := s.locate()
	if err != nil {
		return err
	}
	return withAssistantState(s.StateDir, f.name(), true, func(root *os.Root) error {
		if err := f.read(root); err != nil {
			return err
		}
		for _, r := range f.Records {
			if r.Source == e.Source && r.Expires.After(time.Now()) {
				return errors.New("已经保存，请通过 memory forget 撤回")
			}
		}
		key := turnKey(e.Source)
		if slices.Contains(f.Reviewed, key) {
			return nil
		}
		f.markReviewed(key)
		if err := ctx.Err(); err != nil {
			return err
		}
		return f.write(root)
	})
}

// LearnMemory 只从用户原话提取自述。只有明确选择要替换的同类记录时才删除旧条目。
func (svc Service) LearnMemory(ctx context.Context, s PersonalScope, session, run, replace, confirm string) (MemoryReview, error) {
	e, err := svc.candidateEntry(ctx, s, session, run)
	if err != nil {
		return MemoryReview{}, err
	}
	return s.reviewMemory(ctx, e, replace, confirm)
}

func hasMemoryControl(e PersonalEntry) bool {
	return strings.IndexFunc(e.Text+e.Source, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) >= 0
}

// 多条自述和问句容易丢失否定或限定条件，交给用户手动整理。
func selfStatement(text string) (PersonalEntry, error) {
	var result PersonalEntry
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("。！？!?\n；;", r) }) {
		line = strings.TrimSpace(line)
		kind := ""
		switch {
		case strings.HasPrefix(line, "我偏好"), strings.HasPrefix(line, "我更喜欢"), strings.HasPrefix(line, "我习惯"):
			kind = "preference"
		case strings.HasPrefix(line, "我希望"), strings.HasPrefix(line, "我的目标是"):
			kind = "intent"
		case strings.HasPrefix(line, "我只能"), strings.HasPrefix(line, "我的限制是"), strings.HasPrefix(line, "我的预算是"):
			kind = "constraint"
		}
		if kind == "" {
			continue
		}
		if result.Text != "" {
			return PersonalEntry{}, errors.New("有多条自述，请用 memory add 分别确认")
		}
		result = PersonalEntry{Kind: kind, Text: line}
	}
	if result.Text == "" || strings.ContainsAny(text, "?？") {
		return PersonalEntry{}, errors.New("无法确定单条自述，请用 memory add 明确输入")
	}
	return result, nil
}

// CorrectMemory 在同一份资料中替换有效记录。保留类型和出处，旧编号失效。
func (s PersonalScope) CorrectMemory(ctx context.Context, id, text, confirm string) (MemoryReview, error) {
	if id == "" {
		return MemoryReview{}, errors.New("请指定要更正的记忆")
	}
	return s.reviewMemory(ctx, PersonalEntry{Text: text}, id, confirm)
}

// 只有实验复盘允许同一来源从信号改成反例，或从反例改回信号。
func prepareMemory(rows []PersonalRecord, e PersonalEntry, id string, now time.Time) (MemoryReview, error) {
	var v MemoryReview
	outcome := e.Kind == "counterexample" || e.Kind == "signal"
	for _, r := range rows {
		if !r.Expires.After(now) {
			continue
		}
		if e.Source != "" && r.Source == e.Source {
			if !outcome {
				return v, errors.New("此来源已有有效记录，请用 memory correct 更正")
			}
			if id != "" || (r.Kind != "signal" && r.Kind != "counterexample") {
				return v, errors.New("实验来源冲突，请核对现有记忆")
			}
			if r.Entry == e {
				return v, errors.New("相同的复盘已保存")
			}
			id = r.ID
		}
		if r.ID == id && !now.Before(r.Created) {
			v.Previous = &r
		}
	}
	switch {
	case id == "":
		v.TTL = personal.DefaultTTL
	case v.Previous == nil:
		return v, errors.New("原记忆已失效，请重新核对")
	case e.Kind == "":
		e.Kind, e.Source = v.Previous.Kind, v.Previous.Source
	case !outcome && e.Kind != v.Previous.Kind:
		return v, errors.New("只能替换同类记忆")
	}
	v.Entry = e
	return v, nil
}

func (s PersonalScope) reviewMemory(ctx context.Context, e PersonalEntry, id, confirm string) (MemoryReview, error) {
	if s.Category != contract.CapabilityMemory || hasMemoryControl(e) {
		return MemoryReview{}, errors.New("请使用不含控制字符的记忆文字")
	}
	_, f, err := s.locate()
	if err != nil {
		return MemoryReview{}, err
	}
	var review MemoryReview
	err = withAssistantState(s.StateDir, f.name(), confirm != "", func(root *os.Root) error {
		var err error
		review, err = s.reviewMemoryInRoot(ctx, root, &f, e, id, confirm, nil)
		return err
	})
	if err != nil {
		return MemoryReview{}, err
	}
	return review, nil
}

// reviewMemoryInRoot 复用原预览与确认算法；写调用方须持相同个人资料锁。
// 专属复盘可在写之前仍持工作区锁重新核验准确的任务修订。
func (s PersonalScope) reviewMemoryInRoot(ctx context.Context, root *os.Root, f *personalFile, e PersonalEntry, id, confirm string, check func(MemoryReview) error) (MemoryReview, error) {
	if s.Category != contract.CapabilityMemory || hasMemoryControl(e) {
		return MemoryReview{}, errors.New("请使用不含控制字符的记忆文字")
	}
	if err := f.read(root); err != nil {
		return MemoryReview{}, err
	}
	now := time.Now().UTC()
	rows := f.Records
	review, err := prepareMemory(rows, e, id, now)
	if err != nil {
		return MemoryReview{}, err
	}
	ttl := review.TTL
	if old := review.Previous; old != nil {
		ttl = old.Expires.Sub(now)
		rows, _, err = personal.Close(rows, old.ID, true, now)
		if err != nil {
			return MemoryReview{}, err
		}
	}
	next, r, err := personal.Add(rows, s.Category, review.Entry, ttl, now)
	if err != nil {
		return MemoryReview{}, err
	}
	if old := review.Previous; old != nil {
		next[len(next)-1].Replaces = old.ID
	}
	// 文件摘要绑定整个分区版本，撤回后重新变空也不能重放旧确认。
	review.Digest, err = canonicaljson.Fingerprint("yifold-memory-review-v1-"+f.Agent+"-"+f.Digest, review)
	if err != nil || confirm == "" {
		return review, err
	}
	if confirm != review.Digest {
		return MemoryReview{}, errors.New("候选或资料已变化，请重新核对")
	}
	if err := ctx.Err(); err != nil {
		return MemoryReview{}, err
	}
	if check != nil {
		if err := check(review); err != nil {
			return MemoryReview{}, err
		}
		end := time.Now().UTC()
		if end.Before(now) || review.Previous != nil && !end.Before(*review.Previous.Expires) {
			return MemoryReview{}, errors.New("核对期间原记忆已失效")
		}
		if err = ctx.Err(); err != nil {
			return MemoryReview{}, err
		}
	}
	before := f.Records
	f.Records = next
	f.markRemoved(before)
	if e.Kind == "preference" || e.Kind == "intent" || e.Kind == "constraint" {
		f.markReviewed(turnKey(e.Source))
	}
	if err := f.write(root); err != nil {
		return MemoryReview{}, err
	}
	review.RecordID = r.ID
	return review, nil
}
