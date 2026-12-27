package desktop

import (
	"context"
	"os"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeDiscoverySendPlanRequest 只核对已经明确选中的材料和离线预览摘要。
type NativeDiscoverySendPlanRequest struct {
	NativeSelectedDiscoveryPreviewRequest
	InputDigest  string `json:"input_digest"`
	ReviewDigest string `json:"review_digest"`
}

// ReviewSelectedDiscoverySendPlanNative 只核对用户级连接元数据、两阶段预算和在档准入。
// 不解析凭据、不探测、不构造 Provider、不写任何运行状态。
func (service *Service) ReviewSelectedDiscoverySendPlanNative(ctx context.Context, request NativeDiscoverySendPlanRequest) (app.DiscoverySendPlan, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoverySendPlan{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoverySendPlan{}, err
	}
	chosen, err := request.selection()
	if err != nil {
		return app.DiscoverySendPlan{}, err
	}
	if !contract.ValidEvidenceDigest(request.InputDigest) || !contract.ValidEvidenceDigest(request.ReviewDigest) {
		return app.DiscoverySendPlan{}, errInvalid("请先核对明确选择的离线材料和摘要")
	}
	selection := app.DiscoverySelection{SignalReviewRequest: chosen.SignalReviewRequest, DecisionVersion: chosen.DecisionVersion, CaseID: request.CaseID, CounterexampleID: request.CounterexampleID}
	q := app.DiscoverySendPlanRequest{Selection: selection, Trial: request.Trial, InputDigest: request.InputDigest, ReviewDigest: request.ReviewDigest}
	// 仅对仍与用户离线预览一致的材料读取连接元数据；App 在装配后会再次核对。
	offline, err := service.api.service.PreviewSelectedDiscoveryOffline(ctx, "", q.Trial, q.Selection)
	if err != nil || offline.InputDigest != q.InputDigest || offline.ReviewDigest != q.ReviewDigest {
		return app.DiscoverySendPlan{}, errInvalid("当前材料或核对摘要已失效，请重新核对")
	}
	var base *config.Config
	name := "invalid_connector"
	if cfg, loadErr := config.LoadAssistantBaseForReview(); loadErr == nil {
		base = &cfg
		name = "configured"
	} else if os.IsNotExist(loadErr) {
		name = "missing_connector"
	}
	view, err := service.api.service.ReviewSelectedDiscoverySendPlan(ctx, "", q, base, name)
	if err != nil {
		return app.DiscoverySendPlan{}, errInvalid("当前材料或核对摘要已失效，请重新核对")
	}
	return view, nil
}
