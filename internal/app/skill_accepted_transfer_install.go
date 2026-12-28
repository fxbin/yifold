package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type AcceptedTransferredSkillInstallReceipt struct {
	WorkspaceSkillCandidateInstallSelection
	OriginalSource AcceptedTaskCriterion `json:"original_source"`
	Disabled       bool                  `json:"disabled"`
}

type acceptedTransferDir struct {
	path     string
	identity os.FileInfo
}

// Inspect both real paths and existing ancestor identities: lexical case aliases
// on a case-insensitive filesystem do not constitute distinct workspaces.
func distinctAcceptedTransferDirectories(a, b acceptedTransferDir) bool {
	if a.identity == nil || b.identity == nil || os.SameFile(a.identity, b.identity) || reviewedSkillContains(a.path, b.path) || reviewedSkillContains(b.path, a.path) {
		return false
	}
	ancestor := func(child string, other os.FileInfo) bool {
		for p := filepath.Dir(child); ; p = filepath.Dir(p) {
			i, e := os.Lstat(p)
			if e != nil || !i.IsDir() || os.SameFile(i, other) {
				return false
			}
			if filepath.Dir(p) == p {
				return true
			}
		}
	}
	return ancestor(a.path, b.identity) && ancestor(b.path, a.identity)
}

// InstallAcceptedTransferredSkillDisabled explicitly adopts only the fixed
// original accepted candidate into one distinct target. Historical source
// evidence, current package bytes, target scope and existing publish lock are
// independent checks. It does not enable or execute anything.
func (service Service) InstallAcceptedTransferredSkillDisabled(ctx context.Context, source, target TaskScope, original WorkspaceSkillCandidateSourceReview, confirm string) (AcceptedTransferredSkillInstallReceipt, error) {
	var z AcceptedTransferredSkillInstallReceipt
	if ctx == nil || ctx.Err() != nil || !original.ReviewOnly || !contract.ValidEvidenceDigest(confirm) || confirm != original.PackageDigest || config.Validate(target.Config) != nil || target.Config.Preset != config.PresetCoding || target.Config.Skills == nil || !target.Config.Skills.Enabled {
		return z, ErrTaskConflict
	}
	q := WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: original.WorkspaceSkillCandidateInstallSelection, SourceTaskID: original.Source.TaskID, SourceTaskRevision: original.Source.TaskRevision, SourceCriterionID: original.Source.CriterionID}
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
	for _, from := range []acceptedTransferDir{{a.scope.Workspace, a.workspaceInfo}, {a.scope.StateDir, a.stateInfo}} {
		for _, to := range []acceptedTransferDir{{w, wi}, {s, si}} {
			if !distinctAcceptedTransferDirectories(from, to) {
				return z, ErrTaskConflict
			}
		}
	}
	scope, hash, e := taskMemoryScope(target)
	if e != nil || scope.Workspace != w || scope.StateDir != s || hash == a.hash || !contract.ValidEvidenceDigest(hash) {
		return z, ErrTaskConflict
	}
	want := q.WorkspaceSkillCandidateInstallSelection
	want.WorkspaceHash = hash
	current := func() bool {
		return ctx.Err() == nil && a.current() && reviewedSkillSameDirectory(w, wi) && reviewedSkillSameDirectory(s, si)
	}
	physicalSource := func() bool {
		if !current() {
			return false
		}
		observed, e := skills.ReviewWorkspaceSkillCandidate(a.scope.Workspace, a.workspaceInfo, q.Name, openSkillPackageView)
		return e == nil && observed == q.packageReport() && current()
	}
	check := func() error {
		if !physicalSource() {
			return ErrTaskConflict
		}
		proof, e := service.readWorkspaceSkillCandidateSourceEvidence(ctx, a.scope, a.scope.StateDir, a.hash, q, current, physicalSource)
		if e != nil || !reflect.DeepEqual(proof, original) || !current() {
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
	installed, e := service.installWorkspaceSkillCandidateFromChecked(ctx, w, scope.Config, want, &acceptedTransferDir{a.scope.Workspace, a.workspaceInfo}, check)
	if e != nil || ctx.Err() != nil || installed != want {
		if e == nil {
			e = ErrWorkspaceSkillCandidateInstallUnconfirmed
		}
		return z, e
	}
	return AcceptedTransferredSkillInstallReceipt{WorkspaceSkillCandidateInstallSelection: installed, OriginalSource: original.Source, Disabled: true}, nil
}
