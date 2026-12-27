// [INPUT]: 明确原生工作区、当前已启用原技能名称及其确认的完整有效载荷摘要。
// [OUTPUT]: 仅为同一原包新增空停用标记，精确内容身份及当前停用回执，或未知。
// [POS]: 不创建工作区、锁或其它包，不删除、不覆盖、不启动、不撤销历史运行。
package skills

import (
	"errors"
	"os"

	"github.com/fxbin/yifold/internal/contract"
)

// ErrReviewedSkillDisableUnconfirmed 表示已经创建标记但无法确认持久化或原包冷读。
// 只冷读原工作区和名称，不补造、删除标记或自动重试。
var ErrReviewedSkillDisableUnconfirmed = errors.New("reviewed skill disablement is unconfirmed; inspect the original workspace package without disabling again")

// ErrReviewedSkillDisableUnsupported 表示此平台尚无已验证的精确停用操作。
var ErrReviewedSkillDisableUnsupported = errors.New("reviewed skill disablement is unavailable on this platform; read-only package review is still supported")

// DisableReviewedInstalled 在同一原工作区既有锁内核对当前已启用的完整原包，
// 仅以独占创建空停用标记来改变其本地管理状态，不覆盖标记或有效载荷。
// 这不是运行取消、历史撤销、全局同名技能停用或未来内容不变的证明。
func (store SkillStore) DisableReviewedInstalled(name, expectedDigest string, beforeDisable func(name string) error) (report ReviewedSkillPackage, err error) {
	if !reviewedSkillPublicationSupported() {
		return ReviewedSkillPackage{}, ErrReviewedSkillDisableUnsupported
	}
	if !ValidSkillName(name) || !reviewedSkillPathOK(name) || string(contract.Redact([]byte(name))) != name ||
		!contract.ValidEvidenceDigest(expectedDigest) || beforeDisable == nil {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	root, verifyStore, closeStore, err := store.openReviewedWorkspaceExisting()
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	created := false
	defer func() {
		err = errors.Join(err, closeStore())
		if err != nil && created {
			report, err = ReviewedSkillPackage{}, ErrReviewedSkillDisableUnconfirmed
		}
	}()
	p, err := openReviewedInstalledPackage(root, name, verifyStore, store.openPackage)
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	defer func() {
		err = errors.Join(err, p.root.Close())
		if err != nil && created {
			report, err = ReviewedSkillPackage{}, ErrReviewedSkillDisableUnconfirmed
		}
	}()
	first, err := p.read()
	if err != nil || first.report.PackageDigest != expectedDigest || first.marker {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	// 与精确启用共享原锁和同一实际包判断；不得在原标记状态不明时写入。
	for range 2 {
		if err := beforeDisable(name); err != nil {
			return ReviewedSkillPackage{}, err
		}
		current, err := p.read()
		if err != nil || current.report != first.report || current.marker {
			return ReviewedSkillPackage{}, errReviewedInstalledSkill
		}
	}
	if !p.verify() || !p.markerMatches(first) || !p.verify() {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	// POSIX 的 O_CREAT|O_EXCL 在同一固定根内不跟随已有末级链接，也不替换
	// 已存在标记。非协作进程仍可能在任意时刻改动目录；最后冷读只能确认本次观察。
	marker, err := p.root.OpenFile(skillDisabledFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ReviewedSkillPackage{}, errReviewedInstalledSkill
	}
	created = true
	identity, statErr := marker.Stat()
	valid := statErr == nil && reviewedSkillModeOK(identity) && reviewedSkillPublishedMode(identity, false) &&
		identity.Size() == 0 && reviewedSkillSingleLink(marker, identity)
	if syncErr := errors.Join(marker.Sync(), marker.Close(), syncSkillStore(p.root)); !valid || syncErr != nil {
		return ReviewedSkillPackage{}, ErrReviewedSkillDisableUnconfirmed
	}
	cold, err := p.read()
	if err != nil || cold.report != first.report || !cold.marker || cold.markerInfo == nil ||
		!os.SameFile(identity, cold.markerInfo) || !p.markerMatches(cold) || !p.verify() {
		return ReviewedSkillPackage{}, ErrReviewedSkillDisableUnconfirmed
	}
	return cold.report, nil
}
