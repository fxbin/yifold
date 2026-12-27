// [INPUT]: 原任务唯一已选技能、明确补充核对的有限本地管理包、固定 Git 候选。
// [OUTPUT]: 在同一原锁及所有精确物理身份下核对本机交付，独立多包投影。
// [POS]: 不加载或授予补充技能、不扫描或忽略未选包、不改变旧单包或远端交付。
package tools

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// reviewedManualDeliveryGuard 是固定技能管理例外的内部封闭端口。原普通路径仍传 nil。
type reviewedManualDeliveryGuard interface {
	verify() error
	deliveryProjection() (string, int, string)
}

func (*reviewedManualGitGuard) deliveryProjection() (string, int, string) {
	return "reviewed_manual_skill_v1", 0, ""
}

const reviewedManualGitSetMarker = ".yifold-disabled"

// ReviewedManualGitCompanion 是调用方明确选择的补充本机管理包身份，不是技能使用授权。
type ReviewedManualGitCompanion struct {
	Name        string `json:"name"`
	SkillSHA256 string `json:"skill_sha256"`
	Bytes       int64  `json:"bytes"`
	Enabled     bool   `json:"enabled"`
}

func (c ReviewedManualGitCompanion) valid() bool {
	return (ReviewedManualGitSelection{Name: c.Name, SkillSHA256: c.SkillSHA256, Bytes: c.Bytes}).valid()
}

// ReviewedManualGitSetDigest 仅重建有界明确集合的身份，不读取或核验文件。
// 补充项必须按名称严格排序，且不得重复或包含原唯一选中技能。
func ReviewedManualGitSetDigest(selection ReviewedManualGitSelection, companions []ReviewedManualGitCompanion) (string, error) {
	if !selection.valid() || len(companions) < 1 || len(companions) > 7 {
		return "", errDeliveryLayout
	}
	packages := []ReviewedManualGitCompanion{{Name: selection.Name, SkillSHA256: selection.SkillSHA256, Bytes: selection.Bytes, Enabled: true}}
	previous := ""
	for _, c := range companions {
		if !c.valid() || c.Name == selection.Name || c.Name <= previous {
			return "", errDeliveryLayout
		}
		packages = append(packages, c)
		previous = c.Name
	}
	slices.SortFunc(packages, func(a, b ReviewedManualGitCompanion) int { return strings.Compare(a.Name, b.Name) })
	return canonicaljson.Fingerprint("yifold.git.reviewed-manual-skills.v2", struct {
		SelectedName string                       `json:"selected_name"`
		Packages     []ReviewedManualGitCompanion `json:"packages"`
	}{selection.Name, packages})
}

type reviewedManualGitCompanionObservation struct {
	selection                          ReviewedManualGitCompanion
	packageInfo, skillInfo, markerInfo os.FileInfo
}

// ReviewedManualGitSetObservation 保存同一次实际原根、所有明确核对包及标记的物理身份。
// 不导出目录/正文或将此观察解释为新的运行权限。
type ReviewedManualGitSetObservation struct {
	selected   ReviewedManualGitObservation
	companions []reviewedManualGitCompanionObservation
	digest     string
}

func (a ReviewedManualGitSetObservation) valid() bool {
	if a.digest == "" || !a.selected.Same(a.selected) {
		return false
	}
	companions := make([]ReviewedManualGitCompanion, 0, len(a.companions))
	for _, c := range a.companions {
		if c.packageInfo == nil || c.skillInfo == nil || c.selection.Enabled == (c.markerInfo != nil) {
			return false
		}
		companions = append(companions, c.selection)
	}
	digest, err := ReviewedManualGitSetDigest(a.selected.selection, companions)
	return err == nil && digest == a.digest
}

// Same 比较原选中与所有明确补充包实际物理身份、模式、观测元数据和内容摘要。
func (a ReviewedManualGitSetObservation) Same(b ReviewedManualGitSetObservation) bool {
	if !a.valid() || !b.valid() || a.digest != b.digest || !a.selected.Same(b.selected) || len(a.companions) != len(b.companions) {
		return false
	}
	for i, c := range a.companions {
		other := b.companions[i]
		if c.selection != other.selection || !reviewedManualGitSame(c.packageInfo, other.packageInfo) ||
			!reviewedManualGitSame(c.skillInfo, other.skillInfo) ||
			(c.markerInfo != nil && !reviewedManualGitSame(c.markerInfo, other.markerInfo)) {
			return false
		}
	}
	return true
}

// MatchesWorkspacePackage 将 App 的同名物理包样本与本次实际集合样本精确对齐。
func (a ReviewedManualGitSetObservation) MatchesWorkspacePackage(name string, workspaceInfo, packageInfo os.FileInfo) bool {
	if !a.valid() {
		return false
	}
	if name == a.selected.selection.Name {
		return a.selected.MatchesWorkspacePackage(workspaceInfo, packageInfo)
	}
	if workspaceInfo == nil || packageInfo == nil || !workspaceInfo.IsDir() || !packageInfo.IsDir() ||
		!os.SameFile(a.selected.entries[0], workspaceInfo) || a.selected.entries[0].Mode() != workspaceInfo.Mode() {
		return false
	}
	for _, c := range a.companions {
		if c.selection.Name == name {
			return os.SameFile(c.packageInfo, packageInfo) && c.packageInfo.Mode() == packageInfo.Mode()
		}
	}
	return false
}

type reviewedManualGitSetGuard struct {
	base     *reviewedManualGitGuard
	roots    []*os.Root // 补充包；base 借用 workspace、持锁并关闭其余三根
	observed ReviewedManualGitSetObservation
}

func (g *reviewedManualGitSetGuard) deliveryProjection() (string, int, string) {
	return "reviewed_manual_skills_v2", len(g.observed.companions) + 1, g.observed.digest
}

// CheckGitDeliveryWithReviewedManualSkills 只允许明确且完整的本机技能管理集合。
// 原任务选中技能仍必须已启用；补充项不因此成为已选择、已加载或已验证运行的技能。
func (workspace Workspace) CheckGitDeliveryWithReviewedManualSkills(ctx context.Context, head string, selection ReviewedManualGitSelection, companions []ReviewedManualGitCompanion) (result LocalGitDelivery, observation ReviewedManualGitSetObservation, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	if !reviewedManualGitPlatformAvailable() || !workspace.observation || len(companions) < 1 || len(companions) > 7 {
		return result, observation, errDeliveryLayout
	}
	companions = slices.Clone(companions)
	digest, err := ReviewedManualGitSetDigest(selection, companions)
	if err != nil {
		return result, observation, err
	}
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return result, observation, errDeliveryLayout
	}
	defer func() {
		if root.Close() != nil {
			result, observation, err = LocalGitDelivery{}, ReviewedManualGitSetObservation{}, errDeliveryLayout
		}
	}()
	guard, err := openReviewedManualGitSetGuard(workspace.Root, root, selection, companions, digest)
	if err != nil {
		return result, observation, err
	}
	defer func() {
		if guard.close() != nil {
			result, observation, err = LocalGitDelivery{}, ReviewedManualGitSetObservation{}, errDeliveryLayout
		}
	}()
	result, err = workspace.checkGitDelivery(ctx, root, head, guard)
	if err != nil {
		return LocalGitDelivery{}, ReviewedManualGitSetObservation{}, err
	}
	if err = ctx.Err(); err != nil {
		return LocalGitDelivery{}, ReviewedManualGitSetObservation{}, err
	}
	return result, guard.observed, nil
}

func openReviewedManualGitSetGuard(path string, root *os.Root, selection ReviewedManualGitSelection, companions []ReviewedManualGitCompanion, digest string) (*reviewedManualGitSetGuard, error) {
	expected, err := ReviewedManualGitSetDigest(selection, companions)
	if err != nil || digest != expected {
		return nil, errDeliveryLayout
	}
	base := &reviewedManualGitGuard{path: path, observed: ReviewedManualGitObservation{selection: selection}}
	base.roots[0] = root
	g := &reviewedManualGitSetGuard{base: base, roots: make([]*os.Root, len(companions)),
		observed: ReviewedManualGitSetObservation{digest: digest, companions: make([]reviewedManualGitCompanionObservation, len(companions))}}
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
	base.observed.entries[0] = info
	if !base.workspaceCurrent() {
		return nil, errDeliveryLayout
	}
	// 原选中包与两层管理祖先沿用旧单包的物理身份保护；不调用其单包布局判断。
	for i, name := range []string{".agent", "skills", selection.Name} {
		parent := base.roots[i]
		info, err := parent.Lstat(name)
		if err != nil || !reviewedManualGitDir(info, i == 2) || !reviewedManualGitManagedDirSafe(info) {
			return nil, errDeliveryLayout
		}
		child, err := parent.OpenRoot(name)
		if err != nil {
			return nil, errDeliveryLayout
		}
		base.roots[i+1], base.observed.entries[i+1] = child, info
		if !base.childCurrent(i+1, name) {
			return nil, errDeliveryLayout
		}
	}
	for i, c := range companions {
		info, err := base.roots[2].Lstat(c.Name)
		if err != nil || !reviewedManualGitDir(info, true) || !reviewedManualGitManagedDirSafe(info) {
			return nil, errDeliveryLayout
		}
		child, err := base.roots[2].OpenRoot(c.Name)
		if err != nil {
			return nil, errDeliveryLayout
		}
		g.roots[i] = child
		g.observed.companions[i] = reviewedManualGitCompanionObservation{selection: c, packageInfo: info}
		if !g.companionCurrent(i) {
			return nil, errDeliveryLayout
		}
	}
	if !g.exactLayout() || !g.rootsCurrent() {
		return nil, errDeliveryLayout
	}
	_, lockInfo, err := reviewedManualGitRead(base.roots[2], reviewedManualGitLockName, 0)
	if err != nil {
		return nil, errDeliveryLayout
	}
	base.observed.entries[4] = lockInfo
	base.lease, err = lock.AcquireExistingPinned(filepath.Join(path, ".agent", "skills", reviewedManualGitLockName), lockInfo)
	if err != nil || !g.exactLayout() || !g.rootsCurrent() {
		return nil, errDeliveryLayout
	}
	raw, skillInfo, err := reviewedManualGitRead(base.roots[3], "SKILL.md", selection.Bytes)
	if err != nil || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != selection.SkillSHA256 {
		return nil, errDeliveryLayout
	}
	base.observed.entries[5] = skillInfo
	g.observed.selected = base.observed
	for i, c := range companions {
		if !g.rootsCurrent() || !g.exactLayout() {
			return nil, errDeliveryLayout
		}
		raw, skill, err := reviewedManualGitRead(g.roots[i], "SKILL.md", c.Bytes)
		if err != nil || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != c.SkillSHA256 {
			return nil, errDeliveryLayout
		}
		g.observed.companions[i].skillInfo = skill
		if !c.Enabled {
			_, marker, err := reviewedManualGitRead(g.roots[i], reviewedManualGitSetMarker, 0)
			if err != nil {
				return nil, errDeliveryLayout
			}
			g.observed.companions[i].markerInfo = marker
		}
	}
	if g.verify() != nil {
		return nil, errDeliveryLayout
	}
	success = true
	return g, nil
}

func (g *reviewedManualGitSetGuard) close() error {
	var err error
	for i := len(g.roots) - 1; i >= 0; i-- {
		if g.roots[i] != nil {
			err = errors.Join(err, g.roots[i].Close())
		}
	}
	return errors.Join(err, g.base.close())
}

func (g *reviewedManualGitSetGuard) companionCurrent(i int) bool {
	c := g.observed.companions[i]
	path, err := g.base.roots[2].Lstat(c.selection.Name)
	pinned, pinErr := g.roots[i].Stat(".")
	return err == nil && pinErr == nil && reviewedManualGitManagedDirSafe(path) &&
		reviewedManualGitManagedDirSafe(pinned) && reviewedManualGitSame(c.packageInfo, path) && reviewedManualGitSame(c.packageInfo, pinned)
}

func (g *reviewedManualGitSetGuard) rootsCurrent() bool {
	if !g.base.workspaceCurrent() || !g.base.childCurrent(1, ".agent") || !g.base.childCurrent(2, "skills") ||
		!g.base.childCurrent(3, g.base.observed.selection.Name) {
		return false
	}
	for i := range g.roots {
		if !g.companionCurrent(i) {
			return false
		}
	}
	return true
}

func (g *reviewedManualGitSetGuard) exactLayout() bool {
	want := map[string]bool{reviewedManualGitLockName: false, g.base.observed.selection.Name: true}
	for _, c := range g.observed.companions {
		want[c.selection.Name] = true
	}
	if !reviewedManualGitEntries(g.base.roots[1], map[string]bool{"skills": true}) ||
		!reviewedManualGitEntries(g.base.roots[2], want) ||
		!reviewedManualGitEntries(g.base.roots[3], map[string]bool{"SKILL.md": false}) {
		return false
	}
	for i, c := range g.observed.companions {
		pkg := map[string]bool{"SKILL.md": false}
		if !c.selection.Enabled {
			pkg[reviewedManualGitSetMarker] = false
		}
		if !reviewedManualGitEntries(g.roots[i], pkg) {
			return false
		}
	}
	return true
}

func (g *reviewedManualGitSetGuard) verify() error {
	if g.base.lease == nil || !g.observed.valid() || !g.rootsCurrent() || !g.exactLayout() {
		return errDeliveryLayout
	}
	_, lockInfo, err := reviewedManualGitRead(g.base.roots[2], reviewedManualGitLockName, 0)
	if err != nil || !reviewedManualGitSame(g.base.observed.entries[4], lockInfo) {
		return errDeliveryLayout
	}
	selected := g.base.observed.selection
	raw, skill, err := reviewedManualGitRead(g.base.roots[3], "SKILL.md", selected.Bytes)
	if err != nil || !reviewedManualGitSame(g.base.observed.entries[5], skill) || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != selected.SkillSHA256 {
		return errDeliveryLayout
	}
	for i, c := range g.observed.companions {
		raw, skill, err := reviewedManualGitRead(g.roots[i], "SKILL.md", c.selection.Bytes)
		if err != nil || !reviewedManualGitSame(c.skillInfo, skill) || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != c.selection.SkillSHA256 {
			return errDeliveryLayout
		}
		if !c.selection.Enabled {
			_, marker, err := reviewedManualGitRead(g.roots[i], reviewedManualGitSetMarker, 0)
			if err != nil || !reviewedManualGitSame(c.markerInfo, marker) {
				return errDeliveryLayout
			}
		}
	}
	if !g.exactLayout() || !g.rootsCurrent() {
		return errDeliveryLayout
	}
	return nil
}
