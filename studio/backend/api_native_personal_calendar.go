package desktop

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

var nativeCalendarAbsolute = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func nativeCalendarTime(v string) (time.Time, bool) {
	if !nativeCalendarAbsolute.MatchString(v) || strings.HasSuffix(v, "-00:00") {
		return time.Time{}, false
	}
	t, e := time.Parse(time.RFC3339Nano, v)
	return t, e == nil && !t.IsZero() && t.Year() >= 1 && t.Year() <= 9999 && t.UTC().Year() >= 1 && t.UTC().Year() <= 9999
}
func nativeCalendarAddRequestOK(q app.NativeCalendarAddRequest) bool {
	a, ok := nativeCalendarTime(q.StartAt)
	b, bok := nativeCalendarTime(q.EndAt)
	return contract.ValidEvidenceDigest(q.BaseDigest) && nativePublicSourceTextOK(q.Text, 1024) && ok && bok && b.After(a)
}
func nativeCalendarCancelRequestOK(q app.NativeCalendarCancelRequest) bool {
	return contract.ValidEvidenceDigest(q.BaseDigest) && nativePersonalRecordID.MatchString(q.RecordID)
}
func nativeCalendarReviewOK(base, proof string, review, until time.Time, consent bool) bool {
	return consent && contract.ValidEvidenceDigest(proof) && proof != base && !review.IsZero() && until.Equal(review.Add(5*time.Minute))
}

// ListPersonalCalendarNative only reads the fixed local organizer calendar.
func (service *Service) ListPersonalCalendarNative(ctx context.Context) (app.NativeCalendarList, error) {
	if e := service.nativeSignalReviewAllowed(); e != nil {
		return app.NativeCalendarList{}, e
	}
	if e := ctx.Err(); e != nil {
		return app.NativeCalendarList{}, e
	}
	r, e := service.api.service.ListNativePersonalCalendar(ctx, "")
	if e != nil {
		return app.NativeCalendarList{}, errInvalid("本机日程暂无法核对，不表示没有日程")
	}
	return r, nil
}
func (service *Service) ReadPersonalCalendarStatusNative(ctx context.Context, id string) (app.NativeCalendarStatusView, error) {
	if e := service.nativeSignalReviewAllowed(); e != nil {
		return app.NativeCalendarStatusView{}, e
	}
	if e := ctx.Err(); e != nil {
		return app.NativeCalendarStatusView{}, e
	}
	if !nativePersonalRecordID.MatchString(id) {
		return app.NativeCalendarStatusView{}, errInvalid("原本机日程编号无效")
	}
	r, e := service.api.service.ReadNativePersonalCalendarStatus(ctx, "", id)
	if e != nil {
		return app.NativeCalendarStatusView{}, errInvalid("原本机日程状态暂无法核对")
	}
	return r, nil
}
func (service *Service) PreviewPersonalCalendarAddNative(ctx context.Context, q app.NativeCalendarAddRequest) (app.NativeCalendarAddPreview, error) {
	if e := service.nativeSignalReviewAllowed(); e != nil {
		return app.NativeCalendarAddPreview{}, e
	}
	if e := ctx.Err(); e != nil {
		return app.NativeCalendarAddPreview{}, e
	}
	if !nativeCalendarAddRequestOK(q) {
		return app.NativeCalendarAddPreview{}, errInvalid("请核对本机日程版本、单行事项和带明确时区的绝对起止")
	}
	r, e := service.api.service.PreviewNativeCalendarAdd(ctx, "", q)
	if e != nil {
		return app.NativeCalendarAddPreview{}, errInvalid("原日程资料版本或新事项暂无法核对")
	}
	return r, nil
}
func (service *Service) ConfirmPersonalCalendarAddNative(ctx context.Context, q app.NativeCalendarAddConfirmRequest) (app.NativeCalendarChangeReceipt, error) {
	if e := service.nativeSignalReviewAllowed(); e != nil {
		return app.NativeCalendarChangeReceipt{}, e
	}
	if e := ctx.Err(); e != nil {
		return app.NativeCalendarChangeReceipt{}, e
	}
	if !nativeCalendarAddRequestOK(q.NativeCalendarAddRequest) || !nativePersonalRecordID.MatchString(q.RecordID) || !nativeCalendarReviewOK(q.BaseDigest, q.ReviewDigest, q.CreatedAt, q.ValidUntil, q.AllowLocalCalendar) {
		return app.NativeCalendarChangeReceipt{}, errInvalid("请确认原拟新增日程、版本、时区起止及有限审核窗口")
	}
	r, e := service.api.service.ConfirmNativeCalendarAdd(ctx, "", q)
	if e != nil {
		return app.NativeCalendarChangeReceipt{}, errInvalid("新增日程结果需核对，请手动读取原编号，不要重复新增")
	}
	return r, nil
}
func (service *Service) PreviewPersonalCalendarCancelNative(ctx context.Context, q app.NativeCalendarCancelRequest) (app.NativeCalendarCancelPreview, error) {
	if e := service.nativeSignalReviewAllowed(); e != nil {
		return app.NativeCalendarCancelPreview{}, e
	}
	if e := ctx.Err(); e != nil {
		return app.NativeCalendarCancelPreview{}, e
	}
	if !nativeCalendarCancelRequestOK(q) {
		return app.NativeCalendarCancelPreview{}, errInvalid("请核对原日程编号及当前资料版本")
	}
	r, e := service.api.service.PreviewNativeCalendarCancel(ctx, "", q)
	if e != nil {
		return app.NativeCalendarCancelPreview{}, errInvalid("原本机日程或版本暂无法核对")
	}
	return r, nil
}

// ConfirmPersonalCalendarCancelNative only marks the exact local event cancelled.
func (service *Service) ConfirmPersonalCalendarCancelNative(ctx context.Context, q app.NativeCalendarCancelConfirmRequest) (app.NativeCalendarChangeReceipt, error) {
	if e := service.nativeSignalReviewAllowed(); e != nil {
		return app.NativeCalendarChangeReceipt{}, e
	}
	if e := ctx.Err(); e != nil {
		return app.NativeCalendarChangeReceipt{}, e
	}
	if !nativeCalendarCancelRequestOK(q.NativeCalendarCancelRequest) || !nativeCalendarReviewOK(q.BaseDigest, q.ReviewDigest, q.ReviewedAt, q.ValidUntil, q.AllowLocalCalendar) {
		return app.NativeCalendarChangeReceipt{}, errInvalid("请确认原本机日程、版本及有效审核窗口")
	}
	r, e := service.api.service.ConfirmNativeCalendarCancel(ctx, "", q)
	if e != nil {
		return app.NativeCalendarChangeReceipt{}, errInvalid("取消日程结果需核对，请手动读取原编号，不要重复操作")
	}
	return r, nil
}
