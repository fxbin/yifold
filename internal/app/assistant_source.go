// [INPUT]: 用户指定的公开地址或带来源的导出流、材料类别和定位词。
// [OUTPUT]: 有界摘录及确认摘要。再次取材一致后才保存到探索角色。
// [POS]: 摘录步骤不调用模型。后续探索须再次授权。复用个人记录的期限、撤回和独占锁。

package app

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// DiscoverySource 公开网络读取与本地导出输入互斥。导出内容不解析成文件路径。
type DiscoverySource struct {
	URL, Label, Kind, Match string
	MandateID               string
	MandateRevision         uint64
	Export                  io.Reader
}

// SourceExcerpt 的读取时间不参与确认摘要。重复确认不延长有效期。
type SourceExcerpt struct {
	ObservedAt time.Time     `json:"observed_at"`
	Entry      PersonalEntry `json:"entry"`
	Digest     string        `json:"digest"`
	RecordID   string        `json:"record_id,omitempty"`
}

// ReadDiscoverySource 从首个匹配位置提取单行。确认绑定角色、类型、出处及实际保存的文字。
func (service Service) ReadDiscoverySource(ctx context.Context, state string, s DiscoverySource, confirm string) (SourceExcerpt, error) {
	const excerptBytes = 512
	var result SourceExcerpt
	bad := errors.New("请选择 case、signal 或 counterexample，指定一个公开地址或带出处的导出流")
	switch s.Kind {
	case "case", "signal", "counterexample":
	default:
		return result, bad
	}
	// 只有带当前委托修订的确认才可把重复内容记为一次新观察。
	if s.MandateID != "" || s.MandateRevision != 0 {
		if s.MandateID == "" || s.MandateRevision == 0 || confirm == "" || s.Kind != "signal" || s.URL == "" || s.Export != nil || s.Label != "" {
			return result, bad
		}
		d, err := SelectAssistant("explorer", "")
		if err != nil {
			return result, err
		}
		rows, err := (PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityMemory}).All()
		if err != nil {
			return result, err
		}
		if _, err = service.sourceConfirmationAt(ctx, state, s, d, confirm, rows, time.Now()); err != nil {
			return result, err
		}
	}
	var raw []byte
	var err error
	origin := s.URL
	switch {
	case s.URL != "" && s.Export == nil && s.Label == "":
		if len(s.URL) > excerptBytes || string(contract.Redact([]byte(s.URL))) != s.URL {
			return result, bad
		}
		raw, err = tools.PublicSource(ctx, s.URL)
	case s.URL == "" && s.Export != nil && strings.TrimSpace(s.Label) != "":
		origin = "导出 · " + s.Label
		raw, err = io.ReadAll(io.LimitReader(s.Export, tools.WebFetchMaxBytes+1))
	default:
		return result, bad
	}
	if err != nil {
		return result, err
	}
	entry, err := discoverySourceEntry(raw, s.Kind, origin, s.Match)
	if err != nil {
		return result, err
	}
	agent, err := SelectAssistant("explorer", "")
	if err != nil {
		return result, err
	}
	result.ObservedAt = time.Now().UTC()
	result.Entry = entry
	result.Digest, err = signalDigest(agent.Fingerprint(), entry)
	if err != nil || confirm == "" {
		return result, err
	}
	if confirm != result.Digest {
		return SourceExcerpt{}, errors.New("摘录、类别或出处变化，请重新核对")
	}
	record, err := service.saveSourceObservation(ctx, state, s, agent, entry, confirm)
	if err != nil {
		return SourceExcerpt{}, err
	}
	result.RecordID = record.ID
	return result, nil
}

// sourceConfirmationAt 绑定原授权和本次观察，旧基准不作为新证据。
func (service Service) sourceConfirmationAt(ctx context.Context, state string, s DiscoverySource, agent contract.AgentDefinition, digest string, rows []PersonalRecord, now time.Time) (time.Time, error) {
	m, err := service.runMandate(ctx, MandateCommand{StateDir: state, ID: s.MandateID, Action: "status"}, func() time.Time { return now })
	if err != nil {
		return time.Time{}, err
	}
	if m.AgentDigest != agent.Fingerprint() || m.Revision != s.MandateRevision || m.Phase != personal.SignalReview || m.State != "active" || !now.Before(m.Spec.Until) || m.Spec.Signal == nil || m.History[len(m.History)-1].Digest != digest {
		return time.Time{}, errors.New("请核对当前委托修订及本次变化摘要")
	}
	b := m.Spec.Signal
	for _, r := range personal.Visible(rows, now, false) {
		if r.ID != b.RecordID || r.Kind != "signal" || r.Created.After(now) {
			continue
		}
		calculated, e := signalDigest(m.AgentDigest, r.Entry)
		if e == nil && calculated == b.Baseline && r.Source == s.URL && tools.ValidPublicSourceURL(r.Source) && !hasMemoryControl(r.Entry) && len(r.Text) >= b.MatchBytes && len(r.Text) <= 512 && utf8.ValidString(r.Text[:b.MatchBytes]) && r.Text[:b.MatchBytes] == s.Match {
			return m.History[len(m.History)-1].At, nil
		}
	}
	return time.Time{}, errSignalLost
}

// saveSourceObservation 仅保存已确认的限定摘录。相同变化重复确认不增加记录。
func (service Service) saveSourceObservation(ctx context.Context, state string, s DiscoverySource, agent contract.AgentDefinition, entry PersonalEntry, digest string) (PersonalRecord, error) {
	calculated, err := signalDigest(agent.Fingerprint(), entry)
	if err != nil || calculated != digest || (s.MandateID != "" && (entry.Kind != "signal" || entry.Source != s.URL || !strings.HasPrefix(entry.Text, s.Match))) {
		return PersonalRecord{}, errors.New("摘录、类别或出处变化，请重新核对")
	}
	scope := PersonalScope{StateDir: state, Agent: agent, Category: contract.CapabilityMemory}
	save := func() (PersonalRecord, error) {
		return scope.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
			if err := ctx.Err(); err != nil {
				return nil, PersonalRecord{}, err
			}
			now := time.Now()
			var since time.Time
			if s.MandateID != "" {
				var err error
				since, err = service.sourceConfirmationAt(ctx, state, s, agent, digest, rows, now)
				if err != nil {
					return nil, PersonalRecord{}, err
				}
			}
			for _, r := range rows {
				if r.Entry == entry && r.Expires != nil && now.Before(*r.Expires) && !r.Created.Before(since) && !r.Created.After(now) {
					return rows, r, nil
				}
			}
			return personal.Add(rows, scope.Category, entry, 0, now)
		})
	}
	if s.MandateID == "" {
		return save()
	}
	if !personal.ValidMandateID(s.MandateID) || s.MandateRevision == 0 {
		return PersonalRecord{}, errors.New("请核对当前委托修订")
	}
	// 同决策入口保持委托→个人资料的锁序；网络重新取材不占持久写锁。
	var record PersonalRecord
	err = withAssistantState(state, s.MandateID+".json", true, func(_ *os.Root) error {
		var err error
		record, err = save()
		return err
	})
	if err != nil {
		return PersonalRecord{}, err
	}
	return record, nil
}

// discoverySourceEntry 在公开读取与本地导出间共享精确的规范化/截取规则。
func discoverySourceEntry(raw []byte, kind, origin, match string) (PersonalEntry, error) {
	const excerptBytes = 512
	if len(raw) > tools.WebFetchMaxBytes || !utf8.Valid(raw) {
		return PersonalEntry{}, errors.New("仅接收不超过 256 KiB 的 UTF-8 导出")
	}
	normalized := strings.Join(strings.Fields(string(raw)), " ")
	start := strings.Index(normalized, match)
	if start < 0 || len(match) > excerptBytes || normalized == "" {
		return PersonalEntry{}, errors.New("没有找到匹配摘录")
	}
	normalized = normalized[start:]
	if len(normalized) > excerptBytes {
		n := excerptBytes
		for !utf8.RuneStart(normalized[n]) {
			n--
		}
		normalized = strings.TrimSpace(normalized[:n])
	}
	if strings.IndexFunc(normalized+origin, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) >= 0 {
		return PersonalEntry{}, errors.New("摘录或出处含控制符")
	}
	entry := PersonalEntry{Kind: kind, Source: origin, Text: normalized}
	if _, _, err := personal.Add(nil, contract.CapabilityMemory, entry, 0, time.Now()); err != nil {
		return PersonalEntry{}, err
	}
	return entry, nil
}
