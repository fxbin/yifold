// [INPUT]: 原已安装包的明确冷读摘要、当前工作区及启用许可选择。
// [OUTPUT]: 复用 B57 原锁仅移除原停用标记，精确包摘要或未知。
// [POS]: 不安装、不加载或执行技能、不调用模型；旧 CLI 语义保持。
package app

import (
	"context"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
)

// ErrWorkspaceSkillCandidateEnableUnconfirmed preserves the original B57
// post-marker-removal uncertainty without exposing storage to the desktop.
var ErrWorkspaceSkillCandidateEnableUnconfirmed = skills.ErrReviewedSkillEnableUnconfirmed

func sameWorkspaceCandidateEnableSelection(a, b reviewedWorkspaceSkillSelection) bool {
	return a.workspace == b.workspace && a.packagePath == b.packagePath &&
		a.workspaceInfo != nil && b.workspaceInfo != nil && os.SameFile(a.workspaceInfo, b.workspaceInfo) &&
		a.packageInfo != nil && b.packageInfo != nil && os.SameFile(a.packageInfo, b.packageInfo)
}

// reviewedWorkspaceCandidateEnableSelectionCurrent checks literal physical
// workspace and package roots before entering B57, and again inside its
// original management-lock callbacks. Old CLI callers do not use this gate.
func reviewedWorkspaceCandidateEnableSelectionCurrent(workspace string, original reviewedWorkspaceSkillSelection) bool {
	physical, info, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil || physical != workspace || physical != original.workspace || original.workspaceInfo == nil || !os.SameFile(info, original.workspaceInfo) ||
		original.packageInfo == nil || original.packagePath != filepath.Join(workspace, ".agent", "skills", filepath.Base(original.packagePath)) {
		return false
	}
	canonical, pkgInfo, err := reviewedSkillPhysicalDirectory(original.packagePath)
	if err != nil || canonical != original.packagePath || !os.SameFile(pkgInfo, original.packageInfo) {
		return false
	}
	return skills.VerifyReviewedWorkspaceSkillLiteral(workspace, original.workspaceInfo, filepath.Base(original.packagePath), original.packageInfo) &&
		reviewedSkillSameDirectory(workspace, original.workspaceInfo) && reviewedSkillSameDirectory(original.packagePath, original.packageInfo)
}

// EnableWorkspaceSkillCandidate first observes the original disabled package
// and exact summary. B57 independently checks the same physical scope and
// actual disabled marker under its original lock before removing it.
func (service Service) EnableWorkspaceSkillCandidate(ctx context.Context, workspace string, cfg config.Config, expected WorkspaceSkillCandidateInstallSelection) (WorkspaceSkillCandidateInstallSelection, error) {
	var empty WorkspaceSkillCandidateInstallSelection
	if ctx == nil || !expected.Valid() || cfg.Preset != config.PresetCoding || cfg.Skills == nil || !cfg.Skills.Enabled || config.Validate(cfg) != nil {
		return empty, errReviewedSkillRoot
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	physical, workspaceInfo, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil || physical != workspace {
		return empty, errReviewedSkillRoot
	}
	hash, err := WorkspaceHash(physical, cfg)
	if err != nil || hash != expected.WorkspaceHash {
		return empty, errReviewedSkillRoot
	}
	original, err := service.reviewedExistingWorkspaceSkill(physical, expected.Name)
	if err != nil || original.workspaceInfo == nil || !os.SameFile(workspaceInfo, original.workspaceInfo) ||
		!reviewedWorkspaceCandidateEnableSelectionCurrent(physical, original) {
		return empty, errReviewedSkillRoot
	}
	// Same exact disabled cold-read contract as B64, on the already
	// captured original workspace pin rather than resolving the path again.
	cold, enabled, err := original.store.ReadReviewedInstalled(expected.Name)
	if err != nil || enabled || cold != expected.packageReport() || ctx.Err() != nil ||
		!reviewedWorkspaceCandidateEnableSelectionCurrent(physical, original) {
		return empty, errReviewedSkillRoot
	}
	report, err := service.enableReviewedWorkspaceSkill(ctx, physical, cfg, expected.Name, expected.PackageDigest, &original)
	if err != nil {
		return empty, err
	}
	if report != expected.packageReport() || ctx.Err() != nil || !reviewedWorkspaceCandidateEnableSelectionCurrent(physical, original) {
		return empty, ErrWorkspaceSkillCandidateEnableUnconfirmed
	}
	return expected, nil
}
