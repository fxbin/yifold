// [INPUT]: 原提醒委托、原修订、明确的有限后台等候窗口与单独确认。
// [OUTPUT]: 仅单次后台启动请求回执及原三字段冷读；不宣称现场进程存活。
// [POS]: 原生 Mac/Linux 门面，App 负责耐久领取和固定宿主启动。
package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

const nativeTodoReminderBackgroundMode = "background"

type NativeTodoReminderBackgroundWaitRequest app.NativeTodoReminderWaitRequest

var nativeTodoReminderBackgroundRequestFields = []string{"mandate_id", "revision", "duration_minutes"}
var nativeTodoReminderBackgroundStatusFields = []string{"mandate_id", "revision", "wait_id"}

func (q *NativeTodoReminderBackgroundWaitRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("后台提醒预览仅接收原授权、修订及有限窗口")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, nativeTodoReminderBackgroundRequestFields) != nil {
		return invalid
	}
	var decoded app.NativeTodoReminderWaitRequest
	if json.Unmarshal(raw, &decoded) != nil || !nativeTodoReminderWaitRequestOK(decoded) {
		return invalid
	}
	*q = NativeTodoReminderBackgroundWaitRequest(decoded)
	return nil
}

type NativeTodoReminderBackgroundWaitStartRequest struct {
	NativeTodoReminderBackgroundWaitRequest
	WaitID                       string    `json:"wait_id"`
	CreatedAt                    time.Time `json:"created_at"`
	Until                        time.Time `json:"until"`
	ValidUntil                   time.Time `json:"valid_until"`
	ReviewDigest                 string    `json:"review_digest"`
	Mode                         string    `json:"mode"`
	AllowBackgroundLocalReminder bool      `json:"allow_background_local_reminder"`
}

func (q NativeTodoReminderBackgroundWaitStartRequest) appRequest() app.NativeTodoReminderBackgroundWaitStartRequest {
	return app.NativeTodoReminderBackgroundWaitStartRequest{
		NativeTodoReminderWaitRequest: app.NativeTodoReminderWaitRequest(q.NativeTodoReminderBackgroundWaitRequest),
		WaitID:                        q.WaitID, CreatedAt: q.CreatedAt, Until: q.Until, ValidUntil: q.ValidUntil,
		ReviewDigest: q.ReviewDigest, Mode: q.Mode, AllowBackgroundLocalReminder: q.AllowBackgroundLocalReminder,
	}
}
func nativeTodoReminderBackgroundStartOK(q app.NativeTodoReminderBackgroundWaitStartRequest) bool {
	return nativeTodoReminderWaitRequestOK(q.NativeTodoReminderWaitRequest) &&
		nativeTodoReminderWaitID.MatchString(q.WaitID) && contract.ValidEvidenceDigest(q.ReviewDigest) &&
		q.Mode == nativeTodoReminderBackgroundMode && q.AllowBackgroundLocalReminder &&
		!q.CreatedAt.IsZero() && q.CreatedAt.Location() == time.UTC && q.Until.Location() == time.UTC && q.ValidUntil.Location() == time.UTC &&
		q.Until.After(q.CreatedAt) && !q.Until.After(q.CreatedAt.Add(time.Duration(q.DurationMinutes)*time.Minute)) &&
		q.ValidUntil.Equal(minTodoWaitDeadline(q.CreatedAt.Add(5*time.Minute), q.Until))
}

func (q *NativeTodoReminderBackgroundWaitStartRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("后台提醒启动必须明确原预览、原编号及独立后台同意")
	fields := append(append([]string{}, nativeTodoReminderBackgroundRequestFields...),
		"wait_id", "created_at", "until", "valid_until", "review_digest", "mode", "allow_background_local_reminder")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, fields) != nil {
		return invalid
	}
	var decoded app.NativeTodoReminderBackgroundWaitStartRequest
	var original map[string]json.RawMessage
	if json.Unmarshal(raw, &decoded) != nil || json.Unmarshal(raw, &original) != nil || !nativeTodoReminderBackgroundStartOK(decoded) {
		return invalid
	}
	for name, at := range map[string]time.Time{"created_at": decoded.CreatedAt, "until": decoded.Until, "valid_until": decoded.ValidUntil} {
		var value string
		if json.Unmarshal(original[name], &value) != nil || value != at.UTC().Format(time.RFC3339Nano) {
			return invalid
		}
	}
	*q = NativeTodoReminderBackgroundWaitStartRequest{
		NativeTodoReminderBackgroundWaitRequest: NativeTodoReminderBackgroundWaitRequest(decoded.NativeTodoReminderWaitRequest),
		WaitID:                                  decoded.WaitID, CreatedAt: decoded.CreatedAt, Until: decoded.Until, ValidUntil: decoded.ValidUntil,
		ReviewDigest: decoded.ReviewDigest, Mode: decoded.Mode, AllowBackgroundLocalReminder: decoded.AllowBackgroundLocalReminder,
	}
	return nil
}

type NativeTodoReminderBackgroundWaitStatusRequest app.NativeTodoReminderBackgroundWaitStatusRequest

func nativeTodoReminderBackgroundStatusOK(q app.NativeTodoReminderBackgroundWaitStatusRequest) bool {
	return nativeTodoReminderRevisionOK(q.MandateID, q.Revision) && q.Revision <= 1<<53-3 && nativeTodoReminderWaitID.MatchString(q.WaitID)
}
func (q *NativeTodoReminderBackgroundWaitStatusRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("后台提醒冷读仅接收原授权、修订和等待编号")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, nativeTodoReminderBackgroundStatusFields) != nil {
		return invalid
	}
	var decoded app.NativeTodoReminderBackgroundWaitStatusRequest
	if json.Unmarshal(raw, &decoded) != nil || !nativeTodoReminderBackgroundStatusOK(decoded) {
		return invalid
	}
	*q = NativeTodoReminderBackgroundWaitStatusRequest(decoded)
	return nil
}

func nativeTodoReminderBackgroundRecordIDs(mandate, record, reminder string) bool {
	return nativePersonalRecordID.MatchString(record) && nativePersonalRecordID.MatchString(reminder) &&
		record != reminder && mandate == "mandate_"+strings.TrimPrefix(record, "item_")
}

func nativeTodoReminderBackgroundShape(value any, fields []string) bool {
	raw, err := json.Marshal(value)
	return err == nil && nativeGoalMemoryStartExactJSON(raw, fields) == nil
}

func nativeTodoReminderBackgroundPreviewOK(v app.NativeTodoReminderBackgroundWaitPreview, q app.NativeTodoReminderWaitRequest) bool {
	fields := append(append([]string{}, nativeTodoReminderBackgroundRequestFields...), "mode", "status", "wait_id",
		"record_id", "reminder_id", "review_digest", "due_at", "mandate_until", "created_at", "until", "valid_until")
	if v.Mode != nativeTodoReminderBackgroundMode || v.Status != "reviewable" || v.NativeTodoReminderWaitRequest != q ||
		!nativeTodoReminderWaitID.MatchString(v.WaitID) || !contract.ValidEvidenceDigest(v.ReviewDigest) ||
		!nativeTodoReminderBackgroundRecordIDs(v.MandateID, v.RecordID, v.ReminderID) ||
		v.DueAt == nil || v.MandateUntil == nil || v.CreatedAt == nil || v.Until == nil || v.ValidUntil == nil ||
		v.DueAt.IsZero() || v.MandateUntil.IsZero() || v.CreatedAt.IsZero() ||
		!v.Until.After(*v.CreatedAt) || !v.DueAt.Add(time.Nanosecond).Before(*v.Until) ||
		!v.Until.Equal(minTodoWaitDeadline(v.CreatedAt.Add(time.Duration(q.DurationMinutes)*time.Minute), *v.MandateUntil)) ||
		!v.ValidUntil.Equal(minTodoWaitDeadline(v.CreatedAt.Add(5*time.Minute), *v.Until)) {
		return false
	}
	return nativeTodoReminderBackgroundShape(v, fields)
}

func nativeTodoReminderBackgroundReceiptOK(v app.NativeTodoReminderBackgroundWaitReceipt, q app.NativeTodoReminderBackgroundWaitStartRequest) bool {
	return v.MandateID == q.MandateID && v.Revision == q.Revision && v.WaitID == q.WaitID &&
		v.Mode == nativeTodoReminderBackgroundMode && v.ReviewDigest == q.ReviewDigest &&
		(v.Status == "launch_requested" || v.Status == "unconfirmed") &&
		nativeTodoReminderBackgroundShape(v, append(append([]string{}, nativeTodoReminderBackgroundStatusFields...), "mode", "review_digest", "status"))
}

func nativeTodoReminderBackgroundViewOK(v app.NativeTodoReminderBackgroundWaitView, q app.NativeTodoReminderBackgroundWaitStatusRequest) bool {
	if v.MandateID != q.MandateID || v.Revision != q.Revision || v.WaitID != q.WaitID {
		return false
	}
	fields := append(append([]string{}, nativeTodoReminderBackgroundStatusFields...), "status")
	if v.Status == "not_found" || v.Status == "unconfirmed" {
		return nativeTodoReminderBackgroundShape(v, fields)
	}
	if v.Status != "launch_reserved" && v.Status != "child_claimed" && v.Status != "wait_claimed" && v.Status != "ended" {
		return false
	}
	if v.Mode != nativeTodoReminderBackgroundMode || !contract.ValidEvidenceDigest(v.ReviewDigest) ||
		!nativeTodoReminderBackgroundRecordIDs(v.MandateID, v.RecordID, v.ReminderID) ||
		v.DueAt == nil || v.Until == nil || v.LaunchedAt == nil || v.DueAt.IsZero() || v.LaunchedAt.IsZero() ||
		!v.DueAt.Add(time.Nanosecond).Before(*v.Until) || !v.LaunchedAt.Before(*v.Until) {
		return false
	}
	fields = append(fields, "mode", "review_digest", "record_id", "reminder_id", "due_at", "until", "launched_at")
	if v.Status == "wait_claimed" || v.Status == "ended" {
		if v.StartedAt == nil || v.StartedAt.Before(*v.LaunchedAt) || !v.StartedAt.Before(*v.Until) {
			return false
		}
		fields = append(fields, "started_at")
	}
	if v.Status == "ended" {
		if v.EndedAt == nil || v.EndedAt.IsZero() || v.CheckAttempted == nil ||
			v.Reason != "clock_regressed" && v.EndedAt.Before(*v.StartedAt) {
			return false
		}
		fields = append(fields, "ended_at", "reason", "check_attempted")
		switch v.Reason {
		case "created", "invalidated":
			if !*v.CheckAttempted || v.Result == nil || v.Result.Status != "checked" ||
				v.Result.MandateID != v.MandateID || v.Result.RecordID != v.RecordID || v.Result.ReminderID != v.ReminderID ||
				v.Result.State != v.Reason || v.Result.Phase != v.Reason {
				return false
			}
			fields = append(fields, "result")
		case "stopped", "elapsed", "mandate_changed", "todo_changed", "clock_regressed":
			if *v.CheckAttempted || v.Result != nil {
				return false
			}
		default:
			return false
		}
	}
	return nativeTodoReminderBackgroundShape(v, fields)
}

// NativePersonalTodoReminderBackgroundWaitAvailable 不启动宿主、读取状态或申请原授权。
func (service *Service) NativePersonalTodoReminderBackgroundWaitAvailable(ctx context.Context) bool {
	return nativeTodoReminderBackgroundWaitEnabled && ctx != nil && ctx.Err() == nil && service.nativeSignalReviewAllowed() == nil
}

func (service *Service) PreviewPersonalTodoReminderBackgroundWaitNative(ctx context.Context, q NativeTodoReminderBackgroundWaitRequest) (app.NativeTodoReminderBackgroundWaitPreview, error) {
	var empty app.NativeTodoReminderBackgroundWaitPreview
	if !service.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可预览本机后台提醒")
	}
	request := app.NativeTodoReminderWaitRequest(q)
	if !nativeTodoReminderWaitRequestOK(request) {
		return empty, errInvalid("请核对原提醒委托、修订和有限窗口")
	}
	v, err := service.api.service.PreviewNativeTodoReminderBackgroundWait(ctx, "", request)
	if err != nil || ctx.Err() != nil || !nativeTodoReminderBackgroundPreviewOK(v, request) {
		return empty, errInvalid("原提醒授权或后台预览无法核对")
	}
	return v, nil
}

// StartPersonalTodoReminderBackgroundWaitNative 仅返回请求启动的原回执，不声明进程活着或提醒完成。
func (service *Service) StartPersonalTodoReminderBackgroundWaitNative(ctx context.Context, q NativeTodoReminderBackgroundWaitStartRequest) (app.NativeTodoReminderBackgroundWaitReceipt, error) {
	var empty app.NativeTodoReminderBackgroundWaitReceipt
	if !service.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可明确启动本机后台提醒")
	}
	request := q.appRequest()
	if !nativeTodoReminderBackgroundStartOK(request) {
		return empty, errInvalid("请核对原后台审阅、时间及独立明确同意")
	}
	v, err := service.api.service.StartNativeTodoReminderBackgroundWait(ctx, "", request)
	if err != nil || !nativeTodoReminderBackgroundReceiptOK(v, request) {
		return empty, errInvalid("原后台启动结果无法核对；只冷读原编号，不重复启动")
	}
	return v, nil
}

// ReadPersonalTodoReminderBackgroundWaitStatusNative 仅按原三字段冷读耐久观察，不检查PID或恢复宿主。
func (service *Service) ReadPersonalTodoReminderBackgroundWaitStatusNative(ctx context.Context, q NativeTodoReminderBackgroundWaitStatusRequest) (app.NativeTodoReminderBackgroundWaitView, error) {
	var empty app.NativeTodoReminderBackgroundWaitView
	if !service.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可核对本机后台提醒")
	}
	request := app.NativeTodoReminderBackgroundWaitStatusRequest(q)
	if !nativeTodoReminderBackgroundStatusOK(request) {
		return empty, errInvalid("原后台提醒授权、修订或等待编号无效")
	}
	v, err := service.api.service.ReadNativeTodoReminderBackgroundWaitStatus(ctx, "", request)
	if err != nil || ctx.Err() != nil || !nativeTodoReminderBackgroundViewOK(v, request) {
		return empty, errInvalid("原后台提醒回执暂无法核对")
	}
	return v, nil
}
