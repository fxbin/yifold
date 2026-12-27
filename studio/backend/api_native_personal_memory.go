// Native-only personal memory management. User selects a fixed builtin role;
// no workspace, arbitrary role file, model, credential, or automatic recall.
package desktop

import (
	"context"
	"regexp"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

var nativePersonalRecordID = regexp.MustCompile(`^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func nativePersonalMemoryRole(role string) bool { return role == "explorer" || role == "organizer" }

type NativePersonalMemoryConfirmRequest struct {
	app.PersonalMemoryChangeRequest
	ReviewDigest string `json:"review_digest"`
}

func (service *Service) ReadPersonalMemoryListNative(ctx context.Context, role string) (app.PersonalMemoryList, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.PersonalMemoryList{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.PersonalMemoryList{}, err
	}
	if !nativePersonalMemoryRole(role) {
		return app.PersonalMemoryList{}, errInvalid("请明确选择内置个人资料角色")
	}
	result, err := service.api.service.ListPersonalMemory(ctx, "", role)
	if err != nil {
		return app.PersonalMemoryList{}, errInvalid("该角色的个人资料暂无法安全读取")
	}
	return result, nil
}
func (service *Service) ReadPersonalMemoryDetailNative(ctx context.Context, request app.PersonalMemoryDetailRequest) (app.PersonalMemoryDetail, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.PersonalMemoryDetail{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.PersonalMemoryDetail{}, err
	}
	if !nativePersonalMemoryRole(request.Role) || !contract.ValidEvidenceDigest(request.BaseDigest) || !nativePersonalRecordID.MatchString(request.ID) {
		return app.PersonalMemoryDetail{}, errInvalid("个人资料编号、角色或版本无效")
	}
	result, err := service.api.service.ReadPersonalMemoryDetail(ctx, "", request)
	if err != nil {
		return app.PersonalMemoryDetail{}, errInvalid("原资料已变化或不能安全展示，请手动核对同一角色")
	}
	return result, nil
}

// Native changes are closed discriminants and require the actual displayed
// partition digest. App revalidates kind/source/expiry and exact old record.
func nativePersonalMemoryRequestOK(q app.PersonalMemoryChangeRequest) bool {
	if !nativePersonalMemoryRole(q.Role) || !contract.ValidEvidenceDigest(q.BaseDigest) || len(q.Text) > 1024 || len(q.Source) > 512 {
		return false
	}
	switch q.Action {
	case "add":
		return q.ID == "" && q.Kind != "" && q.Kind != "signal" && q.Text != "" && q.TTLHours >= 1 && q.TTLHours <= 2160
	case "correct":
		return nativePersonalRecordID.MatchString(q.ID) && q.Text != "" && q.Kind == "" && q.Source == "" && q.TTLHours == 0
	case "withdraw":
		return nativePersonalRecordID.MatchString(q.ID) && q.Kind == "" && q.Text == "" && q.Source == "" && q.TTLHours == 0
	default:
		return false
	}
}
func (service *Service) PreviewPersonalMemoryChangeNative(ctx context.Context, request app.PersonalMemoryChangeRequest) (app.PersonalMemoryChangePreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.PersonalMemoryChangePreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.PersonalMemoryChangePreview{}, err
	}
	if !nativePersonalMemoryRequestOK(request) {
		return app.PersonalMemoryChangePreview{}, errInvalid("个人资料输入、类别、来源或版本无效")
	}
	result, err := service.api.service.PreviewPersonalMemoryChange(ctx, "", request)
	if err != nil {
		return app.PersonalMemoryChangePreview{}, errInvalid("资料已变化或该操作不能在个人资料库进行，请核对角色、原资料及来源")
	}
	return result, nil
}
func (service *Service) ConfirmPersonalMemoryChangeNative(ctx context.Context, request NativePersonalMemoryConfirmRequest) (app.PersonalMemoryChangeReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.PersonalMemoryChangeReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.PersonalMemoryChangeReceipt{}, err
	}
	if !nativePersonalMemoryRequestOK(request.PersonalMemoryChangeRequest) || !contract.ValidEvidenceDigest(request.ReviewDigest) || request.ReviewDigest == request.BaseDigest {
		return app.PersonalMemoryChangeReceipt{}, errInvalid("请先核对同一角色及资料版本，明确本次变更")
	}
	result, err := service.api.service.ConfirmPersonalMemoryChange(ctx, "", request.PersonalMemoryChangeRequest, request.ReviewDigest)
	if err != nil {
		return app.PersonalMemoryChangeReceipt{}, errInvalid("资料变更结果尚未确认，请手动读取同一角色，不要重复保存")
	}
	return result, nil
}
