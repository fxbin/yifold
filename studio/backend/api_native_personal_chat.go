package desktop

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

var nativePersonalChatID = regexp.MustCompile("^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")
var nativePersonalChatRunID = regexp.MustCompile("^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

type NativePersonalChatStopRequest struct {
	ChatID       string `json:"chat_id"`
	ReviewDigest string `json:"review_digest"`
}

func nativePersonalChatRequestOK(q app.NativePersonalChatRequest) bool {
	if q.Role != "organizer" && q.Role != "explorer" {
		return false
	}
	return nativePersonalChatQuestionOK(q.Question)
}

func nativePersonalChatQuestionOK(question string) bool {
	return strings.TrimSpace(question) != "" && len(question) <= app.AssistantQuestionLimit && utf8.ValidString(question) &&
		strings.IndexFunc(question, func(r rune) bool {
			return (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.In(r, unicode.Bidi_Control)
		}) < 0 && string(contract.Redact([]byte(question))) == question
}

// PreviewPersonalChatNative 仅核对固定内置角色、用户独立配置及实际预算，不发送消息。
func (service *Service) PreviewPersonalChatNative(ctx context.Context, q app.NativePersonalChatRequest) (app.NativePersonalChatPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatPreview{}, err
	}
	if !nativePersonalChatRequestOK(q) {
		return app.NativePersonalChatPreview{}, errInvalid("请选择固定个人角色并输入不含凭据的有效问题")
	}
	r, err := service.api.service.PreviewNativePersonalChat(ctx, "", q)
	if err != nil {
		return app.NativePersonalChatPreview{}, errInvalid("本次个人对话配置或准入暂无法核对")
	}
	return r, nil
}

// ConfirmPersonalChatNative 同现场值守共用唯一前台owner，精确原计划明确一次发送。
// 不从工作区、旧会话或其他个人分区补充资料；不后台续跑。
func (service *Service) ConfirmPersonalChatNative(ctx context.Context, q app.NativePersonalChatConfirmRequest) (app.NativePersonalChatView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if !nativePersonalChatRequestOK(q.NativePersonalChatRequest) || !nativePersonalChatID.MatchString(q.ChatID) || !nativePersonalChatRunID.MatchString(q.RunID) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.CreatedAt.IsZero() || q.ValidUntil.IsZero() || !q.AllowModelSend {
		return app.NativePersonalChatView{}, errInvalid("请明确确认原问题、原会话和运行编号、预览期限、摘要及模型发送许可")
	}
	controller := &service.api.nativeSignalWatch
	runCtx, owner, err := controller.begin(ctx, q.ChatID, q.ReviewDigest)
	if err != nil {
		return app.NativePersonalChatView{}, err
	}
	defer controller.finish(owner)
	r, err := service.api.service.ConfirmNativePersonalChat(runCtx, "", q)
	if err != nil {
		return app.NativePersonalChatView{}, errInvalid("个人对话结果需核对，请手动读取原会话编号，不要重复发送")
	}
	return r, nil
}

// RequestPersonalChatStopNative 只对准确现场owner发出取消请求，不声称已经终结。
func (service *Service) RequestPersonalChatStopNative(ctx context.Context, q NativePersonalChatStopRequest) (app.NativePersonalChatView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if !nativePersonalChatID.MatchString(q.ChatID) || !contract.ValidEvidenceDigest(q.ReviewDigest) {
		return app.NativePersonalChatView{}, errInvalid("请核对原会话编号及确认摘要")
	}
	_, err := service.api.nativeSignalWatch.stop(q.ChatID, q.ReviewDigest)
	if err != nil {
		return app.NativePersonalChatView{}, errInvalid("当前宿主没有这一确切的个人对话调用，请手动冷读原编号")
	}
	return app.NativePersonalChatView{ChatID: q.ChatID, ReviewDigest: q.ReviewDigest, Status: "stopping"}, nil
}

func (service *Service) ReadPersonalChatStatusNative(ctx context.Context, id string) (app.NativePersonalChatView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePersonalChatView{}, err
	}
	if !nativePersonalChatID.MatchString(id) {
		return app.NativePersonalChatView{}, errInvalid("原个人对话编号无效")
	}
	if live, ok := service.api.nativeSignalWatch.live(id); ok {
		return app.NativePersonalChatView{ChatID: id, ReviewDigest: live.ReviewDigest, Status: live.Status}, nil
	}
	r, err := service.api.service.ReadNativePersonalChatStatus(ctx, "", id)
	if err != nil {
		return app.NativePersonalChatView{}, errInvalid("原个人对话暂无法核对")
	}
	return r, nil
}
