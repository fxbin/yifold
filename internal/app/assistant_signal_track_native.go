package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

var errNativeTrackReview = errors.New("跟踪候选、期限或原信号已变化，请重新核对")

func nativeTrackView(m personal.Mandate, now time.Time) (NativeSignalTrackView, error) {
	if m.Validate() != nil || m.Spec.Signal == nil || !nativeSourceText(m.Spec.Title, 256) {
		return NativeSignalTrackView{}, errNativeTrackReview
	}
	n := len(m.History)
	return NativeSignalTrackView{MandateID: m.ID, Status: "created", State: m.State, Phase: m.Phase(now), Revision: m.Revision, Title: m.Spec.Title, RecordID: m.Spec.Signal.RecordID, IntervalNS: int64(m.Spec.Every), Checks: m.Spec.Checks, ChecksPerformed: &n, CreatedAt: &m.Created, Until: &m.Spec.Until, NextAt: &m.Next}, nil
}
func nativeTrackShape(q NativeSignalTrackRequest) bool {
	return contract.ValidEvidenceDigest(q.BaseDigest) && len(q.RecordID) <= 128 && q.RecordID != "" && nativeSourceText(q.Title, 256) && nativeSourceText(q.Match, 512) && q.EveryMinutes >= 15 && q.EveryMinutes <= 43200 && q.DurationHours >= 1 && q.DurationHours <= 2160 && q.Checks >= 1 && q.Checks <= personal.MaxChecks
}

type preparedNativeTrack struct {
	mandate personal.Mandate
	record  PersonalRecord
	preview NativeSignalTrackPreview
}

func prepareNativeSignalTrack(ctx context.Context, state string, q NativeSignalTrackRequest, id string, created, now time.Time) (preparedNativeTrack, error) {
	var out preparedNativeTrack
	if e := ctx.Err(); e != nil {
		return out, e
	}
	if !nativeTrackShape(q) || created.IsZero() || created.After(now) || id != "" && !personal.ValidMandateID(id) {
		return out, errNativeTrackReview
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return out, e
	}
	f, base, e := readNativePersonalFile(state, seed)
	if e != nil || base != q.BaseDigest {
		return out, errNativeTrackReview
	}
	r, ok := nativeFindMemory(f, q.RecordID)
	if !ok || r.Kind != "signal" || nativeMemoryState(r, now) != "active" || !nativeMemoryDisplayable(r) || !nativePublicSourceURL(r.Source) || !nativeSourceText(r.Text, 512) || !strings.HasPrefix(r.Text, q.Match) || created.Before(r.Created) {
		return out, errNativeTrackReview
	}
	until := created.Add(time.Duration(q.DurationHours) * time.Hour).UTC()
	if until.After(*r.Expires) {
		return out, errNativeTrackReview
	}
	valid := created.Add(5 * time.Minute).UTC()
	if until.Before(valid) {
		valid = until
	}
	if !now.Before(valid) {
		return out, errNativeTrackReview
	}
	baseline, e := signalDigest(seed.Agent, r.Entry)
	if e != nil {
		return out, e
	}
	spec := personal.MandateSpec{Title: q.Title, Every: time.Duration(q.EveryMinutes) * time.Minute, Until: until, Checks: q.Checks, Signal: &personal.SignalBinding{RecordID: r.ID, Baseline: baseline, MatchBytes: len(q.Match)}}
	m, e := personal.NewMandate(spec, seed.Agent, created)
	if e != nil {
		return out, errNativeTrackReview
	}
	if id != "" {
		m.ID = id
		if m.Validate() != nil {
			return out, errNativeTrackReview
		}
	}
	p := NativeSignalTrackPreview{Status: "reviewable", BaseDigest: base, RecordID: r.ID, Title: q.Title, URL: r.Source, Match: q.Match, EveryMinutes: q.EveryMinutes, DurationHours: q.DurationHours, Checks: q.Checks, MandateID: m.ID, CreatedAt: &m.Created, Until: &until, ValidUntil: &valid}
	p.ReviewDigest, e = canonicaljson.Fingerprint("yifold-native-signal-track-review-v1", struct {
		Role      string
		Original  PersonalRecord
		Candidate NativeSignalTrackPreview
	}{seed.Agent, r, p})
	if e != nil {
		return out, e
	}
	return preparedNativeTrack{mandate: m, record: r, preview: p}, nil
}

// PreviewNativeSignalTrack 只核对原探索记录、绝对期限和精确候选；不取材、不登记、不启动检查。
func (Service) PreviewNativeSignalTrack(ctx context.Context, state string, q NativeSignalTrackRequest) (NativeSignalTrackPreview, error) {
	var none NativeSignalTrackPreview
	now := time.Now().UTC()
	prepared, e := prepareNativeSignalTrack(ctx, state, q, "", now, now)
	if e != nil {
		return none, e
	}
	existing, ok, e := findNativeSignalTrack(ctx, state, prepared.mandate, now)
	if e != nil {
		return none, e
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return none, e
	}
	_, base, e := readNativePersonalFile(state, seed)
	if e != nil || base != q.BaseDigest {
		return none, errNativeTrackReview
	}
	if e = ctx.Err(); e != nil {
		return none, e
	}
	current := time.Now().UTC()
	if current.Before(now) || !current.Before(*prepared.preview.ValidUntil) || !current.Before(*prepared.record.Expires) {
		return none, errNativeTrackReview
	}
	if ok {
		v, e := nativeTrackStatusView(state, existing, current)
		if e != nil {
			return none, e
		}
		return NativeSignalTrackPreview{Status: "existing", BaseDigest: base, Existing: &v}, nil
	}
	return prepared.preview, nil
}

// ConfirmNativeSignalTrack 只认预览的原始编号和绝对期限；不会自动派发网络检查。
func (Service) ConfirmNativeSignalTrack(ctx context.Context, state string, q NativeSignalTrackConfirmRequest) (NativeSignalTrackView, error) {
	var out NativeSignalTrackView
	if !personal.ValidMandateID(q.MandateID) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.ReviewDigest == q.BaseDigest || q.Until.IsZero() || q.ValidUntil.IsZero() {
		return out, errNativeTrackReview
	}
	prepared, e := prepareNativeSignalTrack(ctx, state, q.NativeSignalTrackRequest, q.MandateID, q.CreatedAt.UTC(), time.Now().UTC())
	if e != nil {
		return out, e
	}
	p := prepared.preview
	if !q.Until.Equal(*p.Until) || !q.ValidUntil.Equal(*p.ValidUntil) || p.ReviewDigest != q.ReviewDigest {
		return out, errNativeTrackReview
	}
	m, e := claimNativeSignalTrack(ctx, state, q.BaseDigest, prepared.mandate, *p.ValidUntil)
	if e != nil {
		return out, errors.New("跟踪登记未核对；请按原委托编号冷读，不要自动重试")
	}
	if m.ID != q.MandateID {
		return out, errNativeTrackReview
	}
	return nativeTrackStatusView(state, m, time.Now().UTC())
}

// ReadNativeSignalTrackStatus 只读取明确的委托编号；未核实不同于确实不存在。
func (Service) ReadNativeSignalTrackStatus(ctx context.Context, state, id string) (NativeSignalTrackView, error) {
	if !personal.ValidMandateID(id) {
		return NativeSignalTrackView{}, errNativeTrackReview
	}
	if e := ctx.Err(); e != nil {
		return NativeSignalTrackView{}, e
	}
	unknown := NativeSignalTrackView{MandateID: id, Status: "unconfirmed"}
	m, ok, e := readNativeSignalTrack(ctx, state, id)
	if ce := ctx.Err(); ce != nil {
		return NativeSignalTrackView{}, ce
	}
	if e != nil {
		return unknown, nil
	}
	if !ok {
		return NativeSignalTrackView{MandateID: id, Status: "not_found"}, nil
	}
	if m.ID != id {
		return unknown, nil
	}
	view, e := nativeTrackStatusView(state, m, time.Now().UTC())
	if e != nil {
		return unknown, nil
	}
	// 来源只读投影过程中若委托改变，不把旧修订显示成当前可操作状态。
	latest, found, e := readNativeSignalTrack(ctx, state, id)
	if err := ctx.Err(); err != nil {
		return NativeSignalTrackView{}, err
	}
	if e != nil || !found || !reflect.DeepEqual(latest, m) {
		return unknown, nil
	}
	return view, nil
}
