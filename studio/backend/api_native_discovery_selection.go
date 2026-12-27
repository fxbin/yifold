package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
)

// NativeDiscoverySelectionChoicesRequest 精确绑定当前信号核对与跟进决定。
type NativeDiscoverySelectionChoicesRequest struct {
	NativeSignalReviewRequest
	DecisionVersion *uint64 `json:"decision_version"`
}

// NativeSelectedDiscoveryPreviewRequest 只接受明确选定的五类材料和试验名称。
type NativeSelectedDiscoveryPreviewRequest struct {
	NativeDiscoverySelectionChoicesRequest
	Trial            string `json:"trial"`
	CaseID           string `json:"case_id"`
	CounterexampleID string `json:"counterexample_id"`
}

func (r NativeDiscoverySelectionChoicesRequest) selection() (app.DiscoveryFollowupRequest, error) {
	if r.DecisionVersion == nil || *r.DecisionVersion == 0 || r.ConstraintID == "" {
		return app.DiscoveryFollowupRequest{}, errInvalid("请明确选择有效跟进决定及约束资料")
	}
	return app.DiscoveryFollowupRequest{SignalReviewRequest: r.NativeSignalReviewRequest.review(), DecisionVersion: *r.DecisionVersion}, nil
}

// ReadSelectedDiscoveryChoicesNative 只在用户明确打开有效跟进范围后读取最小候选。
func (service *Service) ReadSelectedDiscoveryChoicesNative(ctx context.Context, request NativeDiscoverySelectionChoicesRequest) (app.DiscoveryEvidenceChoices, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryEvidenceChoices{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryEvidenceChoices{}, err
	}
	q, err := request.selection()
	if err != nil {
		return app.DiscoveryEvidenceChoices{}, err
	}
	view, err := service.api.service.SelectedDiscoveryChoices(ctx, "", q)
	if err != nil {
		return app.DiscoveryEvidenceChoices{}, errInvalid("原跟进决定或候选资料已失效，请重新核对")
	}
	return view, nil
}

// PreviewSelectedDiscoveryNative 仅离线核对明确五类材料，不发模型、不写入、不授权执行。
func (service *Service) PreviewSelectedDiscoveryNative(ctx context.Context, request NativeSelectedDiscoveryPreviewRequest) (app.DiscoveryOfflinePreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryOfflinePreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryOfflinePreview{}, err
	}
	q, err := request.selection()
	if err != nil {
		return app.DiscoveryOfflinePreview{}, err
	}
	selection := app.DiscoverySelection{SignalReviewRequest: q.SignalReviewRequest, DecisionVersion: q.DecisionVersion, CaseID: request.CaseID, CounterexampleID: request.CounterexampleID}
	view, err := service.api.service.PreviewSelectedDiscoveryOffline(ctx, "", request.Trial, selection)
	if err != nil {
		return app.DiscoveryOfflinePreview{}, errInvalid("明确选择的材料或跟进决定无法核对，请重新选择")
	}
	return view, nil
}
