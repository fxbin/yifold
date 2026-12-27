package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeDiscoveryChoiceRequest 仅针对明确展示过的报告修订记录用户选择。
type NativeDiscoveryChoiceRequest struct {
	ID               string  `json:"id"`
	Action           string  `json:"action"`
	Reason           string  `json:"reason,omitempty"`
	ExpectedRevision *uint64 `json:"expected_revision"`
	Confirm          string  `json:"confirm"`
}

// ReadDiscoveryReportNative 仅原生桌面按明确编号冷读报告，不读取其他报告或启动模型。
func (service *Service) ReadDiscoveryReportNative(ctx context.Context, id string) (app.DiscoveryReviewView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryReviewView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryReviewView{}, err
	}
	view, err := service.api.service.ReviewDiscoveryReport(ctx, "", id)
	if err != nil {
		return app.DiscoveryReviewView{}, errInvalid("原探索报告无法核对，请确认编号和本机记录")
	}
	return view, nil
}

// ChooseDiscoveryNative 只记录用户明确的搁置或重开决定，不创建任务、不启动模型。
func (service *Service) ChooseDiscoveryNative(ctx context.Context, request NativeDiscoveryChoiceRequest) (app.DiscoveryReviewView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryReviewView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryReviewView{}, err
	}
	if request.ExpectedRevision == nil || !contract.ValidEvidenceDigest(request.Confirm) {
		return app.DiscoveryReviewView{}, errInvalid("请明确核对报告版本和确认摘要")
	}
	report, err := service.api.service.ChooseDiscovery(ctx, app.DiscoveryChoiceRequest{
		ID: request.ID, Action: request.Action, Reason: request.Reason,
		ExpectedRevision: *request.ExpectedRevision, Confirm: request.Confirm,
	})
	if err != nil {
		return app.DiscoveryReviewView{}, errInvalid("报告选择未确认，请手动冷读原报告，不要自动重试")
	}
	// 选择已可能持久化。再次冷读若失败或出现后续选择，绝不把旧视图作为成功回执。
	view, err := service.api.service.ReviewDiscoveryReport(ctx, "", request.ID)
	if err != nil || view.ID != report.ID || view.Phase != report.Phase ||
		view.ChoiceRevision != report.ChoiceRevision || view.ChoiceReason != report.ChoiceReason ||
		view.ReportDigest != report.Digest {
		return app.DiscoveryReviewView{}, errInvalid("报告选择结果仍需核对，请手动冷读原报告，不要自动重试")
	}
	return view, nil
}
