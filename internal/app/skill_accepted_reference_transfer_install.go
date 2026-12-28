package app

import (
	"context"
	"path/filepath"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// InstallAcceptedTransferredReferenceSkillDisabled copies only the exact accepted
// two-document candidate to a distinct target, disabled. Historical verification
// never loads the source's current configuration or model credentials.
func (service Service) InstallAcceptedTransferredReferenceSkillDisabled(ctx context.Context, source, target TaskScope, original WorkspaceSkillReferenceSourceReview, confirm string) (AcceptedTransferredSkillInstallReceipt, error) {
	var z AcceptedTransferredSkillInstallReceipt
	if ctx == nil || ctx.Err() != nil || original.Version != 1 || !original.ReviewOnly || len(original.Files) != 2 || !contract.ValidEvidenceDigest(confirm) || confirm != original.PackageDigest || config.Validate(target.Config) != nil || target.Config.Preset != config.PresetCoding || target.Config.Skills == nil || !target.Config.Skills.Enabled {
		return z, ErrTaskConflict
	}
	q := referenceInstallQuery(original)
	if !q.Valid() {
		return z, ErrTaskConflict
	}
	a, e := pinAcceptedSkillTransferScope(source, q.WorkspaceHash)
	if e != nil {
		return z, ErrTaskConflict
	}
	w, wi, e := reviewedSkillPhysicalDirectory(target.Workspace)
	if e != nil || w != target.Workspace {
		return z, ErrTaskConflict
	}
	s, si, e := reviewedSkillPhysicalDirectory(target.StateDir)
	if e != nil || s != target.StateDir {
		return z, ErrTaskConflict
	}
	dirs := []acceptedTransferDir{{a.scope.Workspace, a.workspaceInfo}, {a.scope.StateDir, a.stateInfo}, {w, wi}, {s, si}}
	for i, x := range dirs {
		for _, y := range dirs[i+1:] {
			if !distinctAcceptedTransferDirectories(x, y) {
				return z, ErrTaskConflict
			}
		}
	}
	scope, hash, e := taskMemoryScope(target)
	if e != nil || scope.Workspace != w || scope.StateDir != s || hash == a.hash || !contract.ValidEvidenceDigest(hash) {
		return z, ErrTaskConflict
	}
	parent := filepath.Join(a.scope.Workspace, "candidate-skill")
	pkg := filepath.Join(parent, q.Name)
	for _, p := range []string{parent, pkg, filepath.Join(pkg, "references")} {
		physical, info, e := reviewedSkillPhysicalDirectory(p)
		if e != nil || physical != p {
			return z, ErrTaskConflict
		}
		dirs = append(dirs, acceptedTransferDir{p, info})
	}
	current := func() bool {
		if ctx.Err() != nil {
			return false
		}
		for _, d := range dirs {
			if !reviewedSkillSameDirectory(d.path, d.identity) {
				return false
			}
		}
		return true
	}
	physicalSource := func() bool {
		if !current() {
			return false
		}
		observed, e := skills.ReviewWorkspaceReferenceSkillCandidate(a.scope.Workspace, a.workspaceInfo, q.Name, openSkillPackageView)
		return e == nil && observed == q.packageReport() && current()
	}
	check := func() error {
		if !physicalSource() {
			return ErrTaskConflict
		}
		fresh, e := service.readWorkspaceReferenceCandidateSourceEvidence(ctx, a.scope, a.scope.StateDir, a.hash, q, current, physicalSource)
		if e != nil || !reflect.DeepEqual(fresh, original) || !current() {
			return ErrTaskConflict
		}
		return ctx.Err()
	}
	if e = rejectResidentMiniMaxReservedMutationV1(s); e != nil {
		return z, e
	}
	if e = check(); e != nil {
		return z, e
	}
	lease, e := acquireWorkspaceLock(s, hash)
	if e != nil {
		return z, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxReservedMutationV1(s); e != nil {
		return z, e
	}
	if e = check(); e != nil {
		return z, e
	}
	want := q.WorkspaceSkillCandidateInstallSelection
	want.WorkspaceHash = hash
	installed, e := service.installWorkspaceSkillCandidateFromChecked(ctx, w, scope.Config, want, &acceptedTransferDir{a.scope.Workspace, a.workspaceInfo}, check)
	if e != nil || ctx.Err() != nil || installed != want {
		if e == nil {
			e = ErrWorkspaceSkillCandidateInstallUnconfirmed
		}
		return z, e
	}
	return AcceptedTransferredSkillInstallReceipt{WorkspaceSkillCandidateInstallSelection: installed, OriginalSource: original.Source, Disabled: true}, nil
}
