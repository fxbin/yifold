package app

import (
	"context"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const nativeMaxSignalRevision = uint64(1<<53 - 1)

func nativeBoundTrackRecord(f personalFile, m personal.Mandate, now time.Time) (PersonalRecord, error) {
	if f.Agent != m.AgentDigest || m.Spec.Signal == nil || !nativeTrackSourceCurrent(f, m, now) {
		return PersonalRecord{}, errSignalLost
	}
	r, ok := nativeFindMemory(f, m.Spec.Signal.RecordID)
	n := m.Spec.Signal.MatchBytes
	if !ok || n <= 0 || n > len(r.Text) || !nativePublicSourceURL(r.Source) || !nativeSourceText(r.Text, 512) || !nativeSourceText(r.Text[:n], 512) {
		return PersonalRecord{}, errSignalLost
	}
	return r, nil
}

func nativeLookupTrackRecord(state string, m personal.Mandate, now time.Time) (PersonalRecord, error) {
	_, seed, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil || seed.Agent != m.AgentDigest {
		return PersonalRecord{}, ErrConfigDrift
	}
	f, _, err := readNativePersonalFile(state, seed)
	if err != nil {
		return PersonalRecord{}, err
	}
	return nativeBoundTrackRecord(f, m, now)
}

func nativeSignalTickDue(m personal.Mandate, now time.Time) bool {
	if m.Revision >= nativeMaxSignalRevision || m.Phase(now) != "due" {
		return false
	}
	// 历史 pending 也是未知执行事实。原生入口不会重新派发该委托。
	for _, h := range m.History {
		if h.Signal == personal.SignalPending {
			return false
		}
	}
	return true
}
func nativeTrackStatusView(state string, m personal.Mandate, now time.Time) (NativeSignalTrackView, error) {
	v, e := nativeTrackView(m, now)
	if e != nil {
		return v, e
	}
	if m.Revision > nativeMaxSignalRevision {
		return NativeSignalTrackView{}, ErrStateCorrupt
	}
	allowed := false
	v.TickAllowed = &allowed
	if n := len(m.History); n > 0 {
		last := m.History[n-1]
		v.LastCheck = &NativeSignalTrackLastCheck{At: last.At, Result: last.Signal, Digest: last.Digest}
	}
	r, e := nativeLookupTrackRecord(state, m, now)
	if e == nil {
		v.SourceURL = r.Source
		v.Match = r.Text[:m.Spec.Signal.MatchBytes]
		allowed = nativeSignalTickDue(m, now)
	}
	return v, nil
}

func validNativeTrackAction(id string, revision uint64) bool {
	return personal.ValidMandateID(id) && revision > 0 && revision < nativeMaxSignalRevision
}
func applyNativeSignalAction(ctx context.Context, state, id string, revision uint64, action string, clock func() time.Time, run func(personal.Mandate, func(personal.Mandate) error, func() error) error) (NativeSignalTrackActionReceipt, error) {
	var receipt NativeSignalTrackActionReceipt
	if !validNativeTrackAction(id, revision) || clock == nil || run == nil {
		return receipt, errNativeTrackReview
	}
	attempted := false
	m, e := withNativeSignalMandateMutation(ctx, state, id, revision, func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
		if m.Revision != revision || m.ID != id || m.Spec.Signal == nil || !nativeSourceText(m.Spec.Title, 256) {
			return errNativeTrackReview
		}
		return run(m, func(next personal.Mandate) error { attempted = true; return save(next) }, verify)
	})
	uncertain := NativeSignalTrackActionReceipt{MandateID: id, Action: action, BaseRevision: revision, Status: "unconfirmed"}
	if e != nil {
		if attempted {
			return uncertain, nil
		}
		return receipt, e
	}
	if !attempted || m.ID != id || m.Revision != revision+1 {
		return uncertain, nil
	}
	v, e := nativeTrackStatusView(state, m, clock())
	if e != nil {
		return uncertain, nil
	}
	return NativeSignalTrackActionReceipt{MandateID: id, Action: action, BaseRevision: revision, NewRevision: m.Revision, Status: "applied", View: &v}, nil
}

// ControlNativeSignalTrack 只改变一个经用户确认的现有委托，不读取网页。
func (Service) ControlNativeSignalTrack(ctx context.Context, state string, q NativeSignalTrackControlRequest) (NativeSignalTrackActionReceipt, error) {
	return controlNativeSignalTrack(ctx, state, q, time.Now)
}
func controlNativeSignalTrack(ctx context.Context, state string, q NativeSignalTrackControlRequest, clock func() time.Time) (NativeSignalTrackActionReceipt, error) {
	switch q.Action {
	case "pause", "resume", "revoke":
	default:
		return NativeSignalTrackActionReceipt{}, errNativeTrackReview
	}
	return applyNativeSignalAction(ctx, state, q.MandateID, q.Revision, q.Action, clock, func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := m.Change(q.Action, q.Revision, clock()); e != nil {
			return e
		}
		return save(m)
	})
}

// CheckNativeSignalTrack 仅检查原记录和当前修订一次。持久化 pending 后才能发送公开读取。
func (Service) CheckNativeSignalTrack(ctx context.Context, state string, q NativeSignalTrackCheckRequest) (NativeSignalTrackActionReceipt, error) {
	return checkNativeSignalTrack(ctx, state, q, time.Now, tools.PublicSource)
}
func checkNativeSignalTrack(ctx context.Context, state string, q NativeSignalTrackCheckRequest, clock func() time.Time, read nativeSourceReader) (NativeSignalTrackActionReceipt, error) {
	if !q.AllowPublicRead || clock == nil || read == nil {
		return NativeSignalTrackActionReceipt{}, errNativeTrackReview
	}
	return applyNativeSignalAction(ctx, state, q.MandateID, q.Revision, "tick", clock, func(m personal.Mandate, save func(personal.Mandate) error, verify func() error) error {
		now := clock().UTC()
		if !nativeSignalTickDue(m, now) {
			return errNativeTrackReview
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		original, e := nativeLookupTrackRecord(state, m, now)
		if e != nil {
			return e
		}
		_, seed, e := nativePersonalMemoryScope(state, "explorer")
		if e != nil || seed.Agent != m.AgentDigest {
			return ErrConfigDrift
		}
		if e = m.BeginSignal(now); e != nil {
			return e
		}
		if e = save(m); e != nil {
			return e
		}
		if e = verify(); e != nil {
			return e
		}
		lookup := func(at time.Time) (PersonalRecord, error) {
			if e := verify(); e != nil {
				return PersonalRecord{}, e
			}
			r, e := nativeLookupTrackRecord(state, m, at)
			if e == nil && !reflect.DeepEqual(r, original) {
				return PersonalRecord{}, errSignalLost
			}
			return r, e
		}
		once := false
		sourceReader := func(call context.Context, s DiscoverySource) (SourceExcerpt, error) {
			var out SourceExcerpt
			if once || s.Kind != "signal" || s.URL != original.Source || s.Match != original.Text[:m.Spec.Signal.MatchBytes] {
				return out, errNativeTrackReview
			}
			once = true
			e := withNativeSourceSnapshot(state, seed, func(f personalFile, _ string) error {
				started := clock().UTC()
				r, e := nativeBoundTrackRecord(f, m, started)
				if e != nil || !reflect.DeepEqual(r, original) {
					return errSignalLost
				}
				if e = verify(); e != nil {
					return e
				}
				if e = call.Err(); e != nil {
					return e
				}
				if started.Before(m.Updated) || !started.Before(m.Spec.Until) {
					return errNativeTrackReview
				}
				raw, e := read(call, s.URL)
				if e != nil {
					return e
				}
				if e = call.Err(); e != nil {
					return e
				}
				entry, e := discoverySourceEntry(raw, s.Kind, s.URL, s.Match)
				if e != nil {
					return e
				}
				end := clock().UTC()
				if end.Before(started) || !end.Before(m.Spec.Until) {
					return errNativeTrackReview
				}
				digest, e := signalDigest(seed.Agent, entry)
				if e != nil {
					return e
				}
				out = SourceExcerpt{Entry: entry, Digest: digest, ObservedAt: end}
				return verify()
			})
			if e != nil {
				return SourceExcerpt{}, e
			}
			return out, nil
		}
		result, item := compareSignalWithRecord(ctx, &m, clock, sourceReader, lookup)
		// Root/checkpoint 被替换、取消或无法确认时保留 pending，不尝试覆盖。
		if e = verify(); e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = m.FinishSignal(result, item.Digest); e != nil {
			return e
		}
		return save(m)
	})
}
