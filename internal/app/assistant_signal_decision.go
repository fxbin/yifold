package app

import (
	"context"
	"errors"
	"math"
	"os"
	"reflect"
	"regexp"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// SignalDecisionRequest 记录一个事件级选择；期限为绝对时刻，已有决定须指定所见版本。
type SignalDecisionRequest struct {
	SignalReviewRequest
	Choice          string
	ExpectedVersion uint64
	Until           time.Time
}

// SignalDecisionStatus 只在决定仍适用时返回选择。任何状态都不能授权执行。
type SignalDecisionStatus struct {
	State   string    `json:"state"`
	Version uint64    `json:"version"`
	Choice  string    `json:"choice,omitempty"`
	Until   time.Time `json:"until"`
}

// SignalDecisionPreview 保存前返回用户选定的准确范围与确认摘要，不包含记忆或网页正文。
type SignalDecisionPreview struct {
	ID           string    `json:"id"`
	Revision     uint64    `json:"revision"`
	IntentID     string    `json:"intent_id"`
	SignalID     string    `json:"signal_id"`
	ConstraintID string    `json:"constraint_id,omitempty"`
	Choice       string    `json:"choice"`
	Until        time.Time `json:"until"`
	Version      uint64    `json:"version"`
	Digest       string    `json:"digest"`
	Saved        bool      `json:"saved"`
}

// 文件只包含绑定摘要、短枚举和精确记录编号，不复制记录正文。更正替换单条；撤回保留版本墓碑。
type signalDecisionEntry struct {
	Binding   string                   `json:"binding"`
	Version   uint64                   `json:"version"`
	Choice    string                   `json:"choice"`
	Until     time.Time                `json:"until"`
	Reference *signalDecisionReference `json:"reference,omitempty"`
}

// 旧版本的账本只有摘要；nil 引用保留精确查询的兼容性，但不能推断其所属修订。
type signalDecisionReference struct {
	Revision     uint64 `json:"revision"`
	IntentID     string `json:"intent_id"`
	SignalID     string `json:"signal_id"`
	ConstraintID string `json:"constraint_id,omitempty"`
}

var decisionRecordID = regexp.MustCompile("^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

func decisionReference(q SignalReviewRequest) signalDecisionReference {
	return signalDecisionReference{Revision: q.Revision, IntentID: q.IntentID, SignalID: q.SignalID, ConstraintID: q.ConstraintID}
}
func (r signalDecisionReference) valid() bool {
	return r.Revision > 0 && decisionRecordID.MatchString(r.IntentID) && decisionRecordID.MatchString(r.SignalID) &&
		(r.ConstraintID == "" || decisionRecordID.MatchString(r.ConstraintID))
}
func (r signalDecisionReference) request(state, id string) SignalReviewRequest {
	return SignalReviewRequest{StateDir: state, ID: id, Revision: r.Revision, IntentID: r.IntentID, SignalID: r.SignalID, ConstraintID: r.ConstraintID}
}
func signalDecisionKey(q SignalReviewRequest) (string, error) {
	q.StateDir = ""
	return canonicaljson.Fingerprint("yifold-signal-decision-key-v1", q)
}

type signalDecisionBook struct {
	Role    string                         `json:"role"`
	Entries map[string]signalDecisionEntry `json:"entries"`
}

func signalDecisionFilename(id string) string { return "signal-decisions-" + id + ".json" }

func decisionChoice(s string) bool {
	switch s {
	case "follow_up", "defer", "irrelevant", "mistaken":
		return true
	}
	return false
}

func decisionScope(q SignalReviewRequest) (string, string, personalFile, error) {
	if !personal.ValidMandateID(q.ID) || !decisionReference(q).valid() {
		return "", "", personalFile{}, errors.New("请明确选择委托修订、意愿和信号")
	}
	role, err := SelectAssistant("explorer", "")
	if err != nil {
		return "", "", personalFile{}, err
	}
	dir, f, err := (PersonalScope{StateDir: q.StateDir, Agent: role, Category: contract.CapabilityMemory}).locate()
	if err != nil {
		return "", "", personalFile{}, err
	}
	key, err := signalDecisionKey(q)
	return key, dir, f, err
}

func readSignalDecisions(root *os.Root, id, role string) (signalDecisionBook, error) {
	b, err := loadCheckpoint[signalDecisionBook](root, signalDecisionFilename(id))
	if errors.Is(err, os.ErrNotExist) {
		return signalDecisionBook{Role: role, Entries: make(map[string]signalDecisionEntry)}, nil
	}
	if err != nil {
		return b, err
	}
	if b.Role != role || b.Entries == nil || len(b.Entries) > personal.MaxRecords {
		return b, ErrStateCorrupt
	}
	for key, e := range b.Entries {
		if !contract.ValidEvidenceDigest(key) || !contract.ValidEvidenceDigest(e.Binding) || e.Version == 0 ||
			(e.Choice == "withdraw" && !e.Until.IsZero()) || (e.Choice != "withdraw" && (!decisionChoice(e.Choice) || e.Until.IsZero())) {
			return b, ErrStateCorrupt
		}
		if e.Reference != nil {
			if !e.Reference.valid() {
				return b, ErrStateCorrupt
			}
			expected, err := signalDecisionKey(e.Reference.request("", id))
			if err != nil || expected != key {
				return b, ErrStateCorrupt
			}
		}
	}
	return b, nil
}

// 仅稳定事实参与确认，不包含本次显示时间或界面编辑用语。
func decisionBinding(v SignalReview) (string, error) {
	return canonicaljson.Fingerprint("yifold-signal-decision-input-v1", struct {
		ID, Role, Baseline       string
		Revision                 uint64
		Intent, Original, Signal PersonalRecord
		Constraint               *PersonalRecord
		Change                   personal.Check
	}{v.ID, v.AgentDigest, v.BaselineDigest, v.Revision, v.Intent, v.Original, v.Signal, v.Constraint, v.Change})
}

// SignalDecisionStatus 冷读本地选择。缺少资料或角色漂移不应变成“已核对、无关”。
func (s Service) SignalDecisionStatus(ctx context.Context, q SignalReviewRequest) (SignalDecisionStatus, error) {
	key, _, f, err := decisionScope(q)
	if err != nil {
		return SignalDecisionStatus{}, err
	}
	var out SignalDecisionStatus
	err = withAssistantState(q.StateDir, q.ID+".json", false, func(root *os.Root) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		book, err := readSignalDecisions(root, q.ID, f.Agent)
		if err != nil {
			return err
		}
		e, ok := book.Entries[key]
		if ok {
			out.Version = e.Version
			if e.Choice == "withdraw" {
				out.State = "withdrawn"
				return nil
			}
			if !time.Now().Before(e.Until) {
				out.State = "expired"
				return nil
			}
		}
		m, err := s.RunMandate(ctx, MandateCommand{ID: q.ID, StateDir: q.StateDir, Action: "status"})
		if err != nil {
			return err
		}
		if m.AgentDigest != f.Agent {
			return ErrConfigDrift
		}
		if m.Revision != q.Revision || m.Phase != personal.SignalReview || !time.Now().Before(m.Spec.Until) {
			out.State = "stale"
			return nil
		}
		v, err := s.ReviewSignal(ctx, q)
		if ok && (errors.Is(err, errReviewRecordUnavailable) || errors.Is(err, errSignalLost)) {
			out.State = "stale"
			return nil
		}
		if err != nil {
			return err
		}
		if !ok {
			out.State = "missing"
			return nil
		}
		binding, err := decisionBinding(v)
		if err != nil {
			return err
		}
		if binding != e.Binding {
			out.State = "stale"
			return nil
		}
		out, err = finalizeSignalDecisionStatus(ctx, root, q.ID, f.Agent, key, e)
		return err
	})
	if err != nil {
		return SignalDecisionStatus{State: "unavailable"}, err
	}
	return out, nil
}

// 完成资料与绑定复核之后，再读一次有界决定文件；只返回仍一致、有期限的选择。
// 这是读时快照而不是锁；返回值不能作为后续行动的授权。
func finalizeSignalDecisionStatus(ctx context.Context, root *os.Root, id, role, key string, expected signalDecisionEntry) (SignalDecisionStatus, error) {
	current, err := readSignalDecisions(root, id, role)
	if err != nil {
		return SignalDecisionStatus{State: "unavailable"}, err
	}
	if err := ctx.Err(); err != nil {
		return SignalDecisionStatus{State: "unavailable"}, err
	}
	e, ok := current.Entries[key]
	out := SignalDecisionStatus{State: "stale", Version: e.Version}
	if !ok || e.Version != expected.Version || e.Binding != expected.Binding || e.Choice != expected.Choice || !e.Until.Equal(expected.Until) || !reflect.DeepEqual(e.Reference, expected.Reference) {
		return out, nil
	}
	if e.Choice == "withdraw" {
		out.State = "withdrawn"
		return out, nil
	}
	if !time.Now().Before(e.Until) {
		out.State = "expired"
		return out, nil
	}
	out.State, out.Choice, out.Until = "active", e.Choice, e.Until
	return out, nil
}

// CurrentSignalDecision 只读单份有界账本；同一修订有多项精确选择时不替用户选择。
// 缺失引用的历史账本不可自动归属；它们仍可通过显式 SignalDecisionStatus 查询。
func (s Service) CurrentSignalDecision(ctx context.Context, state, id string, revision uint64) (SignalDecisionStatus, error) {
	unavailable := SignalDecisionStatus{State: "unavailable"}
	if !personal.ValidMandateID(id) || revision == 0 {
		return unavailable, errors.New("请明确选择委托修订")
	}
	role, err := SelectAssistant("explorer", "")
	if err != nil {
		return unavailable, err
	}
	var out SignalDecisionStatus
	err = withAssistantState(state, id+".json", false, func(root *os.Root) error {
		m, err := s.RunMandate(ctx, MandateCommand{StateDir: state, ID: id, Action: "status"})
		if err != nil {
			return err
		}
		if m.AgentDigest != role.Fingerprint() {
			return ErrConfigDrift
		}
		if m.Revision != revision || m.Phase != personal.SignalReview {
			out.State = "stale"
			return nil
		}
		book, err := readSignalDecisions(root, id, m.AgentDigest)
		if err != nil {
			return err
		}
		var ref *signalDecisionReference
		count := 0
		legacy := false
		for _, e := range book.Entries {
			if e.Reference == nil {
				legacy = true
			} else if e.Reference.Revision == revision {
				count++
				ref = e.Reference
			}
		}
		switch {
		case legacy:
			out = unavailable
		case count > 1:
			out.State = "ambiguous"
		case count == 1:
			out, err = s.SignalDecisionStatus(ctx, ref.request(state, id))
			if err != nil {
				return err
			}
		case len(book.Entries) == 0:
			out.State = "missing"
		default:
			out.State = "stale"
		}
		// 完整账本而非单一 entry：并发新增的第二项也不能被忽略。
		current, err := readSignalDecisions(root, id, m.AgentDigest)
		if err != nil {
			return err
		}
		last, err := s.RunMandate(ctx, MandateCommand{StateDir: state, ID: id, Action: "status"})
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !reflect.DeepEqual(book, current) || !reflect.DeepEqual(m.Mandate, last.Mandate) || last.Phase != personal.SignalReview {
			out = SignalDecisionStatus{State: "stale"}
		} else if out.State == "active" && !time.Now().Before(out.Until) {
			out = SignalDecisionStatus{State: "expired", Version: out.Version}
		}
		return nil
	})
	if err != nil {
		return unavailable, err
	}
	return out, nil
}

// DecideSignal 预览不写文件。保存时先锁委托再锁该角色记忆，不更新这两者，也不创建任务。
func (s Service) DecideSignal(ctx context.Context, q SignalDecisionRequest, confirm string) (SignalDecisionPreview, error) {
	key, dir, f, err := decisionScope(q.SignalReviewRequest)
	if err != nil {
		return SignalDecisionPreview{}, err
	}
	if (!decisionChoice(q.Choice) && q.Choice != "withdraw") || (q.Choice == "withdraw") != q.Until.IsZero() ||
		q.ExpectedVersion == math.MaxUint64 || (confirm != "" && !contract.ValidEvidenceDigest(confirm)) {
		return SignalDecisionPreview{}, errors.New("请指定一个有效的事件级选择和绝对截止时间；撤回不带期限")
	}
	var out SignalDecisionPreview
	write := confirm != ""
	run := func(root *os.Root) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		book, err := readSignalDecisions(root, q.ID, f.Agent)
		if err != nil {
			return err
		}
		old, exists := book.Entries[key]
		if old.Version != q.ExpectedVersion {
			return errors.New("决定版本不匹配，请重新核对")
		}
		if !exists && len(book.Entries) >= personal.MaxRecords {
			return errors.New("此委托的决定已达上限")
		}
		ref := decisionReference(q.SignalReviewRequest)
		next := signalDecisionEntry{Version: old.Version + 1, Choice: q.Choice, Until: q.Until.UTC(), Binding: old.Binding, Reference: &ref}
		if q.Choice == "withdraw" {
			if !exists || old.Choice == "withdraw" {
				return errors.New("没有可撤回的决定")
			}
		} else {
			v, err := s.ReviewSignal(ctx, q.SignalReviewRequest)
			if err != nil {
				return err
			}
			m, err := s.RunMandate(ctx, MandateCommand{ID: q.ID, StateDir: q.StateDir, Action: "status"})
			if err != nil {
				return err
			}
			if m.Revision != v.Revision || m.AgentDigest != f.Agent || m.Phase != personal.SignalReview {
				return errors.New("委托状态已变化")
			}
			limit := m.Spec.Until
			for _, r := range []*PersonalRecord{&v.Original, &v.Intent, &v.Signal, v.Constraint} {
				if r != nil && r.Expires.Before(limit) {
					limit = *r.Expires
				}
			}
			if !next.Until.After(time.Now()) || next.Until.After(limit) {
				return errors.New("决定期限须在未来，且不得超过委托和所选资料有效期")
			}
			next.Binding, err = decisionBinding(v)
			if err != nil {
				return err
			}
			if exists && old.Reference != nil && next.Choice == old.Choice && next.Binding == old.Binding && next.Until.Equal(old.Until) {
				return errors.New("相同决定已经保存")
			}
		}
		digest, err := canonicaljson.Fingerprint("yifold-signal-decision-confirm-v1", struct {
			Root, Role, Key string
			Before, After   signalDecisionEntry
		}{dir, f.Agent, key, old, next})
		if err != nil {
			return err
		}
		out = SignalDecisionPreview{ID: q.ID, Revision: q.Revision, IntentID: q.IntentID, ConstraintID: q.ConstraintID, SignalID: q.SignalID, Choice: next.Choice, Until: next.Until, Version: next.Version, Digest: digest}
		if !write {
			return nil
		}
		if digest != confirm {
			return errors.New("决定、范围或资料已变化，请重新核对")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		book.Entries[key] = next
		if err := saveCheckpoint(root, signalDecisionFilename(q.ID), book); err != nil {
			return err
		}
		out.Saved = true
		return nil
	}
	// 确认前先进行只读检查。错误摘要、虚构委托和失效引用不创建锁文件。
	if write {
		p, err := s.DecideSignal(ctx, q, "")
		if err != nil {
			return SignalDecisionPreview{}, err
		}
		if p.Digest != confirm {
			return SignalDecisionPreview{}, errors.New("决定确认摘要不匹配")
		}
	}
	err = withAssistantState(q.StateDir, q.ID+".json", write, func(root *os.Root) error {
		if !write || q.Choice == "withdraw" {
			return run(root)
		}
		return withAssistantState(q.StateDir, f.name(), true, func(_ *os.Root) error { return run(root) })
	})
	if err != nil {
		return SignalDecisionPreview{}, err
	}
	return out, nil
}
