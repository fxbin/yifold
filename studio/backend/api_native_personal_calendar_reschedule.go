// [INPUT]: 原生桌面明确选择的一条本机日程和绝对新起止；原预览确认。
// [OUTPUT]: 有界原子改期的两号回执及同一份本机分区的只读现状。
// [POS]: 仅原生本机固定整理角色，不扩展到外部日历、提醒、任务或模型。
package desktop

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativeCalendarRescheduleRequest app.NativeCalendarRescheduleRequest

var nativeCalendarRescheduleFields = []string{"base_digest", "record_id", "identity_digest", "start_at", "end_at"}

func nativeCalendarRescheduleRequestOK(q app.NativeCalendarRescheduleRequest) bool {
	a, ok := nativeCalendarTime(q.StartAt)
	b, bok := nativeCalendarTime(q.EndAt)
	return contract.ValidEvidenceDigest(q.BaseDigest) && contract.ValidEvidenceDigest(q.IdentityDigest) && nativePersonalRecordID.MatchString(q.RecordID) && ok && bok && b.After(a)
}
func nativeCalendarReschedulePairOK(a, b string) bool {
	return a != b && nativePersonalRecordID.MatchString(a) && nativePersonalRecordID.MatchString(b)
}
func (q *NativeCalendarRescheduleRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("改期需要精确原日程编号、身份及明确绝对起止")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, nativeCalendarRescheduleFields) != nil {
		return invalid
	}
	var decoded app.NativeCalendarRescheduleRequest
	if json.Unmarshal(raw, &decoded) != nil || !nativeCalendarRescheduleRequestOK(decoded) {
		return invalid
	}
	*q = NativeCalendarRescheduleRequest(decoded)
	return nil
}

type NativeCalendarRescheduleConfirmRequest struct {
	NativeCalendarRescheduleRequest
	ReplacementID      string    `json:"replacement_id"`
	ReviewedAt         time.Time `json:"reviewed_at"`
	ValidUntil         time.Time `json:"valid_until"`
	ReviewDigest       string    `json:"review_digest"`
	AllowLocalCalendar bool      `json:"allow_local_calendar"`
}

func nativeCalendarRescheduleConfirmOK(q app.NativeCalendarRescheduleConfirmRequest) bool {
	return nativeCalendarRescheduleRequestOK(q.NativeCalendarRescheduleRequest) && nativeCalendarReschedulePairOK(q.RecordID, q.ReplacementID) &&
		q.ReviewedAt.Location() == time.UTC && q.ValidUntil.Location() == time.UTC && nativeCalendarReviewOK(q.BaseDigest, q.ReviewDigest, q.ReviewedAt, q.ValidUntil, q.AllowLocalCalendar)
}
func (q *NativeCalendarRescheduleConfirmRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("改期确认需要原预览、两个编号及明确本机同意")
	fields := append(append([]string{}, nativeCalendarRescheduleFields...), "replacement_id", "reviewed_at", "valid_until", "review_digest", "allow_local_calendar")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, fields) != nil {
		return invalid
	}
	var decoded app.NativeCalendarRescheduleConfirmRequest
	var original map[string]json.RawMessage
	if json.Unmarshal(raw, &decoded) != nil || json.Unmarshal(raw, &original) != nil || !nativeCalendarRescheduleConfirmOK(decoded) {
		return invalid
	}
	for name, at := range map[string]time.Time{"reviewed_at": decoded.ReviewedAt, "valid_until": decoded.ValidUntil} {
		var v string
		if json.Unmarshal(original[name], &v) != nil || v != at.UTC().Format(time.RFC3339Nano) {
			return invalid
		}
	}
	*q = NativeCalendarRescheduleConfirmRequest{NativeCalendarRescheduleRequest: NativeCalendarRescheduleRequest(decoded.NativeCalendarRescheduleRequest), ReplacementID: decoded.ReplacementID, ReviewedAt: decoded.ReviewedAt, ValidUntil: decoded.ValidUntil, ReviewDigest: decoded.ReviewDigest, AllowLocalCalendar: decoded.AllowLocalCalendar}
	return nil
}
func (q NativeCalendarRescheduleConfirmRequest) appRequest() app.NativeCalendarRescheduleConfirmRequest {
	return app.NativeCalendarRescheduleConfirmRequest{NativeCalendarRescheduleRequest: app.NativeCalendarRescheduleRequest(q.NativeCalendarRescheduleRequest), ReplacementID: q.ReplacementID, ReviewedAt: q.ReviewedAt, ValidUntil: q.ValidUntil, ReviewDigest: q.ReviewDigest, AllowLocalCalendar: q.AllowLocalCalendar}
}

type NativeCalendarRescheduleStatusRequest app.NativeCalendarRescheduleStatusRequest

func (q *NativeCalendarRescheduleStatusRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("改期冷读仅接受原两个日程编号")
	if len(raw) > 1024 || nativeGoalMemoryStartExactJSON(raw, []string{"record_id", "replacement_id"}) != nil {
		return invalid
	}
	var decoded app.NativeCalendarRescheduleStatusRequest
	if json.Unmarshal(raw, &decoded) != nil || !nativeCalendarReschedulePairOK(decoded.RecordID, decoded.ReplacementID) {
		return invalid
	}
	*q = NativeCalendarRescheduleStatusRequest(decoded)
	return nil
}

func (service *Service) NativePersonalCalendarRescheduleAvailable(ctx context.Context) bool {
	return ctx != nil && ctx.Err() == nil && service.nativeSignalReviewAllowed() == nil
}
func (service *Service) PreviewPersonalCalendarRescheduleNative(ctx context.Context, q NativeCalendarRescheduleRequest) (app.NativeCalendarReschedulePreview, error) {
	var empty app.NativeCalendarReschedulePreview
	if !service.NativePersonalCalendarRescheduleAvailable(ctx) {
		return empty, errInvalid("仅原生桌面可预览本机日程改期")
	}
	if !nativeCalendarRescheduleRequestOK(app.NativeCalendarRescheduleRequest(q)) {
		return empty, errInvalid("请核对日程原身份、版本及新绝对起止")
	}
	v, e := service.api.service.PreviewNativeCalendarReschedule(ctx, "", app.NativeCalendarRescheduleRequest(q))
	if e != nil || ctx.Err() != nil || v.BaseDigest != q.BaseDigest || v.RecordID != q.RecordID || v.Status != "reviewable" {
		return empty, errInvalid("原本机日程改期预览不可用；未写入")
	}
	return v, nil
}
func (service *Service) ConfirmPersonalCalendarRescheduleNative(ctx context.Context, q NativeCalendarRescheduleConfirmRequest) (app.NativeCalendarRescheduleReceipt, error) {
	var empty app.NativeCalendarRescheduleReceipt
	if !service.NativePersonalCalendarRescheduleAvailable(ctx) {
		return empty, errInvalid("仅原生桌面可明确确认本机日程改期")
	}
	if !nativeCalendarRescheduleConfirmOK(q.appRequest()) {
		return empty, errInvalid("请核对原日程、替代编号、原预览和明确确认")
	}
	v, e := service.api.service.ConfirmNativeCalendarReschedule(ctx, "", q.appRequest())
	if e != nil || v.Action != "reschedule" || v.RecordID != q.RecordID || v.ReplacementID != q.ReplacementID || v.BaseDigest != q.BaseDigest || v.ReviewDigest != q.ReviewDigest || v.Status != "applied" && v.Status != "unconfirmed" {
		return empty, errInvalid("本机日程改期结果需核对；只查原两个编号，不重复确认")
	}
	return v, nil
}
func (service *Service) ReadPersonalCalendarRescheduleStatusNative(ctx context.Context, q NativeCalendarRescheduleStatusRequest) (app.NativeCalendarRescheduleStatusView, error) {
	var empty app.NativeCalendarRescheduleStatusView
	if !service.NativePersonalCalendarRescheduleAvailable(ctx) {
		return empty, errInvalid("仅原生桌面可核对本机日程改期原编号")
	}
	if !nativeCalendarReschedulePairOK(q.RecordID, q.ReplacementID) {
		return empty, errInvalid("原两个日程编号无效")
	}
	v, e := service.api.service.ReadNativeCalendarRescheduleStatus(ctx, "", app.NativeCalendarRescheduleStatusRequest(q))
	if e != nil || ctx.Err() != nil || v.RecordID != q.RecordID || v.ReplacementID != q.ReplacementID || v.Status != "checked" && v.Status != "unconfirmed" {
		return empty, errInvalid("本机改期原编号暂无法核对")
	}
	return v, nil
}
