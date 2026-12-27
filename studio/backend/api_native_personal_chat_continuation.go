package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativePersonalChatTurnReadRequest struct {
	ChatID string `json:"chat_id"`
	RunID  string `json:"run_id"`
}
type NativePersonalChatTurnStopRequest struct {
	NativePersonalChatTurnReadRequest
	ReviewDigest string `json:"review_digest"`
}

func nativePersonalChatTurnTargetOK(chatID, runID string) bool {
	return nativePersonalChatID.MatchString(chatID) && nativePersonalChatRunID.MatchString(runID)
}
func nativePersonalChatContinuationRequestOK(q app.NativePersonalChatContinuationRequest) bool {
	return nativePersonalChatTurnTargetOK(q.ChatID, q.TailRunID) && nativePersonalChatQuestionOK(q.Question)
}

// ReadPersonalChatConversationNative only projects the explicitly requested verified local conversation.
func (service *Service) ReadPersonalChatConversationNative(ctx context.Context, id string) (app.NativePersonalChatConversationView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatConversationView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatConversationView{}, err
	}
	if !nativePersonalChatID.MatchString(id) {
		return app.NativePersonalChatConversationView{}, errInvalid("原个人对话编号无效")
	}
	r, err := service.api.service.ReadNativePersonalChatConversation(ctx, "", id)
	if err != nil {
		return app.NativePersonalChatConversationView{}, errInvalid("原个人对话历史暂无法核对")
	}
	return r, nil
}
func (service *Service) PreviewPersonalChatContinuationNative(ctx context.Context, q app.NativePersonalChatContinuationRequest) (app.NativePersonalChatContinuationPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatContinuationPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatContinuationPreview{}, err
	}
	if !nativePersonalChatContinuationRequestOK(q) {
		return app.NativePersonalChatContinuationPreview{}, errInvalid("请核对原会话、已核尾部及新问题")
	}
	r, err := service.api.service.PreviewNativePersonalChatContinuation(ctx, "", q)
	if err != nil {
		return app.NativePersonalChatContinuationPreview{}, errInvalid("原会话历史或模型计划需要重新核对")
	}
	return r, nil
}

// A continuation shares the same host foreground owner but has a distinct exact chat+run key.
func nativePersonalChatTurnOwnerKey(chatID, runID string) string { return chatID + "/" + runID }
func (service *Service) ConfirmPersonalChatContinuationNative(ctx context.Context, q app.NativePersonalChatContinuationConfirmRequest) (app.NativePersonalChatTurnView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatTurnView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatTurnView{}, err
	}
	if !nativePersonalChatContinuationRequestOK(q.NativePersonalChatContinuationRequest) || !nativePersonalChatRunID.MatchString(q.RunID) || q.RunID == q.TailRunID || !contract.ValidEvidenceDigest(q.HistoryDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.HistoryDigest == q.ReviewDigest || q.CreatedAt.IsZero() || q.ValidUntil.IsZero() || !q.AllowModelSend || !q.AllowHistorySend {
		return app.NativePersonalChatTurnView{}, errInvalid("请明确确认原对话历史、新问题、尾轮和新轮编号、期限及两项发送许可")
	}
	controller := &service.api.nativeSignalWatch
	runCtx, owner, err := controller.begin(ctx, nativePersonalChatTurnOwnerKey(q.ChatID, q.RunID), q.ReviewDigest)
	if err != nil {
		return app.NativePersonalChatTurnView{}, err
	}
	defer controller.finish(owner)
	r, err := service.api.service.ConfirmNativePersonalChatContinuation(runCtx, "", q)
	if err != nil {
		return app.NativePersonalChatTurnView{}, errInvalid("原对话续问结果需要核对，请手动读取原会话及新轮编号，不要重发")
	}
	return r, nil
}

func (service *Service) ReadPersonalChatTurnStatusNative(ctx context.Context, q NativePersonalChatTurnReadRequest) (app.NativePersonalChatTurnView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatTurnView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatTurnView{}, err
	}
	if !nativePersonalChatTurnTargetOK(q.ChatID, q.RunID) {
		return app.NativePersonalChatTurnView{}, errInvalid("原会话及运行编号无效")
	}
	if live, ok := service.api.nativeSignalWatch.live(nativePersonalChatTurnOwnerKey(q.ChatID, q.RunID)); ok {
		return app.NativePersonalChatTurnView{NativePersonalChatView: app.NativePersonalChatView{ChatID: q.ChatID, RunID: q.RunID, ReviewDigest: live.ReviewDigest, Status: live.Status}}, nil
	}
	r, err := service.api.service.ReadNativePersonalChatTurnStatus(ctx, "", q.ChatID, q.RunID)
	if err != nil {
		return app.NativePersonalChatTurnView{}, errInvalid("原会话的这次运行暂无法核对")
	}
	return r, nil
}

func (service *Service) RequestPersonalChatTurnStopNative(ctx context.Context, q NativePersonalChatTurnStopRequest) (app.NativePersonalChatTurnView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatTurnView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatTurnView{}, err
	}
	if !nativePersonalChatTurnTargetOK(q.ChatID, q.RunID) || !contract.ValidEvidenceDigest(q.ReviewDigest) {
		return app.NativePersonalChatTurnView{}, errInvalid("请核对原会话、本次运行及确认摘要")
	}
	_, err := service.api.nativeSignalWatch.stop(nativePersonalChatTurnOwnerKey(q.ChatID, q.RunID), q.ReviewDigest)
	if err != nil {
		return app.NativePersonalChatTurnView{}, errInvalid("当前宿主没有此确切续问调用，请手动核对原编号")
	}
	return app.NativePersonalChatTurnView{NativePersonalChatView: app.NativePersonalChatView{ChatID: q.ChatID, RunID: q.RunID, ReviewDigest: q.ReviewDigest, Status: "stopping"}}, nil
}
