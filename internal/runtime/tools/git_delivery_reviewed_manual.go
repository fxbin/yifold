// [INPUT]: 原普通任务已审手动技能身份、固定工作区及单父本机提交。
// [OUTPUT]: 在实际锁和有界物理核对下排除唯一的本机技能管理目录。
// [POS]: 不改变普通/投影交付范围，不创建锁或读取额外资源、凭据。
package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// ReviewedManualGitSelection 只由 App 从原冻结任务及现存已审核包构建。
type ReviewedManualGitSelection struct {
	Name, SkillSHA256 string
	Bytes             int64
}

const reviewedManualGitLockName = ".yifold-skills.lock"

var reviewedManualGitName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (s ReviewedManualGitSelection) valid() bool {
	return len(s.Name) <= 64 && reviewedManualGitName.MatchString(s.Name) && !sensitivePath(s.Name) &&
		string(contract.Redact([]byte(s.Name))) == s.Name && contract.ValidEvidenceDigest(s.SkillSHA256) && s.Bytes > 0 && s.Bytes <= 64*1024
}

// ReviewedManualGitObservation 保存同一批实际目录和文件身份，仅供 App 两次采样比较。
type ReviewedManualGitObservation struct {
	selection ReviewedManualGitSelection
	entries   [6]os.FileInfo // workspace, .agent, skills, package, lock, SKILL.md
}

// Same 比较物理身份、模式和观测元数据；零值不是可信观察。
func (a ReviewedManualGitObservation) Same(b ReviewedManualGitObservation) bool {
	if a.selection != b.selection || !a.selection.valid() {
		return false
	}
	for i, info := range a.entries {
		if !reviewedManualGitSame(info, b.entries[i]) {
			return false
		}
	}
	return true
}

// MatchesWorkspacePackage 将 App 另一次语义审阅的原工作区及包身份与本次实际样本对齐。
// 不导出文件身份，不把历史字节相同视为同一当前目录。
func (a ReviewedManualGitObservation) MatchesWorkspacePackage(workspaceInfo, packageInfo os.FileInfo) bool {
	if !a.selection.valid() || workspaceInfo == nil || packageInfo == nil || a.entries[0] == nil || a.entries[3] == nil {
		return false
	}
	return workspaceInfo.IsDir() && packageInfo.IsDir() &&
		os.SameFile(a.entries[0], workspaceInfo) && a.entries[0].Mode() == workspaceInfo.Mode() &&
		os.SameFile(a.entries[3], packageInfo) && a.entries[3].Mode() == packageInfo.Mode()
}

func reviewedManualGitSame(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() &&
		a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

type reviewedManualGitGuard struct {
	path     string
	roots    [4]*os.Root // pinned workspace borrowed from caller; others owned
	observed ReviewedManualGitObservation
	lease    *lock.Lock
}

func reviewedManualGitDir(info os.FileInfo, pkg bool) bool {
	return info != nil && info.IsDir() && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0 &&
		(!pkg || info.Mode().Perm() == 0700)
}

// CheckGitDeliveryWithReviewedManualSkill 仅在唯一原生技能管理布局仍与冻结内容一致时，
// 核对其余物化工作区、全量索引和原 Git 对象。不会把管理文件当作交付文件。
func (workspace Workspace) CheckGitDeliveryWithReviewedManualSkill(ctx context.Context, head string, selection ReviewedManualGitSelection) (result LocalGitDelivery, observation ReviewedManualGitObservation, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	if !reviewedManualGitPlatformAvailable() || !workspace.observation || !selection.valid() {
		return result, observation, errDeliveryLayout
	}
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return result, observation, errDeliveryLayout
	}
	defer func() {
		if root.Close() != nil {
			result, observation, err = LocalGitDelivery{}, ReviewedManualGitObservation{}, errDeliveryLayout
		}
	}()
	guard, err := openReviewedManualGitGuard(workspace.Root, root, selection)
	if err != nil {
		return result, observation, err
	}
	defer func() {
		if guard.close() != nil {
			result, observation, err = LocalGitDelivery{}, ReviewedManualGitObservation{}, errDeliveryLayout
		}
	}()
	result, err = workspace.checkGitDelivery(ctx, root, head, guard)
	if err != nil {
		return LocalGitDelivery{}, ReviewedManualGitObservation{}, err
	}
	if err = ctx.Err(); err != nil {
		return LocalGitDelivery{}, ReviewedManualGitObservation{}, err
	}
	return result, guard.observed, nil
}

func openReviewedManualGitGuard(path string, root *os.Root, selection ReviewedManualGitSelection) (*reviewedManualGitGuard, error) {
	g := &reviewedManualGitGuard{path: path, observed: ReviewedManualGitObservation{selection: selection}}
	g.roots[0] = root
	success := false
	defer func() {
		if !success {
			_ = g.close()
		}
	}()
	info, err := root.Stat(".")
	if err != nil || !reviewedManualGitDir(info, false) {
		return nil, errDeliveryLayout
	}
	g.observed.entries[0] = info
	if !g.workspaceCurrent() {
		return nil, errDeliveryLayout
	}
	names := []string{".agent", "skills", selection.Name}
	for i, name := range names {
		parent := g.roots[i]
		info, err := parent.Lstat(name)
		if err != nil || !reviewedManualGitDir(info, i == 2) || !reviewedManualGitManagedDirSafe(info) {
			return nil, errDeliveryLayout
		}
		child, err := parent.OpenRoot(name)
		if err != nil {
			return nil, errDeliveryLayout
		}
		g.roots[i+1], g.observed.entries[i+1] = child, info
		if !g.childCurrent(i+1, name) {
			return nil, errDeliveryLayout
		}
	}
	if !g.exactLayout() {
		return nil, errDeliveryLayout
	}
	_, lockInfo, err := reviewedManualGitRead(g.roots[2], reviewedManualGitLockName, 0)
	if err != nil {
		return nil, errDeliveryLayout
	}
	g.observed.entries[4] = lockInfo
	g.lease, err = lock.AcquireExistingPinned(filepath.Join(path, ".agent", "skills", reviewedManualGitLockName), lockInfo)
	if err != nil {
		return nil, errDeliveryLayout
	}
	raw, skillInfo, err := reviewedManualGitRead(g.roots[3], "SKILL.md", selection.Bytes)
	if err != nil || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != selection.SkillSHA256 {
		return nil, errDeliveryLayout
	}
	g.observed.entries[5] = skillInfo
	if g.verify() != nil {
		return nil, errDeliveryLayout
	}
	success = true
	return g, nil
}

func (g *reviewedManualGitGuard) close() error {
	var err error
	if g.lease != nil {
		err = g.lease.Release()
	}
	for i := 3; i >= 1; i-- {
		if g.roots[i] != nil {
			err = errors.Join(err, g.roots[i].Close())
		}
	}
	return err
}

func (g *reviewedManualGitGuard) workspaceCurrent() bool {
	canonical, err := filepath.EvalSymlinks(g.path)
	if err != nil || canonical != g.path {
		return false
	}
	pathInfo, err := os.Lstat(g.path)
	pinInfo, pinErr := g.roots[0].Stat(".")
	return err == nil && pinErr == nil && reviewedManualGitSame(g.observed.entries[0], pathInfo) && reviewedManualGitSame(g.observed.entries[0], pinInfo)
}

func (g *reviewedManualGitGuard) childCurrent(i int, name string) bool {
	pathInfo, err := g.roots[i-1].Lstat(name)
	pinInfo, pinErr := g.roots[i].Stat(".")
	return err == nil && pinErr == nil && reviewedManualGitManagedDirSafe(pathInfo) && reviewedManualGitManagedDirSafe(pinInfo) && reviewedManualGitSame(g.observed.entries[i], pathInfo) && reviewedManualGitSame(g.observed.entries[i], pinInfo)
}

// exactLayout 枚举严格上界及指定类型，不打开任一额外项。
func (g *reviewedManualGitGuard) exactLayout() bool {
	return reviewedManualGitEntries(g.roots[1], map[string]bool{"skills": true}) &&
		reviewedManualGitEntries(g.roots[2], map[string]bool{reviewedManualGitLockName: false, g.observed.selection.Name: true}) &&
		reviewedManualGitEntries(g.roots[3], map[string]bool{"SKILL.md": false})
}

func reviewedManualGitEntries(root *os.Root, want map[string]bool) bool {
	dir, err := root.Open(".")
	if err != nil {
		return false
	}
	entries, readErr := dir.ReadDir(len(want) + 1)
	closeErr := dir.Close()
	if (readErr != nil && !errors.Is(readErr, io.EOF)) || closeErr != nil || len(entries) != len(want) {
		return false
	}
	for _, e := range entries {
		isDir, ok := want[e.Name()]
		if !ok || e.IsDir() != isDir || (!isDir && !e.Type().IsRegular()) {
			return false
		}
	}
	return true
}

// reviewedManualGitRead 同一固定父根下有界读取原普通私有单链接文件，
// 不在 FIFO 替换时阻塞，也不把文件名或原字节写入回执。
func reviewedManualGitRead(root *os.Root, name string, size int64) ([]byte, os.FileInfo, error) {
	before, err := root.Lstat(name)
	if err != nil || !reviewedManualGitFileSafe(before) || before.Size() != size {
		return nil, nil, errDeliveryLayout
	}
	file, err := openReviewedManualGitRegular(root, name)
	if err != nil {
		return nil, nil, errDeliveryLayout
	}
	opened, err := file.Stat()
	if err != nil || !reviewedManualGitFileSafe(opened) || !reviewedManualGitSame(before, opened) {
		_ = file.Close()
		return nil, nil, errDeliveryLayout
	}
	raw, readErr := io.ReadAll(io.LimitReader(file, size+1))
	after, statErr := file.Stat()
	closeErr := file.Close()
	current, pathErr := root.Lstat(name)
	if readErr != nil || statErr != nil || closeErr != nil || pathErr != nil || int64(len(raw)) != size ||
		!reviewedManualGitFileSafe(after) || !reviewedManualGitFileSafe(current) ||
		!reviewedManualGitSame(opened, after) || !reviewedManualGitSame(opened, current) {
		return nil, nil, errDeliveryLayout
	}
	return raw, current, nil
}

func (g *reviewedManualGitGuard) verify() error {
	if g.lease == nil || !g.workspaceCurrent() || !g.childCurrent(1, ".agent") || !g.childCurrent(2, "skills") ||
		!g.childCurrent(3, g.observed.selection.Name) || !g.exactLayout() {
		return errDeliveryLayout
	}
	_, lockInfo, err := reviewedManualGitRead(g.roots[2], reviewedManualGitLockName, 0)
	if err != nil || !reviewedManualGitSame(g.observed.entries[4], lockInfo) {
		return errDeliveryLayout
	}
	raw, skillInfo, err := reviewedManualGitRead(g.roots[3], "SKILL.md", g.observed.selection.Bytes)
	if err != nil || !reviewedManualGitSame(g.observed.entries[5], skillInfo) ||
		fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != g.observed.selection.SkillSHA256 ||
		!g.exactLayout() || !g.childCurrent(3, g.observed.selection.Name) || !g.childCurrent(2, "skills") || !g.childCurrent(1, ".agent") || !g.workspaceCurrent() {
		return errDeliveryLayout
	}
	return nil
}

// reviewedManualParentTree 只检查原父树根部元数据，拒绝管理路径的删除/迁移
// 被伪装成本机排除。绝不打开父树中的任何文件或子树。
func reviewedManualParentTree(ctx context.Context, path string, parent deliveryObject) error {
	tree, err := projectedCommitTree(parent, "")
	if err != nil {
		return err
	}
	objects, err := deliveryBatch(ctx, path, []string{tree}, 4<<20)
	if err != nil || len(objects) != 1 || objects[0].kind != "tree" {
		return errDeliveryLayout
	}
	data := objects[0].body
	for count := 0; len(data) > 0; count++ {
		if count >= 4096 {
			return errDeliveryLayout
		}
		raw, tail, ok := bytes.Cut(data, []byte{0})
		mode, name, split := strings.Cut(string(raw), " ")
		if !ok || !split || len(tail) < 20 || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") ||
			strings.EqualFold(name, ".agent") {
			return errDeliveryLayout
		}
		switch mode {
		case "100644", "100755", "40000", "120000", "160000":
		default:
			return errDeliveryLayout
		}
		data = tail[20:]
	}
	return nil
}
