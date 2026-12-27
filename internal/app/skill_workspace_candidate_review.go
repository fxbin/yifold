// [INPUT]: 本机 coding 工作区、当前技能发现配置、用户明确指定的候选名称。
// [OUTPUT]: 固定 candidate-skill/<name> 的只读内容身份摘要。
// [POS]: 不扫描其他候选，不安装或启用，不读取模型凭据，不代表效果验证。
package app

import (
	"context"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// WorkspaceSkillCandidateReview is an ephemeral observation of package
// identity only. It is not an installation token, behavior proof or consent.
type WorkspaceSkillCandidateReview struct {
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
	ReviewOnly    bool   `json:"review_only"`
}

// ReviewWorkspaceSkillCandidate only reads the one literal candidate inside
// the original workspace using the pinned capability reader. Other configured
// roots are sampled only by exact candidate name and directory identity.
func (Service) ReviewWorkspaceSkillCandidate(ctx context.Context, workspace string, cfg config.Config, name string) (WorkspaceSkillCandidateReview, error) {
	var empty WorkspaceSkillCandidateReview
	if ctx == nil {
		return empty, errReviewedSkillRoot
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if cfg.Preset != config.PresetCoding || cfg.Skills == nil || !cfg.Skills.Enabled || config.Validate(cfg) != nil || !ValidReviewedWorkspaceSkillName(name) {
		return empty, errReviewedSkillRoot
	}
	physical, workspaceInfo, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil || physical != workspace {
		return empty, errReviewedSkillRoot
	}
	homePath, err := os.UserHomeDir()
	if err != nil {
		return empty, errReviewedSkillRoot
	}
	home, homeInfo, err := reviewedSkillPhysicalDirectory(homePath)
	if err != nil {
		return empty, errReviewedSkillRoot
	}
	cfgSkills := *cfg.Skills
	cfgSkills.ExtraDirs = append([]string(nil), cfgSkills.ExtraDirs...)
	roots, err := reviewedSkillDiscoveryPaths(physical, home, cfgSkills)
	if err != nil {
		return empty, err
	}
	candidateParent := filepath.Join(physical, "candidate-skill")
	candidate := filepath.Join(candidateParent, name)
	for _, path := range roots {
		if reviewedSkillContains(path, candidate) || reviewedSkillContains(candidate, path) {
			return empty, errReviewedSkillRoot
		}
	}
	// Name-only cold samples reject unsafe aliases and existing same-name roots.
	// The candidate body itself is opened only by the fixed-path pinned reader.
	observations := make([]reviewedSkillRootObservation, len(roots))
	for i, path := range roots {
		observations[i], err = observeReviewedSkillRoot(path, name)
		if err != nil {
			return empty, err
		}
	}
	parentCanonical, parentInfo, err := reviewedSkillPhysicalDirectory(candidateParent)
	if err != nil || parentCanonical != candidateParent {
		return empty, errReviewedSkillRoot
	}
	candidateCanonical, candidateInfo, err := reviewedSkillPhysicalDirectory(candidate)
	if err != nil || candidateCanonical != candidate {
		return empty, errReviewedSkillRoot
	}
	hash, err := WorkspaceHash(physical, cfg)
	if err != nil || !contract.ValidEvidenceDigest(hash) {
		return empty, errReviewedSkillRoot
	}
	current := func() bool {
		return reviewedSkillSameDirectory(physical, workspaceInfo) && reviewedSkillSameDirectory(home, homeInfo) &&
			reviewedSkillSameDirectory(candidateParent, parentInfo) && reviewedSkillSameDirectory(candidate, candidateInfo)
	}
	if !current() {
		return empty, errReviewedSkillRoot
	}
	report, err := skills.ReviewWorkspaceSkillCandidate(physical, workspaceInfo, name, openSkillPackageView)
	if err != nil {
		return empty, err
	}
	if report.Name != name || !contract.ValidEvidenceDigest(report.PackageDigest) || report.PackageFiles <= 0 ||
		report.PackageFiles > skills.SkillMaxFiles || report.PackageBytes <= 0 || report.PackageBytes > skills.SkillMaxPackageBytes || !current() {
		return empty, errReviewedSkillRoot
	}
	for _, previous := range observations {
		if !reviewedSkillSameDirectory(previous.ancestor, previous.ancestorInfo) {
			return empty, errReviewedSkillRoot
		}
		fresh, err := observeReviewedSkillRoot(previous.path, name)
		if err != nil {
			return empty, err
		}
		if previous.info == nil && fresh.info != nil || previous.info != nil && (fresh.info == nil || !os.SameFile(previous.info, fresh.info)) {
			return empty, errReviewedSkillRoot
		}
	}
	if !current() {
		return empty, errReviewedSkillRoot
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	return WorkspaceSkillCandidateReview{WorkspaceHash: hash, Name: report.Name, PackageDigest: report.PackageDigest,
		PackageFiles: report.PackageFiles, PackageBytes: report.PackageBytes, ReviewOnly: true}, nil
}
