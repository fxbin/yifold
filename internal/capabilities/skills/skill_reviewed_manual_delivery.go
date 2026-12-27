// [INPUT]: 明确附带核对的原生已安装包名称与当前启停选择。
// [OUTPUT]: 原单正文手动包的摘要、规模与原始正文摘要；不返回内容。
// [POS]: 仅原管理锁和固定包读，不装配技能、不读取额外资源或其它根。
package skills

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/contract"
)

func reviewedManualDeliveryDirectory(root *os.Root, enabled bool) bool {
	d, err := root.Open(".")
	if err != nil {
		return false
	}
	want := 1
	if !enabled {
		want++
	}
	entries, readErr := d.ReadDir(want + 1)
	closeErr := d.Close()
	if (readErr != nil && !errors.Is(readErr, io.EOF)) || closeErr != nil || len(entries) != want {
		return false
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !e.Type().IsRegular() || seen[e.Name()] || (e.Name() != "SKILL.md" && (enabled || e.Name() != skillDisabledFile)) {
			return false
		}
		seen[e.Name()] = true
	}
	return seen["SKILL.md"] && (enabled || seen[skillDisabledFile])
}

// ReadReviewedManualInstalledForDelivery 只确认明确同列的本机管理包当前身份。
// 支持原空停用标记，但不改变 ReadReviewedManualInstalled 的仅启用加载合同。
func (store SkillStore) ReadReviewedManualInstalledForDelivery(name string, enabled bool) (report ReviewedSkillPackage, rawSHA string, err error) {
	if !ValidSkillName(name) || !reviewedSkillPathOK(name) || string(contract.Redact([]byte(name))) != name {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	root, verifyStore, closeStore, err := store.openReviewedWorkspaceExisting()
	if err != nil {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	defer func() {
		if closeStore() != nil {
			report, rawSHA, err = ReviewedSkillPackage{}, "", errReviewedManualSkill
		}
	}()
	p, err := openReviewedInstalledPackage(root, name, verifyStore, store.openPackage)
	if err != nil {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	defer func() {
		if p.root.Close() != nil {
			report, rawSHA, err = ReviewedSkillPackage{}, "", errReviewedManualSkill
		}
	}()
	exact := func() bool {
		return p.verify() && reviewedCandidateLiteralDirectory(root, name) &&
			reviewedManualDeliveryDirectory(p.root, enabled) && p.verify()
	}
	if !exact() {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	var marker reviewedSkillSnapshot
	if !enabled {
		raw, info, err := readReviewedSkillFile(p.root, skillDisabledFile, 0)
		if err != nil || len(raw) != 0 || !reviewedSkillPublishedMode(info, false) {
			return ReviewedSkillPackage{}, "", errReviewedManualSkill
		}
		marker.marker, marker.markerInfo = true, info
	}
	path := filepath.Join(store.Root, name)
	view, canonical, err := openPackageView(store.openPackage, path)
	if err != nil || canonical != path || !exact() || !p.markerMatches(marker) {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	physical, rel, err := view.Resolve("SKILL.md")
	if err != nil || rel != "SKILL.md" || physical != filepath.Join(path, "SKILL.md") ||
		view.Ignore("SKILL.md") || view.Ignore("skill.md") || !exact() {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	raw, info, err := readReviewedSkillFile(p.root, "SKILL.md", SkillMaxInstructionsBytes)
	if err != nil || !reviewedSkillPublishedMode(info, false) || !exact() || !p.markerMatches(marker) {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	meta, body, err := parseSkill(raw, name)
	if err != nil || !meta.ManualOnly || meta.declaredUserInvocable == nil || !*meta.declaredUserInvocable {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	rawSHA = skillDigest(raw)
	size := int64(len(raw))
	// 与原手动技能语义规则一致；本入口只返摘要，不返正文快照或新的加载身份。
	content := contract.SkillContent{Version: contract.SkillContentVersion, Name: name, Description: meta.Description,
		Compatibility: meta.Compatibility, Scope: "workspace", SourceDigest: skillDigest([]byte(canonical)), SHA256: rawSHA,
		Instructions: body, Resources: []contract.SkillResource{{Path: "SKILL.md", Bytes: size, SHA256: rawSHA}}}
	digest, err := ReviewedSingleFileSkillPackageDigest(name, rawSHA, size)
	if err != nil {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	if _, err := ReviewedManualContentDigest(content); err != nil || !exact() || !p.markerMatches(marker) {
		return ReviewedSkillPackage{}, "", errReviewedManualSkill
	}
	return ReviewedSkillPackage{Name: name, PackageDigest: digest, PackageFiles: 1, PackageBytes: size}, rawSHA, nil
}
