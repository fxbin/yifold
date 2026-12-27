// [INPUT]: 用户明确打开的待审委托编号及修订。
// [OUTPUT]: 原绑定公开地址、定位词、观察摘要及单次取材预览或确认回执。
// [POS]: 不接受调用方网址，不推进行动或检查基准；复用原取材、锁序与去重规则。

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// SignalSourceHint 是指定待审变化的只读取材边界，不授权模型或执行。
type SignalSourceHint struct {
	ID             string    `json:"id"`
	Revision       uint64    `json:"revision"`
	URL            string    `json:"url"`
	Match          string    `json:"match"`
	CheckStartedAt time.Time `json:"check_started_at"`
	Digest         string    `json:"digest"`
	Until          time.Time `json:"until"`
}

type boundSignalSourceSnapshot struct {
	hint     SignalSourceHint
	mandate  personal.Mandate
	original PersonalRecord
	agent    contract.AgentDefinition
}

// SignalSourceHint 读取当前绑定，不联网、保存或确认变化。
func (s Service) SignalSourceHint(ctx context.Context, state, id string, rev uint64) (SignalSourceHint, error) {
	snapshot, err := s.boundSignalSourceSnapshot(ctx, state, id, rev)
	if err != nil {
		return SignalSourceHint{}, err
	}
	return snapshot.hint, nil
}

func (Service) boundSignalSourceSnapshot(ctx context.Context, state, id string, rev uint64) (boundSignalSourceSnapshot, error) {
	if !personal.ValidMandateID(id) || rev == 0 {
		return boundSignalSourceSnapshot{}, errors.New("请选择当前有效委托修订")
	}
	agent, err := SelectAssistant("explorer", "")
	if err != nil {
		return boundSignalSourceSnapshot{}, err
	}
	scope := PersonalScope{StateDir: state, Agent: agent, Category: contract.CapabilityMemory}
	_, f, err := scope.locate()
	if err != nil {
		return boundSignalSourceSnapshot{}, err
	}
	name := id + ".json"
	var out boundSignalSourceSnapshot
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
		if m.AgentDigest != agent.Fingerprint() {
			return ErrConfigDrift
		}
		if m.Revision != rev || m.Spec.Signal == nil || m.State != "active" || m.Phase(now) != personal.SignalReview || !now.Before(m.Spec.Until) {
			return errors.New("请选择当前有效的待审变化")
		}
		if err = f.read(root); err != nil {
			return err
		}
		original, err := signalReviewOriginal(m, personal.Visible(f.Records, now, false), now)
		if err != nil {
			return err
		}
		latest, err := loadCheckpoint[personal.Mandate](root, name)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(m, latest) {
			return errors.New("取材边界读取期间委托变化")
		}
		_, current, err := scope.locate()
		if err != nil {
			return err
		}
		if err = current.read(root); err != nil {
			return err
		}
		if current.Digest != f.Digest {
			return errors.New("取材边界读取期间资料变化")
		}
		until := m.Spec.Until
		if original.Expires.Before(until) {
			until = *original.Expires
		}
		end := time.Now().UTC()
		if end.Before(now) || !end.Before(until) {
			return errors.New("取材边界已经失效")
		}
		last := m.History[len(m.History)-1]
		if !contract.ValidEvidenceDigest(last.Digest) {
			return ErrStateCorrupt
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		hint := SignalSourceHint{ID: m.ID, Revision: m.Revision, URL: original.Source, Match: original.Text[:m.Spec.Signal.MatchBytes], CheckStartedAt: last.At, Digest: last.Digest, Until: until}
		out = boundSignalSourceSnapshot{hint: hint, mandate: m, original: original, agent: agent}
		return nil
	})
	if err != nil {
		return boundSignalSourceSnapshot{}, err
	}
	return out, nil
}

// ReadBoundSignalSource 空确认只允许一次当前绑定的读取预览；非空确认必须
// 重新读取同一摘录并在原委托→资料锁内保存。无法撤销已经开始的读取，失效响应不使用。
func (s Service) ReadBoundSignalSource(ctx context.Context, state, id string, rev uint64, confirm string) (SourceExcerpt, error) {
	return s.readBoundSignalSource(ctx, state, id, rev, confirm, func(callCtx context.Context, source DiscoverySource) (SourceExcerpt, error) {
		return s.ReadDiscoverySource(callCtx, state, source, "")
	})
}

// readBoundSignalSource 允许离线测试替换恰一次只读请求，调用方不能注入写入。
func (s Service) readBoundSignalSource(ctx context.Context, state, id string, rev uint64, confirm string, read signalReader) (SourceExcerpt, error) {
	before, err := s.boundSignalSourceSnapshot(ctx, state, id, rev)
	if err != nil {
		return SourceExcerpt{}, err
	}
	hint := before.hint
	if confirm != "" && (!contract.ValidEvidenceDigest(confirm) || confirm != hint.Digest) {
		return SourceExcerpt{}, errors.New("确认摘要不匹配当前待审变化")
	}
	request, cancel := context.WithDeadline(ctx, hint.Until)
	defer cancel()
	started := time.Now().UTC()
	if err = request.Err(); err != nil {
		return SourceExcerpt{}, err
	}
	if !started.Before(hint.Until) || started.Before(hint.CheckStartedAt) {
		return SourceExcerpt{}, errors.New("取材期限或观察时钟失效")
	}
	if read == nil {
		return SourceExcerpt{}, errors.New("公开信号读取不可用")
	}
	source := DiscoverySource{Kind: "signal", URL: hint.URL, Match: hint.Match}
	item, err := read(request, source)
	if err != nil {
		return SourceExcerpt{}, err
	}
	if err = request.Err(); err != nil {
		return SourceExcerpt{}, err
	}
	end := time.Now().UTC()
	if end.Before(started) || !end.Before(hint.Until) || item.ObservedAt.Before(started) || item.ObservedAt.After(end) || item.RecordID != "" {
		return SourceExcerpt{}, errors.New("取材回执时间或状态不可信")
	}
	e := item.Entry
	calculated, err := signalDigest(before.agent.Fingerprint(), e)
	if err != nil || item.Digest != hint.Digest || calculated != hint.Digest || e.Kind != "signal" || e.Source != hint.URL || !strings.HasPrefix(e.Text, hint.Match) || len(e.Text) > 512 || !utf8.ValidString(e.Text) || hasMemoryControl(e) {
		return SourceExcerpt{}, errors.New("当前摘录与已观察变化不一致，请重新核对")
	}
	// 与普通取材相同的资料校验，不保存这条临时记录。
	if _, _, err = personal.Add(nil, contract.CapabilityMemory, e, 0, end); err != nil {
		return SourceExcerpt{}, err
	}
	after, err := s.boundSignalSourceSnapshot(request, state, id, rev)
	if err != nil {
		return SourceExcerpt{}, err
	}
	if !reflect.DeepEqual(before.mandate, after.mandate) || !reflect.DeepEqual(before.original, after.original) || !reflect.DeepEqual(hint, after.hint) {
		return SourceExcerpt{}, errors.New("取材期间原绑定或委托发生变化")
	}
	if err = request.Err(); err != nil {
		return SourceExcerpt{}, err
	}
	if confirm == "" {
		return item, nil
	}
	source.MandateID, source.MandateRevision = id, rev
	saved, err := s.saveSourceObservation(request, state, source, before.agent, e, confirm)
	if err != nil {
		return SourceExcerpt{}, err
	}
	item.RecordID = saved.ID
	return item, nil
}
