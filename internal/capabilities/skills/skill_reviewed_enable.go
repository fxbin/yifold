// [INPUT]: 明确原生工作区、已存在技能名称、确认的完整有效载荷摘要。
// [OUTPUT]: 当前已核验的安装状态，或同一原禁用包的独立启用回执。
// [POS]: 仅移除原禁用标记，不创建、替换、读取其它技能或执行内容。
package skills

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/contract"
)

// ErrReviewedSkillEnableUnconfirmed 表示已解除标记但原包冷读或同步失败。
// 调用方应核对原工作区/名称，不自动重试、重新启用或补造标记。
var ErrReviewedSkillEnableUnconfirmed = errors.New("reviewed skill enablement is unconfirmed; inspect the original workspace package without enabling again")

// ErrReviewedSkillEnableUnsupported 表示当前平台尚无已验证的精确启用操作。
var ErrReviewedSkillEnableUnsupported = errors.New("reviewed skill enablement is unavailable on this platform; read-only package review is still supported")

var errReviewedInstalledSkill = errors.New("installed reviewed skill identity, package digest or disabled marker cannot be confirmed")

// reviewedInstalledPackage 保持本次实际原技能目录句柄和完整普通文件清单读取绑定。
type reviewedInstalledPackage struct {
	root       *os.Root
	storeRoot  *os.Root
	name       string
	identity   os.FileInfo
	verifyRoot func() bool
	factory    PackageViewFactory
}

func openReviewedInstalledPackage(root *os.Root, name string, verifyRoot func() bool, factory PackageViewFactory) (*reviewedInstalledPackage, error) {
	if !ValidSkillName(name) || !verifyRoot() {
		return nil, errReviewedInstalledSkill
	}
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil, errReviewedInstalledSkill
	}
	packageRoot, err := root.OpenRoot(name)
	if err != nil {
		return nil, errReviewedInstalledSkill
	}
	p := &reviewedInstalledPackage{packageRoot, root, name, info, verifyRoot, factory}
	if !p.verify() {
		_ = packageRoot.Close()
		return nil, errReviewedInstalledSkill
	}
	return p, nil
}

func (p *reviewedInstalledPackage) verify() bool {
	return p.verifyRoot() && reviewedChildCurrent(p.storeRoot, p.name, p.root, p.identity) &&
		reviewedSkillRootCurrent(p.root, filepath.Join(p.storeRoot.Name(), p.name), p.identity)
}

func (p *reviewedInstalledPackage) markerMatches(snapshot reviewedSkillSnapshot) bool {
	if snapshot.marker {
		if snapshot.markerInfo == nil {
			return false
		}
		raw, info, err := readReviewedSkillFile(p.root, skillDisabledFile, 0)
		return err == nil && len(raw) == 0 && reviewedSkillPublishedMode(info, false) && os.SameFile(snapshot.markerInfo, info)
	}
	if snapshot.markerInfo != nil {
		return false
	}
	_, err := p.root.Lstat(skillDisabledFile)
	return errors.Is(err, fs.ErrNotExist)
}

func (p *reviewedInstalledPackage) read() (reviewedSkillSnapshot, error) {
	if !p.verify() {
		return reviewedSkillSnapshot{}, errReviewedInstalledSkill
	}
	snapshot, err := readReviewedSkillSnapshotWithMode(filepath.Join(p.storeRoot.Name(), p.name), p.name, p.factory, reviewedSkillInstalledEither)
	if err != nil || !os.SameFile(snapshot.info, p.identity) || !p.markerMatches(snapshot) || !p.verify() {
		return reviewedSkillSnapshot{}, errReviewedInstalledSkill
	}
	return snapshot, nil
}

// ReadReviewedInstalled 只核对同一工作区已安装包的真实完整摘要与启停状态。
// 持有既有管理锁防止同进程族的发布/启停竞态，不创建任何目录或锁。
// 根、锁或内容不可核实时返回错误，不猜测已启用或未安装。
func (store SkillStore) ReadReviewedInstalled(name string) (report ReviewedSkillPackage, enabled bool, err error) {
	if !ValidSkillName(name) {
		return ReviewedSkillPackage{}, false, errReviewedInstalledSkill
	}
	root, verifyStore, closeStore, err := store.openReviewedWorkspaceExisting()
	if err != nil {
		return ReviewedSkillPackage{}, false, err
	}
	defer func() {
		if e := closeStore(); e != nil {
			report, enabled, err = ReviewedSkillPackage{}, false, errors.Join(err, e)
		}
	}()
	p, err := openReviewedInstalledPackage(root, name, verifyStore, store.openPackage)
	if err != nil {
		return ReviewedSkillPackage{}, false, err
	}
	defer func() {
		if e := p.root.Close(); e != nil {
			report, enabled, err = ReviewedSkillPackage{}, false, errors.Join(err, e)
		}
	}()
	snapshot, err := p.read()
	if err != nil {
		return ReviewedSkillPackage{}, false, err
	}
	return snapshot.report, !snapshot.marker, nil
}

// EnableReviewedInstalled 在同一原工作区锁内核对当前完整包及原禁用标记，
// 仅移除该标记；不修改有效载荷、不运行技能、不自动重试或授予新工具权限。
// 此合同证明当前内容与明确摘要一致，不证明历史安装来源或独立行为测试。
func (store SkillStore) EnableReviewedInstalled(name, expectedDigest string, beforeEnable func(name string) error) (report ReviewedSkillPackage, err error) {
	if !reviewedSkillPublicationSupported() {
		return ReviewedSkillPackage{}, ErrReviewedSkillEnableUnsupported
	}
	if !ValidSkillName(name) || !contract.ValidEvidenceDigest(expectedDigest) || beforeEnable == nil {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	root, verifyStore, closeStore, err := store.openReviewedWorkspaceExisting()
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	removed := false
	defer func() {
		err = errors.Join(err, closeStore())
		if err != nil && removed {
			report, err = ReviewedSkillPackage{}, ErrReviewedSkillEnableUnconfirmed
		}
	}()
	p, err := openReviewedInstalledPackage(root, name, verifyStore, store.openPackage)
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	defer func() {
		err = errors.Join(err, p.root.Close())
		if err != nil && removed {
			report, err = ReviewedSkillPackage{}, ErrReviewedSkillEnableUnconfirmed
		}
	}()
	first, err := p.read()
	if err != nil || first.report.PackageDigest != expectedDigest || !first.marker {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	matches := func(snapshot reviewedSkillSnapshot) bool {
		return snapshot.report == first.report && snapshot.marker && snapshot.markerInfo != nil &&
			os.SameFile(first.markerInfo, snapshot.markerInfo)
	}
	// 原管理锁覆盖当前候选、两次上层已配置目录复核及最后原包核验。
	for range 2 {
		if err := beforeEnable(name); err != nil {
			return ReviewedSkillPackage{}, err
		}
		current, err := p.read()
		if err != nil || !matches(current) {
			return ReviewedSkillPackage{}, errReviewedInstalledSkill
		}
	}
	if !p.verify() || !p.markerMatches(first) || !p.verify() {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	// 固定技能目录的末级 unlink 不沿链接写其它目标。原管理锁只覆盖协作调用者；
	// 对不协作的同账号进程，最后一次核验不能被描述为全局文件系统事务。
	if err := p.root.Remove(skillDisabledFile); err != nil {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	removed = true
	if err := syncSkillStore(p.root); err != nil {
		return ReviewedSkillPackage{}, ErrReviewedSkillEnableUnconfirmed
	}
	cold, err := p.read()
	if err != nil || cold.marker || cold.report != first.report || !p.verify() {
		return ReviewedSkillPackage{}, ErrReviewedSkillEnableUnconfirmed
	}
	return cold.report, nil
}
