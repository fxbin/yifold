// [INPUT]: 明确原工作区、已安装技能名称、当前发现配置及包确认摘要。
// [OUTPUT]: 精确原包冷读或仅启用原先停用的技能。
// [POS]: 复用 B56 原生根与已存在的锁，不读取其他技能正文，不触发模型或工具执行。

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// ReviewedWorkspaceSkillState 仅报告明确原工作区包的精确内容摘要和本机启用标记。
type ReviewedWorkspaceSkillState struct {
	skills.ReviewedSkillPackage
	Enabled bool `json:"enabled"`
}

// ValidReviewedWorkspaceSkillName 拒绝非规范名称和可识别的凭据值。
func ValidReviewedWorkspaceSkillName(name string) bool {
	return skills.ValidSkillName(name) && string(contract.Redact([]byte(name))) == name
}

type reviewedWorkspaceSkillSelection struct {
	workspace     string
	workspaceInfo os.FileInfo
	packagePath   string
	packageInfo   os.FileInfo
	store         skills.SkillStore
}

// reviewedExistingWorkspaceSkill 不创建工作区、原生目录或锁；只明确固定原包。
// Store 的新 existing-only 操作持有同一锁再次核对包及根，不依赖这里的一次路径检查。
func (service Service) reviewedExistingWorkspaceSkill(workspace, name string) (reviewedWorkspaceSkillSelection, error) {
	if !ValidReviewedWorkspaceSkillName(name) {
		return reviewedWorkspaceSkillSelection{}, errors.New("exact reviewed workspace skill name is required")
	}
	physical, workspaceInfo, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil {
		return reviewedWorkspaceSkillSelection{}, err
	}
	view, err := tools.NewWorkspace(physical, nil, 0, 0, 0)
	if err != nil {
		return reviewedWorkspaceSkillSelection{}, errReviewedSkillRoot
	}
	target := filepath.Join(physical, ".agent", "skills")
	root, _, err := view.Resolve(filepath.Join(".agent", "skills"))
	if err != nil || root != target {
		return reviewedWorkspaceSkillSelection{}, errReviewedSkillRoot
	}
	packagePath := filepath.Join(target, name)
	canonical, packageInfo, err := reviewedSkillPhysicalDirectory(packagePath)
	if err != nil || canonical != packagePath {
		return reviewedWorkspaceSkillSelection{}, errReviewedSkillRoot
	}
	if _, err := observeReviewedSkillRootSelection(target, name, packageInfo); err != nil {
		return reviewedWorkspaceSkillSelection{}, err
	}
	store, err := service.SkillStoreFor(physical, "workspace")
	if err != nil || store.Root != target {
		return reviewedWorkspaceSkillSelection{}, errReviewedSkillRoot
	}
	store, err = store.WithReviewedWorkspaceRoot(physical, workspaceInfo, func(path string, expected os.FileInfo) (skills.StoreLock, error) {
		return lock.AcquireExistingPinned(path, expected)
	})
	if err != nil {
		return reviewedWorkspaceSkillSelection{}, errReviewedSkillRoot
	}
	return reviewedWorkspaceSkillSelection{workspace: physical, workspaceInfo: workspaceInfo, packagePath: packagePath, packageInfo: packageInfo, store: store}, nil
}

func reviewedSkillSameDirectory(path string, expected os.FileInfo) bool {
	current, err := os.Lstat(path)
	return err == nil && current.IsDir() && os.SameFile(current, expected)
}

// ReadReviewedWorkspaceSkill 冷核对原 native 包的完整精确摘要和启用状态；不读取配置或其他发现根。
func (service Service) ReadReviewedWorkspaceSkill(ctx context.Context, workspace, name string) (ReviewedWorkspaceSkillState, error) {
	if err := ctx.Err(); err != nil {
		return ReviewedWorkspaceSkillState{}, err
	}
	selected, err := service.reviewedExistingWorkspaceSkill(workspace, name)
	if err != nil {
		return ReviewedWorkspaceSkillState{}, err
	}
	report, enabled, err := selected.store.ReadReviewedInstalled(name)
	if err != nil {
		return ReviewedWorkspaceSkillState{}, err
	}
	if report.Name != name || !reviewedSkillSameDirectory(selected.workspace, selected.workspaceInfo) || !reviewedSkillSameDirectory(selected.packagePath, selected.packageInfo) {
		return ReviewedWorkspaceSkillState{}, errReviewedSkillRoot
	}
	if err := ctx.Err(); err != nil {
		return ReviewedWorkspaceSkillState{}, err
	}
	return ReviewedWorkspaceSkillState{ReviewedSkillPackage: report, Enabled: enabled}, nil
}

// EnableReviewedWorkspaceSkill 仅在本次原配置范围内启用原已停用包，不安装或调用技能。
// 外部根未参与同一排他锁，前置观测和锁内复核不能保证未来无名称冲突。
func (service Service) EnableReviewedWorkspaceSkill(ctx context.Context, workspace string, cfg config.Config, name, expectedDigest string) (skills.ReviewedSkillPackage, error) {
	return service.enableReviewedWorkspaceSkill(ctx, workspace, cfg, name, expectedDigest, nil)
}

// enableReviewedWorkspaceSkill preserves the old explicit CLI source behavior
// when original is nil. The native candidate flow supplies the original
// workspace and installed package identities from before its cold review.
func (service Service) enableReviewedWorkspaceSkill(ctx context.Context, workspace string, cfg config.Config, name, expectedDigest string, original *reviewedWorkspaceSkillSelection) (skills.ReviewedSkillPackage, error) {
	if err := ctx.Err(); err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	if !ValidReviewedWorkspaceSkillName(name) || !contract.ValidEvidenceDigest(expectedDigest) || cfg.Preset != config.PresetCoding || cfg.Skills == nil || !cfg.Skills.Enabled || config.Validate(cfg) != nil {
		return skills.ReviewedSkillPackage{}, errors.New("reviewed enable requires explicit coding skill configuration, exact name and package digest")
	}
	selection := *cfg.Skills
	selection.ExtraDirs = append([]string(nil), selection.ExtraDirs...)
	if original != nil && !reviewedWorkspaceCandidateEnableSelectionCurrent(workspace, *original) {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	selected, err := service.reviewedExistingWorkspaceSkill(workspace, name)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	// Do not accept another same-content package in an aliased/replaced
	// workspace. Compare before the store opens its actual original lock.
	if original != nil && (!sameWorkspaceCandidateEnableSelection(*original, selected) ||
		!reviewedWorkspaceCandidateEnableSelectionCurrent(workspace, *original)) {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	homePath, err := os.UserHomeDir()
	if err != nil {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	home, homeInfo, err := reviewedSkillPhysicalDirectory(homePath)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	roots, err := reviewedSkillDiscoveryPaths(selected.workspace, home, selection)
	if err != nil || roots[0] != selected.store.Root {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	observations := make([]reviewedSkillRootObservation, len(roots))
	for index, path := range roots {
		var allowed os.FileInfo
		if index == 0 {
			allowed = selected.packageInfo
		}
		observations[index], err = observeReviewedSkillRootSelection(path, name, allowed)
		if err != nil {
			return skills.ReviewedSkillPackage{}, err
		}
	}
	beforeEnable := func(actualName string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if actualName != name || !reviewedSkillSameDirectory(selected.workspace, selected.workspaceInfo) || !reviewedSkillSameDirectory(selected.packagePath, selected.packageInfo) || !reviewedSkillSameDirectory(home, homeInfo) {
			return errReviewedSkillRoot
		}
		if original != nil && !reviewedWorkspaceCandidateEnableSelectionCurrent(workspace, *original) {
			return errReviewedSkillRoot
		}
		for index, previous := range observations {
			if !reviewedSkillSameDirectory(previous.ancestor, previous.ancestorInfo) {
				return errReviewedSkillRoot
			}
			var allowed os.FileInfo
			if index == 0 {
				allowed = selected.packageInfo
			}
			current, err := observeReviewedSkillRootSelection(previous.path, name, allowed)
			if err != nil {
				return err
			}
			if previous.info != nil {
				if current.info == nil || !os.SameFile(previous.info, current.info) {
					return errReviewedSkillRoot
				}
			} else if current.info != nil {
				return errReviewedSkillRoot
			}
		}
		return nil
	}
	return selected.store.EnableReviewedInstalled(name, expectedDigest, beforeEnable)
}
