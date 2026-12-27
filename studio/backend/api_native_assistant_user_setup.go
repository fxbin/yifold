// [INPUT]: 原生桌面明确的初始本机连接配置及预览确认。
// [OUTPUT]: 固定静态配置预览/本机创建回执或原摘要冷读。
// [POS]: 不调用原 Setup.Run、工作区加载、探测、凭据或模型。

package desktop

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativeAssistantUserSetupRequest app.AssistantUserSetupRequest

var nativeAssistantUserSetupFields = []string{
	"base_url", "model", "protocol", "api_key_env", "max_input_tokens", "max_output_tokens",
	"max_wall_seconds", "max_cost_usd", "input_usd_per_million", "output_usd_per_million",
}

func (q *NativeAssistantUserSetupRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("初始助手连接预览需要精确连接、变量名称及预算")
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, nativeAssistantUserSetupFields) != nil {
		return invalid
	}
	var decoded app.AssistantUserSetupRequest
	if json.Unmarshal(raw, &decoded) != nil {
		return invalid
	}
	*q = NativeAssistantUserSetupRequest(decoded)
	return nil
}

type NativeAssistantUserSetupConfirmRequest struct {
	NativeAssistantUserSetupRequest
	ConfigDigest    string    `json:"config_digest"`
	ReviewDigest    string    `json:"review_digest"`
	ReviewedAt      time.Time `json:"reviewed_at"`
	ValidUntil      time.Time `json:"valid_until"`
	AllowLocalSetup bool      `json:"allow_local_setup"`
}

func (q *NativeAssistantUserSetupConfirmRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("创建初始助手连接需要原预览及明确本机保存确认")
	fields := append(append([]string{}, nativeAssistantUserSetupFields...),
		"config_digest", "review_digest", "reviewed_at", "valid_until", "allow_local_setup")
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, fields) != nil {
		return invalid
	}
	var decoded app.AssistantUserSetupConfirmRequest
	var original map[string]json.RawMessage
	if json.Unmarshal(raw, &decoded) != nil || json.Unmarshal(raw, &original) != nil ||
		!app.ValidAssistantUserSetupRequest(decoded.AssistantUserSetupRequest) || !decoded.AllowLocalSetup ||
		!contract.ValidEvidenceDigest(decoded.ConfigDigest) || !contract.ValidEvidenceDigest(decoded.ReviewDigest) ||
		decoded.ConfigDigest == decoded.ReviewDigest || decoded.ReviewedAt.IsZero() || decoded.ValidUntil.IsZero() ||
		!decoded.ValidUntil.Equal(decoded.ReviewedAt.Add(5*time.Minute)) {
		return invalid
	}
	for name, at := range map[string]time.Time{"reviewed_at": decoded.ReviewedAt, "valid_until": decoded.ValidUntil} {
		var rawTime string
		if json.Unmarshal(original[name], &rawTime) != nil || rawTime != at.UTC().Format(time.RFC3339Nano) ||
			at.Location() != time.UTC {
			return invalid
		}
	}
	*q = NativeAssistantUserSetupConfirmRequest{
		NativeAssistantUserSetupRequest: NativeAssistantUserSetupRequest(decoded.AssistantUserSetupRequest),
		ConfigDigest:                    decoded.ConfigDigest, ReviewDigest: decoded.ReviewDigest, ReviewedAt: decoded.ReviewedAt,
		ValidUntil: decoded.ValidUntil, AllowLocalSetup: decoded.AllowLocalSetup,
	}
	return nil
}

func (q NativeAssistantUserSetupConfirmRequest) appRequest() app.AssistantUserSetupConfirmRequest {
	return app.AssistantUserSetupConfirmRequest{
		AssistantUserSetupRequest: app.AssistantUserSetupRequest(q.NativeAssistantUserSetupRequest),
		ConfigDigest:              q.ConfigDigest, ReviewDigest: q.ReviewDigest, ReviewedAt: q.ReviewedAt,
		ValidUntil: q.ValidUntil, AllowLocalSetup: q.AllowLocalSetup,
	}
}

type NativeAssistantUserSetupStatusRequest struct {
	ConfigDigest string `json:"config_digest"`
}

func (q *NativeAssistantUserSetupStatusRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("初始助手连接冷读需要原配置摘要")
	if len(raw) > 1024 || nativeGoalMemoryStartExactJSON(raw, []string{"config_digest"}) != nil {
		return invalid
	}
	type plain NativeAssistantUserSetupStatusRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !contract.ValidEvidenceDigest(decoded.ConfigDigest) {
		return invalid
	}
	*q = NativeAssistantUserSetupStatusRequest(decoded)
	return nil
}

// NativeAssistantUserSetupAvailable 不读取文件或配置，也不装配服务。
func (service *Service) NativeAssistantUserSetupAvailable(ctx context.Context) bool {
	return ctx != nil && ctx.Err() == nil && service.nativeSignalReviewAllowed() == nil
}

func (service *Service) PreviewAssistantUserSetupNative(ctx context.Context, q NativeAssistantUserSetupRequest) (app.AssistantUserSetupPreview, error) {
	var empty app.AssistantUserSetupPreview
	if !service.NativeAssistantUserSetupAvailable(ctx) {
		return empty, errInvalid("仅原生桌面可预览初始本机助手连接")
	}
	view, err := service.api.service.PreviewAssistantUserSetup(ctx, app.AssistantUserSetupRequest(q))
	if err != nil || ctx.Err() != nil {
		return empty, errInvalid("初始本机助手连接预览不可用")
	}
	return view, nil
}

func (service *Service) ConfirmAssistantUserSetupNative(ctx context.Context, q NativeAssistantUserSetupConfirmRequest) (app.AssistantUserSetupReceipt, error) {
	var empty app.AssistantUserSetupReceipt
	if !service.NativeAssistantUserSetupAvailable(ctx) {
		return empty, errInvalid("仅原生桌面可明确保存初始本机助手连接")
	}
	view, err := service.api.service.ConfirmAssistantUserSetup(ctx, q.appRequest())
	if err != nil || view.ConfigDigest != q.ConfigDigest || view.Status != "created" && view.Status != "unconfirmed" {
		return empty, errInvalid("初始本机助手连接确认不可用；请勿覆盖现有配置或自动重试")
	}
	return view, nil
}

func (service *Service) ReadAssistantUserSetupStatusNative(ctx context.Context, q NativeAssistantUserSetupStatusRequest) (app.AssistantUserSetupReceipt, error) {
	var empty app.AssistantUserSetupReceipt
	if !service.NativeAssistantUserSetupAvailable(ctx) || !contract.ValidEvidenceDigest(q.ConfigDigest) {
		return empty, errInvalid("仅原生桌面可核对初始助手连接的原配置摘要")
	}
	view, err := service.api.service.ReadAssistantUserSetupStatus(ctx, q.ConfigDigest)
	if err != nil || ctx.Err() != nil || view.ConfigDigest != q.ConfigDigest {
		return empty, errInvalid("原初始助手连接摘要暂无法核对")
	}
	switch view.Status {
	case "matching", "other", "absent", "unconfirmed":
		return view, nil
	default:
		return empty, errInvalid("原初始助手连接摘要暂无法核对")
	}
}
