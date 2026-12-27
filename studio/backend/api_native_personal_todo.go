package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func nativeTodoAddRequestOK(q app.NativeTodoAddRequest) bool {
	return contract.ValidEvidenceDigest(q.BaseDigest) && nativePublicSourceTextOK(q.Text, 1024) && (q.DueAt == nil || !q.DueAt.IsZero())
}
func nativeTodoCompleteRequestOK(q app.NativeTodoCompleteRequest) bool {
	return contract.ValidEvidenceDigest(q.BaseDigest) && nativePersonalRecordID.MatchString(q.RecordID)
}

// ListPersonalTodosNative 只读取固定内置 organizer 的本机待办，不读取外部日历。
func (service *Service) ListPersonalTodosNative(ctx context.Context) (app.NativeTodoList, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoList{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoList{}, err
	}
	r, err := service.api.service.ListNativePersonalTodos(ctx, "")
	if err != nil {
		return app.NativeTodoList{}, errInvalid("本机待办暂无法核对，不表示没有待办")
	}
	return r, nil
}

func (service *Service) PreviewPersonalTodoAddNative(ctx context.Context, q app.NativeTodoAddRequest) (app.NativeTodoAddPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoAddPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoAddPreview{}, err
	}
	if !nativeTodoAddRequestOK(q) {
		return app.NativeTodoAddPreview{}, errInvalid("请核对本机待办资料版本、单行正文及可选截止")
	}
	r, err := service.api.service.PreviewNativeTodoAdd(ctx, "", q)
	if err != nil {
		return app.NativeTodoAddPreview{}, errInvalid("原待办版本或当前内容无法核对")
	}
	return r, nil
}

func (service *Service) ConfirmPersonalTodoAddNative(ctx context.Context, q app.NativeTodoAddConfirmRequest) (app.NativeTodoChangeReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoChangeReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoChangeReceipt{}, err
	}
	if !nativeTodoAddRequestOK(q.NativeTodoAddRequest) || !nativePersonalRecordID.MatchString(q.RecordID) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.BaseDigest == q.ReviewDigest || q.CreatedAt.IsZero() || q.ValidUntil.IsZero() {
		return app.NativeTodoChangeReceipt{}, errInvalid("请确认原待办预览编号、资料版本、期限及核对摘要")
	}
	r, err := service.api.service.ConfirmNativeTodoAdd(ctx, "", q)
	if err != nil {
		return app.NativeTodoChangeReceipt{}, errInvalid("新增结果需核对，请手动读取原拟新增编号，不要重复创建")
	}
	return r, nil
}

func (service *Service) PreviewPersonalTodoCompleteNative(ctx context.Context, q app.NativeTodoCompleteRequest) (app.NativeTodoCompletePreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoCompletePreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoCompletePreview{}, err
	}
	if !nativeTodoCompleteRequestOK(q) {
		return app.NativeTodoCompletePreview{}, errInvalid("请核对原本机待办编号及资料版本")
	}
	r, err := service.api.service.PreviewNativeTodoComplete(ctx, "", q)
	if err != nil {
		return app.NativeTodoCompletePreview{}, errInvalid("原待办或当前资料版本无法核对")
	}
	return r, nil
}

// ConfirmPersonalTodoCompleteNative 仅标记原本机个人待办完成，不操作真实工作任务。
func (service *Service) ConfirmPersonalTodoCompleteNative(ctx context.Context, q app.NativeTodoCompleteConfirmRequest) (app.NativeTodoChangeReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoChangeReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoChangeReceipt{}, err
	}
	if !nativeTodoCompleteRequestOK(q.NativeTodoCompleteRequest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.BaseDigest == q.ReviewDigest || q.ReviewedAt.IsZero() || q.ValidUntil.IsZero() {
		return app.NativeTodoChangeReceipt{}, errInvalid("请确认同一待办、版本、核对摘要和有效期限")
	}
	r, err := service.api.service.ConfirmNativeTodoComplete(ctx, "", q)
	if err != nil {
		return app.NativeTodoChangeReceipt{}, errInvalid("标记完成结果需核对，请手动读取原编号，不要重复操作")
	}
	return r, nil
}

func (service *Service) ReadPersonalTodoStatusNative(ctx context.Context, id string) (app.NativeTodoStatusView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeTodoStatusView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeTodoStatusView{}, err
	}
	if !nativePersonalRecordID.MatchString(id) {
		return app.NativeTodoStatusView{}, errInvalid("原待办编号无效")
	}
	r, err := service.api.service.ReadNativePersonalTodoStatus(ctx, "", id)
	if err != nil {
		return app.NativeTodoStatusView{}, errInvalid("原本机待办状态暂无法核对")
	}
	return r, nil
}
