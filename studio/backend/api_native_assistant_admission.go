package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativeAssistantAdmissionConfirmRequest struct {
	ProbeID      string `json:"probe_id"`
	ReviewDigest string `json:"review_digest"`
}

// Preview reads only the original strict probe decision evidence and current
// user connector; a successful probe does not automatically admit anything.
func (service *Service) PreviewAssistantAdmissionNative(ctx context.Context, probeID string) (app.AssistantAdmissionPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.AssistantAdmissionPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.AssistantAdmissionPreview{}, err
	}
	if !nativeAssistantProbeID.MatchString(probeID) {
		return app.AssistantAdmissionPreview{}, errInvalid("助手模型准入原探测编号无效")
	}
	cfg, status := nativeAssistantProbeConfig()
	plan, err := service.api.service.ReviewAssistantAdmission(ctx, "", probeID, cfg, status)
	if err != nil {
		return app.AssistantAdmissionPreview{}, errInvalid("助手模型准入核对不可用")
	}
	return plan, nil
}
func (service *Service) ConfirmAssistantAdmissionNative(ctx context.Context, request NativeAssistantAdmissionConfirmRequest) (app.AssistantAdmissionView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.AssistantAdmissionView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.AssistantAdmissionView{}, err
	}
	if !nativeAssistantProbeID.MatchString(request.ProbeID) || !contract.ValidEvidenceDigest(request.ReviewDigest) {
		return app.AssistantAdmissionView{}, errInvalid("助手模型准入确认编号或摘要无效")
	}
	cfg, status := nativeAssistantProbeConfig()
	receipt, err := service.api.service.ConfirmAssistantAdmission(ctx, "", request.ProbeID, request.ReviewDigest, cfg, status)
	if err != nil {
		return app.AssistantAdmissionView{}, errInvalid("准入结果未确认；请只核对原编号")
	}
	return receipt, nil
}
func (service *Service) ReadAssistantAdmissionStatusNative(ctx context.Context, probeID string) (app.AssistantAdmissionView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.AssistantAdmissionView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.AssistantAdmissionView{}, err
	}
	if !nativeAssistantProbeID.MatchString(probeID) {
		return app.AssistantAdmissionView{}, errInvalid("助手模型准入原探测编号无效")
	}
	receipt, err := service.api.service.ReadAssistantAdmissionStatus(ctx, "", probeID)
	if err != nil {
		return app.AssistantAdmissionView{}, errInvalid("原准入决定不可核对；不得重复提交")
	}
	return receipt, nil
}
