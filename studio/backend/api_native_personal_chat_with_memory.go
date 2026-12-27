package desktop

import (
	"context"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func nativePersonalChatWithMemoryRequestOK(q app.NativePersonalChatWithMemoryRequest) bool {
	return nativePersonalChatRequestOK(q.NativePersonalChatRequest) && nativePersonalRecordID.MatchString(q.MemoryID) && contract.ValidEvidenceDigest(q.BaseDigest)
}

// PreviewPersonalChatWithMemoryNative 仅审阅用户手选的一条同角色记忆和本次新问题。
func (service *Service) PreviewPersonalChatWithMemoryNative(ctx context.Context, q app.NativePersonalChatWithMemoryRequest) (app.NativePersonalChatWithMemoryPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatWithMemoryPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatWithMemoryPreview{}, err
	}
	if !nativePersonalChatWithMemoryRequestOK(q) {
		return app.NativePersonalChatWithMemoryPreview{}, errInvalid("请核对同一角色、原记忆编号及版本、本次新问题")
	}
	r, err := service.api.service.PreviewNativePersonalChatWithMemory(ctx, "", q)
	if err != nil {
		return app.NativePersonalChatWithMemoryPreview{}, errInvalid("原记忆或模型计划暂无法核对")
	}
	return r, nil
}

// ConfirmPersonalChatWithMemoryNative 使用现有首轮现场 owner，保留原编号冷读和停止语义。
func (service *Service) ConfirmPersonalChatWithMemoryNative(ctx context.Context, q app.NativePersonalChatWithMemoryConfirmRequest) (app.NativePersonalChatView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if !nativePersonalChatWithMemoryRequestOK(q.NativePersonalChatWithMemoryRequest) || !nativePersonalChatID.MatchString(q.ChatID) || !nativePersonalChatRunID.MatchString(q.RunID) || !contract.ValidEvidenceDigest(q.ReviewDigest) || !contract.ValidEvidenceDigest(q.MemoryDigest) || q.ReviewDigest == q.MemoryDigest || q.ReviewDigest == q.BaseDigest || q.MemoryDigest == q.BaseDigest || q.CreatedAt.IsZero() || !q.ValidUntil.Equal(q.CreatedAt.Add(5*time.Minute)) || !q.AllowModelSend || !q.AllowMemorySend {
		return app.NativePersonalChatView{}, errInvalid("请核对原记忆、版本、新问题、两个编号及期限，并分别确认记忆和模型发送")
	}
	controller := &service.api.nativeSignalWatch
	runCtx, owner, err := controller.begin(ctx, q.ChatID, q.ReviewDigest)
	if err != nil {
		return app.NativePersonalChatView{}, err
	}
	defer controller.finish(owner)
	r, err := service.api.service.ConfirmNativePersonalChatWithMemory(runCtx, "", q)
	if err != nil {
		return app.NativePersonalChatView{}, errInvalid("原对话结果需要核对，请手动读取原编号，不要重复发送")
	}
	return r, nil
}
