package personal

import (
	"errors"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

// SignalBinding 仅定位一条已确认的公开信号，网址和原文仍由用户记忆持有。
type SignalBinding struct {
	RecordID   string `json:"record_id"`
	Baseline   string `json:"baseline"`
	MatchBytes int    `json:"match_bytes,omitempty"`
}

const (
	SignalPending     = "pending"
	SignalUnavailable = "unavailable"
	SignalLost        = "source_lost"
	SignalSame        = "same"
	SignalChanged     = "changed"
	SignalAccepted    = "acknowledged"
	SignalReview      = "review_change"
)

func (s SignalBinding) valid(spec MandateSpec) bool {
	const minimum = time.Minute * 15
	return recordID.MatchString(s.RecordID) && contract.ValidEvidenceDigest(s.Baseline) && s.MatchBytes >= 0 && s.MatchBytes <= 512 &&
		spec.Every >= minimum && len(spec.Sources) == 0 && spec.GoalID == "" && spec.RemindTodo == ""
}

// 只有用户核对过的变化才能成为后续比较的基准。一次失败不能把基准重置为空。
func (m Mandate) signalBaseline() string {
	for i := len(m.History) - 1; i >= 0; i-- {
		if m.History[i].Signal == SignalAccepted {
			return m.History[i].Digest
		}
	}
	return m.Spec.Signal.Baseline
}

func (m Mandate) validSignals() bool {
	if m.Spec.Signal == nil {
		for _, h := range m.History {
			if h.Signal != "" {
				return false
			}
		}
		return true
	}
	if !m.Spec.Signal.valid(m.Spec) {
		return false
	}
	baseline := m.Spec.Signal.Baseline
	revision := uint64(len(m.History)) + 1
	for i, h := range m.History {
		if h.Count != 0 {
			return false
		}
		switch h.Signal {
		case SignalLost, SignalPending, SignalUnavailable:
			if h.Status != Unknown || h.Digest != baseline || h.Signal == SignalLost && i+1 != len(m.History) {
				return false
			}
		case SignalSame:
			if h.Status != Clear || h.Digest != baseline {
				return false
			}
		case SignalChanged, SignalAccepted:
			if h.Status != Attention || h.Digest == baseline {
				return false
			}
			if h.Signal == SignalChanged && i+1 != len(m.History) {
				return false
			}
			if h.Signal == SignalAccepted {
				baseline = h.Digest
				revision++
			}
		default:
			return false
		}
	}
	return m.Revision >= revision
}

// BeginSignal 在发送请求前扣除一次额度。崩溃后不得重派同一周期。
func (m *Mandate) BeginSignal(at time.Time) error {
	if m.Spec.Signal == nil || m.Phase(at) != "due" {
		return errors.New("公开信号未到检查时间")
	}
	h := Check{At: at.UTC(), Status: Unknown, Digest: m.signalBaseline(), Signal: SignalPending}
	return m.appendCheck(h)
}

// FinishSignal 只能补全刚刚预留的检查，失败不覆盖上次有效基准。
func (m *Mandate) FinishSignal(result, digest string) error {
	i := len(m.History) - 1
	if i < 0 || m.History[i].Signal != SignalPending {
		return errors.New("没有待完成的检查")
	}
	h := &m.History[i]
	h.Signal = result
	switch result {
	case SignalSame, SignalChanged:
		h.Digest = digest
		h.Status = Clear
		if result == SignalChanged {
			h.Status = Attention
		}
	case SignalUnavailable, SignalLost:
	default:
		return errors.New("公开信号结果无效")
	}
	h.Changed = m.checkChanged(i, *h)
	return m.Validate()
}

// AcknowledgeSignal 仅推进比较基准，不保存网页原文，不续期或恢复旧宿主。
func (m *Mandate) AcknowledgeSignal(revision uint64, digest string, now time.Time) error {
	// 到期的变化仍可查看，但不能再推进已失效委托的比较基准。
	if m.Revision != revision || !now.Before(m.Spec.Until) || m.Phase(now) != SignalReview {
		return errors.New("请重新核对委托修订和变化状态")
	}
	h := &m.History[len(m.History)-1]
	if h.Digest != digest {
		return errors.New("变化摘要不匹配")
	}
	h.Signal = SignalAccepted
	m.Updated = now.UTC()
	m.Revision++
	return m.Validate()
}
