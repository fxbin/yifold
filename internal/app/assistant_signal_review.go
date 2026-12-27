package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

var errReviewRecordUnavailable = errors.New("所选记录缺失、失效或不属于当前角色和类别")

// SignalReviewRequest 仅接受用户显式选择的记录及当前委托修订。
type SignalReviewRequest struct {
	StateDir, ID, IntentID, SignalID, ConstraintID string
	Revision                                       uint64
}

// SignalReview 把已匹配的观察、用户陈述和待核实的推断分开，不产生授权。
type SignalReview struct {
	ID             string          `json:"id"`
	Revision       uint64          `json:"revision"`
	AgentDigest    string          `json:"agent_digest"`
	At             time.Time       `json:"at"`
	Intent         PersonalRecord  `json:"intent"`
	Constraint     *PersonalRecord `json:"constraint,omitempty"`
	Original       PersonalRecord  `json:"original"`
	Signal         PersonalRecord  `json:"signal"`
	Change         personal.Check  `json:"change"`
	BaselineDigest string          `json:"baseline_digest"`
	Assessment     string          `json:"assessment"`
	Evidence       string          `json:"evidence"`
	NextCheck      string          `json:"next_check"`
	Gaps           []string        `json:"gaps"`
}

// ReviewSignal 离线读取同一角色的资料快照。不得从摘要重建文字，也不推进比较基准。
func (Service) ReviewSignal(ctx context.Context, q SignalReviewRequest) (SignalReview, error) {
	var result SignalReview
	if !personal.ValidMandateID(q.ID) || q.Revision == 0 || q.IntentID == "" || q.SignalID == "" {
		return result, errors.New("请明确选择委托、修订、意愿和本次新信号")
	}
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		return result, err
	}
	scope := PersonalScope{StateDir: q.StateDir, Agent: d, Category: contract.CapabilityMemory}
	_, f, err := scope.locate()
	if err != nil {
		return result, err
	}
	name := q.ID + ".json"
	err = withAssistantState(q.StateDir, name, false, func(root *os.Root) error {
		m, err := loadCheckpoint[personal.Mandate](root, name)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if m.ID != q.ID || m.Validate() != nil {
			return ErrStateCorrupt
		}
		if m.AgentDigest != d.Fingerprint() {
			return ErrConfigDrift
		}
		if m.Revision != q.Revision || m.Spec.Signal == nil || m.State != "active" || m.Phase(now) != personal.SignalReview || !now.Before(m.Spec.Until) {
			return errors.New("请重新核对有效委托、当前修订和待审变化")
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = f.read(root); err != nil {
			return err
		}
		rows := personal.Visible(f.Records, now, false)
		find := func(id, kind string) (PersonalRecord, error) {
			return findSignalReviewRecord(rows, now, id, kind)
		}
		b := m.Spec.Signal
		original, err := signalReviewOriginal(m, rows, now)
		if err != nil {
			return err
		}
		last := m.History[len(m.History)-1]
		signal, err := find(q.SignalID, "signal")
		if err != nil {
			return err
		}
		if !signalReviewMatchesChange(m, original, signal) {
			return errors.New("新信号不是本次变化后确认的同源摘录，请重新核对来源、时间和摘要")
		}
		intent, err := find(q.IntentID, "intent")
		if err != nil {
			return err
		}
		var constraint *PersonalRecord
		gaps := []string{}
		if q.ConstraintID != "" {
			r, err := find(q.ConstraintID, "constraint")
			if err != nil {
				return err
			}
			constraint = &r
		} else {
			gaps = append(gaps, "未选择约束；不能据此假定没有限制")
		}
		// 历次 ack 只保留摘要；原绑定摘录不是第二次及之后变化的前一份正文。
		baseline := b.Baseline
		for _, h := range m.History[:len(m.History)-1] {
			if h.Signal == personal.SignalAccepted {
				baseline = h.Digest
			}
		}
		if baseline != b.Baseline {
			gaps = append(gaps, "此前比较基准只有摘要；原绑定摘录不代表紧邻的上次正文")
		}
		latest, err := loadCheckpoint[personal.Mandate](root, name)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(latest, m) {
			return errors.New("核对期间委托发生变化")
		}
		// 两次原子快照必须一致；无需创建读锁或更改任何记录。
		_, current, err := scope.locate()
		if err != nil {
			return err
		}
		if err = current.read(root); err != nil {
			return err
		}
		if current.Digest != f.Digest {
			return errors.New("核对期间个人资料发生变化")
		}
		end := time.Now().UTC()
		if end.Before(now) || !end.Before(m.Spec.Until) || !end.Before(*original.Expires) || !end.Before(*signal.Expires) || !end.Before(*intent.Expires) || constraint != nil && !end.Before(*constraint.Expires) {
			return errors.New("核对期间委托或选定资料失效")
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		result = SignalReview{
			ID: m.ID, Revision: m.Revision, AgentDigest: m.AgentDigest, At: now,
			Intent: intent, Constraint: constraint, Original: original, Signal: signal, Change: last, BaselineDigest: baseline,
			Assessment: "insufficient_evidence",
			Evidence:   "本地记录与待审变化摘要一致；意愿和约束是用户陈述，摘录不是独立核实的事实，未推断目标相关性或收益。",
			NextCheck:  "人工核对原来源中变化的适用条件，逐项对照所选目标和约束；只有证据支持时才决定是否继续，未授权执行。",
			Gaps:       append(gaps, "缺少变化对目标的实际影响证据"),
		}
		return nil
	})
	if err != nil {
		return SignalReview{}, err
	}
	return result, nil
}

// 候选读取和最终明确选择共享同一身份与时间规则。
// rows 来自已验证的同角色资料及 personal.Visible。
func signalReviewRecordUsable(r PersonalRecord, now time.Time) bool {
	return !now.Before(r.Created) && !hasMemoryControl(r.Entry)
}

func findSignalReviewRecord(rows []PersonalRecord, now time.Time, id, kind string) (PersonalRecord, error) {
	for _, r := range rows {
		if r.ID == id && r.Kind == kind && signalReviewRecordUsable(r, now) {
			return r, nil
		}
	}
	return PersonalRecord{}, fmt.Errorf("%w: %s", errReviewRecordUnavailable, kind)
}

// 调用方须先验证委托处于有效的待审变化状态。
func signalReviewOriginal(m personal.Mandate, rows []PersonalRecord, now time.Time) (PersonalRecord, error) {
	b := m.Spec.Signal
	r, err := findSignalReviewRecord(rows, now, b.RecordID, "signal")
	if err != nil {
		return PersonalRecord{}, err
	}
	digest, err := signalDigest(m.AgentDigest, r.Entry)
	if err != nil || digest != b.Baseline || !tools.ValidPublicSourceURL(r.Source) || len(r.Text) > 512 || len(r.Text) < b.MatchBytes || !utf8.ValidString(r.Text[:b.MatchBytes]) {
		return PersonalRecord{}, errSignalLost
	}
	return r, nil
}

// original 已由 signalReviewOriginal 校验，signal 为可见的同角色记录。
func signalReviewMatchesChange(m personal.Mandate, original, signal PersonalRecord) bool {
	b, last := m.Spec.Signal, m.History[len(m.History)-1]
	digest, err := signalDigest(m.AgentDigest, signal.Entry)
	return err == nil && digest == last.Digest && signal.Source == original.Source && strings.HasPrefix(signal.Text, original.Text[:b.MatchBytes]) && len(signal.Text) <= 512 && signal.ID != original.ID && !signal.Created.Before(last.At)
}
