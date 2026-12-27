package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// NativeSignalChangeSourceRequest 仅允许读取现有待审变化的原绑定，不能替换地址、定位词或摘要。
type NativeSignalChangeSourceRequest struct {
	MandateID       string `json:"mandate_id"`
	Revision        uint64 `json:"revision"`
	ChangeDigest    string `json:"change_digest"`
	AllowPublicRead bool   `json:"allow_public_read"`
}
type NativeSignalChangeSourceConfirmRequest struct {
	NativeSignalChangeSourceRequest
	BaseDigest   string `json:"base_digest"`
	ReviewDigest string `json:"review_digest"`
}
type NativeSignalChangeSourcePreview struct {
	MandateID      string     `json:"mandate_id"`
	Revision       uint64     `json:"revision"`
	ChangeDigest   string     `json:"change_digest"`
	BaseDigest     string     `json:"base_digest"`
	URL            string     `json:"url"`
	Match          string     `json:"match"`
	Excerpt        string     `json:"excerpt"`
	ObservedAt     *time.Time `json:"observed_at,omitempty"`
	CreatedAt      *time.Time `json:"created_at,omitempty"`
	CheckStartedAt time.Time  `json:"check_started_at"`
	Until          time.Time  `json:"until"`
	Status         string     `json:"status"`
	ReviewDigest   string     `json:"review_digest,omitempty"`
	RecordID       string     `json:"record_id,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
}
type NativeSignalChangeSourceReceipt struct {
	MandateID    string    `json:"mandate_id"`
	Revision     uint64    `json:"revision"`
	ChangeDigest string    `json:"change_digest"`
	BaseDigest   string    `json:"base_digest"`
	NewDigest    string    `json:"new_digest"`
	ReviewDigest string    `json:"review_digest"`
	RecordID     string    `json:"record_id"`
	ObservedAt   time.Time `json:"observed_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	State        string    `json:"state"`
}

var errNativeChangeSource = errors.New("原待审变化、资料版本或核对摘要不一致，请重新核对")
var errNativeChangeUnconfirmed = errors.New("摘录保存结果尚未核实，请冷读原候选，不要自动重复确认")

func validNativeSignalChangeSource(q NativeSignalChangeSourceRequest) bool {
	return personal.ValidMandateID(q.MandateID) && q.Revision > 0 && q.Revision <= nativeMaxSignalRevision && contract.ValidEvidenceDigest(q.ChangeDigest) && q.AllowPublicRead
}

func nativeSignalChangeProof(m personal.Mandate, base string, original PersonalRecord, q NativeSignalChangeSourceRequest) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-signal-change-source-review-v1", struct {
		Request     NativeSignalChangeSourceRequest
		Base, Agent string
		Original    PersonalRecord
		Change      personal.Check
		Until       time.Time
	}{q, base, m.AgentDigest, original, m.History[len(m.History)-1], m.Spec.Until})
}

func nativeSignalChangeExistingByDigest(f personalFile, m personal.Mandate, original PersonalRecord, now time.Time) (*PersonalRecord, error) {
	var found *PersonalRecord
	for i := range f.Records {
		r := &f.Records[i]
		if r.Kind != "signal" || nativeMemoryState(*r, now) != "active" || !nativeMemoryDisplayable(*r) || !nativeSourceText(r.Text, 512) || !signalReviewMatchesChange(m, original, *r) {
			continue
		}
		if found != nil {
			return nil, errNativeChangeSource
		}
		found = r
	}
	return found, nil
}

// PreviewNativeSignalChangeSource 优先复用本机已确认的同次新信号；否则仅读取公开来源一次。
func (Service) PreviewNativeSignalChangeSource(ctx context.Context, state string, q NativeSignalChangeSourceRequest) (NativeSignalChangeSourcePreview, error) {
	return previewNativeSignalChangeSource(ctx, state, q, tools.PublicSource)
}
func previewNativeSignalChangeSource(ctx context.Context, state string, q NativeSignalChangeSourceRequest, read nativeSourceReader) (NativeSignalChangeSourcePreview, error) {
	p, _, err := nativeSignalChangeSource(ctx, state, q, nil, read)
	return p, err
}

// ConfirmNativeSignalChangeSource 核对原摘要和版本后重新读取，结果相同才保存。不会确认比较基准或执行决定。
func (Service) ConfirmNativeSignalChangeSource(ctx context.Context, state string, q NativeSignalChangeSourceConfirmRequest) (NativeSignalChangeSourceReceipt, error) {
	return confirmNativeSignalChangeSource(ctx, state, q, tools.PublicSource)
}
func confirmNativeSignalChangeSource(ctx context.Context, state string, q NativeSignalChangeSourceConfirmRequest, read nativeSourceReader) (NativeSignalChangeSourceReceipt, error) {
	_, receipt, err := nativeSignalChangeSource(ctx, state, q.NativeSignalChangeSourceRequest, &q, read)
	return receipt, err
}

func nativeSignalChangeSource(ctx context.Context, state string, q NativeSignalChangeSourceRequest, confirmation *NativeSignalChangeSourceConfirmRequest, read nativeSourceReader) (NativeSignalChangeSourcePreview, NativeSignalChangeSourceReceipt, error) {
	var p NativeSignalChangeSourcePreview
	var receipt NativeSignalChangeSourceReceipt
	if err := ctx.Err(); err != nil {
		return p, receipt, err
	}
	if !validNativeSignalChangeSource(q) || read == nil {
		return p, receipt, errNativeChangeSource
	}
	if c := confirmation; c != nil && (!contract.ValidEvidenceDigest(c.BaseDigest) || !contract.ValidEvidenceDigest(c.ReviewDigest) || c.BaseDigest == q.ChangeDigest || c.ReviewDigest == c.BaseDigest || c.ReviewDigest == q.ChangeDigest) {
		return p, receipt, errNativeChangeSource
	}
	attempted := false
	err := withNativeSignalChangeSnapshot(ctx, state, q.MandateID, q.Revision, func(m personal.Mandate, f personalFile, base string, verify func() error, commit func(PersonalEntry) (personalFile, PersonalRecord, string, error)) error {
		now := time.Now().UTC()
		if m.ID != q.MandateID || m.Revision != q.Revision || m.State != "active" || m.Phase(now) != personal.SignalReview || !now.Before(m.Spec.Until) || m.Validate() != nil || m.Spec.Signal == nil || len(m.History) == 0 || f.Agent != m.AgentDigest {
			return errNativeChangeSource
		}
		last := m.History[len(m.History)-1]
		if last.Signal != personal.SignalChanged || last.Digest != q.ChangeDigest || last.At.After(now) || !contract.ValidEvidenceDigest(base) || base == q.ChangeDigest {
			return errNativeChangeSource
		}
		original, err := nativeBoundTrackRecord(f, m, now)
		if err != nil {
			return err
		}
		match := original.Text[:m.Spec.Signal.MatchBytes]
		until := m.Spec.Until
		if original.Expires.Before(until) {
			until = *original.Expires
		}
		if !now.Before(until) {
			return errNativeChangeSource
		}
		proof, err := nativeSignalChangeProof(m, base, original, q)
		if err != nil {
			return err
		}
		if c := confirmation; c != nil && (c.BaseDigest != base || c.ReviewDigest != proof) {
			return errNativeChangeSource
		}
		if err = verify(); err != nil {
			return err
		}
		existing, err := nativeSignalChangeExistingByDigest(f, m, original, now)
		if err != nil {
			return err
		}
		p = NativeSignalChangeSourcePreview{MandateID: m.ID, Revision: m.Revision, ChangeDigest: last.Digest, BaseDigest: base, URL: original.Source, Match: match, CheckStartedAt: last.At, Until: until, Status: "reviewable"}
		if existing != nil {
			if confirmation != nil {
				return errNativeChangeSource
			}
			p.Status = "existing"
			p.RecordID = existing.ID
			p.ExpiresAt = existing.Expires
			p.CreatedAt = &existing.Created
			p.Excerpt = existing.Text
			if err = verify(); err != nil {
				return err
			}
			if end := time.Now().UTC(); end.Before(now) || !end.Before(until) || !end.Before(*existing.Expires) {
				return errNativeChangeSource
			}
			return ctx.Err()
		}
		if len(f.Records) >= personal.MaxRecords {
			return errors.New("资料已达上限，请先撤回旧资料")
		}
		request, cancel := context.WithDeadline(ctx, until)
		defer cancel()
		if err = verify(); err != nil {
			return err
		}
		started := time.Now().UTC()
		if err = request.Err(); err != nil {
			return err
		}
		if started.Before(now) || !started.Before(until) {
			return errNativeChangeSource
		}
		raw, err := read(request, original.Source)
		if err != nil {
			return errors.New("公开来源未能读取")
		}
		if err = request.Err(); err != nil {
			return err
		}
		entry, err := discoverySourceEntry(raw, "signal", original.Source, match)
		if err != nil {
			return err
		}
		digest, err := signalDigest(m.AgentDigest, entry)
		if err != nil || digest != last.Digest {
			return errNativeChangeSource
		}
		observed := time.Now().UTC()
		if observed.Before(started) || !observed.Before(until) || observed.Before(last.At) {
			return errNativeChangeSource
		}
		if err = verify(); err != nil {
			return err
		}
		if err = request.Err(); err != nil {
			return err
		}
		if time.Now().UTC().Before(observed) || !time.Now().UTC().Before(until) {
			return errNativeChangeSource
		}
		p.Excerpt = entry.Text
		p.ObservedAt = &observed
		p.ReviewDigest = proof
		if confirmation == nil {
			return nil
		}
		attempted = true
		actual, record, newBase, err := commit(entry)
		if err != nil {
			return err
		}
		saved, ok := nativeFindMemory(actual, record.ID)
		if !ok || record.ID == original.ID || record.Expires == nil || !reflect.DeepEqual(saved, record) || !reflect.DeepEqual(record.Entry, entry) || record.Created.Before(last.At) || record.Created.Before(observed) || record.Expires.Sub(record.Created) != personal.DefaultTTL || newBase == base || !contract.ValidEvidenceDigest(newBase) {
			return errNativeChangeUnconfirmed
		}
		receipt = NativeSignalChangeSourceReceipt{MandateID: m.ID, Revision: m.Revision, ChangeDigest: last.Digest, BaseDigest: base, NewDigest: newBase, ReviewDigest: proof, RecordID: record.ID, ObservedAt: observed, ExpiresAt: *record.Expires, State: "applied"}
		return nil
	})
	if err != nil {
		if attempted {
			err = errNativeChangeUnconfirmed
		}
		return NativeSignalChangeSourcePreview{}, NativeSignalChangeSourceReceipt{}, err
	}
	if err = ctx.Err(); err != nil {
		if attempted {
			err = errNativeChangeUnconfirmed
		}
		return NativeSignalChangeSourcePreview{}, NativeSignalChangeSourceReceipt{}, err
	}
	return p, receipt, nil
}
