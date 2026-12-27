package desktop

import (
	"context"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

// NativeSignalReviewRequest 仅允许用户明确选择本机待审委托及资料，不提供路径或角色参数。
type NativeSignalReviewRequest struct {
	ID           string `json:"id"`
	Revision     uint64 `json:"revision"`
	IntentID     string `json:"intent_id"`
	SignalID     string `json:"signal_id"`
	ConstraintID string `json:"constraint_id,omitempty"`
}

// NativeSignalDecisionRequest 将用户输入、所见版本以及可选的确认摘要绑定到同一选择。
type NativeSignalDecisionRequest struct {
	NativeSignalReviewRequest
	Choice          string  `json:"choice"`
	Until           string  `json:"until,omitempty"`
	ExpectedVersion *uint64 `json:"expected_version"`
	Confirm         string  `json:"confirm,omitempty"`
}

func (r NativeSignalReviewRequest) review() app.SignalReviewRequest {
	return app.SignalReviewRequest{ID: r.ID, Revision: r.Revision, IntentID: r.IntentID, SignalID: r.SignalID, ConstraintID: r.ConstraintID}
}

func (service *Service) nativeSignalReviewAllowed() error {
	if !nativeAttentionEnabled {
		return errInvalid("仅原生桌面可核对个人信号和决定")
	}
	if service == nil || service.api == nil {
		return errInvalid("本机个人资料服务不可用")
	}
	return nil
}

// ReadSignalReviewChoices 在明确打开待审信号后只读取当前本机角色的合法候选。
func (service *Service) ReadSignalReviewChoices(ctx context.Context, id string) (app.SignalReviewChoices, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SignalReviewChoices{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SignalReviewChoices{}, err
	}
	view, err := service.api.service.SignalReviewChoices(ctx, "", id)
	if err != nil {
		return app.SignalReviewChoices{}, errInvalid("当前信号或候选资料不可用，请重新核对")
	}
	return view, nil
}

// ReviewSignalNative 只读取用户明确选择的资料及该次变化，不记录动作。
func (service *Service) ReviewSignalNative(ctx context.Context, request NativeSignalReviewRequest) (app.SignalReview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SignalReview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SignalReview{}, err
	}
	view, err := service.api.service.ReviewSignal(ctx, request.review())
	if err != nil {
		return app.SignalReview{}, errInvalid("所选信号、目标或约束已失效，请刷新并重新选择")
	}
	return view, nil
}

// SignalDecisionStatusNative 冷读同一选材范围的当前选择，不猜其他决定。
func (service *Service) SignalDecisionStatusNative(ctx context.Context, request NativeSignalReviewRequest) (app.SignalDecisionStatus, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SignalDecisionStatus{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SignalDecisionStatus{}, err
	}
	view, err := service.api.service.SignalDecisionStatus(ctx, request.review())
	if err != nil {
		return app.SignalDecisionStatus{}, errInvalid("当前决定不可核对，请刷新")
	}
	return view, nil
}

// DecideSignalNative 无确认摘要时仅预览；确认时由 App 在原锁与版本内核对。
// 不自动确认变化、不创建任务、不发模型或外部请求。
func (service *Service) DecideSignalNative(ctx context.Context, request NativeSignalDecisionRequest) (app.SignalDecisionPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.SignalDecisionPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.SignalDecisionPreview{}, err
	}
	if request.ExpectedVersion == nil {
		return app.SignalDecisionPreview{}, errInvalid("请明确指定所见决定版本")
	}
	var until time.Time
	if request.Until != "" {
		var err error
		until, err = time.Parse(time.RFC3339, request.Until)
		if err != nil {
			return app.SignalDecisionPreview{}, errInvalid("请选择带时区的有效截止时间")
		}
	}
	q := app.SignalDecisionRequest{SignalReviewRequest: request.review(), Choice: request.Choice, ExpectedVersion: *request.ExpectedVersion, Until: until}
	view, err := service.api.service.DecideSignal(ctx, q, request.Confirm)
	if err != nil {
		return app.SignalDecisionPreview{}, errInvalid("决定未确认；请重新核对当前状态和确认摘要，不要自动重试")
	}
	return view, nil
}
