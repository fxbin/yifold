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

var nativeSignalMandateID = regexp.MustCompile(`^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func nativePublicSourceTextOK(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && strings.TrimSpace(s) == s &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0 &&
		string(contract.Redact([]byte(s))) == s
}
func nativePublicSourceRequestOK(q app.NativePublicSourceRequest) bool {
	if !q.AllowPublicRead || !nativePublicSourceTextOK(q.URL, 512) || !nativePublicSourceTextOK(q.Match, 512) || strings.ContainsRune(q.URL, '\\') || strings.IndexFunc(q.URL, unicode.IsSpace) >= 0 {
		return false
	}
	switch q.Kind {
	case "case", "signal", "counterexample":
		return true
	default:
		return false
	}
}

// PreviewPublicSourceNative 需明确同意公开读取，仅由 App 核验公开地址和 DNS 边界后读取指定网址。
func (service *Service) PreviewPublicSourceNative(ctx context.Context, request app.NativePublicSourceRequest) (app.NativePublicSourcePreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePublicSourcePreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePublicSourcePreview{}, err
	}
	if !nativePublicSourceRequestOK(request) {
		return app.NativePublicSourcePreview{}, errInvalid("请明确选择公开地址、定位词、证据类别并同意读取")
	}
	result, err := service.api.service.PreviewNativePublicSource(ctx, "", request)
	if err != nil {
		return app.NativePublicSourcePreview{}, errInvalid("公开来源读取失败或资料版本变化，请核对原地址和定位词")
	}
	return result, nil
}

// ConfirmPublicSourceNative 再次读取明确同意的来源，保存前核对原摘录和资料分区版本。
func (service *Service) ConfirmPublicSourceNative(ctx context.Context, request app.NativePublicSourceConfirmRequest) (app.NativePublicSourceReceipt, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativePublicSourceReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativePublicSourceReceipt{}, err
	}
	if !nativePublicSourceRequestOK(request.NativePublicSourceRequest) || !contract.ValidEvidenceDigest(request.BaseDigest) || !contract.ValidEvidenceDigest(request.SourceDigest) || !contract.ValidEvidenceDigest(request.ReviewDigest) || request.BaseDigest == request.ReviewDigest || request.SourceDigest == request.ReviewDigest {
		return app.NativePublicSourceReceipt{}, errInvalid("请核对同一公开摘录和资料版本，并明确确认再次读取")
	}
	result, err := service.api.service.ConfirmNativePublicSource(ctx, "", request)
	if err != nil {
		return app.NativePublicSourceReceipt{}, errInvalid("公开证据保存结果未确认，请手动核对探索角色资料，不要重复读取或保存")
	}
	return result, nil
}

func nativeSignalTrackRequestOK(q app.NativeSignalTrackRequest) bool {
	return contract.ValidEvidenceDigest(q.BaseDigest) && nativePersonalRecordID.MatchString(q.RecordID) && nativePublicSourceTextOK(q.Match, 512) && nativePublicSourceTextOK(q.Title, 256) && q.EveryMinutes >= 15 && q.EveryMinutes <= 43200 && q.DurationHours >= 1 && q.DurationHours <= 2160 && q.Checks >= 1 && q.Checks <= 512
}

// PreviewSignalMandateNative 从原有效信号派生来源，不读取网页、不检查或启动后台。
func (service *Service) PreviewSignalMandateNative(ctx context.Context, request app.NativeSignalTrackRequest) (app.NativeSignalTrackPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalTrackPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalTrackPreview{}, err
	}
	if !nativeSignalTrackRequestOK(request) {
		return app.NativeSignalTrackPreview{}, errInvalid("请核对原信号编号、资料版本及跟踪检查预算")
	}
	result, err := service.api.service.PreviewNativeSignalTrack(ctx, "", request)
	if err != nil {
		return app.NativeSignalTrackPreview{}, errInvalid("原信号或跟踪预算无法核对")
	}
	return result, nil
}

// ConfirmSignalMandateNative 仅建立已预分配编号的本地委托。
func (service *Service) ConfirmSignalMandateNative(ctx context.Context, request app.NativeSignalTrackConfirmRequest) (app.NativeSignalTrackView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalTrackView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalTrackView{}, err
	}
	if !nativeSignalTrackRequestOK(request.NativeSignalTrackRequest) || !nativeSignalMandateID.MatchString(request.MandateID) || !contract.ValidEvidenceDigest(request.ReviewDigest) || request.BaseDigest == request.ReviewDigest || request.CreatedAt.IsZero() || request.Until.IsZero() || request.ValidUntil.IsZero() {
		return app.NativeSignalTrackView{}, errInvalid("请明确核对原委托编号、期限、预算和确认摘要")
	}
	result, err := service.api.service.ConfirmNativeSignalTrack(ctx, "", request)
	if err != nil {
		return app.NativeSignalTrackView{}, errInvalid("委托建立结果需核对，请手动读取原编号，不要重复创建")
	}
	return result, nil
}

// ReadSignalMandateStatusNative 仅冷读明确指定的原委托编号。
func (service *Service) ReadSignalMandateStatusNative(ctx context.Context, id string) (app.NativeSignalTrackView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.NativeSignalTrackView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.NativeSignalTrackView{}, err
	}
	if !nativeSignalMandateID.MatchString(id) {
		return app.NativeSignalTrackView{}, errInvalid("原委托编号无效")
	}
	result, err := service.api.service.ReadNativeSignalTrackStatus(ctx, "", id)
	if err != nil {
		return app.NativeSignalTrackView{}, errInvalid("原委托状态暂无法核对")
	}
	return result, nil
}
