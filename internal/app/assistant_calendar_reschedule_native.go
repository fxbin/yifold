// [INPUT]: 固定本机组织角色原日程、完整身份和两个明确指定的绝对新时间。
// [OUTPUT]: 同一分区版本下的原日程取消与新日程写入，或两原编号冷读。
// [POS]: 不改变通用资料格式，不进行外部日历同步、提醒、任务或模型调用。
package app

import (
	"context"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type NativeCalendarRescheduleRequest struct {
	BaseDigest     string `json:"base_digest"`
	RecordID       string `json:"record_id"`
	IdentityDigest string `json:"identity_digest"`
	StartAt        string `json:"start_at"`
	EndAt          string `json:"end_at"`
}

type NativeCalendarReschedulePreview struct {
	BaseDigest    string             `json:"base_digest"`
	RecordID      string             `json:"record_id"`
	ReplacementID string             `json:"replacement_id"`
	Status        string             `json:"status"`
	ReviewedAt    time.Time          `json:"reviewed_at"`
	ValidUntil    time.Time          `json:"valid_until"`
	ReviewDigest  string             `json:"review_digest"`
	Record        NativeCalendarItem `json:"record"`
	Candidate     NativeCalendarItem `json:"candidate"`
}

type NativeCalendarRescheduleConfirmRequest struct {
	NativeCalendarRescheduleRequest
	ReplacementID      string    `json:"replacement_id"`
	ReviewedAt         time.Time `json:"reviewed_at"`
	ValidUntil         time.Time `json:"valid_until"`
	ReviewDigest       string    `json:"review_digest"`
	AllowLocalCalendar bool      `json:"allow_local_calendar"`
}

type NativeCalendarRescheduleReceipt struct {
	Action        string              `json:"action"`
	RecordID      string              `json:"record_id"`
	ReplacementID string              `json:"replacement_id"`
	BaseDigest    string              `json:"base_digest"`
	ReviewDigest  string              `json:"review_digest"`
	Status        string              `json:"status"`
	NewDigest     string              `json:"new_digest,omitempty"`
	Record        *NativeCalendarItem `json:"record,omitempty"`
	Replacement   *NativeCalendarItem `json:"replacement,omitempty"`
}

type NativeCalendarRescheduleStatusRequest struct {
	RecordID      string `json:"record_id"`
	ReplacementID string `json:"replacement_id"`
}

type NativeCalendarRescheduleStatusView struct {
	RecordID      string              `json:"record_id"`
	ReplacementID string              `json:"replacement_id"`
	Status        string              `json:"status"`
	BaseDigest    string              `json:"base_digest,omitempty"`
	Record        *NativeCalendarItem `json:"record,omitempty"`
	Replacement   *NativeCalendarItem `json:"replacement,omitempty"`
}

func nativeCalendarRescheduleTimes(q NativeCalendarRescheduleRequest) (time.Time, time.Time, error) {
	if !contract.ValidEvidenceDigest(q.BaseDigest) || !contract.ValidEvidenceDigest(q.IdentityDigest) || !decisionRecordID.MatchString(q.RecordID) {
		return time.Time{}, time.Time{}, errNativeCalendarReview
	}
	a, e := parseNativeCalendarTime(q.StartAt)
	if e != nil {
		return time.Time{}, time.Time{}, errNativeCalendarReview
	}
	b, e := parseNativeCalendarTime(q.EndAt)
	if e != nil || !b.After(a) {
		return time.Time{}, time.Time{}, errNativeCalendarReview
	}
	return a, b, nil
}

func validNativeCalendarReschedulePair(record, replacement string) bool {
	return record != replacement && decisionRecordID.MatchString(record) && decisionRecordID.MatchString(replacement)
}

func prepareNativeCalendarReschedule(f personalFile, base string, q NativeCalendarRescheduleRequest, replacementID string, reviewed, now time.Time) (NativeCalendarReschedulePreview, PersonalRecord, PersonalRecord, error) {
	fail := func() (NativeCalendarReschedulePreview, PersonalRecord, PersonalRecord, error) {
		return NativeCalendarReschedulePreview{}, PersonalRecord{}, PersonalRecord{}, errNativeCalendarReview
	}
	a, b, e := nativeCalendarRescheduleTimes(q)
	if e != nil || q.BaseDigest != base || !validNativeCalendarReschedulePair(q.RecordID, replacementID) || !nativeCalendarProjectionValid(f) {
		return fail()
	}
	until, e := nativeTodoWindow(reviewed, now)
	old, ok := nativeFindMemory(f, q.RecordID)
	if e != nil || !ok || old.Closed != nil || reviewed.Before(old.Created) || !nativeSourceText(old.Text, 1024) || old.At.Equal(a) && old.Until.Equal(b) {
		return fail()
	}
	prior := nativeCalendarItem(old, f.Records, now)
	if prior.IdentityDigest != q.IdentityDigest || !prior.Displayable || !prior.CanCancel {
		return fail()
	}
	candidate := PersonalRecord{ID: replacementID, Category: contract.CapabilityCalendar, Entry: PersonalEntry{Text: old.Text, At: &a, Until: &b}, Created: reviewed.UTC()}
	// 只在内存计算改期后的冲突和完整分区，绝不预先写取消。
	rows, _, saved, e := nativeCalendarRescheduleTransition(f, old, candidate, now)
	if e != nil || !reflect.DeepEqual(saved, candidate) {
		return fail()
	}
	item := nativeCalendarItem(saved, rows, now)
	if !contract.ValidEvidenceDigest(item.IdentityDigest) || !item.Displayable || !item.CanCancel {
		return fail()
	}
	proof, e := canonicaljson.Fingerprint("yifold-native-calendar-reschedule-v1", struct {
		Agent, Base                        string
		Old, Replacement                   PersonalRecord
		OldConflicts, ReplacementConflicts []string
		Reviewed, Until                    time.Time
	}{f.Agent, base, old, candidate, prior.Conflicts, item.Conflicts, reviewed.UTC(), until.UTC()})
	if e != nil || !validNativeTodoConfirmation(base, proof) {
		return fail()
	}
	return NativeCalendarReschedulePreview{BaseDigest: base, RecordID: old.ID, ReplacementID: candidate.ID, Status: "reviewable", ReviewedAt: reviewed.UTC(), ValidUntil: until.UTC(), ReviewDigest: proof, Record: prior, Candidate: item}, old, candidate, nil
}

func (s Service) PreviewNativeCalendarReschedule(ctx context.Context, state string, q NativeCalendarRescheduleRequest) (NativeCalendarReschedulePreview, error) {
	return s.previewNativeCalendarReschedule(ctx, state, q, time.Now)
}

func (Service) previewNativeCalendarReschedule(ctx context.Context, state string, q NativeCalendarRescheduleRequest, clock func() time.Time) (NativeCalendarReschedulePreview, error) {
	if _, _, e := nativeCalendarRescheduleTimes(q); e != nil || clock == nil {
		return NativeCalendarReschedulePreview{}, errNativeCalendarReview
	}
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		return NativeCalendarReschedulePreview{}, e
	}
	now := clock().UTC()
	p, _, _, e := prepareNativeCalendarReschedule(f, base, q, domain.NewID("item"), now, now)
	return p, e
}

func (s Service) ConfirmNativeCalendarReschedule(ctx context.Context, state string, q NativeCalendarRescheduleConfirmRequest) (NativeCalendarRescheduleReceipt, error) {
	return s.confirmNativeCalendarReschedule(ctx, state, q, time.Now)
}

func (Service) confirmNativeCalendarReschedule(ctx context.Context, state string, q NativeCalendarRescheduleConfirmRequest, clock func() time.Time) (NativeCalendarRescheduleReceipt, error) {
	if _, _, e := nativeCalendarRescheduleTimes(q.NativeCalendarRescheduleRequest); e != nil || clock == nil || !q.AllowLocalCalendar || !validNativeTodoConfirmation(q.BaseDigest, q.ReviewDigest) || !validNativeCalendarReschedulePair(q.RecordID, q.ReplacementID) {
		return NativeCalendarRescheduleReceipt{}, errNativeCalendarReview
	}
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		return NativeCalendarRescheduleReceipt{}, e
	}
	if e = ctx.Err(); e != nil {
		return NativeCalendarRescheduleReceipt{}, e
	}
	var last time.Time
	regressed := false
	tracked := func() time.Time {
		now := clock().UTC()
		if now.IsZero() || !last.IsZero() && now.Before(last) {
			regressed = true
		}
		if regressed {
			return time.Time{}
		}
		last = now
		return now
	}
	prepare := func(now time.Time) (PersonalRecord, PersonalRecord, error) {
		p, old, next, e := prepareNativeCalendarReschedule(f, base, q.NativeCalendarRescheduleRequest, q.ReplacementID, q.ReviewedAt.UTC(), now)
		if e != nil || p.Status != "reviewable" || p.ReviewDigest != q.ReviewDigest || !p.ValidUntil.Equal(q.ValidUntil) {
			return PersonalRecord{}, PersonalRecord{}, errNativeCalendarReview
		}
		return old, next, nil
	}
	old, replacement, e := prepare(tracked())
	if e != nil {
		return NativeCalendarRescheduleReceipt{}, e
	}
	verify := func(at time.Time) error {
		if ce := ctx.Err(); ce != nil {
			return ce
		}
		a, b, e := prepare(at.UTC())
		if e != nil || !reflect.DeepEqual(a, old) || !reflect.DeepEqual(b, replacement) {
			return errNativeCalendarReview
		}
		return nil
	}
	unknown := NativeCalendarRescheduleReceipt{Action: "reschedule", RecordID: q.RecordID, ReplacementID: q.ReplacementID, BaseDigest: base, ReviewDigest: q.ReviewDigest, Status: "unconfirmed"}
	cold, closed, saved, newBase, e := applyNativeCalendarReschedule(ctx, state, base, old, replacement, q.ReviewedAt.UTC(), q.ValidUntil.UTC(), tracked, verify)
	if e != nil || regressed || ctx.Err() != nil || !contract.ValidEvidenceDigest(newBase) || newBase == base || newBase == q.ReviewDigest || !nativeCalendarProjectionValid(cold) || closed.Closed == nil || closed.Closed.Before(q.ReviewedAt) || !closed.Closed.Before(q.ValidUntil) {
		return unknown, nil
	}
	want := old
	want.Closed = closed.Closed
	actualOld, oldOK := nativeFindMemory(cold, q.RecordID)
	actualNew, newOK := nativeFindMemory(cold, q.ReplacementID)
	if !oldOK || !newOK || !reflect.DeepEqual(closed, want) || !reflect.DeepEqual(saved, replacement) || !reflect.DeepEqual(actualOld, closed) || !reflect.DeepEqual(actualNew, saved) {
		return unknown, nil
	}
	a, b := nativeCalendarItem(closed, cold.Records, last), nativeCalendarItem(saved, cold.Records, last)
	if a.IdentityDigest != q.IdentityDigest || !contract.ValidEvidenceDigest(b.IdentityDigest) || !a.Displayable || !b.Displayable || a.State != "cancelled" || b.State != "open" || !b.CanCancel {
		return unknown, nil
	}
	out := unknown
	out.Status, out.NewDigest, out.Record, out.Replacement = "applied", newBase, &a, &b
	return out, nil
}

// ReadNativeCalendarRescheduleStatus 只读取同一份已核对的当前分区。
// 两编号相互关联的历史原因不能由当前记录证明，不推断是否执行过先前确认。
func (Service) ReadNativeCalendarRescheduleStatus(ctx context.Context, state string, q NativeCalendarRescheduleStatusRequest) (NativeCalendarRescheduleStatusView, error) {
	if !validNativeCalendarReschedulePair(q.RecordID, q.ReplacementID) {
		return NativeCalendarRescheduleStatusView{}, errNativeCalendarReview
	}
	unknown := NativeCalendarRescheduleStatusView{RecordID: q.RecordID, ReplacementID: q.ReplacementID, Status: "unconfirmed"}
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if ce := ctx.Err(); ce != nil {
		return unknown, ce
	}
	if e != nil {
		return unknown, nil
	}
	out := unknown
	now := time.Now().UTC()
	for i, id := range []string{q.RecordID, q.ReplacementID} {
		r, ok := nativeFindMemory(f, id)
		if !ok {
			continue
		}
		item := nativeCalendarItem(r, f.Records, now)
		if !contract.ValidEvidenceDigest(item.IdentityDigest) {
			return unknown, nil
		}
		if i == 0 {
			out.Record = &item
		} else {
			out.Replacement = &item
		}
	}
	if ce := ctx.Err(); ce != nil {
		return unknown, ce
	}
	out.Status, out.BaseDigest = "checked", base
	return out, nil
}
