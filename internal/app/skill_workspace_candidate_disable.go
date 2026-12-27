// [INPUT]: 原已安装包的明确启用冷读摘要及原工作区。
// [OUTPUT]: 在原已有排他锁内只新增停用标记，精确包摘要或未知。
// [POS]: 只撤回本机包启用状态，不删除、停止已有Run、执行技能或读取模型配置。
package app

import (
	"context"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
)

// ErrWorkspaceSkillCandidateDisableUnconfirmed 保留原标记发布后的未知结果。
var ErrWorkspaceSkillCandidateDisableUnconfirmed = skills.ErrReviewedSkillDisableUnconfirmed

// DisableWorkspaceSkillCandidate 不依赖可用的模型/技能发现配置。只固定当前原启用包，
// 既有低优先根或配置损坏不应阻止用户明确停用这个本地包。已加载的原Run不改变。
func (service Service) DisableWorkspaceSkillCandidate(ctx context.Context, workspace string, expected WorkspaceSkillCandidateInstallSelection) (WorkspaceSkillCandidateInstallSelection, error) {
	var empty WorkspaceSkillCandidateInstallSelection
	if ctx == nil || ctx.Err() != nil || !expected.Valid() {
		return empty, errReviewedSkillRoot
	}
	physical, workspaceInfo, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil || physical != workspace {
		return empty, errReviewedSkillRoot
	}
	// 与 B64 原包冷核对使用同一物理工作区身份；不读取任何配置文件。
	hash, err := WorkspaceHash(physical, config.Defaults())
	if err != nil || hash != expected.WorkspaceHash {
		return empty, errReviewedSkillRoot
	}
	original, err := service.reviewedExistingWorkspaceSkill(physical, expected.Name)
	if err != nil || original.workspaceInfo == nil || !os.SameFile(workspaceInfo, original.workspaceInfo) ||
		!reviewedWorkspaceCandidateEnableSelectionCurrent(physical, original) {
		return empty, errReviewedSkillRoot
	}
	cold, enabled, err := original.store.ReadReviewedInstalled(expected.Name)
	if err != nil || !enabled || cold != expected.packageReport() || ctx.Err() != nil ||
		!reviewedWorkspaceCandidateEnableSelectionCurrent(physical, original) {
		return empty, errReviewedSkillRoot
	}
	return disableOriginalWorkspaceCandidate(ctx, physical, expected, original)
}

// 在进入实际原有管理锁前及锁内回调，都复用 B65 原身份和字面路径核对。
// 不重新按路径选择另一个同摘要包；不新增发现根读取。
func disableOriginalWorkspaceCandidate(ctx context.Context, workspace string, expected WorkspaceSkillCandidateInstallSelection, original reviewedWorkspaceSkillSelection) (WorkspaceSkillCandidateInstallSelection, error) {
	var empty WorkspaceSkillCandidateInstallSelection
	if ctx == nil || ctx.Err() != nil || !expected.Valid() || filepath.Base(original.packagePath) != expected.Name ||
		!reviewedWorkspaceCandidateEnableSelectionCurrent(workspace, original) {
		return empty, errReviewedSkillRoot
	}
	beforeDisable := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if name != expected.Name || !reviewedWorkspaceCandidateEnableSelectionCurrent(workspace, original) {
			return errReviewedSkillRoot
		}
		return nil
	}
	report, err := original.store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, beforeDisable)
	if err != nil {
		return empty, err
	}
	if report != expected.packageReport() || ctx.Err() != nil || !reviewedWorkspaceCandidateEnableSelectionCurrent(workspace, original) {
		return empty, ErrWorkspaceSkillCandidateDisableUnconfirmed
	}
	return expected, nil
}
