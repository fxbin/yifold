// [INPUT]: 原公开信号委托、原修订、有限的一次后台值守审阅与独立同意。
// [OUTPUT]: 一次启动请求回执与原三字段耐久冷读；不宣称进程在线或已读取来源。
// [POS]: 原生 Mac/Linux 门面；App 核定原绑定、领取、固定宿主启动。
package desktop

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

const nativeSignalBackgroundMode = "background"

type NativeSignalBackgroundWatchRequest app.NativeSignalWatchRequest

var nativeSignalBackgroundRequestFields = []string{"mandate_id", "revision", "duration_minutes", "max_checks"}
var nativeSignalBackgroundStatusFields = []string{"mandate_id", "revision", "watch_id"}

func nativeSignalBackgroundRequestOK(q app.NativeSignalWatchRequest) bool {
	return nativeSignalWatchRequestOK(q) && q.MaxChecks == 1
}

func (q *NativeSignalBackgroundWatchRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("后台公开信号预览仅接收原委托、修订、有限窗口及一次检查")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, nativeSignalBackgroundRequestFields) != nil {
		return invalid
	}
	var decoded app.NativeSignalWatchRequest
	if json.Unmarshal(raw, &decoded) != nil || !nativeSignalBackgroundRequestOK(decoded) {
		return invalid
	}
	*q = NativeSignalBackgroundWatchRequest(decoded)
	return nil
}

type NativeSignalBackgroundWatchStartRequest struct {
	NativeSignalBackgroundWatchRequest
	WatchID                   string    `json:"watch_id"`
	CreatedAt                 time.Time `json:"created_at"`
	Until                     time.Time `json:"until"`
	ValidUntil                time.Time `json:"valid_until"`
	ReviewDigest              string    `json:"review_digest"`
	Mode                      string    `json:"mode"`
	AllowBackgroundPublicRead bool      `json:"allow_background_public_read"`
}

func (q NativeSignalBackgroundWatchStartRequest) appRequest() app.NativeSignalBackgroundWatchStartRequest {
	return app.NativeSignalBackgroundWatchStartRequest{
		NativeSignalWatchRequest: app.NativeSignalWatchRequest(q.NativeSignalBackgroundWatchRequest),
		WatchID:                  q.WatchID, CreatedAt: q.CreatedAt, Until: q.Until, ValidUntil: q.ValidUntil,
		ReviewDigest: q.ReviewDigest, Mode: q.Mode, AllowBackgroundPublicRead: q.AllowBackgroundPublicRead,
	}
}

func nativeSignalBackgroundProofWindowOK(created, until, valid time.Time, minutes int) bool {
	return !created.IsZero() && created.Location() == time.UTC && until.Location() == time.UTC && valid.Location() == time.UTC &&
		until.After(created) && !until.After(created.Add(time.Duration(minutes)*time.Minute)) &&
		valid.Equal(minTodoWaitDeadline(created.Add(5*time.Minute), until))
}

func nativeSignalBackgroundStartOK(q app.NativeSignalBackgroundWatchStartRequest) bool {
	return nativeSignalBackgroundRequestOK(q.NativeSignalWatchRequest) &&
		nativeSignalWatchID.MatchString(q.WatchID) && contract.ValidEvidenceDigest(q.ReviewDigest) &&
		q.Mode == nativeSignalBackgroundMode && q.AllowBackgroundPublicRead &&
		nativeSignalBackgroundProofWindowOK(q.CreatedAt, q.Until, q.ValidUntil, q.DurationMinutes)
}

func (q *NativeSignalBackgroundWatchStartRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("后台公开信号启动必须核对原预览及独立后台读取同意")
	fields := append(append([]string{}, nativeSignalBackgroundRequestFields...),
		"watch_id", "created_at", "until", "valid_until", "review_digest", "mode", "allow_background_public_read")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, fields) != nil {
		return invalid
	}
	var decoded app.NativeSignalBackgroundWatchStartRequest
	var original map[string]json.RawMessage
	if json.Unmarshal(raw, &decoded) != nil || json.Unmarshal(raw, &original) != nil || !nativeSignalBackgroundStartOK(decoded) {
		return invalid
	}
	for key, at := range map[string]time.Time{"created_at": decoded.CreatedAt, "until": decoded.Until, "valid_until": decoded.ValidUntil} {
		var value string
		if json.Unmarshal(original[key], &value) != nil || value != at.UTC().Format(time.RFC3339Nano) {
			return invalid
		}
	}
	*q = NativeSignalBackgroundWatchStartRequest{
		NativeSignalBackgroundWatchRequest: NativeSignalBackgroundWatchRequest(decoded.NativeSignalWatchRequest),
		WatchID:                            decoded.WatchID, CreatedAt: decoded.CreatedAt, Until: decoded.Until, ValidUntil: decoded.ValidUntil,
		ReviewDigest: decoded.ReviewDigest, Mode: decoded.Mode, AllowBackgroundPublicRead: decoded.AllowBackgroundPublicRead,
	}
	return nil
}

type NativeSignalBackgroundWatchStatusRequest app.NativeSignalBackgroundWatchStatusRequest

func nativeSignalBackgroundStatusOK(q app.NativeSignalBackgroundWatchStatusRequest) bool {
	return nativeSignalControlTargetOK(q.MandateID, q.Revision) && q.Revision < maxNativeMandateRevision && nativeSignalWatchID.MatchString(q.WatchID)
}
func (q *NativeSignalBackgroundWatchStatusRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("后台公开信号冷读仅接收原委托、修订和值守编号")
	if len(raw) > 4096 || nativeGoalMemoryStartExactJSON(raw, nativeSignalBackgroundStatusFields) != nil {
		return invalid
	}
	var decoded app.NativeSignalBackgroundWatchStatusRequest
	if json.Unmarshal(raw, &decoded) != nil || !nativeSignalBackgroundStatusOK(decoded) {
		return invalid
	}
	*q = NativeSignalBackgroundWatchStatusRequest(decoded)
	return nil
}

func nativeSignalBackgroundShape(value any, fields []string) bool {
	raw, err := json.Marshal(value)
	return err == nil && nativeGoalMemoryStartExactJSON(raw, fields) == nil
}

func nativeSignalBackgroundPreviewOK(v app.NativeSignalBackgroundWatchPreview, q app.NativeSignalWatchRequest) bool {
	fields := append(append([]string{}, nativeSignalBackgroundRequestFields...),
		"mode", "status", "watch_id", "record_id", "source_url", "match", "created_at", "until", "valid_until", "review_digest",
		"checks", "checks_performed", "next_at", "interval_ns", "mandate_until")
	return v.Mode == nativeSignalBackgroundMode && v.Status == "reviewable" && v.MandateID == q.MandateID &&
		v.Revision == q.Revision && v.DurationMinutes == q.DurationMinutes && v.MaxChecks == q.MaxChecks &&
		nativeSignalWatchID.MatchString(v.WatchID) && contract.ValidEvidenceDigest(v.ReviewDigest) && nativePersonalRecordID.MatchString(v.RecordID) &&
		app.ValidNativePublicSourceURL(v.SourceURL) &&
		nativePublicSourceTextOK(v.Match, 512) && nativeSignalBackgroundProofWindowOK(v.CreatedAt, v.Until, v.ValidUntil, q.DurationMinutes) &&
		!v.NextAt.IsZero() && v.NextAt.Before(v.Until) && !v.MandateUntil.IsZero() && !v.Until.After(v.MandateUntil) &&
		v.Checks >= 1 && v.Checks <= 512 && v.ChecksPerformed >= 0 && v.ChecksPerformed < v.Checks &&
		v.IntervalNS >= int64(15*time.Minute) && v.IntervalNS <= int64(30*24*time.Hour) &&
		nativeSignalBackgroundShape(v, fields)
}

func nativeSignalBackgroundReceiptOK(v app.NativeSignalBackgroundWatchReceipt, q app.NativeSignalBackgroundWatchStartRequest) bool {
	return v.MandateID == q.MandateID && v.Revision == q.Revision && v.WatchID == q.WatchID &&
		v.Mode == nativeSignalBackgroundMode && v.ReviewDigest == q.ReviewDigest &&
		(v.Status == "launch_requested" || v.Status == "unconfirmed") &&
		nativeSignalBackgroundShape(v, append(append([]string{}, nativeSignalBackgroundStatusFields...), "mode", "review_digest", "status"))
}

func nativeSignalBackgroundViewOK(v app.NativeSignalBackgroundWatchView, q app.NativeSignalBackgroundWatchStatusRequest) bool {
	if v.MandateID != q.MandateID || v.Revision != q.Revision || v.WatchID != q.WatchID {
		return false
	}
	fields := append(append([]string{}, nativeSignalBackgroundStatusFields...), "status")
	if v.Status == "not_found" || v.Status == "unconfirmed" {
		return nativeSignalBackgroundShape(v, fields)
	}
	if v.Status != "launch_reserved" && v.Status != "child_claimed" && v.Status != "watch_claimed" && v.Status != "ended" {
		return false
	}
	if v.Mode != nativeSignalBackgroundMode || !contract.ValidEvidenceDigest(v.ReviewDigest) ||
		v.LaunchedAt == nil || v.Until == nil || v.LaunchedAt.IsZero() || !v.LaunchedAt.Before(*v.Until) ||
		v.Until.Sub(*v.LaunchedAt) > 24*time.Hour || v.MaxChecks == nil || *v.MaxChecks != 1 {
		return false
	}
	fields = append(fields, "mode", "review_digest", "launched_at", "until", "max_checks")
	if v.Status == "watch_claimed" || v.Status == "ended" {
		if v.StartedAt == nil || v.StartedAt.Before(*v.LaunchedAt) || !v.StartedAt.Before(*v.Until) ||
			v.ChecksAttempted == nil || v.ChecksConfirmed == nil {
			return false
		}
		a, b := *v.ChecksAttempted, *v.ChecksConfirmed
		if a < 0 || a > 1 || b < 0 || b > a || v.LastRevision != q.Revision+uint64(b) ||
			(v.Status == "ended" && (a != b || v.Reason == "unknown" || v.Reason == "pending")) {
			return false
		}
		switch v.Reason {
		case "elapsed", "budget", "changed", "source_lost", "unavailable", "control_changed", "pending", "cancelled", "unknown":
		default:
			return false
		}
		fields = append(fields, "started_at", "last_revision", "checks_attempted", "checks_confirmed", "reason")
		if b == 1 {
			switch v.LastResult {
			case "same", "changed", "source_lost", "unavailable":
			default:
				return false
			}
			fields = append(fields, "last_result")
		} else if v.LastResult != "" {
			return false
		}
	}
	return nativeSignalBackgroundShape(v, fields)
}

// 不将后台启动登记成前台活动 owner。锁只覆盖 App 的有限领取和启动；
// 已返回的后台宿主不会被前台 Stop 或窗口关闭当成正在运行的调用。
func (c *nativeSignalWatchControl) launchBackgroundSignal(ctx context.Context, launch func() (app.NativeSignalBackgroundWatchReceipt, error)) (app.NativeSignalBackgroundWatchReceipt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.active != nil || ctx.Err() != nil {
		return app.NativeSignalBackgroundWatchReceipt{}, errInvalid("已有个人前台操作或宿主正在退出，请先核对原编号")
	}
	return launch()
}

func (service *Service) NativeSignalBackgroundWatchAvailable(ctx context.Context) bool {
	return nativeSignalBackgroundWatchEnabled && ctx != nil && ctx.Err() == nil && service.nativeSignalReviewAllowed() == nil
}
func (service *Service) PreviewSignalBackgroundWatchNative(ctx context.Context, q NativeSignalBackgroundWatchRequest) (app.NativeSignalBackgroundWatchPreview, error) {
	var empty app.NativeSignalBackgroundWatchPreview
	if !service.NativeSignalBackgroundWatchAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可预览后台公开信号值守")
	}
	request := app.NativeSignalWatchRequest(q)
	if !nativeSignalBackgroundRequestOK(request) {
		return empty, errInvalid("请核对原委托、修订和一次检查的有限窗口")
	}
	v, err := service.api.service.PreviewNativeSignalBackgroundWatch(ctx, "", request)
	if err != nil || ctx.Err() != nil || !nativeSignalBackgroundPreviewOK(v, request) {
		return empty, errInvalid("原信号委托或后台预览无法核对")
	}
	return v, nil
}
func (service *Service) StartSignalBackgroundWatchNative(ctx context.Context, q NativeSignalBackgroundWatchStartRequest) (app.NativeSignalBackgroundWatchReceipt, error) {
	var empty app.NativeSignalBackgroundWatchReceipt
	if !service.NativeSignalBackgroundWatchAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可明确启动后台公开信号值守")
	}
	request := q.appRequest()
	if !nativeSignalBackgroundStartOK(request) {
		return empty, errInvalid("请核对原后台预览、有限窗口及独立公开读取同意")
	}
	return service.api.nativeSignalWatch.launchBackgroundSignal(ctx, func() (app.NativeSignalBackgroundWatchReceipt, error) {
		v, err := service.api.service.StartNativeSignalBackgroundWatch(ctx, "", request)
		if err != nil || !nativeSignalBackgroundReceiptOK(v, request) {
			return empty, errInvalid("原后台启动结果无法核对；只冷读原编号，不重复启动")
		}
		return v, nil
	})
}
func (service *Service) ReadSignalBackgroundWatchStatusNative(ctx context.Context, q NativeSignalBackgroundWatchStatusRequest) (app.NativeSignalBackgroundWatchView, error) {
	var empty app.NativeSignalBackgroundWatchView
	if !service.NativeSignalBackgroundWatchAvailable(ctx) {
		return empty, errInvalid("仅受支持的原生桌面可核对后台公开信号回执")
	}
	request := app.NativeSignalBackgroundWatchStatusRequest(q)
	if !nativeSignalBackgroundStatusOK(request) {
		return empty, errInvalid("原委托、修订或值守编号无效")
	}
	v, err := service.api.service.ReadNativeSignalBackgroundWatchStatus(ctx, "", request)
	if err != nil || ctx.Err() != nil || !nativeSignalBackgroundViewOK(v, request) {
		return empty, errInvalid("原后台公开信号回执暂无法核对")
	}
	return v, nil
}
