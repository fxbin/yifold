package desktop

import (
	"context"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func nativePersonalChatMemoryRequestOK(q app.NativePersonalChatMemoryRequest) bool {
	return nativePersonalChatTurnTargetOK(q.ChatID, q.RunID) && nativePersonalMemoryRole(q.Role) && contract.ValidEvidenceDigest(q.HistoryDigest)
}

// PreviewPersonalChatMemoryNative 只读取用户明确指定的已核对原话与同角色记忆版本。
func (service *Service) PreviewPersonalChatMemoryNative(ctx context.Context, q app.NativePersonalChatMemoryRequest) (app.NativePersonalChatMemoryPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatMemoryPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatMemoryPreview{}, err
	}
	if !nativePersonalChatMemoryRequestOK(q) {
		return app.NativePersonalChatMemoryPreview{}, errInvalid("请核对原个人对话、原轮次、角色及完整历史摘要")
	}
	r, err := service.api.service.PreviewNativePersonalChatMemory(ctx, "", q)
	if err != nil {
		return app.NativePersonalChatMemoryPreview{}, errInvalid("原用户自述或该角色记忆暂无法核对")
	}
	return r, nil
}

// ConfirmPersonalChatMemoryNative 仅确认原候选本机记忆保存，不执行模型请求或续问。
func (service *Service) ConfirmPersonalChatMemoryNative(ctx context.Context, q app.NativePersonalChatMemoryConfirmRequest) (app.NativePersonalChatMemoryReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatMemoryReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatMemoryReceipt{}, err
	}
	if !nativePersonalChatMemoryRequestOK(q.NativePersonalChatMemoryRequest) || !nativePersonalRecordID.MatchString(q.RecordID) || !contract.ValidEvidenceDigest(q.BaseDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.ReviewDigest == q.BaseDigest || q.ReviewDigest == q.HistoryDigest || q.ReviewedAt.IsZero() || !q.ValidUntil.Equal(q.ReviewedAt.Add(5*time.Minute)) || !q.AllowMemorySave {
		return app.NativePersonalChatMemoryReceipt{}, errInvalid("请核对原自述、角色、原编号、资料版本、期限及本机保存授权")
	}
	r, err := service.api.service.ConfirmNativePersonalChatMemory(ctx, "", q)
	if err != nil {
		return app.NativePersonalChatMemoryReceipt{}, errInvalid("本机记忆保存结果暂无法核对；请手动查看该角色的原记录编号，不要重复确认")
	}
	return r, nil
}
