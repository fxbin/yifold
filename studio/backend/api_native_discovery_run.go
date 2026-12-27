package desktop

import (
	"context"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

var nativeSelectedDiscoveryRunID = regexp.MustCompile(`^study_[0-9a-f]{64}$`)

type NativeSelectedDiscoveryRunRequest struct {
	NativeDiscoverySendPlanRequest
	PlanReviewDigest    string `json:"plan_review_digest"`
	AllowSelectedMemory bool   `json:"allow_selected_memory"`
}

// The sole native actual discovery-send entry. A displayed plan alone is not
// authority: the explicit selected-material consent is required as well.
func (service *Service) ConfirmSelectedDiscoveryRunNative(ctx context.Context, request NativeSelectedDiscoveryRunRequest) (app.DiscoveryNativeRunView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryNativeRunView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryNativeRunView{}, err
	}
	chosen, err := request.selection()
	if err != nil {
		return app.DiscoveryNativeRunView{}, err
	}
	if !request.AllowSelectedMemory || !contract.ValidEvidenceDigest(request.InputDigest) || !contract.ValidEvidenceDigest(request.ReviewDigest) || !contract.ValidEvidenceDigest(request.PlanReviewDigest) || request.InputDigest == request.ReviewDigest || request.InputDigest == request.PlanReviewDigest || request.ReviewDigest == request.PlanReviewDigest {
		return app.DiscoveryNativeRunView{}, errInvalid("请明确同意所选五类资料的两阶段模型发送并核对计划摘要")
	}
	q := app.SelectedDiscoveryRunRequest{
		DiscoverySendPlanRequest: app.DiscoverySendPlanRequest{
			Selection: app.DiscoverySelection{SignalReviewRequest: chosen.SignalReviewRequest, DecisionVersion: chosen.DecisionVersion, CaseID: request.CaseID, CounterexampleID: request.CounterexampleID},
			Trial:     request.Trial, InputDigest: request.InputDigest, ReviewDigest: request.ReviewDigest,
		},
		PlanReviewDigest: request.PlanReviewDigest, AllowSelectedMemory: request.AllowSelectedMemory,
	}
	studyID := "study_" + strings.TrimPrefix(request.InputDigest, "sha256:")
	runCtx, ticket, err := service.nativeDiscoveryRuns.begin(ctx, studyID, request.PlanReviewDigest)
	if err != nil {
		return app.DiscoveryNativeRunView{}, err
	}
	defer service.nativeDiscoveryRuns.end(ticket)
	out, err := service.api.service.ConfirmSelectedDiscovery(runCtx, "", q)
	if err != nil {
		return app.DiscoveryNativeRunView{}, errInvalid("探索发送结果尚未核对；请手动核对原探索编号，不要重复发送")
	}
	return out, nil
}

func (service *Service) ReadSelectedDiscoveryRunStatusNative(ctx context.Context, studyID string) (app.DiscoveryNativeRunView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.DiscoveryNativeRunView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.DiscoveryNativeRunView{}, err
	}
	if !nativeSelectedDiscoveryRunID.MatchString(studyID) {
		return app.DiscoveryNativeRunView{}, errInvalid("原探索编号无效")
	}
	out, err := service.api.service.ReadNativeDiscoveryStatus(ctx, "", studyID)
	if err != nil {
		return app.DiscoveryNativeRunView{}, errInvalid("原探索发送回执仍未核对，不要重复发送")
	}
	return out, nil
}
