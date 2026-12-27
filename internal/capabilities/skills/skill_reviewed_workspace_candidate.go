// [INPUT]: 显式工作区真实身份与唯一候选名，只读受限包视图。
// [OUTPUT]: 固定 candidate-skill/<name> 目录下真实有效载荷的原规范摘要。
// [POS]: 不创建、不启用、不遍历其他候选正文；外部 CLI 仍用原显式来源合同。
package skills

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
)

const reviewedWorkspaceCandidateRoot = "candidate-skill"

// reviewedCandidateLiteralDirectory 仅限两级已固定父目录的名称/类型元数据。
// macOS 上 Lstat 可能解析大小写别名，故不能仅凭句柄声称原名字精确存在。
func reviewedCandidateLiteralDirectory(parent *os.Root, name string) bool {
	dir, err := parent.Open(".")
	if err != nil {
		return false
	}
	entries, readErr := dir.ReadDir(SkillMaxPackageEntries + 1)
	closeErr := dir.Close()
	if (readErr != nil && !errors.Is(readErr, io.EOF)) || closeErr != nil || len(entries) > SkillMaxPackageEntries {
		return false
	}
	found := false
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), name) {
			if found || entry.Name() != name || !entry.IsDir() {
				return false
			}
			found = true
		}
	}
	return found
}

// ReviewWorkspaceSkillCandidate 核对固定工作区候选的实际包，不读取任意目录。
// 两个外层目录只检查有界名称与类型；真正包内容始终经同一固定根有界读取。
func ReviewWorkspaceSkillCandidate(workspace string, identity os.FileInfo, name string, factory PackageViewFactory) (report ReviewedSkillPackage, err error) {
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || identity == nil || !identity.IsDir() ||
		!ValidSkillName(name) || string(contract.Redact([]byte(name))) != name || factory == nil {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	defer func() {
		if root.Close() != nil {
			report, err = ReviewedSkillPackage{}, errReviewedSkillSource
		}
	}()
	workspaceCurrent := func() bool {
		physical, e := filepath.EvalSymlinks(workspace)
		return e == nil && physical == workspace && reviewedSkillRootCurrent(root, workspace, identity)
	}
	if !workspaceCurrent() || !reviewedCandidateLiteralDirectory(root, reviewedWorkspaceCandidateRoot) {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	parent, parentInfo, err := openReviewedChild(root, reviewedWorkspaceCandidateRoot, workspaceCurrent, false)
	if err != nil {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	defer func() {
		if parent.Close() != nil {
			report, err = ReviewedSkillPackage{}, errReviewedSkillSource
		}
	}()
	parentCurrent := func() bool {
		return workspaceCurrent() && reviewedChildCurrent(root, reviewedWorkspaceCandidateRoot, parent, parentInfo)
	}
	if !parentCurrent() || !reviewedCandidateLiteralDirectory(parent, name) {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	pkg, pkgInfo, err := openReviewedChild(parent, name, parentCurrent, false)
	if err != nil {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	defer func() {
		if pkg.Close() != nil {
			report, err = ReviewedSkillPackage{}, errReviewedSkillSource
		}
	}()
	path := filepath.Join(workspace, reviewedWorkspaceCandidateRoot, name)
	current := func() bool {
		return parentCurrent() && reviewedChildCurrent(parent, name, pkg, pkgInfo) &&
			reviewedSkillRootCurrent(pkg, path, pkgInfo)
	}
	exact := func() bool {
		return current() && reviewedCandidateLiteralDirectory(root, reviewedWorkspaceCandidateRoot) &&
			reviewedCandidateLiteralDirectory(parent, name) && current()
	}
	if !exact() {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	// 注入的视图只负责路径/敏感性校验。即便打开视图时目录变化，后续不会
	// 把视图所在的另一份根当成内容来源；实际读取始终固定在原 pkg。
	view, canonical, err := openPackageView(factory, path)
	if err != nil || canonical != path || !exact() {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	snapshot, err := readReviewedSkillOpened(pkg, pkgInfo, view, path, name, reviewedSkillSourceMode, exact, current)
	if err != nil || !exact() {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	return snapshot.report, nil
}
