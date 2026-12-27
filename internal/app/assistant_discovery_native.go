// [INPUT]: 原生用户显式核对的五选材料、离线/发送计划摘要及独立发送确认。
// [OUTPUT]: 一次性探索领取和原编号的窄冷读状态；完整报告另由现有入口展示。
// [POS]: 不猜选最新资料、不自动重派、不自动采用或执行。真实发送前重新核对当前配置与准入。

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync/atomic"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type SelectedDiscoveryRunRequest struct {
	DiscoverySendPlanRequest
	PlanReviewDigest    string
	AllowSelectedMemory bool
}

type DiscoveryNativeRunView struct {
	StudyID          string                    `json:"study_id"`
	InputDigest      string                    `json:"input_digest"`
	ReviewDigest     string                    `json:"review_digest,omitempty"`
	PlanReviewDigest string                    `json:"plan_review_digest,omitempty"`
	State            string                    `json:"state"`
	Phase            string                    `json:"phase,omitempty"`
	ReportDigest     string                    `json:"report_digest,omitempty"`
	Resources        *DiscoveryNativeResources `json:"resources,omitempty"`
}

type nativeDiscoveryConfigLoader func() (*config.Config, string)

// No runtime/test route can provide configuration through the native bridge.
func loadNativeDiscoveryConfig() (*config.Config, string) {
	cfg, err := config.LoadAssistantBaseForReview()
	if err == nil {
		return &cfg, "configured"
	}
	if os.IsNotExist(err) {
		return nil, "missing_connector"
	}
	return nil, "invalid_connector"
}

type nativeDiscoveryRunFence struct {
	svc         Service
	state, root string
	rootInfo    os.FileInfo
	request     SelectedDiscoveryRunRequest
	plan        DiscoverySendPlan
	loader      nativeDiscoveryConfigLoader
	marker      discoveryNativeReceipt
	called      [2]atomic.Bool
	claimed     bool
}

func (f *nativeDiscoveryRunFence) verifyRoot(opened *os.Root) error {
	current, err := os.Lstat(f.root)
	if err != nil || !probePrivateDirectory(current) || !os.SameFile(f.rootInfo, current) {
		return ErrStateCorrupt
	}
	if opened != nil {
		actual, err := opened.Stat(".")
		if err != nil || !probePrivateDirectory(actual) || !os.SameFile(f.rootInfo, actual) {
			return ErrStateCorrupt
		}
	}
	return nil
}

func (f *nativeDiscoveryRunFence) recheck(ctx context.Context, opened *os.Root) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.verifyRoot(opened); err != nil {
		return err
	}
	base, status := f.loader()
	current, err := f.svc.ReviewSelectedDiscoverySendPlan(ctx, f.state, f.request.DiscoverySendPlanRequest, base, status)
	if err != nil || current.Status != "reviewable" || !reflect.DeepEqual(current, f.plan) {
		return errors.New("原生探索发送计划、配置、资料或准入已变化")
	}
	if err = f.verifyRoot(opened); err != nil {
		return err
	}
	return ctx.Err()
}

func (f *nativeDiscoveryRunFence) consume(ctx context.Context, opened *os.Root, stage int) error {
	if stage < 0 || stage >= len(f.called) || !f.called[stage].CompareAndSwap(false, true) {
		return errors.New("原生探索阶段已领取，不得再次发送")
	}
	return f.recheck(ctx, opened)
}

func (f *nativeDiscoveryRunFence) proof(stage int) discoveryNativeStageProof {
	if stage == 0 {
		return f.marker.Planner
	}
	return f.marker.Reviewer
}

// ConfirmSelectedDiscovery is a separate, explicit send action. Only the
// currently pinned user config is loaded; the renderer cannot supply a
// connector, raw CLI confirmation, state directory or model credential.
func (s Service) ConfirmSelectedDiscovery(ctx context.Context, state string, q SelectedDiscoveryRunRequest) (DiscoveryNativeRunView, error) {
	return s.confirmSelectedDiscovery(ctx, state, q, loadNativeDiscoveryConfig)
}

func (s Service) confirmSelectedDiscovery(ctx context.Context, state string, q SelectedDiscoveryRunRequest, loader nativeDiscoveryConfigLoader) (DiscoveryNativeRunView, error) {
	if !q.AllowSelectedMemory || loader == nil || !contract.ValidEvidenceDigest(q.InputDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) || !contract.ValidEvidenceDigest(q.PlanReviewDigest) ||
		q.InputDigest == q.ReviewDigest || q.InputDigest == q.PlanReviewDigest || q.ReviewDigest == q.PlanReviewDigest || validateSelection(q.Selection) != nil {
		return DiscoveryNativeRunView{}, errors.New("需核对明确资料、发送计划并独立授权本次发送")
	}
	if err := ctx.Err(); err != nil {
		return DiscoveryNativeRunView{}, err
	}
	base, status := loader()
	plan, err := s.ReviewSelectedDiscoverySendPlan(ctx, state, q.DiscoverySendPlanRequest, base, status)
	if err != nil || base == nil || plan.Status != "reviewable" || plan.PlanReviewDigest != q.PlanReviewDigest || len(plan.Stages) != 2 {
		return DiscoveryNativeRunView{}, errors.New("原生探索发送计划已变化或未获准入")
	}
	raw, err := s.PreviewSelectedDiscovery(ctx, state, q.Trial, q.Selection)
	if err != nil || raw.ID != plan.ID || raw.Digest != q.InputDigest {
		return DiscoveryNativeRunView{}, errors.New("明确资料已变化")
	}
	review, err := discoveryOfflineReviewDigest(raw, q.Selection)
	if err != nil || review != q.ReviewDigest || !contract.ValidEvidenceDigest(raw.ConfirmDigest) {
		return DiscoveryNativeRunView{}, errors.New("明确资料已变化")
	}
	initial, err := s.ReadNativeDiscoveryStatus(ctx, state, raw.ID)
	if err != nil || initial.State != "not_started" {
		return DiscoveryNativeRunView{}, errors.New("此次探索已有或未知领取，请读取原编号")
	}
	root, err := assistantRoot(state)
	if err != nil {
		return DiscoveryNativeRunView{}, errors.New("原生探索状态不可用")
	}
	info, err := os.Lstat(root)
	if err != nil || !probePrivateDirectory(info) {
		return DiscoveryNativeRunView{}, errors.New("原生探索状态不可用")
	}
	// Freeze the same two role configs that the existing exploration uses.
	var proofs [2]discoveryNativeStageProof
	for i, stage := range plan.Stages {
		execution, err := discoveryStageConfig(*base, i == 1)
		if err != nil || execution.Agent == nil || execution.Agent.ID != stage.RoleID {
			return DiscoveryNativeRunView{}, errors.New("探索阶段配置已变化")
		}
		proofs[i] = discoveryNativeStageProof{ConfigFingerprint: execution.Fingerprint(), RoleID: stage.RoleID, Protocol: plan.Protocol, Model: plan.Model, InputCap: stage.InputTokenBudget, OutputCap: stage.EffectiveOutputCap, Synthetic: s.NewProvider != nil}
	}
	fence := &nativeDiscoveryRunFence{svc: s, state: state, root: root, rootInfo: info, request: q, plan: plan, loader: loader, marker: discoveryNativeReceipt{ReviewDigest: q.ReviewDigest, PlanReviewDigest: q.PlanReviewDigest, Planner: proofs[0], Reviewer: proofs[1]}}
	// The old CLI confirmation is deliberately not an input to this method.
	// The application's own exact read produces it after user authorization.
	sel := q.Selection
	_, runErr := s.RunDiscovery(ctx, DiscoveryRequest{StateDir: state, Trial: q.Trial, Confirm: raw.ConfirmDigest, AllowMemory: true, Config: *base, Selection: &sel, native: fence})
	if !fence.claimed {
		return DiscoveryNativeRunView{}, errors.New("原生探索未确认领取；请只读取原编号")
	}
	if err := fence.verifyRoot(nil); err != nil {
		return DiscoveryNativeRunView{}, errors.New("原生探索结果未确认；请只读取原编号")
	}
	result, err := s.ReadNativeDiscoveryStatus(ctx, state, raw.ID)
	if err != nil || result.StudyID != raw.ID || result.InputDigest != q.InputDigest || result.ReviewDigest != q.ReviewDigest || result.PlanReviewDigest != q.PlanReviewDigest ||
		result.State == "not_started" || result.State == "foreign_receipt" {
		return DiscoveryNativeRunView{}, errors.New("原生探索结果未确认；请只读取原编号")
	}
	if runErr != nil && result.State == "awaiting_choice" {
		// A durable successful report can be loaded through the independent
		// status path; an errored send action is not a success acknowledgement.
		return DiscoveryNativeRunView{}, errors.New("原生探索结果未确认；请只读取原编号")
	}
	return result, nil
}

func discoveryNativeRootCurrent(root *os.Root, path string, info os.FileInfo) bool {
	current, err := os.Lstat(path)
	if err != nil || !probePrivateDirectory(current) || !os.SameFile(info, current) {
		return false
	}
	actual, err := root.Stat(".")
	return err == nil && probePrivateDirectory(actual) && os.SameFile(info, actual)
}

// ReadNativeDiscoveryStatus cold reads exactly the original study ID. A
// legacy CLI receipt or a missing/corrupt native marker cannot be passed off
// as a successful native run, and an incomplete receipt is never resumed.
func (s Service) ReadNativeDiscoveryStatus(ctx context.Context, state, id string) (DiscoveryNativeRunView, error) {
	if !studyID.MatchString(id) {
		return DiscoveryNativeRunView{}, errors.New("invalid study id")
	}
	if err := ctx.Err(); err != nil {
		return DiscoveryNativeRunView{}, err
	}
	initial := DiscoveryNativeRunView{StudyID: id, InputDigest: "sha256:" + strings.TrimPrefix(id, "study_"), State: "unconfirmed"}
	out := initial
	path, err := assistantRoot(state)
	if err != nil {
		return out, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) {
			out.State = "not_started"
		}
		return out, nil
	}
	if err != nil || !probePrivateDirectory(info) {
		return out, nil
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return out, nil
	}
	defer root.Close()
	if !discoveryNativeRootCurrent(root, path, info) {
		return out, nil
	}
	name := id + ".json"
	if _, err = root.Lstat(name); errors.Is(err, os.ErrNotExist) {
		if _, again := root.Lstat(name); errors.Is(again, os.ErrNotExist) && discoveryNativeRootCurrent(root, path, info) {
			out.State = "not_started"
		}
		return out, nil
	} else if err != nil {
		return out, nil
	}
	first, err := loadCheckpoint[DiscoveryReceipt](root, name)
	if err != nil || first.ID != id || first.InputDigest != out.InputDigest {
		return out, nil
	}
	if first.Native != nil {
		if verifyNativeDiscoveryReceipt(first) != nil {
			return out, nil
		}
		out.ReviewDigest, out.PlanReviewDigest = first.Native.ReviewDigest, first.Native.PlanReviewDigest
		if first.Native.Planner.Synthetic && s.NewProvider == nil {
			return out, nil
		}
	}
	report, loadErr := s.loadDiscovery(ctx, root, state, id)
	sameReceipt := reflect.DeepEqual(report.DiscoveryReceipt, first)
	if loadErr == nil && !sameReceipt {
		return initial, nil
	}
	if first.Native != nil {
		// The complete report path already verified both Journals. A partial
		// or rejected report may still have independent verified usage for
		// one stage; never infer known usage from its phase or intent.
		// Only use a derived cache referring to the actual pinned receipt.
		if sameReceipt {
			out.Resources = report.nativeResources
		}
		if out.Resources == nil {
			out.Resources = s.nativeDiscoveryResources(ctx, state, first)
		}
	}
	last, err := loadCheckpoint[DiscoveryReceipt](root, name)
	if err != nil || !reflect.DeepEqual(last, first) || !discoveryNativeRootCurrent(root, path, info) {
		return initial, nil
	}
	if err = ctx.Err(); err != nil {
		return DiscoveryNativeRunView{}, err
	}
	if loadErr != nil {
		return out, nil
	}
	if first.Native == nil {
		out.State = "foreign_receipt"
		return out, nil
	}
	out.Phase = report.Phase
	switch report.Phase {
	case "proposal_stopped", "challenge_stopped":
		out.State = "stopped"
	case "awaiting_choice":
		if contract.ValidEvidenceDigest(report.Digest) {
			out.State, out.ReportDigest = "awaiting_choice", report.Digest
		}
	case "dismissed", "adopting", "adopted":
		if contract.ValidEvidenceDigest(report.Digest) {
			out.State, out.ReportDigest = "historical", report.Digest
		}
	}
	return out, nil
}
