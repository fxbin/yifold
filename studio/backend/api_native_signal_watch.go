package desktop

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

var nativeSignalWatchID = regexp.MustCompile("^watch_[0-9a-f]{64}$")

type NativeSignalWatchStopRequest struct {
	WatchID      string `json:"watch_id"`
	ReviewDigest string `json:"review_digest"`
}

// 只表示当前宿主中尚未结算的前台调用，不作为持久运行事实。
type nativeSignalWatchRun struct {
	id, proof string
	cancel    context.CancelFunc
	done      chan struct{}
	stopping  bool
}
type nativeSignalWatchControl struct {
	mu      sync.Mutex
	active  *nativeSignalWatchRun
	closing bool
}

func (c *nativeSignalWatchControl) begin(ctx context.Context, id, proof string) (context.Context, *nativeSignalWatchRun, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.active != nil || ctx.Err() != nil {
		return nil, nil, errInvalid("已有个人前台操作或宿主正在退出，请核对原编号")
	}
	runCtx, cancel := context.WithCancel(ctx)
	run := &nativeSignalWatchRun{id: id, proof: proof, cancel: cancel, done: make(chan struct{})}
	c.active = run
	return runCtx, run, nil
}
func (c *nativeSignalWatchControl) finish(run *nativeSignalWatchRun) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == run {
		run.cancel()
		c.active = nil
		close(run.done)
	}
}
func (c *nativeSignalWatchControl) stop(id, proof string) (app.NativeSignalWatchView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.active
	if run == nil || run.id != id || run.proof != proof {
		return app.NativeSignalWatchView{}, errInvalid("找不到这一确切的前台值守调用，请手动冷读原编号")
	}
	run.stopping = true
	run.cancel()
	return app.NativeSignalWatchView{WatchID: id, ReviewDigest: proof, Status: "stopping"}, nil
}
func (c *nativeSignalWatchControl) live(id string) (app.NativeSignalWatchView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == nil || c.active.id != id {
		return app.NativeSignalWatchView{}, false
	}
	status := "running"
	if c.active.stopping {
		status = "stopping"
	}
	return app.NativeSignalWatchView{WatchID: id, ReviewDigest: c.active.proof, Status: status}, true
}
func (c *nativeSignalWatchControl) cancelCurrent(closeHost bool) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if closeHost {
		c.closing = true
	}
	if c.active == nil {
		return nil
	}
	c.active.stopping = true
	c.active.cancel()
	return c.active.done
}
func waitNativeSignalWatch(done <-chan struct{}, until time.Time) error {
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	default:
	}
	if !time.Now().Before(until) {
		return errors.New("前台值守退出结果需重新核对")
	}
	timer := time.NewTimer(time.Until(until))
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		return errors.New("前台值守退出结果需重新核对")
	}
}

// CancelNativeSignalWatch 由原生窗口关闭事件调用；同时取消共享现场owner的个人对话，不暴露到 bindings。
func (api *API) CancelNativeSignalWatch() {
	if api != nil {
		api.nativeSignalWatch.cancelCurrent(false)
	}
}

func nativeSignalWatchRequestOK(q app.NativeSignalWatchRequest) bool {
	return nativeSignalControlTargetOK(q.MandateID, q.Revision) && q.DurationMinutes >= 1 && q.DurationMinutes <= 1440 && q.MaxChecks >= 1 && q.MaxChecks <= 8 && q.Revision <= maxNativeMandateRevision-uint64(q.MaxChecks)
}
func (service *Service) PreviewSignalWatchNative(ctx context.Context, q app.NativeSignalWatchRequest) (app.NativeSignalWatchPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalWatchPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalWatchPreview{}, err
	}
	if !nativeSignalWatchRequestOK(q) {
		return app.NativeSignalWatchPreview{}, errInvalid("请选择原委托修订及有限的值守期限和次数")
	}
	r, err := service.api.service.PreviewNativeSignalWatch(ctx, "", q)
	if err != nil {
		return app.NativeSignalWatchPreview{}, errInvalid("原委托或本次值守范围无法核对")
	}
	return r, nil
}

// StartSignalWatchNative 只运行当前前台调用，退出时清理实际 owner。不转交后台或安装服务。
func (service *Service) StartSignalWatchNative(ctx context.Context, q app.NativeSignalWatchStartRequest) (app.NativeSignalWatchView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalWatchView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalWatchView{}, err
	}
	if !nativeSignalWatchRequestOK(q.NativeSignalWatchRequest) || !q.AllowPublicRead || !nativeSignalWatchID.MatchString(q.WatchID) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.CreatedAt.IsZero() || q.Until.IsZero() || q.ValidUntil.IsZero() {
		return app.NativeSignalWatchView{}, errInvalid("请核对原值守编号、绝对期限、次数、摘要及明确的公开读取许可")
	}
	controller := &service.api.nativeSignalWatch
	runCtx, run, err := controller.begin(ctx, q.WatchID, q.ReviewDigest)
	if err != nil {
		return app.NativeSignalWatchView{}, err
	}
	defer controller.finish(run)
	r, err := service.api.service.WatchNativeSignalTrack(runCtx, "", q)
	if err != nil {
		return app.NativeSignalWatchView{}, errInvalid("此次值守结果需要核对，请手动冷读原编号，不要重复启动")
	}
	return r, nil
}

func (service *Service) RequestSignalWatchStopNative(ctx context.Context, q NativeSignalWatchStopRequest) (app.NativeSignalWatchView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalWatchView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalWatchView{}, err
	}
	if !nativeSignalWatchID.MatchString(q.WatchID) || !contract.ValidEvidenceDigest(q.ReviewDigest) {
		return app.NativeSignalWatchView{}, errInvalid("请核对原值守编号及确认摘要")
	}
	return service.api.nativeSignalWatch.stop(q.WatchID, q.ReviewDigest)
}

func (service *Service) ReadSignalWatchStatusNative(ctx context.Context, id string) (app.NativeSignalWatchView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalWatchView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalWatchView{}, err
	}
	if !nativeSignalWatchID.MatchString(id) {
		return app.NativeSignalWatchView{}, errInvalid("原值守编号无效")
	}
	if live, ok := service.api.nativeSignalWatch.live(id); ok {
		return live, nil
	}
	r, err := service.api.service.ReadNativeSignalWatchStatus(ctx, "", id)
	if err != nil {
		return app.NativeSignalWatchView{}, errInvalid("原值守回执暂无法核对")
	}
	return r, nil
}
