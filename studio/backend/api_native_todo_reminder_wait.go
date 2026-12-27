package desktop

import (
	"context"
	"regexp"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

var nativeTodoReminderWaitID = regexp.MustCompile(`^wait_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

type NativeTodoReminderWaitStopRequest struct {
	WaitID       string `json:"wait_id"`
	ReviewDigest string `json:"review_digest"`
}

func nativeTodoReminderWaitRequestOK(q app.NativeTodoReminderWaitRequest) bool {
	return nativeTodoReminderRevisionOK(q.MandateID, q.Revision) && q.Revision <= 1<<53-3 && q.DurationMinutes >= 1 && q.DurationMinutes <= 1440
}

// PreviewPersonalTodoReminderWaitNative 只核对原授权和一次有限前台等待，不启动检查。
func (service *Service) PreviewPersonalTodoReminderWaitNative(ctx context.Context, q app.NativeTodoReminderWaitRequest) (app.NativeTodoReminderWaitPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderWaitPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderWaitPreview{}, err
	}
	if !nativeTodoReminderWaitRequestOK(q) {
		return app.NativeTodoReminderWaitPreview{}, errInvalid("请核对原提醒委托、修订及不超过24小时的等待窗口")
	}
	r, err := service.api.service.PreviewNativeTodoReminderWait(ctx, "", q)
	if err != nil {
		return app.NativeTodoReminderWaitPreview{}, errInvalid("原授权或前台等待窗口无法核对")
	}
	return r, nil
}

// StartPersonalTodoReminderWaitNative 复用单个前台宿主所有者，窗口关闭会取消现场等待。
func (service *Service) StartPersonalTodoReminderWaitNative(ctx context.Context, q app.NativeTodoReminderWaitStartRequest) (app.NativeTodoReminderWaitView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderWaitView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderWaitView{}, err
	}
	if !nativeTodoReminderWaitRequestOK(q.NativeTodoReminderWaitRequest) || !nativeTodoReminderWaitID.MatchString(q.WaitID) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.CreatedAt.IsZero() || !q.Until.After(q.CreatedAt) || q.Until.After(q.CreatedAt.Add(time.Duration(q.DurationMinutes)*time.Minute)) || !q.ValidUntil.Equal(minTodoWaitDeadline(q.CreatedAt.Add(5*time.Minute), q.Until)) || !q.AllowLocalReminder {
		return app.NativeTodoReminderWaitView{}, errInvalid("请核对原授权、原等待编号、绝对窗口、摘要并明确同意一次本机检查")
	}
	controller := &service.api.nativeSignalWatch
	runCtx, owner, err := controller.begin(ctx, q.WaitID, q.ReviewDigest)
	if err != nil {
		return app.NativeTodoReminderWaitView{}, err
	}
	defer controller.finish(owner)
	r, err := service.api.service.StartNativeTodoReminderWait(runCtx, "", q)
	if err != nil {
		return app.NativeTodoReminderWaitView{}, errInvalid("原前台等待结果暂无法核对，请手动读取原等待编号，不要重复启动")
	}
	return r, nil
}
func minTodoWaitDeadline(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func (service *Service) ReadPersonalTodoReminderWaitStatusNative(ctx context.Context, id string) (app.NativeTodoReminderWaitView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderWaitView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderWaitView{}, err
	}
	if !nativeTodoReminderWaitID.MatchString(id) {
		return app.NativeTodoReminderWaitView{}, errInvalid("原前台等待编号无效")
	}
	if live, ok := service.api.nativeSignalWatch.live(id); ok {
		return app.NativeTodoReminderWaitView{WaitID: id, ReviewDigest: live.ReviewDigest, Status: live.Status}, nil
	}
	r, err := service.api.service.ReadNativeTodoReminderWaitStatus(ctx, "", id)
	if err != nil {
		return app.NativeTodoReminderWaitView{}, errInvalid("原等待回执暂无法核对")
	}
	return r, nil
}

// RequestPersonalTodoReminderWaitStopNative 仅请求停止当前现场等候，不撤销原提醒委托。
func (service *Service) RequestPersonalTodoReminderWaitStopNative(ctx context.Context, q NativeTodoReminderWaitStopRequest) (app.NativeTodoReminderWaitView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoReminderWaitView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoReminderWaitView{}, err
	}
	if !nativeTodoReminderWaitID.MatchString(q.WaitID) || !contract.ValidEvidenceDigest(q.ReviewDigest) {
		return app.NativeTodoReminderWaitView{}, errInvalid("请核对原等待编号与确认摘要")
	}
	if _, err := service.api.nativeSignalWatch.stop(q.WaitID, q.ReviewDigest); err != nil {
		return app.NativeTodoReminderWaitView{}, errInvalid("当前宿主没有这一确切等待，请手动冷读原编号")
	}
	return app.NativeTodoReminderWaitView{WaitID: q.WaitID, ReviewDigest: q.ReviewDigest, Status: "stopping"}, nil
}
