package desktop

import (
	"context"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeBoundSignalRequest 取材只选择已经授权的委托和修订，不暴露任意地址输入。
type NativeBoundSignalRequest struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision"`
	Confirm  string `json:"confirm,omitempty"`
}

// NativeSignalFollowupRequest 由用户明确选择本地待办的内容、期限与现有决定版本。
type NativeSignalFollowupRequest struct {
	NativeSignalReviewRequest
	DecisionVersion *uint64 `json:"decision_version"`
	Text            string  `json:"text"`
	Due             string  `json:"due"`
	Confirm         string  `json:"confirm,omitempty"`
}

// ReadSignalSourceHintNative 只读取当前委托已绑定的公开来源，不访问网页。
func (service *Service) ReadSignalSourceHintNative(ctx context.Context, id string, revision uint64) (app.SignalSourceHint, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SignalSourceHint{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SignalSourceHint{}, err
	}
	hint, err := service.api.service.SignalSourceHint(ctx, "", id, revision)
	if err != nil {
		return app.SignalSourceHint{}, errInvalid("当前委托或原公开来源已失效，请重新核对")
	}
	return hint, nil
}

// ReadBoundSignalSourceNative 只有用户主动调用才读取已绑定的原址；无摘要仅预览，有摘要再读取并确认。
// 服务器模式、错修订、错误摘要或失效来源均在尝试取材前拒绝。
func (service *Service) ReadBoundSignalSourceNative(ctx context.Context, request NativeBoundSignalRequest) (app.SourceExcerpt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SourceExcerpt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SourceExcerpt{}, err
	}
	hint, err := service.api.service.SignalSourceHint(ctx, "", request.ID, request.Revision)
	if err != nil {
		return app.SourceExcerpt{}, errInvalid("当前委托或原公开来源已失效，请刷新")
	}
	if request.Confirm != "" && (!contract.ValidEvidenceDigest(request.Confirm) || request.Confirm != hint.Digest) {
		return app.SourceExcerpt{}, errInvalid("确认摘要与本次待审变化不一致，请重新核对")
	}
	item, err := service.api.service.ReadBoundSignalSource(ctx, "", request.ID, request.Revision, request.Confirm)
	if err != nil {
		return app.SourceExcerpt{}, errInvalid("无法确认当前公开摘录；可能已发生变化，请重新核对，不自动重试")
	}
	return item, nil
}

// PrepareSignalFollowupNative 使用本机有效的事件级跟进决定预览或明确确认一次本地待办。
func (service *Service) PrepareSignalFollowupNative(ctx context.Context, request NativeSignalFollowupRequest) (app.SignalFollowupView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SignalFollowupView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SignalFollowupView{}, err
	}
	if request.DecisionVersion == nil || *request.DecisionVersion == 0 {
		return app.SignalFollowupView{}, errInvalid("请明确指定有效跟进决定版本")
	}
	due, err := time.Parse(time.RFC3339, request.Due)
	if err != nil {
		return app.SignalFollowupView{}, errInvalid("请选择带时区的有效待办截止时间")
	}
	q := app.SignalFollowupRequest{SignalReviewRequest: request.review(), DecisionVersion: *request.DecisionVersion, Text: request.Text, Due: due}
	view, err := service.api.service.PrepareSignalFollowup(ctx, q, request.Confirm)
	if err != nil {
		return app.SignalFollowupView{}, errInvalid("跟进写入未确认，请核对原回执；不要自动重派")
	}
	return view, nil
}

// ReadSignalFollowupStatusNative 冷读指定的本地跟进回执，不显示任务正文、不执行任务。
func (service *Service) ReadSignalFollowupStatusNative(ctx context.Context, id string) (app.SignalFollowupView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SignalFollowupView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SignalFollowupView{}, err
	}
	view, err := service.api.service.SignalFollowupStatus(ctx, "", id)
	if err != nil {
		return app.SignalFollowupView{}, errInvalid("跟进回执无法核对，请刷新，不要重派")
	}
	return view, nil
}
