// [INPUT]: 用户打开的有效公开信号委托、同一探索角色的有效资料。
// [OUTPUT]: 最小候选编号、截断文本和期限，不含来源 URL 或隐式选择。
// [POS]: 仅本机只读；明确选择仍须通过 ReviewSignal。

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// SignalReviewChoice 是供用户显式选择的单项预览，而不是原记录或授权。
type SignalReviewChoice struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Created   time.Time `json:"created_at"`
	Expires   time.Time `json:"expires_at"`
	Truncated bool      `json:"truncated,omitempty"`
}

// SignalReviewChoices 只关联一个当前待审委托修订。空约束列表不意味着没有限制。
type SignalReviewChoices struct {
	ID          string               `json:"id"`
	Revision    uint64               `json:"revision"`
	Until       time.Time            `json:"until"`
	Intents     []SignalReviewChoice `json:"intents"`
	Constraints []SignalReviewChoice `json:"constraints"`
	Signals     []SignalReviewChoice `json:"signals"`
}

func signalReviewChoice(r PersonalRecord) SignalReviewChoice {
	text := r.Text
	truncated := len(text) > 512
	if truncated {
		end := 512
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	return SignalReviewChoice{ID: r.ID, Text: text, Created: r.Created, Expires: *r.Expires, Truncated: truncated}
}

// SignalReviewChoices 只在打开特定待审变化时读取本机候选，不建立记录、调用模型或访问网页。
// 不按新旧自动选择任何一个候选；已有全库 256 条上限，不另行截断候选列表。
func (Service) SignalReviewChoices(ctx context.Context, state, id string) (SignalReviewChoices, error) {
	if !personal.ValidMandateID(id) {
		return SignalReviewChoices{}, errors.New("请选择有效委托编号")
	}
	role, err := SelectAssistant("explorer", "")
	if err != nil {
		return SignalReviewChoices{}, err
	}
	scope := PersonalScope{StateDir: state, Agent: role, Category: contract.CapabilityMemory}
	_, f, err := scope.locate()
	if err != nil {
		return SignalReviewChoices{}, err
	}
	var out SignalReviewChoices
	name := id + ".json"
	err = withAssistantState(state, name, false, func(root *os.Root) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, err := loadCheckpoint[personal.Mandate](root, name)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if m.ID != id || m.Validate() != nil {
			return ErrStateCorrupt
		}
		if m.AgentDigest != role.Fingerprint() {
			return ErrConfigDrift
		}
		if m.Spec.Signal == nil || m.State != "active" || m.Phase(now) != personal.SignalReview || !now.Before(m.Spec.Until) {
			return errors.New("请选择当前有效的待审变化")
		}
		if err = f.read(root); err != nil {
			return err
		}
		rows := personal.Visible(f.Records, now, false)
		original, err := signalReviewOriginal(m, rows, now)
		if err != nil {
			return err
		}
		// 两次快照必须一致；读取不创建锁文件。
		latest, err := loadCheckpoint[personal.Mandate](root, name)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(latest, m) {
			return errors.New("读取候选期间委托发生变化")
		}
		_, current, err := scope.locate()
		if err != nil {
			return err
		}
		if err = current.read(root); err != nil {
			return err
		}
		if current.Digest != f.Digest {
			return errors.New("读取候选期间资料发生变化")
		}
		end := time.Now().UTC()
		if end.Before(now) || !end.Before(m.Spec.Until) || !end.Before(*original.Expires) {
			return errors.New("读取候选期间有效范围失效")
		}
		p := SignalReviewChoices{ID: m.ID, Revision: m.Revision, Until: m.Spec.Until, Intents: []SignalReviewChoice{}, Constraints: []SignalReviewChoice{}, Signals: []SignalReviewChoice{}}
		for _, r := range rows {
			if !signalReviewRecordUsable(r, now) || !end.Before(*r.Expires) {
				continue
			}
			switch r.Kind {
			case "intent":
				p.Intents = append(p.Intents, signalReviewChoice(r))
			case "constraint":
				p.Constraints = append(p.Constraints, signalReviewChoice(r))
			case "signal":
				if signalReviewMatchesChange(m, original, r) {
					p.Signals = append(p.Signals, signalReviewChoice(r))
				}
			}
		}
		// 构造候选也耗时；临界到期不应被展示为可选，时钟回拨则要求重新读取。
		finished := time.Now().UTC()
		if finished.Before(end) || !finished.Before(m.Spec.Until) || !finished.Before(*original.Expires) {
			return errors.New("读取候选期间有效范围失效")
		}
		trim := func(rows []SignalReviewChoice) []SignalReviewChoice {
			valid := rows[:0]
			for _, r := range rows {
				if finished.Before(r.Expires) {
					valid = append(valid, r)
				}
			}
			return valid
		}
		p.Intents, p.Constraints, p.Signals = trim(p.Intents), trim(p.Constraints), trim(p.Signals)
		if err = ctx.Err(); err != nil {
			return err
		}
		out = p
		return nil
	})
	if err != nil {
		return SignalReviewChoices{}, err
	}
	return out, nil
}
