package skills

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ReviewedSkillLockAcquirer 只接纳已核验实际原锁文件；不得自行创建或跟随链接。
type ReviewedSkillLockAcquirer func(path string, expected os.FileInfo) (StoreLock, error)

type reviewedSkillWorkspaceAnchor struct {
	path     string
	identity os.FileInfo
	acquire  ReviewedSkillLockAcquirer
}

// WithReviewedWorkspaceRoot 为新增禁用发布指定原工作区根和已有锁身份的接纳端口。
// 旧管理入口不使用此授权；新发布只允许固定 .agent/skills。
func (store SkillStore) WithReviewedWorkspaceRoot(workspace string, identity os.FileInfo, acquire ReviewedSkillLockAcquirer) (SkillStore, error) {
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || identity == nil || !identity.IsDir() || acquire == nil ||
		store.Root != filepath.Join(workspace, ".agent", "skills") {
		return SkillStore{}, errors.New("exact reviewed skill workspace root required")
	}
	current, err := os.Lstat(workspace)
	if err != nil || !current.IsDir() || !os.SameFile(identity, current) {
		return SkillStore{}, errors.New("reviewed skill workspace changed")
	}
	store.reviewedAnchor = &reviewedSkillWorkspaceAnchor{workspace, identity, acquire}
	return store, nil
}

// openReviewedChild 只在固定父根创建明确直属目录，不使用跟随祖先链接的 MkdirAll。
func openReviewedChild(parent *os.Root, name string, verifyParent func() bool, create bool) (*os.Root, os.FileInfo, error) {
	invalid := errors.New("reviewed skill workspace directory changed or unavailable")
	if !verifyParent() {
		return nil, nil, invalid
	}
	info, err := parent.Lstat(name)
	if create && errors.Is(err, fs.ErrNotExist) {
		if err := parent.Mkdir(name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, nil, invalid
		}
		if err := syncSkillStore(parent); err != nil {
			return nil, nil, invalid
		}
		info, err = parent.Lstat(name)
	}
	if err != nil || !info.IsDir() || !verifyParent() {
		return nil, nil, invalid
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, nil, invalid
	}
	if !reviewedChildCurrent(parent, name, root, info) || !verifyParent() {
		_ = root.Close()
		return nil, nil, invalid
	}
	return root, info, nil
}

func reviewedChildCurrent(parent *os.Root, name string, child *os.Root, identity os.FileInfo) bool {
	pinned, pinErr := child.Stat(".")
	current, currentErr := parent.Lstat(name)
	return pinErr == nil && currentErr == nil && current.IsDir() && os.SameFile(identity, pinned) && os.SameFile(identity, current)
}

// openReviewedWorkspace 先固定原工作区和两个直属目录，随后仅在原根内建立空旧锁文件。
// 原有锁接纳端口必须以无创建/不跟踪链接方式验证并持有同一个实际 inode。
func (store SkillStore) openReviewedWorkspace() (*os.Root, func() bool, func() error, error) {
	return store.openReviewedWorkspaceMode(true)
}

// openReviewedWorkspaceExisting 不创建工作区目录或锁，只接纳已存在的同一原锁。
func (store SkillStore) openReviewedWorkspaceExisting() (*os.Root, func() bool, func() error, error) {
	return store.openReviewedWorkspaceMode(false)
}

func (store SkillStore) openReviewedWorkspaceMode(create bool) (*os.Root, func() bool, func() error, error) {
	a := store.reviewedAnchor
	invalid := errors.New("reviewed skill store root or lock changed")
	if a == nil || store.openPackage == nil || a.acquire == nil || store.Root != filepath.Join(a.path, ".agent", "skills") {
		return nil, nil, nil, invalid
	}
	workspace, err := os.OpenRoot(a.path)
	if err != nil {
		return nil, nil, nil, invalid
	}
	verifyWorkspace := func() bool { return reviewedSkillRootCurrent(workspace, a.path, a.identity) }
	agent, agentInfo, err := openReviewedChild(workspace, ".agent", verifyWorkspace, create)
	if err != nil {
		_ = workspace.Close()
		return nil, nil, nil, err
	}
	verifyAgent := func() bool {
		return verifyWorkspace() && reviewedChildCurrent(workspace, ".agent", agent, agentInfo)
	}
	root, rootInfo, err := openReviewedChild(agent, "skills", verifyAgent, create)
	if err != nil {
		_ = agent.Close()
		_ = workspace.Close()
		return nil, nil, nil, err
	}
	closeRoots := func() error { return errors.Join(root.Close(), agent.Close(), workspace.Close()) }
	verifyRoot := func() bool {
		return verifyAgent() && reviewedChildCurrent(agent, "skills", root, rootInfo) &&
			reviewedSkillRootCurrent(root, store.Root, rootInfo)
	}
	if !verifyRoot() {
		_ = closeRoots()
		return nil, nil, nil, invalid
	}
	const lockName = ".yifold-skills.lock"
	info, err := root.Lstat(lockName)
	if create && errors.Is(err, fs.ErrNotExist) {
		file, createErr := root.OpenFile(lockName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if createErr == nil {
			if err := errors.Join(file.Sync(), file.Close(), syncSkillStore(root)); err != nil {
				_ = closeRoots()
				return nil, nil, nil, invalid
			}
		} else if !errors.Is(createErr, fs.ErrExist) {
			_ = closeRoots()
			return nil, nil, nil, invalid
		}
		info, err = root.Lstat(lockName)
	}
	if err != nil || !reviewedSkillModeOK(info) || !reviewedSkillPublishedMode(info, false) || !verifyRoot() {
		_ = closeRoots()
		return nil, nil, nil, invalid
	}
	verifyLocked := func() bool {
		actual, err := root.Lstat(lockName)
		return err == nil && reviewedSkillModeOK(actual) && reviewedSkillPublishedMode(actual, false) &&
			os.SameFile(info, actual) && verifyRoot()
	}
	guard, err := a.acquire(filepath.Join(store.Root, lockName), info)
	if err != nil || guard == nil {
		_ = closeRoots()
		if guard != nil {
			_ = guard.Release()
		}
		return nil, nil, nil, errors.New("reviewed skill store is locked or unavailable")
	}
	closeStore := func() error { return errors.Join(guard.Release(), closeRoots()) }
	if !verifyLocked() {
		_ = closeStore()
		return nil, nil, nil, invalid
	}
	return root, verifyLocked, closeStore, nil
}
