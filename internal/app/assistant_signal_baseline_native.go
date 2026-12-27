package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeSignalBaselineRequest 仅选择当前待审变化后已确认的真实记录，不接受源地址或正文。
type NativeSignalBaselineRequest struct {
	MandateID    string `json:"mandate_id"`
	Revision     uint64 `json:"revision"`
	ChangeDigest string `json:"change_digest"`
	SignalID     string `json:"signal_id"`
}
type NativeSignalBaselineConfirmRequest struct {
	NativeSignalBaselineRequest
	BaseDigest   string `json:"base_digest"`
	ReviewDigest string `json:"review_digest"`
}
type NativeSignalBaselinePreview struct {
	MandateID              string    `json:"mandate_id"`
	Revision               uint64    `json:"revision"`
	ChangeDigest           string    `json:"change_digest"`
	SignalID               string    `json:"signal_id"`
	BaseDigest             string    `json:"base_digest"`
	ReviewDigest           string    `json:"review_digest"`
	Status                 string    `json:"status"`
	CheckStartedAt         time.Time `json:"check_started_at"`
	Until                  time.Time `json:"until"`
	SignalCreatedAt        time.Time `json:"signal_created_at"`
	SignalExpiresAt        time.Time `json:"signal_expires_at"`
	PreviousBaselineDigest string    `json:"previous_baseline_digest"`
	OriginalRecordID       string    `json:"original_record_id"`
	SourceURL              string    `json:"source_url"`
	Match                  string    `json:"match"`
	Excerpt                string    `json:"excerpt"`
	Checks                 int       `json:"checks"`
	ChecksPerformed        int       `json:"checks_performed"`
	NextAt                 time.Time `json:"next_at"`
	MandateUntil           time.Time `json:"mandate_until"`
}
type NativeSignalBaselineReceipt struct {
	MandateID    string                 `json:"mandate_id"`
	SignalID     string                 `json:"signal_id"`
	ChangeDigest string                 `json:"change_digest"`
	BaseRevision uint64                 `json:"base_revision"`
	NewRevision  uint64                 `json:"new_revision,omitempty"`
	BaseDigest   string                 `json:"base_digest"`
	ReviewDigest string                 `json:"review_digest"`
	Status       string                 `json:"status"`
	View         *NativeSignalTrackView `json:"view,omitempty"`
}

var errNativeSignalBaseline = errors.New("原委托修订、所选新信号或资料版本已变化，请重新核对")

func validNativeSignalBaseline(q NativeSignalBaselineRequest) bool {
	return validNativeTrackAction(q.MandateID, q.Revision) && contract.ValidEvidenceDigest(q.ChangeDigest) && decisionRecordID.MatchString(q.SignalID)
}

func makeNativeSignalBaselinePreview(m personal.Mandate, f personalFile, base string, q NativeSignalBaselineRequest, now time.Time) (NativeSignalBaselinePreview, error) {
	var out NativeSignalBaselinePreview
	if !validNativeSignalBaseline(q) || m.ID != q.MandateID || m.Revision != q.Revision || m.Validate() != nil || !contract.ValidEvidenceDigest(base) || base == q.ChangeDigest || !nativeSignalChangeCurrent(m, f, now) {
		return out, errNativeSignalBaseline
	}
	last := m.History[len(m.History)-1]
	if last.Digest != q.ChangeDigest || last.Signal != personal.SignalChanged || last.At.After(now) {
		return out, errNativeSignalBaseline
	}
	original, e := nativeBoundTrackRecord(f, m, now)
	if e != nil {
		return out, e
	}
	selected, e := nativeSignalBaselineCandidate(m, f, q.SignalID, now)
	if e != nil {
		return out, e
	}
	until := m.Spec.Until
	if original.Expires.Before(until) {
		until = *original.Expires
	}
	if selected.Expires.Before(until) {
		until = *selected.Expires
	}
	if !now.Before(until) {
		return out, errNativeSignalBaseline
	}
	previous := m.Spec.Signal.Baseline
	for _, h := range m.History[:len(m.History)-1] {
		if h.Signal == personal.SignalAccepted {
			previous = h.Digest
		}
	}
	if previous == q.ChangeDigest || !contract.ValidEvidenceDigest(previous) {
		return out, errNativeSignalBaseline
	}
	proof, e := canonicaljson.Fingerprint("yifold-native-signal-baseline-review-v1", struct {
		Request            NativeSignalBaselineRequest
		Base               string
		Mandate            personal.Mandate
		Original, Selected PersonalRecord
	}{q, base, m, original, selected})
	if e != nil {
		return out, e
	}
	return NativeSignalBaselinePreview{MandateID: m.ID, Revision: m.Revision, ChangeDigest: last.Digest, SignalID: selected.ID, BaseDigest: base, ReviewDigest: proof, Status: "reviewable", CheckStartedAt: last.At, Until: until, SignalCreatedAt: selected.Created, SignalExpiresAt: *selected.Expires, PreviousBaselineDigest: previous, OriginalRecordID: original.ID, SourceURL: original.Source, Match: original.Text[:m.Spec.Signal.MatchBytes], Excerpt: selected.Text, Checks: m.Spec.Checks, ChecksPerformed: len(m.History), NextAt: m.Next, MandateUntil: m.Spec.Until}, nil
}

// PreviewNativeSignalBaseline 只读核对用户选择的实际记录；不会联网、写入或产生决定。
func (Service) PreviewNativeSignalBaseline(ctx context.Context, state string, q NativeSignalBaselineRequest) (NativeSignalBaselinePreview, error) {
	var out NativeSignalBaselinePreview
	if !validNativeSignalBaseline(q) {
		return out, errNativeSignalBaseline
	}
	e := withNativeSignalBaselineSnapshot(ctx, state, q.MandateID, q.Revision, func(m personal.Mandate, f personalFile, base string, verify func() error, _ func(string) (personal.Mandate, error)) error {
		now := time.Now().UTC()
		p, e := makeNativeSignalBaselinePreview(m, f, base, q, now)
		if e != nil {
			return e
		}
		if e = verify(); e != nil {
			return e
		}
		end := time.Now().UTC()
		if end.Before(now) || !end.Before(p.Until) {
			return errNativeSignalBaseline
		}
		out = p
		return ctx.Err()
	})
	if e != nil {
		return NativeSignalBaselinePreview{}, e
	}
	return out, nil
}

// ConfirmNativeSignalBaseline 仅按原修订推进一次比较摘要；不延长期限、不增加检查次数、不执行任务。
func (Service) ConfirmNativeSignalBaseline(ctx context.Context, state string, q NativeSignalBaselineConfirmRequest) (NativeSignalBaselineReceipt, error) {
	var out NativeSignalBaselineReceipt
	if !validNativeSignalBaseline(q.NativeSignalBaselineRequest) || !contract.ValidEvidenceDigest(q.BaseDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.BaseDigest == q.ReviewDigest || q.BaseDigest == q.ChangeDigest || q.ReviewDigest == q.ChangeDigest {
		return out, errNativeSignalBaseline
	}
	unknown := NativeSignalBaselineReceipt{MandateID: q.MandateID, SignalID: q.SignalID, ChangeDigest: q.ChangeDigest, BaseRevision: q.Revision, BaseDigest: q.BaseDigest, ReviewDigest: q.ReviewDigest, Status: "unconfirmed"}
	attempted := false
	var applied personal.Mandate
	e := withNativeSignalBaselineSnapshot(ctx, state, q.MandateID, q.Revision, func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(string) (personal.Mandate, error)) error {
		started := time.Now().UTC()
		p, e := makeNativeSignalBaselinePreview(m, f, base, q.NativeSignalBaselineRequest, started)
		if e != nil {
			return e
		}
		if q.BaseDigest != p.BaseDigest || q.ReviewDigest != p.ReviewDigest {
			return errNativeSignalBaseline
		}
		if e = verify(); e != nil {
			return e
		}
		now := time.Now().UTC()
		if now.Before(started) || !now.Before(p.Until) {
			return errNativeSignalBaseline
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		attempted = true
		next, e := commit(q.SignalID)
		if e != nil {
			return e
		}
		expected := m
		expected.History = slices.Clone(m.History)
		if next.Updated.Before(now) || next.Updated.After(time.Now().UTC()) || !next.Updated.Before(p.Until) || expected.AcknowledgeSignal(q.Revision, q.ChangeDigest, next.Updated) != nil || !reflect.DeepEqual(expected, next) {
			return errNativeSignalBaseline
		}
		applied = next
		return nil
	})
	if e != nil {
		if attempted {
			return unknown, nil
		}
		return out, e
	}
	if !attempted || applied.ID != q.MandateID || applied.Revision != q.Revision+1 || ctx.Err() != nil {
		return unknown, nil
	}
	v, e := nativeTrackStatusView(state, applied, time.Now().UTC())
	if e != nil {
		return unknown, nil
	}
	out = unknown
	out.Status = "applied"
	out.NewRevision = applied.Revision
	out.View = &v
	return out, nil
}
