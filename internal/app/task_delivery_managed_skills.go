// [INPUT]: 原明确选择的普通Task与本次另行指定的附带本机管理包摘要。
// [OUTPUT]: 原选中技能之外的同一批实际本机包身份，用于独立Git核对双采样。
// [POS]: 不授予附带包加载权、不改变启停、不读取其它发现根或输出正文。
package app

import (
	"context"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// TaskDeliveryManagedSkillCompanion 表示用户明确另行冷核对的一份本机管理包，
// 不代表它在原Task中已授权、被使用、通过行为测试或当前可加载。
type TaskDeliveryManagedSkillCompanion struct {
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
	Enabled       bool   `json:"enabled"`
}

func (q TaskDeliveryManagedSkillCompanion) Valid() bool {
	return ValidReviewedWorkspaceSkillName(q.Name) && contract.ValidEvidenceDigest(q.PackageDigest) &&
		q.PackageFiles == 1 && q.PackageBytes > 0 && q.PackageBytes <= skills.SkillMaxInstructionsBytes
}

// ValidTaskDeliveryManagedSkillCompanions 要求明确且有界的有序不同原名，不能自动填充。
func ValidTaskDeliveryManagedSkillCompanions(companions []TaskDeliveryManagedSkillCompanion) bool {
	if len(companions) == 0 || len(companions) > 7 {
		return false
	}
	for i, q := range companions {
		if !q.Valid() || (i > 0 && companions[i-1].Name >= q.Name) {
			return false
		}
	}
	return true
}

func managedCompanionsExcludeSelected(selected string, companions []TaskDeliveryManagedSkillCompanion) bool {
	if !ValidTaskDeliveryManagedSkillCompanions(companions) {
		return false
	}
	for _, companion := range companions {
		if selected == companion.Name {
			return false
		}
	}
	return selected != ""
}

type reviewedManualDeliverySetSample struct {
	selected   reviewedWorkspaceSkillSelection
	companions []tools.ReviewedManualGitCompanion
	anchors    []reviewedWorkspaceSkillSelection
}

func (service Service) reviewedManualDeliverySetCurrent(ctx context.Context, scope TaskScope, intent *workflow.ManualSkillStartIntentV1, selection tools.ReviewedManualGitSelection, companions []TaskDeliveryManagedSkillCompanion) (reviewedManualDeliverySetSample, error) {
	var zero reviewedManualDeliverySetSample
	if intent == nil || !managedCompanionsExcludeSelected(intent.Name, companions) {
		return zero, ErrTaskConflict
	}
	selected, err := service.reviewedManualDeliveryCurrent(ctx, scope, intent, selection)
	if err != nil || !reviewedWorkspaceCandidateEnableSelectionCurrent(scope.Workspace, selected) {
		return zero, ErrTaskConflict
	}
	sample := reviewedManualDeliverySetSample{selected: selected, companions: make([]tools.ReviewedManualGitCompanion, 0, len(companions)), anchors: make([]reviewedWorkspaceSkillSelection, 0, len(companions))}
	for _, companion := range companions {
		if ctx.Err() != nil {
			return zero, ErrTaskConflict
		}
		anchor, err := service.reviewedExistingWorkspaceSkill(scope.Workspace, companion.Name)
		if err != nil || !reviewedWorkspaceCandidateEnableSelectionCurrent(scope.Workspace, anchor) {
			return zero, ErrTaskConflict
		}
		report, rawSHA, err := anchor.store.ReadReviewedManualInstalledForDelivery(companion.Name, companion.Enabled)
		if err != nil || report.Name != companion.Name || report.PackageDigest != companion.PackageDigest ||
			report.PackageFiles != companion.PackageFiles || report.PackageBytes != companion.PackageBytes || !contract.ValidEvidenceDigest(rawSHA) ||
			!reviewedWorkspaceCandidateEnableSelectionCurrent(scope.Workspace, anchor) {
			return zero, ErrTaskConflict
		}
		sample.companions = append(sample.companions, tools.ReviewedManualGitCompanion{Name: companion.Name, SkillSHA256: rawSHA, Bytes: companion.PackageBytes, Enabled: companion.Enabled})
		sample.anchors = append(sample.anchors, anchor)
	}
	return sample, nil
}

func sameReviewedManualDeliverySet(a, b reviewedManualDeliverySetSample) bool {
	if !sameReviewedManualDeliverySelection(a.selected, b.selected) || len(a.companions) != len(b.companions) ||
		len(a.anchors) != len(a.companions) || len(b.anchors) != len(b.companions) || len(a.companions) == 0 {
		return false
	}
	for i, v := range a.companions {
		if v != b.companions[i] || !sameReviewedManualDeliverySelection(a.anchors[i], b.anchors[i]) {
			return false
		}
	}
	return true
}

func (sample reviewedManualDeliverySetSample) matches(selection tools.ReviewedManualGitSelection, observed tools.ReviewedManualGitSetObservation) bool {
	if !observed.MatchesWorkspacePackage(selection.Name, sample.selected.workspaceInfo, sample.selected.packageInfo) || len(sample.anchors) != len(sample.companions) {
		return false
	}
	for i, companion := range sample.companions {
		anchor := sample.anchors[i]
		if !observed.MatchesWorkspacePackage(companion.Name, anchor.workspaceInfo, anchor.packageInfo) {
			return false
		}
	}
	return true
}

// before/after 独立语义读均与原Runtime的同一批实际物理目录对应，且不跨锁重入。
// 原选中技能的当前启用、原成功加载和既有程序/独审门不因另行声明而改变。
func (service Service) checkReviewedManualDeliverySet(ctx context.Context, scope TaskScope, ws tools.Workspace, head string, intent *workflow.ManualSkillStartIntentV1, selection tools.ReviewedManualGitSelection, companions []TaskDeliveryManagedSkillCompanion) (tools.LocalGitDelivery, tools.ReviewedManualGitSetObservation, reviewedManualDeliverySetSample, error) {
	var empty tools.LocalGitDelivery
	var noObservation tools.ReviewedManualGitSetObservation
	var noSample reviewedManualDeliverySetSample
	before, err := service.reviewedManualDeliverySetCurrent(ctx, scope, intent, selection, companions)
	if err != nil {
		return empty, noObservation, noSample, err
	}
	candidate, observed, err := ws.CheckGitDeliveryWithReviewedManualSkills(ctx, head, selection, before.companions)
	if err != nil {
		return empty, noObservation, noSample, err
	}
	after, err := service.reviewedManualDeliverySetCurrent(ctx, scope, intent, selection, companions)
	if err != nil {
		return empty, noObservation, noSample, err
	}
	digest, err := tools.ReviewedManualGitSetDigest(selection, before.companions)
	if err != nil || candidate.Projection != reviewedManualDeliveryProjectionV2 || candidate.Omitted != 0 ||
		candidate.ManagedSkillCount != 1+len(companions) || candidate.ManagedSkillSetDigest != digest ||
		!sameReviewedManualDeliverySet(before, after) || !before.matches(selection, observed) || !after.matches(selection, observed) {
		return empty, noObservation, noSample, ErrTaskConflict
	}
	return candidate, observed, after, nil
}
