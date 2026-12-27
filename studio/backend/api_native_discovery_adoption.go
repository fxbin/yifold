package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeDiscoveryAdoptionRequest 明确绑定本机报告、所见修订、候选和工作区。
type NativeDiscoveryAdoptionRequest struct {
	ID               string  `json:"id"`
	Workspace        string  `json:"workspace"`
	Pick             int     `json:"pick"`
	ExpectedRevision *uint64 `json:"expected_revision"`
	ReportDigest     string  `json:"report_digest"`
}

// NativeDiscoveryAdoptionConfirmRequest 必须提供单独的立项预览摘要。
type NativeDiscoveryAdoptionConfirmRequest struct {
	NativeDiscoveryAdoptionRequest
	Confirm string `json:"confirm"`
}

// NativeDiscoveryAdoptionStatusRequest 用明确的报告和工作区查询原始立项回执。
type NativeDiscoveryAdoptionStatusRequest struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
}

func (r NativeDiscoveryAdoptionRequest) adoption() (app.DiscoveryAdoptionRequest, error) {
	if r.ExpectedRevision == nil || !contract.ValidEvidenceDigest(r.ReportDigest) {
		return app.DiscoveryAdoptionRequest{}, errInvalid("请明确选择所见报告修订和摘要")
	}
	return app.DiscoveryAdoptionRequest{ID: r.ID, Workspace: r.Workspace, Pick: r.Pick,
		ExpectedRevision: *r.ExpectedRevision, ReportDigest: r.ReportDigest}, nil
}

// PreviewDiscoveryAdoptionNative 只预览人工选中的试验和明确工作区，无任务写入。
func (service *Service) PreviewDiscoveryAdoptionNative(ctx context.Context, request NativeDiscoveryAdoptionRequest) (app.DiscoveryAdoptionPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryAdoptionPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryAdoptionPreview{}, err
	}
	q, err := request.adoption()
	if err != nil {
		return app.DiscoveryAdoptionPreview{}, err
	}
	view, err := service.api.service.PreviewDiscoveryAdoption(ctx, q)
	if err != nil {
		return app.DiscoveryAdoptionPreview{}, errInvalid("无法核对该试验、报告或工作区，请重新预览")
	}
	return view, nil
}

// ConfirmDiscoveryAdoptionNative 确认后最多创建一项普通本地任务，不保存工作流、不启动执行。
func (service *Service) ConfirmDiscoveryAdoptionNative(ctx context.Context, request NativeDiscoveryAdoptionConfirmRequest) (app.DiscoveryAdoptionView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryAdoptionView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryAdoptionView{}, err
	}
	q, err := request.adoption()
	if err != nil {
		return app.DiscoveryAdoptionView{}, err
	}
	if !contract.ValidEvidenceDigest(request.Confirm) {
		return app.DiscoveryAdoptionView{}, errInvalid("请确认独立的立项预览摘要")
	}
	view, err := service.api.service.ConfirmDiscoveryAdoption(ctx, q, request.Confirm)
	if err != nil {
		return app.DiscoveryAdoptionView{}, errInvalid("立项结果未确认，请手动核对原报告及工作区，不要自动重试")
	}
	return view, nil
}

// ReadDiscoveryAdoptionStatusNative 只核对原报告和明确工作区，不推断或重派任务。
func (service *Service) ReadDiscoveryAdoptionStatusNative(ctx context.Context, request NativeDiscoveryAdoptionStatusRequest) (app.DiscoveryAdoptionView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryAdoptionView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryAdoptionView{}, err
	}
	view, err := service.api.service.DiscoveryAdoptionStatus(ctx, "", request.Workspace, request.ID)
	if err != nil {
		return app.DiscoveryAdoptionView{}, errInvalid("原立项回执无法核对，请检查报告编号和工作区")
	}
	return view, nil
}
