// [INPUT]: 显式本机技能源、确认摘要、目标工作区和已装载的运行配置。
// [OUTPUT]: 只读候选审阅或默认停用的精确工作区安装。
// [POS]: 复用既有技能目录、发现规则和发布锁；不读取其他技能正文或调用模型。

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

var errReviewedSkillRoot = errors.New("configured skill root cannot be confirmed")
var errReviewedSkillName = errors.New("skill name is already present in a configured discovery root")

// reviewedSkillPhysicalDirectory 规范化明确提供的目录，并拒绝叶子链接和非目录。
func reviewedSkillPhysicalDirectory(path string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", nil, errReviewedSkillRoot
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return "", nil, errReviewedSkillRoot
	}
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, errReviewedSkillRoot
	}
	actual, err := os.Lstat(physical)
	if err != nil || !actual.IsDir() || !os.SameFile(info, actual) {
		return "", nil, errReviewedSkillRoot
	}
	return physical, actual, nil
}

// ReviewSkillSourcePackage 只核对用户明确指定的包，不解析任何运行配置或发现目录。
func (Service) ReviewSkillSourcePackage(ctx context.Context, source string) (skills.ReviewedSkillPackage, error) {
	if err := ctx.Err(); err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	canonical, info, err := reviewedSkillPhysicalDirectory(source)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	report, err := skills.ReviewSkillSource(canonical, openSkillPackageView)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	actual, err := os.Lstat(canonical)
	if err != nil || !actual.IsDir() || !os.SameFile(info, actual) {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	if err := ctx.Err(); err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	return report, nil
}

// reviewedSkillRootObservation 记录已存在根或最深真实已存在祖先；从不遍历技能正文。
type reviewedSkillRootObservation struct {
	path         string
	info         os.FileInfo
	ancestor     string
	ancestorInfo os.FileInfo
}

func observeReviewedSkillRoot(path, name string) (reviewedSkillRootObservation, error) {
	return observeReviewedSkillRootSelection(path, name, nil)
}

// observeReviewedSkillRootSelection 只有启用操作对原目标根允许已固定实体包；
// 普通安装和所有其他发现根仍将同名项视为冲突。
func observeReviewedSkillRootSelection(path, name string, allowed os.FileInfo) (reviewedSkillRootObservation, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return reviewedSkillRootObservation{}, errReviewedSkillRoot
	}
	info, err := os.Lstat(path)
	if err == nil {
		canonical, current, e := reviewedSkillPhysicalDirectory(path)
		if e != nil || canonical != path || !os.SameFile(info, current) {
			return reviewedSkillRootObservation{}, errReviewedSkillRoot
		}
		root, e := os.OpenRoot(path)
		if e != nil {
			return reviewedSkillRootObservation{}, errReviewedSkillRoot
		}
		defer root.Close()
		actual, e := root.Stat(".")
		if e != nil || !os.SameFile(info, actual) {
			return reviewedSkillRootObservation{}, errReviewedSkillRoot
		}
		selected, e := root.Lstat(name)
		if allowed != nil {
			if e != nil || !selected.IsDir() || !os.SameFile(selected, allowed) {
				return reviewedSkillRootObservation{}, errReviewedSkillRoot
			}
		} else if e == nil {
			return reviewedSkillRootObservation{}, errReviewedSkillName
		} else if !errors.Is(e, os.ErrNotExist) {
			return reviewedSkillRootObservation{}, errReviewedSkillRoot
		}
		fresh, e := os.Lstat(path)
		if e != nil || !os.SameFile(fresh, actual) {
			return reviewedSkillRootObservation{}, errReviewedSkillRoot
		}
		return reviewedSkillRootObservation{path: path, info: info, ancestor: path, ancestorInfo: info}, nil
	}
	if allowed != nil || !errors.Is(err, os.ErrNotExist) {
		return reviewedSkillRootObservation{}, errReviewedSkillRoot
	}
	// 缺失只能由真实目录的缺失后缀解释；断链、别名和不可访问均不视为不存在。
	for ancestor := filepath.Dir(path); ; ancestor = filepath.Dir(ancestor) {
		a, e := os.Lstat(ancestor)
		if e == nil {
			canonical, current, e := reviewedSkillPhysicalDirectory(ancestor)
			if e != nil || canonical != ancestor || !os.SameFile(a, current) {
				return reviewedSkillRootObservation{}, errReviewedSkillRoot
			}
			// 避免检查祖先期间新根出现仍被标记为缺失。
			if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
				return reviewedSkillRootObservation{}, errReviewedSkillRoot
			}
			return reviewedSkillRootObservation{path: path, ancestor: ancestor, ancestorInfo: a}, nil
		}
		if !errors.Is(e, os.ErrNotExist) || filepath.Dir(ancestor) == ancestor {
			return reviewedSkillRootObservation{}, errReviewedSkillRoot
		}
	}
}

func reviewedSkillContains(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && (relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

// reviewedSkillDiscoveryPaths 只采用实际 coding 装配可见的固定根；比旧发现更严格，
// 不能通过配置无效外部根或别名来声称没有名称冲突。
func reviewedSkillDiscoveryPaths(workspace, home string, cfg config.SkillsConfig) ([]string, error) {
	roots := []string{filepath.Join(workspace, ".agent", "skills")}
	if cfg.Shared {
		roots = append(roots, filepath.Join(workspace, ".agents", "skills"))
	}
	roots = append(roots, filepath.Join(home, ".yifold", "skills"))
	if cfg.Shared {
		roots = append(roots, filepath.Join(home, ".agents", "skills"))
	}
	if cfg.Skillshare {
		roots = append(roots, filepath.Join(home, ".config", "skillshare", "skills"))
	}
	for _, entry := range cfg.ExtraDirs {
		// 与现有 SkillsWithConfig 的路径选择完全一致，但未定义或异常的配置失败关闭。
		entry = strings.TrimSpace(entry)
		if strings.HasPrefix(entry, "~/") {
			entry = filepath.Join(home, entry[2:])
		}
		if !filepath.IsAbs(entry) || filepath.Clean(entry) != entry {
			return nil, errReviewedSkillRoot
		}
		roots = append(roots, entry)
	}
	seen := map[string]bool{}
	for _, path := range roots {
		if seen[path] {
			return nil, errReviewedSkillRoot
		}
		seen[path] = true
	}
	return roots, nil
}

// InstallReviewedWorkspaceSkill 仅向既有原生工作区技能目录安装已核对的完整包。
// 外部根不受目标安装锁约束；仅证明发布前两次有界同名观测，不承诺未来无冲突。
func (service Service) InstallReviewedWorkspaceSkill(ctx context.Context, workspace string, cfg config.Config, source, expectedDigest string) (skills.ReviewedSkillPackage, error) {
	if err := ctx.Err(); err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	if cfg.Preset != config.PresetCoding || cfg.Skills == nil || !cfg.Skills.Enabled || config.Validate(cfg) != nil || !contract.ValidEvidenceDigest(expectedDigest) {
		return skills.ReviewedSkillPackage{}, errors.New("reviewed installation requires explicit coding skill configuration and exact package digest")
	}
	selection := *cfg.Skills
	selection.ExtraDirs = append([]string(nil), selection.ExtraDirs...)
	physical, workspaceInfo, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	canonical, sourceInfo, err := reviewedSkillPhysicalDirectory(source)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	homePath, err := os.UserHomeDir()
	if err != nil {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	home, homeInfo, err := reviewedSkillPhysicalDirectory(homePath)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	roots, err := reviewedSkillDiscoveryPaths(physical, home, selection)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	for _, path := range roots {
		if reviewedSkillContains(path, canonical) || reviewedSkillContains(canonical, path) {
			return skills.ReviewedSkillPackage{}, errors.New("reviewed candidate must be outside configured skill discovery roots")
		}
	}
	// 不通过 .agent 或 skills 的本机别名选择另一个目标，即使链接仍位于工作区。
	view, err := tools.NewWorkspace(physical, nil, 0, 0, 0)
	if err != nil {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	target, _, err := view.Resolve(filepath.Join(".agent", "skills"))
	if err != nil || target != roots[0] {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	preview, err := service.ReviewSkillSourcePackage(ctx, canonical)
	if err != nil {
		return skills.ReviewedSkillPackage{}, err
	}
	if preview.PackageDigest != expectedDigest || !skills.ValidSkillName(preview.Name) {
		return skills.ReviewedSkillPackage{}, errors.New("reviewed skill package no longer matches the confirmation")
	}
	observations := make([]reviewedSkillRootObservation, len(roots))
	for index, path := range roots {
		observations[index], err = observeReviewedSkillRoot(path, preview.Name)
		if err != nil {
			return skills.ReviewedSkillPackage{}, err
		}
	}
	store, err := service.SkillStoreFor(physical, "workspace")
	if err != nil || store.Root != roots[0] {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	store, err = store.WithReviewedWorkspaceRoot(physical, workspaceInfo, func(path string, expected os.FileInfo) (skills.StoreLock, error) {
		return lock.AcquireExistingPinned(path, expected)
	})
	if err != nil {
		return skills.ReviewedSkillPackage{}, errReviewedSkillRoot
	}
	sameDirectory := func(path string, expected os.FileInfo) bool {
		current, err := os.Lstat(path)
		return err == nil && current.IsDir() && os.SameFile(current, expected)
	}
	beforePublish := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if name != preview.Name || !sameDirectory(physical, workspaceInfo) || !sameDirectory(canonical, sourceInfo) || !sameDirectory(home, homeInfo) {
			return errReviewedSkillRoot
		}
		for index, previous := range observations {
			if !sameDirectory(previous.ancestor, previous.ancestorInfo) {
				return errReviewedSkillRoot
			}
			current, err := observeReviewedSkillRoot(previous.path, name)
			if err != nil {
				return err
			}
			if previous.info != nil {
				if current.info == nil || !os.SameFile(previous.info, current.info) {
					return errReviewedSkillRoot
				}
			} else if index == 0 {
				// 安装锁由目标存储创建；第一次成功观测固定其实际 inode，后续必须相同。
				if current.info == nil {
					return errReviewedSkillRoot
				}
				observations[index] = current
			} else if current.info != nil {
				return errReviewedSkillRoot
			}
		}
		return nil
	}
	return store.InstallReviewedDisabled(canonical, expectedDigest, beforePublish)
}
