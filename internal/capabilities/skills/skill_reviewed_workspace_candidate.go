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

// reviewedWorkspaceCandidate 在一次明确审阅操作的每次来源读取中保持三个原物理根句柄。
type reviewedWorkspaceCandidate struct {
	workspace, path, name         string
	identity, parentInfo, pkgInfo os.FileInfo
	root, parent, pkg             *os.Root
	factory                       PackageViewFactory
}

func (c *reviewedWorkspaceCandidate) workspaceCurrent() bool {
	physical, err := filepath.EvalSymlinks(c.workspace)
	return err == nil && physical == c.workspace && reviewedSkillRootCurrent(c.root, c.workspace, c.identity)
}

func (c *reviewedWorkspaceCandidate) parentCurrent() bool {
	return c.workspaceCurrent() && reviewedChildCurrent(c.root, reviewedWorkspaceCandidateRoot, c.parent, c.parentInfo)
}

func (c *reviewedWorkspaceCandidate) current() bool {
	return c.parentCurrent() && reviewedChildCurrent(c.parent, c.name, c.pkg, c.pkgInfo) &&
		reviewedSkillRootCurrent(c.pkg, c.path, c.pkgInfo)
}

func (c *reviewedWorkspaceCandidate) exact() bool {
	return c.current() && reviewedCandidateLiteralDirectory(c.root, reviewedWorkspaceCandidateRoot) &&
		reviewedCandidateLiteralDirectory(c.parent, c.name) && c.current()
}

func (c *reviewedWorkspaceCandidate) close() error {
	var err error
	for _, root := range []*os.Root{c.pkg, c.parent, c.root} {
		if root != nil {
			err = errors.Join(err, root.Close())
		}
	}
	return err
}

// openReviewedWorkspaceCandidate 不创建目录，并一次固定原工作区、候选父根和选定包。
func openReviewedWorkspaceCandidate(workspace string, identity os.FileInfo, name string, factory PackageViewFactory) (*reviewedWorkspaceCandidate, error) {
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || identity == nil || !identity.IsDir() ||
		!ValidSkillName(name) || string(contract.Redact([]byte(name))) != name || factory == nil {
		return nil, errReviewedSkillSource
	}
	c := &reviewedWorkspaceCandidate{workspace: workspace, identity: identity, name: name, path: filepath.Join(workspace, reviewedWorkspaceCandidateRoot, name), factory: factory}
	var err error
	c.root, err = os.OpenRoot(workspace)
	if err != nil {
		return nil, errReviewedSkillSource
	}
	success := false
	defer func() {
		if !success {
			_ = c.close()
		}
	}()
	if !c.workspaceCurrent() || !reviewedCandidateLiteralDirectory(c.root, reviewedWorkspaceCandidateRoot) {
		return nil, errReviewedSkillSource
	}
	c.parent, c.parentInfo, err = openReviewedChild(c.root, reviewedWorkspaceCandidateRoot, c.workspaceCurrent, false)
	if err != nil || !c.parentCurrent() || !reviewedCandidateLiteralDirectory(c.parent, name) {
		return nil, errReviewedSkillSource
	}
	c.pkg, c.pkgInfo, err = openReviewedChild(c.parent, name, c.parentCurrent, false)
	if err != nil || !c.exact() {
		return nil, errReviewedSkillSource
	}
	success = true
	return c, nil
}

// read 每次重核固定句柄及实际路径；工厂只提供路径/敏感性校验，绝不另开正文来源。
func (c *reviewedWorkspaceCandidate) read(logicalName string) (reviewedSkillSnapshot, error) {
	if logicalName != "" && logicalName != c.name || !c.exact() {
		return reviewedSkillSnapshot{}, errReviewedSkillSource
	}
	view, canonical, err := openPackageView(c.factory, c.path)
	if err != nil || canonical != c.path || !c.exact() {
		return reviewedSkillSnapshot{}, errReviewedSkillSource
	}
	snapshot, err := readReviewedSkillOpened(c.pkg, c.pkgInfo, view, c.path, c.name, reviewedSkillSourceMode, c.exact, c.current)
	if err != nil || !c.exact() {
		return reviewedSkillSnapshot{}, errReviewedSkillSource
	}
	return snapshot, nil
}

// ReviewWorkspaceSkillCandidate 核对固定工作区候选的实际包，不读取任意目录。
// 两个外层目录只检查有界名称与类型；真正包内容始终经同一固定根有界读取。
func ReviewWorkspaceSkillCandidate(workspace string, identity os.FileInfo, name string, factory PackageViewFactory) (report ReviewedSkillPackage, err error) {
	c, err := openReviewedWorkspaceCandidate(workspace, identity, name, factory)
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	defer func() {
		if c.close() != nil {
			report, err = ReviewedSkillPackage{}, errReviewedSkillSource
		}
	}()
	snapshot, err := c.read(name)
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	return snapshot.report, nil
}

// InstallReviewedWorkspaceCandidateDisabled 与目标存储共享同一真实工作区身份。
// 固定候选全程保持同一源根，预览后的任何不等不允许发布。现有旧CLI仍采用其显式来源合同。
func (store SkillStore) InstallReviewedWorkspaceCandidateDisabled(name string, expected ReviewedSkillPackage, beforePublish func(name string) error) (report ReviewedSkillPackage, err error) {
	if !reviewedSkillPublicationSupported() {
		return ReviewedSkillPackage{}, ErrReviewedSkillInstallUnsupported
	}
	if store.reviewedAnchor == nil {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	return store.InstallReviewedWorkspaceCandidateFromDisabled(store.reviewedAnchor.path, store.reviewedAnchor.identity, name, expected, beforePublish)
}

// InstallReviewedWorkspaceCandidateFromDisabled pins the explicitly chosen fixed
// candidate at a separate original workspace while retaining the destination
// store's original lock. The caller must verify the source's accepted history.
func (store SkillStore) InstallReviewedWorkspaceCandidateFromDisabled(sourceWorkspace string, sourceIdentity os.FileInfo, name string, expected ReviewedSkillPackage, beforePublish func(name string) error) (report ReviewedSkillPackage, err error) {
	if !reviewedSkillPublicationSupported() {
		return ReviewedSkillPackage{}, ErrReviewedSkillInstallUnsupported
	}
	anchor := store.reviewedAnchor
	if anchor == nil || anchor.acquire == nil || store.Root != filepath.Join(anchor.path, ".agent", "skills") ||
		name != expected.Name || !ValidSkillName(name) || string(contract.Redact([]byte(name))) != name ||
		!contract.ValidEvidenceDigest(expected.PackageDigest) || expected.PackageFiles <= 0 || expected.PackageFiles > SkillMaxFiles ||
		expected.PackageBytes <= 0 || expected.PackageBytes > SkillMaxPackageBytes || beforePublish == nil {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	c, err := openReviewedWorkspaceCandidate(sourceWorkspace, sourceIdentity, name, store.openPackage)
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	defer func() {
		if closeErr := c.close(); closeErr != nil {
			// 已成功发布后关闭源失败，也不能补装、回滚或称为明确未安装。
			if err == nil || errors.Is(err, ErrReviewedSkillInstallUnconfirmed) {
				report, err = ReviewedSkillPackage{}, ErrReviewedSkillInstallUnconfirmed
			} else {
				report, err = ReviewedSkillPackage{}, errors.Join(err, closeErr)
			}
		}
	}()
	return store.installReviewedDisabled(expected.PackageDigest, beforePublish, c.read, &expected, c.exact)
}
