package desktop

import (
	"context"
	"os"
	"regexp"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

var nativeAssistantProbeID = regexp.MustCompile(`^probe_[0-9a-f]{32}$`)

type NativeAssistantProbeConfirmRequest struct {
	ProbeID       string `json:"probe_id"`
	PreviewDigest string `json:"preview_digest"`
}

func nativeAssistantProbeConfig() (*config.Config, string) {
	cfg, err := config.LoadAssistantBaseForReview()
	if err == nil {
		return &cfg, "configured"
	}
	if os.IsNotExist(err) {
		return nil, "missing_connector"
	}
	return nil, "invalid_connector"
}

// Preview 不读凭据、不写入状态、不构造客户端。
func (service *Service) PreviewAssistantProbeNative(ctx context.Context) (app.AssistantProbePlan, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.AssistantProbePlan{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.AssistantProbePlan{}, err
	}
	cfg, status := nativeAssistantProbeConfig()
	plan, err := service.api.service.ReviewAssistantProbe(ctx, "", "", cfg, status)
	if err != nil {
		return app.AssistantProbePlan{}, errInvalid("助手连接诊断预览不可用")
	}
	return plan, nil
}

// Confirm 仅接受本次独立合成诊断的编号及摘要，不接受任意配置或个人材料。
func (service *Service) ConfirmAssistantProbeNative(ctx context.Context, request NativeAssistantProbeConfirmRequest) (app.AssistantProbeReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.AssistantProbeReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.AssistantProbeReceipt{}, err
	}
	if !nativeAssistantProbeID.MatchString(request.ProbeID) || !contract.ValidEvidenceDigest(request.PreviewDigest) {
		return app.AssistantProbeReceipt{}, errInvalid("助手连接诊断确认编号或摘要无效")
	}
	cfg, status := nativeAssistantProbeConfig()
	receipt, err := service.api.service.ConfirmAssistantProbe(ctx, "", request.ProbeID, request.PreviewDigest, cfg, status)
	if err != nil {
		return app.AssistantProbeReceipt{}, errInvalid("助手连接诊断结果未确认；请只核对原编号")
	}
	return receipt, nil
}

// Status 只冷读用户指定的原编号，不读取连接配置或重新发送。
func (service *Service) ReadAssistantProbeStatusNative(ctx context.Context, probeID string) (app.AssistantProbeReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.AssistantProbeReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.AssistantProbeReceipt{}, err
	}
	if !nativeAssistantProbeID.MatchString(probeID) {
		return app.AssistantProbeReceipt{}, errInvalid("助手连接诊断编号无效")
	}
	receipt, err := service.api.service.ReadAssistantProbeStatus(ctx, "", probeID)
	if err != nil {
		return app.AssistantProbeReceipt{}, errInvalid("助手连接诊断回执不可核对；不得重新发送")
	}
	return receipt, nil
}
