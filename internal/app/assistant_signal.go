package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// SignalRequest 必须同时指定已确认的记录和本次明确授权的网址。
type SignalRequest struct {
	StateDir, Title, RecordID, URL, Match string
	Every, Duration                       time.Duration
	Checks                                int
}

func signalDigest(agent string, e PersonalEntry) (string, error) {
	return canonicaljson.Fingerprint("explorer-source-v1-"+agent, e)
}

var errSignalLost = errors.New("信号已变更、撤回或到期")

func signalRecord(state string, d contract.AgentDefinition, id string, now time.Time) (PersonalRecord, error) {
	scope := PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityMemory}
	rows, err := scope.listAt(now, false)
	if err != nil {
		return PersonalRecord{}, err
	}
	for _, r := range rows {
		if r.ID == id && r.Kind == "signal" && !now.Before(r.Created) && tools.ValidPublicSourceURL(r.Source) {
			return r, nil
		}
	}
	return PersonalRecord{}, errSignalLost
}

// TrackSignal 只登记委托，不联网。检查点只保存编号、摘要与定位前缀的字节数。
func (Service) TrackSignal(ctx context.Context, q SignalRequest) (MandateView, error) {
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		return MandateView{}, err
	}
	now := time.Now()
	r, err := signalRecord(q.StateDir, d, q.RecordID, now)
	if err != nil {
		return MandateView{}, err
	}
	if q.URL != r.Source || !strings.HasPrefix(r.Text, q.Match) || !utf8.ValidString(q.Match) || len(r.Text) > 512 || hasMemoryControl(r.Entry) {
		return MandateView{}, errors.New("网址或定位词与已保存信号不一致")
	}
	baseline, err := signalDigest(d.Fingerprint(), r.Entry)
	if err != nil {
		return MandateView{}, err
	}
	spec := AssistantMandateSpec{Title: q.Title, Every: q.Every, Checks: q.Checks, Until: now.Add(q.Duration), Signal: &personal.SignalBinding{RecordID: q.RecordID, Baseline: baseline, MatchBytes: len(q.Match)}}
	if spec.Until.After(*r.Expires) {
		return MandateView{}, errors.New("跟踪期限不能超过原信号的有效期")
	}
	m, err := personal.NewMandate(spec, d.Fingerprint(), now)
	if err != nil {
		return MandateView{}, errors.New("请核对标题、期限、至少 15 分钟的间隔和 1 至 512 次检查额度")
	}
	return storeMandate(ctx, q.StateDir, m)
}

type signalReader func(context.Context, DiscoverySource) (SourceExcerpt, error)

func (service Service) pollSignal(ctx context.Context, cmd MandateCommand, root *os.Root, m *personal.Mandate, now time.Time, clock func() time.Time) (MandateView, error) {
	if cmd.Workspace != "" {
		return MandateView{}, errors.New("公开信号不接受工作区")
	}
	d, err := SelectAssistant("explorer", "")
	if err != nil || d.Fingerprint() != m.AgentDigest {
		return MandateView{}, ErrConfigDrift
	}
	if err = m.BeginSignal(now); err != nil {
		return MandateView{}, err
	}
	name := m.ID + ".json"
	if err = saveCheckpoint(root, name, *m); err != nil {
		return MandateView{}, err
	}
	read := cmd.readSignal
	if read == nil {
		read = func(ctx context.Context, s DiscoverySource) (SourceExcerpt, error) {
			return service.ReadDiscoverySource(ctx, cmd.StateDir, s, "")
		}
	}
	result, item := compareSignal(ctx, cmd.StateDir, d, m, clock, read)
	if err = m.FinishSignal(result, item.Digest); err != nil {
		return MandateView{}, err
	}
	if err = saveCheckpoint(root, name, *m); err != nil {
		return MandateView{}, err
	}
	view := mandateView(*m, clock())
	view.Checked = true
	if result == personal.SignalChanged {
		view.Excerpt = &item
	}
	if context.Cause(ctx) == errWatchElapsed {
		return view, nil
	}
	return view, ctx.Err()
}

// 两次核对同一记录。读取期间若来源被撤回，丢弃响应，后续不得再次派发。
func compareSignal(ctx context.Context, state string, d contract.AgentDefinition, m *personal.Mandate, clock func() time.Time, read signalReader) (string, SourceExcerpt) {
	return compareSignalWithRecord(ctx, m, clock, read, func(now time.Time) (PersonalRecord, error) {
		return signalRecord(state, d, m.Spec.Signal.RecordID, now)
	})
}

// compareSignalWithRecord 让原生固定角色与旧 CLI 共用额度后的比较流程；记录边界由宿主装配。
func compareSignalWithRecord(ctx context.Context, m *personal.Mandate, clock func() time.Time, read signalReader, record func(time.Time) (PersonalRecord, error)) (string, SourceExcerpt) {
	b := m.Spec.Signal
	lost, unavailable := personal.SignalLost, personal.SignalUnavailable
	var empty SourceExcerpt
	r, err := record(clock())
	if errors.Is(err, errSignalLost) {
		return lost, empty
	}
	if err != nil {
		return unavailable, empty
	}
	digest, err := signalDigest(m.AgentDigest, r.Entry)
	if err != nil || digest != b.Baseline || len(r.Text) < b.MatchBytes || !utf8.ValidString(r.Text[:b.MatchBytes]) || hasMemoryControl(r.Entry) {
		return lost, empty
	}
	now := clock()
	if ctx.Err() != nil || now.Before(m.Updated) || !now.Before(m.Spec.Until) || !now.Before(*r.Expires) {
		return unavailable, empty
	}
	request, cancel := context.WithTimeout(ctx, m.Spec.Until.Sub(now))
	defer cancel()
	item, readErr := read(request, DiscoverySource{URL: r.Source, Match: r.Text[:b.MatchBytes], Kind: "signal"})
	now = clock()
	current, err := record(now)
	if errors.Is(err, errSignalLost) || err == nil && current.Entry != r.Entry {
		return lost, empty
	}
	if err != nil || readErr != nil || request.Err() != nil || now.Before(m.Updated) || !now.Before(m.Spec.Until) {
		return unavailable, empty
	}
	if m.History[len(m.History)-1].Digest == item.Digest {
		return personal.SignalSame, item
	}
	return personal.SignalChanged, item
}
