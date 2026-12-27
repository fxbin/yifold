package desktop

import (
	"context"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeDiscoveryOutcomeStatusRequest 明确核对原报告在原工作区的当前复盘。
type NativeDiscoveryOutcomeStatusRequest struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
}

// NativeDiscoveryOutcomeReviewRequest 绑定用户已看到的任务与当前复盘；不允许隐式空值。
type NativeDiscoveryOutcomeReviewRequest struct {
	ID                   string  `json:"id"`
	Workspace            string  `json:"workspace"`
	ReportDigest         string  `json:"report_digest"`
	TaskID               string  `json:"task_id"`
	ExpectedTaskRevision *uint64 `json:"expected_task_revision"`
	ExpectedReportID     *string `json:"expected_report_id"`
	Decision             string  `json:"decision"`
	Minutes              int     `json:"minutes"`
	Text                 string  `json:"text"`
	Source               string  `json:"source"`
}

// NativeDiscoveryOutcomeConfirmRequest 只接受明确核对过的独立复盘预览摘要。
type NativeDiscoveryOutcomeConfirmRequest struct {
	NativeDiscoveryOutcomeReviewRequest
	Confirm string `json:"confirm"`
}

func (r NativeDiscoveryOutcomeReviewRequest) request() (app.ExperimentOutcomeReviewRequest, error) {
	if r.ExpectedTaskRevision == nil || *r.ExpectedTaskRevision == 0 || r.ExpectedReportID == nil ||
		!contract.ValidEvidenceDigest(r.ReportDigest) || r.TaskID == "" {
		return app.ExperimentOutcomeReviewRequest{}, errInvalid("请明确核对报告、任务修订和当前复盘编号")
	}
	return app.ExperimentOutcomeReviewRequest{
		ExperimentOutcome: app.ExperimentOutcome{ID: r.ID, Workspace: r.Workspace, Decision: r.Decision, Minutes: r.Minutes, Text: r.Text, Source: r.Source},
		ReportDigest:      r.ReportDigest, TaskID: app.TaskID(r.TaskID), ExpectedTaskRevision: *r.ExpectedTaskRevision, ExpectedReportID: *r.ExpectedReportID,
	}, nil
}

// ReadDiscoveryOutcomeNative 只读原立项及用户复盘，不推断任务是否完成。
func (service *Service) ReadDiscoveryOutcomeNative(ctx context.Context, request NativeDiscoveryOutcomeStatusRequest) (app.ExperimentOutcomeNativeView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.ExperimentOutcomeNativeView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.ExperimentOutcomeNativeView{}, err
	}
	view, err := service.api.service.NativeExperimentOutcomeStatus(ctx, "", request.Workspace, request.ID)
	if err != nil {
		return app.ExperimentOutcomeNativeView{}, errInvalid("原实验和复盘无法核对，请检查明确工作区及报告编号")
	}
	return view, nil
}

// PreviewDiscoveryOutcomeNative 仅预览明确填写的用户陈述，不改变任务或记忆。
func (service *Service) PreviewDiscoveryOutcomeNative(ctx context.Context, request NativeDiscoveryOutcomeReviewRequest) (app.ExperimentOutcomeReviewPreview, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.ExperimentOutcomeReviewPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.ExperimentOutcomeReviewPreview{}, err
	}
	q, err := request.request()
	if err != nil {
		return app.ExperimentOutcomeReviewPreview{}, err
	}
	view, err := service.api.service.PreviewExperimentOutcomeReview(ctx, q)
	if err != nil {
		return app.ExperimentOutcomeReviewPreview{}, errInvalid("原实验、任务或复盘已变化，请重新核对")
	}
	return view, nil
}

// ConfirmDiscoveryOutcomeNative 仅记录一次经核对的用户自述，不改变任务、验收或执行。
func (service *Service) ConfirmDiscoveryOutcomeNative(ctx context.Context, request NativeDiscoveryOutcomeConfirmRequest) (app.ExperimentOutcomeNativeView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return app.ExperimentOutcomeNativeView{}, err
	}
	if err := ctx.Err(); err != nil {
		return app.ExperimentOutcomeNativeView{}, err
	}
	q, err := request.request()
	if err != nil {
		return app.ExperimentOutcomeNativeView{}, err
	}
	if !contract.ValidEvidenceDigest(request.Confirm) {
		return app.ExperimentOutcomeNativeView{}, errInvalid("请确认独立复盘预览摘要")
	}
	view, err := service.api.service.ConfirmExperimentOutcomeReview(ctx, q, request.Confirm)
	if err != nil {
		return app.ExperimentOutcomeNativeView{}, errInvalid("复盘写入尚未确认，请手动冷读原实验，不要自动重试")
	}
	return view, nil
}
