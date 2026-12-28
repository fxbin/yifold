// [INPUT]: 明确审阅的固定本机候选摘要和一次停用安装选择。
// [OUTPUT]: 复用原原生管理锁和有界发布；精确原名冷状态独立于安装归属。
// [POS]: 不安装任意来源，不启用、不调用技能或模型；不修改旧来源 CLI。
package app

import (
	"context"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// WorkspaceSkillCandidateInstallSelection contains only the identity approved
// after inspecting the fixed candidate; it is not a persistent authority.
type WorkspaceSkillCandidateInstallSelection struct {
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
}

func (s WorkspaceSkillCandidateInstallSelection) Valid() bool {
	return contract.ValidEvidenceDigest(s.WorkspaceHash) && ValidReviewedWorkspaceSkillName(s.Name) &&
		contract.ValidEvidenceDigest(s.PackageDigest) && s.PackageFiles > 0 && s.PackageFiles <= skills.SkillMaxFiles &&
		s.PackageBytes > 0 && s.PackageBytes <= skills.SkillMaxPackageBytes
}

func (s WorkspaceSkillCandidateInstallSelection) packageReport() skills.ReviewedSkillPackage {
	return skills.ReviewedSkillPackage{Name: s.Name, PackageDigest: s.PackageDigest, PackageFiles: s.PackageFiles, PackageBytes: s.PackageBytes}
}

func (s WorkspaceSkillCandidateInstallSelection) matchesReview(r WorkspaceSkillCandidateReview) bool {
	return r.ReviewOnly && s.WorkspaceHash == r.WorkspaceHash && s.Name == r.Name && s.PackageDigest == r.PackageDigest &&
		s.PackageFiles == r.PackageFiles && s.PackageBytes == r.PackageBytes
}

// ErrWorkspaceSkillCandidateInstallUnconfirmed preserves the existing
// post-publication uncertainty contract at the App boundary.
var ErrWorkspaceSkillCandidateInstallUnconfirmed = skills.ErrReviewedSkillInstallUnconfirmed

// InstallWorkspaceSkillCandidateDisabled independently rechecks the exact user
// selection, then delegates to the pinned fixed-candidate variant of the same
// B56 disabled publish. Existing CLI source installation is unchanged.
func (service Service) InstallWorkspaceSkillCandidateDisabled(ctx context.Context, workspace string, cfg config.Config, expected WorkspaceSkillCandidateInstallSelection) (WorkspaceSkillCandidateInstallSelection, error) {
	return service.installWorkspaceSkillCandidateDisabledChecked(ctx, workspace, cfg, expected, nil)
}

func (service Service) installWorkspaceSkillCandidateDisabledChecked(ctx context.Context, workspace string, cfg config.Config, expected WorkspaceSkillCandidateInstallSelection, check func() error) (WorkspaceSkillCandidateInstallSelection, error) {
	return service.installWorkspaceSkillCandidateFromChecked(ctx, workspace, cfg, expected, nil, check)
}

// A nonnil source is selected only by the explicit accepted-transfer path.
func (service Service) installWorkspaceSkillCandidateFromChecked(ctx context.Context, workspace string, cfg config.Config, expected WorkspaceSkillCandidateInstallSelection, from *acceptedTransferDir, check func() error) (WorkspaceSkillCandidateInstallSelection, error) {
	var empty WorkspaceSkillCandidateInstallSelection
	if ctx == nil || !expected.Valid() {
		return empty, errReviewedSkillRoot
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	physical, workspaceInfo, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil || physical != workspace {
		return empty, errReviewedSkillRoot
	}
	hash, err := WorkspaceHash(physical, cfg)
	if err != nil || hash != expected.WorkspaceHash {
		return empty, errReviewedSkillRoot
	}
	sourcePhysical, sourceInfo := physical, workspaceInfo
	if from == nil {
		fresh, err := service.ReviewWorkspaceSkillCandidate(ctx, physical, cfg, expected.Name)
		if err != nil || !expected.matchesReview(fresh) || !reviewedSkillSameDirectory(physical, workspaceInfo) {
			return empty, errReviewedSkillRoot
		}
	} else {
		if check == nil || cfg.Preset != config.PresetCoding || cfg.Skills == nil || !cfg.Skills.Enabled || config.Validate(cfg) != nil || !reviewedSkillSameDirectory(from.path, from.identity) || !distinctAcceptedTransferDirectories(acceptedTransferDir{physical, workspaceInfo}, *from) {
			return empty, errReviewedSkillRoot
		}
		sourcePhysical, sourceInfo = from.path, from.identity
		fresh, err := skills.ReviewWorkspaceSkillCandidate(sourcePhysical, sourceInfo, expected.Name, openSkillPackageView)
		if err != nil || fresh != expected.packageReport() || !reviewedSkillSameDirectory(physical, workspaceInfo) || !reviewedSkillSameDirectory(sourcePhysical, sourceInfo) {
			return empty, errReviewedSkillRoot
		}
	}
	homePath, err := os.UserHomeDir()
	if err != nil {
		return empty, errReviewedSkillRoot
	}
	home, homeInfo, err := reviewedSkillPhysicalDirectory(homePath)
	if err != nil {
		return empty, errReviewedSkillRoot
	}
	selection := *cfg.Skills // fresh review already verified the coding config.
	selection.ExtraDirs = append([]string(nil), selection.ExtraDirs...)
	roots, err := reviewedSkillDiscoveryPaths(physical, home, selection)
	if err != nil {
		return empty, err
	}
	parentPath := filepath.Join(sourcePhysical, "candidate-skill")
	parentCanonical, parentInfo, err := reviewedSkillPhysicalDirectory(parentPath)
	if err != nil || parentCanonical != parentPath {
		return empty, errReviewedSkillRoot
	}
	candidatePath := filepath.Join(parentPath, expected.Name)
	candidateCanonical, candidateInfo, err := reviewedSkillPhysicalDirectory(candidatePath)
	if err != nil || candidateCanonical != candidatePath {
		return empty, errReviewedSkillRoot
	}
	for _, path := range roots {
		// 跨工作区的目标发现根即使使用大小写物理别名，也不能与原候选重叠。
		if reviewedSkillContains(path, candidatePath) || reviewedSkillContains(candidatePath, path) ||
			(from != nil && (skillAuthorFoldedContains(path, candidatePath) || skillAuthorFoldedContains(candidatePath, path))) {
			return empty, errReviewedSkillRoot
		}
	}
	view, err := tools.NewWorkspace(physical, nil, 0, 0, 0)
	if err != nil {
		return empty, errReviewedSkillRoot
	}
	target, _, err := view.Resolve(filepath.Join(".agent", "skills"))
	if err != nil || target != roots[0] {
		return empty, errReviewedSkillRoot
	}
	observations := make([]reviewedSkillRootObservation, len(roots))
	for i, path := range roots {
		observations[i], err = observeReviewedSkillRoot(path, expected.Name)
		if err != nil {
			return empty, err
		}
	}
	current := func() bool {
		return reviewedSkillSameDirectory(physical, workspaceInfo) && reviewedSkillSameDirectory(sourcePhysical, sourceInfo) && reviewedSkillSameDirectory(home, homeInfo) &&
			reviewedSkillSameDirectory(parentPath, parentInfo) && reviewedSkillSameDirectory(candidatePath, candidateInfo)
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !current() {
		return empty, errReviewedSkillRoot
	}
	store, err := service.SkillStoreFor(physical, "workspace")
	if err != nil || store.Root != target {
		return empty, errReviewedSkillRoot
	}
	store, err = store.WithReviewedWorkspaceRoot(physical, workspaceInfo, func(path string, expected os.FileInfo) (skills.StoreLock, error) {
		return lock.AcquireExistingPinned(path, expected)
	})
	if err != nil {
		return empty, errReviewedSkillRoot
	}
	beforePublish := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if name != expected.Name || !current() {
			return errReviewedSkillRoot
		}
		for index, previous := range observations {
			if !reviewedSkillSameDirectory(previous.ancestor, previous.ancestorInfo) {
				return errReviewedSkillRoot
			}
			now, err := observeReviewedSkillRoot(previous.path, name)
			if err != nil {
				return err
			}
			if previous.info != nil {
				if now.info == nil || !os.SameFile(previous.info, now.info) {
					return errReviewedSkillRoot
				}
			} else if index == 0 {
				// B56 may create only the native target root and original lock.
				if now.info == nil {
					return errReviewedSkillRoot
				}
				observations[index] = now
			} else if now.info != nil {
				return errReviewedSkillRoot
			}
		}
		if check != nil {
			return check()
		}
		return nil
	}
	var report skills.ReviewedSkillPackage
	if from == nil {
		report, err = store.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected.packageReport(), beforePublish)
	} else {
		report, err = store.InstallReviewedWorkspaceCandidateFromDisabled(sourcePhysical, sourceInfo, expected.Name, expected.packageReport(), beforePublish)
	}
	if err != nil {
		return empty, err
	}
	// A successful store receipt already cold-verifies the published disabled
	// package under its original lock. Do not infer success after an ambiguity.
	if report != expected.packageReport() || ctx.Err() != nil {
		return empty, ErrWorkspaceSkillCandidateInstallUnconfirmed
	}
	return expected, nil
}

// WorkspaceSkillCandidateInstallObservation reports only a matching original
// package's currently sampled enabled flag; it does not attribute an install.
type WorkspaceSkillCandidateInstallObservation struct {
	Status        string `json:"status"`
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files,omitempty"`
	PackageBytes  int64  `json:"package_bytes,omitempty"`
	Enabled       *bool  `json:"enabled,omitempty"`
}

// ReadWorkspaceSkillCandidateInstall is a cold original name/identity read.
// Missing, mismatched or damaged native state is deliberately unconfirmed;
// no other package, current model config or write path is involved.
func (service Service) ReadWorkspaceSkillCandidateInstall(ctx context.Context, workspace, workspaceHash, name, digest string) (WorkspaceSkillCandidateInstallObservation, error) {
	var empty WorkspaceSkillCandidateInstallObservation
	if ctx == nil || ctx.Err() != nil || !contract.ValidEvidenceDigest(workspaceHash) || !ValidReviewedWorkspaceSkillName(name) || !contract.ValidEvidenceDigest(digest) {
		return empty, errReviewedSkillRoot
	}
	physical, info, err := reviewedSkillPhysicalDirectory(workspace)
	if err != nil || physical != workspace {
		return empty, errReviewedSkillRoot
	}
	hash, err := WorkspaceHash(physical, config.Defaults())
	if err != nil || hash != workspaceHash || !reviewedSkillSameDirectory(physical, info) {
		return empty, errReviewedSkillRoot
	}
	unknown := WorkspaceSkillCandidateInstallObservation{Status: "unconfirmed", WorkspaceHash: hash, Name: name, PackageDigest: digest}
	state, err := service.ReadReviewedWorkspaceSkill(ctx, physical, name)
	if err != nil || ctx.Err() != nil || !reviewedSkillSameDirectory(physical, info) ||
		state.Name != name || state.PackageDigest != digest || state.PackageFiles <= 0 || state.PackageFiles > skills.SkillMaxFiles ||
		state.PackageBytes <= 0 || state.PackageBytes > skills.SkillMaxPackageBytes {
		return unknown, nil
	}
	enabled := state.Enabled
	return WorkspaceSkillCandidateInstallObservation{Status: "present", WorkspaceHash: hash, Name: name, PackageDigest: digest,
		PackageFiles: state.PackageFiles, PackageBytes: state.PackageBytes, Enabled: &enabled}, nil
}
